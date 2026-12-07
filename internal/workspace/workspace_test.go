package workspace

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestEnsureSeedsBootstrapFiles(t *testing.T) {
	ws := t.TempDir()
	if err := Ensure(ws); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{
		FileAgents,
		FileSoul,
		FileUser,
		filepath.Join(DirMemory, FileMemory),
	} {
		data, err := os.ReadFile(filepath.Join(ws, filepath.FromSlash(name)))
		if err != nil {
			t.Fatalf("expected %s to be seeded: %v", name, err)
		}
		if strings.TrimSpace(string(data)) == "" {
			t.Fatalf("%s must not be empty", name)
		}
	}
	for _, dir := range []string{MemoryDir(ws), ContextDir(ws), SkillsDir(ws)} {
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			t.Fatalf("%s must exist: %v", dir, err)
		}
	}
	for _, skill := range []string{"find-skills", "skill-creator"} {
		data, err := os.ReadFile(SkillFile(ws, skill))
		if err != nil {
			t.Fatalf("builtin skill %s must be seeded: %v", skill, err)
		}
		if strings.TrimSpace(string(data)) == "" {
			t.Fatalf("builtin skill %s must not be empty", skill)
		}
	}
	// Only two builtins remain: find-skills + skill-creator.
}

func TestEnsureNeverOverwrites(t *testing.T) {
	ws := t.TempDir()
	custom := "# Custom agent\n"
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, FileAgents), []byte(custom), 0o644); err != nil {
		t.Fatal(err)
	}
	customSkill := "---\nname: find-skills\ndescription: Custom.\n---\n\n# Custom\n"
	skillDir := filepath.Join(SkillsDir(ws), "find-skills")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skillDir, FileSkill), []byte(customSkill), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := Ensure(ws); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(filepath.Join(ws, FileAgents))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != custom {
		t.Fatalf("existing AGENTS.md must be kept, got %q", got)
	}
	gotSkill, err := os.ReadFile(filepath.Join(skillDir, FileSkill))
	if err != nil {
		t.Fatal(err)
	}
	if string(gotSkill) != customSkill {
		t.Fatalf("existing skill must be kept, got %q", gotSkill)
	}
}

func TestAgentsPathPrefersPlural(t *testing.T) {
	ws := t.TempDir()
	if got := AgentsPath(ws); filepath.Base(got) != FileAgents {
		t.Fatalf("missing files must default to AGENTS.md, got %q", got)
	}
	if err := os.MkdirAll(ws, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(ws, FileAgent), []byte("# legacy"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := AgentsPath(ws); filepath.Base(got) != FileAgent {
		t.Fatalf("AGENT.md alias must be used when present, got %q", got)
	}
	if err := os.WriteFile(filepath.Join(ws, FileAgents), []byte("# primary"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := AgentsPath(ws); filepath.Base(got) != FileAgents {
		t.Fatalf("AGENTS.md must win over AGENT.md, got %q", got)
	}
}

func TestLoadBootstrap(t *testing.T) {
	ws := t.TempDir()
	if err := Ensure(ws); err != nil {
		t.Fatal(err)
	}
	def := Load(ws)
	if !strings.Contains(def.AgentsBody, "Puru") {
		t.Fatalf("AgentsBody must load, got %q", def.AgentsBody)
	}
	if !strings.Contains(def.Soul, "PuruClaw") {
		t.Fatalf("Soul must load, got %q", def.Soul)
	}
	if !strings.Contains(def.User, "PLACEHOLDER") {
		t.Fatalf("User template must use PLACEHOLDER token, got %q", def.User)
	}
	memoryData, err := os.ReadFile(MemoryPath(ws))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(memoryData), "# Long-Term Memory") {
		t.Fatalf("Memory template must start with the long-term header, got %q", memoryData)
	}
	boot := def.Bootstrap()
	for _, label := range []string{"## " + FileAgents, "## " + FileSoul, "## " + FileUser} {
		if !strings.Contains(boot, label) {
			t.Fatalf("bootstrap must contain %q", label)
		}
	}
}

func TestHasPlaceholders(t *testing.T) {
	if !HasPlaceholders("Name: PLACEHOLDER (optional)") {
		t.Fatal("PLACEHOLDER must be detected")
	}
	if !HasPlaceholders("Name: placeholder") {
		t.Fatal("placeholder detection must be case-insensitive")
	}
	if HasPlaceholders("Name: Budi\nLanguage: Indonesian") {
		t.Fatal("filled profile must not be flagged")
	}
}

func TestMemoryAndContextInsideMemory(t *testing.T) {
	ws := t.TempDir()
	if err := Ensure(ws); err != nil {
		t.Fatal(err)
	}
	memory := MemoryPath(ws)
	context := ContextDir(ws)
	if filepath.Dir(memory) != MemoryDir(ws) {
		t.Fatalf("MEMORY.md must live in memory/: %q", memory)
	}
	if filepath.Dir(context) != MemoryDir(ws) {
		t.Fatalf("context/ must live in memory/: %q", context)
	}
}

func TestSkillsCatalog(t *testing.T) {
	ws := t.TempDir()
	if err := Ensure(ws); err != nil {
		t.Fatal(err)
	}
	summary := BuildSkillsSummary(ws, SkillsPolicy{})
	for _, want := range []string{"<skills>", "<source>workspace</source>", "find-skills", "skill-creator"} {
		if !strings.Contains(summary, want) {
			t.Fatalf("builtin catalog must contain %q, got %q", want, summary)
		}
	}
	skillDir := filepath.Join(SkillsDir(ws), "web-design-guidelines")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "---\nname: web-design-guidelines\ndescription: Review UI code for guidelines compliance.\n---\n\n# Skill\n"
	if err := os.WriteFile(filepath.Join(skillDir, FileSkill), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	installed := ListSkills(ws)
	names := map[string]bool{}
	for _, skill := range installed {
		names[skill.Name] = true
		if skill.Source != "workspace" {
			t.Fatalf("skill source must be workspace, got %q", skill.Source)
		}
	}
	for _, want := range []string{"find-skills", "skill-creator", "web-design-guidelines"} {
		if !names[want] {
			t.Fatalf("ListSkills missing %q: %+v", want, installed)
		}
	}
	summary = BuildSkillsSummary(ws, SkillsPolicy{})
	if !strings.Contains(summary, "web-design-guidelines") || !strings.Contains(summary, "Review UI code") {
		t.Fatalf("summary must list skill name and description, got %q", summary)
	}
}

func TestListSkillsFoldedFrontmatterDescription(t *testing.T) {
	ws := t.TempDir()
	if err := Ensure(ws); err != nil {
		t.Fatal(err)
	}
	skillDir := filepath.Join(SkillsDir(ws), "ponytail")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "---\nname: ponytail\ndescription: >\n  Forces the laziest solution that actually works, simplest, shortest, most\n  minimal. Channels a senior dev who has seen everything.\nargument-hint: \"[lite|full|ultra]\"\nlicense: MIT\n---\n\n# Ponytail\n"
	if err := os.WriteFile(filepath.Join(skillDir, FileSkill), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	var desc string
	for _, s := range ListSkills(ws) {
		if s.Name == "ponytail" {
			desc = s.Description
		}
	}
	if !strings.Contains(desc, "Forces the laziest solution") || strings.Contains(desc, ">") || strings.Contains(desc, "argument-hint") {
		t.Fatalf("folded description must be flattened, got %q", desc)
	}
}

func TestSkillsPolicyOffSuppressesAll(t *testing.T) {
	ws := t.TempDir()
	if err := Ensure(ws); err != nil {
		t.Fatal(err)
	}
	off := SkillsPolicy{Mode: SkillsModeOff}
	if got := BuildSkillsSummary(ws, off); got != "" {
		t.Fatalf("off must render empty summary, got %q", got)
	}
	if off.Allows("find-skills") {
		t.Fatal("off must block every skill")
	}
}

func TestSkillsPolicyCustomAllowlist(t *testing.T) {
	ws := t.TempDir()
	if err := Ensure(ws); err != nil {
		t.Fatal(err)
	}
	custom := SkillsPolicy{Mode: SkillsModeCustom, Allow: []string{"FIND-skills"}}
	summary := BuildSkillsSummary(ws, custom)
	if !strings.Contains(summary, "find-skills") {
		t.Fatalf("allowlisted skill must stay, got %q", summary)
	}
	if strings.Contains(summary, "skill-creator") {
		t.Fatalf("non-allowlisted skill must go, got %q", summary)
	}
	if got := BuildSkillsSummary(ws, SkillsPolicy{Mode: SkillsModeCustom}); got != "" {
		t.Fatalf("custom with empty allow must render empty, got %q", got)
	}
}

func TestSkillNameFromPath(t *testing.T) {
	ws := t.TempDir()
	for path, want := range map[string]string{
		"skills/find-skills/SKILL.md": "find-skills",
		"skills/a/b/c.md":             "a",
	} {
		got, ok := SkillNameFromPath(ws, path)
		if !ok || got != want {
			t.Fatalf("SkillNameFromPath(%q) = %q,%v want %q,true", path, got, ok, want)
		}
	}
	for _, path := range []string{"", "AGENTS.md", "memory/MEMORY.md", "skills", "other/x.md"} {
		if _, ok := SkillNameFromPath(ws, path); ok {
			t.Fatalf("SkillNameFromPath(%q) must be false", path)
		}
	}
}

func TestClawicFrontmatter(t *testing.T) {
	ws := t.TempDir()
	skillDir := filepath.Join(SkillsDir(ws), "my-skill")
	if err := os.MkdirAll(skillDir, 0o755); err != nil {
		t.Fatal(err)
	}
	content := "---\nslug: my-skill\nversion: 1.2.3\ndescription: Clawic skill.\nmetadata:\n  author: tester\n...\n\n# Body\n"
	if err := os.WriteFile(filepath.Join(skillDir, FileSkill), []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	installed := ListSkills(ws)
	found := false
	for _, skill := range installed {
		if skill.Name == "my-skill" {
			found = true
			if skill.Description != "Clawic skill." {
				t.Fatalf("description = %q", skill.Description)
			}
		}
	}
	if !found {
		t.Fatalf("Clawic skill missing: %+v", installed)
	}
	body, ok := LoadSkill(ws, "my-skill")
	if !ok || !strings.Contains(body, "# Body") {
		t.Fatalf("LoadSkill clawic = %q,%v", body, ok)
	}
	if _, ok := LoadSkill(ws, "MY-SKILL"); !ok {
		t.Fatal("clawic skill must resolve case-insensitively")
	}
}

func TestProfileProgress(t *testing.T) {
	tests := []struct {
		name          string
		content       string
		filled, total int
	}{
		{name: "default template", content: DefaultUserMD, filled: 0, total: 3},
		{name: "one section filled", content: "# User\n\n## Preferences\n\n- Communication style: casual\n- Timezone: Asia/Jakarta\n- Language: Indonesian\n\n## Personal Information\n\n- Name: PLACEHOLDER (optional)\n\n## Learning Goals\n\n- PLACEHOLDER\n", filled: 1, total: 3},
		{name: "all filled", content: "# User\n\n## Preferences\n\n- Communication style: casual\n\n## Personal Information\n\n- Name: Budi\n\n## Learning Goals\n\n- Go\n", filled: 3, total: 3},
		{name: "no headings no placeholder", content: "Name: Budi\nLanguage: Indonesian\n", filled: 1, total: 1},
		{name: "empty", content: "", filled: 0, total: 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			filled, total := ProfileProgress(tt.content)
			if filled != tt.filled || total != tt.total {
				t.Fatalf("ProfileProgress() = (%d,%d), want (%d,%d)", filled, total, tt.filled, tt.total)
			}
		})
	}
}
