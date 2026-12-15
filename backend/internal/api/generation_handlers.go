package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"regexp"
	"strings"
	"time"
	"tts-comparision/storage"
)

const (
	maxReferenceAudioBytes = 25 << 20
	multipartMemoryLimit   = 8 << 20
)

var uuidPattern = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[1-8][0-9a-fA-F]{3}-[89abAB][0-9a-fA-F]{3}-[0-9a-fA-F]{12}$`)

func (s *Server) CreateGenerationRequest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, maxReferenceAudioBytes+(2<<20))
	if err := r.ParseMultipartForm(multipartMemoryLimit); err != nil {
		var maxBytesError *http.MaxBytesError
		if errors.As(err, &maxBytesError) {
			writeAPIError(w, http.StatusRequestEntityTooLarge, "request exceeds the maximum upload size")
			return
		}
		writeAPIError(w, http.StatusBadRequest, "invalid multipart request or request too large")
		return
	}
	if r.MultipartForm != nil {
		defer r.MultipartForm.RemoveAll()
	}

	text := strings.TrimSpace(r.FormValue("text"))
	referenceText := strings.TrimSpace(r.FormValue("reference_text"))
	if text == "" || len(text) > 4000 {
		writeAPIError(w, http.StatusUnprocessableEntity, "text must contain between 1 and 4000 characters")
		return
	}
	if len(referenceText) > 4000 {
		writeAPIError(w, http.StatusUnprocessableEntity, "reference_text is too long")
		return
	}
	file, header, err := r.FormFile("reference_audio")
	if err != nil {
		writeAPIError(w, http.StatusBadRequest, "reference_audio is required")
		return
	}
	defer file.Close()
	filename := filepath.Base(header.Filename)
	if strings.ToLower(filepath.Ext(filename)) != ".wav" {
		writeAPIError(w, http.StatusUnprocessableEntity, "reference_audio must be a WAV file")
		return
	}
	audio, err := readAtMost(file, maxReferenceAudioBytes)
	if err != nil {
		writeAPIError(w, http.StatusRequestEntityTooLarge, err.Error())
		return
	}
	if len(audio) == 0 {
		writeAPIError(w, http.StatusUnprocessableEntity, "reference_audio must not be empty")
		return
	}

	voiceObjectKey, err := newUUID()
	if err != nil {
		writeAPIError(w, http.StatusInternalServerError, "could not create voice record")
		return
	}
	voiceObjectKey = "voices/" + voiceObjectKey + "/reference.wav"
	if err := s.Objects.Put(r.Context(), voiceObjectKey, bytes.NewReader(audio), int64(len(audio)), "audio/wav"); err != nil {
		slog.Error("store reference audio", "error", err)
		writeAPIError(w, http.StatusServiceUnavailable, "could not store reference audio")
		return
	}

	request, jobs, err := s.DB.CreateRequest(
		r.Context(), text, referenceText, filename, voiceObjectKey, inferenceModels,
	)
	if err != nil {
		cleanupContext, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if cleanupErr := s.Objects.Delete(cleanupContext, voiceObjectKey); cleanupErr != nil {
			slog.Error("remove orphaned reference audio", "object_key", voiceObjectKey, "error", cleanupErr)
		}
		slog.Error("create generation request", "error", err)
		writeAPIError(w, http.StatusInternalServerError, "could not save generation request")
		return
	}
	for _, job := range jobs {
		s.launchGeneration(job)
	}
	writeJSON(w, http.StatusAccepted, request)
}

func (s *Server) GetGenerationRequest(w http.ResponseWriter, r *http.Request) {
	requestID := r.PathValue("requestID")
	if !uuidPattern.MatchString(requestID) {
		writeAPIError(w, http.StatusBadRequest, "invalid request id")
		return
	}
	request, err := s.DB.GetRequest(r.Context(), requestID)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "generation request not found")
		return
	}
	if err != nil {
		slog.Error("get generation request", "request_id", requestID, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "could not load generation request")
		return
	}
	writeJSON(w, http.StatusOK, request)
}

func (s *Server) RetryGeneration(w http.ResponseWriter, r *http.Request) {
	requestID := r.PathValue("requestID")
	generationID := r.PathValue("generationID")
	if !uuidPattern.MatchString(requestID) || !uuidPattern.MatchString(generationID) {
		writeAPIError(w, http.StatusBadRequest, "invalid request or generation id")
		return
	}
	job, err := s.DB.RetryGeneration(r.Context(), requestID, generationID)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "failed generation not found")
		return
	}
	if err != nil {
		slog.Error("retry generation", "generation_id", generationID, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "could not retry generation")
		return
	}
	s.launchGeneration(job)
	writeJSON(w, http.StatusAccepted, map[string]string{
		"generation_id": generationID,
		"status":        "queued",
	})
}

func (s *Server) SaveGenerationRanks(w http.ResponseWriter, r *http.Request) {
	requestID := r.PathValue("requestID")
	if !uuidPattern.MatchString(requestID) {
		writeAPIError(w, http.StatusBadRequest, "invalid request id")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	var body struct {
		Ranks []storage.Ranking `json:"ranks"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeAPIError(w, http.StatusBadRequest, "invalid ranking payload")
		return
	}
	if len(body.Ranks) != len(inferenceModels) {
		writeAPIError(w, http.StatusUnprocessableEntity, "exactly five rankings are required")
		return
	}
	seenGenerations := make(map[string]struct{}, len(body.Ranks))
	seenRanks := make(map[int]struct{}, len(body.Ranks))
	for _, rank := range body.Ranks {
		if !uuidPattern.MatchString(rank.GenerationID) || rank.Rank < 1 || rank.Rank > len(inferenceModels) {
			writeAPIError(w, http.StatusUnprocessableEntity, "each generation needs a valid id and a rank from 1 to 5")
			return
		}
		if _, exists := seenGenerations[rank.GenerationID]; exists {
			writeAPIError(w, http.StatusUnprocessableEntity, "generation ids must be unique")
			return
		}
		if _, exists := seenRanks[rank.Rank]; exists {
			writeAPIError(w, http.StatusUnprocessableEntity, "ranks must be unique")
			return
		}
		seenGenerations[rank.GenerationID] = struct{}{}
		seenRanks[rank.Rank] = struct{}{}
	}
	if err := s.DB.SaveRanks(r.Context(), requestID, body.Ranks); err != nil {
		if errors.Is(err, storage.ErrNotFound) {
			writeAPIError(w, http.StatusNotFound, "generation request not found")
			return
		}
		if errors.Is(err, storage.ErrGenerationNotDone) {
			writeAPIError(w, http.StatusConflict, err.Error())
			return
		}
		if errors.Is(err, storage.ErrInvalidRanking) {
			writeAPIError(w, http.StatusUnprocessableEntity, err.Error())
			return
		}
		slog.Error("save generation ranks", "request_id", requestID, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "could not save rankings")
		return
	}
	writeJSON(w, http.StatusCreated, map[string]string{"status": "saved"})
}

func (s *Server) GetGenerationAudio(w http.ResponseWriter, r *http.Request) {
	generationID := r.PathValue("generationID")
	if !uuidPattern.MatchString(generationID) {
		writeAPIError(w, http.StatusBadRequest, "invalid generation id")
		return
	}
	objectKey, err := s.DB.GetAudioObjectKey(r.Context(), generationID)
	if errors.Is(err, storage.ErrNotFound) {
		writeAPIError(w, http.StatusNotFound, "generation audio not found")
		return
	}
	if err != nil {
		slog.Error("get generation audio key", "generation_id", generationID, "error", err)
		writeAPIError(w, http.StatusInternalServerError, "could not load generation audio")
		return
	}
	object, err := s.Objects.Get(r.Context(), objectKey)
	if err != nil {
		slog.Error("read generated audio", "generation_id", generationID, "error", err)
		writeAPIError(w, http.StatusServiceUnavailable, "could not read generation audio")
		return
	}
	defer object.Close()
	info, err := object.Stat()
	if err != nil {
		slog.Error("stat generated audio", "generation_id", generationID, "error", err)
		writeAPIError(w, http.StatusServiceUnavailable, "could not read generation audio")
		return
	}
	w.Header().Set("Content-Type", "audio/wav")
	w.Header().Set("Content-Length", fmt.Sprint(info.Size))
	w.Header().Set("Content-Disposition", `inline; filename="speech.wav"`)
	w.Header().Set("Cache-Control", "private, no-store")
	if _, err := io.Copy(w, object); err != nil {
		slog.Error("stream generated audio", "generation_id", generationID, "error", err)
	}
}

func readAtMost(reader io.Reader, limit int64) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(reader, limit+1))
	if err != nil {
		return nil, err
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("audio exceeds maximum size of %d bytes", limit)
	}
	return data, nil
}

func newUUID() (string, error) {
	var value [16]byte
	if _, err := rand.Read(value[:]); err != nil {
		return "", err
	}
	value[6] = (value[6] & 0x0f) | 0x40
	value[8] = (value[8] & 0x3f) | 0x80
	encoded := make([]byte, 36)
	hex.Encode(encoded[0:8], value[0:4])
	encoded[8] = '-'
	hex.Encode(encoded[9:13], value[4:6])
	encoded[13] = '-'
	hex.Encode(encoded[14:18], value[6:8])
	encoded[18] = '-'
	hex.Encode(encoded[19:23], value[8:10])
	encoded[23] = '-'
	hex.Encode(encoded[24:36], value[10:16])
	return string(encoded), nil
}

func writeJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	if err := json.NewEncoder(w).Encode(value); err != nil {
		slog.Error("write JSON response", "error", err)
	}
}

func writeAPIError(w http.ResponseWriter, status int, message string) {
	writeJSON(w, status, map[string]string{"error": message})
}
