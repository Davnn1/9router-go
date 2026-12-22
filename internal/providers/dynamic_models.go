package providers

import (
	"slices"
	"strings"
	"sync"
)

// DynamicModelMeta is the provider-feed declaration for one model that the
// static registry does not know yet. OpenCode Go's /inference/go/v1/models
// publishes per-model reasoning efforts, modalities and limits; persisting
// them here keeps capabilities and thinking levels aligned with the feed
// instead of letting name patterns guess the wrong wire vocabulary.
type DynamicModelMeta struct {
	Capabilities      Capabilities `json:"capabilities"`
	ThinkingLevels    []string     `json:"thinkingLevels"`
	HasThinkingLevels bool         `json:"hasThinkingLevels"`
}

var (
	dynamicMetaMu    sync.RWMutex
	dynamicModelMeta = map[string]map[string]DynamicModelMeta{}
)

func canonicalDynamicProvider(provider string) string {
	provider = strings.ToLower(strings.TrimSpace(provider))
	if provider == "" {
		return ""
	}
	if canonical := strings.ToLower(ResolveAlias(provider)); canonical != "" {
		return canonical
	}
	return provider
}

// SetDynamicModelMeta replaces one provider's feed-declared model metadata.
// Passing no models drops its previous declarations.
func SetDynamicModelMeta(provider string, models map[string]DynamicModelMeta) {
	provider = canonicalDynamicProvider(provider)
	if provider == "" {
		return
	}
	if len(models) == 0 {
		ClearDynamicModelMeta(provider)
		return
	}
	next := make(map[string]DynamicModelMeta, len(models))
	for model, meta := range models {
		model = strings.TrimSpace(model)
		if model == "" {
			continue
		}
		if meta.HasThinkingLevels {
			meta.ThinkingLevels = slices.Clone(meta.ThinkingLevels)
			if meta.ThinkingLevels == nil {
				meta.ThinkingLevels = []string{}
			}
		} else {
			meta.ThinkingLevels = nil
		}
		next[model] = meta
	}
	if len(next) == 0 {
		ClearDynamicModelMeta(provider)
		return
	}
	dynamicMetaMu.Lock()
	dynamicModelMeta[provider] = next
	dynamicMetaMu.Unlock()
	InvalidateCapabilitiesCache()
}

// ClearDynamicModelMeta drops one provider's feed-declared metadata.
func ClearDynamicModelMeta(provider string) {
	provider = canonicalDynamicProvider(provider)
	if provider == "" {
		return
	}
	dynamicMetaMu.Lock()
	delete(dynamicModelMeta, provider)
	dynamicMetaMu.Unlock()
	InvalidateCapabilitiesCache()
}

func dynamicModelMetaFor(provider, model string) (DynamicModelMeta, bool) {
	provider = canonicalDynamicProvider(provider)
	if provider == "" || model == "" {
		return DynamicModelMeta{}, false
	}
	dynamicMetaMu.RLock()
	byModel, ok := dynamicModelMeta[provider]
	if !ok {
		dynamicMetaMu.RUnlock()
		return DynamicModelMeta{}, false
	}
	meta, ok := byModel[model]
	if !ok {
		if _, after, found := strings.CutLast(model, "/"); found {
			meta, ok = byModel[after]
		}
	}
	dynamicMetaMu.RUnlock()
	if !ok {
		return DynamicModelMeta{}, false
	}
	if meta.HasThinkingLevels {
		meta.ThinkingLevels = slices.Clone(meta.ThinkingLevels)
		if meta.ThinkingLevels == nil {
			meta.ThinkingLevels = []string{}
		}
	}
	return meta, true
}

// DynamicModelMetaFor returns a provider's feed-declared metadata keyed by
// model id (for persistence snapshots).
func DynamicModelMetaFor(provider string) map[string]DynamicModelMeta {
	provider = canonicalDynamicProvider(provider)
	dynamicMetaMu.RLock()
	defer dynamicMetaMu.RUnlock()
	byModel, ok := dynamicModelMeta[provider]
	if !ok {
		return nil
	}
	out := make(map[string]DynamicModelMeta, len(byModel))
	for model, meta := range byModel {
		if meta.HasThinkingLevels {
			meta.ThinkingLevels = slices.Clone(meta.ThinkingLevels)
			if meta.ThinkingLevels == nil {
				meta.ThinkingLevels = []string{}
			}
		}
		out[model] = meta
	}
	return out
}

// dynamicModelThinkingLevels returns the feed-declared levels when present.
func dynamicModelThinkingLevels(provider, model string) ([]string, bool) {
	meta, ok := dynamicModelMetaFor(provider, model)
	if !ok || !meta.HasThinkingLevels {
		return nil, false
	}
	return meta.ThinkingLevels, true
}
