package memory

import (
	"context"
	"errors"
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

// markedSummary wraps text in the # START / # END markers required from the
// summarizer.
func markedSummary(text string) string {
	return "# START\n" + text + "\n# END"
}

// markedSummaryResponse returns a reply whose content carries text between
// the # START / # END markers (test summaries embed their own markdown
// headings, which normalizeSummary redistributes into sections).
func markedSummaryResponse(text string) *llms.ContentResponse {
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: markedSummary(text)}}}
}

type stubModel struct {
	summary string
	err     error
	prompt  string
	calls   int
}

func (s *stubModel) GenerateContent(ctx context.Context, msgs []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	s.calls++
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
	return markedSummaryResponse(s.summary), nil
}

func (s *stubModel) Call(ctx context.Context, prompt string, options ...llms.CallOption) (string, error) {
	return s.summary, s.err
}

// flakyStubModel fails failLeft times (err when set, else a generic 503),
// invoking onFail on each failure, then returns summary.
type flakyStubModel struct {
	summary  string
	failLeft int
	calls    int
	err      error
	onFail   func()
}

func (s *flakyStubModel) GenerateContent(ctx context.Context, msgs []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	s.calls++
	if s.failLeft > 0 {
		s.failLeft--
		if s.onFail != nil {
			s.onFail()
		}
		if s.err != nil {
			return nil, s.err
		}
		return nil, errors.New("API returned unexpected status code: 503")
	}
	return markedSummaryResponse(s.summary), nil
}

func (s *flakyStubModel) Call(ctx context.Context, prompt string, options ...llms.CallOption) (string, error) {
	return s.summary, nil
}

// scriptedStubModel returns responses[i] on call i+1 (the last response
// repeats once the script is exhausted). Responses are raw content: callers
// include the # START / # END markers when a valid summary is expected.
type scriptedStubModel struct {
	responses []string
	calls     int
}

func (s *scriptedStubModel) GenerateContent(ctx context.Context, msgs []llms.MessageContent, options ...llms.CallOption) (*llms.ContentResponse, error) {
	s.calls++
	i := s.calls - 1
	if i >= len(s.responses) {
		i = len(s.responses) - 1
	}
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: s.responses[i]}}}, nil
}

func (s *scriptedStubModel) Call(ctx context.Context, prompt string, options ...llms.CallOption) (string, error) {
	return "", nil
}

// fastSummaryRetry removes the inter-attempt summarizer delay for a test.
func fastSummaryRetry(t *testing.T) {
	t.Helper()
	old := summaryRetryDelays
	summaryRetryDelays = []time.Duration{0, 0}
	t.Cleanup(func() { summaryRetryDelays = old })
}

const retryTestSummary = "# goal\n- x\n# complete\n- (none)\n# next-move\n- lanjut\n# relevant-file\n- (none)"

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
	// Legacy model output is normalized to the canonical sections.
	for _, sec := range []string{"## Objective", "## Next Move", "bahas topik A", "lanjut topik A"} {
		if !strings.Contains(string(b), sec) {
			t.Fatalf("file harus ringkasan ternormalisasi dengan section %q: %q", sec, b)
		}
	}
	// Latest summary is available for injection into the system prompt.
	got := m.Latest()
	for _, sec := range []string{"## Objective", "## Next Move", "bahas topik A"} {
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
	// Per-call model: a non-nil model overrides Manager.Model for that call
	// only (Manager.Model stays nil), and summaries land per-user.
	stub := &stubModel{summary: "## Objective\n- per-call\n"}
	only, err := m.SummarizeOnlyForUserModel(context.Background(), []*messages.Message{textMsg("user", "x")}, 0, 42, stub)
	if err != nil || !strings.Contains(only, "## Objective") || !strings.Contains(only, "per-call") {
		t.Fatalf("SummarizeOnlyForUserModel: only=%q err=%v", only, err)
	}
	if m.Model != nil {
		t.Fatalf("Manager.Model must not be mutated by a per-call model")
	}
	if entries, _ := os.ReadDir(filepath.Join(ws, "memory", "context", "42")); len(entries) != 0 {
		t.Fatalf("SummarizeOnly must not write files")
	}
	rel, summary, err := m.CompactWithSummaryBudgetForUserModel(context.Background(), []*messages.Message{textMsg("user", "x")}, 0, 42, stub)
	if err != nil {
		t.Fatalf("CompactWithSummaryBudgetForUserModel: %v", err)
	}
	if !strings.HasPrefix(rel, "memory/context/42/") || !strings.Contains(summary, "per-call") {
		t.Fatalf("rel=%q summary=%q", rel, summary)
	}
	if m.Model != nil {
		t.Fatalf("Manager.Model must stay nil after per-call compact")
	}
	if got := m.LatestForUser(42); !strings.Contains(got, "per-call") {
		t.Fatalf("LatestForUser(42) = %q", got)
	}
	if got := m.LatestForUser(43); got != "" {
		t.Fatalf("LatestForUser(43) should be empty, got %q", got)
	}
	if got := m.Latest(); got != "" {
		t.Fatalf("Latest (user 0) must not read per-user dirs, got %q", got)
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

type markedOnlyModel struct{}

func (markedOnlyModel) GenerateContent(context.Context, []llms.MessageContent, ...llms.CallOption) (*llms.ContentResponse, error) {
	return &llms.ContentResponse{Choices: []*llms.ContentChoice{{Content: "Here is the summary:\n# START\n# goal\n- g\n\n# complete\n- c\n\n# next-move\n- n\n\n# relevant-file\n- (none)\n# END\nHope that helps!"}}}, nil
}
func (markedOnlyModel) Call(context.Context, string, ...llms.CallOption) (string, error) {
	return "", nil
}

func TestCompactAcceptsMarkedMarkdown(t *testing.T) {
	ws := t.TempDir()
	m := New(ws)
	m.Model = markedOnlyModel{}
	rel, err := m.Compact(context.Background(), []*messages.Message{textMsg("user", "halo")})
	if err != nil {
		t.Fatalf("Compact: %v", err)
	}
	b, err := os.ReadFile(filepath.Join(ws, filepath.FromSlash(rel)))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(b), "## Objective") || !strings.Contains(string(b), "- g") {
		t.Fatalf("expected normalized summary content, got %q", string(b))
	}
	if strings.Contains(string(b), "Here is the summary") || strings.Contains(string(b), "Hope that helps") {
		t.Fatalf("content outside markers must be ignored: %q", string(b))
	}
}

func TestSummarizeRetriesTransientAPIError(t *testing.T) {
	fastSummaryRetry(t)
	ws := t.TempDir()
	m := New(ws)
	stub := &flakyStubModel{summary: retryTestSummary, failLeft: 2}
	m.Model = stub
	rel, err := m.Compact(context.Background(), []*messages.Message{textMsg("user", "halo")})
	if err != nil {
		t.Fatalf("Compact setelah retry harus berhasil: %v", err)
	}
	if stub.calls != 3 {
		t.Fatalf("calls = %d, want 3 (2 gagal + 1 sukses)", stub.calls)
	}
	if rel == "" {
		t.Fatalf("rel kosong setelah retry sukses")
	}
}

func TestSummarizeRetryExhaustedFailsClosed(t *testing.T) {
	fastSummaryRetry(t)
	ws := t.TempDir()
	m := New(ws)
	stub := &flakyStubModel{summary: retryTestSummary, failLeft: 99}
	m.Model = stub
	if _, err := m.Compact(context.Background(), []*messages.Message{textMsg("user", "halo")}); err == nil {
		t.Fatalf("selalu gagal harus error setelah retry habis")
	}
	if stub.calls != maxSummaryAttempts {
		t.Fatalf("calls = %d, want %d", stub.calls, maxSummaryAttempts)
	}
	if entries, _ := os.ReadDir(m.ContextDir()); len(entries) != 0 {
		t.Fatalf("retry habis tidak boleh menulis file summary")
	}
}

func TestSummarizeRetryCancelledContext(t *testing.T) {
	old := summaryRetryDelays
	summaryRetryDelays = []time.Duration{time.Minute, time.Minute}
	t.Cleanup(func() { summaryRetryDelays = old })

	ws := t.TempDir()
	m := New(ws)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	stub := &flakyStubModel{summary: retryTestSummary, failLeft: 99, onFail: cancel}
	m.Model = stub
	start := time.Now()
	_, err := m.SummarizeOnlyForUser(ctx, []*messages.Message{textMsg("user", "halo")}, 0, 0)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
	if stub.calls != 1 {
		t.Fatalf("calls = %d, want 1 (tidak retry setelah cancel)", stub.calls)
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("cancel harus kembali cepat, took %v", time.Since(start))
	}
}

func TestSummarizeRetriesOverflowWithShorterTranscript(t *testing.T) {
	fastSummaryRetry(t)
	ws := t.TempDir()
	m := New(ws)
	stub := &flakyStubModel{summary: retryTestSummary, failLeft: 1, err: errors.New("context length exceeded: too many tokens")}
	m.Model = stub
	if _, err := m.Compact(context.Background(), []*messages.Message{textMsg("user", "halo")}); err != nil {
		t.Fatalf("overflow harus pulih lewat transcript lebih pendek: %v", err)
	}
	if stub.calls != 2 {
		t.Fatalf("calls = %d, want 2", stub.calls)
	}
}

func TestSummarizeRetriesInvalidFormat(t *testing.T) {
	fastSummaryRetry(t)
	ws := t.TempDir()
	m := New(ws)
	// Attempt 1: prose without markers + nudge junk (invalid). Attempt 2:
	// valid # START/# END marked markdown.
	stub := &scriptedStubModel{responses: []string{"plain junk", "plain junk", markedSummary(retryTestSummary)}}
	m.Model = stub
	only, err := m.SummarizeOnlyForUser(context.Background(), []*messages.Message{textMsg("user", "halo")}, 0, 0)
	if err != nil {
		t.Fatalf("format invalid harus di-retry sampai valid: %v", err)
	}
	if !strings.Contains(only, "## Objective") {
		t.Fatalf("summary retry missing objective: %q", only)
	}
	if stub.calls != 3 {
		t.Fatalf("calls = %d, want 3 (junk, nudge junk, valid marked markdown)", stub.calls)
	}
}

func TestSummarizeRequiresMarkers(t *testing.T) {
	fastSummaryRetry(t)
	ws := t.TempDir()
	m := New(ws)
	stub := &scriptedStubModel{responses: []string{"## Objective\n- prose only, no markers\n\n## Next Move\n- x"}}
	m.Model = stub
	_, err := m.SummarizeOnlyForUser(context.Background(), []*messages.Message{textMsg("user", "halo")}, 0, 0)
	if !errors.Is(err, errInvalidSummary) {
		t.Fatalf("err = %v, want errInvalidSummary", err)
	}
	// Each attempt makes the initial call plus one nudge call.
	if want := maxSummaryAttempts * 2; stub.calls != want {
		t.Fatalf("calls = %d, want %d attempts", stub.calls, want)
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
	if !strings.Contains(full, "[tool-result]") || !strings.Contains(full, "[truncated for summary]") || strings.Contains(full, strings.Repeat("x", 5000)) {
		t.Fatalf("full level should include a wide middle-clipped tool result, got %d chars", len(full))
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

func TestSummaryInstructionObjectiveAndEvidenceRules(t *testing.T) {
	instr := summaryInstruction(true)
	for _, want := range []string{
		"PINNED USER GOAL (verbatim, do not narrow):",
		"explicit user goal set with /goal",
		"derive objective from the conversation",
		"supersedes the old task",
		"Never leave two competing objectives",
		"already truncated",
		"never invent the unseen remainder",
		"# START",
		"# END",
		"Do not call tools",
		"## Objective",
		"## Next Move",
		"roughly 100-200 words",
	} {
		if !strings.Contains(instr, want) {
			t.Fatalf("summary instruction missing %q:\n%s", want, instr)
		}
	}
}

func TestNormalizeSummaryAcceptsLegacyAndPartial(t *testing.T) {
	norm, ok := normalizeSummary("# goal\nx\n# complete\nx\n# next-move\nx\n# relevant-file\nx")
	if !ok {
		t.Fatalf("legacy format should be accepted")
	}
	for _, sec := range []string{"## Objective", "### Completed", "## Next Move", "## Relevant Files"} {
		if !strings.Contains(norm, sec) {
			t.Fatalf("normalized missing %q: %q", sec, norm)
		}
	}
	if _, ok := normalizeSummary("random text"); ok {
		t.Fatalf("random text should not be accepted")
	}
	// Partial new format: missing sections are filled, unknown sections
	// are appended under Important Context.
	norm, ok = normalizeSummary("## Objective\n- y\n\n## Odd Section\n- z\n")
	if !ok {
		t.Fatalf("partial format should be accepted")
	}
	for _, want := range []string{"## Odd Section", "- z"} {
		if !strings.Contains(norm, want) {
			t.Fatalf("normalized missing %q: %q", want, norm)
		}
	}
}
