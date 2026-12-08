package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

func promptAPIKey(ctx context.Context, input *os.File, output io.Writer) (key string, err error) {
	restore, err := hideInputEcho(input)
	if err != nil {
		return "", fmt.Errorf("cannot read an API key interactively; use SUBT_API_KEY or set it in .env (use -api-key= for no auth): %w", err)
	}
	defer func() {
		if restoreErr := restore(); restoreErr != nil {
			err = errors.Join(err, fmt.Errorf("restore terminal: %w", restoreErr))
		}
		fmt.Fprintln(output)
	}()

	fmt.Fprint(output, "API key: ")
	type inputResult struct {
		line string
		err  error
	}
	result := make(chan inputResult, 1)
	go func() {
		line, err := bufio.NewReader(input).ReadString('\n')
		result <- inputResult{line: line, err: err}
	}()
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case read := <-result:
		if read.err != nil && !errors.Is(read.err, io.EOF) {
			return "", fmt.Errorf("read API key: %w", read.err)
		}
		key := strings.TrimSpace(read.line)
		if key == "" {
			return "", fmt.Errorf("no API key entered; set SUBT_API_KEY or use -api-key= for no auth")
		}
		return key, nil
	}
}
