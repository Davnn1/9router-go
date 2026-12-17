package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestFetchOpenKodoUsage(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer ok_live_test" {
			t.Errorf("authorization = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"plan":"go","email":"a@example.com",
			"period_end":"2027-01-01T00:00:00Z",
			"credits_included_micros":120000000,
			"credits_remaining_micros":90000000,
			"plan_used_pct":25,
			"window_5h_used_pct":12.5,
			"resets_5h_at":1797000000,
			"window_7d_used_pct":40,
			"resets_7d_at":"2026-12-20T00:00:00Z",
			"model_window":{"model":"glm-5.3","used":3,"limit":10}
		}`))
	}))
	defer ts.Close()
	prev := openKodoUsageURL
	openKodoUsageURL = ts.URL
	defer func() { openKodoUsageURL = prev }()

	res := fetchOpenKodoUsage(context.Background(), "ok_live_test")
	if res.plan != "OpenKodo · Go" {
		t.Fatalf("plan = %q", res.plan)
	}
	plan, ok := res.quotas["Plan"].(map[string]any)
	if !ok || plan["used"] != 25.0 || plan["remaining"] != 75.0 || plan["resetAt"] != "2027-01-01T00:00:00Z" {
		t.Fatalf("Plan row = %+v", res.quotas["Plan"])
	}
	five, ok := res.quotas["5h"].(map[string]any)
	if !ok || five["used"] != 12.5 || five["remaining"] != 87.5 {
		t.Fatalf("5h row = %+v", res.quotas["5h"])
	}
	if five["resetAt"] == "" || five["resetAt"] == nil {
		t.Fatalf("5h resetAt missing: %+v", five)
	}
	seven, ok := res.quotas["7d"].(map[string]any)
	if !ok || seven["used"] != 40.0 || seven["resetAt"] != "2026-12-20T00:00:00Z" {
		t.Fatalf("7d row = %+v", res.quotas["7d"])
	}
	reqRow, ok := res.quotas["Requests / 5h · glm-5.3"].(map[string]any)
	if !ok || reqRow["used"] != 3.0 || reqRow["total"] != 10.0 {
		t.Fatalf("request row = %+v", res.quotas["Requests / 5h · glm-5.3"])
	}
}

func TestFetchOpenKodoUsageRejectsBadKey(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer ts.Close()
	prev := openKodoUsageURL
	openKodoUsageURL = ts.URL
	defer func() { openKodoUsageURL = prev }()

	res := fetchOpenKodoUsage(context.Background(), "ok_live_bad")
	if len(res.quotas) != 0 || res.message == "" {
		t.Fatalf("result = %+v", res)
	}
}
