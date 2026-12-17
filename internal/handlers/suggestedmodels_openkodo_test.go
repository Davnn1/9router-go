package handlers

import "testing"

func TestFilterOpenKodoKeepsChatModelsOnly(t *testing.T) {
	models := []map[string]any{
		{"id": "deepseek-v4.1-flash-1017", "name": "DeepSeek V4.1 Flash 1017", "context_length": 1000000.0, "max_output_tokens": 65536.0},
		{"id": "kling-3.0", "name": "Kling 3.0", "context_length": 1000000.0, "max_output_tokens": nil},
	}
	got := filterOpenKodo(models)
	if len(got) != 1 || got[0].ID != "deepseek-v4.1-flash-1017" {
		t.Fatalf("got %+v", got)
	}
	if got[0].ContextLength == nil || *got[0].ContextLength != 1000000 {
		t.Fatalf("context = %+v", got[0].ContextLength)
	}
}
