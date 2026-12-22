package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9router/proxy/internal/providers"
)

func TestHandleGetConnectionModels_KimiLiveCatalog(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)

	connID := "conn-kimi-oauth"
	if err := repo.CreateProviderConnectionFull(context.Background(), connID, "kimi", "oauth", "Kimi Coding", nil,
		`{"accessToken":"tok-kimi","providerSpecificData":{"deviceId":"dev-123"}}`); err != nil {
		t.Fatalf("seed connection: %v", err)
	}

	calls := withProbeStub(t, func(_ int, p capturedProbe) (int, []byte, error) {
		if p.url != kimiModelsURL {
			t.Errorf("probe url = %q, want %q", p.url, kimiModelsURL)
		}
		if got := p.headers.Get("Authorization"); got != "Bearer tok-kimi" {
			t.Errorf("Authorization = %q, want OAuth bearer", got)
		}
		if got := p.headers.Get("X-Msh-Device-Id"); got != "dev-123" {
			t.Errorf("X-Msh-Device-Id = %q, want dev-123", got)
		}
		return http.StatusOK, []byte(`{"data":[
			{"id":"kimi-k3.2","name":"Kimi K3.2"},
			{"id":"kimi-k3","name":"Kimi K3"}
		]}`), nil
	})

	req := httptest.NewRequest(http.MethodGet, "/api/providers/"+connID+"/models", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if len(*calls) != 1 {
		t.Fatalf("expected 1 probe, got %d", len(*calls))
	}

	models := fetchLiveCatalog(t, repo, connID)
	live := liveCatalogByID(t, models, "kimi-k3.2")
	if live.Name != "Kimi K3.2" {
		t.Errorf("name = %q, want Kimi K3.2", live.Name)
	}
}

func TestHandleGetConnectionModels_KimiAPIKeyTakesPrecedence(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()

	connID := "conn-kimi-dual"
	if err := repo.CreateProviderConnectionFull(context.Background(), connID, "kimi", "oauth", "Kimi Coding", nil,
		`{"accessToken":"tok-old","apiKey":"key-kimi","providerSpecificData":{"baseUrl":"https://api.kimi.ai/coding/v1"}}`); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	withProbeStub(t, func(_ int, p capturedProbe) (int, []byte, error) {
		if p.url != "https://api.kimi.ai/coding/v1/models" {
			t.Errorf("probe url = %q, want the connection's Kimi host", p.url)
		}
		if got := p.headers.Get("x-api-key"); got != "key-kimi" {
			t.Errorf("x-api-key = %q, want the API key", got)
		}
		if got := p.headers.Get("Authorization"); got != "" {
			t.Errorf("Authorization = %q, want empty when API key wins", got)
		}
		return http.StatusOK, []byte(`{"models":[{
			"model":"k3.2-flash",
			"display_name":"K3.2 Flash",
			"context_length":1048576,
			"supports_image_in":true,
			"supports_reasoning":true,
			"reasoning":{"effort":{"valid":["low","high","max"]}}
		}]}`), nil
	})

	models := fetchLiveCatalog(t, repo, connID)
	got := liveCatalogByID(t, models, "k3.2-flash")
	if got.Name != "K3.2 Flash" {
		t.Errorf("display_name fallback name = %q, want K3.2 Flash", got.Name)
	}
	if got.ContextLength == nil || *got.ContextLength != 1048576 {
		t.Errorf("contextLength = %v, want upstream 1048576", got.ContextLength)
	}
	if got.IsReasoning == nil || !*got.IsReasoning {
		t.Errorf("isReasoning = %v, want true", got.IsReasoning)
	}
	if len(got.ThinkingLevels) != 3 {
		t.Errorf("thinking_levels = %v, want low/high/max", got.ThinkingLevels)
	}
}

func TestHandleGetConnectionModels_KimiUpstreamError(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)

	connID := "conn-kimi-fail"
	if err := repo.CreateProviderConnectionFull(context.Background(), connID, "kimi", "oauth", "Kimi Coding", nil,
		`{"accessToken":"tok-kimi"}`); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	withProbeStub(t, func(_ int, _ capturedProbe) (int, []byte, error) {
		return http.StatusUnauthorized, []byte(`{"error":"expired"}`), nil
	})

	req := httptest.NewRequest(http.MethodGet, "/api/providers/"+connID+"/models", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502: %s", rec.Code, rec.Body.String())
	}
}

func TestHandleGetConnectionModels_KimiSyncAddsNewModel(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()

	connID := "conn-kimi-sync"
	if err := repo.CreateProviderConnectionFull(context.Background(), connID, "kimi", "oauth", "Kimi Coding", nil,
		`{"accessToken":"tok-kimi"}`); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	withProbeStub(t, func(_ int, _ capturedProbe) (int, []byte, error) {
		return http.StatusOK, []byte(`{"data":[
			{"id":"k3.2-flash","display_name":"K3.2 Flash","context_length":1048576,"supports_reasoning":true,"supports_image_in":true},
			{"id":"kimi-k3","name":"Kimi K3"}
		]}`), nil
	})

	req := httptest.NewRequest(http.MethodPost, "/api/models/sync?provider=kimi", nil)
	rec := httptest.NewRecorder()
	NewDashboardHandler(repo).HandleSyncProviderModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	kv, err := repo.GetKVScope("customModels")
	if err != nil {
		t.Fatalf("GetKVScope: %v", err)
	}
	raw, ok := kv[customModelKey("kimi", "k3.2-flash", "llm")]
	if !ok {
		t.Fatalf("new Kimi model was not stored as a custom model: %v", kv)
	}
	if !strings.Contains(raw, `"contextWindow":1048576`) || !strings.Contains(raw, `"reasoning":true`) {
		t.Errorf("discovered Kimi model lost its live metadata: %s", raw)
	}
}

func TestKimiFeedDeclarationsDriveDynamicMeta(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	t.Cleanup(func() { providers.ClearDynamicModelMeta("kimi") })
	connID := "conn-kimi-dyn"
	if err := repo.CreateProviderConnectionFull(context.Background(), connID, "kimi", "oauth", "Kimi Coding", nil,
		`{"accessToken":"tok-kimi"}`); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	withProbeStub(t, func(_ int, _ capturedProbe) (int, []byte, error) {
		return http.StatusOK, []byte(`{"data":[{
			"id":"k3.99-preview","display_name":"K3.99 Preview",
			"context_length":1048576,"supports_image_in":true,"supports_video_in":true,
			"supports_reasoning":true,
			"reasoning":{"type":"only","effort":{"valid":["low","high","max"]}}
		}]}`), nil
	})
	_ = fetchLiveCatalog(t, repo, connID)
	caps := providers.GetCapabilitiesForModel("kimi", "k3.99-preview")
	if caps.ThinkingFormat != "kimi" || !caps.Reasoning || !caps.Vision || !caps.VideoInput || caps.ContextWindow != 1048576 || caps.MaxOutput == 0 {
		t.Errorf("dynamic Kimi caps = %+v", caps)
	}
	if caps.CanDisableThinking() {
		t.Errorf("Kimi always-on model must not advertise thinking-off")
	}
	levels := providers.GetThinkingLevels("kimi", "k3.99-preview")
	if len(levels) != 3 || levels[0] != "low" || levels[2] != "max" {
		t.Errorf("levels = %v, want low/high/max", levels)
	}
}
