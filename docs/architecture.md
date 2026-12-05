# all2api 架构设计（M0）

## 一句话

`all2api` 采用单进程模块化单体：Go 单二进制承载推理 API、管理 API 与内嵌前端；Provider（上游平台适配器）只负责把 WorkBuddy、CodeArts 等平台协议转换为统一内部模型。

## 技术选型

- 后端：Go 1.22+，标准库优先，不引入 Web 框架。
- 前端：Vue 3 + Vite + TypeScript，构建产物由 Go `embed` 内嵌。
- 持久化：首版 JSON 状态文件，业务层只依赖 `storage.Store`。
- 部署：Docker 单容器、Windows 单 exe + 安装包。

## 依赖方向

```text
cmd/all2api
  → internal/app
    → internal/config
    → internal/storage
    → internal/httpapi
    → internal/gateway
      → internal/protocol
      → internal/provider/*
      → internal/pool
      → internal/usage
```

约束：

1. `provider/*` 不依赖 HTTP 层。
2. `protocol` 不依赖具体 Provider。
3. `gateway` 不直接读写文件。
4. `storage` 是状态读写唯一入口。
5. 对外错误映射只保留一个入口，后续放在 `internal/protocol`。

## 请求链路

```text
Client
  → /v1/chat/completions
  → API Key 鉴权
  → 模型解析与账号选择
  → Provider 调用上游
  → SSE/JSON 转换
  → 用量与账号健康回写
```

## 状态模型

M0 只有 `schema_version`。M1 起逐步增加：

- `api_keys`：网关 API Key 与权限范围。
- `accounts`：Provider 账号元信息，不保存明文凭据到前端。
- `models`：公开模型名到 Provider 实际模型的映射。
- `usage`：请求用量、费用与预算。
- `settings`：运行时设置。

## 阶段边界

- M0：可编译、可启动、可 Docker 构建。
- M1：OpenAI 兼容接口、错误映射、账号模型。
- M2：WorkBuddy Provider。
- M3：CodeArts Provider。
- M4：Vue 管理前端与管理 API。
- M5：Docker 与 Windows 安装包完善。

## 风险

- 上游协议漂移：Provider 适配层隔离，但需要脱敏样本和回归测试。
- 凭据安全：凭据不入库、不进日志、不进镜像。
- 存储扩展：JSON 不支持多进程共写；多实例需求出现时再迁移到 SQLite。
