package memory

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
)

func textMsg(role, s string) *messages.Message {
	m := &messages.Message{Role: role}
	messages.SetContentString(m, s)
	return m
}

type stubModel struct {
	summary string
	err     error
	prompt  string
}

func (s *stubModel) GenerateContent(ctx context.Context, msgs []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	if s.err != nil {
		return nil, s.err
	}
	for _, m := range msgs {
		for _, p := range m.Parts {
			if t, ok := p.(llms.TextContent); ok {
				s.prompt += t.Text
			}
		}
	}
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: s.summary}}}, nil
}

func (s *stubModel) Call(ctx context.Context, prompt string, options ...llms.CallOption) (string, error) {
	return s.summary, s.err
}

func TestCompactSummarizesToMD(t *testing.T) {
	ws := t.TempDir()
	m := New(ws)
	m.Model = &stubModel{summary: "# goal\n- bahas topik A\n\n# complete\n- (none)\n\n# next-move\n- lanjut topik A\n\n# relevant-file\n- (none)"}
	stored := []*messages.Message{textMsg("user", "halo"), textMsg("assistant", "hai")}
	rel, err := m.Compact(context.Background(), stored)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(rel, "memory/context/") || !strings.HasSuffix(rel, ".md") {
		t.Fatalf("rel = %q", rel)
	}
	b, err := os.ReadFile(filepath.Join(ws, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	for _, sec := range []string{"# goal", "# complete", "# next-move", "# relevant-file"} {
		if !strings.Contains(string(b), sec) {
			t.Fatalf("file harus ringkasan model dengan section %q: %q", sec, b)
		}
	}
	// Latest summary is available for injection into the system prompt.
	got := m.Latest()
	for _, sec := range []string{"# goal", "# complete", "# next-move", "# relevant-file"} {
		if !strings.Contains(got, sec) {
			t.Fatalf("Latest missing %q: %q", sec, got)
		}
	}
	// Kosong → Latest "".
	empty := New(t.TempDir())
	if got := empty.Latest(); got != "" {
		t.Fatalf("Latest kosong = %q", got)
	}
	// MEMORY.md must not be touched by the compactor.
	if _, err := os.Stat(filepath.Join(ws, "memory", "MEMORY.md")); !os.IsNotExist(err) {
		t.Errorf("MEMORY.md tidak boleh ditulis compactor")
	}
}

func TestCompactFailsClosedWithoutModel(t *testing.T) {
	ws := t.TempDir()
	m := New(ws) // Model nil
	if _, err := m.Compact(context.Background(), []*messages.Message{textMsg("user", "x")}); err == nil {
		t.Fatalf("tanpa model harus error (history dipertahankan)")
	}
	if entries, _ := os.ReadDir(m.ContextDir()); len(entries) != 0 {
		t.Fatalf("tanpa model tidak boleh menulis file")
	}
}

func TestCompactEmptyHistory(t *testing.T) {
	ws := t.TempDir()
	m := New(ws)
	m.Model = &stubModel{summary: "# goal\n- x\n# complete\n- (none)\n# next-move\n- (none)\n# relevant-file\n- (none)"}
	if rel, err := m.Compact(context.Background(), nil); err != nil || rel != "" {
		t.Fatalf("rel=%q err=%v", rel, err)
	}
}

func TestCompactPrunesTo20(t *testing.T) {
	ws := t.TempDir()
	m := New(ws)
	m.Model = &stubModel{summary: "# goal\n- baru\n# complete\n- (none)\n# next-move\n- (none)\n# relevant-file\n- (none)"}
	dir := m.ContextDir()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-48 * time.Hour)
	for i := 0; i < 25; i++ {
		p := filepath.Join(dir, "2026-01-01_lama-"+strings.Repeat("a", i%5)+"-"+string(rune('a'+i%26))+".md")
		if err := os.WriteFile(p, []byte("# lama"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(p, old, old.Add(time.Duration(i)*time.Minute)); err != nil {
			t.Fatal(err)
		}
	}
	rel, err := m.Compact(context.Background(), []*messages.Message{textMsg("user", "x")})
	if err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != MaxSummaries {
		t.Fatalf("files = %d, want %d", len(entries), MaxSummaries)
	}
	if _, err := os.Stat(filepath.Join(ws, filepath.FromSlash(rel))); err != nil {
		t.Fatalf("file baru harus dipertahankan: %v", err)
	}
}

func TestContextFilenameIsDateTimeOnly(t *testing.T) {
	ws := t.TempDir()
	m := New(ws)
	m.Model = &stubModel{summary: "# goal\n- x\n# complete\n- (none)\n# next-move\n- (none)\n# relevant-file\n- (none)"}
	rel, err := m.Compact(context.Background(), []*messages.Message{textMsg("user", "halo")})
	if err != nil {
		t.Fatal(err)
	}
	name := strings.TrimPrefix(rel, "memory/context/")
	ok, err := filepath.Match("????-??-??_??-??-??.md", name)
	if err != nil || !ok {
		t.Fatalf("nama file harus tanggal+jam saja (YYYY-MM-DD_HH-MM-SS.md), got %q", rel)
	}
}

type reasoningOnlyModel struct{}

func (reasoningOnlyModel) GenerateContent(context.Context, []llms.MessageContent, ...llms.CallOption) (*llms.ContentResponse, error) {
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: "", ReasoningContent: "# goal\n- g\n\n# complete\n- c\n\n# next-move\n- n\n\n# relevant-file\n- (none)"}}}, nil
}
func (reasoningOnlyModel) Call(context.Context, string, ...llms.CallOption) (string, error) {
	return "", nil
}

func TestCompactFallsBackToReasoningContent(t *testing.T) {
	ws := t.TempDir()
	m := New(ws)
	m.Model = reasoningOnlyModel{}
	rel, err := m.Compact(context.Background(), []*messages.Message{textMsg("user", "halo")})
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(ws, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "# goal") {
		t.Fatalf("expected summary content, got %q", string(b))
	}
}

func TestBuildTranscriptPinsGoalAndPrevSummary(t *testing.T) {
	msgs := BuildTranscript(TranscriptInput{
		Goal:        "buat laporan",
		PrevSummary: "## Objective\n- lama\n\n## Requirements\n- (none)\n\n## Decisions\n- (none)\n\n## Work State\n### Completed\n- (none)\n### Active\n- (none)\n### Blocked\n- (none)\n\n## Next Move\n1. (none)\n\n## Relevant Files\n- (none)\n\n## Important Context\n- (none)",
		History:     nil,
		UserMessage: "lanjut",
		Injected:    []string{"catatan"},
		Response:    nil,
	})
	if len(msgs) < 4 {
		t.Fatalf("unexpected len=%d", len(msgs))
	}
	if !strings.Contains(msgs[0].Text(), "PINNED USER GOAL") || !strings.Contains(msgs[0].Text(), "buat laporan") {
		t.Fatalf("goal missing: %q", msgs[0].Text())
	}
	if !strings.Contains(msgs[1].Text(), "PREVIOUS SUMMARY") {
		t.Fatalf("prev summary missing: %q", msgs[1].Text())
	}
}

func TestHistoryTextLevelDropsToolOutputs(t *testing.T) {
	call := messages.Part{}
	call.Set("type", "tool-call")
	call.Set("toolName", "read_file")
	call.Set("input", map[string]any{"path": "a.txt"})
	result := messages.Part{}
	result.Set("type", "tool-result")
	result.Set("output", map[string]any{"type": "text", "value": strings.Repeat("x", 20000)})
	m := &messages.Message{Role: "assistant"}
	messages.SetContentParts(m, []messages.Part{call, result})

	full := historyTextLevel([]*messages.Message{m}, transcriptFull, 0)
	if !strings.Contains(full, "[tool-result]") || strings.Contains(full, strings.Repeat("x", 2000)) {
		t.Fatalf("full level should include a clipped tool result, got %d chars", len(full))
	}
	dropped := historyTextLevel([]*messages.Message{m}, transcriptDropTools, 0)
	if !strings.Contains(dropped, "[omitted for summary]") {
		t.Fatalf("drop-tools level should mark the omission: %q", dropped)
	}
	userOnly := historyTextLevel([]*messages.Message{m}, transcriptUserOnly, 0)
	if strings.Contains(userOnly, "tool") {
		t.Fatalf("user-only level should not include tool details: %q", userOnly)
	}
}

func TestSummaryHasRequiredHeadingsAcceptsLegacy(t *testing.T) {
	if !summaryHasRequiredHeadings("# goal\nx\n# complete\nx\n# next-move\nx\n# relevant-file\nx") {
		t.Fatalf("legacy format should be accepted")
	}
	if summaryHasRequiredHeadings("random text") {
		t.Fatalf("random text should not be accepted")
	}
}
