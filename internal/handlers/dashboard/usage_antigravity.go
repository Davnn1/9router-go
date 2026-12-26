package dashboard

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"

	"9router/proxy/internal/providers"
)

func nestedMap(m map[string]any, key string) map[string]any {
	if n, ok := m[key].(map[string]any); ok {
		return n
	}
	return map[string]any{}
}

// ---------------------------------------------------------------------------
// Antigravity (dashboard presentation — parity with open-sse/services/usage/google.js)
// ---------------------------------------------------------------------------
// chat.RefreshAntigravityQuota parses every model and never checks the account
// tier. Upstream getAntigravityUsage instead:
//   - free-tier accounts skip per-model parsing entirely (fetchAvailableModels
//     returns misleading quota info there) and show weekly quotas only;
//   - paid accounts show a curated important-models list on a 1000 base;
//   - both get a best-effort weekly overlay with an exhaustion-reconcile rule.
// Without this, free-tier dashboards render 25 rows stuck at 100%.

var antigravityDashboardBaseURL = "https://cloudcode-pa.googleapis.com"

// antigravityDailyBaseURL serves the usage RPCs. Proven live: PROD
// fetchAvailableModels reports optimistic frac=1.0 while DAILY (the host the
// Next.js usage service uses) omits remainingFraction for exhausted models
// with the real reset time. Dashboard calls must use DAILY; chat routing
// intentionally stays on PROD and is untouched.
var antigravityDailyBaseURL = "https://daily-cloudcode-pa.googleapis.com"

const antigravityDashboardUA = providers.AntigravityCLIUserAgent

var antigravityImportantModels = map[string]bool{
	// Upstream open-sse/services/usage/google.js curates the paid-tier rows;
	// Helium is the newest Gemini family and must appear in the tracker.
	"gemini-helium-xhigh": true, "gemini-helium-high": true,
	"gemini-helium-medium": true, "gemini-helium-low": true,
	"gemini-helium": true,
	// Hydrogen is the previous Gemini 4 family and must appear in the tracker.
	"gemini-4-hydrogen-xhigh": true, "gemini-4-hydrogen-high": true,
	"gemini-4-hydrogen-medium": true, "gemini-4-hydrogen-low": true,
	"gemini-4-carbon-high": true, "gemini-4-carbon-medium": true, "gemini-4-carbon-low": true,
	"gemini-4-carbon":     true,
	"gemini-4-argon-high": true, "gemini-4-argon-medium": true, "gemini-4-argon-low": true,
	"gemini-4-argon":      true,
	"gemini-4-neon-xhigh": true,
	"gemini-4-neon-high":  true, "gemini-4-neon-medium": true, "gemini-4-neon-low": true,
	"gemini-4-neon":         true,
	"gemini-3.8-flash-high": true, "gemini-3.8-flash-medium": true, "gemini-3.8-flash-low": true,
	"gemini-3.7-flash-high": true, "gemini-3.7-flash-medium": true, "gemini-3.7-flash-low": true,
	"gemini-3.6-flash-high": true, "gemini-3.6-flash-medium": true, "gemini-3.6-flash-low": true,
	"gemini-3.1-pro-high": true, "gemini-pro-agent": true, "gemini-3.1-pro-low": true,
	"claude-sonnet-5-5-high": true, "claude-sonnet-5-5-medium": true, "claude-sonnet-5-5-low": true,
	"claude-sonnet-5-5-max": true,
	"claude-sonnet-5-5":     true, "claude-opus-5-5-high": true, "claude-opus-5-5-medium": true,
	"claude-opus-5-5-low": true, "claude-opus-5-5": true, "claude-opus-5-5-max": true,
	"claude-sonnet-4-6": true, "claude-opus-4-6-thinking": true,
	"gpt-oss-120b-medium":    true,
	"gemini-3.1-flash-image": true,
}

func antigravityDashboardHeaders(accessToken string) map[string]string {
	return map[string]string{
		"Authorization":    "Bearer " + accessToken,
		"User-Agent":       antigravityDashboardUA,
		"Content-Type":     "application/json",
		"X-Client-Name":    "antigravity",
		"X-Client-Version": providers.AntigravityCLIVersion,
	}
}

// antigravityPaidTierLabels maps only the paid-tier ids verified from the
// provider's own responses. g1-plus-tier is deliberately absent: no source
// confirms it, and a wrong label is worse than the provider's own name.
var antigravityPaidTierLabels = map[string]string{
	"g1-pro-tier":        "Pro",
	"g1-ultra-tier":      "Ultra",
	"g1-ultra-lite-tier": "Ultra Lite",
}

const (
	// antigravityFreeTierID is the current-tier id a free or Plus account
	// reports. The two share baseline entitlements, so the response cannot
	// tell them apart.
	antigravityFreeTierID = "free-tier"
	// antigravityGenericTierName is what currentTier.name carries on every
	// account, paid or not, which is why it cannot label the badge.
	antigravityGenericTierName = "Antigravity"
	antigravityAmbiguousPlan   = "Free/Plus"
)

type antigravitySubInfo struct {
	projectID string
	// plan is the display label: the paid tier where it is verified, else the
	// provider's own tier name.
	plan string
	// ambiguousPlan marks the Free/Plus fallback, where the provider's answer
	// does not separate the two seats.
	ambiguousPlan bool
	paidTierID    string
	// currentTierID is read for the Free/Plus fallback only.
	currentTierID string
}

// fetchAntigravitySubInfo mirrors getAntigravitySubscriptionInfo: one loadCodeAssist
// call reused for projectID + plan + tier detection.
func fetchAntigravitySubInfo(ctx context.Context, accessToken string) antigravitySubInfo {
	var sub antigravitySubInfo
	status, data, err := usagePost(ctx, antigravityDashboardBaseURL+"/v1internal:loadCodeAssist", map[string]any{
		"metadata": map[string]any{"ideType": 9, "platform": 2, "pluginType": 2},
		"mode":     1,
	}, antigravityDashboardHeaders(accessToken))
	if err != nil || status != http.StatusOK || data == nil {
		return sub
	}
	sub.projectID = antigravityProjectID(data["cloudaicompanionProject"])
	currentName := ""
	if tier, _ := data["currentTier"].(map[string]any); tier != nil {
		currentName, _ = tier["name"].(string)
		sub.currentTierID, _ = tier["id"].(string)
	}
	paidName := ""
	if paid, _ := data["paidTier"].(map[string]any); paid != nil {
		sub.paidTierID, _ = paid["id"].(string)
		paidName, _ = paid["name"].(string)
	}
	sub.plan, sub.ambiguousPlan = sub.planLabel(paidName, currentName)
	return sub
}

// planLabel resolves the badge text. Precedence: a verified paid-tier id, the
// provider's own paid-tier name, the current-tier name, and only then the
// Free/Plus fallback for a free current id. The quota gate reads paidTierID and
// is untouched by any of this.
func (s antigravitySubInfo) planLabel(paidName, currentName string) (string, bool) {
	if label, ok := antigravityPaidTierLabels[s.paidTierID]; ok {
		return label, false
	}
	if s.paidTierID != "" {
		return firstNonEmptyStr(paidName, currentName), false
	}
	if s.currentTierID == antigravityFreeTierID && isGenericTierName(currentName) {
		return antigravityAmbiguousPlan, true
	}
	return currentName, false
}

// isGenericTierName covers the provider's own tier name and an absent one: both
// say nothing the Free/Plus fallback does not say better.
func isGenericTierName(name string) bool {
	return name == "" || name == antigravityGenericTierName
}

func fetchAntigravityDashboardUsage(ctx context.Context, accessToken, projectID string) usageResult {
	sub := fetchAntigravitySubInfo(ctx, accessToken)
	pid := projectID
	if pid == "" {
		pid = sub.projectID
	}
	// An absent tier stays absent: the dashboard has to tell "the provider
	// reported no plan" apart from a plan literally named "Unknown".
	plan := sub.plan
	// planAmbiguous rides beside the label so the badge never re-derives the
	// uncertainty from the display text.
	extra := map[string]any{}
	if sub.ambiguousPlan {
		extra["planAmbiguous"] = true
	}
	// The quota summary groups are the same family+window buckets the
	// Antigravity CLI reports through `agy -p /usage`, including the provider's
	// own resetTime. Prefer them: per-model rows are projections and read as
	// 100%-remaining noise on free-tier accounts.
	if summary := fetchAntigravityDashboardWeekly(ctx, accessToken, pid); len(summary) > 0 {
		antigravityReconcileSummaryWithModels(ctx, accessToken, pid, sub, summary)
		return usageResult{plan: plan, quotas: summary, extra: extra}
	}
	headers := antigravityDashboardHeaders(accessToken)
	reqBody := map[string]any{}
	if pid != "" {
		reqBody["project"] = pid
	}
	status, body, err := usagePost(ctx, antigravityDailyBaseURL+"/v1internal:fetchAvailableModels", reqBody, headers)
	if err != nil {
		return usageResult{plan: plan, message: "Antigravity error: " + err.Error(), extra: extra}
	}
	if status == http.StatusForbidden {
		return usageResult{plan: plan, message: "Antigravity quota API access forbidden. Chat may still work.", extra: extra}
	}
	if status == http.StatusUnauthorized {
		return usageResult{plan: plan, message: "Antigravity quota API authentication expired. Chat may still work.", extra: extra}
	}
	if status < 200 || status >= 300 {
		return usageResult{plan: plan, message: fmt.Sprintf("Antigravity error: quota API returned %d.", status), extra: extra}
	}
	quotas := map[string]any{}
	isFreeTier := sub.paidTierID == "" || sub.paidTierID == "free-tier"
	if !isFreeTier {
		if models, _ := body["models"].(map[string]any); models != nil {
			for modelKey, infoRaw := range models {
				info, _ := infoRaw.(map[string]any)
				if info == nil {
					continue
				}
				qi, _ := info["quotaInfo"].(map[string]any)
				if qi == nil {
					continue
				}
				if internal, _ := info["isInternal"].(bool); internal || !antigravityImportantModels[modelKey] {
					continue
				}
				frac := math.Max(0, math.Min(1, usageNum(qi["remainingFraction"], 0)))
				total := 100.0
				remPct := math.Round(frac * 100)
				used := math.Max(0, math.Round((1.0-frac)*100))
				dn, _ := info["displayName"].(string)
				if dn == "" {
					dn = modelKey
				}
				quotas[modelKey] = map[string]any{
					"used":                used,
					"total":               total,
					"resetAt":             usageResetTime(qi["resetTime"]),
					"remainingPercentage": remPct,
					"unlimited":           false,
					"displayName":         dn,
				}
			}
		}
	}
	// No summary buckets: fall back to the per-model projection below.
	return usageResult{plan: plan, quotas: quotas, extra: extra}
}

// fetchAntigravityDashboardWeekly mirrors antigravity-weekly.js: DAILY
// retrieveUserQuotaSummary, weekly-only buckets, first match per family wins.
func fetchAntigravityDashboardWeekly(ctx context.Context, accessToken, projectID string) map[string]any {
	reqBody := map[string]any{}
	if projectID != "" {
		reqBody["project"] = projectID
	}
	status, data, err := usagePost(ctx, antigravityDailyBaseURL+"/v1internal:retrieveUserQuotaSummary", reqBody, antigravityDashboardHeaders(accessToken))
	if err != nil || status < 200 || status >= 300 || data == nil {
		return nil
	}
	var groups []any
	if g, ok := data["groups"].([]any); ok && len(g) > 0 {
		groups = g
	} else if qs, ok := data["quotaSummary"].(map[string]any); ok {
		groups, _ = qs["groups"].([]any)
	}
	if len(groups) == 0 {
		return nil
	}
	type familyTarget struct {
		key         string
		displayName string
		window      string
	}
	type familyConfig struct {
		pattern string
		weekly  familyTarget
		session familyTarget
	}
	configs := []familyConfig{
		{
			pattern: "argon",
			weekly:  familyTarget{"gemini_argon_weekly", "Gemini 4 Argon (Weekly)", "weekly"},
			session: familyTarget{"gemini_argon_session", "Gemini 4 Argon (5h)", "5h"},
		},
		{
			pattern: "neon",
			weekly:  familyTarget{"gemini_neon_weekly", "Gemini 4 Neon (Weekly)", "weekly"},
			session: familyTarget{"gemini_neon_session", "Gemini 4 Neon (5h)", "5h"},
		},
		{
			pattern: "gemini",
			weekly:  familyTarget{"gemini_weekly", "Gemini (Weekly)", "weekly"},
			session: familyTarget{"gemini_session", "Gemini (5h)", "5h"},
		},
		{
			pattern: "claude",
			weekly:  familyTarget{"claude_gpt_weekly", "Claude & GPT (Weekly)", "weekly"},
			session: familyTarget{"claude_gpt_session", "Claude & GPT (5h)", "5h"},
		},
	}
	result := map[string]any{}
	for _, gRaw := range groups {
		g, _ := gRaw.(map[string]any)
		if g == nil {
			continue
		}
		gName, _ := g["displayName"].(string)
		gNameLower := strings.ToLower(gName)
		buckets, _ := g["buckets"].([]any)
		for _, bRaw := range buckets {
			b, _ := bRaw.(map[string]any)
			if b == nil {
				continue
			}
			windowType := strings.ToLower(usageStr(b["window"]))
			bucketText := strings.ToLower(usageStr(b["bucketId"]) + " " + usageStr(b["displayName"]))
			isWeekly := windowType == "weekly" || strings.Contains(bucketText, "weekly")
			isSession := windowType == "5h" || strings.Contains(bucketText, "five hour") || strings.Contains(bucketText, "5h") || strings.Contains(bucketText, "daily") || windowType == "daily"
			if !isWeekly && !isSession {
				continue
			}
			disabled, _ := b["disabled"].(bool)
			if disabled && isWeekly {
				continue
			}
			var frac float64
			if disabled {
				frac = 0
			} else {
				var ok bool
				frac, ok = usageFiniteNum(b["remainingFraction"])
				if !ok {
					continue
				}
			}
			for _, cfg := range configs {
				if strings.Contains(gNameLower, cfg.pattern) || (cfg.pattern == "claude" && strings.Contains(gNameLower, "gpt")) {
					target := cfg.session
					if isWeekly {
						target = cfg.weekly
					}
					if _, exists := result[target.key]; exists {
						break
					}
					total := 100.0
					remPct := math.Round(frac * 100)
					used := math.Max(0, math.Round((1.0-frac)*100))
					entry := map[string]any{
						"used":                used,
						"total":               total,
						"resetAt":             usageResetTime(b["resetTime"]),
						"remainingPercentage": remPct,
						"unlimited":           false,
						"displayName":         target.displayName,
						"window":              target.window,
					}
					result[target.key] = entry
					switch target.key {
					case "gemini_argon_weekly":
						result["argon_weekly"] = entry
					case "gemini_argon_session":
						result["argon_session"] = entry
					}
					break
				}
			}
		}
	}
	return result
}

// antigravityReconcileSummaryWithModels mirrors the upstream exhaustion
// reconcile on a summary-only response: a weekly bucket that has no separate
// 5h session bucket is zeroed when every model of that family is exhausted.
// Only fetched when such a weekly-only bucket exists, so free-tier and
// full-summary accounts still avoid the per-model projection noise.
func antigravityReconcileSummaryWithModels(ctx context.Context, accessToken, projectID string, sub antigravitySubInfo, summary map[string]any) {
	if sub.paidTierID == "" || sub.paidTierID == "free-tier" {
		return
	}
	hasBucket := func(k string) bool {
		_, ok := summary[k]
		return ok
	}
	needsReconcile := (hasBucket("gemini_weekly") && !hasBucket("gemini_session")) ||
		((hasBucket("gemini_argon_weekly") || hasBucket("argon_weekly")) && !hasBucket("gemini_argon_session") && !hasBucket("argon_session")) ||
		((hasBucket("gemini_neon_weekly") || hasBucket("neon_weekly")) && !hasBucket("gemini_neon_session") && !hasBucket("neon_session")) ||
		(hasBucket("claude_gpt_weekly") && !hasBucket("claude_gpt_session"))
	if !needsReconcile {
		return
	}
	reqBody := map[string]any{}
	if projectID != "" {
		reqBody["project"] = projectID
	}
	status, body, err := usagePost(ctx, antigravityDailyBaseURL+"/v1internal:fetchAvailableModels", reqBody, antigravityDashboardHeaders(accessToken))
	if err != nil || status < 200 || status >= 300 {
		return
	}
	models, _ := body["models"].(map[string]any)
	quotas := map[string]any{}
	for modelKey, infoRaw := range models {
		info, _ := infoRaw.(map[string]any)
		if info == nil {
			continue
		}
		qi, _ := info["quotaInfo"].(map[string]any)
		if qi == nil {
			continue
		}
		if internal, _ := info["isInternal"].(bool); internal || !antigravityImportantModels[modelKey] {
			continue
		}
		frac := math.Max(0, math.Min(1, usageNum(qi["remainingFraction"], 0)))
		quotas[modelKey] = map[string]any{
			"remainingPercentage": math.Round(frac * 100),
			"resetAt":             usageResetTime(qi["resetTime"]),
		}
	}
	if !hasBucket("gemini_session") {
		antigravityReconcileFamily(quotas, "gemini-", "image", summary["gemini_weekly"])
	}
	if !hasBucket("gemini_argon_session") && !hasBucket("argon_session") {
		antigravityReconcileFamily(quotas, "gemini-4-argon", "", summary["gemini_argon_weekly"])
		antigravityReconcileFamily(quotas, "gemini-4-argon", "", summary["argon_weekly"])
	}
	if !hasBucket("gemini_neon_session") && !hasBucket("neon_session") {
		antigravityReconcileFamily(quotas, "gemini-4-neon", "", summary["gemini_neon_weekly"])
		antigravityReconcileFamily(quotas, "gemini-4-neon", "", summary["neon_weekly"])
	}
	if !hasBucket("claude_gpt_session") {
		antigravityReconcileFamily(quotas, "claude-", "", summary["claude_gpt_weekly"])
	}
}

// antigravityReconcileFamily mirrors the upstream reconcile: when every model of
// a family is exhausted, the weekly summary bucket is zeroed too.
func antigravityReconcileFamily(quotas map[string]any, prefix, exclude string, wqRaw any) {
	wq, _ := wqRaw.(map[string]any)
	if wq == nil {
		return
	}
	var family []map[string]any
	var maxReset string
	for k, v := range quotas {
		if !strings.HasPrefix(k, prefix) {
			continue
		}
		if exclude != "" && strings.Contains(k, exclude) {
			continue
		}
		m, _ := v.(map[string]any)
		if m == nil {
			continue
		}
		family = append(family, m)
		if rs, _ := m["resetAt"].(string); rs > maxReset {
			maxReset = rs
		}
	}
	if len(family) == 0 {
		return
	}
	for _, m := range family {
		if p, _ := m["remainingPercentage"].(float64); p != 0 {
			return
		}
	}
	if pct, _ := wq["remainingPercentage"].(float64); pct > 0 {
		total, _ := wq["total"].(float64)
		wq["used"] = total
		wq["remainingPercentage"] = 0.0
		if maxReset != "" {
			wq["resetAt"] = maxReset
		}
	}
}

// antigravityProjectID mirrors chat.extractProjectID (unexported there):
// cloudaicompanionProject arrives as a string id or an {id} object.
func antigravityProjectID(val any) string {
	if s, ok := val.(string); ok {
		return strings.TrimSpace(s)
	}
	if m, ok := val.(map[string]any); ok {
		if id, _ := m["id"].(string); id != "" {
			return strings.TrimSpace(id)
		}
	}
	return ""
}
