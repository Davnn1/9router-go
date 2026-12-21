package translator

import (
	json "encoding/json/v2"
	"strconv"
	"strings"

	"9router/proxy/internal/providers"
)

// AntigravityModelSynonyms maps client/UI model names to the bare Antigravity
// backend model name of their family.
//
// It is deliberately NOT the wire-id table: the lock and quota paths key on
// this value, so it must stay family-shaped. Only AntigravityUpstreamModel
// applies the effort suffix the backend actually needs.
var AntigravityModelSynonyms = map[string]string{
	// Gemini 4 Carbon serves one backend id per tier; the bare catalog id is medium tier.
	"gemini-4-carbon":        "gemini-4-carbon-medium",
	"gemini-4-carbon-high":   "gemini-4-carbon-high",
	"gemini-4-carbon-medium": "gemini-4-carbon-medium",
	"gemini-4-carbon-low":    "gemini-4-carbon-low",
	// Gemini 4 Argon/Neon/Hydrogen serve one backend id per tier; the bare
	// catalog id is the high tier (upstream antigravity_test pins this).
	"gemini-4-argon":        "gemini-4-argon-high",
	"gemini-4-argon-high":   "gemini-4-argon-high",
	"gemini-4-argon-medium": "gemini-4-argon-medium",
	"gemini-4-argon-low":    "gemini-4-argon-low",
	// Gemini 4 Hydrogen serves one backend id per tier.
	"gemini-4-hydrogen":        "gemini-4-hydrogen-high",
	"gemini-4-hydrogen-xhigh":  "gemini-4-hydrogen-xhigh",
	"gemini-4-hydrogen-high":   "gemini-4-hydrogen-high",
	"gemini-4-hydrogen-medium": "gemini-4-hydrogen-medium",
	"gemini-4-hydrogen-low":    "gemini-4-hydrogen-low",
	// Gemini Helium serves one backend id per tier; the bare catalog id is high tier.
	"gemini-helium":              "gemini-helium-high",
	"gemini-helium-xhigh":        "gemini-helium-xhigh",
	"gemini-helium-high":         "gemini-helium-high",
	"gemini-helium-medium":       "gemini-helium-medium",
	"gemini-helium-low":          "gemini-helium-low",
	"gemini-helium-tiered":       "gemini-helium-tiered-high",
	"gemini-helium-tiered-high":  "gemini-helium-tiered-high",
	"gemini-helium-tiered-xhigh": "gemini-helium-tiered-xhigh",
	// Gemini 4 Neon serves one backend id per tier; the bare catalog id is high tier.
	"gemini-4-neon":        "gemini-4-neon-high",
	"gemini-4-neon-xhigh":  "gemini-4-neon-xhigh",
	"gemini-4-neon-high":   "gemini-4-neon-high",
	"gemini-4-neon-medium": "gemini-4-neon-medium",
	"gemini-4-neon-low":    "gemini-4-neon-low",
	// Upstream decolua/9router#24034f69 retired the gemini-3.5 family and
	// gemini-3-flash; the default moved to the 3.8 family, which now serves a
	// single tiered id (the per-tier ids 404).
	"gemini-default":             "gemini-3.8-flash-tiered",
	"gemini-3.5-flash":           "gemini-3.8-flash-tiered",
	"gemini-3.5-flash-high":      "gemini-3.8-flash-tiered",
	"gemini-3.5-flash-medium":    "gemini-3.8-flash-tiered",
	"gemini-3.5-flash-low":       "gemini-3.8-flash-tiered",
	"gemini-3.5-flash-extra-low": "gemini-3.8-flash-tiered",
	"gemini-3-flash-agent":       "gemini-3.8-flash-tiered",
	"gemini-3-flash":             "gemini-3.8-flash-tiered",
	"gemini-3.1-pro-high":        "gemini-pro-agent",
	"gemini-3.1-pro":             "gemini-pro-agent",
	"gemini-3-pro-high":          "gemini-pro-agent",
	"gemini-3-pro-low":           "gemini-3.1-pro-low",
	// 3.8 serves one tiered id for the whole family, like 3.7/3.6. The
	// per-tier ids (-low/-medium/-high) answer 404; probed live 2026-12-11
	// through the Antigravity lane: every per-tier id 404 while
	// gemini-3.8-flash-tiered answers 200.
	"gemini-3.8-flash":          "gemini-3.8-flash-tiered",
	"gemini-3.8-flash-tiered":   "gemini-3.8-flash-tiered",
	"gemini-3.8-flash-high":     "gemini-3.8-flash-tiered",
	"gemini-3.8-flash-medium":   "gemini-3.8-flash-tiered",
	"gemini-3.8-flash-low":      "gemini-3.8-flash-tiered",
	"gemini-3.8-flash-agent":    "gemini-3.8-flash-tiered",
	"gemini-3.8-flash-thinking": "gemini-3.8-flash-tiered",
	// 3.7 flash tiered models -> backend model: gemini-3.7-flash-tiered
	"gemini-3.7-flash":           "gemini-3.7-flash-tiered",
	"gemini-3.7-flash-high":      "gemini-3.7-flash-tiered",
	"gemini-3.7-flash-agent":     "gemini-3.7-flash-tiered",
	"gemini-3.7-flash-medium":    "gemini-3.7-flash-tiered",
	"gemini-3.7-flash-low":       "gemini-3.7-flash-tiered",
	"gemini-3.7-flash-extra-low": "gemini-3.7-flash-tiered",
	"gemini-3.7-flash-thinking":  "gemini-3.7-flash-tiered",
	// 3.6 flash tiered models -> backend model: gemini-3.6-flash-tiered
	"gemini-3.6-flash":        "gemini-3.6-flash-tiered",
	"gemini-3.6-flash-high":   "gemini-3.6-flash-tiered",
	"gemini-3.6-flash-medium": "gemini-3.6-flash-tiered",
	"gemini-3.6-flash-low":    "gemini-3.6-flash-tiered",
	// Claude 5.5: bare model maps to high tier in synonyms for quota/lock lookups.
	"claude-sonnet-5-5":     "claude-sonnet-5-5-high",
	"claude-opus-5-5":       "claude-opus-5-5-high",
	"claude-sonnet-5-5-max": "claude-sonnet-5-5-max",
	"claude-opus-5-5-max":   "claude-opus-5-5-max",
	"claude-sonnet-5.5":     "claude-sonnet-5-5-high",
	"claude-opus-5.5":       "claude-opus-5-5-high",
}

// NormalizeAntigravityModel maps known aliases/synonyms to Antigravity internal backend model names.
func NormalizeAntigravityModel(model string) string {
	m := strings.ToLower(strings.TrimSpace(model))
	// Strip trailing thinking suffix like (high), (medium), (low) if present
	if idx := strings.Index(m, "("); idx != -1 && strings.HasSuffix(m, ")") {
		m = strings.TrimSpace(m[:idx])
	}
	if canonical, ok := AntigravityModelSynonyms[m]; ok {
		return canonical
	}
	return m
}

// antigravityUpstreamModelIDs is the Go form of the registry's
// `upstreamModelId` column, reduced to the bare id Cloud Code serves.
//
// Upstream's rows carry a parenthesised effort
// ("gemini-3.8-flash-low(low)") because its chatCore passes the raw row to
// applyThinking and only then strips it for the wire. This port keeps the
// effort out of the table instead of stripping it on the way out, so the value
// here is exactly what Google is asked for — a suffixed row is a 404.
//
// These rows deliberately stay out of AntigravityModelSynonyms. That map is
// shared with the lock and quota paths, which key on a bare model family.
//
// Port of open-sse/providers/registry/antigravity.js (upstream
// decolua/9router#a07ed95b, refreshed by #24034f69). Every value was probed
// live against daily-cloudcode-pa.googleapis.com on 2026-10-09.
var antigravityUpstreamModelIDs = map[string]string{
	// Gemini 4 Carbon serves one backend id per tier; the bare catalog id is medium tier.
	"gemini-4-carbon":        "gemini-4-carbon-high",
	"gemini-4-carbon-high":   "gemini-4-carbon-high",
	"gemini-4-carbon-medium": "gemini-4-carbon-medium",
	"gemini-4-carbon-low":    "gemini-4-carbon-low",
	// Gemini 4 Argon serves one backend id per tier; the bare catalog id is medium tier.
	"gemini-4-argon":        "gemini-4-argon-high",
	"gemini-4-argon-high":   "gemini-4-argon-high",
	"gemini-4-argon-medium": "gemini-4-argon-medium",
	"gemini-4-argon-low":    "gemini-4-argon-low",
	// Gemini 4 Hydrogen serves one backend id per tier; the bare catalog id is high tier.
	"gemini-4-hydrogen":        "gemini-4-hydrogen-high",
	"gemini-4-hydrogen-xhigh":  "gemini-4-hydrogen-xhigh",
	"gemini-4-hydrogen-high":   "gemini-4-hydrogen-high",
	"gemini-4-hydrogen-medium": "gemini-4-hydrogen-medium",
	"gemini-4-hydrogen-low":    "gemini-4-hydrogen-low",
	// Gemini Helium serves one backend id per tier (probed live 2026-12-21:
	// gemini-helium-low/medium/high/xhigh and the -tiered-high/-tiered-xhigh
	// twins all answer 200; the bare family id is not served).
	"gemini-helium":              "gemini-helium-high",
	"gemini-helium-xhigh":        "gemini-helium-xhigh",
	"gemini-helium-high":         "gemini-helium-high",
	"gemini-helium-medium":       "gemini-helium-medium",
	"gemini-helium-low":          "gemini-helium-low",
	"gemini-helium-tiered":       "gemini-helium-tiered-high",
	"gemini-helium-tiered-high":  "gemini-helium-tiered-high",
	"gemini-helium-tiered-xhigh": "gemini-helium-tiered-xhigh",
	// Gemini 4 Neon serves one backend id per tier; the bare catalog id is high tier.
	"gemini-4-neon":        "gemini-4-neon-high",
	"gemini-4-neon-xhigh":  "gemini-4-neon-xhigh",
	"gemini-4-neon-high":   "gemini-4-neon-high",
	"gemini-4-neon-medium": "gemini-4-neon-medium",
	"gemini-4-neon-low":    "gemini-4-neon-low",
	// The 3.8 family serves one tiered id. The per-tier ids 404 (probed live
	// 2026-12-11); gemini-3.8-flash-tiered answers 200.
	"gemini-3.8-flash":        "gemini-3.8-flash-tiered",
	"gemini-3.8-flash-tiered": "gemini-3.8-flash-tiered",
	"gemini-3.8-flash-high":   "gemini-3.8-flash-tiered",
	"gemini-3.8-flash-medium": "gemini-3.8-flash-tiered",
	"gemini-3.8-flash-low":    "gemini-3.8-flash-tiered",
	// 3.7 and 3.6 share one tiered backend id per family.
	"gemini-3.7-flash":        "gemini-3.7-flash-tiered",
	"gemini-3.7-flash-high":   "gemini-3.7-flash-tiered",
	"gemini-3.7-flash-medium": "gemini-3.7-flash-tiered",
	"gemini-3.7-flash-low":    "gemini-3.7-flash-tiered",
	"gemini-3.6-flash":        "gemini-3.6-flash-tiered",
	"gemini-3.6-flash-high":   "gemini-3.6-flash-tiered",
	"gemini-3.6-flash-medium": "gemini-3.6-flash-tiered",
	"gemini-3.6-flash-low":    "gemini-3.6-flash-tiered",
	// Pro is not tiered; the high id is served under its agent alias.
	"gemini-3.1-pro-high": "gemini-pro-agent",
	"gemini-3.1-pro-low":  "gemini-3.1-pro-low",
	// Claude 5.5: the bare catalog id is the thinking tier, so it maps to
	// high. The other Claude 5.5 ids are not yet served by Cloud Code.
	"claude-sonnet-5-5":        "claude-sonnet-5-5-medium",
	"claude-opus-5-5":          "claude-opus-5-5-medium",
	"claude-sonnet-5-5-max":    "claude-sonnet-5-5-max",
	"claude-opus-5-5-max":      "claude-opus-5-5-max",
	"claude-sonnet-5-5-high":   "claude-sonnet-5-5-high",
	"claude-sonnet-5-5-low":    "claude-sonnet-5-5-low",
	"claude-sonnet-5-5-medium": "claude-sonnet-5-5-medium",
	"claude-opus-5-5-high":     "claude-opus-5-5-high",
	"claude-opus-5-5-low":      "claude-opus-5-5-low",
	"claude-opus-5-5-medium":   "claude-opus-5-5-medium",
}

// AntigravityUpstreamModel resolves a catalog model id to the id the Antigravity
// backend expects, applying the registry's upstreamModelId column.
//
// The parenthesised effort the registry carries ("gemini-3.8-flash-high(high)")
// is 9router's own thinking notation, not a Google model id, and it is stripped
// before the id reaches the wire — exactly as upstream's chatCore does with
// stripThinkingSuffix(upstreamModel) on both the passthrough and the
// translateRequest branch. Cloud Code answers 404 NOT_FOUND for every
// suffixed id: probed live against daily-cloudcode-pa.googleapis.com on
// 2026-10-09, `gemini-3.8-flash-low(low)` and `gemini-3.8-flash-high(high)`
// both 404 while the bare `gemini-3.8-flash-low` and `gemini-3.8-flash-high`
// both 200. The tier is already encoded in the id, so dropping the suffix
// loses no routing information; upstream carries it separately only to feed
// applyThinking, which reads it off the value this function is given rather
// than off the wire.
//
// A client-supplied "(level)" therefore narrows the id to its own base and is
// not appended again: `claude-sonnet-5-5-medium(low)` resolves to
// `claude-sonnet-5-5-medium`, matching upstream's resolvedBase of the same
// registry row.
//
// An id with no registry row is returned unchanged, which keeps a model this
// port has never heard of routable instead of silently blanking it.
func AntigravityUpstreamModel(model string) string {
	base := stripParenthesisedSuffix(strings.ToLower(strings.TrimSpace(model)))

	if resolved, ok := antigravityUpstreamModelIDs[base]; ok {
		return stripParenthesisedSuffix(resolved)
	}
	return NormalizeAntigravityModel(base)
}

// AntigravityEffortTier reads the reasoning tier a client asked for, mirroring
// upstream getModelUpstreamId: the model id's own "(level)" suffix wins over
// the body, then reasoning_effort / output_config.effort / reasoning.effort,
// then thinking.budget_tokens (>16384 high, <=4096 low, else medium).
// xhigh/max fold onto high and minimal onto low. Empty when nothing asks for
// a tier.
func AntigravityEffortTier(model string, clientBody []byte) string {
	if idx := strings.Index(model, "("); idx != -1 && strings.HasSuffix(model, ")") {
		return antigravityTierForFamily(stripParenthesisedSuffix(strings.ToLower(strings.TrimSpace(model))), strings.ToLower(strings.TrimSpace(model[idx+1:len(model)-1])))
	}
	if len(clientBody) == 0 {
		return ""
	}
	var probe map[string]any
	if err := json.Unmarshal(clientBody, &probe); err != nil {
		return ""
	}
	effort := ""
	for _, key := range []string{"reasoning_effort", "output_config", "reasoning"} {
		v, ok := probe[key]
		if !ok {
			continue
		}
		if key == "reasoning_effort" {
			if s, ok := v.(string); ok && s != "" {
				effort = s
				break
			}
			continue
		}
		obj, ok := v.(map[string]any)
		if !ok {
			continue
		}
		if s, ok := obj["effort"].(string); ok && s != "" {
			effort = s
			break
		}
	}
	if effort != "" {
		return antigravityTierForFamily(stripParenthesisedSuffix(strings.ToLower(strings.TrimSpace(model))), strings.ToLower(strings.TrimSpace(effort)))
	}
	if thinking, ok := probe["thinking"].(map[string]any); ok {
		if b, ok := antigravityToFloat(thinking["budget_tokens"]); ok && b > 0 {
			switch {
			case b > 16384:
				return "high"
			case b <= 4096:
				return "low"
			default:
				return "medium"
			}
		}
	}
	return ""
}

// antigravityTierForFamily keeps a newly discovered max/ultra tier when the
// live catalogue actually serves it, instead of folding it to high as the
// legacy Google tiers do.
func antigravityTierForFamily(base, tier string) string {
	if antigravityFamilyServesTier(base, tier) {
		return tier
	}
	return antigravityNormalizeTier(tier)
}

func antigravityNormalizeTier(level string) string {
	switch level {
	case "xhigh", "max":
		return "high"
	case "minimal":
		return "low"
	}
	return level
}

func antigravityToFloat(v any) (float64, bool) {
	switch n := v.(type) {
	case float64:
		return n, true
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(n), 64)
		return f, err == nil
	}
	return 0, false
}

// AntigravityTieredModel resolves a client model id to the tiered backend id
// the client's reasoning effort asks for — upstream's body-inspecting branch
// of getModelUpstreamId. An unadorned `gemini-3.8-flash` with
// reasoning_effort "high" reaches Google as `gemini-3.8-flash-high` instead of
// always landing on the bare id's medium tier. Falls back to the plain
// resolution when no tier is requested or the catalog has no such variant.
// The "(level)" suffix never reaches the wire: Cloud Code 404s suffixed ids.
func AntigravityTieredModel(model string, clientBody []byte) string {
	base := stripParenthesisedSuffix(strings.ToLower(strings.TrimSpace(model)))
	if tier := AntigravityEffortTier(model, clientBody); tier != "" {
		if antigravityFamilyServesTier(base, tier) {
			return base + "-" + tier
		}
		if resolved, ok := antigravityUpstreamModelIDs[base+"-"+tier]; ok {
			return stripParenthesisedSuffix(resolved)
		}
	}
	return AntigravityUpstreamModel(model)
}

// antigravityFamilyServesTier covers families Google publishes only as
// per-tier ids (Neon/Hydrogen/Argon). A client can still name the bare family
// and ask for a level; the translator resolves that to the tier id Google
// actually serves instead of forwarding a 404.
func antigravityFamilyServesTier(base, tier string) bool {
	if providers.AntigravityFamilyServesTier(base, tier) {
		return true
	}
	tiers, ok := map[string]map[string]bool{
		"gemini-helium":        {"low": true, "medium": true, "high": true, "xhigh": true},
		"gemini-helium-tiered": {"high": true, "xhigh": true},
		"gemini-4-neon":        {"low": true, "medium": true, "high": true, "xhigh": true},
		"gemini-4-hydrogen":    {"low": true, "medium": true, "high": true, "xhigh": true},
		"gemini-4-argon":       {"low": true, "medium": true, "high": true},
	}[base]
	return ok && tiers[tier]
}
