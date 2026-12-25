# Hi-Agent technical guide

[简体中文](guide.md) · **English** · [Back to the project](../README.en.md)

Hi-Agent is a teaching project for Go developers. The model proposes text or a tool call; the harness decides what runs, how long it can run, and which messages the next request will see.

Run all commands from the repository root with **Go 1.24 or later**. The module is `github.com/zeusbee/Hi-Agent`. It uses only the standard library, so there is no `go.sum`. The examples and tests need neither an API key nor an external model or MCP server.

## Features at a glance

| Component | What it does |
| --- | --- |
| Model client | Calls an OpenAI-compatible `/chat/completions` endpoint with optional Bearer authentication, status checks and a timeout. Also accepts non-streaming JSON responses. |
| Streaming | Reads multiline SSE data, ignores comments, emits text deltas, assembles interleaved tool calls by index, and reads usage from a trailing chunk. |
| Conversation history | Restores a session by ID and records tool results in the order requested by the model. |
| Cancellation | Propagates request cancellation to the model client, tools and subagents. A run waiting for a session lock can also be cancelled. |
| Tools | Validates registration, rejects duplicate names, lists specifications in stable order, converts tool errors and panics into tool messages, and truncates long results. |
| Execution limits | Caps concurrent tools per agent and model calls per request; gives each tool call a deadline. |
| Persistence | Syncs JSONL events to disk and recovers the last committed snapshot. |
| HTTP service | Runs a session as JSON or SSE, reads snapshots and serves a health check, with optional Bearer authentication. |
| Context compaction | Drops the oldest complete turns to meet a byte budget. It preserves the system prefix and keeps tool calls with their results. |
| MCP | Starts explicitly configured stdio servers, discovers tools with paginated `tools/list`, and invokes `tools/call`. |
| Subagents | Run with their own history but share the parent's model, tool permissions and cancellation. Depth and concurrent children are bounded. |

## The agent loop

[`engine/session.go`](../engine/session.go) owns the transaction for a user request. [`engine/loop.go`](../engine/loop.go) decides whether to call the model again:

```text
Lock session → recover last commit → write begin → add user message
  1. Trim history to budget and call the model.
  2. Assemble the assistant message and record message and usage events.
  3. No tool calls? Commit the full history and return.
  4. Otherwise run the tools, append their results in call order, and repeat.
Failure or cancellation before commit → discard this request's history.
```

`max_rounds` counts **model calls in one user request**, not messages in the session. If the last allowed call still asks for a tool, the request fails rather than presenting an unfinished answer as final. An ordinary tool error becomes a tool message such as `{"error":"unknown tool"}` so the model can respond to it. Model transport errors, persistence errors and failures writing events to the client abort the run before commit.

A semaphore bounds parallel tool execution. Each goroutine writes to its own slot in a preallocated slice. A `WaitGroup` lets the engine wait for all results and append them in the original call order, regardless of which tool finished first. A Go tool must cooperate with its context: a deadline cannot forcibly stop an arbitrary goroutine.

## Reading a model stream

The upstream request sets `stream=true` and `stream_options.include_usage=true`. A blank line ends an SSE event. The reader joins its `data:` lines before decoding JSON; one line is not necessarily one message.

Text can be forwarded immediately. Tool arguments cannot: `{"pa` and `th":"a"}` might arrive in separate chunks, interleaved with fragments for another call. The [SSE reader](../chat/sse.go) collects IDs, function names and arguments by tool index, then sorts the calls by index. Before execution, each needs a nonempty, unique ID, a function name and valid JSON arguments. A trailing chunk with `choices: []` can still report usage.

A complete stream needs **both** a supported `finish_reason` (`stop` or `tool_calls`) and `[DONE]`. An unsupported reason such as `length`, malformed JSON or premature EOF fails the run; partial arguments must not execute. The scanner limits individual lines to about 2 MiB and reads at most 16 MiB in total. Only choice index `0` is used. Audio, video, multimodal inputs, the Responses API and vendor-specific reasoning fields are outside this client's scope.

## Persistence and recovery

By default, each session has a file at `.sessions/<id>.jsonl`. IDs are 1–80 ASCII letters, digits, underscores or hyphens. A simple request might leave this log:

```jsonl
{"type":"begin"}
{"type":"delta","text":"Hello"}
{"type":"message","messages":[{"role":"assistant","content":"Hello"}]}
{"type":"usage","usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}
{"type":"commit","messages":[{"role":"user","content":"Say hello"},{"role":"assistant","content":"Hello"}]}
```

Each `commit` contains the full retained history. [Recovery](../session/recovery.go) scans complete, newline-terminated records and restores the last committed snapshot; it does not reconstruct messages from deltas. It truncates any uncommitted tail, including an incomplete final line. A **complete but malformed** record raises an error rather than silently discarding possible corruption.

The transaction covers the **whole user request**, even if it took several model calls and tool executions. This prevents orphaned tool messages. A per-session lock covers recovery through commit. Requests for the same session run serially within one process; different sessions can progress independently. Idle locks are released.

**If the client disconnects, read the session before retrying.** A `delta` does not prove the answer was saved. Conversely, the server may have committed just before the connection dropped, so a missing `done` does not prove rollback. There are no idempotency keys. Restoring conversation history cannot undo an external tool's side effects.

Each event is synced to disk. This favors straightforward recovery over throughput: snapshots repeat data and logs do not rotate automatically. Use trusted local storage and **never share a session directory between running processes**. There is no cross-process lock or database-grade protection against power loss or filesystem damage.

## Context compaction

Before every model call, the engine measures the JSON-encoded history in **bytes, not tokens**. If it exceeds `context_bytes`, it removes the oldest user message and everything that belongs to that turn, then measures again. The prefix before the first user message and the newest user turn are preserved. If those alone cannot fit, the run fails instead of separating a tool call from its result.

This is a lossy sliding window, not a model-generated summary: deleted facts are gone. The budget excludes tool schemas, the request envelope and future output, so it is not a guarantee about a provider's token limit or cost. A final answer may push a committed snapshot over budget; the next model call trims it again. Long-term memory requires a separate strategy, such as retrieval with source references.

## File tools and subagents

`read_file` uses Go 1.24's `os.OpenRoot` to keep reads inside the workspace. Absolute paths, parent-directory escapes and symlinks that point outside the root are rejected. Only regular files of up to 64 KiB are accepted. There are no built-in file-write, HTTP-fetch, shell or arbitrary process-execution tools. Register additional tools explicitly and validate their inputs: the engine checks for valid JSON, not conformance to the tool's JSON Schema.

The reserved `subagent` tool takes a `task` and runs the same loop with a fresh history. Its final text becomes the parent's tool result. It creates no disk session and does not forward child deltas or usage events. A child inherits the parent's tool permissions and context; a separate history is **not** a security boundary.

Set `max_depth` to `0` to disable delegation. At the depth limit, the engine hides the tool and rejects explicit attempts to call it. A semaphore shared by the engine instance bounds active children. When it is full, a new child fails immediately rather than waiting for a slot its parent might hold. Each child also has its own round and tool-concurrency limits. Do not register a normal tool named `subagent`.

## MCP over stdio

The default `mcp: []` starts no subprocess. An administrator can configure an absolute executable path and an argument list. The harness uses `exec.CommandContext` directly, with no shell expansion. The child environment contains only `PATH=/usr/bin:/bin`; it does not inherit the model API key. If a tool server needs credentials, provide an explicit, narrowly scoped way to inject them rather than committing secrets to configuration.

For example, set the `mcp` field in your configuration as shown here. The executable is illustrative, not supplied by Hi-Agent:

```json
{
  "mcp": [
    {"name": "notes", "command": "/opt/mcp/notes-server", "args": ["--stdio"]}
  ]
}
```

The client speaks newline-delimited JSON-RPC 2.0, not `Content-Length` framing. It sends `initialize` for protocol version `2024-11-05`, checks for the `tools` capability, sends `notifications/initialized`, and pages through `tools/list`. A tool is registered as `<server-name>__<tool-name>`. On `tools/call`, the result JSON is passed to the model as tool output.

Initialization and discovery share a 15-second deadline. Lines are limited to about 2 MiB and discovery to 100 pages; repeated cursors are rejected. Calls on one connection are serialized, while different servers and other tools can run in parallel. Cancelling an in-flight RPC kills the direct child and leaves that connection unusable. There is **no automatic reconnect**.

Remote MCP over HTTP/SSE, resources, prompts, sampling, elicitation and dynamic tool-list refresh are not implemented. Server-initiated requests get a method-not-found response. The child's stdout is reserved for protocol JSON; stderr is discarded. An absolute path is not a sandbox: audit the executable and run it with limited OS privileges. Shutdown kills the direct child, not necessarily its descendants.

## Package map

The top-level packages contain the implementations. The [examples](../examples) use those packages rather than reimplementing them.

| Package | Where to look |
| --- | --- |
| [`core`](../core) | Message and tool-call types, model interface, tool specifications, usage and events. No dependencies on the other feature packages. |
| [`chat`](../chat) | `http.go` for upstream requests and JSON fallback; `sse.go` for chunk assembly and finish checks. |
| [`engine`](../engine) | `session.go` for transactions, `loop.go` for model rounds, `history.go` for runs without persistence, `parallel.go` for tool ordering, and `subagent.go` for delegation. |
| [`session`](../session) | `store.go` for IDs, locks and snapshots; `events.go` for durable appends; `recovery.go` for truncating unfinished tails. |
| [`tools`](../tools) | Registration, specification ordering, execution, error handling and workspace-scoped reads. |
| [`protocol`](../protocol) | HTTP routes for JSON and SSE, plus Bearer authentication. |
| [`mcp`](../mcp) | `process.go` manages subprocesses, `jsonrpc.go` handles calls and cancellation, and `protocol.go` discovers and binds tools. |
| [`compaction`](../compaction) | Message-window policy and the generic whole-turn trimming algorithm. |
| [`internal/demo`](../internal/demo) | Deterministic offline models and example tools. |
| [`cmd/harness`](../cmd/harness) | Configuration, component wiring, startup and shutdown. |

The command wires the packages together. `protocol` uses `engine`, `session` and `core`; `engine` uses `tools`, `session`, `compaction` and `core`; `mcp` uses `tools`, `session` and `core`. The `chat`, `tools`, `session` and `compaction` packages depend on `core`, not on the engine.

Try `go run ./examples/chat` for a single offline call, or pick one of the [ten examples](../README.en.md#explore-by-question). The MCP example starts itself as an actual stdio subprocess. The session example leaves a local session on disk so you can reopen it.

## Start the server

1. Check `base_url` and `model` in [`config.example.json`](../config.example.json). For an endpoint such as `https://api.openai.com/v1`, include `/v1` but **not** `/chat/completions`. To make local changes, copy the file to `config.local.json` (ignored by Git) and pass that path to `-config`.
2. Set `OPENAI_API_KEY` in the environment if the upstream provider requires it. An unauthenticated local provider doesn't need it. To require authentication on **this server**, set a separate `HARNESS_API_TOKEN`; clients send that token, never the upstream key.
3. Start the service from the repository root. Relative workspace and session paths resolve against the process's working directory; missing directories are created at startup.

```bash
go run ./cmd/harness -config config.example.json
```

To build and run a binary instead:

```bash
go build -o harness-server ./cmd/harness
./harness-server -config config.example.json
```

The default listener is `127.0.0.1:8080`. Round and parallelism limits and the tool timeout must be positive; `context_bytes` must be at least 1024 and `max_depth` may be zero. The default deadlines are 5 minutes per run, 120 seconds per model call, 30 seconds per tool, and 15 seconds per SSE write. Request bodies are limited to 1 MiB. The model client uses standard TLS verification and system proxy settings. It does not retry automatically, to avoid duplicate charges or tool effects. On SIGINT or SIGTERM, the server cancels requests and allows up to 10 seconds for HTTP shutdown.

## HTTP API

The public API is Hi-Agent's **session protocol**. OpenAI compatibility applies to the *upstream model client*, not to the server routes below. Omit the `Authorization` header if `HARNESS_API_TOKEN` is unset; otherwise set the same token in the terminal running `curl`.

### Run a session as JSON

```bash
curl -sS http://127.0.0.1:8080/v1/sessions/demo/runs \
  -H "Authorization: Bearer $HARNESS_API_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"input":"Which tools can you use?","stream":false}'
```

The response has a `messages` array with the retained history and this request's messages. Reuse the ID `demo` to continue the conversation, including after a restart with the same session directory.

### Stream a run as SSE

Place a plain-text `example.txt` in the configured workspace before running this request:

```bash
curl -N http://127.0.0.1:8080/v1/sessions/demo/runs \
  -H "Authorization: Bearer $HARNESS_API_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"input":"Read example.txt and explain its contents.","stream":true}'
```

Each event has an `event: <type>` line and a `data: <event JSON>` line:

| Event | What the client can infer |
| --- | --- |
| `delta` | A text fragment is available, possibly from an intermediate assistant message that also calls a tool. It is not a commit. |
| `message` | A complete assistant message or a batch of tool results is available. |
| `usage` | Usage for this parent model call. If the provider doesn't report it, the counts remain zero; child usage is not included. |
| `done` | The server has written the commit to disk. |
| `error` | The run failed. Do not treat preceding fragments as a saved answer. |

Once the server starts writing SSE, it reports failures with an `error` event rather than changing the HTTP status. Disconnecting cancels the model request and cooperative tools. There are no heartbeats, automatic reconnects or `Last-Event-ID` replay.

### Read a snapshot or check health

```bash
curl -sS http://127.0.0.1:8080/v1/sessions/demo \
  -H "Authorization: Bearer $HARNESS_API_TOKEN"
curl -sS http://127.0.0.1:8080/healthz \
  -H "Authorization: Bearer $HARNESS_API_TOKEN"
```

A session read waits for any active run on the same ID and returns only committed history. Reading an unknown valid ID creates an empty JSONL file and returns an empty history. `/healthz` checks that the HTTP process responds; it does not probe the model.

## Testing

```bash
go test -race ./...
go vet ./...
go build ./...
go test -cover ./...
```

The tests exercise interleaved tool-call fragments, trailing usage, truncated streams, non-streaming JSON and upstream HTTP errors (including 429). Engine and session tests cover cancellation while running or waiting for a lock, tool deadlines, concurrency and result order, round limits, downstream write failures, incomplete JSONL records, and multi-turn and concurrent requests.

Other tests cover workspace boundaries and escaping symlinks, duplicate tool names and panics, whole-turn compaction, subagent limits, and MCP initialization, discovery and invocation over a real subprocess. The model HTTP tests use a local test server; the MCP tests use the test executable as the child process. These tests verify the implementation's behavior, not compatibility with every provider or MCP server. Live integration tests require the provider's network access and credentials.

## Deployment limits

1. **Local teaching service, not tenant isolation.** The Bearer token controls entry, not access to individual sessions. Even loopback may be reachable by other local users. A non-loopback listener requires a token of at least 24 characters. If remote access is necessary, put the service behind a trusted reverse proxy with TLS, rate limits, auditing and network access controls. There is no global request limit or quota for session count or log size.
2. **Untrusted content and disclosure.** Files and MCP results can contain prompt injections. Workspace content returned by a tool may be sent to the upstream model. Keep secrets, personal data and unrelated repositories out of the workspace. MCP processes are not confined by the file tool's root.
3. **Filesystem boundaries.** `os.Root` restricts path traversal and escaping symlinks. It is not a device sandbox and does not exclude administrator-created hard links or mount points. Concurrent replacement of files with devices or FIFOs can still lead to blocked I/O. Use dedicated, trusted directories of regular files; do not allow untrusted users to modify the workspace or session directory.
4. **Cooperative cancellation.** HTTP and MCP transports can be cancelled, but custom Go tools must honor their context. A blocking tool can keep a run from finishing. Use a restricted process and external supervision when you need stronger isolation.
5. **Input validation and output truncation.** There is no general JSON Schema validator. Each tool must check its arguments; `read_file` also checks the path and file type. Long tool results are truncated at 64 KiB, possibly in the middle of a Unicode character or MCP JSON. Treat them as text for the model, not reliable structured data.
6. **Side effects.** There is no exactly-once execution, idempotency key, approval step, resumption of interrupted tools, or automatic log cleanup. Add the policies you need before enabling tools that change external state. Error messages can include upstream response bodies or local paths; serve only trusted callers.
7. **Resource use and cost.** Depth, concurrent children and rounds are bounded, but tokens and spending are not. Parent usage excludes child calls; nested delegation can multiply costs. Lower `max_depth` or set it to zero as appropriate. Compaction discards memory rather than summarizing it.
8. **Operations.** Use a low-privilege OS account and a single process per session directory. New directories request mode `0700` and new session files `0600`; existing permissions are not tightened. Logs and sessions are not encrypted. Protect storage and backups, and back up a damaged log before attempting repair.
