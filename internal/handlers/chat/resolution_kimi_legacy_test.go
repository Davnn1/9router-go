package chat

import "testing"

// TestResolveProviderAlias_LegacyKimiCoding pins the entry point every combo
// member string goes through (resolveModelEntry -> resolveProviderAlias). A
// stored combo written before the provider merge spells its members
// `kimi-coding/<model>`; the connections behind it were renamed to `kimi` by
// MigrateLegacyProviderIDs, so without this alias the member resolves to a
// provider with no rows and the fallback loop drops it.
func TestResolveProviderAlias_LegacyKimiCoding(t *testing.T) {
	if got := resolveProviderAlias("kimi-coding"); got != "kimi" {
		t.Errorf("resolveProviderAlias(kimi-coding) = %q, want kimi", got)
	}
	if provider, _ := splitProviderModel("kimi-coding/k3.1-pro"); provider != "kimi-coding" {
		t.Errorf("splitProviderModel prefix = %q; the alias is applied after the split", provider)
	}
}

// TestResolveModelEntry_LegacyKimiCodingPrefix proves the split-then-alias order
// the resolver relies on: the member is split into provider/model and only the
// provider is folded onto its canonical id, so the model id survives untouched.
func TestResolveModelEntry_LegacyKimiCodingPrefix(t *testing.T) {
	provider, model := splitProviderModel("kimi-coding/k3.1-pro")
	canonical := resolveProviderAlias(provider)
	if canonical != "kimi" || model != "k3.1-pro" {
		t.Errorf("resolved (%q, %q), want (kimi, k3.1-pro)", canonical, model)
	}
}
