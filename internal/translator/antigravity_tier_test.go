package translator

import (
	"testing"

	"9router/proxy/internal/providers"
)

func TestAntigravityEffortTier(t *testing.T) {
	cases := []struct {
		name  string
		model string
		body  string
		want  string
	}{
		{"model suffix wins over the body", "gemini-3.8-flash(low)", `{"reasoning_effort":"high"}`, "low"},
		{"reasoning_effort", "gemini-3.8-flash", `{"reasoning_effort":"high"}`, "high"},
		{"output_config effort", "gemini-3.8-flash", `{"output_config":{"effort":"low"}}`, "low"},
		{"reasoning object effort", "gemini-3.8-flash", `{"reasoning":{"effort":"medium"}}`, "medium"},
		{"xhigh folds onto high", "gemini-3.8-flash", `{"reasoning_effort":"xhigh"}`, "high"},
		{"minimal folds onto low", "gemini-3.8-flash", `{"reasoning_effort":"minimal"}`, "low"},
		{"large budget tokens read high", "gemini-3.8-flash", `{"thinking":{"budget_tokens":24576}}`, "high"},
		{"small budget tokens read low", "gemini-3.8-flash", `{"thinking":{"budget_tokens":2048}}`, "low"},
		{"mid budget tokens read medium", "gemini-3.8-flash", `{"thinking":{"budget_tokens":8192}}`, "medium"},
		{"effort beats budget tokens", "gemini-3.8-flash", `{"reasoning_effort":"low","thinking":{"budget_tokens":24576}}`, "low"},
		{"no tier requested", "gemini-3.8-flash", `{}`, ""},
		{"no body", "gemini-3.8-flash", "", ""},
		{"non-string effort ignored", "gemini-3.8-flash", `{"reasoning_effort":3}`, ""},
	}
	for _, tc := range cases {
		if got := AntigravityEffortTier(tc.model, []byte(tc.body)); got != tc.want {
			t.Errorf("%s: AntigravityEffortTier(%q, %s) = %q, want %q", tc.name, tc.model, tc.body, got, tc.want)
		}
	}
}

// The bare catalog ids are the medium tier, so an unadorned id must follow the
// client's effort to the tiered backend id instead of always landing medium.
func TestAntigravityTieredModel(t *testing.T) {
	cases := []struct {
		name  string
		model string
		body  string
		want  string
	}{
		// 3.8 serves one tiered id, so every effort resolves to the same
		// backend id and the level travels in the request body.
		{"high effort", "gemini-3.8-flash", `{"reasoning_effort":"high"}`, "gemini-3.8-flash-tiered"},
		{"low effort", "gemini-3.8-flash", `{"reasoning_effort":"low"}`, "gemini-3.8-flash-tiered"},
		{"medium effort", "gemini-3.8-flash", `{"reasoning_effort":"medium"}`, "gemini-3.8-flash-tiered"},
		{"default when omitted", "gemini-3.8-flash", `{}`, "gemini-3.8-flash-tiered"},
		{"high via budget tokens", "gemini-3.8-flash", `{"thinking":{"budget_tokens":24576}}`, "gemini-3.8-flash-tiered"},
		{"low via budget tokens", "gemini-3.8-flash", `{"thinking":{"budget_tokens":2048}}`, "gemini-3.8-flash-tiered"},
		{"output_config effort", "gemini-3.8-flash", `{"output_config":{"effort":"high"}}`, "gemini-3.8-flash-tiered"},
		{"model suffix", "gemini-3.8-flash(low)", `{"reasoning_effort":"high"}`, "gemini-3.8-flash-tiered"},
		{"per-tier catalog id", "gemini-3.8-flash-high", `{}`, "gemini-3.8-flash-tiered"},
		{"argon follows effort", "gemini-4-argon", `{"reasoning_effort":"low"}`, "gemini-4-argon-low"},
		{"carbon follows effort high", "gemini-4-carbon", `{"reasoning_effort":"high"}`, "gemini-4-carbon-high"},
		{"carbon follows effort low", "gemini-4-carbon", `{"reasoning_effort":"low"}`, "gemini-4-carbon-low"},
		{"carbon default high", "gemini-4-carbon", `{}`, "gemini-4-carbon-high"},
		{"claude family follows effort", "claude-sonnet-5-5", `{"reasoning_effort":"low"}`, "claude-sonnet-5-5-low"},
		{"unknown tier keeps the family", "gemini-3.8-flash", `{"reasoning_effort":"turbo"}`, "gemini-3.8-flash-tiered"},
		{"pro high resolves through its tiered row", "gemini-3.1-pro", `{"reasoning_effort":"high"}`, "gemini-pro-agent"},
		{"medium pro keeps the plain synonym mapping", "gemini-3.1-pro", `{"reasoning_effort":"medium"}`, "gemini-pro-agent"},
	}
	for _, tc := range cases {
		if got := AntigravityTieredModel(tc.model, []byte(tc.body)); got != tc.want {
			t.Errorf("%s: AntigravityTieredModel(%q, %s) = %q, want %q", tc.name, tc.model, tc.body, got, tc.want)
		}
	}
}

func TestAntigravityVirtualFamilyTiers(t *testing.T) {
	cases := []struct{ model, body, want string }{
		{"gemini-4-neon(high)", `{}`, "gemini-4-neon-high"},
		{"gemini-4-neon", `{"reasoning_effort":"low"}`, "gemini-4-neon-low"},
		{"gemini-4-neon", `{}`, "gemini-4-neon-high"},
		{"gemini-4-hydrogen(high)", `{}`, "gemini-4-hydrogen-high"},
		{"gemini-4-hydrogen", `{"reasoning_effort":"high"}`, "gemini-4-hydrogen-high"},
		{"gemini-4-argon(high)", `{}`, "gemini-4-argon-high"},
	}
	for _, tc := range cases {
		if got := AntigravityTieredModel(tc.model, []byte(tc.body)); got != tc.want {
			t.Errorf("AntigravityTieredModel(%q, %s) = %q, want %q", tc.model, tc.body, got, tc.want)
		}
	}
}

func TestAntigravityDynamicMaxTier(t *testing.T) {
	providers.RegisterAntigravityFamily("gemini-5-neon", []string{"low", "high", "max"})
	if got := AntigravityTieredModel("gemini-5-neon(max)", []byte(`{}`)); got != "gemini-5-neon-max" {
		t.Errorf("dynamic max tier = %q, want gemini-5-neon-max", got)
	}
}

func TestAntigravityHeliumFamily(t *testing.T) {
	cases := []struct{ model, body, want string }{
		{"gemini-helium", `{}`, "gemini-helium-high"},
		{"gemini-helium(low)", `{}`, "gemini-helium-low"},
		{"gemini-helium(medium)", `{}`, "gemini-helium-medium"},
		{"gemini-helium(high)", `{}`, "gemini-helium-high"},
		{"gemini-helium(xhigh)", `{}`, "gemini-helium-xhigh"},
		{"gemini-helium-tiered(high)", `{}`, "gemini-helium-tiered-high"},
		{"gemini-helium-tiered(xhigh)", `{}`, "gemini-helium-tiered-xhigh"},
	}
	for _, tc := range cases {
		if got := AntigravityTieredModel(tc.model, []byte(tc.body)); got != tc.want {
			t.Errorf("AntigravityTieredModel(%q) = %q, want %q", tc.model, got, tc.want)
		}
	}
}
