package ai

import "sync"

var (
	pendingPromptMu sync.Mutex
	pendingPrompts  = map[int64][]string{}
)

// EnqueueInjectedUserPrompt queues a user prompt for injection into an active
// agent loop. The prompt is drained at the next Plan boundary.
func EnqueueInjectedUserPrompt(chatKey int64, text string) {
	if chatKey == 0 || text == "" {
		return
	}
	pendingPromptMu.Lock()
	pendingPrompts[chatKey] = append(pendingPrompts[chatKey], text)
	pendingPromptMu.Unlock()
}

// DrainInjectedUserPrompts returns and clears queued injected prompts.
func DrainInjectedUserPrompts(chatKey int64) []string {
	if chatKey == 0 {
		return nil
	}
	pendingPromptMu.Lock()
	msgs := pendingPrompts[chatKey]
	if len(msgs) > 0 {
		delete(pendingPrompts, chatKey)
	}
	pendingPromptMu.Unlock()
	return msgs
}

// PeekInjectedUserPrompts reports whether there are queued injected prompts.
func PeekInjectedUserPrompts(chatKey int64) bool {
	if chatKey == 0 {
		return false
	}
	pendingPromptMu.Lock()
	n := len(pendingPrompts[chatKey])
	pendingPromptMu.Unlock()
	return n > 0
}
