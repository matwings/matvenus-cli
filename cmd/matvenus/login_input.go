package main

import (
	"context"
	"io"
	"strings"

	"github.com/matwings/matvenus-cli/internal/api"
)

func readLoginKey(ctx context.Context, stdin io.Reader) (string, *api.Error) {
	type readResult struct {
		data []byte
		err  error
	}
	result := make(chan readResult, 1)
	go func() {
		data, err := io.ReadAll(io.LimitReader(stdin, 4098))
		result <- readResult{data, err}
	}()
	select {
	case <-ctx.Done():
		return "", api.Local("CLI_INTERRUPTED", "Login input interrupted; saved credential unchanged", 130)
	case read := <-result:
		if (read.err != nil && read.err != io.EOF) || len(read.data) > 4097 {
			return "", api.Local("AUTH_INVALID", "Invalid API Key input", 3)
		}
		key := strings.TrimSpace(string(read.data))
		if key == "" || len(key) > 4096 || strings.ContainsAny(key, " \t\r\n\x00") {
			return "", api.Local("AUTH_INVALID", "Invalid API Key input", 3)
		}
		return key, nil
	}
}
