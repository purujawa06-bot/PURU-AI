package ai

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/tmc/langchaingo/llms"

	"github.com/purujawa06-bot/PURU-AI/internal/ai/genai"
	"github.com/purujawa06-bot/PURU-AI/internal/ai/openai"
	"github.com/purujawa06-bot/PURU-AI/internal/config"
)

// ModelInfo describes a selectable configured model.
type ModelInfo struct {
	Name        string
	Provider    config.ModelProvider
	Model       string
	BaseURL     string
	Default     bool
	ToolsMethod config.ToolsMethod
}

// ModelRegistry holds configured models and resolves per-request selection.
type ModelRegistry struct {
	mu       sync.RWMutex
	default_ string
	order    []string
	models   map[string]llms.Model
	info     map[string]ModelInfo
}

// NewModelRegistry builds all configured models. Each model is wrapped with the
// existing retry policy.
func NewModelRegistry(cfg *config.Config, hc *http.Client) (*ModelRegistry, error) {
	if cfg == nil {
		return nil, fmt.Errorf("config is nil")
	}
	resolved, err := cfg.Model.ResolvedModels()
	if err != nil {
		return nil, err
	}
	def, err := cfg.Model.DefaultModelName()
	if err != nil {
		return nil, err
	}
	r := &ModelRegistry{
		default_: def,
		models:   map[string]llms.Model{},
		info:     map[string]ModelInfo{},
	}
	for _, m := range resolved {
		key := strings.ToLower(strings.TrimSpace(m.Name))
		if _, exists := r.models[key]; exists {
			continue
		}
		llm, err := buildResolvedModel(m, hc)
		if err != nil {
			return nil, fmt.Errorf("build model %q: %w", m.Name, err)
		}
		r.order = append(r.order, m.Name)
		r.models[key] = llm
		r.info[key] = ModelInfo{
			Name:        m.Name,
			Provider:    m.Provider,
			Model:       m.Model,
			BaseURL:     m.BaseURL,
			Default:     strings.EqualFold(m.Name, def),
			ToolsMethod: m.ToolsMethod,
		}
	}
	if r.Default() == nil {
		return nil, fmt.Errorf("no models configured")
	}
	return r, nil
}

func buildResolvedModel(m config.ResolvedModel, hc *http.Client) (llms.Model, error) {
	var (
		inner llms.Model
		err   error
	)
	switch m.Provider {
	case config.ProviderOpenAI:
		inner, err = openai.New(m.BaseURL, m.APIKey, m.Model, hc)
	case config.ProviderGenAI:
		inner, err = genai.New(context.Background(), genai.Options{
			APIKey:  m.APIKey,
			Model:   m.Model,
			BaseURL: m.BaseURL,
			HTTP:    hc,
		})
	default:
		return nil, fmt.Errorf("unsupported provider %q", m.Provider)
	}
	if err != nil {
		return nil, err
	}
	return &retryModel{inner: inner}, nil
}

// Default returns the default model.
func (r *ModelRegistry) Default() llms.Model {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.models[strings.ToLower(r.default_)]
}

// DefaultName returns the default model alias.
func (r *ModelRegistry) DefaultName() string {
	if r == nil {
		return ""
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.default_
}

// Resolve returns the named model or the default when name is empty/unknown.
func (r *ModelRegistry) Resolve(name string) (llms.Model, string, bool) {
	if r == nil {
		return nil, "", false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if strings.TrimSpace(name) != "" {
		if m, ok := r.models[strings.ToLower(strings.TrimSpace(name))]; ok {
			info := r.info[strings.ToLower(strings.TrimSpace(name))]
			return m, info.Name, true
		}
		log.Printf("[ai] unknown model %q, falling back to default %q", name, r.default_)
	}
	return r.models[strings.ToLower(r.default_)], r.default_, strings.TrimSpace(name) == ""
}

// Info returns configured models in config order.
func (r *ModelRegistry) Info() []ModelInfo {
	if r == nil {
		return nil
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]ModelInfo, 0, len(r.order))
	for _, name := range r.order {
		out = append(out, r.info[strings.ToLower(name)])
	}
	return out
}

// Has reports whether a model alias exists.
func (r *ModelRegistry) Has(name string) bool {
	if r == nil {
		return false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	_, ok := r.models[strings.ToLower(strings.TrimSpace(name))]
	return ok
}

// ToolsMethodFor returns the configured tools method for the named model (or
// default when empty/unknown). The bool reports whether a named model was found.
func (r *ModelRegistry) ToolsMethodFor(name string) (config.ToolsMethod, bool) {
	if r == nil {
		return config.ToolsNative, false
	}
	r.mu.RLock()
	defer r.mu.RUnlock()
	if strings.TrimSpace(name) != "" {
		if info, ok := r.info[strings.ToLower(strings.TrimSpace(name))]; ok {
			if info.ToolsMethod == "" {
				return config.ToolsNative, true
			}
			return info.ToolsMethod, true
		}
	}
	if info, ok := r.info[strings.ToLower(r.default_)]; ok {
		if info.ToolsMethod == "" {
			return config.ToolsNative, strings.TrimSpace(name) == ""
		}
		return info.ToolsMethod, strings.TrimSpace(name) == ""
	}
	return config.ToolsNative, strings.TrimSpace(name) == ""
}
