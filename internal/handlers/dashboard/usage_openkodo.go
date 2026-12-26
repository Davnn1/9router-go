package dashboard

import (
	"context"
	"fmt"
	"math"
	"net/http"
	"strings"
	"time"
)

// OpenKodo quota, read from the endpoint its own magpie plugin uses
// (GET /api/plugin/usage with the ok_live_ key as a Bearer token).
//
// The plan is not a dollar wallet: every model's monthly limit is the whole
// plan spent on that model, so the API reports shares (used percentages) and
// the quota rows stay percentages rather than pretending to be money.
var openKodoUsageURL = "https://api.openkodo.ai/api/plugin/usage"

const (
	openKodoFiveHourSpan = 5 * time.Hour
	openKodoSevenDaySpan = 7 * 24 * time.Hour
)

func fetchOpenKodoUsage(ctx context.Context, apiKey string) usageResult {
	const basePlan = "OpenKodo"
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return usageResult{plan: basePlan, message: "OpenKodo API key not available. Add a key to view usage."}
	}

	status, _, out, err := usageGet(ctx, openKodoUsageURL, map[string]string{
		"Authorization": "Bearer " + apiKey,
		"Accept":        "application/json",
	})
	if err != nil {
		return usageResult{plan: basePlan, message: fmt.Sprintf("OpenKodo error: %v", err)}
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return usageResult{plan: basePlan, message: "OpenKodo rejected this API key. Check the ok_live_ key."}
	case http.StatusTooManyRequests:
		return usageResult{plan: basePlan, message: "OpenKodo usage API is rate limited. Try again shortly."}
	}
	if status < 200 || status >= 300 {
		return usageResult{plan: basePlan, message: fmt.Sprintf("OpenKodo usage API error (%d).", status)}
	}

	d := usageJSON(out)
	plan := basePlan
	if name := strings.TrimSpace(psdStr(d, "plan")); name != "" {
		plan = basePlan + " · " + strings.ToUpper(name[:1]) + name[1:]
	}

	usedPct := func(field string, used, limit float64) float64 {
		if v, ok := usageFiniteNum(d[field]); ok {
			return openKodoClampPercent(v)
		}
		if limit > 0 {
			return openKodoClampPercent(used / limit * 100)
		}
		return 0
	}
	num := func(key string) float64 {
		v, _ := usageFiniteNum(d[key])
		return v
	}
	percentRow := func(used float64, resetAt string) map[string]any {
		remaining := 100 - used
		return map[string]any{
			"used":                used,
			"total":               100.0,
			"remaining":           remaining,
			"remainingPercentage": remaining,
			"resetAt":             resetAt,
			"unlimited":           false,
		}
	}

	quotas := map[string]any{}
	if _, hasPlanPct := usageFiniteNum(d["plan_used_pct"]); hasPlanPct || num("credits_included_micros") > 0 {
		included := num("credits_included_micros")
		remainingCredits := num("credits_remaining_micros")
		quotas["Plan"] = percentRow(
			usedPct("plan_used_pct", included-remainingCredits, included),
			usageResetTime(d["period_end"]),
		)
	}

	if _, ok := usageFiniteNum(d["window_5h_used_pct"]); ok || num("credits_per_5h_micros") > 0 {
		quotas["5h"] = percentRow(
			usedPct("window_5h_used_pct", num("cost_5h_micros"), num("credits_per_5h_micros")),
			openKodoBlockReset(d["resets_5h_at"], d["oldest_5h"], openKodoFiveHourSpan),
		)
	}
	if _, ok := usageFiniteNum(d["window_7d_used_pct"]); ok || num("credits_per_week_micros") > 0 {
		quotas["7d"] = percentRow(
			usedPct("window_7d_used_pct", num("cost_7d_micros"), num("credits_per_week_micros")),
			openKodoBlockReset(d["resets_7d_at"], d["oldest_7d"], openKodoSevenDaySpan),
		)
	}

	if mw, ok := d["model_window"].(map[string]any); ok {
		used, limit := numFromMap(mw, "used"), numFromMap(mw, "limit")
		if limit > 0 {
			usedShare := openKodoClampPercent(used / limit * 100)
			label := "Requests / 5h"
			if model := strings.TrimSpace(psdStr(mw, "model")); model != "" {
				label += " · " + model
			}
			quotas[label] = map[string]any{
				"used":                used,
				"total":               limit,
				"remaining":           100 - usedShare,
				"remainingPercentage": 100 - usedShare,
				"resetAt":             openKodoBlockReset(d["resets_5h_at"], d["oldest_5h"], openKodoFiveHourSpan),
				"unlimited":           false,
			}
		}
	}

	if len(quotas) == 0 {
		return usageResult{plan: plan, message: "OpenKodo usage response carried no quota data."}
	}
	return usageResult{plan: plan, quotas: quotas}
}

func openKodoClampPercent(v float64) float64 {
	if math.IsNaN(v) || math.IsInf(v, 0) {
		return 0
	}
	return math.Max(0, math.Min(100, v))
}

func numFromMap(m map[string]any, key string) float64 {
	v, _ := usageFiniteNum(m[key])
	return v
}

// openKodoBlockReset prefers the explicit reset timestamp and falls back to
// "block start + window" (older API payloads only sent the block start).
func openKodoBlockReset(resets, oldest any, span time.Duration) string {
	if s := usageResetTime(resets); s != "" {
		return s
	}
	if s := usageResetTime(oldest); s != "" {
		if t, err := time.Parse(time.RFC3339, s); err == nil {
			return t.Add(span).UTC().Format(time.RFC3339)
		}
	}
	return ""
}
