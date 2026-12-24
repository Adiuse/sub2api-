package main

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestLoginConfirmationRejectsResidualInput(t *testing.T) {
	for _, input := range []string{"\n", "\r\n", "\n\n", "not ready\n", "READY", "ready\n", "READY \n", "not READY\n"} {
		if err := waitForExplicitLoginConfirmation(t.Context(), strings.NewReader(input), io.Discard); !errors.Is(err, io.EOF) {
			t.Fatalf("%q: expected interrupted confirmation, got %v", input, err)
		}
	}
	for _, input := range []string{"READY\n", "\r\n\nREADY\r\n", "not ready\nREADY\n"} {
		if err := waitForExplicitLoginConfirmation(t.Context(), strings.NewReader(input), io.Discard); err != nil {
			t.Fatalf("%q: expected deliberate confirmation, got %v", input, err)
		}
	}
}

func TestLoginConfirmationWaitsForExplicitToken(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	result := make(chan error, 1)
	go func() { result <- waitForExplicitLoginConfirmation(ctx, reader, io.Discard) }()
	if _, err := io.WriteString(writer, "\r\n\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		t.Fatalf("newline accepted: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	if _, err := io.WriteString(writer, "READY\n"); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-result:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

func TestLoginConfirmationCancellation(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	reader, writer := io.Pipe()
	defer reader.Close()
	defer writer.Close()
	result := make(chan error, 1)
	go func() { result <- waitForExplicitLoginConfirmation(ctx, reader, io.Discard) }()
	if _, err := io.WriteString(writer, "\n"); err != nil {
		t.Fatal(err)
	}
	cancel()
	select {
	case err := <-result:
		if !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
	case <-time.After(time.Second):
		t.Fatal("confirmation did not cancel")
	}
}
