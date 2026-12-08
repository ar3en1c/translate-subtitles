package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestConfigPrecedence(test *testing.T) {
	test.Chdir(test.TempDir())
	test.Setenv("SUBT_API_KEY", "")
	test.Setenv("SUBT_MODEL", "")
	test.Setenv("SUBT_BASE_URL", "")
	test.Setenv("OPENROUTER_API_KEY", "")
	args := []string{"-in", filepath.Join("subs", "movie.part.srt"), "-to", "fa"}
	cfg, err := parseConfig(args, io.Discard)
	if err != nil {
		test.Fatal(err)
	}
	if cfg.apiKey != "" || cfg.skipAPIKeyPrompt || cfg.model != "deepseek/deepseek-v4.1-flash-1017" ||
		cfg.baseURL != "https://openrouter.ai/api/v1" || cfg.output != filepath.Join("subs", "movie.part.fa.srt") {
		test.Fatalf("unexpected defaults: %+v", cfg)
	}

	dotenv := "\ufeff# local configuration\r\nSUBT_API_KEY=\r\nOPENROUTER_API_KEY=\"file-key=42\"\r\nSUBT_BASE_URL=http://file.example\r\nSUBT_MODEL=file-model\r\n"
	if err := os.WriteFile(".env", []byte(dotenv), 0600); err != nil {
		test.Fatal(err)
	}
	cfg, err = parseConfig(args, io.Discard)
	if err != nil || cfg.apiKey != "file-key=42" || cfg.model != "file-model" || cfg.baseURL != "http://file.example" {
		test.Fatalf("file config = %+v, error %v", cfg, err)
	}

	test.Setenv("OPENROUTER_API_KEY", "env-fallback")
	cfg, err = parseConfig(args, io.Discard)
	if err != nil || cfg.apiKey != "env-fallback" {
		test.Fatalf("environment fallback config = %+v, error %v", cfg, err)
	}
	test.Setenv("SUBT_API_KEY", "env-key")
	test.Setenv("SUBT_MODEL", "env-model")
	test.Setenv("SUBT_BASE_URL", "http://env.example")
	cfg, err = parseConfig(args, io.Discard)
	if err != nil || cfg.apiKey != "env-key" || cfg.model != "env-model" || cfg.baseURL != "http://env.example" {
		test.Fatalf("environment config = %+v, error %v", cfg, err)
	}
	cfg, err = parseConfig(append(args, "-api-key=", "-model", "flag-model", "-base-url", "http://flag.example"), io.Discard)
	if err != nil || cfg.apiKey != "" || !cfg.skipAPIKeyPrompt || cfg.model != "flag-model" || cfg.baseURL != "http://flag.example" {
		test.Fatalf("flag config = %+v, error %v", cfg, err)
	}
}

func TestRunPromptsForMissingKeyOnlyBeforeAPIRequest(test *testing.T) {
	directory := test.TempDir()
	input := filepath.Join(directory, "movie.srt")
	if err := os.WriteFile(input, []byte("1\n00:00:00,000 --> 00:00:01,000\nhello"), 0600); err != nil {
		test.Fatal(err)
	}
	server := httptest.NewServer(http.HandlerFunc(func(response http.ResponseWriter, request *http.Request) {
		if request.Header.Get("Authorization") != "Bearer test-key" {
			test.Error("missing token from prompt")
		}
		writeTranslation(response, "hello")
	}))
	defer server.Close()

	cfg := config{
		input: input, output: filepath.Join(directory, "movie.fa.srt"), from: "auto", to: "fa",
		baseURL: server.URL, model: "test", batch: 30, concurrency: 4,
	}
	promptCount := 0
	requestKey := func(context.Context) (string, error) {
		promptCount++
		return "test-key", nil
	}
	if err := run(test.Context(), cfg, io.Discard, requestKey); err != nil {
		test.Fatal(err)
	}
	if err := run(test.Context(), cfg, io.Discard, requestKey); err != nil {
		test.Fatal(err)
	}
	if promptCount != 1 {
		test.Fatalf("prompted %d times across translation and resume, want 1", promptCount)
	}
}

func TestAPIKeyPromptRejectsNonTerminalInput(test *testing.T) {
	reader, writer, err := os.Pipe()
	if err != nil {
		test.Fatal(err)
	}
	defer reader.Close()
	defer writer.Close()
	if _, err := promptAPIKey(test.Context(), reader, io.Discard); err == nil || !strings.Contains(err.Error(), "SUBT_API_KEY") {
		test.Fatalf("expected configuration guidance for non-terminal input, got %v", err)
	}
}

func TestRunResumesAfterCancellation(t *testing.T) {
	const firstHeader = " 010 \n00:00:01,000 --> 00:00:02,000 "
	const lastHeader = " 010 \n00:00:05,000 --> 00:00:06,000"
	const malformed = "keep me\nverbatim "
	source := firstHeader + "\nfirst line\nsecond line\n\n" + malformed + "\n\n" + lastHeader + "\nlast line"
	dir := t.TempDir()
	input, output := filepath.Join(dir, "movie.srt"), filepath.Join(dir, "movie.fa.srt")
	if err := os.WriteFile(input, []byte("\ufeff"+strings.ReplaceAll(source, "\n", "\r\n")), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := config{input: input, output: output, from: "auto", to: "fa", model: "test", batch: 1, concurrency: 1, skipAPIKeyPrompt: true}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch userMessage(t, r) {
		case "[[1]] first line second line":
			writeTranslation(w, "اول")
		case "[[1]] last line":
			cancel()
			<-r.Context().Done()
		default:
			t.Error("unexpected subtitle in first run")
			http.Error(w, "bad request", http.StatusBadRequest)
		}
	}))
	defer server.Close()
	cfg.baseURL = server.URL
	if err := run(ctx, cfg, io.Discard, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("run error = %v, want context canceled", err)
	}
	progress, err := loadCheckpoint(output + ".progress.json")
	if err != nil || progress.SourceBlocks != 3 || len(progress.Translations) != 1 || progress.Translations[1] != "اول" {
		t.Fatalf("checkpoint = %+v, error %v", progress, err)
	}
	if _, err := os.Stat(output); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("output should not exist yet: %v", err)
	}

	resumeServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := userMessage(t, r); got != "[[1]] last line" {
			t.Errorf("unexpected resume request: %q", got)
		}
		writeTranslation(w, "آخر")
	}))
	defer resumeServer.Close()
	cfg.baseURL = resumeServer.URL
	resumeCtx, stop := context.WithTimeout(context.Background(), 10*time.Second)
	defer stop()
	if err := run(resumeCtx, cfg, io.Discard, nil); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(output)
	want := firstHeader + "\nاول\n\n" + malformed + "\n\n" + lastHeader + "\nآخر"
	if err != nil || string(got) != want {
		t.Fatalf("output = %q, want %q, error %v", got, want, err)
	}
}

func userMessage(t *testing.T, request *http.Request) string {
	t.Helper()
	var body struct {
		Messages []struct{ Content string }
	}
	if err := json.NewDecoder(request.Body).Decode(&body); err != nil || len(body.Messages) != 2 {
		t.Errorf("request messages = %+v, error %v", body, err)
		return ""
	}
	return body.Messages[1].Content
}

func writeTranslation(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"choices":[{"message":{"role":"assistant","content":%q}}]}`, "[[1]] "+text)
}
