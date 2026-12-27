### feat(quota): extend auto-ping to request-anchored window providers

Adds OpenCode Go, Kimi, Antigravity/Gemini, and OpenKodo to the quota auto-ping
scheduler and the Quota Tracker controls. Each uses its cheapest paid model for
the ping and pins reasoning to the lowest published effort (`none`/`minimal`/
`low`) so starting a rolling 5h window does not spend reasoning tokens.

- `schedule.Providers` / `reactiveProviders` now include `opencode-go`, `kimi`,
  `antigravity`, and `openkodo`; `PingModel`/`buildPingBody` select the cheap
  model and minimal effort per provider.
- Reactive ticks reuse the dashboard usage fetchers for OpenCode Go, Kimi,
  Antigravity, and OpenKodo; `reactiveCredentials` accepts the API-key lanes
  for OpenCode Go/OpenKodo and keeps OAuth refresh for the others.
- Quota Tracker renders the auto-ping toggle and schedule button for the new
  providers and persists settings under `<provider>AutoPing`.
