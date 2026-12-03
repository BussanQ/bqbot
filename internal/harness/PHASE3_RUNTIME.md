# Phase 3 runtime

The harness schedules private threads, shared channels and asynchronous handoffs.
The desktop UI accesses them through the authenticated HTTP/SSE service.

## Scheduling and lifecycle

Each bot admits four independent tasks across its private chat, rooms and delegations. Additional work waits for a slot. A room sequences peer reviews for the same request while other requests can run. Concurrent private turns replay the transcript and use separate native sessions. A later sequential turn rebuilds from all completed replies. Provider session expiry also triggers replay. Recent history and relevant archive excerpts are bounded. Original messages stay available through the chat history tool.

MCP `ask_bot` dispatches asynchronously and returns JSON containing `status`,
`thread_id`, `message_id`, and `target`. It never waits for the answer. The target
uses its own configured connections. Private delegation uses HandoffThread;
channel delegation stays in the current channel using RoomThread. A direct
channel handoff publishes the target's answer. For a batch, consult, or acceptance
criterion, the source receives the reports together and publishes the synthesis.
Private continuations and group reports are model inputs, never chat messages.
A source turn may dispatch at most eight jobs. The old internal
synchronous `ask` helper remains available but is not the MCP endpoint.

Explicit stop cancels active/queued work and its dependent jobs. Close and
delete collect completion channels before cancellation, reject admission, then
await all affected workers before mutating storage. Canceled jobs remain
tracked until workers acknowledge cancellation. Removing a room member cancels
its queued/running room work and related handoffs; prepare rechecks membership.
In-flight Auto HTTP requests are canceled by stop/edit/delete/shutdown and
cannot admit work afterward. Auto chooses an exact eligible member ID from a
bounded OpenAI-compatible response to read first and otherwise falls back to the lead. Mentions select the first speakers. They can delegate to another room member. Without mentions, members read the shared transcript in turn and may silently pass. A direct peer question can call an earlier speaker back.

## Events and UI integration

The client methods in `internal/service/phase3_client.go` include scoped
`StopThread(id)` and `StopRoom(id)`. Old main-chat methods remain available.

- Route room events by `RoomID` first; otherwise use `ThreadID` (main equals
  `BotID`). Use `BotID` to address user input requests.
- `Metadata` signals a conversation/profile/memory/settings refresh. Optional
  `Bot`, `Thread`, and `Room` contain metadata when available. Refresh after
  deletion rather than treating a metadata event as a runtime stop.
- FullSnapshot includes one private chat per bot, its delegated user input requests, and rooms.
  A room may have a base snapshot plus per-speaker snapshots for active work
  and user input requests. Every projection contains all persisted and partial room
  replies; replace messages by ID and merge user input requests using the speaker BotID.
- Channel messages identify speakers with `BotID`, `ThreadID`, and `From`.
  A shared user entry appears once in persisted room history; streaming events
  may repeat its ID for different target turns and must be deduplicated.
- Thread/profile/memory/room edits publish metadata events. Closed handoffs are
  preserved and a subsequent handoff creates a fresh conversation.

MCP discovery never returns continuation cursors or memory summaries. Private
grants see their own private threads and the threads they delegated to; channel
grants see only their current room. Channel ask targets must be room members.
Approval-only grants cannot call any discovery or delegation tool. The MCP
close tool rejects active scopes/dependent workers, and performs an atomic
inactive close without waiting for an engine callback. UI HTTP close can cancel
and await active work. Grant files remain 0600 and per-turn revocation is kept.
The shared `mcp.Tools` list drives the Claude/Codex/Pi whitelists, so no extra
production driver configuration changes are necessary.

## Validation

Run only the affected packages:

```
go test -race ./internal/harness ./internal/service ./internal/mcp ./internal/driver
```

Tests cover context/cursor/memory isolation and compaction, shared channel
history and mentions, local fake Auto selection/fallback, asynchronous receipt
and original-thread wake, stop/close/delete/shutdown cancellation and waiting,
member removal, canceled routing, scoped/revoked MCP grants, HTTP Echo CRUD and
snapshots, validation, credential boundaries, and the expanded CLI whitelists.
No real provider requests or dependency installs are used. Store migration and
concurrency tests live in `internal/store/chat_test.go`; desktop UI interactions and
light/dark screenshots are covered by `webgo/workspace_view_test.go`.
