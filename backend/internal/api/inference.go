package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"
	"tts-comparision/storage"
)

const (
	inferenceRequestTimeout = 2 * time.Minute
	inferenceResultTimeout  = 45 * time.Second
	inferenceMaxWait        = 35 * time.Minute
	maxInferenceAudioBytes  = 128 << 20
)

type InferenceClient struct {
	baseURL      string
	client       *http.Client
	pollInterval time.Duration
}

func NewInferenceClient(baseURL string) *InferenceClient {
	return &InferenceClient{
		baseURL:      strings.TrimRight(baseURL, "/"),
		client:       &http.Client{Timeout: inferenceRequestTimeout},
		pollInterval: 2 * time.Second,
	}
}

func (client *InferenceClient) Submit(
	ctx context.Context,
	job storage.GenerationJob,
	referenceAudio []byte,
) (string, error) {
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	fields := map[string]string{
		"model":          job.Model,
		"text":           job.Text,
		"reference_text": job.ReferenceText,
	}
	for name, value := range fields {
		if err := writer.WriteField(name, value); err != nil {
			return "", err
		}
	}
	file, err := writer.CreateFormFile("reference_audio", "reference.wav")
	if err != nil {
		return "", err
	}
	if _, err := file.Write(referenceAudio); err != nil {
		return "", err
	}
	if err := writer.Close(); err != nil {
		return "", err
	}

	request, err := http.NewRequestWithContext(
		ctx,
		http.MethodPost,
		client.baseURL+"/generate",
		&body,
	)
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", writer.FormDataContentType())
	response, err := client.client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	if response.StatusCode < http.StatusOK || response.StatusCode >= http.StatusMultipleChoices {
		return "", inferenceError(response)
	}

	var result struct {
		CallID string `json:"call_id"`
	}
	if err := json.NewDecoder(io.LimitReader(response.Body, 1<<20)).Decode(&result); err != nil {
		return "", fmt.Errorf("decode inference submission: %w", err)
	}
	if result.CallID == "" {
		return "", fmt.Errorf("inference service returned an empty call_id")
	}
	return result.CallID, nil
}

func (client *InferenceClient) WaitResult(
	ctx context.Context,
	callID string,
) ([]byte, storage.Metrics, error) {
	deadline := time.NewTimer(inferenceMaxWait)
	defer deadline.Stop()
	pollInterval := time.NewTicker(client.pollInterval)
	defer pollInterval.Stop()

	for {
		requestCtx, cancel := context.WithTimeout(ctx, inferenceResultTimeout)
		request, err := http.NewRequestWithContext(
			requestCtx,
			http.MethodGet,
			client.baseURL+"/result/"+callID,
			nil,
		)
		if err != nil {
			cancel()
			return nil, storage.Metrics{}, err
		}
		response, err := client.client.Do(request)
		if err != nil {
			cancel()
			return nil, storage.Metrics{}, err
		}

		switch response.StatusCode {
		case http.StatusAccepted:
			_, _ = io.Copy(io.Discard, response.Body)
			response.Body.Close()
			cancel()
		case http.StatusOK:
			audio, metrics, readErr := readInferenceResult(response)
			response.Body.Close()
			cancel()
			return audio, metrics, readErr
		default:
			err := inferenceError(response)
			response.Body.Close()
			cancel()
			return nil, storage.Metrics{}, err
		}

		select {
		case <-ctx.Done():
			return nil, storage.Metrics{}, ctx.Err()
		case <-deadline.C:
			return nil, storage.Metrics{}, fmt.Errorf("inference timed out after %s", inferenceMaxWait)
		case <-pollInterval.C:
		}
	}
}

func readInferenceResult(response *http.Response) ([]byte, storage.Metrics, error) {
	values := []string{
		response.Header.Get("X-Inference-Seconds"),
		response.Header.Get("X-Audio-Duration-Seconds"),
		response.Header.Get("X-GPU-Peak-Memory-Allocated-Bytes"),
		response.Header.Get("X-GPU-Peak-Memory-Reserved-Bytes"),
	}
	if response.Header.Get("X-GPU-Model") == "" {
		return nil, storage.Metrics{}, fmt.Errorf("inference result is missing GPU metrics")
	}
	for _, value := range values {
		if value == "" {
			return nil, storage.Metrics{}, fmt.Errorf("inference result is missing required metrics")
		}
	}
	inferenceSeconds, err := strconv.ParseFloat(values[0], 64)
	if err != nil {
		return nil, storage.Metrics{}, fmt.Errorf("invalid inference duration: %w", err)
	}
	audioDurationSeconds, err := strconv.ParseFloat(values[1], 64)
	if err != nil {
		return nil, storage.Metrics{}, fmt.Errorf("invalid audio duration: %w", err)
	}
	if math.IsNaN(inferenceSeconds) || math.IsInf(inferenceSeconds, 0) || inferenceSeconds < 0 ||
		math.IsNaN(audioDurationSeconds) || math.IsInf(audioDurationSeconds, 0) || audioDurationSeconds <= 0 {
		return nil, storage.Metrics{}, fmt.Errorf("inference returned invalid duration metrics")
	}
	allocatedBytes, err := strconv.ParseInt(values[2], 10, 64)
	if err != nil {
		return nil, storage.Metrics{}, fmt.Errorf("invalid allocated GPU memory: %w", err)
	}
	reservedBytes, err := strconv.ParseInt(values[3], 10, 64)
	if err != nil {
		return nil, storage.Metrics{}, fmt.Errorf("invalid reserved GPU memory: %w", err)
	}
	if allocatedBytes < 0 || reservedBytes < 0 {
		return nil, storage.Metrics{}, fmt.Errorf("inference returned invalid GPU memory metrics")
	}
	audio, err := io.ReadAll(io.LimitReader(response.Body, maxInferenceAudioBytes+1))
	if err != nil {
		return nil, storage.Metrics{}, err
	}
	if len(audio) == 0 || len(audio) > maxInferenceAudioBytes {
		return nil, storage.Metrics{}, fmt.Errorf("inference result audio is empty or too large")
	}
	return audio, storage.Metrics{
		InferenceSeconds:            inferenceSeconds,
		AudioDurationSeconds:        audioDurationSeconds,
		GPUModel:                    response.Header.Get("X-GPU-Model"),
		GPUPeakMemoryAllocatedBytes: allocatedBytes,
		GPUPeakMemoryReservedBytes:  reservedBytes,
	}, nil
}

func inferenceError(response *http.Response) error {
	body, _ := io.ReadAll(io.LimitReader(response.Body, 1<<20))
	var detail struct {
		Detail  string `json:"detail"`
		Message string `json:"message"`
	}
	if json.Unmarshal(body, &detail) == nil {
		if detail.Detail != "" {
			return fmt.Errorf("inference service: %s", detail.Detail)
		}
		if detail.Message != "" {
			return fmt.Errorf("inference service: %s", detail.Message)
		}
	}
	return fmt.Errorf("inference service returned HTTP %d", response.StatusCode)
}
