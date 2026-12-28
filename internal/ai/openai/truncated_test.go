package openai

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/tmc/langchaingo/llms"
)

func TestParseSSECutStream(t *testing.T) {
	_, err := parseSSE(context.Background(), strings.NewReader("data: {\"choices\":[{\"delta\":{\"content\":\"half\"}}]}\n\n"), llms.CallOptions{})
	var cut *TruncatedError
	if !errors.As(err, &cut) || cut.PartialText() != "half" {
		t.Fatalf("err = %v", err)
	}
}
