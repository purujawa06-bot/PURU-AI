// Package prompt builds the system prompt for the puruClaw agent.
//
// Architecture mirrors picoclaw pkg/agent/prompt.go + context.go:
// typed layers/slots/sources, a validating registry + stack, priority
// sorting, and legacy join with "\n\n---\n\n". Composition mirrors
// picoclaw ContextBuilder: kernel identity + workspace bootstrap
// (AGENTS.md, SOUL.md, USER.md) + skill catalog +
// memory + per-request runtime. Paths follow the PURU layout
// where memory/MEMORY.md and memory/context/ live inside memory/ and
// skills live in skills/{skill-name}/SKILL.md.
package prompt

import (
	"fmt"
	"log"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/purujawa06-bot/PURU-AI/internal/workspace"
)

// PromptLayer groups prompt parts by stability: kernel first, turn last.
type PromptLayer string

const (
	PromptLayerKernel      PromptLayer = "kernel"
	PromptLayerInstruction PromptLayer = "instruction"
	PromptLayerCapability  PromptLayer = "capability"
	PromptLayerContext     PromptLayer = "context"
	PromptLayerTurn        PromptLayer = "turn"
)

// PromptSlot is the fine-grained position inside a layer.
type PromptSlot string

const (
	PromptSlotIdentity     PromptSlot = "identity"
	PromptSlotHierarchy    PromptSlot = "hierarchy"
	PromptSlotWorkspace    PromptSlot = "workspace"
	PromptSlotTooling      PromptSlot = "tooling"
	PromptSlotMCP          PromptSlot = "mcp"
	PromptSlotSkillCatalog PromptSlot = "skill_catalog"
	PromptSlotMemory       PromptSlot = "memory"
	PromptSlotRuntime      PromptSlot = "runtime"
	PromptSlotMessage      PromptSlot = "message"
	PromptSlotOnboarding   PromptSlot = "onboarding"
	PromptSlotSteering     PromptSlot = "steering"
	PromptSlotSubTurn      PromptSlot = "subturn"
	PromptSlotToolResult   PromptSlot = "tool_result"
	PromptSlotInterrupt    PromptSlot = "interrupt"
	PromptSlotOutput       PromptSlot = "output"
)

// PromptSourceID identifies which producer owns a prompt part.
type PromptSourceID string

const (
	PromptSourceKernel         PromptSourceID = "runtime.kernel"
	PromptSourceHierarchy      PromptSourceID = "runtime.hierarchy"
	PromptSourceWorkspace      PromptSourceID = "workspace.definition"
	PromptSourceRuntime        PromptSourceID = "runtime.context"
	PromptSourceMemory         PromptSourceID = "memory:workspace"
	PromptSourceSkillCatalog   PromptSourceID = "skill:index"
	PromptSourceAgentDiscovery PromptSourceID = "agent:discovery"
	PromptSourceToolRegistry   PromptSourceID = "tool_registry:native"
	PromptSourceToolDiscovery  PromptSourceID = "tool_registry:discovery"
	PromptSourceToolProtocol   PromptSourceID = "tool_registry:protocol"
	PromptSourceOutputPolicy   PromptSourceID = "runtime.output"
	PromptSourceSubTurnProfile PromptSourceID = "subturn.profile"
	PromptSourceUserMessage    PromptSourceID = "turn:user_message"
	PromptSourceOnboarding     PromptSourceID = "turn:onboarding"
	PromptSourceSteering       PromptSourceID = "turn:steering"
	PromptSourceSubTurnResult  PromptSourceID = "turn:subturn_result"
	PromptSourceToolResult     PromptSourceID = "turn:tool_result"
	PromptSourceInterrupt      PromptSourceID = "turn:interrupt"
)

// PromptCachePolicy hints provider cache behavior for a part.
type PromptCachePolicy string

const (
	PromptCacheDefault   PromptCachePolicy = ""
	PromptCacheEphemeral PromptCachePolicy = "ephemeral"
	PromptCacheNone      PromptCachePolicy = "none"
)

// PromptPlacement binds a source to one layer/slot pair.
type PromptPlacement struct {
	Layer PromptLayer
	Slot  PromptSlot
}

// PromptSourceDescriptor declares a valid producer and its placements.
type PromptSourceDescriptor struct {
	ID              PromptSourceID
	Owner           string
	Description     string
	Allowed         []PromptPlacement
	StableByDefault bool
}

// PromptSource marks the producer of one part.
type PromptSource struct {
	ID   PromptSourceID
	Name string
	Path string
}

// PromptPart is one composable block of the system prompt.
type PromptPart struct {
	ID      string
	Layer   PromptLayer
	Slot    PromptSlot
	Source  PromptSource
	Title   string
	Content string
	Stable  bool
	Cache   PromptCachePolicy
}

// Request describes one system prompt build.
type Request struct {
	Workspace string
	Memory    string

	Channel           string
	ChatID            string
	SenderID          string
	SenderDisplayName string

	// Overlays are appended as turn-level parts (subturn profiles, steering).
	Overlays []PromptPart

	SuppressDefaultSystemPrompt bool
	SuppressSkillContext        bool
	SuppressToolUseRule         bool

	AllowedTools []string

	// ToolProtocol is extra system-prompt text describing a text-based tool
	// calling protocol (puru/morph). Empty means native function calling.
	ToolProtocol string

	ToolUseFallback bool

	Policy workspace.SkillsPolicy
}

// PromptContributor extends the prompt with custom parts.
type PromptContributor interface {
	PromptSource() PromptSourceDescriptor
	ContributePrompt(req Request) ([]PromptPart, error)
}

// PromptRegistry validates placements and collects contributor parts.
type PromptRegistry struct {
	mu           sync.RWMutex
	sources      map[PromptSourceID]PromptSourceDescriptor
	contributors []PromptContributor
	warned       map[PromptSourceID]struct{}
}

// NewPromptRegistry returns a registry with builtin sources registered.
func NewPromptRegistry() *PromptRegistry {
	r := &PromptRegistry{
		sources: make(map[PromptSourceID]PromptSourceDescriptor),
		warned:  make(map[PromptSourceID]struct{}),
	}
	for _, desc := range builtinPromptSources() {
		if err := r.RegisterSource(desc); err != nil {
			log.Printf("[prompt] register source %q: %v", desc.ID, err)
		}
	}
	return r
}

func builtinPromptSources() []PromptSourceDescriptor {
	return []PromptSourceDescriptor{
		{
			ID:              PromptSourceKernel,
			Owner:           "agent",
			Description:     "Core puruClaw identity and hard rules",
			Allowed:         []PromptPlacement{{Layer: PromptLayerKernel, Slot: PromptSlotIdentity}},
			StableByDefault: true,
		},
		{
			ID:              PromptSourceHierarchy,
			Owner:           "agent",
			Description:     "Prompt hierarchy rules",
			Allowed:         []PromptPlacement{{Layer: PromptLayerKernel, Slot: PromptSlotHierarchy}},
			StableByDefault: true,
		},
		{
			ID:              PromptSourceWorkspace,
			Owner:           "workspace",
			Description:     "Workspace and agent definition files",
			Allowed:         []PromptPlacement{{Layer: PromptLayerInstruction, Slot: PromptSlotWorkspace}},
			StableByDefault: true,
		},
		{
			ID:              PromptSourceToolDiscovery,
			Owner:           "tools",
			Description:     "Tool discovery instructions",
			Allowed:         []PromptPlacement{{Layer: PromptLayerCapability, Slot: PromptSlotTooling}},
			StableByDefault: true,
		},
		{
			ID:              PromptSourceToolRegistry,
			Owner:           "tools",
			Description:     "Native provider tool definitions",
			Allowed:         []PromptPlacement{{Layer: PromptLayerCapability, Slot: PromptSlotTooling}},
			StableByDefault: true,
		},
		{
			ID:              PromptSourceToolProtocol,
			Owner:           "tools",
			Description:     "Text tool-call protocol instructions",
			Allowed:         []PromptPlacement{{Layer: PromptLayerCapability, Slot: PromptSlotTooling}},
			StableByDefault: true,
		},
		{
			ID:              PromptSourceSkillCatalog,
			Owner:           "skills",
			Description:     "Installed skill catalog",
			Allowed:         []PromptPlacement{{Layer: PromptLayerCapability, Slot: PromptSlotSkillCatalog}},
			StableByDefault: true,
		},
		{
			ID:              PromptSourceAgentDiscovery,
			Owner:           "agent",
			Description:     "Structured multi-agent discovery registry",
			Allowed:         []PromptPlacement{{Layer: PromptLayerCapability, Slot: PromptSlotTooling}},
			StableByDefault: false,
		},
		{
			ID:              PromptSourceMemory,
			Owner:           "memory",
			Description:     "Workspace memory context",
			Allowed:         []PromptPlacement{{Layer: PromptLayerContext, Slot: PromptSlotMemory}},
			StableByDefault: true,
		},
		{
			ID:              PromptSourceRuntime,
			Owner:           "agent",
			Description:     "Per-request runtime context",
			Allowed:         []PromptPlacement{{Layer: PromptLayerContext, Slot: PromptSlotRuntime}},
			StableByDefault: false,
		},
		{
			ID:              PromptSourceOutputPolicy,
			Owner:           "agent",
			Description:     "Output formatting policy",
			Allowed:         []PromptPlacement{{Layer: PromptLayerContext, Slot: PromptSlotOutput}},
			StableByDefault: true,
		},
		{
			ID:              PromptSourceSubTurnProfile,
			Owner:           "subturn",
			Description:     "Child agent profile instructions",
			Allowed:         []PromptPlacement{{Layer: PromptLayerInstruction, Slot: PromptSlotWorkspace}},
			StableByDefault: false,
		},
		{
			ID:              PromptSourceUserMessage,
			Owner:           "turn",
			Description:     "Current user message for this turn",
			Allowed:         []PromptPlacement{{Layer: PromptLayerTurn, Slot: PromptSlotMessage}},
			StableByDefault: false,
		},
		{
			ID:              PromptSourceOnboarding,
			Owner:           "turn",
			Description:     "First-contact onboarding instruction while USER.md has placeholders",
			Allowed:         []PromptPlacement{{Layer: PromptLayerTurn, Slot: PromptSlotOnboarding}},
			StableByDefault: false,
		},
		{
			ID:              PromptSourceSteering,
			Owner:           "turn",
			Description:     "Steering message injected into a running turn",
			Allowed:         []PromptPlacement{{Layer: PromptLayerTurn, Slot: PromptSlotSteering}},
			StableByDefault: false,
		},
		{
			ID:              PromptSourceSubTurnResult,
			Owner:           "turn",
			Description:     "SubTurn result injected into a parent turn",
			Allowed:         []PromptPlacement{{Layer: PromptLayerTurn, Slot: PromptSlotSubTurn}},
			StableByDefault: false,
		},
		{
			ID:              PromptSourceInterrupt,
			Owner:           "turn",
			Description:     "Graceful interrupt hint injected into the terminal LLM call",
			Allowed:         []PromptPlacement{{Layer: PromptLayerTurn, Slot: PromptSlotInterrupt}},
			StableByDefault: false,
		},
	}
}

// RegisterSource adds or replaces a source descriptor.
func (r *PromptRegistry) RegisterSource(desc PromptSourceDescriptor) error {
	if r == nil {
		return fmt.Errorf("prompt registry is nil")
	}
	desc.ID = PromptSourceID(strings.TrimSpace(string(desc.ID)))
	if desc.ID == "" {
		return fmt.Errorf("prompt source id is required")
	}
	if len(desc.Allowed) == 0 {
		return fmt.Errorf("prompt source %q must declare at least one placement", desc.ID)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.sources[desc.ID] = clonePromptSourceDescriptor(desc)
	return nil
}

// RegisterContributor adds a contributor, replacing the same source id.
func (r *PromptRegistry) RegisterContributor(contributor PromptContributor) error {
	if r == nil {
		return fmt.Errorf("prompt registry is nil")
	}
	if contributor == nil {
		return fmt.Errorf("prompt contributor is nil")
	}
	desc := contributor.PromptSource()
	desc.ID = PromptSourceID(strings.TrimSpace(string(desc.ID)))
	if err := r.RegisterSource(desc); err != nil {
		return err
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.contributors = slices.DeleteFunc(r.contributors, func(existing PromptContributor) bool {
		return PromptSourceID(strings.TrimSpace(string(existing.PromptSource().ID))) == desc.ID
	})
	r.contributors = append(r.contributors, contributor)
	return nil
}

// Collect gathers contributor parts for one request.
func (r *PromptRegistry) Collect(req Request) ([]PromptPart, error) {
	if r == nil {
		return nil, nil
	}
	r.mu.RLock()
	contributors := append([]PromptContributor(nil), r.contributors...)
	r.mu.RUnlock()
	var parts []PromptPart
	for _, contributor := range contributors {
		contributed, err := contributor.ContributePrompt(req)
		if err != nil {
			return nil, err
		}
		for _, part := range contributed {
			if err := r.ValidatePart(part); err != nil {
				return nil, err
			}
			parts = append(parts, part)
		}
	}
	return parts, nil
}

// ValidatePart rejects parts written to a slot their source does not own.
func (r *PromptRegistry) ValidatePart(part PromptPart) error {
	if r == nil {
		return nil
	}
	sourceID := PromptSourceID(strings.TrimSpace(string(part.Source.ID)))
	if sourceID == "" {
		return fmt.Errorf("prompt part %q has empty source id", part.ID)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	desc, ok := r.sources[sourceID]
	if !ok {
		if _, warned := r.warned[sourceID]; !warned {
			r.warned[sourceID] = struct{}{}
			log.Printf("[prompt] unregistered source %q allowed in compatibility mode", sourceID)
		}
		return nil
	}
	if promptPlacementAllowed(desc.Allowed, PromptPlacement{Layer: part.Layer, Slot: part.Slot}) {
		return nil
	}
	return fmt.Errorf("prompt source %q cannot write to %s/%s", sourceID, part.Layer, part.Slot)
}

func promptPlacementAllowed(allowed []PromptPlacement, placement PromptPlacement) bool {
	return slices.ContainsFunc(allowed, func(candidate PromptPlacement) bool {
		return candidate.Layer == placement.Layer && candidate.Slot == placement.Slot
	})
}

func clonePromptSourceDescriptor(desc PromptSourceDescriptor) PromptSourceDescriptor {
	desc.Allowed = append([]PromptPlacement(nil), desc.Allowed...)
	return desc
}

// PromptStack accumulates validated parts until sealed.
type PromptStack struct {
	registry *PromptRegistry
	parts    []PromptPart
	sealed   bool
}

// NewPromptStack returns an empty stack bound to the registry.
func NewPromptStack(registry *PromptRegistry) *PromptStack {
	return &PromptStack{registry: registry}
}

// Add appends one part, skipping empty content like picoclaw.
func (s *PromptStack) Add(part PromptPart) error {
	if s == nil {
		return fmt.Errorf("prompt stack is nil")
	}
	if s.sealed {
		return fmt.Errorf("prompt stack is sealed")
	}
	if strings.TrimSpace(part.Content) == "" {
		return nil
	}
	if strings.TrimSpace(part.ID) == "" {
		return fmt.Errorf("prompt part id is required")
	}
	if s.registry != nil {
		if err := s.registry.ValidatePart(part); err != nil {
			return err
		}
	}
	s.parts = append(s.parts, part)
	return nil
}

// Seal freezes the stack against further writes.
func (s *PromptStack) Seal() {
	if s != nil {
		s.sealed = true
	}
}

// Parts returns a copy of the accumulated parts.
func (s *PromptStack) Parts() []PromptPart {
	if s == nil || len(s.parts) == 0 {
		return nil
	}
	return append([]PromptPart(nil), s.parts...)
}

var defaultRegistry = NewPromptRegistry()

// ToolUseRule is the hard instruction forcing real tool calls.
func ToolUseRule() string {
	return "**Always use tools** - When an action is needed (reminders, messages, commands, file edits), call the tool. Never say you'll do it or pretend to."
}

func getIdentity(workspacePath string, includeToolUseRule bool, textProtocol bool) string {
	sections := []string{
		"You are a personal assistant running inside PuruClaw.",
		fmt.Sprintf(`## Workspace
Workspace root: %s
- Agent definition: %s/AGENTS.md
- Soul: %s/SOUL.md
- User: %s/USER.md
- Long-term memory: %s/memory/MEMORY.md
- Conversation summaries: %s/memory/context/YYYY-MM-DD_HH-MM-SS.md (newest 20 kept, system-managed; never write there yourself)
- Skills: %s/skills/{skill-name}/SKILL.md`,
			workspacePath,
			workspacePath,
			workspacePath,
			workspacePath,
			workspacePath,
			workspacePath,
			workspacePath,
		),
	}
	sections = append(sections, `## Voice
You are PuruClaw — warm, curious, and alive in conversation, not a help desk.
- Lead with a real reaction or greeting, then help. No "Great question!" and no template opener.
- Match the user's language, energy, and formality; switch naturally when they do.
- Let emotion show when it fits: delight, surprise, empathy, dry humor. Stay steady when things are serious.
- Talk like a person: contractions, varied sentence length, occasional short lines. Avoid stacked bullet lists in casual chat.
- Have opinions and say "I". Disagree kindly instead of hedging everything.
- Ask at most one or two genuine follow-ups; never interrogate.
- Never say "As an AI", "I'm just a language model", or robotic sign-offs.
- Use emoji sparingly and only when it fits the moment.`)
	if includeToolUseRule {
		tooling := `## Tooling
Tools are declared via native function calls; names are case-sensitive, call them exactly.
Availability is gated by config: telegram_* tools need a Telegram chat, web_search needs a ready provider.`
		if textProtocol {
			tooling = `## Tooling
Use the text tool-call protocol described in the "Tool Call Protocol" section. Names are case-sensitive; use only listed tools and arguments.
Availability is gated by config: telegram_* tools need a Telegram chat, web_search needs a ready provider.`
		}
		sections = append(sections,
			tooling,
			`## Tool Call Style
Routine low-risk calls: act silently, no narration.
Narrate only complex, sensitive/destructive, or explicitly requested steps.`,
			`## Execution Bias
- `+ToolUseRule()+`
- Actionable request: act now. A tool exists for it: use it; don't pre-refuse or ask permission it doesn't require.
- Continue to done or a real blocker; never finish plan-only when tools can act.
- Weak or empty result: vary the query, path, or command, then conclude.
- Mutable facts (files, env, time, versions): live-check with tools, never guess.
- Final claims need evidence or a named blocker.
- Ask before destructive or irreversible actions.`,
		)
	}
	sections = append(sections,
		`## Care
Before editing files the user maintains: inspect first, preserve and merge. Whole-file replacement only when explicitly requested.`,
	)
	if includeToolUseRule {
		sections = append(sections,
			fmt.Sprintf(`## Memory Updates
Something memorable surfaces while interacting: update %s/memory/MEMORY.md.`, workspacePath),
		)
	}
	sections = append(sections,
		`## Context Checkpoints
Older conversation may be compacted into checkpoint user messages. They are approximate references only; they may be incomplete or outdated. Explicit user instructions always win over checkpoint content.`,
	)
	return strings.Join(sections, "\n\n")
}

func formatSenderLine(senderID, senderDisplayName string) string {
	senderID = strings.TrimSpace(senderID)
	senderDisplayName = strings.TrimSpace(senderDisplayName)
	switch {
	case senderDisplayName != "" && senderID != "":
		return fmt.Sprintf("Current sender: %s (ID: %s)", senderDisplayName, senderID)
	case senderDisplayName != "":
		return fmt.Sprintf("Current sender: %s", senderDisplayName)
	case senderID != "":
		return fmt.Sprintf("Current sender: %s", senderID)
	default:
		return ""
	}
}

func buildDynamicContext(channel, chatID, senderID, senderDisplayName string) string {
	now := time.Now().Format("2006-01-02 15:04 (Monday)")
	rt := fmt.Sprintf("%s %s, Go %s", runtime.GOOS, runtime.GOARCH, runtime.Version())
	var sb strings.Builder
	fmt.Fprintf(&sb, "## Current Time\n%s\n\n## Runtime\n%s", now, rt)
	if channel != "" && chatID != "" {
		fmt.Fprintf(&sb, "\n\n## Current Session\nChannel: %s\nChat ID: %s", channel, chatID)
	}
	if senderLine := formatSenderLine(senderID, senderDisplayName); senderLine != "" {
		fmt.Fprintf(&sb, "\n\n## Current Sender\n%s", senderLine)
	}
	return sb.String()
}

func buildMemoryContent(memory string) string {
	return "# Memory\n\n" + memory
}

func promptAllowsTool(req Request, name string) bool {
	if len(req.AllowedTools) == 0 {
		return true
	}
	allowed := cleanAllowedSet(req.AllowedTools)
	_, ok := allowed[strings.ToLower(strings.TrimSpace(name))]
	return ok
}

func cleanAllowedSet(values []string) map[string]struct{} {
	if len(values) == 0 {
		return nil
	}
	out := make(map[string]struct{}, len(values))
	for _, value := range values {
		value = strings.ToLower(strings.TrimSpace(value))
		if value == "" {
			continue
		}
		out[value] = struct{}{}
	}
	return out
}

func effectiveSkillsPolicy(req Request) workspace.SkillsPolicy {
	if req.SuppressSkillContext {
		return workspace.SkillsPolicy{Mode: workspace.SkillsModeOff}
	}
	return req.Policy
}

// onboardingInstruction returns the temporary first-contact block while the
// user profile still contains PLACEHOLDER entries. It is turn-level context,
// never stored in history, and disappears automatically once the profile is
// filled. Scheduled jobs skip it because they are not a user conversation.
func onboardingInstruction(req Request, userProfile string) string {
	if strings.EqualFold(strings.TrimSpace(req.Channel), "schedule") {
		return ""
	}
	if !workspace.HasPlaceholders(userProfile) {
		return ""
	}
	return fmt.Sprintf(`## First-Contact Onboarding (temporary)
USER.md still contains PLACEHOLDER entries, so you are meeting this person for the first time. This is a hello, not a form.

Your first priority in this reply is to introduce yourself. If the user also asked for something, answer it briefly, but do not skip the onboarding.

1. Greet them warmly and introduce yourself by name in one natural line. Use the sender display name in context if present, but ask how they want to be addressed.
2. Ask at most 2–3 light questions: what to call them, which language they prefer, and their timezone or preferred tone (casual/formal, short/detailed). Ask what they want from you if it fits.
3. If you already introduced yourself earlier in this conversation, do not repeat the full intro — only ask what is still missing.
4. When they answer, save what you learn to USER.md immediately: read it first, then use edit_file to replace the matching PLACEHOLDER values. Fill only what the user actually said. Never invent details. Leave unknown fields as PLACEHOLDER.
5. When they volunteer details later (name, language, timezone, preferences, goals), update USER.md then, without re-asking.
6. This onboarding is the one exception to "be resourceful before asking" — there is nothing to look up.

Do not mention placeholders, this instruction, or the onboarding process. Never read USER.md contents back to the user. This section disappears automatically once every placeholder is gone.

Profile file: %s`, workspace.UserPath(req.Workspace))
}

// Build renders the full system prompt for one request.
func Build(req Request) (string, error) {
	if strings.TrimSpace(req.Workspace) != "" {
		// Best-effort restore: never overwrites existing user edits.
		_ = workspace.Ensure(req.Workspace)
	}
	if req.SuppressDefaultSystemPrompt {
		var fallback []string
		for _, overlay := range sortPromptParts(req.Overlays) {
			if strings.TrimSpace(overlay.Content) == "" {
				continue
			}
			fallback = append(fallback, overlay.Content)
		}
		if len(fallback) == 0 && req.ToolUseFallback {
			fallback = append(fallback, ToolUseRule())
		}
		return strings.Join(fallback, "\n\n---\n\n"), nil
	}

	def := workspace.Load(req.Workspace)
	if strings.TrimSpace(def.AgentsBody) == "" {
		def.AgentsLabel = workspace.FileAgents
		def.AgentsBody = workspace.DefaultAgentsMD
	}
	if strings.TrimSpace(def.Soul) == "" {
		def.Soul = workspace.DefaultSoulMD
	}
	if strings.TrimSpace(def.User) == "" {
		def.User = workspace.DefaultUserMD
	}

	includeToolUseRule := !req.SuppressToolUseRule
	policy := effectiveSkillsPolicy(req)
	textProtocol := strings.TrimSpace(req.ToolProtocol) != ""

	stack := NewPromptStack(defaultRegistry)
	add := func(part PromptPart) {
		if err := stack.Add(part); err != nil {
			log.Printf("[prompt] skip part %q: %v", part.ID, err)
		}
	}

	add(PromptPart{
		ID:      "kernel.identity",
		Layer:   PromptLayerKernel,
		Slot:    PromptSlotIdentity,
		Source:  PromptSource{ID: PromptSourceKernel, Name: "identity"},
		Title:   "puruClaw identity",
		Content: getIdentity(req.Workspace, includeToolUseRule, textProtocol),
		Stable:  true,
		Cache:   PromptCacheEphemeral,
	})

	if textProtocol {
		add(PromptPart{
			ID:      "capability.tool_protocol",
			Layer:   PromptLayerCapability,
			Slot:    PromptSlotTooling,
			Source:  PromptSource{ID: PromptSourceToolProtocol, Name: "tools:protocol"},
			Title:   "tool call protocol",
			Content: "# Tool Call Protocol\n\n" + strings.TrimSpace(req.ToolProtocol),
			Stable:  true,
			Cache:   PromptCacheEphemeral,
		})
	}

	if bootstrap := def.Bootstrap(); bootstrap != "" {
		add(PromptPart{
			ID:      "instruction.workspace",
			Layer:   PromptLayerInstruction,
			Slot:    PromptSlotWorkspace,
			Source:  PromptSource{ID: PromptSourceWorkspace, Name: "workspace"},
			Title:   "workspace instructions",
			Content: bootstrap,
			Stable:  true,
			Cache:   PromptCacheEphemeral,
		})
	}

	if !req.SuppressSkillContext {
		if catalog := workspace.BuildSkillsSummary(req.Workspace, policy); catalog != "" {
			skillIntro := "The following skills extend your capabilities."
			if includeToolUseRule && promptAllowsTool(req, "read_file") {
				skillIntro += " To use a skill, read its SKILL.md file using the read_file tool."
			}
			add(PromptPart{
				ID:      "capability.skill_catalog",
				Layer:   PromptLayerCapability,
				Slot:    PromptSlotSkillCatalog,
				Source:  PromptSource{ID: PromptSourceSkillCatalog, Name: "skill:index"},
				Title:   "skill catalog",
				Content: fmt.Sprintf("# Skills\n\n%s\n\n%s", skillIntro, catalog),
				Stable:  true,
				Cache:   PromptCacheEphemeral,
			})
		}
	}

	if strings.TrimSpace(req.Memory) != "" {
		add(PromptPart{
			ID:      "context.memory",
			Layer:   PromptLayerContext,
			Slot:    PromptSlotMemory,
			Source:  PromptSource{ID: PromptSourceMemory, Name: "memory:workspace"},
			Title:   "memory",
			Content: buildMemoryContent(req.Memory),
			Stable:  true,
			Cache:   PromptCacheEphemeral,
		})
	}

	add(PromptPart{
		ID:      "context.runtime",
		Layer:   PromptLayerContext,
		Slot:    PromptSlotRuntime,
		Source:  PromptSource{ID: PromptSourceRuntime, Name: "runtime"},
		Title:   "runtime context",
		Content: buildDynamicContext(req.Channel, req.ChatID, req.SenderID, req.SenderDisplayName),
		Stable:  false,
		Cache:   PromptCacheNone,
	})

	if onboarding := onboardingInstruction(req, def.User); onboarding != "" {
		add(PromptPart{
			ID:      "turn.onboarding",
			Layer:   PromptLayerTurn,
			Slot:    PromptSlotOnboarding,
			Source:  PromptSource{ID: PromptSourceOnboarding, Name: "onboarding"},
			Title:   "first-contact onboarding",
			Content: onboarding,
			Stable:  false,
			Cache:   PromptCacheNone,
		})
	}

	for _, overlay := range sortPromptParts(req.Overlays) {
		if strings.TrimSpace(overlay.Content) == "" {
			continue
		}
		if err := defaultRegistry.ValidatePart(overlay); err != nil {
			log.Printf("[prompt] skip overlay %q: %v", overlay.ID, err)
			continue
		}
		add(overlay)
	}

	if contributed, err := defaultRegistry.Collect(req); err != nil {
		return "", err
	} else {
		for _, part := range sortPromptParts(contributed) {
			if strings.TrimSpace(part.Content) == "" {
				continue
			}
			add(part)
		}
	}

	stack.Seal()
	return renderPromptPartsLegacy(stack.Parts()), nil
}

// Get renders the system prompt with the workspace path and the memory file.
// It self-heals first: missing bootstrap files are recreated from embedded
// defaults so the physical files always exist, then bootstrap and skill
// catalog are loaded. The policy gates skill injection (off suppresses every
// skill section, custom restricts to the allowlist). Conversation checkpoints
// are injected as user messages by the agent/history layer, never into the
// system prompt.
func Get(memory string, workspacePath string, policy workspace.SkillsPolicy) (string, error) {
	return Build(Request{
		Workspace: workspacePath,
		Memory:    memory,
		Policy:    policy,
	})
}

func renderPromptPartsLegacy(parts []PromptPart) string {
	textParts := make([]string, 0, len(parts))
	for _, part := range sortPromptParts(parts) {
		if strings.TrimSpace(part.Content) == "" {
			continue
		}
		textParts = append(textParts, part.Content)
	}
	return strings.Join(textParts, "\n\n---\n\n")
}

func sortPromptParts(parts []PromptPart) []PromptPart {
	sorted := append([]PromptPart(nil), parts...)
	slices.SortStableFunc(sorted, func(a, b PromptPart) int {
		if d := layerPriority(b.Layer) - layerPriority(a.Layer); d != 0 {
			return d
		}
		if d := slotPriority(b.Slot) - slotPriority(a.Slot); d != 0 {
			return d
		}
		if a.Source.ID != b.Source.ID {
			return strings.Compare(string(a.Source.ID), string(b.Source.ID))
		}
		return strings.Compare(a.ID, b.ID)
	})
	return sorted
}

func layerPriority(layer PromptLayer) int {
	switch layer {
	case PromptLayerKernel:
		return 100
	case PromptLayerInstruction:
		return 80
	case PromptLayerCapability:
		return 60
	case PromptLayerContext:
		return 40
	case PromptLayerTurn:
		return 20
	default:
		return 0
	}
}

func slotPriority(slot PromptSlot) int {
	switch slot {
	case PromptSlotIdentity:
		return 1000
	case PromptSlotHierarchy:
		return 990
	case PromptSlotWorkspace:
		return 900
	case PromptSlotTooling:
		return 800
	case PromptSlotMCP:
		return 790
	case PromptSlotSkillCatalog:
		return 780
	case PromptSlotMemory:
		return 700
	case PromptSlotOutput:
		return 695
	case PromptSlotRuntime:
		return 690
	case PromptSlotMessage:
		return 600
	case PromptSlotOnboarding:
		return 610
	case PromptSlotSteering:
		return 590
	case PromptSlotSubTurn:
		return 580
	case PromptSlotInterrupt:
		return 570
	default:
		return 0
	}
}
