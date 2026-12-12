// Package history: lightweight local per-chat history.
//
// Files: ~/.puru/history/{chatID}.json (JSON array of messages).
// No Firebase, no cache TTL complexity — small in-memory map + disk.
// History is NEVER trimmed here; the app layer summarizes it with the model
// into a memory/context/*.md file when the token limit is hit, keeps only
// the last user+assistant exchange, and the newest summary is injected
// into the system prompt.
package history

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/purujawa06-bot/PURU-AI/internal/messages"
	"github.com/purujawa06-bot/PURU-AI/internal/tokens"
)

type Store struct {
	dir string
	mu  sync.Mutex
	mem map[string][]*messages.Message
}

func New(dir string) *Store {
	return &Store{dir: dir, mem: map[string][]*messages.Message{}}
}

func (s *Store) path(chatID int64) string {
	return filepath.Join(s.dir, fmt.Sprintf("%d.json", chatID))
}

func (s *Store) Get(chatID int64) []*messages.Message {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := fmt.Sprint(chatID)
	if m, ok := s.mem[key]; ok {
		return append([]*messages.Message{}, m...)
	}
	raw, err := os.ReadFile(s.path(chatID))
	if err != nil || len(raw) == 0 {
		return nil
	}
	var msgs []*messages.Message
	if json.Unmarshal(raw, &msgs) != nil {
		return nil
	}
	s.mem[key] = msgs
	return append([]*messages.Message{}, msgs...)
}

func (s *Store) Set(chatID int64, msgs []*messages.Message) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	key := fmt.Sprint(chatID)
	cp := append([]*messages.Message{}, msgs...)
	s.mem[key] = cp
	if err := os.MkdirAll(s.dir, 0o755); err != nil {
		return err
	}
	b, err := json.Marshal(cp)
	if err != nil {
		return err
	}
	// Atomic write (tmp + rename) so a crash never leaves corrupt JSON.
	path := s.path(chatID)
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// Clear wipes history totally (used by /clear command).
func (s *Store) Clear(chatID int64) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.mem, fmt.Sprint(chatID))
	if err := os.Remove(s.path(chatID)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// TokenCount estimates stored history size (all roles and tool payloads).
func TokenCount(msgs []*messages.Message) int {
	return tokens.CountConversation(msgs)
}

// TokenCountFull estimates the full request context: rendered system prompt
// + stored history. Used by the compaction trigger and /token so the number
// matches what the model actually receives.
func TokenCountFull(system string, msgs []*messages.Message) int {
	return tokens.CountRequest(system, msgs, "")
}

// DefaultTailTokenBudget is the default recent-tail budget kept after
// compaction when no context-window-derived budget is available.
const DefaultTailTokenBudget = 6000

// KeepRecentTail keeps the newest messages that fit within budget tokens,
// cutting only at user-message boundaries so assistant tool-call/tool-result
// sequences are never split. At least one full user turn is kept when history
// is non-empty. Returns messages in chronological order. When budget <= 0,
// DefaultTailTokenBudget is used.
func KeepRecentTail(msgs []*messages.Message, budget int) []*messages.Message {
	if budget <= 0 {
		budget = DefaultTailTokenBudget
	}
	// Find user-message boundaries (turn starts).
	var starts []int
	for i, m := range msgs {
		if m != nil && messages.IsUser(m) {
			starts = append(starts, i)
		}
	}
	if len(starts) == 0 {
		return nil
	}

	// Walk turns from newest to oldest, accumulating tokens.
	keptStart := starts[len(starts)-1]
	total := 0
	for t := len(starts) - 1; t >= 0; t-- {
		s := starts[t]
		e := len(msgs)
		if t+1 < len(starts) {
			e = starts[t+1]
		}
		turnTokens := 0
		for _, m := range msgs[s:e] {
			if m != nil {
				turnTokens += tokens.CountMessage(m)
			}
		}
		if s == starts[len(starts)-1] {
			// Always keep the newest turn.
			total = turnTokens
			keptStart = s
			continue
		}
		if total+turnTokens > budget {
			break
		}
		total += turnTokens
		keptStart = s
	}

	out := make([]*messages.Message, 0, len(msgs)-keptStart)
	for _, m := range msgs[keptStart:] {
		if m != nil {
			out = append(out, m)
		}
	}
	out = messages.EnsureStartsWithUser(out)
	if len(out) == 0 {
		// Fallback: keep last user message.
		for i := len(msgs) - 1; i >= 0; i-- {
			if msgs[i] != nil && messages.IsUser(msgs[i]) {
				return []*messages.Message{msgs[i]}
			}
		}
	}
	return fitTailToBudget(out, budget)
}

// fitTailToBudget keeps the newest turn (already selected by KeepRecentTail)
// within budget by shortening oversized payloads. KeepRecentTail always keeps
// the newest turn even when it alone exceeds the budget; without this, one
// turn full of large tool outputs would survive every compaction and make the
// compacted history look like it never shrank. Message structure (roles,
// tool-call/tool-result ids and part types) is preserved, so the truncated
// tail stays valid to replay.
func fitTailToBudget(out []*messages.Message, budget int) []*messages.Message {
	// Tiny budgets are only used by tests/callers that want the whole turn.
	if budget < 256 || len(out) == 0 {
		return out
	}
	total := tailTokens(out)
	if total <= budget {
		return out
	}
	for iter := 0; iter < 8 && total > budget; iter++ {
		// Give every message an equal share of the budget. This shortens all
		// oversized payloads in the turn instead of only the single largest
		// one, so a turn full of large tool results can actually fit.
		per := budget / len(out)
		if per < 16 {
			per = 16
		}
		maxChars := per * 3
		if maxChars < 120 {
			maxChars = 120
		}
		changed := false
		for i, m := range out {
			if m == nil || tokens.CountMessage(m) <= per {
				continue
			}
			out[i] = messages.TruncateMessage(m, maxChars)
			changed = true
		}
		if !changed {
			break
		}
		next := tailTokens(out)
		if next >= total {
			break // no measurable progress; leave the turn intact
		}
		total = next
	}
	return out
}

// FitMessagesToBudget shortens oversized payloads until msgs fits budget
// tokens without dropping messages. It is used after appending a checkpoint
// and pinned goal to a compacted tail.
func FitMessagesToBudget(msgs []*messages.Message, budget int) []*messages.Message {
	return fitTailToBudget(msgs, budget)
}

func tailTokens(msgs []*messages.Message) int {
	total := 0
	for _, m := range msgs {
		total += tokens.CountMessage(m)
	}
	return total
}
