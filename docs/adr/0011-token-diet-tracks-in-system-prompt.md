# ADR 0011: Token Diet — Move Track List into the System Prompt

## Context

In multi-turn mixing sessions, every turn needs to map track names ("bass", "hats", "vocals") to 1-based track numbers. Originally, the model called `list_tracks` repeatedly on follow-up turns, and verbose tool descriptions were resent with every completion request. Each extra tool-calling round trip resends the full message history, multiplying prompt token usage and latency.

## Decision

Cache the track list on `Tools` after the first `list_tracks` call and append it to the end of the system prompt on subsequent turns, while keeping tool descriptions concise:

- `Tools.listTracks()` (`internal/agent/tools.go`) sanitizes track names with `asName` and saves a copy in `t.known`.
- `Orchestrator.prompt()` (`internal/agent/orchestrator.go`) appends `\n\nTracks as last read: <known>. Use these numbers; call list_tracks only if a name is missing or the project may have changed.` at the end of `systemPrompt`.
- Appending at the end preserves a byte-identical prefix for LLM endpoints that perform prefix prompt caching.
- `Orchestrator.remember()` stores only user/assistant prose exchanges (`maxRemembered = 4`), omitting raw tool-call JSON payloads from cross-turn history.

## Consequences

- Follow-up turns ("now pan the hats left", "a bit quieter") skip `list_tracks` and resolve track numbers immediately from the prompt.
- Live measurement across a four-turn session showed prompt tokens dropping from `14.1k` to `8.3k` and tool calls from `10` to `8`.
- Because `t.known` can become stale if the user renames or reorders tracks inside FL Studio mid-session, the prompt explicitly instructs the model to re-run `list_tracks` if a track name is missing or the project may have changed.

## Evidence

- `internal/agent/tools.go`: `known`, `listTracks`, `KnownTracks`.
- `internal/agent/orchestrator.go`: `prompt()`, `remember()`, `maxRemembered`, `Tokens`.
- `tl-tasks/background-resume.md`: "Token diet, measured live ... prompt tokens over a four-turn session 14.1k → 8.3k, tool calls 10 → 8, by moving the track list into the system prompt after the first read and trimming descriptions."
