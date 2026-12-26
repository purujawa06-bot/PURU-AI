package config

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func writeCfg(t *testing.T, content string) string {
	t.Helper()
	// Ensure ambient env overrides (CI/PaaS) do not hijack file-based Load.
	t.Setenv(EnvTelegramBotToken, "")
	t.Setenv(EnvHost, "")
	t.Setenv(EnvPort, "")
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestLoadDefaults(t *testing.T) {
	p := writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.MaxIterations != DefaultMaxIterations {
		t.Errorf("MaxIterations = %d, want %d", c.MaxIterations, DefaultMaxIterations)
	}
	if c.HistoryTokenLimit != 0 {
		t.Errorf("HistoryTokenLimit = %d, want 0 for new canonical config", c.HistoryTokenLimit)
	}
	// No compaction block, no history limit, unknown window: new mode uses
	// the assumed 100k window minus the default reserve (16k) = 84k trigger.
	if got := c.EffectiveHistoryTokenBudget(); got != 84000 {
		t.Errorf("EffectiveHistoryTokenBudget = %d, want 84000 (assumed 100k window, new mode)", got)
	}
	if !c.RestrictWorkspace && c.Workspace == "" {
		t.Errorf("workspace default tidak diterapkan")
	}
	if c.MemoryPath() == "" || c.HistoryDir() == "" {
		t.Errorf("MemoryPath/HistoryDir kosong")
	}
	if c.Host != DefaultHealthHost {
		t.Errorf("Host = %q, want %q", c.Host, DefaultHealthHost)
	}
	if c.Port != DefaultHealthPort {
		t.Errorf("Port = %d, want %d", c.Port, DefaultHealthPort)
	}
	if !c.ShowToolsPreview() {
		t.Errorf("ShowToolsPreview default harus true")
	}
	if c.LoopDelaySeconds != DefaultLoopDelaySeconds {
		t.Errorf("LoopDelaySeconds = %d, want %d", c.LoopDelaySeconds, DefaultLoopDelaySeconds)
	}
	if c.ExecMemoryMB != DefaultExecMemoryMB {
		t.Errorf("ExecMemoryMB = %d, want %d", c.ExecMemoryMB, DefaultExecMemoryMB)
	}
}

func TestToolsPreviewExplicit(t *testing.T) {
	p := writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"},"tools_preview":false,"loop_delay_seconds":10}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.ShowToolsPreview() {
		t.Errorf("ShowToolsPreview harus false bila di-set false")
	}
	if c.LoopDelay() != 10*time.Second {
		t.Errorf("LoopDelay = %v, want 10s", c.LoopDelay())
	}
	p = writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"},"loop_delay_seconds":999}`)
	c, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.LoopDelaySeconds != MaxLoopDelaySeconds {
		t.Errorf("LoopDelaySeconds harus di-clamp ke %d, got %d", MaxLoopDelaySeconds, c.LoopDelaySeconds)
	}
	p = writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"},"exec_memory_mb":10}`)
	c, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.ExecMemoryMB != MinExecMemoryMB {
		t.Errorf("ExecMemoryMB harus di-clamp ke min %d, got %d", MinExecMemoryMB, c.ExecMemoryMB)
	}
}

func TestLoadRejectsEmptyToken(t *testing.T) {
	p := writeCfg(t, `{"model":{"base_url":"http://m/v1","model":"puru"}}`)
	if _, err := Load(p); err == nil {
		t.Errorf("expected error untuk token kosong")
	}
}

func TestLoadEnvOverrides(t *testing.T) {
	p := writeCfg(t, `{"telegram_bot_token":"file-token","host":"127.0.0.1","port":9000,"model":{"base_url":"http://m/v1","model":"puru"}}`)
	t.Setenv(EnvTelegramBotToken, "env-token")
	t.Setenv(EnvHost, "0.0.0.0")
	t.Setenv(EnvPort, "8123")
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.TelegramBotToken != "env-token" || c.Host != "0.0.0.0" || c.Port != 8123 {
		t.Errorf("env overrides not applied: token=%q host=%q port=%d", c.TelegramBotToken, c.Host, c.Port)
	}
	if c.MaxIterations != DefaultMaxIterations {
		t.Errorf("defaults harus diterapkan, got %d", c.MaxIterations)
	}
	// LoadFile ignores env so bot edits saved from /settings take effect.
	c, err = LoadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.TelegramBotToken != "file-token" || c.Host != "127.0.0.1" || c.Port != 9000 {
		t.Errorf("LoadFile must ignore env overrides: token=%q host=%q port=%d", c.TelegramBotToken, c.Host, c.Port)
	}
	// Invalid port must error instead of silently defaulting.
	t.Setenv(EnvPort, "bukan-port")
	if _, err := Load(p); err == nil {
		t.Errorf("expected error untuk PURU_PORT invalid")
	}
}

func TestLoadMissingFileFromTokenEnv(t *testing.T) {
	t.Setenv(EnvHost, "")
	t.Setenv(EnvPort, "")
	t.Setenv(EnvTelegramBotToken, "")
	p := filepath.Join(t.TempDir(), "config.json")
	if _, err := Load(p); err == nil {
		t.Errorf("expected error when config file and TELEGRAM_BOT_TOKEN are both missing")
	}
	t.Setenv(EnvTelegramBotToken, "env-token")
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.TelegramBotToken != "env-token" {
		t.Errorf("token = %q, want env-token", c.TelegramBotToken)
	}
	if c.ConfigPath != p {
		t.Errorf("ConfigPath = %q, want %q", c.ConfigPath, p)
	}
	if c.Host != DefaultHealthHost || c.Port != DefaultHealthPort {
		t.Errorf("defaults host/port = %q/%d, want %q/%d", c.Host, c.Port, DefaultHealthHost, DefaultHealthPort)
	}
}

func TestResolvePathPrecedence(t *testing.T) {
	t.Setenv("PURU_CONFIG", "/tmp/env.json")
	if got := ResolvePath("/tmp/flag.json"); got != "/tmp/flag.json" {
		t.Errorf("flag harus menang, got %s", got)
	}
	if got := ResolvePath(""); got != "/tmp/env.json" {
		t.Errorf("env harus dipakai, got %s", got)
	}
}

func TestIsUserAllowed(t *testing.T) {
	var nilCfg *Config
	if !nilCfg.IsUserAllowed(1) {
		t.Errorf("nil cfg harus allow semua")
	}
	c := &Config{}
	if !c.IsUserAllowed(123) {
		t.Errorf("allowlist kosong harus allow semua")
	}
	c = &Config{TelegramAllowedUsers: []int64{111, 222}}
	if !c.IsUserAllowed(111) || !c.IsUserAllowed(222) {
		t.Errorf("id terdaftar harus allow")
	}
	if c.IsUserAllowed(333) {
		t.Errorf("id tak terdaftar harus block")
	}
	p := writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"},"telegram_allowed_users":[111,222]}`)
	lc, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !lc.IsUserAllowed(111) || lc.IsUserAllowed(999) {
		t.Errorf("load allowlist salah: %+v", lc.TelegramAllowedUsers)
	}
}

func TestSkillsMode(t *testing.T) {
	p := writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.SkillsMode != "default" {
		t.Errorf("SkillsMode = %q, want default", c.SkillsMode)
	}
	if !c.SkillsPolicy().Allows("find-skills") {
		t.Errorf("default policy must allow all")
	}

	p = writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"},"skills_mode":" OFF "}`)
	c, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.SkillsMode != "off" {
		t.Errorf("SkillsMode = %q, want off", c.SkillsMode)
	}
	if c.SkillsPolicy().Allows("find-skills") {
		t.Errorf("off policy must block all")
	}

	p = writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"},"skills_mode":"custom","skills_allow":["find-skills"]}`)
	c, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	pol := c.SkillsPolicy()
	if !pol.Allows("FIND-SKILLS") || pol.Allows("skill-creator") {
		t.Errorf("custom policy must enforce allowlist")
	}

	p = writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"},"skills_mode":"sometimes"}`)
	if _, err := Load(p); err == nil {
		t.Errorf("unknown skills_mode must be rejected")
	}
}

func TestWebSearchDefaultsDisabled(t *testing.T) {
	p := writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.WebSearchEnabled() {
		t.Errorf("web_search default harus disabled")
	}
}

func TestWebSearchAIStudioEnabled(t *testing.T) {
	p := writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"},"web_search":{"aistudio":{"active":true,"model":"gemini-2.5-flash","api_key":"k123"}}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !c.WebSearchEnabled() {
		t.Errorf("web_search active dengan model+key harus enabled")
	}
	if c.WebSearch.AIStudio.Model != "gemini-2.5-flash" {
		t.Errorf("model = %q", c.WebSearch.AIStudio.Model)
	}
	// Alternate "apikey" spelling must also load.
	p = writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"},"web_search":{"aistudio":{"active":true,"model":"gemma-4-31b-it","apikey":"k456"}}}`)
	c, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !c.WebSearchEnabled() || c.WebSearch.AIStudio.APIKey != "k456" {
		t.Errorf("apikey spelling harus diterima: %+v", c.WebSearch.AIStudio)
	}
	// Missing key stays disabled.
	p = writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"},"web_search":{"aistudio":{"active":true,"model":"gemini-2.5-flash"}}}`)
	c, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.WebSearchEnabled() {
		t.Errorf("tanpa api key harus disabled")
	}
	var nilCfg *Config
	if nilCfg.WebSearchEnabled() {
		t.Errorf("nil cfg harus disabled")
	}
}

func TestWebSearchExaEnabled(t *testing.T) {
	p := writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"},"web_search":{"exa":{"active":true,"api_key":"e123"}}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !c.WebSearchEnabled() {
		t.Errorf("web_search exa active dengan key harus enabled")
	}
	if c.WebSearch.Exa.APIKey != "e123" {
		t.Errorf("exa key = %q", c.WebSearch.Exa.APIKey)
	}
	// Alternate "apikey" spelling must also load.
	p = writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"},"web_search":{"exa":{"active":true,"apikey":"e456"}}}`)
	c, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !c.WebSearchEnabled() || c.WebSearch.Exa.APIKey != "e456" {
		t.Errorf("exa apikey spelling harus diterima: %+v", c.WebSearch.Exa)
	}
	// Missing key stays disabled.
	p = writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"},"web_search":{"exa":{"active":true}}}`)
	c, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.WebSearchEnabled() {
		t.Errorf("exa tanpa api key harus disabled")
	}
	// Both providers ready stays enabled.
	p = writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru"},"web_search":{"aistudio":{"active":true,"model":"gemini-2.5-flash","api_key":"k123"},"exa":{"active":true,"api_key":"e123"}}}`)
	c, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !c.WebSearchEnabled() || !c.WebSearch.AIStudio.Ready() || !c.WebSearch.Exa.Ready() {
		t.Errorf("dua provider ready harus enabled: %+v", c.WebSearch)
	}
}

func TestModelLegacyStillWorks(t *testing.T) {
	p := writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","api_key":"k","model":"gpt-4o-mini","temperature":0.2}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if c.Model.DefaultProvider() != ProviderOpenAI {
		t.Fatalf("provider=%q", c.Model.DefaultProvider())
	}
	ms, err := c.Model.ResolvedModels()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 1 || ms[0].Name != "gpt-4o-mini" || ms[0].Provider != ProviderOpenAI || ms[0].BaseURL != "http://m/v1" {
		t.Fatalf("resolved=%+v", ms)
	}
	def, err := c.Model.DefaultModelName()
	if err != nil || def != "gpt-4o-mini" {
		t.Fatalf("default=%q err=%v", def, err)
	}
}

func TestModelMixedProviders(t *testing.T) {
	p := writeCfg(t, `{
		"telegram_bot_token":"x",
		"model":{
			"provider":"openai",
			"base_url":"http://m/v1",
			"api_key":"openai-key",
			"default":"gemini-flash",
			"temperature":0,
			"models":[
				"gpt-4o-mini",
				{"name":"gemini-flash","provider":"genai","model":"gemini-2.5-flash","api_key":"gk"},
				{"name":"proxy-gemini","provider":"genai","model":"gemini-2.5-pro","api_key":"gk2","base_url":"https://proxy.example/v1"}
			]
		}
	}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := c.Model.ResolvedModels()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 3 {
		t.Fatalf("len=%d", len(ms))
	}
	if ms[0].Provider != ProviderOpenAI || ms[0].BaseURL != "http://m/v1" || ms[0].APIKey != "openai-key" {
		t.Fatalf("openai=%+v", ms[0])
	}
	if ms[1].Provider != ProviderGenAI || ms[1].APIKey != "gk" || ms[1].BaseURL != "" {
		t.Fatalf("genai=%+v", ms[1])
	}
	if ms[2].BaseURL != "https://proxy.example/v1" {
		t.Fatalf("proxy=%+v", ms[2])
	}
	def, err := c.Model.DefaultModelName()
	if err != nil || def != "gemini-flash" {
		t.Fatalf("default=%q err=%v", def, err)
	}
}

func TestModelGenAIOnlyNoBaseURL(t *testing.T) {
	p := writeCfg(t, `{
		"telegram_bot_token":"x",
		"model":{
			"provider":"genai",
			"api_key":"gk",
			"default":"gemini-flash",
			"models":[
				{"name":"gemini-flash","model":"gemini-2.5-flash"},
				{"name":"gemini-pro","model":"gemini-2.5-pro"}
			]
		}
	}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := c.Model.ResolvedModels()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 2 || ms[0].Provider != ProviderGenAI || ms[0].BaseURL != "" || ms[0].APIKey != "gk" {
		t.Fatalf("resolved=%+v", ms)
	}
}

func TestModelValidation(t *testing.T) {
	cases := []string{
		`{"telegram_bot_token":"x","model":{"provider":"openai","model":"gpt-4o-mini"}}`,
		`{"telegram_bot_token":"x","model":{"provider":"genai","models":[{"name":"g","model":"gemini-2.5-flash"}]}}`,
		`{"telegram_bot_token":"x","model":{"provider":"openai","base_url":"http://m/v1","models":["a","a"]}}`,
		`{"telegram_bot_token":"x","model":{"provider":"openai","base_url":"http://m/v1","models":["a"],"default":"b"}}`,
		`{"telegram_bot_token":"x","model":{"provider":"bad","base_url":"http://m/v1","model":"m"}}`,
	}
	for i, c := range cases {
		p := writeCfg(t, c)
		if _, err := Load(p); err == nil {
			t.Fatalf("case %d expected error", i)
		}
	}
}

func TestModelCredentialInheritance(t *testing.T) {
	// GenAI entry should not inherit OpenAI top-level key when top-level provider is openai.
	p := writeCfg(t, `{"telegram_bot_token":"x","model":{"provider":"openai","base_url":"http://m/v1","api_key":"ok","models":[{"name":"g","provider":"genai","model":"gemini-2.5-flash"}]}}`)
	if _, err := Load(p); err == nil {
		t.Fatal("expected error: genai must not inherit openai api key")
	}
}

func TestToolsMethodNormalization(t *testing.T) {
	cases := map[string]ToolsMethod{
		"": ToolsNative, "native": ToolsNative, "NATIVE": ToolsNative,
		"puru": ToolsPuru, "PuruTools": ToolsPuru,
		"morph": ToolsMorph, "morphxml": ToolsMorph,
	}
	for in, want := range cases {
		if got := NormalizeToolsMethod(in); got != want {
			t.Fatalf("NormalizeToolsMethod(%q)=%q want %q", in, got, want)
		}
	}
}

func TestToolsMethodConfigAndInheritance(t *testing.T) {
	p := writeCfg(t, `{
		"telegram_bot_token":"x",
		"model":{
			"provider":"openai",
			"base_url":"http://m/v1",
			"api_key":"k",
			"tools_method":"puru",
			"default":"gpt-4o",
			"models":[
				"gpt-4o-mini",
				{"name":"gpt-4o","model":"gpt-4o","tools_method":"native"},
				{"name":"gemini","provider":"genai","model":"gemini-2.5-flash","api_key":"gk","tools_method":"morph"}
			]
		}
	}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	ms, err := c.Model.ResolvedModels()
	if err != nil {
		t.Fatal(err)
	}
	if len(ms) != 3 {
		t.Fatalf("got %d", len(ms))
	}
	if ms[0].ToolsMethod != ToolsPuru {
		t.Fatalf("inherited: %+v", ms[0])
	}
	if ms[1].ToolsMethod != ToolsNative {
		t.Fatalf("explicit native: %+v", ms[1])
	}
	if ms[2].ToolsMethod != ToolsMorph {
		t.Fatalf("morph: %+v", ms[2])
	}
}

func TestTemperatureDefaultAndExplicitZero(t *testing.T) {
	p := writeCfg(t, `{"telegram_bot_token":"x","model":{"provider":"openai","base_url":"http://m/v1","model":"m"}}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Model.EffectiveTemperature(); got != DefaultTemperature {
		t.Fatalf("omitted temperature = %v, want %v", got, DefaultTemperature)
	}

	p = writeCfg(t, `{"telegram_bot_token":"x","model":{"provider":"openai","base_url":"http://m/v1","model":"m","temperature":0}}`)
	c, err = Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if got := c.Model.EffectiveTemperature(); got != 0 {
		t.Fatalf("explicit temperature 0 = %v, want provider default 0", got)
	}

	norm, err := Normalize([]byte(`{"telegram_bot_token":"x","model":{"provider":"openai","base_url":"http://m/v1","model":"m"}}`), NormalizeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(norm, &m); err != nil {
		t.Fatal(err)
	}
	if got := m["model"].(map[string]any)["temperature"]; got != float64(DefaultTemperature) {
		t.Fatalf("normalized temperature = %v, want %v", got, DefaultTemperature)
	}
}

func TestToolsMethodInvalid(t *testing.T) {
	p := writeCfg(t, `{"telegram_bot_token":"x","model":{"provider":"openai","base_url":"http://m/v1","model":"m","tools_method":"bad"}}`)
	if _, err := Load(p); err == nil {
		t.Fatal("expected error")
	}
}

func TestInspectUnknownAndLegacy(t *testing.T) {
	raw := []byte(`{"telegram_bot_token":"x","model":{"provider":"openai","base_url":"http://m/v1","model":"gpt-4o-mini","modes":["a"],"models":["gpt-4o-mini",{"name":"gpt-4o","model":"gpt-4o","alias":"old","apikey":"k"}]},"extra":1}`)
	report, err := Inspect(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !report.HasIssues() {
		t.Fatal("expected issues")
	}
	joined := strings.Join(report.Messages(), "\n")
	for _, want := range []string{"model.modes", "extra", "model.model", "model.models[0] (string shorthand)", "model.models[1].alias", "model.models[1].apikey"} {
		if !strings.Contains(joined, want) {
			t.Fatalf("missing %q in %s", want, joined)
		}
	}
}

func TestNormalizeCanonical(t *testing.T) {
	raw := []byte(`{"telegram_bot_token":"x","model":{"provider":"openai","base_url":"http://m/v1","api_key":"k","model":"gpt-4o-mini","tools_method":"native","models":["gpt-4o-mini",{"name":"gpt-4o","model":"gpt-4o","tools_method":"puru"}]},"workspace":"./ws"}`)
	norm, err := Normalize(raw, NormalizeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(norm, &m); err != nil {
		t.Fatal(err)
	}
	model := m["model"].(map[string]any)
	if _, ok := model["model"]; ok {
		t.Fatal("legacy model.model should be removed")
	}
	if model["default"] != "gpt-4o-mini" {
		t.Fatalf("default=%v", model["default"])
	}
	models := model["models"].([]any)
	if len(models) != 2 {
		t.Fatalf("len=%d", len(models))
	}
	m0 := models[0].(map[string]any)
	if m0["name"] != "gpt-4o-mini" || m0["model"] != "gpt-4o-mini" {
		t.Fatalf("m0=%v", m0)
	}
	norm2, err := Normalize(norm, NormalizeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(norm2) != string(norm) {
		t.Fatalf("not idempotent:\n%s\n---\n%s", norm, norm2)
	}
}

func TestNormalizePreservesUnknownByDefault(t *testing.T) {
	raw := []byte(`{"telegram_bot_token":"x","model":{"provider":"openai","base_url":"http://m/v1","model":"m","modes":[1]},"extra":true}`)
	norm, err := Normalize(raw, NormalizeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(norm, &m); err != nil {
		t.Fatal(err)
	}
	if m["extra"] != true {
		t.Fatalf("extra lost: %v", m)
	}
	model := m["model"].(map[string]any)
	if _, ok := model["modes"]; !ok {
		t.Fatal("model.modes lost")
	}
	norm2, err := Normalize(raw, NormalizeOptions{DropUnknown: true})
	if err != nil {
		t.Fatal(err)
	}
	var m2 map[string]any
	if err := json.Unmarshal(norm2, &m2); err != nil {
		t.Fatal(err)
	}
	if _, ok := m2["extra"]; ok {
		t.Fatal("extra should be dropped")
	}
	model2 := m2["model"].(map[string]any)
	if _, ok := model2["modes"]; ok {
		t.Fatal("model.modes should be dropped")
	}
}

func TestLoadWarnsOnUnknownKeys(t *testing.T) {
	p := writeCfg(t, `{"telegram_bot_token":"x","model":{"base_url":"http://m/v1","model":"puru","modes":[]},"extra":1}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if len(c.Warnings) == 0 {
		t.Fatal("expected warnings")
	}
	joined := strings.Join(c.Warnings, "\n")
	if !strings.Contains(joined, "model.modes") || !strings.Contains(joined, "extra") {
		t.Fatalf("warnings=%v", c.Warnings)
	}
}

func TestLoadWarnsWhenAllowlistEmpty(t *testing.T) {
	p := writeCfg(t, `{"telegram_bot_token":"x"}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(strings.Join(c.Warnings, "\n"), WarnAllowlistEmpty) {
		t.Fatalf("expected empty-allowlist warning, got %v", c.Warnings)
	}
}

func TestLoadNoAllowlistWarningWhenSet(t *testing.T) {
	p := writeCfg(t, `{"telegram_bot_token":"x","telegram_allowed_users":[123]}`)
	c, err := Load(p)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.Join(c.Warnings, "\n"), WarnAllowlistEmpty) {
		t.Fatalf("unexpected empty-allowlist warning: %v", c.Warnings)
	}
}

func TestExampleConfigIsCanonical(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "example.config.json"))
	if err != nil {
		t.Fatal(err)
	}
	report, err := Inspect(raw)
	if err != nil {
		t.Fatal(err)
	}
	if report.HasIssues() {
		t.Fatalf("example.config.json should be canonical: %v", report.Messages())
	}
	norm, err := Normalize(raw, NormalizeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	// Normalize may change formatting (map key order) vs hand-written; check semantic equality by inspecting norm.
	report2, err := Inspect(norm)
	if err != nil {
		t.Fatal(err)
	}
	if report2.HasIssues() {
		t.Fatalf("normalized example should be canonical: %v", report2.Messages())
	}
	var a, b any
	if err := json.Unmarshal(raw, &a); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(norm, &b); err != nil {
		t.Fatal(err)
	}
	aj, _ := json.Marshal(a)
	bj, _ := json.Marshal(b)
	if string(aj) != string(bj) {
		t.Fatalf("example.config.json not semantically canonical:\n%s", string(norm))
	}
}

func TestNormalizeFileAndInspectFile(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "config.json")
	raw := []byte("{\"telegram_bot_token\":\"x\",\"model\":{\"base_url\":\"http://m/v1\",\"model\":\"puru\",\"models\":[\"puru\"]}}\n")
	if err := os.WriteFile(p, raw, 0o600); err != nil {
		t.Fatal(err)
	}
	report, norm, changed, err := NormalizeFile(p, NormalizeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if !report.HasIssues() {
		t.Fatal("expected legacy issues")
	}
	if !changed {
		t.Fatal("expected changed")
	}
	if !strings.Contains(string(norm), "\"default\"") {
		t.Fatalf("normalized missing default: %s", norm)
	}
}

func TestCompactionPercentsDefaults(t *testing.T) {
	// Derived from new-mode defaults (display only): compactAt =
	// 100-15 = 85; keep = 15000 tokens as % of the assumed 100k window = 15.
	c := &Config{}
	ca, keep := c.CompactionPercents()
	if ca != 85 || keep != 15 {
		t.Fatalf("got %d/%d", ca, keep)
	}
}

func TestCompactionBudget128k(t *testing.T) {
	c := &Config{Compaction: &CompactionConfig{CompactAtPercent: 75, KeepPercent: 10}}
	c.Model = ModelConfig{Provider: ProviderOpenAI, BaseURL: "http://m/v1", Models: []ModelEntry{{Name: "m", Model: "m", ContextWindow: 128000}}}
	if got := c.EffectiveHistoryTokenBudgetFor("m"); got != 96000 {
		t.Fatalf("trigger=%d", got)
	}
	if got := c.EffectiveRecentTailBudgetFor("m"); got != 12800 {
		t.Fatalf("keep=%d", got)
	}
}

func TestCompactionBudgetAssumed100k(t *testing.T) {
	c := &Config{Compaction: &CompactionConfig{CompactAtPercent: 75, KeepPercent: 10}}
	c.Model = ModelConfig{Provider: ProviderOpenAI, BaseURL: "http://m/v1", Models: []ModelEntry{{Name: "m", Model: "m"}}}
	if got := c.EffectiveHistoryTokenBudgetFor("m"); got != 75000 {
		t.Fatalf("trigger=%d", got)
	}
	if got := c.EffectiveRecentTailBudgetFor("m"); got != 10000 {
		t.Fatalf("keep=%d", got)
	}
}

func TestLegacyHistoryTokenLimitStillWorks(t *testing.T) {
	c := &Config{HistoryTokenLimit: 5000}
	c.Model = ModelConfig{Provider: ProviderOpenAI, BaseURL: "http://m/v1", Models: []ModelEntry{{Name: "m", Model: "m"}}}
	if got := c.EffectiveHistoryTokenBudgetFor("m"); got != 5000 {
		t.Fatalf("trigger=%d", got)
	}
	tail := c.EffectiveRecentTailBudgetFor("m")
	if tail != 4000 { // 5000/5=1000 clamped to 4000
		t.Fatalf("tail=%d", tail)
	}
}

func TestCompactionWinsOverLegacy(t *testing.T) {
	c := &Config{HistoryTokenLimit: 5000, Compaction: &CompactionConfig{CompactAtPercent: 75, KeepPercent: 10}}
	c.Model = ModelConfig{Provider: ProviderOpenAI, BaseURL: "http://m/v1", Models: []ModelEntry{{Name: "m", Model: "m", ContextWindow: 128000}}}
	if got := c.EffectiveHistoryTokenBudgetFor("m"); got != 96000 {
		t.Fatalf("trigger=%d", got)
	}
}

func TestCompactionKeepClamped(t *testing.T) {
	c := &Config{Compaction: &CompactionConfig{CompactAtPercent: 20, KeepPercent: 30}}
	ca, keep := c.CompactionPercents()
	if ca != 20 || keep >= ca || keep < 1 {
		t.Fatalf("got %d/%d", ca, keep)
	}
}

func TestInspectMarksHistoryTokenLimitLegacy(t *testing.T) {
	raw := []byte(`{"telegram_bot_token":"x","history_token_limit":30000,"model":{"base_url":"http://m/v1","model":"m"}}`)
	report, err := Inspect(raw)
	if err != nil {
		t.Fatal(err)
	}
	joined := strings.Join(report.Messages(), "\n")
	if !strings.Contains(joined, "history_token_limit") {
		t.Fatalf("missing legacy warning: %s", joined)
	}
}

func TestNormalizeMigratesHistoryTokenLimit(t *testing.T) {
	raw := []byte(`{"telegram_bot_token":"x","history_token_limit":30000,"model":{"base_url":"http://m/v1","model":"m","models":[{"name":"m","model":"m"}],"default":"m"}}`)
	norm, err := Normalize(raw, NormalizeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(norm, &m); err != nil {
		t.Fatal(err)
	}
	if _, ok := m["history_token_limit"]; ok {
		t.Fatal("history_token_limit should be removed")
	}
	comp, ok := m["compaction"].(map[string]any)
	if !ok {
		t.Fatalf("missing compaction: %s", norm)
	}
	// Migrated via normalizeCompactionRaw: canonical new fields derived
	// from the legacy percents (compactAt = 30000 as % of the assumed 100k
	// window = 30, so buffer 100-30=70; keep 10% of the assumed 100k
	// window = 10000 tokens), legacy fields dropped.
	if _, ok := comp["compact_at_percent"]; ok {
		t.Fatalf("compact_at_percent should be dropped after normalize: %v", comp)
	}
	if _, ok := comp["keep_percent"]; ok {
		t.Fatalf("keep_percent should be dropped after normalize: %v", comp)
	}
	if comp["auto"] != true || comp["background"] != true || comp["buffer_percent"] != float64(70) || comp["buffer_min_tokens"] != float64(16000) || comp["keep_tokens"] != float64(10000) {
		t.Fatalf("compaction new fields=%v", comp)
	}
	norm2, err := Normalize(norm, NormalizeOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if string(norm2) != string(norm) {
		t.Fatalf("not idempotent:\n%s\n---\n%s", norm, norm2)
	}
}
