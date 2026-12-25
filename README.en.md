# Hi-Agent · Inside a Go Agent Harness

[简体中文](README.md) · **English**

When a model asks to call a tool, who actually runs it? If the process exits halfway through a streamed answer, what will the agent remember next time? Hi-Agent is a teaching project for Go developers that answers both questions using only the standard library. You can follow a tool call from the model's request to the result in its message history, then see what survives a restart.

## Quick start: follow a tool call

You'll need **Go 1.24 or later**. If you're already in the repository root, run just the last line:

```bash
git clone https://github.com/zeusbee/Hi-Agent.git
cd Hi-Agent
go run ./examples/agentloop
```

No API key or model service is needed. The model's replies are scripted, but the [`sum` tool](internal/demo/demo.go) and the [agent loop](engine/loop.go) both run locally. The example prints JSON events followed by the message history. Here's that history in English (the demo prints Chinese):

```text
user       Calculate 10 + 20.
assistant  Call sum with {"a":10,"b":20}.
tool       30
assistant  Tool result: 30
```

Notice who produced `30`: the tool, not the model. The loop appends that result as a `tool` message before asking the model for its final answer. [Read the example →](examples/agentloop/main.go)

## Does a partial answer survive a crash?

Not unless the turn was committed. Try the [recovery test](session/recovery_test.go):

```bash
go test -v ./session -run '^TestRecoveryTruncatesUnfinishedTail$'
```

The test commits a message containing `saved`, starts another turn, writes a text fragment (`uncommitted`), and leaves the last JSON line incomplete. When the store reopens, the only message in its history is `saved`. A second recovery leaves the file size unchanged. This rolls back **conversation state**, not the side effects of tools that already ran. [Read the recovery code →](session/recovery.go)

## Explore by question

Run any of the ten examples from the repository root with `go run ./examples/<name>`. None requires an external model.

| Question | Start here |
| --- | --- |
| What does the model receive, and how does it remember an earlier turn? | [One call: `chat`](examples/chat/main.go) → [Message history: `context`](examples/context/main.go) |
| Who registers a tool, executes it, and sends the result back? | [Registration and errors: `tools`](examples/tools/main.go) → [Manual call: `toolcall`](examples/toolcall/main.go) → [Automatic loop: `agentloop`](examples/agentloop/main.go) |
| What survives a restart? What gets dropped when the history grows too large? | [On-disk sessions: `session`](examples/session/main.go) · [Trimming whole turns: `compaction`](examples/compaction/main.go) |
| How can one HTTP endpoint return JSON or stream server-sent events? | [Local HTTP and SSE: `protocol`](examples/protocol/main.go) |
| How does the agent call a tool in another process or delegate a task? | [Tools over stdio: `mcp`](examples/mcp/main.go) · [Child agent with its own history: `subagent`](examples/subagent/main.go) |

## Connect a model

To use a live model, choose an upstream provider that supports tool calls through the OpenAI-compatible **Chat Completions** API. Check `base_url` and `model` in the [example configuration](config.example.json). If the provider requires a key, set `OPENAI_API_KEY` in your environment before starting the server:

```bash
go run ./cmd/harness -config config.example.json
```

From a second terminal, send a message to a local session:

```bash
curl -N http://127.0.0.1:8080/v1/sessions/demo/runs \
  -H 'Content-Type: application/json' \
  -d '{"input":"Which tools can you use?","stream":true}'
```

A `delta` event carries text as it arrives; `done` confirms the server has committed the turn. If you configured `HARNESS_API_TOKEN` for the local server, include an `Authorization: Bearer <token>` header. This token is separate from the upstream model key.

Hi-Agent is designed for local learning. By default the server listens on loopback, its file tool is read-only, and it exposes no shell tool. It does not isolate tenants.

**Further reading:** [Technical guide](docs/guide.en.md) · [Package map](docs/guide.en.md#package-map) · [HTTP API](docs/guide.en.md#http-api) · [Testing](docs/guide.en.md#testing) · [Deployment limits](docs/guide.en.md#deployment-limits)

## License

This project is licensed under the [MIT License](LICENSE).
