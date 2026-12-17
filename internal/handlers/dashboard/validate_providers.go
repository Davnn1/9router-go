package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	json "encoding/json/v2"
	"fmt"
	"net/http"
	"os"
	"strings"

	"9router/proxy/internal/providers"
)

func validateCloudflareAI(ctx context.Context, cfg providers.ProviderConfig, apiKey string, psd map[string]any) validateOutcome {
	accountID := psdStr(psd, "accountId")
	if accountID == "" {
		accountID = os.Getenv("CLOUDFLARE_ACCOUNT_ID")
	}
	if accountID == "" {
		return validateOutcome{supported: true, message: "Missing Account ID"}
	}
	payload, _ := json.Marshal(map[string]any{
		"model":      validateDefaultModel("cloudflare-ai"),
		"messages":   []map[string]string{{"role": "user", "content": probeMessageContent}},
		"max_tokens": 1,
	})
	url := "https://api.cloudflare.com/client/v4/accounts/" + accountID + "/ai/v1/chat/completions"
	status, _, err := validateProbeDo(ctx, http.MethodPost, url, map[string]string{
		"Authorization": "Bearer " + apiKey,
		"Content-Type":  "application/json",
	}, payload)
	if err != nil {
		return validateOutcome{supported: true, message: err.Error()}
	}
	valid := status != http.StatusUnauthorized && status != http.StatusForbidden && status != http.StatusNotFound
	out := validateOutcome{valid: valid, supported: true}
	if !valid {
		out.message = "Invalid API token or Account ID"
	}
	return out
}

// validateSystemOneLane proves a key against a System One lane with the
// cheapest call the protocol offers: one single-token noul evaluation. Both
// v1m and Nace Drex answer exactly this shape, so the body, the auth header
// and the rule that only a 401/403 means an invalid key are shared.
func validateSystemOneLane(ctx context.Context, apiKey, probeURL, probeModel string) validateOutcome {
	payload, _ := json.Marshal(map[string]any{
		"model":     probeModel,
		"state":     "probe",
		"questions": map[string]any{"probe": map[string]string{"type": "noul"}},
	})
	status, _, err := validateProbeDo(ctx, http.MethodPost, probeURL, map[string]string{
		"Authorization": "Bearer " + apiKey,
		"Content-Type":  "application/json",
	}, payload)
	if err != nil {
		return validateOutcome{supported: true, message: err.Error()}
	}
	return validateOutcome{
		valid:     status != http.StatusUnauthorized && status != http.StatusForbidden,
		supported: true,
	}
}

func validateV1M(ctx context.Context, apiKey string) validateOutcome {
	return validateSystemOneLane(ctx, apiKey, v1mProbeURL, v1mProbeModel)
}

func validateAzure(ctx context.Context, apiKey string, psd map[string]any) validateOutcome {
	endpoint := strings.TrimSuffix(strings.TrimSpace(psdStr(psd, "azureEndpoint")), "/")
	deployment := psdStr(psd, "deployment")
	if deployment == "" {
		deployment = "gpt-4"
	}
	apiVersion := psdStr(psd, "apiVersion")
	if apiVersion == "" {
		apiVersion = "2024-10-01-preview"
	}
	if endpoint == "" {
		return validateOutcome{supported: true, message: "Invalid API key or Azure configuration"}
	}
	headers := map[string]string{
		"api-key":      apiKey,
		"Content-Type": "application/json",
	}
	if org := psdStr(psd, "organization"); org != "" {
		headers["OpenAI-Organization"] = org
	}
	payload, _ := json.Marshal(map[string]any{
		"messages":   []map[string]string{{"role": "user", "content": probeMessageContent}},
		"max_tokens": 1,
	})
	url := endpoint + "/openai/deployments/" + deployment + "/chat/completions?api-version=" + apiVersion
	status, _, err := validateProbeDo(ctx, http.MethodPost, url, headers, payload)
	if err != nil {
		return validateOutcome{supported: true, message: err.Error()}
	}
	valid := status != http.StatusUnauthorized && status != http.StatusForbidden
	out := validateOutcome{valid: valid, supported: true}
	if !valid {
		out.message = "Invalid API key or Azure configuration"
	}
	return out
}

func validateOpencode(ctx context.Context, provider string, cfg providers.ProviderConfig, psd map[string]any, apiKey string) validateOutcome {
	// A key check is a question about the key, not about one model. Read the
	// provider's own catalogue first: a 200 there proves the key without
	// picking a model at all, which is the only answer that cannot go stale
	// when the catalogue rotates (upstream hardcoded a free-tier id and the Go
	// lane refused it).
	if out, decided := validateOpencodeCatalog(ctx, provider, cfg, psd, apiKey); decided {
		return out
	}

	// The catalogue was unreachable or refused the request shape, not the key.
	// Fall back to chat with deterministic candidates: the operator's pinned
	// model, then the lane's served ids. A model-scoped refusal advances to the
	// next candidate; only an authentication failure stops the loop.
	last := validateOutcome{supported: true, message: "Invalid API key"}
	for _, model := range opencodeProbeModels(provider, psd) {
		out, authFailure := validateOpencodeChat(ctx, cfg, apiKey, model)
		if out.valid {
			return out
		}
		last = out
		if authFailure {
			return out
		}
	}
	return last
}

// validateOpencodeCatalog probes GET /models with the connection's identity.
// decided is false when the catalogue itself is unusable (network, 404, 405,
// 5xx), which is the caller's cue to fall back to a chat probe.
func validateOpencodeCatalog(ctx context.Context, provider string, cfg providers.ProviderConfig, psd map[string]any, apiKey string) (validateOutcome, bool) {
	for _, url := range opencodeCatalogURLs(provider, cfg, psd) {
		status, body, err := validateProbeDo(ctx, http.MethodGet, url, opencodeProbeHeaders(apiKey, false), nil)
		if err != nil {
			continue
		}
		switch {
		case status == http.StatusOK:
			return validateOutcome{valid: true, supported: true}, true
		case status == http.StatusUnauthorized:
			return validateOutcome{supported: true, message: "Invalid API key"}, true
		case status == http.StatusTooManyRequests:
			// The key was accepted; the account is only rate limited.
			return validateOutcome{valid: true, supported: true}, true
		case status == http.StatusForbidden || status == http.StatusUnavailableForLegalReasons:
			if opencodeIdentityRefusal(body) {
				return validateOutcome{supported: true, message: fmt.Sprintf("OpenCode refused this client's identity (%d); the API key was not rejected", status)}, true
			}
			return validateOutcome{supported: true, message: "Invalid API key"}, true
		}
		// 404/405/5xx: this catalogue URL is not the one this lane serves.
	}
	return validateOutcome{}, false
}

// opencodeCatalogURLs lists the catalogue endpoints worth probing, most
// authoritative first. The test lane (/zen/v1) accepts a Go subscription key
// even though inference for that plan lives on /inference/go, so it is probed
// before the inference base.
func opencodeCatalogURLs(provider string, cfg providers.ProviderConfig, psd map[string]any) []string {
	var urls []string
	if psd != nil {
		if m, ok := psd["modelsUrl"].(string); ok && strings.TrimSpace(m) != "" {
			urls = append(urls, strings.TrimSpace(m))
		}
	}
	urls = append(urls, "https://opencode.ai/zen/v1/models")
	base := strings.TrimSuffix(strings.TrimSpace(cfg.BaseURL), "/")
	base = strings.TrimSuffix(base, "/chat/completions")
	if base != "" {
		urls = append(urls, base+"/models")
	}
	seen := map[string]bool{}
	out := urls[:0]
	for _, u := range urls {
		if u == "" || seen[u] {
			continue
		}
		seen[u] = true
		out = append(out, u)
	}
	return out
}

// opencodeProbeModels is the deterministic chat fallback order.
func opencodeProbeModels(provider string, psd map[string]any) []string {
	var models []string
	if psd != nil {
		for _, key := range []string{"defaultModel", "assignedModel"} {
			if m, ok := psd[key].(string); ok && strings.TrimSpace(m) != "" {
				models = append(models, strings.TrimSpace(m))
			}
		}
	}
	if provider == "opencode-go" {
		models = append(models, "mimo-v2.6-flash", "glm-5.3-flash", "deepseek-flash")
	} else {
		models = append(models, "deepseek-v4.1-flash-free")
	}
	seen := map[string]bool{}
	out := models[:0]
	for _, raw := range models {
		m := strings.TrimPrefix(strings.TrimPrefix(raw, "oc/"), "opencode/")
		m = strings.TrimSpace(m)
		if m == "" || seen[m] {
			continue
		}
		seen[m] = true
		out = append(out, m)
	}
	return out
}

// validateOpencodeChat sends one minimal chat request. authFailure reports a
// rejection that another model cannot fix.
func validateOpencodeChat(ctx context.Context, cfg providers.ProviderConfig, apiKey, model string) (validateOutcome, bool) {
	payload, _ := json.Marshal(map[string]any{
		"model":      model,
		"messages":   []map[string]string{{"role": "user", "content": probeMessageContent}},
		"stream":     true,
		"max_tokens": 1,
	})
	url := strings.TrimSpace(cfg.BaseURL)
	if url == "" {
		url = "https://opencode.ai/inference/openai/v1/chat/completions"
	}
	status, body, err := validateProbeDo(ctx, http.MethodPost, url, opencodeProbeHeaders(apiKey, true), payload)
	if err != nil {
		return validateOutcome{supported: true, message: err.Error()}, false
	}
	if status == http.StatusOK || status == http.StatusTooManyRequests {
		return validateOutcome{valid: true, supported: true}, false
	}
	errMsg := probeProviderErrorMessage(body, fmt.Sprintf("OpenCode API error (%d)", status))
	lower := strings.ToLower(errMsg)
	modelScoped := strings.Contains(lower, "model") || strings.Contains(lower, "not included") || strings.Contains(lower, "isn't included")
	authFailure := (status == http.StatusUnauthorized || status == http.StatusForbidden) && !modelScoped
	return validateOutcome{supported: true, message: errMsg}, authFailure
}

// opencodeProbeHeaders carries the discovery CLI identity OpenCode expects on
// both the catalogue and the chat lane.
func opencodeProbeHeaders(apiKey string, jsonBody bool) map[string]string {
	authKey := strings.TrimSpace(apiKey)
	if authKey == "" {
		authKey = "public"
	}
	sum := sha256.Sum256([]byte(apiKey))
	headers := map[string]string{
		"Accept":             "application/json",
		"Authorization":      "Bearer " + authKey,
		"x-api-key":          authKey,
		"x-opencode-client":  "cli",
		"x-opencode-session": "validate-" + hex.EncodeToString(sum[:])[:16],
		"User-Agent":         "opencode/latest/2.5.1/cli",
	}
	if jsonBody {
		headers["Content-Type"] = "application/json"
	}
	return headers
}

// opencodeIdentityRefusal reports the 403/451 bodies that refuse the client
// identity or the request shape rather than the key.
func opencodeIdentityRefusal(body []byte) bool {
	lower := strings.ToLower(string(body))
	for _, marker := range []string{"freetier", "free tier", "free-tier", "geo", "region", "blocked", "cloudflare"} {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// validateOpenKodo checks the key against the same usage endpoint the quota
// tracker reads: 200 proves the ok_live_ key without touching a model.
func validateOpenKodo(ctx context.Context, apiKey string) validateOutcome {
	apiKey = strings.TrimSpace(apiKey)
	if apiKey == "" {
		return validateOutcome{supported: true, message: "Missing OpenKodo API key"}
	}
	status, body, err := validateProbeDo(ctx, http.MethodGet, openKodoUsageURL, map[string]string{
		"Authorization": "Bearer " + apiKey,
		"Accept":        "application/json",
	}, nil)
	if err != nil {
		return validateOutcome{supported: true, message: err.Error()}
	}
	switch status {
	case http.StatusOK, http.StatusTooManyRequests:
		return validateOutcome{valid: true, supported: true}
	case http.StatusUnauthorized, http.StatusForbidden:
		return validateOutcome{supported: true, message: "Invalid API key"}
	}
	return validateOutcome{supported: true, message: probeProviderErrorMessage(body, fmt.Sprintf("OpenKodo API error (%d)", status))}
}

func validateOllamaLocal(ctx context.Context, psd map[string]any) validateOutcome {
	host := strings.TrimSuffix(strings.TrimSpace(psdStr(psd, "baseUrl")), "/")
	if host == "" {
		host = "http://localhost:11434"
	}
	status, _, err := validateProbeDo(ctx, http.MethodGet, host+"/api/tags", nil, nil)
	if err != nil {
		return validateOutcome{supported: true, message: err.Error()}
	}
	out := validateOutcome{valid: status == http.StatusOK, supported: true}
	if !out.valid {
		out.message = "Could not reach Ollama at " + host
	}
	return out
}

// validateXiaomiTokenplanBase maps Token Plan regions to their API base URLs.
var validateXiaomiTokenplanBase = map[string]string{
	"sgp": "https://token-plan-sgp.xiaomimimo.com/v1",
	"cn":  "https://token-plan-cn.xiaomimimo.com/v1",
	"ams": "https://token-plan-ams.xiaomimimo.com/v1",
}

func validateXiaomiTokenplan(ctx context.Context, apiKey string, psd map[string]any) validateOutcome {
	region := psdStr(psd, "region")
	base := validateXiaomiTokenplanBase[region]
	if base == "" {
		base = validateXiaomiTokenplanBase["sgp"]
	}
	status, _, err := validateProbeDo(ctx, http.MethodGet, base+"/models", map[string]string{
		"Authorization": "Bearer " + apiKey,
	}, nil)
	if err != nil {
		return validateOutcome{supported: true, message: err.Error()}
	}
	// /models answers 403 for valid keys without list permission — only 401 is fatal.
	return validateOutcome{valid: status != http.StatusUnauthorized, supported: true}
}
