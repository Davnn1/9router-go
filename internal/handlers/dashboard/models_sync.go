package dashboard

import (
	"bytes"
	"context"
	json "encoding/json/v2"
	"fmt"
	"net/http"
	"strings"

	"9router/proxy/internal/db"
	"9router/proxy/internal/handlerutil"
	"9router/proxy/internal/log"
	"9router/proxy/internal/models"
	"9router/proxy/internal/providers"
)

// HandleSyncProviderModels handles POST /api/models/sync.
//
// It re-reads each connection's upstream catalogue and reconciles the result
// against the recorded deprecations: a model the provider still publishes is
// alive and loses its badge.
//
// A model the catalogue *omits* is deliberately not badged. Catalogues are
// frequently partial — a scoped key, a paginated feed, a node behind a feature
// flag — so absence is weak evidence, and acting on it would blacklist healthy
// models. A model is retired only when a live request gets a 410 naming it, or
// when one comes back by serving a request (#179).
//
// The provider query parameter is optional: "" syncs every provider that can
// list models.
func (h *DashboardHandler) HandleSyncProviderModels(w http.ResponseWriter, r *http.Request) {
	provider := strings.TrimSpace(r.URL.Query().Get("provider"))
	// One discovery pass per connection: the live-catalog refresh below is
	// the upstream fetch, and the reconcile loop reuses its result instead of
	// re-reading every connection's catalogue a second time.
	if h.ChatH != nil {
		if _, _, _, refreshErr := h.ChatH.RefreshLiveCatalogs(r.Context(), provider); refreshErr != nil {
			log.Warn("models-sync", "live catalog refresh failed", "provider", provider, "error", refreshErr)
		}
	}
	conns, err := h.Repo.GetProviderConnections(provider, true)
	if err != nil {
		handlerutil.WriteJSONError(w, http.StatusInternalServerError, err.Error())
		return
	}
	if len(conns) == 0 {
		handlerutil.WriteJSONError(w, http.StatusNotFound, "no active connections to sync")
		return
	}

	synced, failed, skipped, revived, added := 0, 0, 0, 0, 0
	var lastErr error
	for _, conn := range conns {
		if conn == nil {
			continue
		}
		live, entries, fetchErr, listable := h.refreshedOrFetchedLiveIDs(r, conn)
		if !listable {
			// The provider has no catalogue endpoint at all. That is a
			// property of the provider, not a failed sync, and reporting it as
			// one would turn every Sync Models click on such a provider into a
			// 502 the operator cannot act on.
			skipped++
			continue
		}
		if fetchErr != nil {
			failed++
			lastErr = fetchErr
			log.Warn("models-sync", "catalogue unreachable", "provider", conn.Provider, "conn", conn.ID, "error", fetchErr)
			continue
		}
		if len(live) == 0 {
			continue
		}
		cleared, clearErr := h.Repo.RetainLiveModels(conn.Provider, live)
		if clearErr != nil {
			failed++
			lastErr = clearErr
			continue
		}
		if conn.Provider == "antigravity" || conn.Provider == "ag" {
			virtual, families := antigravityVirtualFamilies(entries)
			entries = append(entries, virtual...)
			h.persistAntigravityFamilies(families)
		}
		discovered, addErr := h.addDiscoveredModels(conn.Provider, entries)
		if addErr != nil {
			failed++
			lastErr = addErr
			log.Warn("models-sync", "could not store discovered models", "provider", conn.Provider, "error", addErr)
			continue
		}
		synced++
		revived += cleared
		added += discovered
		log.Info("models-sync", "catalogue refreshed", "provider", conn.Provider, "models", len(live), "revived", cleared, "added", discovered)
	}

	if synced == 0 && skipped == 0 && failed > 0 {
		handlerutil.WriteJSONError(w, http.StatusBadGateway, "model sync failed: "+lastErr.Error())
		return
	}
	handlerutil.WriteJSON(w, http.StatusOK, map[string]any{
		"success":      true,
		"provider":     provider,
		"synced":       synced,
		"failed":       failed,
		"skipped":      skipped,
		"revived":      revived,
		"added":        added,
		"lastError":    errText(lastErr),
		"catalogState": providers.GetCatalogState(),
	})
}

// errText renders an optional error for a JSON field.
func errText(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

// refreshedOrFetchedLiveIDs prefers the catalog the discovery pass just
// fetched (no second upstream call); only when it produced nothing does it
// fall back to the proxy-path fetch, which covers providers whose catalogue
// is reachable through the branch chain but not through a live resolver.
func (h *DashboardHandler) refreshedOrFetchedLiveIDs(r *http.Request, conn *models.ProviderConnection) (map[string]bool, []customModelBatchEntry, error, bool) {
	if conn == nil {
		return nil, nil, nil, false
	}
	// OpenCode Go's fork catalog branch carries per-model capabilities, lane
	// formats and KV persistence that the generic models-feed LiveModel rows do
	// not. The upstream fast path would skip that branch in production (where
	// ChatH is wired), importing embedding rows as llm and losing feed caps.
	hasForkFeedBranch := conn.Provider == "opencode-go" || conn.Provider == "ocg"
	if h.ChatH != nil && !hasForkFeedBranch {
		if refreshed := h.ChatH.RefreshedCatalogModels(conn); len(refreshed) > 0 {
			live := make(map[string]bool, len(refreshed))
			entries := make([]customModelBatchEntry, 0, len(refreshed))
			for _, m := range refreshed {
				if m.ID == "" {
					continue
				}
				// Key the way deprecations are keyed, exactly like
				// fetchLiveModelIDs does: RetainLiveModels matches
				// DeprecationKey(provider, model), so a raw id never clears a
				// badge.
				live[providers.DeprecationKey(conn.Provider, m.ID)] = true
				vision, reasoning := false, false
				if c := m.Capabilities; c != nil {
					vision = c.Vision
					reasoning = c.Thinking
				}
				entries = append(entries, customModelBatchEntry{
					ID:            m.ID,
					Name:          m.Name,
					Type:          "llm",
					Vision:        vision,
					Reasoning:     reasoning,
					ContextWindow: m.ContextLength,
					MaxOutput:     m.MaxOutput,
				})
			}
			if len(live) > 0 {
				return live, entries, nil, true
			}
		}
	}
	return h.fetchLiveModelIDs(r, conn)
}

// fetchLiveModelIDs returns the set of model ids a connection's upstream
// currently publishes, keyed the way deprecations are keyed.
//
// listable is false when the provider has no catalogue endpoint, which is a
// property of the provider rather than a sync failure — the dashboard answers
// 400 for those, and treating that as an error would make every provider
// without a catalogue report a broken sync.
func (h *DashboardHandler) fetchLiveModelIDs(r *http.Request, conn *models.ProviderConnection) (map[string]bool, []customModelBatchEntry, error, bool) {
	// Sync exists to re-read the catalogue, so it must not be answered from the
	// cache it is trying to refresh.
	liveModelsCatalog.invalidate(conn.ID)
	capture := newModelsCapture()
	h.writeConnectionModels(capture, r, conn.ID)
	if capture.status == http.StatusBadRequest {
		return nil, nil, nil, false
	}
	if capture.status != http.StatusOK {
		return nil, nil, fmt.Errorf("catalogue unavailable: %s", strings.TrimSpace(capture.body.String())), true
	}

	var resp struct {
		Models []struct {
			ID              string          `json:"id"`
			Model           string          `json:"model"`
			Name            string          `json:"name"`
			ContextLength   int             `json:"contextLength"`
			MaxOutputTokens int             `json:"maxOutputTokens"`
			IsVL            *bool           `json:"isVL"`
			IsReasoning     *bool           `json:"isReasoning"`
			Capabilities    map[string]bool `json:"capabilities"`
		} `json:"models"`
	}
	if err := json.Unmarshal(capture.body.Bytes(), &resp); err != nil {
		return nil, nil, fmt.Errorf("invalid catalogue response: %w", err), true
	}

	live := make(map[string]bool, len(resp.Models))
	entries := make([]customModelBatchEntry, 0, len(resp.Models))
	for _, m := range resp.Models {
		id := m.ID
		if id == "" {
			id = m.Model
		}
		if id == "" {
			continue
		}
		live[providers.DeprecationKey(conn.Provider, id)] = true
		vision := m.Capabilities["vision"]
		if m.IsVL != nil {
			vision = *m.IsVL
		}
		reasoning := m.Capabilities["reasoning"]
		if m.IsReasoning != nil {
			reasoning = *m.IsReasoning
		}
		entries = append(entries, customModelBatchEntry{
			ID:            id,
			Name:          m.Name,
			Type:          "llm",
			Vision:        vision,
			Reasoning:     reasoning,
			ContextWindow: m.ContextLength,
			MaxOutput:     m.MaxOutputTokens,
		})
	}
	return live, entries, nil, true
}

// antigravityVirtualFamilies derives the bare family id from a live catalogue
// that only publishes tier ids. Google serves Neon/Hydrogen as
// gemini-4-neon-low/medium/high/...; the translator can route a bare family
// plus a level to those ids, but the picker needs the family row. New families
// are discovered on the same Sync Models click instead of being hand-added.
func antigravityVirtualFamilies(entries []customModelBatchEntry) ([]customModelBatchEntry, map[string][]string) {
	seen := make(map[string]bool, len(entries))
	tiers := make(map[string]map[string]bool)
	suffixTier := []struct{ suffix, tier string }{
		{"-minimal", "minimal"}, {"-low", "low"}, {"-medium", "medium"},
		{"-high", "high"}, {"-xhigh", "xhigh"}, {"-max", "max"}, {"-ultra", "ultra"},
		{"-tiered-high", "high"}, {"-tiered-xhigh", "xhigh"},
	}
	for _, entry := range entries {
		if entry.ID != "" {
			seen[entry.ID] = true
		}
	}
	for _, entry := range entries {
		id := strings.ToLower(entry.ID)
		base := id
		tier := ""
		for _, item := range suffixTier {
			if strings.HasSuffix(base, item.suffix) {
				base = strings.TrimSuffix(base, item.suffix)
				tier = item.tier
				break
			}
		}
		if base == id || !strings.HasPrefix(base, "gemini-") {
			continue
		}
		if _, ok := seen[base]; ok {
			continue
		}
		if tiers[base] == nil {
			tiers[base] = map[string]bool{}
		}
		if tier != "" {
			tiers[base][tier] = true
		}
	}
	out := make([]customModelBatchEntry, 0, len(tiers))
	registered := make(map[string][]string, len(tiers))
	for base, familyTiers := range tiers {
		if len(familyTiers) < 2 {
			continue
		}
		tierList := make([]string, 0, len(familyTiers))
		for tier := range familyTiers {
			tierList = append(tierList, tier)
		}
		providers.RegisterAntigravityFamily(base, tierList)
		registered[base] = append([]string(nil), providers.AntigravityFamilyLevels(base)...)
		name := strings.ReplaceAll(base, "-", " ")
		if parts := strings.Fields(name); len(parts) > 0 {
			for i, part := range parts {
				if part != "" {
					parts[i] = strings.ToUpper(part[:1]) + part[1:]
				}
			}
			name = strings.Join(parts, " ")
		}
		out = append(out, customModelBatchEntry{
			ID:            base,
			Name:          name,
			Type:          "llm",
			Vision:        true,
			Reasoning:     true,
			ContextWindow: 1048576,
			MaxOutput:     65536,
		})
	}
	return out, registered
}

// persistAntigravityFamilies keeps the learned tier sets across restarts; the
// startup loader replays them into the in-process registry.
func (h *DashboardHandler) persistAntigravityFamilies(families map[string][]string) {
	if h.Repo == nil || len(families) == 0 {
		return
	}
	writes := make([]db.KVEntry, 0, len(families))
	for base, tiers := range families {
		value, err := json.Marshal(tiers)
		if err != nil {
			continue
		}
		writes = append(writes, db.KVEntry{Key: base, Value: string(value)})
	}
	if err := h.Repo.SetKVMany(context.Background(), "antigravityFamilies", writes); err != nil {
		log.Warn("models-sync", "could not persist antigravity families", "error", err)
	}
}

// addDiscoveredModels stores catalogue entries the static registry does not
// know yet as custom models, so a provider that ships a new model appears in
// the picker without a code release. A static row, an existing custom row and
// a passthrough provider are all left alone: the first two already resolve,
// and the third lists its live catalogue at request time.
func (h *DashboardHandler) addDiscoveredModels(providerID string, entries []customModelBatchEntry) (int, error) {
	if len(entries) == 0 {
		return 0, nil
	}
	if meta, ok := providers.GetProviderMeta(providerID); ok && meta.PassthroughModels {
		return 0, nil
	}
	static := make(map[string]bool)
	for _, id := range providers.GetProviderModels(providerID) {
		static[id] = true
	}
	existing, err := h.Repo.GetKVScope("customModels")
	if err != nil {
		return 0, err
	}
	writes := make([]db.KVEntry, 0, len(entries))
	seen := make(map[string]bool)
	for _, entry := range entries {
		if entry.ID == "" || static[entry.ID] || seen[entry.ID] {
			continue
		}
		key := customModelKey(providerID, entry.ID, "llm")
		if raw, exists := existing[key]; exists {
			// A hand-added row often carries the id as its name. The catalogue
			// knows the display name, so upgrade that row instead of leaving the
			// picker on a raw id forever.
			var current db.CustomModel
			if err := json.Unmarshal([]byte(raw), &current); err == nil &&
				(current.Name == "" || current.Name == current.ID) &&
				entry.Name != "" && entry.Name != entry.ID {
				value, err := json.Marshal(customModelValue(providerID, entry.ID, "llm", entry))
				if err != nil {
					return len(writes), fmt.Errorf("encode discovered model %q: %w", entry.ID, err)
				}
				writes = append(writes, db.KVEntry{Key: key, Value: string(value)})
			}
			continue
		}
		value, err := json.Marshal(customModelValue(providerID, entry.ID, "llm", entry))
		if err != nil {
			return len(writes), fmt.Errorf("encode discovered model %q: %w", entry.ID, err)
		}
		seen[entry.ID] = true
		writes = append(writes, db.KVEntry{Key: key, Value: string(value)})
	}
	if err := h.Repo.SetKVMany(context.Background(), "customModels", writes); err != nil {
		return 0, err
	}
	return len(writes), nil
}

// modelsCapture is a ResponseWriter that keeps what the discovery handler wrote
// instead of sending it anywhere, so sync can reuse that handler and read the
// catalogue off it.
type modelsCapture struct {
	header http.Header
	status int
	body   bytes.Buffer
}

func newModelsCapture() *modelsCapture {
	return &modelsCapture{header: make(http.Header), status: http.StatusOK}
}

func (c *modelsCapture) Header() http.Header { return c.header }

func (c *modelsCapture) Write(p []byte) (int, error) { return c.body.Write(p) }

func (c *modelsCapture) WriteHeader(status int) { c.status = status }
