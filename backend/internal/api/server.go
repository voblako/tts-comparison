package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"
	"tts-comparision/internal/config"
	"tts-comparision/storage"
)

var inferenceModels = []storage.Model{
	{ID: "audio8", Name: "Audio-8"},
	{ID: "zonos3-mini", Name: "ZONOS3 Mini"},
	{ID: "voxcpm2", Name: "VoxCPM2"},
	{ID: "omnivoice", Name: "OmniVoice"},
	{ID: "voxtream3", Name: "VoXtream3"},
}

type Server struct {
	Config     config.Config
	Started    time.Time
	DB         storage.DB
	Objects    *storage.Objects
	inference  *InferenceClient
	ctx        context.Context
	cancel     context.CancelFunc
	httpServer *http.Server
	jobs       sync.WaitGroup
}

func NewServer(configuration config.Config) (Server, error) {
	databaseURL := storage.DatabaseURL(
		configuration.Database.Domain,
		configuration.Database.Port,
		configuration.Database.User,
		configuration.Database.Password,
		configuration.Database.DBName,
	)
	db, err := storage.NewPostgresConnect(storage.Config{DatabaseURL: databaseURL})
	if err != nil {
		return Server{}, err
	}
	if err := db.Migrate(context.Background()); err != nil {
		db.Close()
		return Server{}, fmt.Errorf("migrate database: %w", err)
	}

	objects, err := storage.NewObjects(context.Background(), storage.ObjectConfig{
		Endpoint:  configuration.S3.Endpoint,
		AccessKey: configuration.S3.AccessKey,
		SecretKey: configuration.S3.SecretKey,
		Bucket:    configuration.S3.Bucket,
		Region:    configuration.S3.Region,
		UseSSL:    configuration.S3.UseSSL,
	})
	if err != nil {
		db.Close()
		return Server{}, fmt.Errorf("connect to S3: %w", err)
	}
	backgroundContext, cancel := context.WithCancel(context.Background())
	return Server{
		Config:    configuration,
		DB:        db,
		Objects:   objects,
		inference: NewInferenceClient(configuration.Inference.BaseURL),
		ctx:       backgroundContext,
		cancel:    cancel,
	}, nil
}

func (s *Server) Start() error {
	jobs, err := s.DB.PendingJobs(s.ctx)
	if err != nil {
		return fmt.Errorf("load pending generations: %w", err)
	}
	for _, job := range jobs {
		s.launchGeneration(job)
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", s.Health)
	mux.HandleFunc("GET /api/leaderboard", s.GetLeaderboard)
	mux.HandleFunc("POST /api/generation-requests", s.CreateGenerationRequest)
	mux.HandleFunc("GET /api/generation-requests/{requestID}", s.GetGenerationRequest)
	mux.HandleFunc("POST /api/generation-requests/{requestID}/generations/{generationID}/retry", s.RetryGeneration)
	mux.HandleFunc("POST /api/generation-requests/{requestID}/rankings", s.SaveGenerationRanks)
	mux.HandleFunc("GET /api/generations/{generationID}/audio", s.GetGenerationAudio)

	s.Started = time.Now().UTC()
	s.httpServer = &http.Server{
		Addr:              net.JoinHostPort(s.Config.Host, s.Config.Port),
		Handler:           NewLogger(s.cors(mux)),
		ReadHeaderTimeout: 10 * time.Second,
	}
	slog.Info("backend API is running", "address", s.httpServer.Addr)
	err = s.httpServer.ListenAndServe()
	if err == http.ErrServerClosed {
		return nil
	}
	return err
}

func (s *Server) Shutdown(ctx context.Context) error {
	var err error
	if s.httpServer != nil {
		err = s.httpServer.Shutdown(ctx)
	}
	s.cancel()
	jobsDone := make(chan struct{})
	go func() {
		s.jobs.Wait()
		close(jobsDone)
	}()
	select {
	case <-jobsDone:
	case <-ctx.Done():
		if err == nil {
			err = ctx.Err()
		}
	}
	s.DB.Close()
	return err
}

func (s *Server) cors(next http.Handler) http.Handler {
	allowedOrigins := make(map[string]struct{})
	for _, origin := range strings.Split(s.Config.FrontendOrigins, ",") {
		allowedOrigins[strings.TrimSpace(origin)] = struct{}{}
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		origin := r.Header.Get("Origin")
		if _, ok := allowedOrigins[origin]; ok && origin != "" {
			w.Header().Set("Access-Control-Allow-Origin", origin)
			w.Header().Add("Vary", "Origin")
			w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
			w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		}
		if r.Method == http.MethodOptions {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func (s *Server) launchGeneration(job storage.GenerationJob) {
	s.jobs.Add(1)
	go func() {
		defer s.jobs.Done()
		if err := s.processGeneration(job); err != nil {
			if errors.Is(err, context.Canceled) && s.ctx.Err() != nil {
				return
			}
			slog.Error("generation failed", "generation_id", job.ID, "error", err)
			if markErr := s.DB.FailGeneration(context.Background(), job.ID, err.Error()); markErr != nil {
				slog.Error("failed to record generation error", "generation_id", job.ID, "error", markErr)
			}
		}
	}()
}

func (s *Server) processGeneration(job storage.GenerationJob) error {
	object, err := s.Objects.Get(s.ctx, job.ReferenceAudio)
	if err != nil {
		return fmt.Errorf("read reference audio from S3: %w", err)
	}
	referenceAudio, err := readAtMost(object, maxReferenceAudioBytes)
	object.Close()
	if err != nil {
		return fmt.Errorf("read reference audio: %w", err)
	}

	callID := job.CallID
	if callID == "" {
		callID, err = s.inference.Submit(s.ctx, job, referenceAudio)
		if err != nil {
			return err
		}
		if err := s.DB.SetGenerationRunning(s.ctx, job.ID, callID); err != nil {
			return fmt.Errorf("save inference call id: %w", err)
		}
	}

	audio, metrics, err := s.inference.WaitResult(s.ctx, callID)
	if err != nil {
		return err
	}
	if err := s.DB.RecordMetrics(s.ctx, job.ID, metrics); err != nil {
		return fmt.Errorf("save inference metrics: %w", err)
	}

	audioObjectKey := "generations/" + job.ID + ".wav"
	if err := s.Objects.Put(s.ctx, audioObjectKey, bytes.NewReader(audio), int64(len(audio)), "audio/wav"); err != nil {
		return fmt.Errorf("save generated audio to S3: %w", err)
	}
	if err := s.DB.CompleteGeneration(s.ctx, job.ID, audioObjectKey); err != nil {
		return fmt.Errorf("save completed generation: %w", err)
	}
	slog.Info("generation completed", "generation_id", job.ID, "model", job.Model)
	return nil
}
