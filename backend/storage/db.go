package storage

import (
	"context"
	"errors"
	"net"
	"net/url"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type Config struct {
	DatabaseURL string
}

type DB struct {
	pool *pgxpool.Pool
}

type Model struct {
	ID   string
	Name string
}

type Metrics struct {
	InferenceSeconds            float64 `json:"inference_seconds"`
	AudioDurationSeconds        float64 `json:"audio_duration_seconds"`
	GPUModel                    string  `json:"gpu_model"`
	GPUPeakMemoryAllocatedBytes int64   `json:"gpu_peak_memory_allocated_bytes"`
	GPUPeakMemoryReservedBytes  int64   `json:"gpu_peak_memory_reserved_bytes"`
}

type Generation struct {
	ID        string   `json:"id"`
	Model     string   `json:"model"`
	ModelName string   `json:"model_name"`
	Status    string   `json:"status"`
	Error     string   `json:"error,omitempty"`
	Metrics   *Metrics `json:"metrics,omitempty"`
	Rank      *int     `json:"rank,omitempty"`
}

type GenerationRequest struct {
	ID            string       `json:"id"`
	Text          string       `json:"text"`
	ReferenceText string       `json:"reference_text"`
	Status        string       `json:"status"`
	Generations   []Generation `json:"generations"`
}

type GenerationJob struct {
	ID                string
	RequestID         string
	Model             string
	ModelName         string
	Text              string
	ReferenceText     string
	ReferenceAudio    string
	ReferenceFilename string
	CallID            string
}

type Ranking struct {
	GenerationID string `json:"generation_id"`
	Rank         int    `json:"rank"`
}

type LeaderboardEntry struct {
	Rank             *int     `json:"rank"`
	Model            string   `json:"model"`
	ModelName        string   `json:"model_name"`
	Votes            int      `json:"votes"`
	AverageUserScore float64  `json:"average_user_score"`
	RTF              *float64 `json:"rtf"`
	CombinedScore    *float64 `json:"combined_score"`
}

var (
	ErrNotFound          = errors.New("record not found")
	ErrGenerationNotDone = errors.New("all generations must be complete before ranking")
	ErrInvalidRanking    = errors.New("ranking contains a generation that is not part of this request")
)

func NewPostgresConnect(config Config) (DB, error) {
	pool, err := pgxpool.New(context.Background(), config.DatabaseURL)
	if err != nil {
		return DB{}, err
	}
	if err := pool.Ping(context.Background()); err != nil {
		pool.Close()
		return DB{}, err
	}
	return DB{pool: pool}, nil
}

func DatabaseURL(host, port, user, password, database string) string {
	connection := url.URL{
		Scheme: "postgres",
		User:   url.UserPassword(user, password),
		Host:   net.JoinHostPort(host, port),
		Path:   database,
	}
	query := connection.Query()
	query.Set("sslmode", "disable")
	connection.RawQuery = query.Encode()
	return connection.String()
}

func (db *DB) Close() {
	db.pool.Close()
}

func (db *DB) Version(ctx context.Context) (string, error) {
	var version string
	err := db.pool.QueryRow(ctx, "SELECT version()").Scan(&version)
	return version, err
}

func (db *DB) Migrate(ctx context.Context) error {
	statements := []string{
		`
		CREATE TABLE IF NOT EXISTS voices (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			original_filename TEXT NOT NULL,
			audio_object_key TEXT NOT NULL UNIQUE,
			transcript TEXT NOT NULL,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now()
		);

		CREATE TABLE IF NOT EXISTS generation_requests (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			voice_id UUID NOT NULL REFERENCES voices(id),
			text TEXT NOT NULL,
			reference_text TEXT NOT NULL,
			status TEXT NOT NULL CHECK (status IN ('processing', 'completed', 'failed')),
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			finished_at TIMESTAMPTZ
		);

		CREATE TABLE IF NOT EXISTS generations (
			id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
			request_id UUID NOT NULL REFERENCES generation_requests(id) ON DELETE CASCADE,
			model_id TEXT NOT NULL,
			model_name TEXT NOT NULL,
			status TEXT NOT NULL CHECK (status IN ('queued', 'running', 'completed', 'failed')),
			inference_call_id TEXT,
			audio_object_key TEXT UNIQUE,
			inference_seconds DOUBLE PRECISION,
			audio_duration_seconds DOUBLE PRECISION,
			gpu_model TEXT,
			gpu_peak_memory_allocated_bytes BIGINT,
			gpu_peak_memory_reserved_bytes BIGINT,
			error TEXT,
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			finished_at TIMESTAMPTZ,
			UNIQUE (request_id, model_id),
			UNIQUE (request_id, id)
		);

		CREATE TABLE IF NOT EXISTS generation_ranks (
			request_id UUID NOT NULL,
			generation_id UUID NOT NULL,
			rank SMALLINT NOT NULL CHECK (rank BETWEEN 1 AND 5),
			created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
			PRIMARY KEY (request_id, generation_id),
			UNIQUE (request_id, rank),
			FOREIGN KEY (request_id, generation_id)
				REFERENCES generations(request_id, id) ON DELETE CASCADE
		);

		CREATE INDEX IF NOT EXISTS generations_request_id_idx ON generations(request_id);
		CREATE INDEX IF NOT EXISTS generations_status_idx ON generations(status);
		`,
		`ALTER TABLE generation_ranks DROP CONSTRAINT IF EXISTS generation_ranks_rank_check`,
		`ALTER TABLE generation_ranks ADD CONSTRAINT generation_ranks_rank_check CHECK (rank BETWEEN 1 AND 5)`,
	}
	for _, statement := range statements {
		for _, query := range strings.Split(statement, ";") {
			query = strings.TrimSpace(query)
			if query == "" {
				continue
			}
			if _, err := db.pool.Exec(ctx, query); err != nil {
				return err
			}
		}
	}
	return nil
}

func (db *DB) CreateRequest(
	ctx context.Context,
	text, referenceText, voiceFilename, voiceObjectKey string,
	models []Model,
) (GenerationRequest, []GenerationJob, error) {
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return GenerationRequest{}, nil, err
	}
	defer tx.Rollback(ctx)

	var voiceID, requestID string
	err = tx.QueryRow(ctx, `
		INSERT INTO voices (original_filename, audio_object_key, transcript)
		VALUES ($1, $2, $3)
		RETURNING id::text
	`, voiceFilename, voiceObjectKey, referenceText).Scan(&voiceID)
	if err != nil {
		return GenerationRequest{}, nil, err
	}
	err = tx.QueryRow(ctx, `
		INSERT INTO generation_requests (voice_id, text, reference_text, status)
		VALUES ($1, $2, $3, 'processing')
		RETURNING id::text
	`, voiceID, text, referenceText).Scan(&requestID)
	if err != nil {
		return GenerationRequest{}, nil, err
	}

	jobs := make([]GenerationJob, 0, len(models))
	generations := make([]Generation, 0, len(models))
	for _, model := range models {
		var generationID string
		err = tx.QueryRow(ctx, `
			INSERT INTO generations (request_id, model_id, model_name, status)
			VALUES ($1, $2, $3, 'queued')
			RETURNING id::text
		`, requestID, model.ID, model.Name).Scan(&generationID)
		if err != nil {
			return GenerationRequest{}, nil, err
		}
		jobs = append(jobs, GenerationJob{
			ID:                generationID,
			RequestID:         requestID,
			Model:             model.ID,
			ModelName:         model.Name,
			Text:              text,
			ReferenceText:     referenceText,
			ReferenceAudio:    voiceObjectKey,
			ReferenceFilename: voiceFilename,
		})
		generations = append(generations, Generation{
			ID: generationID, Model: model.ID, ModelName: model.Name, Status: "queued",
		})
	}

	if err := tx.Commit(ctx); err != nil {
		return GenerationRequest{}, nil, err
	}
	return GenerationRequest{
		ID: requestID, Text: text, ReferenceText: referenceText,
		Status: "processing", Generations: generations,
	}, jobs, nil
}

func (db *DB) GetRequest(ctx context.Context, requestID string) (GenerationRequest, error) {
	var result GenerationRequest
	err := db.pool.QueryRow(ctx, `
		SELECT id::text, text, reference_text, status
		FROM generation_requests WHERE id = $1
	`, requestID).Scan(&result.ID, &result.Text, &result.ReferenceText, &result.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return GenerationRequest{}, ErrNotFound
	}
	if err != nil {
		return GenerationRequest{}, err
	}

	rows, err := db.pool.Query(ctx, `
		SELECT g.id::text, g.model_id, g.model_name, g.status, COALESCE(g.error, ''),
		       g.inference_seconds, g.audio_duration_seconds, g.gpu_model,
		       g.gpu_peak_memory_allocated_bytes, g.gpu_peak_memory_reserved_bytes,
		       r.rank
		FROM generations g
		LEFT JOIN generation_ranks r ON r.generation_id = g.id AND r.request_id = g.request_id
		WHERE g.request_id = $1
		ORDER BY g.created_at, g.model_id
	`, requestID)
	if err != nil {
		return GenerationRequest{}, err
	}
	defer rows.Close()
	result.Generations = make([]Generation, 0, 5)
	for rows.Next() {
		var generation Generation
		var inferenceSeconds, durationSeconds *float64
		var gpuModel *string
		var allocatedBytes, reservedBytes *int64
		var rank *int16
		if err := rows.Scan(
			&generation.ID, &generation.Model, &generation.ModelName, &generation.Status, &generation.Error,
			&inferenceSeconds, &durationSeconds, &gpuModel, &allocatedBytes, &reservedBytes, &rank,
		); err != nil {
			return GenerationRequest{}, err
		}
		if inferenceSeconds != nil && durationSeconds != nil && allocatedBytes != nil && reservedBytes != nil {
			metrics := &Metrics{
				InferenceSeconds:            *inferenceSeconds,
				AudioDurationSeconds:        *durationSeconds,
				GPUPeakMemoryAllocatedBytes: *allocatedBytes,
				GPUPeakMemoryReservedBytes:  *reservedBytes,
			}
			if gpuModel != nil {
				metrics.GPUModel = *gpuModel
			}
			generation.Metrics = metrics
		}
		if rank != nil {
			value := int(*rank)
			generation.Rank = &value
		}
		result.Generations = append(result.Generations, generation)
	}
	if err := rows.Err(); err != nil {
		return GenerationRequest{}, err
	}
	return result, nil
}

func (db *DB) GetJob(ctx context.Context, generationID string) (GenerationJob, error) {
	var job GenerationJob
	err := db.pool.QueryRow(ctx, `
		SELECT g.id::text, g.request_id::text, g.model_id, g.model_name,
		       r.text, r.reference_text, v.audio_object_key, v.original_filename,
		       COALESCE(g.inference_call_id, '')
		FROM generations g
		JOIN generation_requests r ON r.id = g.request_id
		JOIN voices v ON v.id = r.voice_id
		WHERE g.id = $1
	`, generationID).Scan(
		&job.ID, &job.RequestID, &job.Model, &job.ModelName, &job.Text,
		&job.ReferenceText, &job.ReferenceAudio, &job.ReferenceFilename, &job.CallID,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return GenerationJob{}, ErrNotFound
	}
	return job, err
}

func (db *DB) PendingJobs(ctx context.Context) ([]GenerationJob, error) {
	rows, err := db.pool.Query(ctx, `
		SELECT g.id::text, g.request_id::text, g.model_id, g.model_name,
		       r.text, r.reference_text, v.audio_object_key, v.original_filename,
		       COALESCE(g.inference_call_id, '')
		FROM generations g
		JOIN generation_requests r ON r.id = g.request_id
		JOIN voices v ON v.id = r.voice_id
		WHERE g.status IN ('queued', 'running')
		ORDER BY g.created_at
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var jobs []GenerationJob
	for rows.Next() {
		var job GenerationJob
		if err := rows.Scan(
			&job.ID, &job.RequestID, &job.Model, &job.ModelName, &job.Text,
			&job.ReferenceText, &job.ReferenceAudio, &job.ReferenceFilename, &job.CallID,
		); err != nil {
			return nil, err
		}
		jobs = append(jobs, job)
	}
	return jobs, rows.Err()
}

func (db *DB) SetGenerationRunning(ctx context.Context, id, callID string) error {
	command, err := db.pool.Exec(ctx, `
		UPDATE generations
		SET status = 'running', inference_call_id = $2, error = NULL
		WHERE id = $1
	`, id, callID)
	if err != nil {
		return err
	}
	if command.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (db *DB) RecordMetrics(ctx context.Context, id string, metrics Metrics) error {
	_, err := db.pool.Exec(ctx, `
		UPDATE generations
		SET inference_seconds = $2, audio_duration_seconds = $3, gpu_model = $4,
		    gpu_peak_memory_allocated_bytes = $5, gpu_peak_memory_reserved_bytes = $6
		WHERE id = $1
	`, id, metrics.InferenceSeconds, metrics.AudioDurationSeconds, metrics.GPUModel,
		metrics.GPUPeakMemoryAllocatedBytes, metrics.GPUPeakMemoryReservedBytes)
	return err
}

func (db *DB) CompleteGeneration(ctx context.Context, id, audioObjectKey string) error {
	var requestID string
	err := db.pool.QueryRow(ctx, `
		UPDATE generations
		SET status = 'completed', audio_object_key = $2, error = NULL, finished_at = now()
		WHERE id = $1
		RETURNING request_id::text
	`, id, audioObjectKey).Scan(&requestID)
	if err != nil {
		return err
	}
	return db.RefreshRequestStatus(ctx, requestID)
}

func (db *DB) FailGeneration(ctx context.Context, id, message string) error {
	var requestID string
	err := db.pool.QueryRow(ctx, `
		UPDATE generations
		SET status = 'failed', error = $2, finished_at = now()
		WHERE id = $1
		RETURNING request_id::text
	`, id, message).Scan(&requestID)
	if err != nil {
		return err
	}
	return db.RefreshRequestStatus(ctx, requestID)
}

func (db *DB) RefreshRequestStatus(ctx context.Context, requestID string) error {
	_, err := db.pool.Exec(ctx, `
		UPDATE generation_requests r
		SET status = CASE
			WHEN EXISTS (
				SELECT 1 FROM generations g
				WHERE g.request_id = r.id AND g.status IN ('queued', 'running')
			) THEN 'processing'
			WHEN EXISTS (
				SELECT 1 FROM generations g
				WHERE g.request_id = r.id AND g.status = 'failed'
			) THEN 'failed'
			ELSE 'completed'
		END,
		updated_at = now(),
		finished_at = CASE
			WHEN EXISTS (
				SELECT 1 FROM generations g
				WHERE g.request_id = r.id AND g.status IN ('queued', 'running')
			) THEN NULL
			ELSE now()
		END
		WHERE r.id = $1
	`, requestID)
	return err
}

func (db *DB) RetryGeneration(ctx context.Context, requestID, generationID string) (GenerationJob, error) {
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return GenerationJob{}, err
	}
	defer tx.Rollback(ctx)

	command, err := tx.Exec(ctx, `
		UPDATE generations
		SET status = 'queued', error = NULL, inference_call_id = NULL,
		    audio_object_key = NULL, inference_seconds = NULL,
		    audio_duration_seconds = NULL, gpu_model = NULL,
		    gpu_peak_memory_allocated_bytes = NULL,
		    gpu_peak_memory_reserved_bytes = NULL, finished_at = NULL
		WHERE id = $1 AND request_id = $2 AND status = 'failed'
	`, generationID, requestID)
	if err != nil {
		return GenerationJob{}, err
	}
	if command.RowsAffected() == 0 {
		return GenerationJob{}, ErrNotFound
	}

	var job GenerationJob
	err = tx.QueryRow(ctx, `
		SELECT g.id::text, g.request_id::text, g.model_id, g.model_name,
		       r.text, r.reference_text, v.audio_object_key, v.original_filename, ''
		FROM generations g
		JOIN generation_requests r ON r.id = g.request_id
		JOIN voices v ON v.id = r.voice_id
		WHERE g.id = $1
	`, generationID).Scan(
		&job.ID, &job.RequestID, &job.Model, &job.ModelName, &job.Text,
		&job.ReferenceText, &job.ReferenceAudio, &job.ReferenceFilename, &job.CallID,
	)
	if err != nil {
		return GenerationJob{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE generation_requests SET status = 'processing', finished_at = NULL, updated_at = now()
		WHERE id = $1
	`, requestID); err != nil {
		return GenerationJob{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return GenerationJob{}, err
	}
	return job, nil
}

func (db *DB) SaveRanks(ctx context.Context, requestID string, ranks []Ranking) error {
	tx, err := db.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	var requestExists bool
	if err := tx.QueryRow(ctx, `
		SELECT EXISTS(SELECT 1 FROM generation_requests WHERE id = $1)
	`, requestID).Scan(&requestExists); err != nil {
		return err
	}
	if !requestExists {
		return ErrNotFound
	}

	var completedCount int
	if err := tx.QueryRow(ctx, `
		SELECT count(*) FROM generations WHERE request_id = $1 AND status = 'completed'
	`, requestID).Scan(&completedCount); err != nil {
		return err
	}
	if completedCount != 5 || len(ranks) != 5 {
		return ErrGenerationNotDone
	}
	seenRanks := make(map[int]struct{}, len(ranks))
	for _, ranking := range ranks {
		if ranking.Rank < 1 || ranking.Rank > 5 {
			return ErrInvalidRanking
		}
		if _, exists := seenRanks[ranking.Rank]; exists {
			return ErrInvalidRanking
		}
		seenRanks[ranking.Rank] = struct{}{}
		var generationExists bool
		if err := tx.QueryRow(ctx, `
			SELECT EXISTS(
				SELECT 1 FROM generations
				WHERE request_id = $1 AND id = $2 AND status = 'completed'
			)
		`, requestID, ranking.GenerationID).Scan(&generationExists); err != nil {
			return err
		}
		if !generationExists {
			return ErrInvalidRanking
		}
	}
	if _, err := tx.Exec(ctx, `DELETE FROM generation_ranks WHERE request_id = $1`, requestID); err != nil {
		return err
	}
	for _, ranking := range ranks {
		_, err := tx.Exec(ctx, `
			INSERT INTO generation_ranks (request_id, generation_id, rank)
			VALUES ($1, $2, $3)
		`, requestID, ranking.GenerationID, ranking.Rank)
		if err != nil {
			return err
		}
	}
	return tx.Commit(ctx)
}

func (db *DB) GetAudioObjectKey(ctx context.Context, generationID string) (string, error) {
	var objectKey string
	err := db.pool.QueryRow(ctx, `
		SELECT audio_object_key FROM generations WHERE id = $1 AND status = 'completed'
	`, generationID).Scan(&objectKey)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", ErrNotFound
	}
	return objectKey, err
}

func (db *DB) GetLeaderboard(ctx context.Context) ([]LeaderboardEntry, error) {
	rows, err := db.pool.Query(ctx, `
		WITH model_stats AS (
			SELECT
				g.model_id,
				g.model_name,
				COUNT(r.generation_id)::integer AS votes,
				AVG((5.0 - r.rank) / 4.0) AS average_user_score,
				AVG(g.inference_seconds / NULLIF(g.audio_duration_seconds, 0)) AS rtf,
				AVG(
					((5.0 - r.rank) / 4.0)
					/ NULLIF(g.inference_seconds / NULLIF(g.audio_duration_seconds, 0), 0)
				) AS combined_score
			FROM generations g
			JOIN generation_ranks r
				ON r.request_id = g.request_id AND r.generation_id = g.id
			WHERE g.status = 'completed'
			  AND g.inference_seconds IS NOT NULL
			  AND g.inference_seconds > 0
			  AND g.audio_duration_seconds > 0
			GROUP BY g.model_id, g.model_name
		),
		scores AS (
			SELECT
				m.model_id,
				m.model_name,
				COALESCE(s.votes, 0)::integer AS votes,
				COALESCE(s.average_user_score, 0)::double precision AS average_user_score,
				s.rtf,
				s.combined_score
			FROM (VALUES
				('audio8', 'Audio-8'),
				('zonos3-mini', 'ZONOS3 Mini'),
				('voxcpm2', 'VoxCPM2'),
				('omnivoice', 'OmniVoice'),
				('voxtream3', 'VoXtream3')
			) AS m(model_id, model_name)
			LEFT JOIN model_stats s ON s.model_id = m.model_id
		),
		ranked AS (
			SELECT
				*,
				CASE WHEN votes = 0 THEN NULL ELSE
					ROW_NUMBER() OVER (
						ORDER BY combined_score DESC NULLS LAST, model_id
					)::integer
				END AS rank
			FROM scores
		)
		SELECT rank, model_id, model_name, votes, average_user_score, rtf, combined_score
		FROM ranked
		ORDER BY rank NULLS LAST, model_id
	`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	entries := make([]LeaderboardEntry, 0, 5)
	for rows.Next() {
		var entry LeaderboardEntry
		var rank *int
		var rtf, combinedScore *float64
		if err := rows.Scan(
			&rank, &entry.Model, &entry.ModelName, &entry.Votes,
			&entry.AverageUserScore, &rtf, &combinedScore,
		); err != nil {
			return nil, err
		}
		entry.Rank = rank
		entry.RTF = rtf
		entry.CombinedScore = combinedScore
		entries = append(entries, entry)
	}
	return entries, rows.Err()
}
