// Package schedule holds the anchored ping schedule and the auto-ping
// scheduler that fires it.
//
// This file is the production wiring: it turns the settings blob into the
// scheduler's ConfigSource and the scheduler's PingFunc into a real request
// against one provider connection.
//
// Upstream (src/shared/services/quotaAutoPing.js) sends a tiny chat request
// to the account whose window is about to reset — "hi", one token — so the
// 5h window starts on time instead of at the first real request. Go reaches
// the same upstream through the chat lane, so the ping is a normal chat
// request pinned to one connection.
package schedule

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"9router/proxy/internal/handlers/chat"
	"9router/proxy/internal/log"
)

// Ping models and text, ported from upstream QUOTA_AUTOPING_CONFIG
// (src/shared/constants/config.js:66-93).
//
// claude: "claude-haiku-4-5-20251001", one token.
// codex:  "gpt-6-luna" — the cheapest Codex model the ChatGPT accounts can
//
//	actually call; gpt-5.6-terra is rejected as model_not_in_accessible_catalog.
const (
	ClaudePingModel = "claude-haiku-4-5-20251001"
	CodexPingModel  = "gpt-6-luna"
	// CommandCodeGoatPingModel is the cheapest model the Command Code Provider
	// API serves on its OpenAI lane. The ping only needs one token; a model on
	// /chat/completions keeps the request on the lane the plain body below is
	// shaped for, so no Claude-format conversion is needed.
	CommandCodeGoatPingModel = "deepseek/deepseek-v4.1-flash"
	// Fork additions: request-anchored 5h windows on the other connected
	// providers. Each model is the cheapest paid model that counts toward the
	// provider's own 5h window (no keyless `-free` gates).
	OpenCodeGoPingModel  = "deepseek-v4.1-flash"
	KimiPingModel        = "kimi-for-coding"
	AntigravityPingModel = "gemini-3.8-flash"
	OpenKodoPingModel    = "deepseek-v4.1-flash-economy"

	// PingText is the prompt every ping sends. Upstream sends "hi" for both
	// providers, and the Codex instructions line ("Reply with OK.") rides along
	// as the Responses `instructions` field.
	PingText = "hi"

	// CodexInstructions is the Responses `instructions` value for a Codex ping.
	// Upstream sends it (quotaAutoPing.js) so the model answers "OK" rather
	// than treating the bare prompt as an open question.
	CodexInstructions = "Reply with OK."

	// PingMaxTokens caps the answer. Upstream sends max_tokens: 1 for Claude;
	// the Codex backend rejects a max_output_tokens it did not ask for, so
	// the codex executor strips it (internal/proxy/executor/providers.go).
	PingMaxTokens = 1
)

// CodexPingBody builds the chat-completions body a Codex ping sends.
//
// The two Codex-only fields are the ones that make a ping cheap rather than
// an ordinary turn:
//
//   - `reasoning: {effort:"none"}` suppresses reasoning tokens. Without it the
//     model runs its default effort, and max_tokens is stripped before the
//     request leaves (codex_token_params.go), so the ping's output is
//     unbounded as well as expensive. gpt-6-luna at default effort can cost
//     10-50x what a one-token ping should.
//   - `instructions` is carried through by buildResponsesBody
//     (internal/proxy/executor/transform.go) into the Responses `instructions`
//     field; a system message would do the same, but the upstream reference
//     sends the field directly.
//
// `stream: true` is deliberate. Codex only starts the 5h window once the
// streaming response completes (upstream quotaAutoPing.js), and the chat lane
// drains the body, so the window starts on the ping that caused it rather than
// as a side effect of the transform's own `stream:true`.
func CodexPingBody(model string) ([]byte, error) {
	return json.Marshal(map[string]any{
		"model":        model,
		"instructions": CodexInstructions,
		"max_tokens":   PingMaxTokens,
		"stream":       true,
		"reasoning": map[string]any{
			"effort":  "none",
			"summary": "auto",
		},
		"messages": []map[string]any{
			{"role": "user", "content": PingText},
		},
	})
}

// buildPingBody picks the body shape for a provider. Claude takes the plain
// one-token request; Codex needs the cheap-reasoning fields.
func buildPingBody(provider, model string) ([]byte, error) {
	if provider == "codex" {
		return CodexPingBody(model)
	}
	payload := map[string]any{
		"model":      model,
		"max_tokens": PingMaxTokens,
		"stream":     false,
		"messages": []map[string]any{
			{"role": "user", "content": PingText},
		},
	}
	// Providers whose 5h window is request-anchored still reason by default;
	// pin the ping to the lowest effort each selected model accepts so the
	// window starts without spending reasoning tokens.
	if effort := minimalPingEffort(provider, model); effort != "" {
		payload["reasoning_effort"] = effort
	}
	return json.Marshal(payload)
}

// minimalPingEffort returns the lowest effort the ping model accepts. Each
// value is the floor published by that provider's feed: OpenCode Go's
// OpenCode Go's deepseek-v4.1-flash, Kimi and Antigravity always reason and
// start at "low"; OpenKodo's economy flash can disable thinking with "none".
func minimalPingEffort(provider, _ string) string {
	switch ResolveAutoPingProvider(provider) {
	case "opencode-go":
		return "low"
	case "kimi":
		return "low"
	case "antigravity":
		return "low"
	case "openkodo":
		return "none"
	default:
		return ""
	}
}

// ResolveAutoPingProvider maps auto-ping provider aliases to their canonical id.
func ResolveAutoPingProvider(provider string) string {
	switch provider {
	case "ocg":
		return "opencode-go"
	case "kimi-coding":
		return "kimi"
	case "ag":
		return "antigravity"
	case "okdo":
		return "openkodo"
	default:
		return provider
	}
}

// PingModel returns the lightweight model one provider's ping uses.
func PingModel(provider string) string {
	switch ResolveAutoPingProvider(provider) {
	case "codex":
		return CodexPingModel
	case "commandcode-goat":
		return CommandCodeGoatPingModel
	case "opencode-go":
		return OpenCodeGoPingModel
	case "kimi":
		return KimiPingModel
	case "antigravity":
		return AntigravityPingModel
	case "openkodo":
		return OpenKodoPingModel
	default:
		return ClaudePingModel
	}
}

// PingTimeout bounds one ping. A provider that never answers must not hold
// the scheduler's tick open — the tick is shared by every connection, so one
// hung account would delay every other account's ping.
const PingTimeout = 30 * time.Second

// PingConnection sends one ping to a provider connection.
//
// The request travels the ordinary chat lane with the connection pinned, so
// it uses the same credential resolution, OAuth refresh, proxy-pool binding
// and executor the real traffic uses. It is marked as a probe so the usage
// ledger does not record it as a turn an operator sent — upstream makes the
// same distinction (a ping is not operator traffic).
//
// ponytail: the ping asks for one token and the provider's own lightest
// model, exactly as upstream does. It does NOT reproduce upstream's
// post-ping bookkeeping (lastPingedSlotKey / lastPingAt persisted on the
// connection row) — the scheduler's own slot dedupe covers the "fire once
// per slot" contract, so a ping that failed upstream is not retried for the
// rest of the grace window. Upstream instead persists the slot key on the
// connection and re-reads it, which survives a restart. Add the persisted
// slot key when a restart-during-grace-window ping must not repeat.
func PingConnection(ctx context.Context, chatH *chat.ChatHandler, provider, connectionID string) error {
	if chatH == nil {
		return fmt.Errorf("no chat handler")
	}
	if connectionID == "" {
		return fmt.Errorf("no connection id")
	}

	ctx, cancel := context.WithTimeout(ctx, PingTimeout)
	defer cancel()

	model := PingModel(provider)
	body, err := buildPingBody(provider, model)
	if err != nil {
		return fmt.Errorf("build ping body: %w", err)
	}
	target, err := pingTargetProvider(chatH, provider, connectionID)
	if err != nil {
		return err
	}
	return chatH.PingConnection(ctx, target, model, connectionID, body)
}

// pingTargetProvider returns the provider id stored on the connection row.
// Alias-stored rows (okdo/ocg/ag/kimi-coding) resolve to the same canonical
// auto-ping provider, but the chat lane's connection check compares the row's
// exact provider id, so the ping must pass that stored spelling.
func pingTargetProvider(chatH *chat.ChatHandler, provider, connectionID string) (string, error) {
	if chatH == nil || chatH.Repo == nil {
		return provider, nil
	}
	conn, err := chatH.Repo.GetProviderConnectionByID(connectionID)
	if err != nil {
		return "", err
	}
	if conn == nil {
		return provider, nil
	}
	if ResolveAutoPingProvider(conn.Provider) != ResolveAutoPingProvider(provider) {
		return "", fmt.Errorf("connection %s belongs to provider %s, not %s", connectionID, conn.Provider, provider)
	}
	return conn.Provider, nil
}

// SettingsReader reads the settings blob as the dashboard stores it.
//
// The raw blob is read rather than the typed SettingsData because the
// auto-ping halves are not typed fields: they are two nested maps under one
// key, and a typed struct would have to model a shape the rest of the
// settings do not use.
type SettingsReader func() (map[string]any, error)

// ConfigSourceFromSettings reads one provider's auto-ping configuration out of
// the settings blob.
//
// The settings are read on EVERY tick rather than cached, so a schedule saved
// in the dashboard takes effect on the next tick without a restart — the same
// property upstream has (quotaAutoPing.js:290 reads settings each tick).
//
// A missing or malformed settings blob yields an empty configuration, which
// makes the scheduler do nothing. That is the right failure direction: an
// unreadable settings row must not make the scheduler ping accounts whose
// schedule the operator removed.
func ConfigSourceFromSettings(read SettingsReader) ConfigSource {
	return func(provider string) Config {
		empty := Config{Connections: map[string]bool{}, Schedules: map[string]*Schedule{}}
		if read == nil {
			return empty
		}
		raw, err := read()
		if err != nil || raw == nil {
			return empty
		}
		return ParseConfig(raw[SettingsKey(provider)])
	}
}

// PingFuncFromChat builds the scheduler's PingFunc from the chat handler.
func PingFuncFromChat(chatH *chat.ChatHandler) PingFunc {
	return func(ctx context.Context, provider, connectionID string) error {
		err := PingConnection(ctx, chatH, provider, connectionID)
		if err != nil {
			LogPingFailure(provider, connectionID, err)
		}
		return err
	}
}

// LogPingFailure reports a failed ping. The scheduler returns the error to
// its caller; this is the line an operator sees in the log.
func LogPingFailure(provider, connectionID string, err error) {
	log.Warn("autoping", "ping failed", "provider", provider, "conn", connectionID, "error", err)
}
