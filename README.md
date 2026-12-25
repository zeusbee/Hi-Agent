# Hi-Agent · 拆解  Agent Harness

**简体中文** · [English](README.en.md)

模型说「调用工具」之后，谁来执行？回答已经显示在屏幕上，进程突然退出，下次对话还记得吗？Hi-Agent 是写给 Go 开发者的教学型 **Agent Harness**：从提出工具调用，到执行、回填结果和提交会话，每一步都有可运行的代码。

*A standard-library-only agent harness in Go. Follow a tool call, inspect the message history, and test crash recovery without an API key.*

## Quick Start：跑通一次工具调用

准备 **Go 1.24+**。如果已经在仓库根目录，只需执行最后一行：

```bash
git clone https://github.com/zeusbee/Hi-Agent.git
cd Hi-Agent
go run ./examples/agentloop
```

这个示例不需要 API Key，也不访问模型服务。模型回复是预设的，但 `sum` 工具和 [Agent 循环](engine/loop.go)执行的是真实代码。终端会打印事件和最终消息历史；按顺序看这四条消息：

```text
user       计算10+20
assistant  请求调用 sum，参数 {"a":10,"b":20}
tool       30
assistant  工具结果=30
```

关键是第三条：`30` 是工具算出来的，不是模型说的。引擎把它作为 `tool` 消息写回历史，模型在下一轮才能用这个结果作答。[查看示例源码 →](examples/agentloop/main.go)

## 动手验证：屏幕上的半句话，会进历史吗？

不会，除非这一轮已经提交。下面的[恢复测试](session/recovery_test.go)在临时目录中构造一份中断时的会话日志：先提交 `saved`，再写入未提交的 `uncommitted` 文本片段，最后一行 JSON 只写了一半。

```bash
go test -v ./session -run '^TestRecoveryTruncatesUnfinishedTail$'
```

看到 `PASS`，表示重新打开会话后，读出的历史只有 `saved`，再次恢复也不会继续缩短文件。这是**对话状态**的回退，不会撤销外部工具已经产生的副作用。[查看恢复逻辑 →](session/recovery.go)

## 按问题选示例

10 个示例都可以从仓库根目录用 `go run ./examples/<名称>` 运行，无需连接外部模型。

| 想弄明白什么？ | 从哪段代码开始？ |
| --- | --- |
| 模型一次收到什么？第二轮为什么能记住第一轮？ | [单次调用 `chat`](examples/chat/main.go) → [多轮历史 `context`](examples/context/main.go) |
| 如何注册工具？手动调一次和交给循环有什么区别？ | [注册与错误 `tools`](examples/tools/main.go) → [手动调用 `toolcall`](examples/toolcall/main.go) → [自动循环 `agentloop`](examples/agentloop/main.go) |
| 重启后怎么接着聊？历史太长时该删哪一段？ | [磁盘会话 `session`](examples/session/main.go) · [整回合裁剪 `compaction`](examples/compaction/main.go) |
| 同一个 HTTP 接口如何返回完整 JSON 或逐段输出？ | [本机 HTTP 与 SSE `protocol`](examples/protocol/main.go) |
| 如何调用另一个进程的工具，或把任务交给子 Agent？ | [stdio 工具进程 `mcp`](examples/mcp/main.go) · [独立子任务 `subagent`](examples/subagent/main.go) |

## 接入真实模型

上面的示例用于离线学习。要与真实模型对话，服务端需要一个支持工具调用的 OpenAI 兼容 **Chat Completions** 上游。在[示例配置](config.example.json)中确认 `base_url` 和 `model`，按上游要求通过环境变量 `OPENAI_API_KEY` 提供密钥，然后启动：

```bash
go run ./cmd/harness -config config.example.json
```

在另一个终端向本机会话发一条消息（默认配置）：

```bash
curl -N http://127.0.0.1:8080/v1/sessions/demo/runs \
  -H 'Content-Type: application/json' \
  -d '{"input":"你好，你可以使用哪些工具？","stream":true}'
```

`delta` 是客户端已看到的文本，`done` 才是服务端确认提交。若启用了本服务的 `HARNESS_API_TOKEN`，请求还需带上 `Authorization: Bearer <token>`。该服务面向本地教学，默认仅监听回环地址；内置文件工具只读，没有 shell，也不提供多租户隔离。

**继续阅读：** [实现原理与模块地图](docs/guide.md) · [HTTP API](docs/guide.md#http-api) · [测试与验证](docs/guide.md#测试与验证) · [部署边界](docs/guide.md#部署边界)

## 许可证

本项目采用 [MIT 许可证](LICENSE)。
