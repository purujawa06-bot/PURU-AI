// Package goal implements LLM-based goal detection, judging, and continuation state.
package goal

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
)

const (
	StatusActive   = "active"
	StatusPaused   = "paused"
	StatusBlocked  = "blocked"
	StatusComplete = "complete"

	MaxObjectiveChars = 4000
)

type State struct {
	ID        string `json:"id"`
	Objective string `json:"objective"`
	Status    string `json:"status"`
	Reason    string `json:"reason,omitempty"`
	Rounds    int    `json:"rounds"`
	MaxRounds int    `json:"max_rounds"`
	Stalls    int    `json:"stalls,omitempty"`
	UpdatedAt int64  `json:"updated_at"`
}

func (s *State) Active() bool   { return s != nil && s.Status == StatusActive }
func (s *State) Paused() bool   { return s != nil && s.Status == StatusPaused }
func (s *State) Complete() bool { return s != nil && s.Status == StatusComplete }

func dir() string { return filepath.Join(config.DefaultDir(), "goal") }

func jsonPath(chatID int64) string {
	return filepath.Join(dir(), strconv.FormatInt(chatID, 10)+".json")
}
func txtPath(chatID int64) string { return filepath.Join(dir(), strconv.FormatInt(chatID, 10)+".txt") }

func newID() string {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(b[:])
}

func normalizeObjective(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if r := []rune(s); len(r) > MaxObjectiveChars {
		s = string(r[:MaxObjectiveChars])
	}
	return s
}

// Load reads goal state for chatID. It migrates legacy .txt files.
func Load(chatID int64) (*State, error) {
	p := jsonPath(chatID)
	b, err := os.ReadFile(p)
	if err == nil {
		var s State
		if err := json.Unmarshal(b, &s); err != nil {
			return nil, err
		}
		s.Objective = normalizeObjective(s.Objective)
		if s.Objective == "" {
			return nil, nil
		}
		if s.Status == "" {
			s.Status = StatusActive
		}
		if s.MaxRounds <= 0 {
			s.MaxRounds = config.DefaultGoalMaxRounds
		}
		return &s, nil
	}
	if !os.IsNotExist(err) {
		return nil, err
	}
	// Legacy migration from <chat>.txt
	tb, terr := os.ReadFile(txtPath(chatID))
	if terr != nil {
		if os.IsNotExist(terr) {
			return nil, nil
		}
		return nil, terr
	}
	obj := normalizeObjective(string(tb))
	if obj == "" {
		_ = os.Remove(txtPath(chatID))
		return nil, nil
	}
	s := &State{
		ID:        newID(),
		Objective: obj,
		Status:    StatusActive,
		Rounds:    0,
		MaxRounds: config.DefaultGoalMaxRounds,
		UpdatedAt: time.Now().UnixMilli(),
	}
	if err := Save(chatID, s); err != nil {
		return s, nil
	}
	_ = os.Remove(txtPath(chatID))
	return s, nil
}

func Save(chatID int64, s *State) error {
	if s == nil || strings.TrimSpace(s.Objective) == "" {
		return Clear(chatID)
	}
	s.Objective = normalizeObjective(s.Objective)
	if s.Status == "" {
		s.Status = StatusActive
	}
	if s.MaxRounds <= 0 {
		s.MaxRounds = config.DefaultGoalMaxRounds
	}
	if s.UpdatedAt == 0 {
		s.UpdatedAt = time.Now().UnixMilli()
	}
	if err := os.MkdirAll(dir(), 0o755); err != nil {
		return err
	}
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	tmp := jsonPath(chatID) + ".tmp"
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		return err
	}
	if err := os.Rename(tmp, jsonPath(chatID)); err != nil {
		return err
	}
	_ = os.Remove(txtPath(chatID))
	return nil
}

func Clear(chatID int64) error {
	if err := os.Remove(jsonPath(chatID)); err != nil && !os.IsNotExist(err) {
		return err
	}
	if err := os.Remove(txtPath(chatID)); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

func NewState(objective string, maxRounds int) *State {
	if maxRounds <= 0 {
		maxRounds = config.DefaultGoalMaxRounds
	}
	if maxRounds > config.MaxGoalMaxRounds {
		maxRounds = config.MaxGoalMaxRounds
	}
	return &State{
		ID:        newID(),
		Objective: normalizeObjective(objective),
		Status:    StatusActive,
		Rounds:    0,
		MaxRounds: maxRounds,
		UpdatedAt: time.Now().UnixMilli(),
	}
}

// PauseAllActive pauses any goal currently marked active. Returns number paused.
// Used on startup to avoid stale active goals after a restart/crash.
func PauseAllActive(reason string) (int, error) {
	d := dir()
	entries, err := os.ReadDir(d)
	if err != nil {
		if os.IsNotExist(err) {
			return 0, nil
		}
		return 0, err
	}
	reason = strings.TrimSpace(reason)
	paused := 0
	seen := map[int64]bool{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		name := e.Name()
		var chatID int64
		var ok bool
		if strings.HasSuffix(name, ".json") {
			idStr := strings.TrimSuffix(name, ".json")
			if idStr == "" || strings.HasSuffix(idStr, ".tmp") {
				continue
			}
			v, err := strconv.ParseInt(idStr, 10, 64)
			if err != nil {
				continue
			}
			chatID = v
			ok = true
		} else if strings.HasSuffix(name, ".txt") {
			idStr := strings.TrimSuffix(name, ".txt")
			if idStr == "" {
				continue
			}
			v, err := strconv.ParseInt(idStr, 10, 64)
			if err != nil {
				continue
			}
			chatID = v
			ok = true
		} else {
			continue
		}
		if ok && seen[chatID] {
			continue
		}
		if ok {
			seen[chatID] = true
		}
		st, err := Load(chatID)
		if err != nil || st == nil {
			continue
		}
		if st.Status != StatusActive {
			continue
		}
		st.Status = StatusPaused
		st.Reason = reason
		st.UpdatedAt = time.Now().UnixMilli()
		if err := Save(chatID, st); err != nil {
			continue
		}
		paused++
	}
	return paused, nil
}
