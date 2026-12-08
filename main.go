package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"

	"subtitler/internal/srt"
	"subtitler/internal/translate"
)

type config struct {
	input, output, from, to string
	baseURL, apiKey, model  string
	batch, concurrency      int
	verbose, fresh          bool
	skipAPIKeyPrompt        bool
}

type checkpoint struct {
	SourceBlocks int            `json:"source_blocks"`
	Translations map[int]string `json:"translations"`
}

func main() {
	cfg, err := parseConfig(os.Args[1:], os.Stderr)
	if errors.Is(err, flag.ErrHelp) {
		return
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "subtitler:", err)
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	err = run(ctx, cfg, os.Stderr, func(ctx context.Context) (string, error) {
		return promptAPIKey(ctx, os.Stdin, os.Stderr)
	})
	stop()
	if err != nil {
		fmt.Fprintln(os.Stderr, "subtitler:", err)
		os.Exit(1)
	}
}

func parseConfig(args []string, stderr io.Writer) (config, error) {
	const defaultBaseURL = "https://openrouter.ai/api/v1"
	const defaultModel = "deepseek/deepseek-v4.1-flash-1017"

	var cfg config
	flags := flag.NewFlagSet("subtitler", flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.StringVar(&cfg.input, "in", "", "input SRT file (required)")
	flags.StringVar(&cfg.output, "out", "", "output SRT file (default: <input-basename>.<to>.srt)")
	flags.StringVar(&cfg.from, "from", "auto", "source language")
	flags.StringVar(&cfg.to, "to", "", "target language (required)")
	flags.IntVar(&cfg.batch, "batch", 30, "subtitle blocks per request")
	flags.IntVar(&cfg.concurrency, "concurrency", 4, "maximum parallel requests")
	flags.StringVar(&cfg.baseURL, "base-url", defaultBaseURL, "API base URL (env: SUBT_BASE_URL)")
	flags.StringVar(&cfg.apiKey, "api-key", "", "API key (env: SUBT_API_KEY or OPENROUTER_API_KEY; empty flag disables auth)")
	flags.StringVar(&cfg.model, "model", defaultModel, "model name (env: SUBT_MODEL)")
	flags.BoolVar(&cfg.verbose, "verbose", false, "log per-batch progress")
	flags.BoolVar(&cfg.fresh, "fresh", false, "ignore any existing checkpoint")
	if err := flags.Parse(args); err != nil {
		return cfg, err
	}
	if flags.NArg() != 0 {
		return cfg, fmt.Errorf("unexpected positional arguments: %s", strings.Join(flags.Args(), " "))
	}
	if cfg.input == "" || strings.TrimSpace(cfg.to) == "" {
		return cfg, fmt.Errorf("-in and -to are required (see -help)")
	}
	if cfg.batch < 1 || cfg.concurrency < 1 {
		return cfg, fmt.Errorf("-batch and -concurrency must be positive")
	}
	provided := make(map[string]bool)
	flags.Visit(func(option *flag.Flag) { provided[option.Name] = true })
	dotenv, err := readDotenv(".env")
	if err != nil {
		return cfg, err
	}
	if !provided["base-url"] {
		cfg.baseURL = firstNonEmpty(os.Getenv("SUBT_BASE_URL"), dotenv["SUBT_BASE_URL"], defaultBaseURL)
	}
	if !provided["api-key"] {
		cfg.apiKey = firstNonEmpty(os.Getenv("SUBT_API_KEY"), os.Getenv("OPENROUTER_API_KEY"),
			dotenv["SUBT_API_KEY"], dotenv["OPENROUTER_API_KEY"])
	} else {
		cfg.apiKey = strings.TrimSpace(cfg.apiKey)
		cfg.skipAPIKeyPrompt = cfg.apiKey == ""
	}
	if !provided["model"] {
		cfg.model = firstNonEmpty(os.Getenv("SUBT_MODEL"), dotenv["SUBT_MODEL"], defaultModel)
	}
	if cfg.output == "" {
		cfg.output = strings.TrimSuffix(cfg.input, filepath.Ext(cfg.input)) + "." + cfg.to + ".srt"
	}
	return cfg, nil
}

func firstNonEmpty(values ...string) string {
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func readDotenv(path string) (map[string]string, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read environment configuration: %w", err)
	}
	values := make(map[string]string)
	for _, line := range strings.Split(strings.TrimPrefix(string(data), "\ufeff"), "\n") {
		name, value, assigned := strings.Cut(line, "=")
		if !assigned {
			continue
		}
		name = strings.TrimSpace(name)
		switch name {
		case "SUBT_BASE_URL", "SUBT_MODEL", "SUBT_API_KEY", "OPENROUTER_API_KEY":
			value = strings.TrimSpace(value)
			if len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0] {
				value = value[1 : len(value)-1]
			}
			values[name] = value
		}
	}
	return values, nil
}

func run(ctx context.Context, cfg config, stderr io.Writer, requestKey func(context.Context) (string, error)) error {
	data, err := os.ReadFile(cfg.input)
	if err != nil {
		return err
	}
	blocks, err := srt.Parse(data)
	if err != nil {
		return fmt.Errorf("parse %s: %w", cfg.input, err)
	}

	progressPath := cfg.output + ".progress.json"
	progress := checkpoint{SourceBlocks: len(blocks), Translations: make(map[int]string)}
	if !cfg.fresh {
		loaded, err := loadCheckpoint(progressPath)
		switch {
		case err == nil && loaded.SourceBlocks == len(blocks):
			if loaded.Translations != nil {
				progress = loaded
			}
		case err == nil:
			if cfg.verbose {
				fmt.Fprintln(stderr, "ignoring checkpoint: source block count changed")
			}
		case !errors.Is(err, os.ErrNotExist):
			fmt.Fprintf(stderr, "ignoring checkpoint: %v\n", err)
		}
	}

	var jobs []translate.Job
	for position := range blocks {
		block := &blocks[position]
		if !block.Valid {
			continue
		}
		if text, ok := progress.Translations[position+1]; ok &&
			strings.TrimSpace(text) != "" && !strings.ContainsAny(text, "\r\n") {
			block.Translation = &text
			continue
		}
		text := strings.ReplaceAll(strings.Join(block.Text, " "), "\r", " ")
		jobs = append(jobs, translate.Job{Position: position, Text: text})
	}

	if len(jobs) > 0 && cfg.apiKey == "" && !cfg.skipAPIKeyPrompt && ctx.Err() == nil {
		cfg.apiKey, err = requestKey(ctx)
		if err != nil && ctx.Err() == nil {
			return err
		}
	}

	translator := translate.BatchTranslator{
		Client:    translate.NewClient(cfg.baseURL, cfg.apiKey, cfg.model),
		BatchSize: cfg.batch, Concurrency: cfg.concurrency, From: cfg.from, To: cfg.to,
	}
	var checkpointMu sync.Mutex
	complete := func(batch []translate.Job, translated []string) error {
		checkpointMu.Lock()
		defer checkpointMu.Unlock()
		for offset, job := range batch {
			blocks[job.Position].Translation = &translated[offset]
			progress.Translations[job.Position+1] = translated[offset]
		}
		if err := saveCheckpoint(progressPath, progress); err != nil {
			return err
		}
		if cfg.verbose {
			fmt.Fprintf(stderr, "translated %d block(s), positions %d–%d of %d\n",
				len(batch), batch[0].Position+1, batch[len(batch)-1].Position+1, len(blocks))
		}
		return nil
	}

	err = translator.Translate(ctx, jobs, complete)
	if err == nil && ctx.Err() == nil {
		err = writeAtomic(cfg.output, srt.Write(blocks))
	}
	if ctx.Err() != nil {
		if flushErr := saveCheckpoint(progressPath, progress); flushErr != nil {
			return errors.Join(fmt.Errorf("interrupted: %w", ctx.Err()), flushErr)
		}
		return fmt.Errorf("interrupted; checkpoint saved to %s: %w", progressPath, ctx.Err())
	}
	return err
}

func loadCheckpoint(path string) (checkpoint, error) {
	var progress checkpoint
	data, err := os.ReadFile(path)
	if err != nil {
		return progress, err
	}
	if err := json.Unmarshal(data, &progress); err != nil {
		return progress, fmt.Errorf("decode %s: %w", path, err)
	}
	return progress, nil
}

func saveCheckpoint(path string, progress checkpoint) error {
	data, err := json.Marshal(progress)
	if err != nil {
		return fmt.Errorf("encode checkpoint: %w", err)
	}
	if err := writeAtomic(path, data); err != nil {
		return fmt.Errorf("save checkpoint: %w", err)
	}
	return nil
}

func writeAtomic(path string, data []byte) error {
	temp, err := os.CreateTemp(filepath.Dir(path), ".subtitler-*")
	if err != nil {
		return err
	}
	defer os.Remove(temp.Name())
	_, writeErr := temp.Write(data)
	if err := errors.Join(writeErr, temp.Close()); err != nil {
		return err
	}
	return os.Rename(temp.Name(), path)
}
