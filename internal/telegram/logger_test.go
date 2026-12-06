package telegram

import (
	"bytes"
	"context"
	"errors"
	"log"
	"strings"
	"testing"
)

func TestTelegoLoggerRedactsTokenAndSuppressesExpected(t *testing.T) {
	var buf bytes.Buffer
	oldOut := log.Writer()
	oldFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() {
		log.SetOutput(oldOut)
		log.SetFlags(oldFlags)
	}()

	l := newTelegoLogger("123456:SECRET_TOKEN_ABC")
	l.Errorf("Execution error getUpdates: request call: %v", context.Canceled)
	l.Errorf("Execution error getUpdates: Post \"https://api.telegram.org/bot123456:SECRET_TOKEN_ABC/getUpdates\": %v", errors.New("context canceled"))

	out := buf.String()
	if strings.Contains(out, "SECRET_TOKEN_ABC") || strings.Contains(out, "123456:SECRET_TOKEN_ABC") {
		t.Fatalf("token leaked in log: %q", out)
	}
	if strings.TrimSpace(out) != "" {
		t.Fatalf("expected canceled errors to be suppressed, got: %q", out)
	}
}

func TestTelegoLoggerLogsRealErrorsRedacted(t *testing.T) {
	var buf bytes.Buffer
	oldOut := log.Writer()
	oldFlags := log.Flags()
	log.SetOutput(&buf)
	log.SetFlags(0)
	defer func() {
		log.SetOutput(oldOut)
		log.SetFlags(oldFlags)
	}()

	l := newTelegoLogger("123456:SECRET_TOKEN_ABC")
	l.Errorf("Execution error sendMessage: %v", errors.New("401 Unauthorized token=123456:SECRET_TOKEN_ABC"))

	out := buf.String()
	if strings.Contains(out, "SECRET_TOKEN_ABC") {
		t.Fatalf("token leaked in log: %q", out)
	}
	if !strings.Contains(out, "401 Unauthorized") {
		t.Fatalf("expected real error to be logged, got: %q", out)
	}
	if strings.Contains(out, "ERROR Execution error") {
		t.Fatalf("should not keep telego ERROR prefix format: %q", out)
	}
}
