package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestFetchXiaomiTokenPlanUsage(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/sgp/v1/platform/token_plan" {
			t.Errorf("path = %q", r.URL.Path)
		}
		if got := r.Header.Get("Authorization"); got != "Bearer tp-test" {
			t.Errorf("authorization = %q", got)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"plan_code":"lite","period":{"start_at":"2026-11-04 00:00:00","end_at":"2027-09-04 23:59:59"},"quota":{"total_credits":1000,"used_credits":250,"remaining_credits":750}}}`))
	}))
	defer ts.Close()
	prev := xiaomiTokenPlanBaseURL
	xiaomiTokenPlanBaseURL = ts.URL + "/%s/v1"
	defer func() { xiaomiTokenPlanBaseURL = prev }()

	res := fetchXiaomiTokenPlanUsage(context.Background(), "tp-test", map[string]any{"region": "sgp"})
	row, ok := res.quotas["Monthly (Lite)"].(map[string]any)
	if !ok {
		t.Fatalf("quotas = %+v", res.quotas)
	}
	if row["used"] != 250.0 || row["total"] != 1000.0 {
		t.Fatalf("row = %+v", row)
	}
	// remaining is a percentage in the dashboard contract; the credit count
	// travels in remainingCredits.
	if row["remaining"] != 75.0 || row["remainingPercentage"] != 75.0 {
		t.Fatalf("percentage = %v / %v", row["remaining"], row["remainingPercentage"])
	}
	if row["remainingCredits"] != 750.0 {
		t.Fatalf("remainingCredits = %v", row["remainingCredits"])
	}
	if row["resetAt"] != "2027-09-04T23:59:59Z" {
		t.Fatalf("resetAt = %v", row["resetAt"])
	}
}

func TestFetchXiaomiTokenPlanUsageAuthFailure(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer ts.Close()
	prev := xiaomiTokenPlanBaseURL
	xiaomiTokenPlanBaseURL = ts.URL + "/%s/v1"
	defer func() { xiaomiTokenPlanBaseURL = prev }()

	res := fetchXiaomiTokenPlanUsage(context.Background(), "tp-test", nil)
	if !strings.Contains(res.message, "rejected") {
		t.Fatalf("message = %q", res.message)
	}
}

func TestFetchXiaomiTokenPlanUsageNeedsKey(t *testing.T) {
	res := fetchXiaomiTokenPlanUsage(context.Background(), "", nil)
	if !strings.Contains(res.message, "not available") {
		t.Fatalf("message = %q", res.message)
	}
}

func TestXiaomiPeriodEnd(t *testing.T) {
	if got := xiaomiPeriodEnd("2027-09-04 23:59:59"); got != "2027-09-04T23:59:59Z" {
		t.Fatalf("got %q", got)
	}
	if got := xiaomiPeriodEnd("garbage"); got != "" {
		t.Fatalf("got %q", got)
	}
}
