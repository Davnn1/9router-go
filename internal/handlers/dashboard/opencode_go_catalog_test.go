package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"9router/proxy/internal/handlers/chat"
	"9router/proxy/internal/providers"
)

func resetOpenCodeGoFeedState(t *testing.T) {
	t.Helper()
	t.Cleanup(func() {
		providers.ClearDynamicModelFormats("opencode-go")
		providers.ClearDynamicModelMeta("opencode-go")
	})
}

const openCodeGoCatalogFixture = `{"object":"list","data":[
	{"id":"glm-5.3-fast","object":"model","name":"GLM-5.3 Fast","type":"chat",
	 "api":{"chat-completions":{}},"recommended_api":"chat-completions",
	 "modalities":{"input":["text"],"output":["text"]},
	 "capabilities":{"tools":{"supported":true},"reasoning":{"supported":true,"effort":["low","high","max"]}},
	 "limit":{"context":1000000,"output":131072}},
	{"id":"kimi-k3.1-pro-fast","object":"model","name":"Kimi K3.1 Pro Fast","type":"chat",
	 "modalities":{"input":["text","image/png","video/mp4"],"output":["text"]},
	 "capabilities":{"tools":{"supported":true},"reasoning":{"supported":true,"effort":["low","high","max"]}},
	 "limit":{"context":1048576,"output":131072}},
	{"id":"text-embedding-3-small","object":"model","name":"text-embedding-3-small","type":"embedding",
	 "modalities":{"input":["text"],"output":["embedding"]},
	 "capabilities":{"tools":{"supported":false},"reasoning":{"supported":false}},
	 "limit":{"context":8192,"output":0}}
]}`

func TestHandleGetConnectionModels_OpenCodeGoLiveCatalog(t *testing.T) {
	resetOpenCodeGoFeedState(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()

	connID := "conn-ocg-live"
	if err := repo.CreateProviderConnectionFull(context.Background(), connID, "opencode-go", "apikey", "Go", nil,
		`{"apiKey":"sk-ocg-test"}`); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	calls := withProbeStub(t, func(_ int, p capturedProbe) (int, []byte, error) {
		if p.url != openCodeGoModelsURL {
			t.Errorf("probe url = %q, want %q", p.url, openCodeGoModelsURL)
		}
		if got := p.headers.Get("Authorization"); got != "Bearer sk-ocg-test" {
			t.Errorf("Authorization = %q, want Go bearer", got)
		}
		if got := p.headers.Get("x-opencode-client"); got != "cli" {
			t.Errorf("x-opencode-client = %q, want cli", got)
		}
		if got := p.headers.Get("x-api-key"); got != "sk-ocg-test" {
			t.Errorf("x-api-key = %q, want the connection key", got)
		}
		return http.StatusOK, []byte(openCodeGoCatalogFixture), nil
	})

	models := fetchLiveCatalog(t, repo, connID)
	if len(*calls) != 1 {
		t.Fatalf("expected 1 probe, got %d", len(*calls))
	}
	for _, m := range models {
		if m.ID == "text-embedding-3-small" {
			t.Fatalf("non-chat embedding row must not be published: %+v", m)
		}
	}
	fast := liveCatalogByID(t, models, "glm-5.3-fast")
	if fast.Name != "GLM-5.3 Fast" {
		t.Errorf("name = %q, want GLM-5.3 Fast", fast.Name)
	}
	if fast.ContextLength == nil || *fast.ContextLength != 1000000 {
		t.Errorf("contextLength = %v, want 1000000", fast.ContextLength)
	}
	if fast.IsReasoning == nil || !*fast.IsReasoning {
		t.Errorf("isReasoning = %v, want true", fast.IsReasoning)
	}
	if len(fast.ThinkingLevels) != 3 {
		t.Errorf("thinking_levels = %v, want low/high/max", fast.ThinkingLevels)
	}
	kimi := liveCatalogByID(t, models, "kimi-k3.1-pro-fast")
	if kimi.IsVL == nil || !*kimi.IsVL {
		t.Errorf("kimi isVL = %v, want true", kimi.IsVL)
	}
}

func TestHandleGetConnectionModels_OpenCodeGoSyncAddsNewModels(t *testing.T) {
	resetOpenCodeGoFeedState(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()

	connID := "conn-ocg-sync"
	if err := repo.CreateProviderConnectionFull(context.Background(), connID, "opencode-go", "apikey", "Go", nil,
		`{"apiKey":"sk-ocg-test"}`); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	withProbeStub(t, func(_ int, _ capturedProbe) (int, []byte, error) {
		return http.StatusOK, []byte(openCodeGoCatalogFixture), nil
	})

	req := httptest.NewRequest(http.MethodPost, "/api/models/sync?provider=opencode-go", nil)
	rec := httptest.NewRecorder()
	NewDashboardHandler(repo).HandleSyncProviderModels(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("sync status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"added":2`) || !strings.Contains(rec.Body.String(), `"skipped":0`) {
		t.Errorf("unexpected sync result: %s", rec.Body.String())
	}
	kv, err := repo.GetKVScope("customModels")
	if err != nil {
		t.Fatalf("GetKVScope: %v", err)
	}
	raw, ok := kv[customModelKey("opencode-go", "glm-5.3-fast", "llm")]
	if !ok {
		t.Fatalf("new Go model was not stored as a custom model: %v", kv)
	}
	if !strings.Contains(raw, `"contextWindow":1000000`) || !strings.Contains(raw, `"reasoning":true`) {
		t.Errorf("discovered Go model lost its live metadata: %s", raw)
	}
	if _, ok := kv[customModelKey("opencode-go", "text-embedding-3-small", "llm")]; ok {
		t.Errorf("embedding row must not be imported as an llm custom model")
	}
	if raw, err := repo.GetKV("providerModelMeta", "opencode-go"); err != nil || raw == "" {
		t.Errorf("feed caps metadata was not persisted: %q err=%v", raw, err)
	}
	if raw, err := repo.GetKV("providerModelFormats", "opencode-go"); err != nil || raw == "" {
		t.Errorf("feed lane formats were not persisted: %q err=%v", raw, err)
	}
}

func TestHandleGetConnectionModels_OpenCodeGoUpstreamError(t *testing.T) {
	resetOpenCodeGoFeedState(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()

	connID := "conn-ocg-fail"
	if err := repo.CreateProviderConnectionFull(context.Background(), connID, "opencode-go", "apikey", "Go", nil,
		`{"apiKey":"sk-ocg-test"}`); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	withProbeStub(t, func(_ int, _ capturedProbe) (int, []byte, error) {
		return http.StatusUnauthorized, []byte(`{"error":"invalid key"}`), nil
	})
	router := setupTestRouter(repo)
	req := httptest.NewRequest(http.MethodGet, "/api/providers/"+connID+"/models", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502: %s", rec.Code, rec.Body.String())
	}
}

func TestOpenCodeGoFeedDeclarationsDriveCapsAndRoutes(t *testing.T) {
	resetOpenCodeGoFeedState(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	connID := "conn-ocg-meta"
	if err := repo.CreateProviderConnectionFull(context.Background(), connID, "opencode-go", "apikey", "Go", nil,
		`{"apiKey":"sk-ocg-test"}`); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	withProbeStub(t, func(_ int, _ capturedProbe) (int, []byte, error) {
		return http.StatusOK, []byte(`{"data":[
			{"id":"minimax-m3.1-flash","name":"MiniMax M3.1 Flash","type":"chat",
			 "recommended_api":"chat-completions","api":{"chat-completions":{}},
			 "modalities":{"input":["text","image/png"]},
			 "capabilities":{"tools":{"supported":true},"reasoning":{"supported":true,"effort":["low","medium","high","xhigh","max"]}},
			 "limit":{"context":1000000,"output":524288}},
			{"id":"qwen4-max","name":"Qwen4 Max","type":"chat",
			 "recommended_api":"messages","api":{"messages":{}},
			 "modalities":{"input":["text","image/png"]},
			 "capabilities":{"tools":{"supported":true},"reasoning":{"supported":true,"toggle":true,"effort":["low","high","xhigh"]}},
			 "limit":{"context":1000000,"output":262144}},
			{"id":"longcat-2.5-test","name":"LongCat Test","type":"chat",
			 "recommended_api":"chat-completions","api":{"chat-completions":{}},
			 "modalities":{"input":["text"]},
			 "capabilities":{"tools":{"supported":true},"reasoning":{"supported":true,"toggle":true}},
			 "limit":{"context":1000000,"output":262144}}
		]}`), nil
	})
	models := fetchLiveCatalog(t, repo, connID)
	m3 := liveCatalogByID(t, models, "minimax-m3.1-flash")
	if len(m3.ThinkingLevels) != 5 || m3.ThinkingLevels[0] != "low" || m3.ThinkingLevels[4] != "max" {
		t.Errorf("minimax-m3.1-flash levels = %v, want feed low..max", m3.ThinkingLevels)
	}
	caps := providers.GetCapabilitiesForModel("opencode-go", "minimax-m3.1-flash")
	if caps.ThinkingFormat != "openai" {
		t.Errorf("minimax-m3.1-flash ThinkingFormat = %q, want openai (feed wire), not minimax pattern", caps.ThinkingFormat)
	}
	if caps.CanDisableThinking() {
		t.Errorf("minimax-m3.1-flash must not advertise a thinking-off option")
	}

	qwenFormats, ok := providers.GetModelFormats("opencode-go", "qwen4-max")
	if !ok || qwenFormats.TargetFormat != providers.FormatClaude || len(qwenFormats.SupportedFormats) != 1 {
		t.Fatalf("qwen4-max formats = %+v/%v, want messages-only claude", qwenFormats, ok)
	}
	qwenCaps := providers.GetCapabilitiesForModel("opencode-go", "qwen4-max")
	if qwenCaps.ThinkingFormat != "claude-adaptive" {
		t.Errorf("qwen4-max ThinkingFormat = %q, want claude-adaptive", qwenCaps.ThinkingFormat)
	}
	levels := providers.GetThinkingLevels("opencode-go", "qwen4-max")
	if len(levels) != 4 || levels[0] != "none" || levels[1] != "low" {
		t.Errorf("qwen4-max levels = %v, want none/low/high/xhigh", levels)
	}

	// A reasoning model whose feed states no effort list must keep a real
	// level set (format default), not an empty non-nil list that silently
	// drops every client reasoning_effort.
	noEffort := providers.GetThinkingLevels("opencode-go", "longcat-2.5-test")
	if noEffort == nil || len(noEffort) == 0 {
		t.Fatalf("longcat-2.5-test levels = %#v, want non-nil non-empty default", noEffort)
	}
	if !providers.GetCapabilitiesForModel("opencode-go", "longcat-2.5-test").CanDisableThinking() {
		t.Errorf("longcat-2.5-test toggle:true must allow thinking off")
	}

	// A static id's curated multi-lane contract must not be clobbered by the
	// feed's narrower api list (deepseek-v4.1-flash still serves responses).
	deepseek, ok := providers.GetModelFormats("opencode-go", "deepseek-v4.1-flash")
	if !ok || deepseek.TargetFormat != providers.FormatOpenAI ||
		!deepseek.SupportsFormat(providers.FormatOpenAIResponses) {
		t.Errorf("deepseek-v4.1-flash formats after sync = %+v/%v, want curated multi-lane intact", deepseek, ok)
	}
}

func TestOpenCodeGoSyncSkipsGenericLiveCatalogFastPath(t *testing.T) {
	resetOpenCodeGoFeedState(t)
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	connID := "conn-ocg-fastpath"
	if err := repo.CreateProviderConnectionFull(context.Background(), connID, "opencode-go", "apikey", "Go", nil,
		`{"apiKey":"sk-ocg-test"}`); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	// A generic models-feed refresh would cache rows without the fork's
	// capabilities/persistence and with non-chat rows still typed llm.
	if err := repo.SetKV("liveCatalogs", connID,
		`{"syncedAt":"2026-12-26T00:00:00Z","provider":"opencode-go","models":[{"id":"generic-only","contextLength":1}]}`); err != nil {
		t.Fatalf("seed liveCatalogs: %v", err)
	}
	withProbeStub(t, func(_ int, p capturedProbe) (int, []byte, error) {
		if p.url != openCodeGoModelsURL {
			t.Errorf("probe url = %q, want %q", p.url, openCodeGoModelsURL)
		}
		return http.StatusOK, []byte(openCodeGoCatalogFixture), nil
	})
	h := &DashboardHandler{Repo: repo, ChatH: chat.NewChatHandler(repo)}
	conn, err := repo.GetProviderConnectionByID(connID)
	if err != nil || conn == nil {
		t.Fatalf("load connection: %v", err)
	}
	req := httptest.NewRequest(http.MethodPost, "/api/models/sync?provider=opencode-go", nil)
	live, entries, err, listable := h.refreshedOrFetchedLiveIDs(req, conn)
	if err != nil || !listable {
		t.Fatalf("refreshedOrFetchedLiveIDs err=%v listable=%v", err, listable)
	}
	if len(live) == 0 {
		t.Fatal("expected live models from the fork OpenCode Go branch")
	}
	found := false
	for _, e := range entries {
		if e.ID == "glm-5.3-fast" {
			found = true
			if e.ContextWindow != 1000000 || !e.Reasoning {
				t.Errorf("glm-5.3-fast entry lost feed metadata: %+v", e)
			}
		}
		if e.ID == "text-embedding-3-small" || e.ID == "generic-only" {
			t.Errorf("non-chat/fast-path row leaked: %+v", e)
		}
	}
	if !found {
		t.Errorf("entries missing glm-5.3-fast: %+v", entries)
	}
}
