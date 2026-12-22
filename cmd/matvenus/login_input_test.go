package main

import (
	"context"
	"io"
	"strings"
	"testing"
)

func TestContractLoginInputStdin(t *testing.T) {
	key, e := readLoginKey(context.Background(), strings.NewReader("key-value\n"))
	if e != nil || key != "key-value" {
		t.Fatal("stdin behavior changed")
	}
}
func TestContractLoginInputInterruption(t *testing.T) {
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	key, e := readLoginKey(ctx, reader)
	if e == nil || e.Exit != 130 || key != "" {
		t.Fatal("interrupted input accepted")
	}
}
