package api

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"tts-comparision/storage"
)

func TestInferenceClientSubmitsAndPollsGeneration(t *testing.T) {
	const audioData = "reference audio bytes"
	polls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/generate":
			if r.Method != http.MethodPost {
				t.Errorf("generate method = %s, want POST", r.Method)
			}
			model, err := readMultipartField(r, "model")
			if err != nil {
				t.Error(err)
			}
			text, err := readMultipartField(r, "text")
			if err != nil {
				t.Error(err)
			}
			transcript, err := readMultipartField(r, "reference_text")
			if err != nil {
				t.Error(err)
			}
			file, _, err := r.FormFile("reference_audio")
			if err != nil {
				t.Error(err)
			} else {
				defer file.Close()
				actualAudio, readErr := io.ReadAll(file)
				if readErr != nil {
					t.Error(readErr)
				}
				if string(actualAudio) != audioData {
					t.Errorf("uploaded audio = %q, want %q", actualAudio, audioData)
				}
			}
			if model != "audio8" || text != "hello" || transcript != "reference" {
				t.Errorf("unexpected inference fields: model=%q text=%q transcript=%q", model, text, transcript)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]string{"call_id": "call-123"})
		case "/result/call-123":
			polls++
			if polls == 1 {
				w.WriteHeader(http.StatusAccepted)
				_, _ = io.WriteString(w, `{"status":"processing"}`)
				return
			}
			w.Header().Set("X-Inference-Seconds", "1.25")
			w.Header().Set("X-Audio-Duration-Seconds", "2.5")
			w.Header().Set("X-GPU-Model", "test-gpu")
			w.Header().Set("X-GPU-Peak-Memory-Allocated-Bytes", "1024")
			w.Header().Set("X-GPU-Peak-Memory-Reserved-Bytes", "2048")
			w.Header().Set("Content-Type", "audio/wav")
			_, _ = io.WriteString(w, "generated audio")
		default:
			http.NotFound(w, r)
		}
	}))
	defer server.Close()

	client := NewInferenceClient(server.URL)
	client.pollInterval = time.Millisecond
	callID, err := client.Submit(context.Background(), storage.GenerationJob{
		Model: "audio8", Text: "hello", ReferenceText: "reference",
	}, []byte(audioData))
	if err != nil {
		t.Fatal(err)
	}
	if callID != "call-123" {
		t.Fatalf("call id = %q, want call-123", callID)
	}

	audio, metrics, err := client.WaitResult(context.Background(), callID)
	if err != nil {
		t.Fatal(err)
	}
	if string(audio) != "generated audio" {
		t.Fatalf("audio = %q, want generated audio", audio)
	}
	if metrics.InferenceSeconds != 1.25 || metrics.AudioDurationSeconds != 2.5 ||
		metrics.GPUModel != "test-gpu" || metrics.GPUPeakMemoryAllocatedBytes != 1024 ||
		metrics.GPUPeakMemoryReservedBytes != 2048 {
		t.Fatalf("unexpected metrics: %+v", metrics)
	}
	if polls != 2 {
		t.Fatalf("result polls = %d, want 2", polls)
	}
}

func TestReadInferenceResultRequiresAllMetrics(t *testing.T) {
	response := &http.Response{
		Header: http.Header{
			"X-Inference-Seconds": {fmt.Sprint(1)},
		},
		Body: io.NopCloser(strings.NewReader("audio")),
	}
	if _, _, err := readInferenceResult(response); err == nil {
		t.Fatal("readInferenceResult accepted a response missing required metrics")
	}
}

func readMultipartField(r *http.Request, name string) (string, error) {
	mediaType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil {
		return "", err
	}
	if mediaType != "multipart/form-data" {
		return "", fmt.Errorf("content type = %q, want multipart/form-data", mediaType)
	}
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return "", err
	}
	return r.FormValue(name), nil
}
