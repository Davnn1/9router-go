package providers

import "testing"

// TestResolveAlias_LegacyKimiCoding pins the compatibility guarantee that lets
// MigrateLegacyProviderIDs rewrite connection rows without breaking the rest of
// the configuration: a combo member or a provider-scoped setting still written
// as `kimi-coding/...` has to resolve to the canonical `kimi` provider, because
// after the migration no connection carries the legacy id any more. Without the
// alias the member resolves to a provider with zero connections and is skipped
// in the middle of a combo fallback.
func TestResolveAlias_LegacyKimiCoding(t *testing.T) {
	tests := []struct {
		name  string
		alias string
		want  string
	}{
		{name: "legacy provider id folds onto kimi", alias: "kimi-coding", want: "kimi"},
		{name: "short alias still resolves", alias: "km", want: "kimi"},
		{name: "canonical id is unchanged", alias: "kimi", want: "kimi"},
		{name: "unknown ids pass through", alias: "not-a-provider", want: "not-a-provider"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := ResolveAlias(tt.alias); got != tt.want {
				t.Errorf("ResolveAlias(%q) = %q, want %q", tt.alias, got, tt.want)
			}
		})
	}
}

// TestLegacyKimiCodingResolvesToUsableProviderConfig proves the alias lands on a
// provider the router can actually dial: same base URL and the usage endpoint
// the quota tracker reads, so a legacy id never turns into a lookup miss.
func TestLegacyKimiCodingResolvesToUsableProviderConfig(t *testing.T) {
	canonical := KnownProviders[ResolveAlias("kimi-coding")]
	if canonical.BaseURL == "" || canonical.UsageURL == "" {
		t.Fatalf("kimi resolves to an unusable config: %+v", canonical)
	}
	if legacy := KnownProviders["kimi-coding"]; legacy.BaseURL != canonical.BaseURL {
		t.Errorf("legacy entry base URL %q differs from canonical %q", legacy.BaseURL, canonical.BaseURL)
	}
}
