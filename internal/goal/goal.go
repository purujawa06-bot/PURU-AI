// Package goal implements explicit /goal state and LLM judging for it.
// Goals are created only by the user via /goal (command or menu); compaction
// never creates, replaces, or clears a goal.
package goal

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/config"
	"github.com/purujawa06-bot/PURU-AI/internal/sqlstore"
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

const nsGoal = "goal"

func dir() string { return filepath.Join(config.DefaultDir(), "goal") }

func dbPath() string { return filepath.Join(dir(), "puru.db") }

// goalInited tracks per-DB-path legacy migration completion (tests move HOME).
var goalInited sync.Map

func goalDB() (*sql.DB, error) {
	db, err := sqlstore.Open(dbPath())
	if err != nil {
		return nil, err
	}
	if _, done := goalInited.Load(dbPath()); !done {
		migrateGoalLegacy(db)
		goalInited.Store(dbPath(), true)
	}
	return db, nil
}

// migrateGoalLegacy imports legacy <id>.json / <id>.txt goal files into
// SQLite once per database path; imported files are renamed to *.migrated.
func migrateGoalLegacy(db *sql.DB) {
	entries, err := os.ReadDir(dir())
	if err != nil {
		return
	}
	key := func(id int64) string { return strconv.FormatInt(id, 10) }
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		idStr := strings.TrimSuffix(e.Name(), ".json")
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil {
			continue
		}
		path := filepath.Join(dir(), e.Name())
		if _, ok, err := sqlstore.KVGet(db, nsGoal, key(id)); err == nil && ok {
			sqlstore.RenameMigrated(path)
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		var s State
		if json.Unmarshal(raw, &s) != nil {
			continue // corrupt: left for the legacy fallback in Load
		}
		s.Objective = normalizeObjective(s.Objective)
		if s.Objective == "" {
			continue
		}
		if s.Status == "" {
			s.Status = StatusActive
		}
		if s.MaxRounds <= 0 {
			s.MaxRounds = config.DefaultGoalMaxRounds
		}
		b, err := json.Marshal(s)
		if err != nil {
			continue
		}
		if err := sqlstore.KVSet(db, nsGoal, key(id), string(b)); err == nil {
			sqlstore.RenameMigrated(path)
		}
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".txt") {
			continue
		}
		idStr := strings.TrimSuffix(e.Name(), ".txt")
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil {
			continue
		}
		path := filepath.Join(dir(), e.Name())
		if _, ok, err := sqlstore.KVGet(db, nsGoal, key(id)); err == nil && ok {
			sqlstore.RenameMigrated(path)
			continue
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		obj := normalizeObjective(string(raw))
		if obj == "" {
			_ = os.Remove(path)
			continue
		}
		s := &State{ID: newID(), Objective: obj, Status: StatusActive, MaxRounds: config.DefaultGoalMaxRounds, UpdatedAt: time.Now().UnixMilli()}
		b, err := json.Marshal(s)
		if err != nil {
			continue
		}
		if err := sqlstore.KVSet(db, nsGoal, key(id), string(b)); err == nil {
			sqlstore.RenameMigrated(path)
		}
	}
}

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
	if db, err := goalDB(); err == nil {
		raw, ok, kerr := sqlstore.KVGet(db, nsGoal, strconv.FormatInt(chatID, 10))
		if kerr != nil {
			return nil, kerr
		}
		if ok {
			var s State
			if err := json.Unmarshal([]byte(raw), &s); err != nil {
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
	}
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
	b, err := json.MarshalIndent(s, "", "  ")
	if err != nil {
		return err
	}
	b = append(b, '\n')
	if db, derr := goalDB(); derr == nil {
		if err := sqlstore.KVSet(db, nsGoal, strconv.FormatInt(chatID, 10), string(b)); err != nil {
			return err
		}
		_ = os.Remove(txtPath(chatID))
		return nil
	}
	if err := os.MkdirAll(dir(), 0o755); err != nil {
		return err
	}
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
	if db, err := goalDB(); err == nil {
		if err := sqlstore.KVDelete(db, nsGoal, strconv.FormatInt(chatID, 10)); err != nil {
			return err
		}
	}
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
	db, err := goalDB()
	if err != nil {
		return 0, err
	}
	keys, err := sqlstore.KVKeys(db, nsGoal)
	if err != nil {
		return 0, err
	}
	reason = strings.TrimSpace(reason)
	paused := 0
	for _, k := range keys {
		chatID, err := strconv.ParseInt(k, 10, 64)
		if err != nil {
			continue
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
