# Hi-Agent：从 0 到 1 的 Go Agent Harness

一个只依赖 Go 标准库、可运行、可测试的教学型 Agent Harness。不是模型 SDK 的包装：它负责把模型、工具、上下文、取消、持久化和 HTTP 会话编排成有边界的执行系统。

- Go **1.24+**（使用 `os.Root` 约束文件访问）。
- module：`github.com/zeusbee/Hi-Agent`。
- 默认监听 `127.0.0.1:8080`；默认仅提供工作目录内的**只读文件工具**，没有 shell 工具。
- 不需要第三方模块，因此没有 `go.sum`。离线测试不需要 API Key、网络或外部 MCP 服务。

## 来源与实现范围声明

功能路线来自用户指定的微信文章：[《从0到1手搓一个 Agent Harness》](https://mp.weixin.qq.com/s/54tW3NQqVDbXWH-Xu6SxGg)。

此前仓库 README 记录：访问该链接返回微信“环境异常，完成验证后即可继续访问”验证页，未取得文章完整正文；此前上下文还提到 `web_fetch` 内容在 6.3 截断。本次目录重构仅检查并修改现有仓库，**没有重新获取或核验文章正文**，因此不能声称已逐段核对原文。下表的十个功能示例对应用户明确给出的路线，不代表已经全文核实的原文结构。

因此，这不是原文章代码的逐行移植，而是依据用户列明的功能路线进行的独立 Go 实现。本文的运行机制解释是根据本仓库源码重新撰写。特别是下列部分全部为**自主设计**，不归因于原文：类型/包划分、SSE 严格结束校验、事务式 JSONL 格式、整次用户请求回退语义、确定性有损压缩、对外 HTTP 协议、安全文件读取、MCP 子集和 subagent 的隔离/限流策略。未来获得全文后可以进一步对照，不应将当前行为误认为与原文完全一致。

### 功能矩阵

| 路线 | 当前实现 |
| --- | --- |
| OpenAI 兼容聊天 HTTP | `/chat/completions` 客户端，Bearer、HTTP 状态校验、超时；上游不流式时兼容 JSON 响应 |
| SSE | 多行 data、注释忽略、文本增量、按 index 聚合交错的工具碎片、usage 尾块、结束完整性校验 |
| 多轮上下文 | 按 session ID 恢复历史；工具结果按模型调用顺序写回 |
| context 取消 | HTTP 断开/请求超时 → 模型 HTTP/工具/subagent；等待会话锁也可取消 |
| 工具系统 | 注册校验、重复名称拒绝、稳定排序规格、错误转 tool 消息、panic 隔离、结果截断 |
| 有限并行/最大轮次 | 每个 agent 工具并行上限、模型调用轮次上限、单工具超时 |
| JSONL 持久化 | begin、delta、message、usage、commit；每次写入 fsync；恢复回退未提交事务 |
| 对外 HTTP | JSON 和 SSE 两种运行模式、读取会话、健康检查、可配置 Bearer 鉴权 |
| 上下文压缩 | 按字节预算删除最老的完整用户回合；保留 system 前缀，不拆分工具链；不是语义摘要 |
| MCP | 显式配置 stdio JSON-RPC 2.0、initialize、initialized、分页 tools/list、tools/call |
| subagent | 独立历史、同一模型/工具权限、深度上限、实例级子任务并发上限、父 context 传播 |

## 1. 原理：Harness 管什么

模型只提出“接下来输出什么或调用什么工具”。Harness 必须决定：调用是否允许、最多执行多久、怎样处理并行和错误、哪些历史传给下一次模型、断线后恢复到哪里。

核心状态机在 `harness/engine.go`：

```text
取会话锁 → 恢复最后一次 commit → begin → 追加 user
  ┌→ 压缩上下文 → 请求模型 → 汇总完整 assistant 消息 → 写 message/usage
  │   ├─ 没有 tool_calls → commit 整份历史 → 成功
  │   └─ 有 tool_calls → 有界并行执行 → 按原始顺序写 tool 结果 ─┐
  └──────────────────────────────────────────────────────────┘
任何失败/取消/轮次耗尽 → 回退到本次 begin 之前
```

最大轮次指**一次用户请求内的模型调用次数**，不是历史消息数。达到上限仍未得到无工具调用的最终回答，就返回错误，不把半成品作为成功答案。工具普通错误作为结构化 `{"error":"..."}` 内容返回模型，让模型有机会纠正；模型传输、持久化或下游 SSE 写入错误则终止本次请求。

工具执行使用 semaphore + goroutine + WaitGroup。每个任务写入预分配结果数组的独立位置，等待全部完成后才将结果追加到历史。因此工具可以乱序完成，但结果在上下文中的顺序始终与 assistant 的 tool_calls 一致。自定义工具必须响应 context；Go 无法安全地强杀任意 goroutine。

## 2. 原理：SSE 不是逐行拼字符串

上游请求启用 `stream=true` 和 `stream_options.include_usage=true`。SSE 的一个事件以空行结束，可以包含多个 `data:` 字段；读取器先组成一个事件，再解析其中的 JSON。

文本片段边收边发给调用者，但工具只能在**完整模型消息完成后**执行。工具参数可能分成 `{"pa`、`th":"a"}`，多项工具的碎片也可能交错。实现以 delta 的 `index` 为键，分别拼接 ID、函数名和参数，最终排序、验证非空 ID、ID 唯一性和参数 JSON。usage 可能出现在 `choices: []` 的独立尾块，不依赖文本块存在。

只有合法 finish_reason（`stop` 或 `tool_calls`）和 `[DONE]` 都出现才算完整流；`length`、拒绝/其他不支持的结束原因、非法 JSON、提前 EOF 都会失败。避免执行网络截断留下的半截参数。单事件最大约 2MiB、总流读取最多 16MiB，避免无界内存增长。当前只处理 choice index 0，不支持音视频、多模态、Responses API 或厂商特有 reasoning 字段。

## 3. 原理：持久化与恢复

每个会话对应 `.sessions/<id>.jsonl`；ID 仅允许 1–80 位字母、数字、下划线和连字符。事件举例：

```jsonl
{"type":"begin"}
{"type":"delta","text":"你好"}
{"type":"message","messages":[{"role":"assistant","content":"你好"}]}
{"type":"usage","usage":{"prompt_tokens":5,"completion_tokens":2,"total_tokens":7}}
{"type":"commit","messages":[{"role":"user","content":"问候"},{"role":"assistant","content":"你好"}]}
```

commit 存完整的有效上下文快照，恢复无需根据碎片重建消息。恢复器扫描 JSONL，只承认完整换行且成功解析的 commit；没有 commit 的尾部 begin/message/delta，以及尾端未完成的半行，都会物理截断。完整但损坏的 JSON 行会报错，**不会悄悄吞掉磁盘损坏**。

这里的“轮次回退”是**整次用户请求级事务**：即使该请求已经成功执行过几轮工具，只要最终没有 commit，整个请求的上下文都会回退。它比只回退最后一次模型调用更保守，避免孤立的 tool 消息。会话锁覆盖恢复到提交的全程，同一进程内同一会话串行，不同会话可并行；空闲锁自动释放。

注意：这是对**对话状态**的事务，不是外部系统事务。MCP 工具已经发生的副作用不能回滚，重试可能重复执行。客户端收到部分 delta 不代表已提交，只有 `done` 表示服务端提交成功；commit 成功但网络断开导致客户端没看到 done 的情形仍然可能发生。当前没有幂等键，重试前应读取会话。

逐事件 fsync 优先保证易理解的持久化语义，吞吐量较低；快照重复存储、历史日志不会自动轮转。JSONL 和会话目录应放在可信本地磁盘，**禁止多个进程共享同一个会话目录**；没有跨进程文件锁，也未实现数据库级掉电/文件系统损坏恢复保证。

## 4. 原理：压缩上下文

模型上下文不是无限的。这里不额外请求模型总结，而是计算消息 JSON 的字节长度，超过 `context_bytes` 时删除最老的一整段 user → assistant/tool → … 历史，直到满足预算。最前面的 system 前缀保留，最新用户回合始终保留。预算不足以容纳最新回合时直接报错，不拆开工具调用和结果。

这是一种可验证、低成本但**有损**的窗口压缩：模型会忘记被删除的事实，不等价于 token 计数，也不保证完全贴合供应商上下文窗口；工具 schema、请求封装和模型输出的费用不在这个字节预算内。预算检查发生在每次模型请求前；刚产生的最终回答可能使提交快照超过预算，下次请求会再压缩。需要长期记忆时，应另行设计可信摘要/检索与来源，而不是把删历史冒充语义总结。

## 5. 原理：安全工具与 subagent

`read_file` 使用 Go 1.24 的 `os.OpenRoot`，相对父目录逃逸、绝对路径和指向根外的符号链接不能访问。只允许普通文件，读取上限 64KiB。默认没有写文件、HTTP 抓取、shell 或任意进程执行工具；新增工具应在 Registry 显式注册并自行验证参数。本实现验证参数是 JSON，但**没有通用 JSON Schema 校验器**；schema 用于告诉模型接口形状，具体业务验证由工具负责。

subagent 是一个特殊的内置模型工具。它只收到 `task`，使用独立历史，递归运行同一状态机，最后把最终文本作为父工具结果。它不创建磁盘会话、不向父会话转发子 delta/usage，因此父级 usage 事件不包含子模型费用。它继承父工具权限和 context，**不是安全隔离容器**，也不是权限提升途径。

`max_depth=0` 禁用 subagent；深度到上限不再向模型暴露该工具，即使模型硬调用也返回错误。全实例共享子任务 semaphore，满时立即返回“concurrency limit”，而不是等待，避免父子各占一个许可后互相等待的嵌套死锁。每个子任务仍有自己的轮次/工具并发限制。预留名称 `subagent` 不应注册为普通工具。

## 6. 原理：MCP 子集

默认 `mcp: []`，不会启动进程。管理员配置固定的绝对路径命令及参数后，服务以 `exec.CommandContext` 直接启动，没有 shell 字符串展开。子进程环境仅带 `PATH=/usr/bin:/bin`，不继承上游模型 API Key 等秘密。若服务器需要其他环境/凭据，须自行设计显式白名单与秘密注入，不要提交到配置仓库。

客户端使用换行分帧 JSON-RPC 2.0（不是 LSP Content-Length 分帧），初始化版本固定为 `2024-11-05` 并检查 tools capability。完成 initialized 通知后，分页列出工具，以 `<server-name>__<tool-name>` 注册；工具调用通过 tools/call 发出并把原始结果 JSON 返回模型。初始化和工具发现总时限 15 秒，单行最多约 2MiB，分页最多 100 页并检测游标循环。

同一个 MCP 连接上的 RPC 串行化，不做多路复用；不同服务与其他工具仍可并行。取消一个进行中的 RPC 会杀死该连接的直接子进程，后续调用将失败；**没有自动重连**。不支持远程 HTTP/SSE MCP、resources、prompts、sampling、elicitation、服务端反向请求或动态 tools/list_changed 刷新；服务端反向请求会收到 method-not-found。进程 stderr 丢弃，stdout 必须只输出协议 JSON。

示意配置（需替换为你实际安装、审计过的服务器；不是随项目分发的程序）：

```json
"mcp": [
  {"name":"notes", "command":"/opt/mcp/notes-server", "args":["--stdio"]}
]
```

绝对路径不代表程序可信：管理员仍然可以显式配置一个危险程序，包括解释器。MCP 服务可以访问其操作系统用户能访问的全部资源；这里不是 OS 沙箱。必须审计服务并用低权限账号/容器隔离。关闭只保证杀死直接子进程，不保证清理它派生的整棵进程树。

## 7. 功能目录与独立运行

这是**一个仓库、一个 Go module 的完整项目**，不是十套复制的服务。以下命令均在仓库根目录（`go-agent-harness/`）执行；本文件就是该仓库的根 `README.md`。示例默认使用明确标注的确定性离线模型，目的是稳定观察协议与状态变化，不冒充真实大模型推理。实际供应商连接在完整入口中使用 `harness.OpenAI`。十个示例直接放在根目录，以功能命名，不使用数字前缀或额外的父目录。

| 功能目录 | 原理与真实示例职责 | 运行命令 |
| --- | --- | --- |
| `chat/` | 直接调用 Model.Complete，一次 user → assistant；不创建 Engine | `go run ./chat` |
| `context/` | 调用者保存消息切片，追加第一轮回答后继续第二轮；输出历史长度变化 | `go run ./context` |
| `toolcall/` | 手动请求工具调用、执行 sum、关联 tool_call_id、再请求最终答案；没有自动循环 | `go run ./toolcall` |
| `agentloop/` | RunHistory 自动完成模型→工具→模型，有轮次、超时和并行边界；输出事件，不持久化对话 | `go run ./agentloop` |
| `session/` | Run 写入 JSONL，再重新创建 Store 读取 commit；重复运行会累积同一会话 | `go run ./session` |
| `tools/` | 独立注册工具、输出 schema、拒绝重复名，分别展示成功、缺参、未知工具 | `go run ./tools` |
| `protocol/` | 启动随机 loopback 端口的真实 HTTP 服务，以 Bearer 发出 JSON 和 SSE 请求，打印响应后退出 | `go run ./protocol` |
| `compaction/` | 直接复用 contextwindow 包，裁掉包含工具链的旧回合、保留 system/最新 user，并演示预算不足 | `go run ./compaction` |
| `mcp/` | 启动自身的 --server 模式作为真实子进程，完成 initialize/list/call 后关闭；不是调用空壳 | `go run ./mcp` |
| `subagent/` | 父模型委派子任务，子历史独立，子任务调用 sum，父任务汇总工具返回值 | `go run ./subagent` |

`chat`、`context`、`toolcall` 展开最小原语，`agentloop` 引入自动循环，`session` 引入磁盘事务。`tools`、`compaction`、`mcp` 分别可以脱离 Engine 使用工具注册、上下文算法、MCP 适配器；`protocol` 和 `subagent` 展示完整运行时的协议与委派路径。因此各示例不是把同一个启动入口换个目录调用。`toolcall` 的手写编排仅用于解释协议，完整服务仍只使用一套 Engine。

`session` 默认写 `.sessions/session/demo.jsonl`，可用 `-sessions /tmp/my-session` 改目录；不要与其他进程同时使用同一目录。`agentloop`、`protocol`、`subagent` 创建临时 Store 目录并在结束时清理；`agentloop` 的 RunHistory 不写会话事务，临时 Store 只是满足完整 Engine 的构造依赖。`mcp` 使用 `os.Executable` 的绝对路径，不依赖 Go 在精简子进程 PATH 中可用；该演示 server 仅供协议教学，不是通用 MCP 服务。`protocol` 不是常驻服务，常驻入口请用 `cmd/harness`。

### 复用边界（务实拆包）

- `contextwindow/`：与模型供应商、工具、持久化无关的泛型整回合压缩算法；Engine 与 `compaction` 共同调用，有独立测试。
- `harness/`：保留相互紧密关联的消息类型、模型协议、运行时、工具、存储、MCP 与 HTTP，按源文件分责。没有强行拆成十个底层包，避免类型转换和循环依赖。`RunHistory` 与 `Registry.Execute` 让示例复用真实实现，而不是复制执行逻辑。
- `internal/demo/`：仅供教学的 ModelFunc、确定性模型、sum 工具和少量构造/输出辅助；不参与完整服务启动，不包含按功能分发的统一入口。
- 根目录十个功能示例：各自的 `main.go` 负责不同编排，均为可直接运行的独立 Go command，不是独立 module。

### 项目结构

```text
cmd/harness/main.go          配置、环境变量、启动/优雅退出（完整入口）
chat/main.go                单轮聊天
context/main.go             多轮上下文
toolcall/main.go            手动工具调用
agentloop/main.go           自动执行循环
session/main.go             会话持久化
tools/main.go               工具注册与执行
protocol/main.go            HTTP JSON/SSE 协议
compaction/main.go          上下文压缩
mcp/main.go                 MCP 子进程集成
subagent/main.go            子任务委派
internal/demo/              离线模型与教学辅助，不是生产入口
contextwindow/              独立压缩算法与测试
harness/history.go          无磁盘历史循环与公开工具执行接口
harness/history_test.go     无磁盘循环与调用方历史不被修改测试
harness/model.go             OpenAI HTTP 与 SSE 聚合
harness/engine.go            回合状态机、并行、预算压缩、subagent
harness/tools.go             工具注册、错误隔离、受限文件读取
harness/store.go             JSONL、会话锁、恢复/回退
harness/mcp.go               显式 stdio JSON-RPC MCP 客户端
harness/http.go              对外会话 HTTP/JSON/SSE
harness/harness_test.go      离线 mock HTTP/模型、文件隔离、MCP 子进程等测试
config.example.json         无秘密的完整配置
.github/workflows/go.yml    race 测试、vet、build 与差异格式检查
```

## 8. 启动

在项目根目录执行：

```bash
go version   # 1.24 或更高
export OPENAI_API_KEY='你的实际密钥' # 只在环境注入，不写入仓库
# 可选：设置本服务的 Bearer token，与模型 API Key 不同
export HARNESS_API_TOKEN='一段足够长的随机凭据'
go run ./cmd/harness -config config.example.json
```

配置中 `base_url` 包含 `/v1`，不包含 `/chat/completions`。修改 model 为上游支持的模型。可将示例复制为已被忽略的 `config.local.json`；相对工作目录和会话目录均以进程当前目录为基准，启动时自动创建。上游为无鉴权的本地兼容服务时可以不设置 `OPENAI_API_KEY`。

编译运行：

```bash
go build -o harness-server ./cmd/harness
./harness-server -config config.local.json
```

所有正数限制必须大于零；`context_bytes` 至少 1024；`max_depth` 可以为 0。默认参数见示例配置。默认 HTTP 请求上限 5 分钟、单模型调用上限 120 秒、单工具 30 秒、入站 body 1MiB、SSE 写入期限 15 秒。模型 HTTP 使用系统代理配置和标准 TLS 校验，不自动重试，避免意外重复费用/工具副作用。SIGINT/SIGTERM 取消请求并最多等待 HTTP 优雅退出 10 秒。

## 9. HTTP API

对外协议是本项目的会话协议，**不宣称服务端 OpenAI API 兼容**；OpenAI 兼容指对上游模型的 HTTP 客户端。

如果未设置 `HARNESS_API_TOKEN`，下面请求可去掉 Authorization header。

### JSON 运行

```bash
curl -sS http://127.0.0.1:8080/v1/sessions/demo/runs \
  -H "Authorization: Bearer $HARNESS_API_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"input":"你好，介绍一下你可以使用的工具","stream":false}'
```

返回 `{"messages":[...]}`，包含压缩后保留的历史和本次完整消息。使用相同 `demo` 继续发送即可多轮对话，重启后也可恢复。

### SSE 运行

```bash
curl -N http://127.0.0.1:8080/v1/sessions/demo/runs \
  -H "Authorization: Bearer $HARNESS_API_TOKEN" \
  -H 'Content-Type: application/json' \
  -d '{"input":"读取工作目录内的 example.txt 并解释内容","stream":true}'
```

需先在配置的 workspace 中自行放置普通文本文件。每个事件是 `event: <type>` + `data: <Event JSON>`：

- `delta`：尚未提交的文本片段；有工具调用的中间 assistant 文本也会流出。
- `message`：完整 assistant 消息或一组工具结果。
- `usage`：本轮父模型 usage；上游没有返回时是零值，不伪造 token 数。
- `done`：本次请求的 commit 已写盘。
- `error`：本次未成功；不要把先前 delta 当成持久化回答。

SSE 一旦开始写入，后续错误通过 error 事件传达，不再改变 HTTP 状态码。客户端断开会取消模型和响应 context 的工具；没有心跳或 SSE 自动重连/Last-Event-ID 重放。取消 curl 通常可以断开请求。

### 读取状态与健康检查

```bash
curl -sS http://127.0.0.1:8080/v1/sessions/demo \
  -H "Authorization: Bearer $HARNESS_API_TOKEN"
curl -sS http://127.0.0.1:8080/healthz \
  -H "Authorization: Bearer $HARNESS_API_TOKEN"
```

读取会话只返回已提交快照；同会话正在运行时会等待其锁。健康检查仅表示 HTTP 进程可响应，不会探测模型。未知会话读取会创建空 JSONL 文件并返回空历史。

## 10. 测试与验证

```bash
go test -race ./...
go vet ./...
go build ./...
go test -cover ./...
```

测试包括：交错工具参数碎片与 usage 尾块、SSE 截断/非法结束拒绝、真实 httptest 上游 HTTP、非流式 JSON 回退与 429、进行中 context 取消、会话锁取消等待、单工具超时、工具并发上限与顺序、最大轮次、下游写失败回退、半行/未提交 JSONL 恢复、多轮与同会话并发、目录逃逸与根外 symlink 拒绝、工具 panic/重复名称、整回合压缩、subagent 深度/并发限制，以及通过真实子进程进行的 MCP 初始化/发现/调用。

测试中的 MCP 服务由测试可执行文件充当，不依赖外部二进制或商业接口。测试验证本实现的功能契约，不证明兼容所有模型供应商或 MCP 服务器；实际供应商联调需要合法 API Key 与网络，未包含在离线测试里。

## 11. 限制、风险与部署建议

1. **本地教学服务，不是多租户产品**。Bearer token 只控制入口，没有用户/会话级授权。默认 localhost 不等于可忽略本机其他用户；不需要远程访问时请勿修改监听地址。非 loopback 监听强制要求至少 24 字符的 token，并应在可信反向代理后启用 TLS、限流、审计和网络访问控制。当前无全局请求并发限流，工具并发限制是每个 agent 的；会话数/日志总量也没有配额。
2. **提示注入与泄露**。文件内容和 MCP 返回都不可信。模型可能把读取的工作目录内容发送到上游模型服务；不应把密钥、个人数据或无关仓库放进 workspace。MCP 不受 read_file 的目录边界保护。
3. **文件工具边界**。`os.Root` 防目录遍历/逃逸 symlink，但不是文件类型沙箱，不防管理员创建的硬链接、挂载点，也不保证同一目录被恶意并发替换时的设备/FIFO I/O 永不阻塞。使用专用、可信、非共享的普通文件目录；不要允许不可信本地用户修改 workspace 或 sessions。
4. **非抢占式取消**。模型 HTTP 和 MCP 传输可以取消；自定义 Go 工具必须合作响应 context。恶意或阻塞的工具可能阻碍回合结束，强隔离应另用受限进程和外部监管。
5. **工具参数校验有限**。没有通用 JSON Schema 解释器；read_file 明确验证路径和文件类型，其他工具作者负责语义校验。工具输出上限 64KiB，超长文本按字节截断，可能截断 Unicode 字符或 MCP JSON；这只是给模型的文本，不应作为可靠的结构化响应再次解析。
6. **持久化不是副作用回滚**。没有 exactly-once、幂等键、人工审批、恢复执行中工具或自动日志清理；必须在调用有副作用的 MCP 工具前补上相应策略。对外错误可能包含上游错误正文或本机路径，仅适合可信调用者。
7. **资源与费用**。subagent 有深度/同时运行数/单次轮次限制，但没有全局 token 或费用预算，子任务 usage 不计入父级。压缩会丢记忆；多层子任务可能放大调用成本。按需求禁用或降低 max_depth。
8. **权限与运维**。使用低权限 OS 用户，只运行一份实例访问同一 sessions。新建目录权限 0700、新建会话文件 0600，但不修正已有目录权限；已有权限由部署者审计。日志与会话未加密，需自行保护存储与备份。恢复流程遇到完整坏行会报错，修复前先备份原文件。

本项目有意没有通用 shell、自动安装 MCP、远程 MCP、持久化 subagent、语义摘要和多模态等接口。没有用空实现/占位成功响应冒充这些功能。
