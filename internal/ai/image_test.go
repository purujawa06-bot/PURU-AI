package ai

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/tmc/langchaingo/llms"
)

type visionStub struct {
	err     error
	content string
	calls   int
	parts   []llms.ContentPart
}

func (s *visionStub) Call(context.Context, string, ...llms.CallOption) (string, error) {
	return "", s.err
}

func (s *visionStub) GenerateContent(_ context.Context, m []llms.MessageContent, _ ...llms.CallOption) (*llms.ContentResponse, error) {
	s.calls++
	s.parts = m[0].Parts
	if s.err != nil {
		return nil, s.err
	}
	content := s.content
	if content == "" {
		content = "Here you go:\n# START\na cat\n# END"
	}
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: content}}}, nil
}

func TestReadImageTool(t *testing.T) {
	ws := t.TempDir()
	img := filepath.Join(ws, "a.png")
	txt := filepath.Join(ws, "a.txt")
	if err := os.WriteFile(img, []byte("\x89PNG\r\n\x1a\n0000"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(txt, []byte("halo"), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(stub *visionStub, path, prompt string) map[string]any {
		a := testAgent(ws)
		a.Client = &retryModel{inner: stub}
		a.Models = nil
		res := mustRunTool(t, BuildTools(a, nil), context.Background(), "read_image", map[string]any{"path": path, "prompt": prompt})
		return resultMap(t, res)
	}

	ok := &visionStub{}
	if m := run(ok, img, "apa ini?"); m["ok"] != true || m["output"] != "a cat" || len(ok.parts) != 2 {
		t.Fatalf("read_image = %v", m)
	}
	noMarkers := &visionStub{content: "a cat without markers"}
	if m := run(noMarkers, img, "apa ini?"); m["ok"] != false {
		t.Fatalf("missing markers must fail: %v", m)
	}
	bad := &visionStub{err: errors.New("model does not support image input")}
	if m := run(bad, img, "apa ini?"); m["ok"] != false || bad.calls != 1 {
		t.Fatalf("unsupported model: %v calls=%d", m, bad.calls)
	}
	none := &visionStub{}
	for _, c := range [][2]string{{txt, "x"}, {img, ""}, {"/etc/hosts", "x"}} {
		if m := run(none, c[0], c[1]); m["ok"] != false {
			t.Fatalf("%v must fail: %v", c, m)
		}
	}
	if none.calls != 0 {
		t.Fatalf("model called for invalid input")
	}
}
