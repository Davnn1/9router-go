package dashboard

import (
	"context"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Xiaomi MiMo Token Plan credits.
//
// The plan's own API answers GET {base}/platform/token_plan with the billing
// cycle and a credit counter, authenticated by the same tp- key the inference
// calls use. Two things make it easy to get wrong:
//
//   - The base URL is per region (cn / sgp / ams), and the key only works
//     against the cluster it was issued for.
//   - The counters are credits, not tokens or money. Mapping them into the
//     quota row's used/total fields keeps the dashboard's percentage math
//     honest without pretending a credit is a token.
var xiaomiTokenPlanBaseURL = "https://token-plan-%s.xiaomimimo.com/v1"

func fetchXiaomiTokenPlanUsage(ctx context.Context, apiKey string, psd map[string]any) usageResult {
	const plan = "MiMo · Token Plan"
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return usageResult{plan: plan, message: "Xiaomi Token Plan API key not available. Add or re-connect the key to view quota."}
	}

	region := strings.ToLower(strings.TrimSpace(psdStr(psd, "region")))
	switch region {
	case "cn", "sgp", "ams":
	default:
		region = "sgp"
	}

	status, _, out, err := usageGet(ctx, fmt.Sprintf(xiaomiTokenPlanBaseURL, region)+"/platform/token_plan", map[string]string{
		"Authorization": "Bearer " + apiKey,
		"api-key":       apiKey,
		"Accept":        "application/json",
	})
	if err != nil {
		return usageResult{plan: plan, message: fmt.Sprintf("Xiaomi Token Plan error: %v", err)}
	}
	switch status {
	case http.StatusUnauthorized, http.StatusForbidden:
		return usageResult{plan: plan, message: "Xiaomi Token Plan rejected this key. Check that it is a tp- key for the selected region."}
	}
	if status < 200 || status >= 300 {
		return usageResult{plan: plan, message: fmt.Sprintf("Xiaomi Token Plan usage API error (%d).", status)}
	}

	body := usageJSON(out)
	// The documented envelope may wrap the fields in data; accept both shapes.
	holder := body
	if data, ok := body["data"].(map[string]any); ok {
		holder = data
	}
	quota, ok := holder["quota"].(map[string]any)
	if !ok {
		// A plan without a quota block still carries the cycle; report it
		// rather than showing an empty table.
		return usageResult{plan: plan, message: "Xiaomi Token Plan usage response carried no quota block."}
	}

	total, _ := usageFiniteNum(quota["total_credits"])
	used, _ := usageFiniteNum(quota["used_credits"])
	remaining, ok := usageFiniteNum(quota["remaining_credits"])
	if !ok {
		remaining = total - used
		if remaining < 0 {
			remaining = 0
		}
	}
	if total <= 0 {
		return usageResult{plan: plan, message: "Xiaomi Token Plan reported a zero credit limit."}
	}

	remainingPct := remaining / total * 100
	if remainingPct < 0 {
		remainingPct = 0
	}
	if remainingPct > 100 {
		remainingPct = 100
	}

	resetAt := ""
	if period, ok := holder["period"].(map[string]any); ok {
		resetAt = xiaomiPeriodEnd(psdStr(period, "end_at"))
	}

	label := psdStr(holder, "plan_code")
	if label == "" {
		label = "monthly"
	}

	quotas := map[string]any{
		label: map[string]any{
			"used":                used,
			"total":               total,
			"remaining":           remaining,
			"remainingPercentage": remainingPct,
			"resetAt":             resetAt,
			"unlimited":           false,
		},
	}
	return usageResult{plan: plan, quotas: quotas}
}

// xiaomiPeriodEnd normalizes the plan's UTC "YYYY-MM-DD HH:MM:SS" timestamp
// into RFC3339 so the dashboard's reset countdown parses it. An unparseable
// value is dropped rather than guessed.
func xiaomiPeriodEnd(raw string) string {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return ""
	}
	for _, layout := range []string{"2006-01-02 15:04:05", time.RFC3339} {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UTC().Format(time.RFC3339)
		}
	}
	return ""
}
