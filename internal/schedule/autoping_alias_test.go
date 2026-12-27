package schedule

import (
	"context"
	"os"
	"testing"

	"9router/proxy/internal/db"
	"9router/proxy/internal/dbtest"
	"9router/proxy/internal/handlers/chat"
)

func TestPingTargetProviderUsesStoredAlias(t *testing.T) {
	f, err := os.CreateTemp("", "test_autoping_alias_*.sqlite")
	if err != nil {
		t.Fatalf("temp: %v", err)
	}
	f.Close()
	d, err := db.OpenDatabase(f.Name())
	if err != nil {
		os.Remove(f.Name())
		t.Fatalf("open: %v", err)
	}
	defer func() { d.Close(); os.Remove(f.Name()) }()
	if err := dbtest.CreateTables(d); err != nil {
		t.Fatal(err)
	}
	repo := db.NewRepo(d)
	if err := repo.CreateProviderConnectionFull(context.Background(), "okdo-1", "okdo", "apikey", "OK", nil, `{"apiKey":"ok"}`); err != nil {
		t.Fatalf("seed: %v", err)
	}
	h := chat.NewChatHandler(repo)
	got, err := pingTargetProvider(h, "openkodo", "okdo-1")
	if err != nil || got != "okdo" {
		t.Fatalf("pingTargetProvider alias = %q, %v; want okdo", got, err)
	}
	if _, err := pingTargetProvider(h, "kimi", "okdo-1"); err == nil {
		t.Fatal("mismatched provider must be rejected")
	}
}
