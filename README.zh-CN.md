# go-acp

**零外部依赖**的 **[Agent Client Protocol (ACP)](https://agentclientprotocol.com/)** Go SDK —— 基于 stdio 双向 JSON-RPC 2.0，同时支持构建 **ACP Client**（编辑器、编排平台、多 Agent 中枢）与 **ACP Agent**。

[English](./README.md) · **简体中文**

---

## 核心特性

- **零第三方依赖**：纯 Go 标准库实现（`go 1.24+`），无需 CGO，跨平台编译极快。
- **完整双向 ACP v1 协议支持**：
  - **Client 端**：`Initialize`、`NewSession`、`LoadSession`、`Prompt` / `PromptText`、`Cancel`、`SetSessionMode`，并支持处理 Agent 回调 `session/update`、`session/request_permission` 以及可选的 `fs/read_text_file` / `fs/write_text_file`。
  - **Agent 端**：实现 `acp.AgentHandler`（可选 `SessionLoader` / `SessionModeSetter`）后，一行 `acp.ServeStdio(ctx, handler)` 即可作为标准 ACP Agent 被 Zed、JetBrains 或 [ATeam](https://github.com/mantth/ateam) 接入。
- **内置跨平台子进程托管（`SpawnClient`）**：一键拉起本机 ACP 代理（`gemini --acp`、`opencode acp`、`claude-code-acp`、`codex-acp` 等），内置 `stderr` 流式回调、优雅退出与 Windows/Unix 进程树回收。
- **规范对齐的 MCP 透传辅助方法**：提供 `NewHTTPMCPServer` 与必选兜底 `NewStdioMCPServer`，配合 `AgentCapabilities.SupportsHTTPMCP()` 完成能力协商。

## 安装

```bash
go get github.com/mantth/go-acp
```

## 快速运行示例与测试

```bash
# 运行全部单元测试与双向协议测试
go test -v -race ./...

# 运行内置的 simple-client -> echo-agent 端到端示例
go run ./examples/simple-client
```

## 开源协议

[MIT](./LICENSE)
