package dashboard

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"9router/proxy/internal/providers"
)

// opencodeTestCfg mirrors the Go lane's registry entry: the chat base is the
// inference lane, so a catalogue probe has to be derived from it.
var opencodeTestCfg = providers.ProviderConfig{
	BaseURL: "https://opencode.ai/inference/go/openai/v1/chat/completions",
}

func stubValidateProbe(t *testing.T, fn func(ctx context.Context, method, rawURL string, headers map[string]string, body []byte) (int, []byte, error)) {
	t.Helper()
	orig := validateProbeDo
	validateProbeDo = fn
	t.Cleanup(func() { validateProbeDo = orig })
}

// A catalogue 200 proves the key without sending a model at all.
func TestValidateOpencodeCatalogProvesKey(t *testing.T) {
	var calls []string
	stubValidateProbe(t, func(ctx context.Context, method, rawURL string, headers map[string]string, body []byte) (int, []byte, error) {
		calls = append(calls, method+" "+rawURL)
		return http.StatusOK, []byte(`{"data":[{"id":"mimo-v2.6-flash"}]}`), nil
	})

	out := validateOpencode(context.Background(), "opencode-go", opencodeTestCfg, nil, "tp-key")
	if !out.valid {
		t.Fatalf("outcome = %+v, want valid", out)
	}
	if len(calls) != 1 || !strings.HasPrefix(calls[0], "GET ") {
		t.Fatalf("calls = %v, want one GET", calls)
	}
}

func TestValidateOpencodeCatalogRejectsBadKey(t *testing.T) {
	stubValidateProbe(t, func(ctx context.Context, method, rawURL string, headers map[string]string, body []byte) (int, []byte, error) {
		return http.StatusUnauthorized, nil, nil
	})

	out := validateOpencode(context.Background(), "opencode-go", opencodeTestCfg, nil, "bad")
	if out.valid || !strings.Contains(out.message, "Invalid API key") {
		t.Fatalf("outcome = %+v", out)
	}
}

// A catalogue that is not served on this lane falls back to chat, and the
// first candidate is the Go lane's served model, never the free id.
func TestValidateOpencodeFallsBackToLaneModel(t *testing.T) {
	var chatModels []string
	stubValidateProbe(t, func(ctx context.Context, method, rawURL string, headers map[string]string, body []byte) (int, []byte, error) {
		if method == http.MethodGet {
			return http.StatusNotFound, nil, nil
		}
		chatModels = append(chatModels, string(body))
		if strings.Contains(string(body), "mimo-v2.6-flash") {
			return http.StatusOK, nil, nil
		}
		return http.StatusBadRequest, []byte(`{"error":{"message":"Model deepseek-v4.1-flash-free isn't included in OpenCode Go."}}`), nil
	})

	out := validateOpencode(context.Background(), "opencode-go", opencodeTestCfg, nil, "tp-key")
	if !out.valid {
		t.Fatalf("outcome = %+v", out)
	}
	if len(chatModels) == 0 || !strings.Contains(chatModels[0], "mimo-v2.6-flash") {
		t.Fatalf("first chat candidate = %v, want mimo-v2.6-flash", chatModels)
	}
}

// A model-scoped 400 advances to the next candidate; a 401 stops the loop.
func TestValidateOpencodeFallbackStopsOnAuthFailure(t *testing.T) {
	chatCalls := 0
	stubValidateProbe(t, func(ctx context.Context, method, rawURL string, headers map[string]string, body []byte) (int, []byte, error) {
		if method == http.MethodGet {
			return http.StatusNotFound, nil, nil
		}
		chatCalls++
		return http.StatusUnauthorized, nil, nil
	})

	out := validateOpencode(context.Background(), "opencode-go", opencodeTestCfg, nil, "bad")
	if out.valid {
		t.Fatalf("outcome = %+v", out)
	}
	if chatCalls != 1 {
		t.Fatalf("chat calls = %d, want 1 (stop on auth failure)", chatCalls)
	}
}

func TestValidateOpencodeIdentityRefusalIsNotAKeyRejection(t *testing.T) {
	stubValidateProbe(t, func(ctx context.Context, method, rawURL string, headers map[string]string, body []byte) (int, []byte, error) {
		return http.StatusForbidden, []byte(`{"error":{"type":"FreeTierError","message":"Free models aren't available for free users from your current network."}}`), nil
	})

	out := validateOpencode(context.Background(), "opencode-go", opencodeTestCfg, nil, "tp-key")
	if out.valid {
		t.Fatalf("outcome = %+v, want invalid-but-not-a-key-rejection", out)
	}
	if !strings.Contains(out.message, "not rejected") {
		t.Fatalf("message = %q", out.message)
	}
}

func TestOpencodeProbeModelsAreLaneAware(t *testing.T) {
	goModels := opencodeProbeModels("opencode-go", nil)
	if len(goModels) == 0 || strings.Contains(goModels[0], "-free") {
		t.Fatalf("go models = %v", goModels)
	}
	freeModels := opencodeProbeModels("opencode", nil)
	if len(freeModels) == 0 || !strings.Contains(freeModels[0], "-free") {
		t.Fatalf("free models = %v", freeModels)
	}
}

func TestOpencodeCatalogURLsPreferTheTestLane(t *testing.T) {
	urls := opencodeCatalogURLs("opencode-go", opencodeTestCfg, nil)
	if len(urls) < 2 {
		t.Fatalf("urls = %v", urls)
	}
	if urls[0] != "https://opencode.ai/zen/v1/models" {
		t.Fatalf("first url = %q", urls[0])
	}
	if urls[1] != "https://opencode.ai/inference/go/openai/v1/models" {
		t.Fatalf("second url = %q", urls[1])
	}
}
