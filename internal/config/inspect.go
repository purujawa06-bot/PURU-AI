// Config inspection and normalization.
//
// Inspect reports unknown keys, legacy keys, and format issues without
// mutating the config. Normalize rewrites the config into a single canonical
// format while preserving backward-compatible loading.
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"strings"
)

// Report describes config format issues found by Inspect.
type Report struct {
	// Unknown keys are present in JSON but not recognized by PURU-AI.
	// They are ignored at load time, so they usually indicate typos.
	Unknown []string
	// Legacy keys/formats are accepted for backward compatibility but should
	// be migrated to the canonical format.
	Legacy []string
}

// HasIssues reports whether check/doctor should treat the report as a problem.
func (r Report) HasIssues() bool {
	return len(r.Unknown) > 0 || len(r.Legacy) > 0
}

// Messages returns human-readable issue lines.
func (r Report) Messages() []string {
	out := make([]string, 0, len(r.Unknown)+len(r.Legacy))
	for _, k := range r.Unknown {
		out = append(out, fmt.Sprintf("unknown config key %q (ignored at load; check spelling)", k))
	}
	for _, k := range r.Legacy {
		out = append(out, fmt.Sprintf("legacy config format %q (accepted; run `puru config normalize --write`)", k))
	}
	return out
}

// NormalizeOptions controls Normalize behavior.
type NormalizeOptions struct {
	// DropUnknown removes unknown keys. Default false: unknown keys are
	// preserved and reported so users can fix typos intentionally.
	DropUnknown bool
}

// Inspect parses raw config JSON and reports unknown/legacy keys.
func Inspect(raw []byte) (Report, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		return Report{}, fmt.Errorf("config is not valid JSON: %w", err)
	}
	var r Report
	inspectRoot(root, &r)
	sort.Strings(r.Unknown)
	sort.Strings(r.Legacy)
	return r, nil
}

// Normalize rewrites raw config JSON into canonical format. It preserves
// unknown keys by default (DropUnknown=false). It normalizes the model block:
// models become object entries, model.model legacy field becomes default,
// alias/apikey spellings become name/api_key, and defaults are filled.
func Normalize(raw []byte, opts NormalizeOptions) ([]byte, error) {
	var root map[string]json.RawMessage
	if err := json.Unmarshal(raw, &root); err != nil {
		return nil, fmt.Errorf("config is not valid JSON: %w", err)
	}
	if modelRaw, ok := root["model"]; ok {
		normalized, err := normalizeModelRaw(modelRaw, opts)
		if err != nil {
			return nil, err
		}
		root["model"] = normalized
	}
	if wsRaw, ok := root["web_search"]; ok {
		normalized, err := normalizeWebSearchRaw(wsRaw, opts)
		if err != nil {
			return nil, err
		}
		root["web_search"] = normalized
	}
	if compRaw, ok := root["compaction"]; ok {
		normalized, err := normalizeCompactionRaw(compRaw, opts)
		if err != nil {
			return nil, err
		}
		root["compaction"] = normalized
		delete(root, "history_token_limit")
	} else if _, hasLegacy := root["history_token_limit"]; hasLegacy {
		comp, err := migrateLegacyHistoryLimit(root)
		if err != nil {
			return nil, err
		}
		root["compaction"] = comp
		delete(root, "history_token_limit")
	}
	if langRaw, ok := root["lang"]; ok {
		normalized, err := normalizeLangRaw(langRaw)
		if err != nil {
			return nil, err
		}
		root["lang"] = normalized
	}
	if goalRaw, ok := root["goal"]; ok {
		normalized, err := normalizeGoalRaw(goalRaw, opts)
		if err != nil {
			return nil, err
		}
		root["goal"] = normalized
	}
	if updRaw, ok := root["update"]; ok {
		normalized, err := normalizeUpdateRaw(updRaw, opts)
		if err != nil {
			return nil, err
		}
		root["update"] = normalized
	}
	if opts.DropUnknown {
		dropUnknownRoot(root)
	}
	// Marshal with stable indentation. Go's json marshals map keys
	// alphabetically; this is acceptable for canonical normalized output.
	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, err
	}
	out = append(out, '\n')
	return out, nil
}

var knownRootKeys = map[string]bool{
	"telegram_bot_token":     true,
	"telegram_allowed_users": true,
	"model":                  true,
	"workspace":              true,
	"restrict_workspace":     true,
	"max_iterations":         true,
	"history_token_limit":    true, // legacy, accepted
	"compaction":             true,
	"host":                   true,
	"port":                   true,
	"tools_preview":          true,
	"loop_delay_seconds":     true,
	"exec_memory_mb":         true,
	"skills_mode":            true,
	"skills_allow":           true,
	"timezone":               true,
	"lang":                   true,
	"goal":                   true,
	"update":                 true,
	"web_search":             true,
}

var knownCompactionKeys = map[string]bool{
	"auto":               true,
	"background":         true,
	"buffer_percent":     true,
	"buffer_min_tokens":  true,
	"keep_tokens":        true,
	"model":              true,
	"compact_at_percent": true, // legacy
	"keep_percent":       true, // legacy
}

var knownGoalKeys = map[string]bool{
	"enabled":    true,
	"max_rounds": true,
	"max_stalls": true,
	"model":      true,
}

var knownUpdateKeys = map[string]bool{
	"enabled":              true,
	"repo":                 true,
	"channel":              true,
	"auto_check":           true,
	"check_interval_hours": true,
	"auto_install":         true,
}

var knownModelKeys = map[string]bool{
	"provider":     true,
	"base_url":     true,
	"api_key":      true,
	"model":        true, // legacy but known
	"default":      true,
	"temperature":  true,
	"tools_method": true,
	"models":       true,
}

var knownModelEntryKeys = map[string]bool{
	"name":           true,
	"alias":          true, // legacy
	"provider":       true,
	"model":          true,
	"base_url":       true,
	"api_key":        true,
	"apikey":         true, // legacy
	"tools_method":   true,
	"context_window": true,
}

var knownWebSearchKeys = map[string]bool{
	"aistudio": true,
	"exa":      true,
}

var knownAIStudioKeys = map[string]bool{
	"active":  true,
	"model":   true,
	"api_key": true,
	"apikey":  true, // legacy spelling
}

var knownExaKeys = map[string]bool{
	"active":  true,
	"api_key": true,
	"apikey":  true, // legacy spelling
}

func inspectRoot(root map[string]json.RawMessage, r *Report) {
	for k := range root {
		if !knownRootKeys[k] {
			r.Unknown = append(r.Unknown, k)
		}
	}
	if raw, ok := root["lang"]; ok {
		inspectLang(raw, r)
	}
	if raw, ok := root["model"]; ok {
		inspectModel(raw, r)
	}
	if raw, ok := root["web_search"]; ok {
		inspectWebSearch(raw, r)
	}
	if raw, ok := root["compaction"]; ok {
		inspectCompaction(raw, r)
	}
	if raw, ok := root["goal"]; ok {
		inspectGoal(raw, r)
	}
	if raw, ok := root["update"]; ok {
		inspectUpdate(raw, r)
	}
	inspectHistoryBudget(root, r)
}

func inspectLang(raw json.RawMessage, r *Report) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		r.Legacy = append(r.Legacy, "lang (invalid)")
		return
	}
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "", "en", "id", "indonesia", "id-id", "in":
	default:
		r.Legacy = append(r.Legacy, fmt.Sprintf("lang=%q (supported: en, id)", s))
	}
}

func inspectHistoryBudget(root map[string]json.RawMessage, r *Report) {
	if _, ok := root["history_token_limit"]; ok {
		r.Legacy = append(r.Legacy, "history_token_limit (use compaction.buffer_percent/keep_tokens; run `puru config normalize --write`)")
	}
}

func inspectCompaction(raw json.RawMessage, r *Report) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	for k := range m {
		if !knownCompactionKeys[k] {
			r.Unknown = append(r.Unknown, "compaction."+k)
		}
	}
	compactAt := 0
	keep := 0
	if v, ok := m["compact_at_percent"]; ok {
		r.Legacy = append(r.Legacy, "compaction.compact_at_percent (legacy; use compaction.buffer_percent; run `puru config normalize --write`)")
		if err := json.Unmarshal(v, &compactAt); err != nil {
			r.Legacy = append(r.Legacy, "compaction.compact_at_percent (invalid)")
		}
	}
	if v, ok := m["keep_percent"]; ok {
		r.Legacy = append(r.Legacy, "compaction.keep_percent (legacy; use compaction.keep_tokens; run `puru config normalize --write`)")
		if err := json.Unmarshal(v, &keep); err != nil {
			r.Legacy = append(r.Legacy, "compaction.keep_percent (invalid)")
		}
	}
	if compactAt < 0 || compactAt > 100 {
		r.Legacy = append(r.Legacy, "compaction.compact_at_percent (out of range 1-95)")
	} else if compactAt > 95 {
		r.Legacy = append(r.Legacy, "compaction.compact_at_percent (>95 leaves little room for model output)")
	}
	if keep < 0 || keep > 100 {
		r.Legacy = append(r.Legacy, "compaction.keep_percent (out of range 1-94)")
	}
	if compactAt > 0 && keep > 0 && keep >= compactAt {
		r.Legacy = append(r.Legacy, "compaction.keep_percent (must be less than compact_at_percent)")
	}
	if v, ok := m["buffer_percent"]; ok {
		var f float64
		if err := json.Unmarshal(v, &f); err != nil || !(f > 0 && f < 100) {
			r.Legacy = append(r.Legacy, "compaction.buffer_percent (invalid; expected >0 and <100, range 1-99)")
		}
	}
	if v, ok := m["buffer_min_tokens"]; ok {
		var n int
		if err := json.Unmarshal(v, &n); err != nil || n < 0 || n > 1000000 {
			r.Legacy = append(r.Legacy, "compaction.buffer_min_tokens (invalid; expected >=0 and <=1000000)")
		}
	}
	if v, ok := m["keep_tokens"]; ok {
		var n int
		if err := json.Unmarshal(v, &n); err != nil || n < 0 || n > 1000000 {
			r.Legacy = append(r.Legacy, "compaction.keep_tokens (invalid; expected >=0 and <=1000000)")
		}
	}
	if v, ok := m["model"]; ok {
		var s string
		if err := json.Unmarshal(v, &s); err != nil {
			r.Legacy = append(r.Legacy, "compaction.model (invalid; expected string)")
		}
	}
	for _, k := range []string{"auto", "background"} {
		if v, ok := m[k]; ok {
			var b bool
			if err := json.Unmarshal(v, &b); err != nil {
				r.Legacy = append(r.Legacy, "compaction."+k+" (invalid; expected bool)")
			}
		}
	}
}

func inspectGoal(raw json.RawMessage, r *Report) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	for k := range m {
		if !knownGoalKeys[k] {
			r.Unknown = append(r.Unknown, "goal."+k)
		}
	}
	if v, ok := m["max_rounds"]; ok {
		var n int
		if err := json.Unmarshal(v, &n); err != nil || n < 0 || n > MaxGoalMaxRounds {
			r.Legacy = append(r.Legacy, "goal.max_rounds (invalid; expected 1-50)")
		}
	}
	if v, ok := m["max_stalls"]; ok {
		var n int
		if err := json.Unmarshal(v, &n); err != nil || n < 0 {
			r.Legacy = append(r.Legacy, "goal.max_stalls (invalid; expected >=1)")
		}
	}
}

func inspectUpdate(raw json.RawMessage, r *Report) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	for k := range m {
		if !knownUpdateKeys[k] {
			r.Unknown = append(r.Unknown, "update."+k)
		}
	}
	if v, ok := m["check_interval_hours"]; ok {
		var n int
		if err := json.Unmarshal(v, &n); err != nil || n < 0 {
			r.Legacy = append(r.Legacy, "update.check_interval_hours (invalid)")
		}
	}
}

func inspectModel(raw json.RawMessage, r *Report) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	for k := range m {
		if !knownModelKeys[k] {
			r.Unknown = append(r.Unknown, "model."+k)
		}
	}
	if _, ok := m["model"]; ok {
		// legacy single-model field; canonical uses default + models[].model
		r.Legacy = append(r.Legacy, "model.model")
	}
	if modelsRaw, ok := m["models"]; ok {
		inspectModels(modelsRaw, r)
	}
}

func inspectModels(raw json.RawMessage, r *Report) {
	var arr []json.RawMessage
	if err := json.Unmarshal(raw, &arr); err != nil {
		return
	}
	for i, entryRaw := range arr {
		var s string
		if err := json.Unmarshal(entryRaw, &s); err == nil {
			r.Legacy = append(r.Legacy, fmt.Sprintf("model.models[%d] (string shorthand)", i))
			continue
		}
		var m map[string]json.RawMessage
		if err := json.Unmarshal(entryRaw, &m); err != nil {
			continue
		}
		for k := range m {
			if !knownModelEntryKeys[k] {
				r.Unknown = append(r.Unknown, fmt.Sprintf("model.models[%d].%s", i, k))
			}
		}
		if _, ok := m["alias"]; ok {
			r.Legacy = append(r.Legacy, fmt.Sprintf("model.models[%d].alias", i))
		}
		if _, ok := m["apikey"]; ok {
			r.Legacy = append(r.Legacy, fmt.Sprintf("model.models[%d].apikey", i))
		}
		if cwRaw, ok := m["context_window"]; ok {
			var cw int
			if err := json.Unmarshal(cwRaw, &cw); err == nil && cw < 0 {
				r.Legacy = append(r.Legacy, fmt.Sprintf("model.models[%d].context_window (negative)", i))
			}
		}
	}
}

func inspectWebSearch(raw json.RawMessage, r *Report) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	for k := range m {
		if !knownWebSearchKeys[k] {
			r.Unknown = append(r.Unknown, "web_search."+k)
		}
	}
	if v, ok := m["aistudio"]; ok {
		inspectWebSearchProvider(v, "web_search.aistudio", knownAIStudioKeys, r)
	}
	if v, ok := m["exa"]; ok {
		inspectWebSearchProvider(v, "web_search.exa", knownExaKeys, r)
	}
}

func inspectWebSearchProvider(raw json.RawMessage, prefix string, known map[string]bool, r *Report) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return
	}
	for k := range m {
		if !known[k] {
			r.Unknown = append(r.Unknown, prefix+"."+k)
		}
	}
	if _, ok := m["apikey"]; ok {
		r.Legacy = append(r.Legacy, prefix+".apikey")
	}
}

func dropUnknownRoot(root map[string]json.RawMessage) {
	for k := range root {
		if !knownRootKeys[k] {
			delete(root, k)
		}
	}
	if raw, ok := root["model"]; ok {
		if normalized, err := dropUnknownModel(raw); err == nil {
			root["model"] = normalized
		}
	}
	if raw, ok := root["web_search"]; ok {
		if normalized, err := dropUnknownWebSearch(raw); err == nil {
			root["web_search"] = normalized
		}
	}
	if raw, ok := root["compaction"]; ok {
		if normalized, err := dropUnknownCompaction(raw); err == nil {
			root["compaction"] = normalized
		}
	}
	if raw, ok := root["goal"]; ok {
		if normalized, err := dropUnknownGoal(raw); err == nil {
			root["goal"] = normalized
		}
	}
	if raw, ok := root["update"]; ok {
		if normalized, err := dropUnknownUpdate(raw); err == nil {
			root["update"] = normalized
		}
	}
}

func dropUnknownModel(raw json.RawMessage) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	for k := range m {
		if !knownModelKeys[k] {
			delete(m, k)
		}
	}
	if modelsRaw, ok := m["models"]; ok {
		var arr []json.RawMessage
		if err := json.Unmarshal(modelsRaw, &arr); err == nil {
			for i, e := range arr {
				var em map[string]json.RawMessage
				if err := json.Unmarshal(e, &em); err != nil {
					continue
				}
				for k := range em {
					if !knownModelEntryKeys[k] {
						delete(em, k)
					}
				}
				b, err := json.Marshal(em)
				if err == nil {
					arr[i] = b
				}
			}
			b, err := json.Marshal(arr)
			if err == nil {
				m["models"] = b
			}
		}
	}
	return json.Marshal(m)
}

func dropUnknownWebSearch(raw json.RawMessage) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	for k := range m {
		if !knownWebSearchKeys[k] {
			delete(m, k)
		}
	}
	for _, p := range []struct {
		key   string
		known map[string]bool
	}{{"aistudio", knownAIStudioKeys}, {"exa", knownExaKeys}} {
		v, ok := m[p.key]
		if !ok {
			continue
		}
		var pm map[string]json.RawMessage
		if err := json.Unmarshal(v, &pm); err != nil {
			continue
		}
		for k := range pm {
			if !p.known[k] {
				delete(pm, k)
			}
		}
		b, err := json.Marshal(pm)
		if err == nil {
			m[p.key] = b
		}
	}
	return json.Marshal(m)
}

func normalizeWebSearchRaw(raw json.RawMessage, opts NormalizeOptions) (json.RawMessage, error) {
	var ws WebSearchConfig
	if err := json.Unmarshal(raw, &ws); err != nil {
		return nil, fmt.Errorf("web_search: %w", err)
	}
	b, err := json.Marshal(ws)
	if err != nil {
		return nil, err
	}
	if !opts.DropUnknown {
		b, err = mergeUnknownJSON(raw, b, knownWebSearchKeys, map[string]map[string]bool{
			"aistudio": knownAIStudioKeys,
			"exa":      knownExaKeys,
		})
		if err != nil {
			return nil, err
		}
	}
	return b, nil
}

func normalizeCompactionRaw(raw json.RawMessage, opts NormalizeOptions) (json.RawMessage, error) {
	var c CompactionConfig
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("compaction: %w", err)
	}
	var rawMap map[string]json.RawMessage
	_ = json.Unmarshal(raw, &rawMap)
	_, hasCompactAt := rawMap["compact_at_percent"]
	_, hasKeepPercent := rawMap["keep_percent"]

	// Validate legacy percents that are present; never invent them when absent.
	compactAt := c.CompactAtPercent
	if compactAt > 95 {
		compactAt = 95
	}
	effectiveCompactAt := compactAt
	if effectiveCompactAt <= 0 {
		effectiveCompactAt = DefaultCompactAtPercent
	}
	if c.KeepPercent > 0 && c.KeepPercent >= effectiveCompactAt {
		c.KeepPercent = effectiveCompactAt / 5
		if c.KeepPercent < 1 {
			c.KeepPercent = 1
		}
	}
	c.CompactAtPercent = compactAt

	// Canonical new fields, filled with defaults when absent.
	if c.Auto == nil {
		t := true
		c.Auto = &t
	}
	if c.Background == nil {
		t := true
		c.Background = &t
	}
	if c.BufferPercent == nil {
		bp := DefaultCompactionBufferPercent
		if hasCompactAt && compactAt > 0 {
			bp = float64(100 - compactAt)
		}
		c.BufferPercent = &bp
	} else {
		bp := *c.BufferPercent
		if bp <= 0 {
			bp = 1
		} else if bp >= 100 {
			bp = 99
		}
		c.BufferPercent = &bp
	}
	if c.BufferMinTokens == nil {
		v := DefaultCompactionBufferMinTokens
		c.BufferMinTokens = &v
	} else if *c.BufferMinTokens < 0 {
		v := 0
		c.BufferMinTokens = &v
	} else if *c.BufferMinTokens > 1000000 {
		v := 1000000
		c.BufferMinTokens = &v
	}
	if c.KeepTokens == nil {
		v := DefaultCompactionKeepTokens
		if hasKeepPercent && c.KeepPercent > 0 {
			// Convert over the assumed window (same basis as the
			// history_token_limit migration below).
			v = c.KeepPercent * DefaultAssumedContextWindow / 100
		}
		c.KeepTokens = &v
	} else if *c.KeepTokens < 0 {
		v := 0
		c.KeepTokens = &v
	} else if *c.KeepTokens > 1000000 {
		v := 1000000
		c.KeepTokens = &v
	}
	c.Model = strings.TrimSpace(c.Model)

	// Canonical output carries only new-style fields: legacy percents were
	// converted above (buffer_percent from compact_at_percent, keep_tokens
	// from keep_percent) and are dropped so a normalized config inspects
	// clean. Un-normalized files keep legacy behavior at load time.
	c.CompactAtPercent = 0
	c.KeepPercent = 0

	b, err := json.Marshal(c)
	if err != nil {
		return nil, err
	}
	if !opts.DropUnknown {
		b, err = mergeUnknownFlat(raw, b, knownCompactionKeys)
		if err != nil {
			return nil, err
		}
	}
	return b, nil
}

func dropUnknownCompaction(raw json.RawMessage) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	for k := range m {
		if !knownCompactionKeys[k] {
			delete(m, k)
		}
	}
	return json.Marshal(m)
}

func normalizeLangRaw(raw json.RawMessage) (json.RawMessage, error) {
	var s string
	if err := json.Unmarshal(raw, &s); err != nil {
		// Keep as-is by marshaling the original string attempt; but invalid JSON type - return error.
		return nil, fmt.Errorf("lang: %w", err)
	}
	return json.Marshal(NormalizeLanguage(s))
}

func normalizeGoalRaw(raw json.RawMessage, opts NormalizeOptions) (json.RawMessage, error) {
	var g GoalConfig
	if err := json.Unmarshal(raw, &g); err != nil {
		return nil, fmt.Errorf("goal: %w", err)
	}
	enabled := g.GoalEnabled()
	g.Enabled = &enabled
	if g.MaxRounds <= 0 {
		g.MaxRounds = DefaultGoalMaxRounds
	}
	if g.MaxRounds > MaxGoalMaxRounds {
		g.MaxRounds = MaxGoalMaxRounds
	}
	if g.MaxStalls <= 0 {
		g.MaxStalls = DefaultGoalMaxStalls
	}
	g.Model = strings.TrimSpace(g.Model)
	b, err := json.Marshal(g)
	if err != nil {
		return nil, err
	}
	if !opts.DropUnknown {
		b, err = mergeUnknownFlat(raw, b, knownGoalKeys)
		if err != nil {
			return nil, err
		}
	}
	return b, nil
}

func normalizeUpdateRaw(raw json.RawMessage, opts NormalizeOptions) (json.RawMessage, error) {
	var u UpdateConfig
	if err := json.Unmarshal(raw, &u); err != nil {
		return nil, fmt.Errorf("update: %w", err)
	}
	enabled := u.UpdateEnabled()
	u.Enabled = &enabled
	auto := u.AutoCheckEnabled()
	u.AutoCheck = &auto
	u.Repo = strings.TrimSpace(u.Repo)
	if u.Repo == "" {
		u.Repo = "purujawa06-bot/PURU-AI"
	}
	u.Channel = strings.TrimSpace(u.Channel)
	if u.Channel == "" {
		u.Channel = "stable"
	}
	if u.CheckIntervalHours <= 0 {
		u.CheckIntervalHours = 6
	}
	b, err := json.Marshal(u)
	if err != nil {
		return nil, err
	}
	if !opts.DropUnknown {
		b, err = mergeUnknownFlat(raw, b, knownUpdateKeys)
		if err != nil {
			return nil, err
		}
	}
	return b, nil
}

func dropUnknownUpdate(raw json.RawMessage) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	for k := range m {
		if !knownUpdateKeys[k] {
			delete(m, k)
		}
	}
	return json.Marshal(m)
}

func dropUnknownGoal(raw json.RawMessage) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	for k := range m {
		if !knownGoalKeys[k] {
			delete(m, k)
		}
	}
	return json.Marshal(m)
}

func migrateLegacyHistoryLimit(root map[string]json.RawMessage) (json.RawMessage, error) {
	limit := 0
	if raw, ok := root["history_token_limit"]; ok {
		_ = json.Unmarshal(raw, &limit)
	}
	compactAt := DefaultCompactAtPercent
	if limit > 0 {
		// Migrate using assumed 100k window to keep legacy intent.
		compactAt = (limit*100 + DefaultAssumedContextWindow/2) / DefaultAssumedContextWindow
		if compactAt < 1 {
			compactAt = 1
		}
		if compactAt > 95 {
			compactAt = 95
		}
	}
	keep := DefaultKeepPercent
	if keep >= compactAt {
		keep = compactAt / 5
		if keep < 1 {
			keep = 1
		}
	}
	legacy := CompactionConfig{CompactAtPercent: compactAt, KeepPercent: keep}
	rawLegacy, err := json.Marshal(legacy)
	if err != nil {
		return nil, err
	}
	// Emit the same canonical block normalizeCompactionRaw would produce
	// for these legacy percents, so Normalize stays idempotent.
	return normalizeCompactionRaw(rawLegacy, NormalizeOptions{DropUnknown: true})
}

func mergeUnknownJSON(original, canonical json.RawMessage, known map[string]bool, knownChildren map[string]map[string]bool) (json.RawMessage, error) {
	var orig map[string]json.RawMessage
	if err := json.Unmarshal(original, &orig); err != nil {
		return canonical, nil
	}
	var canon map[string]json.RawMessage
	if err := json.Unmarshal(canonical, &canon); err != nil {
		return nil, err
	}
	for k, v := range orig {
		if known[k] {
			if childKnown, ok := knownChildren[k]; ok {
				merged, err := mergeUnknownFlat(v, canon[k], childKnown)
				if err == nil {
					canon[k] = merged
				}
			}
			continue
		}
		canon[k] = v
	}
	return json.Marshal(canon)
}

func mergeUnknownFlat(original, canonical json.RawMessage, known map[string]bool) (json.RawMessage, error) {
	var orig map[string]json.RawMessage
	if err := json.Unmarshal(original, &orig); err != nil {
		return canonical, nil
	}
	var canon map[string]json.RawMessage
	if err := json.Unmarshal(canonical, &canon); err != nil {
		return nil, err
	}
	for k, v := range orig {
		if !known[k] {
			canon[k] = v
		}
	}
	return json.Marshal(canon)
}

func normalizeModelRaw(raw json.RawMessage, opts NormalizeOptions) (json.RawMessage, error) {
	var mc ModelConfig
	if err := json.Unmarshal(raw, &mc); err != nil {
		return nil, fmt.Errorf("model: %w", err)
	}
	canon := canonicalModelConfig(mc)
	b, err := json.Marshal(canon)
	if err != nil {
		return nil, err
	}
	if !opts.DropUnknown {
		b, err = mergeUnknownModel(raw, b)
		if err != nil {
			return nil, err
		}
	}
	return b, nil
}

func canonicalModelConfig(mc ModelConfig) ModelConfig {
	topProvider := mc.DefaultProvider()
	topMethod := NormalizeToolsMethod(string(mc.ToolsMethod))
	if topMethod != ToolsNative && topMethod != ToolsPuru && topMethod != ToolsMorph {
		topMethod = ToolsNative
	}

	entries := mc.Models
	if len(entries) == 0 {
		legacyModel := strings.TrimSpace(mc.Model)
		if legacyModel == "" {
			legacyModel = strings.TrimSpace(mc.Default)
		}
		if legacyModel != "" {
			entries = []ModelEntry{{Name: legacyModel, Model: legacyModel}}
		}
	}

	outEntries := make([]ModelEntry, 0, len(entries))
	for _, e := range entries {
		name := strings.TrimSpace(e.Name)
		model := strings.TrimSpace(e.Model)
		if name == "" {
			name = model
		}
		if model == "" {
			model = name
		}
		if name == "" {
			continue
		}
		ne := ModelEntry{Name: name, Model: model}
		provider := NormalizeModelProvider(string(e.Provider))
		if strings.TrimSpace(string(e.Provider)) != "" && provider != topProvider {
			ne.Provider = provider
		}
		baseURL := strings.TrimSpace(e.BaseURL)
		if baseURL != "" {
			if ne.Provider != "" || baseURL != strings.TrimSpace(mc.BaseURL) {
				ne.BaseURL = baseURL
			}
		}
		apiKey := strings.TrimSpace(e.APIKey)
		if apiKey != "" {
			if ne.Provider != "" || apiKey != strings.TrimSpace(mc.APIKey) {
				ne.APIKey = apiKey
			}
		}
		method := NormalizeToolsMethod(string(e.ToolsMethod))
		if strings.TrimSpace(string(e.ToolsMethod)) != "" && method != topMethod {
			ne.ToolsMethod = method
		}
		if e.ContextWindow > 0 {
			ne.ContextWindow = e.ContextWindow
		}
		outEntries = append(outEntries, ne)
	}

	def := strings.TrimSpace(mc.Default)
	if def == "" {
		def = strings.TrimSpace(mc.Model)
	}
	if def == "" && len(outEntries) > 0 {
		def = outEntries[0].Name
	}
	for _, e := range outEntries {
		if strings.EqualFold(e.Name, def) || strings.EqualFold(e.Model, def) {
			def = e.Name
			break
		}
	}

	temp := mc.Temperature
	if temp == nil {
		t := DefaultTemperature
		temp = &t
	}

	return ModelConfig{
		Provider:    topProvider,
		BaseURL:     strings.TrimSpace(mc.BaseURL),
		APIKey:      strings.TrimSpace(mc.APIKey),
		Default:     def,
		Temperature: temp,
		ToolsMethod: topMethod,
		Models:      outEntries,
	}
}

func mergeUnknownModel(original, canonical json.RawMessage) (json.RawMessage, error) {
	var orig map[string]json.RawMessage
	if err := json.Unmarshal(original, &orig); err != nil {
		return canonical, nil
	}
	var canon map[string]json.RawMessage
	if err := json.Unmarshal(canonical, &canon); err != nil {
		return nil, err
	}
	for k, v := range orig {
		if knownModelKeys[k] {
			if k == "models" {
				merged, err := mergeUnknownModelEntries(v, canon[k])
				if err == nil {
					canon[k] = merged
				}
			}
			continue
		}
		canon[k] = v
	}
	return json.Marshal(canon)
}

func mergeUnknownModelEntries(original, canonical json.RawMessage) (json.RawMessage, error) {
	var origArr []json.RawMessage
	if err := json.Unmarshal(original, &origArr); err != nil {
		return canonical, nil
	}
	var canonArr []json.RawMessage
	if err := json.Unmarshal(canonical, &canonArr); err != nil {
		return nil, err
	}
	for i := 0; i < len(canonArr) && i < len(origArr); i++ {
		var origEntry map[string]json.RawMessage
		var s string
		if err := json.Unmarshal(origArr[i], &s); err == nil {
			origEntry = nil // string shorthand: no unknown keys to preserve
		} else if err := json.Unmarshal(origArr[i], &origEntry); err != nil {
			continue
		}
		var canonEntry map[string]json.RawMessage
		if err := json.Unmarshal(canonArr[i], &canonEntry); err != nil {
			continue
		}
		for k, v := range origEntry {
			if !knownModelEntryKeys[k] {
				canonEntry[k] = v
			}
		}
		b, err := json.Marshal(canonEntry)
		if err == nil {
			canonArr[i] = b
		}
	}
	for i := len(origArr); i < len(canonArr); i++ {
		var canonEntry map[string]json.RawMessage
		if err := json.Unmarshal(canonArr[i], &canonEntry); err != nil {
			continue
		}
		b, err := json.Marshal(canonEntry)
		if err == nil {
			canonArr[i] = b
		}
	}
	for i := len(canonArr); i < len(origArr); i++ {
		canonArr = append(canonArr, origArr[i])
	}
	return json.Marshal(canonArr)
}

// CanonicalModelEntry returns the canonical object form for a model entry.
// Only overrides that differ from top-level defaults are included.
func CanonicalModelEntry(e ModelEntry, topProvider ModelProvider, topBaseURL, topAPIKey string, topMethod ToolsMethod) map[string]any {
	name := strings.TrimSpace(e.Name)
	model := strings.TrimSpace(e.Model)
	if name == "" {
		name = model
	}
	if model == "" {
		model = name
	}
	out := map[string]any{"name": name, "model": model}
	provider := NormalizeModelProvider(string(e.Provider))
	if strings.TrimSpace(string(e.Provider)) != "" && provider != topProvider {
		out["provider"] = string(provider)
	}
	baseURL := strings.TrimSpace(e.BaseURL)
	if baseURL != "" {
		if _, hasProv := out["provider"]; hasProv || baseURL != strings.TrimSpace(topBaseURL) {
			out["base_url"] = baseURL
		}
	}
	apiKey := strings.TrimSpace(e.APIKey)
	if apiKey != "" {
		if _, hasProv := out["provider"]; hasProv || apiKey != strings.TrimSpace(topAPIKey) {
			out["api_key"] = apiKey
		}
	}
	method := NormalizeToolsMethod(string(e.ToolsMethod))
	if strings.TrimSpace(string(e.ToolsMethod)) != "" && method != topMethod {
		out["tools_method"] = string(method)
	}
	if e.ContextWindow > 0 {
		out["context_window"] = e.ContextWindow
	}
	return out
}

// RedactConfigForDisplay returns a deep-copied config value with secrets masked.
func RedactConfigForDisplay(v any) any {
	switch x := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(x))
		for k, val := range x {
			lk := strings.ToLower(k)
			if lk == "api_key" || lk == "apikey" || lk == "telegram_bot_token" || lk == "token" {
				if s, ok := val.(string); ok && strings.TrimSpace(s) != "" {
					out[k] = maskSecretString(s)
					continue
				}
			}
			out[k] = RedactConfigForDisplay(val)
		}
		return out
	case []any:
		out := make([]any, len(x))
		for i, val := range x {
			out[i] = RedactConfigForDisplay(val)
		}
		return out
	default:
		return v
	}
}

func maskSecretString(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if len(s) <= 8 {
		return "****"
	}
	return s[:4] + "..." + s[len(s)-4:]
}

// InspectFile reads and inspects a config file.
func InspectFile(path string) (Report, error) {
	raw, err := readConfigRaw(path)
	if err != nil {
		return Report{}, err
	}
	return Inspect(raw)
}

// NormalizeFile reads and normalizes a config file. It returns the report,
// normalized bytes, and whether content changed.
func NormalizeFile(path string, opts NormalizeOptions) (Report, []byte, bool, error) {
	raw, err := readConfigRaw(path)
	if err != nil {
		return Report{}, nil, false, err
	}
	report, err := Inspect(raw)
	if err != nil {
		return Report{}, nil, false, err
	}
	normalized, err := Normalize(raw, opts)
	if err != nil {
		return report, nil, false, err
	}
	changed := !bytes.Equal(bytes.TrimSpace(raw), bytes.TrimSpace(normalized))
	return report, normalized, changed, nil
}

func readConfigRaw(path string) ([]byte, error) {
	if path == "" {
		path = DefaultPath()
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read config %s: %w", path, err)
	}
	return raw, nil
}
