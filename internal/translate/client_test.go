package translate

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func reply(w http.ResponseWriter, content string) {
	var body chatResponse
	body.Choices = append(body.Choices, struct {
		Message Message `json:"message"`
	}{Message: Message{Role: "assistant", Content: content}})
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func TestChatRequestAndRetries(t *testing.T) {
	for _, scenario := range []string{"success", "429 then success", "count mismatch then success"} {
		t.Run(scenario, func(t *testing.T) {
			var attempts atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/custom/v1/chat/completions" {
					t.Errorf("request: %s %s", r.Method, r.URL.Path)
				}
				if r.Header.Get("Authorization") != "Bearer token" || r.Header.Get("Content-Type") != "application/json" {
					t.Error("unexpected request headers")
				}
				var request chatRequest
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					t.Errorf("decode request: %v", err)
					http.Error(w, "bad payload", http.StatusBadRequest)
					return
				}
				if request.Model != "provider/model" || request.Temperature != 0.2 || len(request.Messages) != 2 {
					t.Errorf("unexpected request: %+v", request)
				} else if request.Messages[0].Role != "system" ||
					!strings.Contains(request.Messages[0].Content, "Translate from en to fa.") ||
					request.Messages[1] != (Message{Role: "user", Content: "[[1]] hello world\n[[2]] <i>bye</i>"}) {
					t.Errorf("unexpected messages: %+v", request.Messages)
				}
				attempt := attempts.Add(1)
				switch {
				case attempt == 1 && scenario == "429 then success":
					http.Error(w, "busy", http.StatusTooManyRequests)
				case attempt == 1 && scenario == "count mismatch then success":
					reply(w, "[[1]] سلام")
				default:
					reply(w, "[[1]] سلام\n[[2]] <i>خداحافظ</i>")
				}
			}))
			defer server.Close()
			var delays []time.Duration
			translator := BatchTranslator{
				Client: NewClient(server.URL+"/custom/v1/", "token", "provider/model"),
				From:   "en", To: "fa",
				wait: func(_ context.Context, delay time.Duration) error {
					delays = append(delays, delay)
					return nil
				},
			}
			translated, err := translator.tryBatch(context.Background(),
				[]Job{{Text: "hello world"}, {Text: "<i>bye</i>"}})
			if err != nil || !slices.Equal(translated, []string{"سلام", "<i>خداحافظ</i>"}) {
				t.Fatalf("translation = %q, error %v", translated, err)
			}
			if scenario == "success" {
				if attempts.Load() != 1 || len(delays) != 0 {
					t.Fatalf("unnecessary retry: %v", delays)
				}
			} else if attempts.Load() != 2 || !slices.Equal(delays, []time.Duration{time.Second}) {
				t.Fatalf("attempts = %d, delays = %v", attempts.Load(), delays)
			}
		})
	}
}

func TestFailedBatchSplitsAndCommitsSuccessfulHalf(t *testing.T) {
	var attempts atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		attempts.Add(1)
		var request chatRequest
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode request: %v", err)
			return
		}
		if len(request.Messages) == 2 && request.Messages[1].Content == "[[1]] good" {
			reply(w, "[[1]] works")
		} else {
			http.Error(w, "no translation", http.StatusBadRequest)
		}
	}))
	defer server.Close()

	var delays []time.Duration
	translator := BatchTranslator{
		Client: NewClient(server.URL, "", "test"), From: "auto", To: "en",
		BatchSize: 2, Concurrency: 1,
		wait: func(_ context.Context, delay time.Duration) error {
			delays = append(delays, delay)
			return nil
		},
	}
	jobs := []Job{{Position: 2, Text: "good"}, {Position: 6, Text: "bad"}}
	committed := make(map[int]string)
	err := translator.Translate(context.Background(), jobs, func(batch []Job, text []string) error {
		for index, job := range batch {
			committed[job.Position] = text[index]
		}
		return nil
	})
	if err == nil || !strings.Contains(err.Error(), "block position 7 failed after two attempts") {
		t.Fatalf("unexpected error: %v", err)
	}
	if attempts.Load() != 8 || !slices.Equal(delays, []time.Duration{
		time.Second, 2 * time.Second, 4 * time.Second, 8 * time.Second, time.Second,
	}) {
		t.Fatalf("attempts = %d, delays = %v", attempts.Load(), delays)
	}
	if len(committed) != 1 || committed[2] != "works" {
		t.Fatalf("committed %v", committed)
	}
}
