package dashboard

import (
	"context"
	json "encoding/json/v2"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"

	"9router/proxy/internal/log"
	"9router/proxy/internal/providers"
)

// openCodeGoModelsURL is OpenCode Go's live catalogue. It is a var so tests can
// point it at an httptest server; production never mutates it.
var openCodeGoModelsURL = "https://opencode.ai/inference/go/v1/models"

// openCodeGoCatalogEntry is one row of the Go catalogue. The feed publishes
// per-model modalities, reasoning effort vocabulary, lane declarations and
// token limits, so new ids can be discovered with honest caps instead of
// falling through to static heuristics.
type openCodeGoCatalogEntry struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Type           string         `json:"type"`
	RecommendedAPI string         `json:"recommended_api"`
	API            map[string]any `json:"api"`
	Modalities     struct {
		Input []string `json:"input"`
	} `json:"modalities"`
	Capabilities struct {
		Tools struct {
			Supported bool `json:"supported"`
		} `json:"tools"`
		Reasoning struct {
			Supported bool     `json:"supported"`
			Toggle    bool     `json:"toggle"`
			Effort    []string `json:"effort"`
		} `json:"reasoning"`
	} `json:"capabilities"`
	Limit struct {
		Context int `json:"context"`
		Output  int `json:"output"`
	} `json:"limit"`
}

func (e openCodeGoCatalogEntry) hasInputPrefix(prefix string) bool {
	for _, m := range e.Modalities.Input {
		lower := strings.ToLower(m)
		if lower == prefix || strings.HasPrefix(lower, prefix+"/") {
			return true
		}
	}
	return false
}

func openCodeGoLaneFormat(name string) (string, bool) {
	switch strings.ToLower(strings.TrimSpace(name)) {
	case "chat-completions", "chat_completions", "openai":
		return providers.FormatOpenAI, true
	case "responses", "openai-responses":
		return providers.FormatOpenAIResponses, true
	case "messages":
		return providers.FormatClaude, true
	}
	return "", false
}

// declaredFormats mirrors chat.declaredModelFormats: OpenCode states `api`
// (a map keyed by lane name) plus `recommended_api`, and only the three
// conversation lanes this gateway routes count.
func (e openCodeGoCatalogEntry) declaredFormats() *providers.ModelFormats {
	lanes := map[string]bool{}
	for name := range e.API {
		if lane, ok := openCodeGoLaneFormat(name); ok {
			lanes[lane] = true
		}
	}
	if lane, ok := openCodeGoLaneFormat(e.RecommendedAPI); ok {
		lanes[lane] = true
	}
	if len(lanes) == 0 {
		return nil
	}
	supported := make([]string, 0, len(lanes))
	for lane := range lanes {
		supported = append(supported, lane)
	}
	slices.Sort(supported)
	target := supported[0]
	if lane, ok := openCodeGoLaneFormat(e.RecommendedAPI); ok {
		target = lane
	}
	return &providers.ModelFormats{TargetFormat: target, SupportedFormats: supported}
}

func (e openCodeGoCatalogEntry) thinkingFormat(formats *providers.ModelFormats) string {
	// Gemini ids route through the Gemini executor regardless of the lane
	// names OCG uses for them (`generate-content` / `interactions`).
	if strings.HasPrefix(strings.ToLower(e.ID), "gemini-") {
		return "gemini-level"
	}
	if formats != nil && len(formats.SupportedFormats) == 1 && formats.SupportedFormats[0] == providers.FormatClaude {
		return "claude-adaptive"
	}
	return "openai"
}

// dynamicMeta turns the feed's declaration into the provider capability block
// and effort set. It overrides name-pattern guesses for discovered ids, so a
// new MiniMax/GLM/Qwen id speaks the OpenAI reasoning_effort vocabulary the
// chat lane actually serves instead of the family writer's dialect.
func (e openCodeGoCatalogEntry) dynamicMeta(formats *providers.ModelFormats) providers.DynamicModelMeta {
	levels := slices.Clone(e.Capabilities.Reasoning.Effort)
	if levels == nil {
		levels = []string{}
	}
	canDisable := e.Capabilities.Reasoning.Toggle || slices.Contains(levels, "none")
	if canDisable && len(levels) > 0 && !slices.Contains(levels, "none") {
		levels = append([]string{"none"}, levels...)
	}
	reasoning := e.Capabilities.Reasoning.Supported || len(levels) > 0
	format := e.thinkingFormat(formats)
	tools := e.Capabilities.Tools.Supported
	caps := providers.Capabilities{
		Vision:                  e.hasInputPrefix("image"),
		PDF:                     e.hasInputPrefix("application/pdf"),
		AudioInput:              e.hasInputPrefix("audio"),
		VideoInput:              e.hasInputPrefix("video"),
		Reasoning:               reasoning,
		Tools:                   tools,
		ThinkingFormat:          format,
		ThinkingCanDisable:      &canDisable,
		ThinkingEffortSupported: format == "openai" && len(levels) > 0,
		ContextWindow:           e.Limit.Context,
		MaxOutput:               e.Limit.Output,
	}
	return providers.DynamicModelMeta{
		Capabilities:      caps,
		ThinkingLevels:    levels,
		HasThinkingLevels: len(levels) > 0,
	}
}

// fetchOpenCodeGoDashboardModels lists OpenCode Go's live catalogue. The
// provider has no entry in the shared modelsListURL table and no branch in
// writeConnectionModels, so Sync Models used to skip every active Go
// connection; new ids the Go endpoint publishes (for example
// kimi-k3.1-pro-fast and glm-5.3-fast) never reached the dashboard catalog.
//
// It also publishes the feed's lane contracts and capability metadata into the
// provider registry, so both the sync import and later chat requests route the
// newly discovered ids on the lane they actually serve (a messages-only Qwen
// must not be sent to /chat/completions).
func fetchOpenCodeGoDashboardModels(ctx context.Context, apiKey string) ([]map[string]any, error) {
	status, body, err := validateProbeDo(ctx, http.MethodGet, openCodeGoModelsURL, opencodeProbeHeaders(apiKey, false), nil)
	if err != nil {
		return nil, fmt.Errorf("fetch OpenCode Go models: %w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("OpenCode Go models answered %d", status)
	}
	var payload struct {
		Data   []openCodeGoCatalogEntry `json:"data"`
		Models []openCodeGoCatalogEntry `json:"models"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("invalid OpenCode Go models response: %w", err)
	}
	raw := payload.Data
	if len(raw) == 0 {
		raw = payload.Models
	}
	static := make(map[string]bool)
	for _, id := range providers.GetProviderModels("opencode-go") {
		static[id] = true
	}
	items := make([]map[string]any, 0, len(raw))
	declaredFormats := make(map[string]providers.ModelFormats)
	dynamicMeta := make(map[string]providers.DynamicModelMeta)
	seen := make(map[string]bool)
	for _, entry := range raw {
		id := strings.TrimSpace(entry.ID)
		if id == "" || seen[id] {
			continue
		}
		kind := strings.ToLower(strings.TrimSpace(entry.Type))
		if kind != "" && kind != "chat" {
			continue
		}
		seen[id] = true
		if !static[id] {
			formats := entry.declaredFormats()
			if formats != nil {
				declaredFormats[id] = *formats
			}
			dynamicMeta[id] = entry.dynamicMeta(formats)
		}
		item := map[string]any{
			"id":          id,
			"name":        strings.TrimSpace(entry.Name),
			"isVL":        entry.hasInputPrefix("image"),
			"isReasoning": entry.Capabilities.Reasoning.Supported || len(entry.Capabilities.Reasoning.Effort) > 0,
		}
		if item["name"] == "" {
			item["name"] = id
		}
		if entry.Limit.Context > 0 {
			item["contextLength"] = entry.Limit.Context
		}
		if entry.Limit.Output > 0 {
			item["maxOutputTokens"] = entry.Limit.Output
		}
		items = append(items, item)
	}
	if len(declaredFormats) > 0 {
		providers.SetDynamicModelFormats("opencode-go", declaredFormats)
	}
	if len(dynamicMeta) > 0 {
		providers.SetDynamicModelMeta("opencode-go", dynamicMeta)
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i]["id"].(string) < items[j]["id"].(string)
	})
	return items, nil
}

// persistProviderFeedMeta snapshots the in-memory feed declarations for one
// provider so a restart keeps the discovered ids' routing lanes, thinking
// levels and caps until the next Sync Models click.
func (h *DashboardHandler) persistProviderFeedMeta(provider string) {
	if h.Repo == nil || provider == "" {
		return
	}
	if meta := providers.DynamicModelMetaFor(provider); len(meta) > 0 {
		if raw, err := json.Marshal(meta); err == nil {
			if err := h.Repo.SetKV("providerModelMeta", provider, string(raw)); err != nil {
				log.Warn("models-sync", "could not persist model metadata", "provider", provider, "error", err)
			}
		}
	}
	if formats := providers.DynamicModelFormatsForProvider(provider); len(formats) > 0 {
		if raw, err := json.Marshal(formats); err == nil {
			if err := h.Repo.SetKV("providerModelFormats", provider, string(raw)); err != nil {
				log.Warn("models-sync", "could not persist model formats", "provider", provider, "error", err)
			}
		}
	}
}
