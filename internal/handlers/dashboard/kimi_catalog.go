package dashboard

import (
	"context"
	json "encoding/json/v2"
	"fmt"
	"net/http"
	"net/url"
	"sort"
	"strings"
)

// kimiModelsURL is Kimi Code's live model catalogue. It is a var so tests can
// point it at an httptest server; production never mutates it.
var kimiModelsURL = "https://api.kimi.com/coding/v1/models"

// kimiModelsURLFor keeps a connection's own Kimi host when its chat base points
// at the official domain; any other base keeps the registry default, matching
// kimiUsageURLFor rather than inventing a /models path for a relay.
func kimiModelsURLFor(baseURL string) string {
	u, err := url.Parse(strings.TrimSpace(baseURL))
	if err != nil || u.Host == "" {
		return kimiModelsURL
	}
	switch strings.ToLower(u.Hostname()) {
	case "api.kimi.com", "api.kimi.ai":
		return "https://" + u.Host + "/coding/v1/models"
	}
	return kimiModelsURL
}

// kimiCatalogEntry is one row of Kimi Code's live catalogue. The endpoint
// publishes the display name, context window, modalities and effort set per
// model; keeping them means a newly discovered id arrives with honest caps
// instead of falling through to the generic id heuristics.
type kimiCatalogEntry struct {
	ID                string   `json:"id"`
	Model             string   `json:"model"`
	Name              string   `json:"name"`
	DisplayName       string   `json:"display_name"`
	ContextLength     int      `json:"context_length"`
	MaxOutputTokens   int      `json:"max_output_tokens"`
	SupportsImageIn   *bool    `json:"supports_image_in"`
	SupportsVideoIn   *bool    `json:"supports_video_in"`
	SupportsReasoning *bool    `json:"supports_reasoning"`
	ThinkingLevels    []string `json:"thinking_levels"`
	Limit             struct {
		Context int `json:"context"`
		Output  int `json:"output"`
	} `json:"limit"`
	Reasoning struct {
		Type   string `json:"type"`
		Effort struct {
			Default string   `json:"default"`
			Valid   []string `json:"valid"`
		} `json:"effort"`
	} `json:"reasoning"`
	ThinkEfforts struct {
		Support      bool     `json:"support"`
		ValidEfforts []string `json:"valid_efforts"`
	} `json:"think_efforts"`
	Modalities struct {
		Input []string `json:"input"`
	} `json:"modalities"`
}

func (e kimiCatalogEntry) id() string {
	for _, v := range []string{e.ID, e.Model} {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func (e kimiCatalogEntry) name(id string) string {
	for _, v := range []string{e.DisplayName, e.Name} {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return id
}

func (e kimiCatalogEntry) levels() []string {
	if len(e.Reasoning.Effort.Valid) > 0 {
		return e.Reasoning.Effort.Valid
	}
	if len(e.ThinkEfforts.ValidEfforts) > 0 {
		return e.ThinkEfforts.ValidEfforts
	}
	return e.ThinkingLevels
}

func (e kimiCatalogEntry) hasImageInput() bool {
	for _, modality := range e.Modalities.Input {
		if strings.EqualFold(modality, "image") {
			return true
		}
	}
	return false
}

func (e kimiCatalogEntry) contextWindow() int {
	if e.ContextLength > 0 {
		return e.ContextLength
	}
	return e.Limit.Context
}

func (e kimiCatalogEntry) maxOutput() int {
	if e.MaxOutputTokens > 0 {
		return e.MaxOutputTokens
	}
	return e.Limit.Output
}

// fetchKimiDashboardModels lists Kimi Code's live catalogue. Kimi publishes
// new ids before the static registry knows them (the same problem MiniMax and
// the aggregators had), and Sync Models used to skip the provider because the
// shared listing branch has no entry for it — OAuth connections carry the
// credential in accessToken and Kimi Code expects its X-Msh client headers.
//
// The endpoint is the same `/coding/v1` namespace as chat and usage; the body
// is read tolerantly because the coding API answers `data` (OpenAI shape) or
// `models` depending on the deployment. Credential precedence mirrors
// fetchKimiUsage: an API key wins with x-api-key, otherwise the OAuth token
// travels as a bearer plus the client headers.
func fetchKimiDashboardModels(ctx context.Context, accessToken, apiKey string, psd map[string]any, baseURL string) ([]map[string]any, error) {
	accessToken, apiKey = strings.TrimSpace(accessToken), strings.TrimSpace(apiKey)
	if accessToken == "" && apiKey == "" {
		return nil, fmt.Errorf("no Kimi credential available")
	}
	headers := map[string]string{"Accept": "application/json"}
	if apiKey != "" {
		headers["x-api-key"] = apiKey
	} else {
		headers["Authorization"] = "Bearer " + accessToken
		for k, v := range kimiUsageHeaders(psd) {
			headers[k] = v
		}
	}
	status, body, err := validateProbeDo(ctx, http.MethodGet, kimiModelsURLFor(baseURL), headers, nil)
	if err != nil {
		return nil, fmt.Errorf("fetch Kimi models: %w", err)
	}
	if status != http.StatusOK {
		return nil, fmt.Errorf("Kimi models answered %d", status)
	}
	var payload struct {
		Data   []kimiCatalogEntry `json:"data"`
		Models []kimiCatalogEntry `json:"models"`
	}
	if err := json.Unmarshal(body, &payload); err != nil {
		return nil, fmt.Errorf("invalid Kimi models response: %w", err)
	}
	raw := payload.Data
	if len(raw) == 0 {
		raw = payload.Models
	}
	items := make([]map[string]any, 0, len(raw))
	seen := make(map[string]bool)
	for _, entry := range raw {
		id := entry.id()
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		levels := entry.levels()
		item := map[string]any{
			"id":   id,
			"name": entry.name(id),
		}
		if ctx := entry.contextWindow(); ctx > 0 {
			item["contextLength"] = ctx
		}
		if out := entry.maxOutput(); out > 0 {
			item["maxOutputTokens"] = out
		}
		if entry.SupportsImageIn != nil || entry.hasImageInput() {
			vision := entry.hasImageInput()
			if entry.SupportsImageIn != nil {
				vision = *entry.SupportsImageIn
			}
			item["isVL"] = vision
		}
		if entry.SupportsReasoning != nil {
			item["isReasoning"] = *entry.SupportsReasoning
		} else if entry.Reasoning.Type != "" || len(levels) > 0 {
			item["isReasoning"] = true
		}
		if len(levels) > 0 {
			item["thinking_levels"] = levels
		}
		items = append(items, item)
	}
	sort.Slice(items, func(i, j int) bool {
		return items[i]["id"].(string) < items[j]["id"].(string)
	})
	return items, nil
}
