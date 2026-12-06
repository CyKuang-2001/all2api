# all2api

`all2api` 致力于把积分制平台的模型调用统一转换为 OpenAI 兼容 API（OpenAI Compatible API，一种被主流 AI 客户端广泛支持的接口格式）。

当前阶段：M2。已建立 OpenAI 兼容接口雏形、统一错误、API Key 鉴权、Provider 抽象、echo 验证 Provider，以及 WorkBuddy 上游适配器（重写实现）。

## 当前能力

- `GET /healthz`：健康检查。
- `GET /v1/models`：模型列表（OpenAI 兼容）。
- `POST /v1/chat/completions`：聊天接口，支持 `stream: true` SSE 流式输出。
- 鉴权：配置 `api_keys` 后需携带 `Authorization: Bearer <key>`；为空时仅建议本机使用。
- `-config`：指定 JSON 配置文件；未指定时使用默认配置。
- `-version`：打印版本。
- 状态文件：默认 `./data/state.json`，目录不存在时自动创建。
- echo Provider：`model: "echo"`，用于本地验证，不调用外部服务。
- WorkBuddy Provider：配置文件中 `workbuddy.enable=true` 并放好凭据后，可调用 `wb-deepseek` 等模型；凭据放 `auth_dir`，不写入 state。
- CodeArts Provider：配置文件中 `codearts.enable=true`；可在账号面板跳转到官方页面完成浏览器授权，也支持 `auth_dir` 下的 AK/SK JSON、参考 session JSON，或 Windows 上 `user_data_dir` 自动读取 IDE 登录态。浏览器授权凭据以 0600 权限保存到 `auth_dir`，账号元数据写入 state。Docker/远程部署若回调无法直达网关，可把浏览器最终停留的回调 URL 粘贴到面板。模型名 `ca-<实际模型>`；启动用配置兜底清单，`/v1/models` 运行时优先探测上游 `/v1/model/builtin`。

## 当前目录

```text
cmd/all2api/      服务入口
internal/app/     依赖装配与启动关闭
internal/config/  配置加载与校验
internal/domain/  共享数据结构
internal/storage/ JSON 状态存储
internal/...      后续 HTTP、Gateway、Provider、Protocol 边界
frontend/         管理前端（M1 建立）
configs/          配置样例
docs/             架构与部署文档
deploy/           Docker/Windows 部署辅助文件
```

## 本地运行

当前机器未安装 Go，命令需在有 Go 1.22+ 的环境执行：

```bash
go test ./...
go vet ./...
go run ./cmd/all2api -config configs/config.example.json
curl http://127.0.0.1:18630/healthz
curl http://127.0.0.1:18630/v1/models
curl -X POST http://127.0.0.1:18630/v1/chat/completions \
  -H 'Content-Type: application/json' \
  -d '{"model":"echo","messages":[{"role":"user","content":"hi"}]}'
```

Docker：

```bash
docker compose build
docker compose up -d
curl http://127.0.0.1:18630/healthz
```

## 阶段目标

- M0：项目骨架与可运行入口。
- M1：OpenAI 兼容接口、统一错误、配置与账号模型。
- M2：WorkBuddy Provider 重写实现。
- M3：CodeArts Provider 重写实现。
- M4：Vue 管理前端与面板 API。
- M5：Docker 与 Windows 安装包。
