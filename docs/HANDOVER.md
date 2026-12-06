# all2api 项目交接文档

> 更新时间：2026-12-06　|　当前 HEAD：`41cb055`（main，已推送 GitHub）
> 仓库：https://github.com/CyKuang-2001/all2api　|　本地：`E:\develop\dsh_all2api_workspace\all2api`
> 部署：Docker Desktop，`docker compose up -d`，面板 http://127.0.0.1:18630（admin / all2api-2026）

---

## 一、项目是什么

all2api 把积分制的 AI 平台（WorkBuddy / CodeArts）的网页/客户端调用逆向封装成 **OpenAI 兼容 API**（`/v1/chat/completions`、`/v1/models`），并提供 Vue3 管理面板（账号池 / 密钥 / 模型 / 用量 / 日志）。最终形态：Docker 部署 + Windows 单文件 exe。

**技术栈**：Go 1.22 标准库（唯一第三方依赖 `modernc.org/sqlite v1.34.5`，禁止升级——新版本要求 Go 1.26）+ Vue3/Vite/TS 前端 `go:embed` 进二进制。存储为 JSON `state.json`（`internal/storage`），SQLite 未启用（引入需项目负责人确认）。

## 二、目录结构（100 个文件，核心如下）

```
cmd/all2api/            入口
internal/
  config/               配置类型（configs/config.example.json）
  domain/               State / APIKey / ProviderAccount / RequestLog / ModelEntry
  storage/              JSON state 读写唯一入口
  provider/
    provider.go         Provider / Registry / CredentialAcceptor / LoginRedirector /
                        CreditsFetcher / ModelsRefresher 可选能力接口
    workbuddy/          WorkBuddy 适配器（见下）
    codearts/           CodeArts 适配器（HMAC 签名/DPoP 续期/桌面凭据读取）
    echo/               内置验证 Provider
  protocol/             OpenAI 兼容协议（ChatRequest/StreamChunk/Usage/SSE 写出）
  httpapi/
    inference/          /v1/* 推理接口（鉴权=state.APIKeys∪config、调用日志、SSE 错误转义）
    admin/              /api/admin/* 面板接口（登录/密钥/账号/模型/积分/跳转登录/用量/日志）
  app/                  装配（Build/Run）
  webui/dist/           前端构建产物（commit 进 git，embed 用）
frontend/src/           Vue 源码（App.vue 单文件为主 + api.ts + router.ts hash 路由）
tools/                  11-128 诊断脚本（windowwatch.js / diag-11-128-bisect.js）
scripts/、deploy/       Windows 构建脚本与 Inno Setup 配置
docs/                   M0~M3.5 阶段记录、架构说明、第三方许可
```

### workbuddy 包内部（最重要的逆向实现）
| 文件 | 职责 |
|---|---|
| `credential.go` | 凭据解析（嵌套/扁平 JSON，纯内存 `parseCredentialJSON`） |
| `headers.go` | 出站头组（对齐官方桌面端指纹：归属四头+B3 三头+会话头族）+ `prepareBody` |
| `sanitize.go` | 内容审核指纹规避（改写表+system 换行微改写） |
| `transport.go` | 出站连接加固（禁 h2/空闲池 30s/响应头超时 60s） |
| `credits.go` | 积分查询（billing 域 get-user-resource）+ 模型动态获取（企业端点+/v3/config 两路） |
| `sse.go` | 上游 SSE 解析（含 usage 帧透传） |
| `provider.go` | Chat/ChatStream/重试/多凭据轮转 |

## 三、开发铁律（必读）

1. **优先参考现成项目**（都在 `E:\develop\dsh_all2api_workspace\`）：
   - `workbuddy2api`（Go，MIT）——**协议权威**：`internal/upstream/` 的 headers/payload/sanitize/transport/cache_key 是逐字对齐的蓝本；
   - `workbuddy-manager`（Next.js+FastAPI，MIT）——面板 UI/交互与 logs/stats 接口语义蓝本；
   - `codearts2api`（Python，Apache-2.0）——CodeArts 签名/DPoP/登录链路蓝本。
   复用时在注释标注出处（现有风格：`// 对齐 workbuddy2api ...`）。
2. **TDD**：先写失败测试再实现；Go 改动必须 `go build ./... && go test ./... && go vet ./...`（Windows 交叉编译 `GOOS=windows go build ./...`）；前端 `npx vue-tsc --noEmit && npm run build`。
3. **验证环境在 Docker**（宿主机无 Go）：`docker run --rm -v "${p}:/src" -w /src golang:1.22-alpine sh -c '...'`。
4. **安全红线**：凭据/refresh_token 不进日志与 git；`X-Refresh-Token` 绝不进聊天请求；`data/`、`auths/` 已 gitignore。
5. **中文注释、中文 commit**；最小修改；不新增依赖先说明。
6. **前端构建后必须同步** `frontend/dist/*` → `internal/webui/dist/` 再 commit（embed 内容）。
7. PowerShell 陷阱：改 .go/.json 用 edit 工具或 UTF8 无 BOM 写入（`Set-Content` 的 UTF8 带 BOM 会弄坏 Go 文件）；中文 here-string 编码易坏，改用 edit 工具。

## 四、部署与运维

- **compose**：`docker-compose.yml`（127.0.0.1:18630；挂载 `./data`、`./auths`、`configs/config.example.json` 只读；环境变量 `ALL2API_DIAG_BODY=1` 开诊断）。
- **管理员**：`admin / all2api-2026`（配置文件 `admin_password` 固定）。
- **面板密钥**：`sk-a00c034f8b2b68951ab7cd613e9`（名称 dsh，参与鉴权与用量计数）。
- **改配置后**：`docker compose up -d --force-recreate`；改代码后需 `docker compose build` 再 up。
- **日志/状态**：`docker logs all2api`；面板密钥页调用计数、日志页全量调用记录（环形 500 条）。

## 五、当前已知问题与未完成事项

### 1. 【未解决·最高优先】WorkBuddy 上游渠道风控 11-128（窗口期拦截）
- **现象**：harness（DSH 桌面端）的大请求（~430KB system prompt）在窗口期被上游 HTTP 400 `code:11-128 Illegal API invocation from an unapproved channel` 拦截；小请求（标题生成 781B）从不触发；**同一 body 窗口外重放 100% 成功**。窗口周期约 30 分钟（开 20~40 分钟 → 自动解除）。
- **已排除**（全部实验证实）：头组（已逐字对齐参考）、tools（出站已丢弃）、内容指纹单点（窗口外全部通过）、连接复用（禁 h2+清池后仍无效）、并发、payload 编码。
- **已落地缓解**：sanitize 指纹改写、prompt_cache_key 注入、content_blocked 自动重试（2s）、连接加固。窗口期内重试救不活，只能等解除。
- **下一步建议**：`tools/windowwatch.js` 已后台运行（job `pwsh-ce463e0e4a1d4621`），窗口开启时自动二分定位指纹片段并写 `%TEMP%\bisect-result.txt`。**拿到 bisect-result.txt 后**把片段加入 `sanitize.go` 的 `sanitizeRewrites` 表（逐词改写，参考同表风格），即可精准修复。也可考虑：①抓官方桌面端真实大请求做逐头逐体 diff；②研究参考项目 `InjectPromptCacheKey` 的 conversationID 来源（我们传空串，官方应传真实会话 ID）。
- **诊断工具链**：compose 里 `ALL2API_DIAG_BODY=1` → 4xx 时自动落盘 `data/diag-out-*.json`（真实出站体）与日志 `DIAG resp proto`；`curl` 直连 `https://copilot.tencent.com/v2/chat/completions` 用出站体可**窗口期内稳定复现**（这是唯一稳定复现手段，勿再用网关重放——窗口外恒成功）。

### 2. 【未做】CodeArts 跳转登录
面板"添加账号"目前 WorkBuddy 支持跳转授权（`login.go` 三段式：auth/state → authUrl → poll 落盘），CodeArts 选项置灰。**蓝本**：`codearts2api` 的 OAuth 授权码 + PKCE + DPoP 登录链路（约 751 行状态机）。实现要点：PKCE pair 生成 → 跳转官方授权页 → 本地回调服务器捕获 code → 换 token → DPoP keypair 生成落盘。已有基础设施：`codearts/credential.go`（parseDesktopV2/SaveSessionAtomic 双格式落盘）、`dpop.go`。

### 3. 【低优先】
- 调用日志仅 500 条环形（JSON state）；完整历史需迁移 SQLite（需确认）。
- 日志缺 `first_token` 之外的 usage 细分（cache hit/miss 参考 p59-69 有实现可抄）。
- 账号页可加"检测连通性"按钮；模型页可加单平台刷新。
- README 需补充：11-128 已知限制、跳转登录使用说明。

## 六、关键协议事实速查（踩坑记录，勿再踩）

1. **WorkBuddy 聊天**：`POST {chat}/v2/chat/completions`，强制 `stream:true`，`max_completion_tokens→max_tokens`，tools 出站丢弃（上游会拒），tool_choice 归一字符串。
2. **头组**（缺一即可能 11-128）：归属四头 `X-IDE-Name/Type/Product="WorkBuddy"` + `X-IDE-Version="5.5.4"`（=UA 版本段）+ `X-Agent-Purpose=conversation`；B3 三头；`X-CodeBuddy-Request:1`；设备指纹 `X-Machine-ID/X-Session-ID`（sha256 派生 36hex）；billing 域 UA 是**单段** `WorkBuddy/5.5.4`（不带 CLI 段）。
3. **模型清单**：企业端点 `{chat}/console/enterprises/personal/models`（CN 按 agents.cli 白名单过滤）+ `{chat}/v3/config`（全量）两路合并；`data.models` 可为 null（只信 agents.cli）；匿名请求返回 null 属正常。
4. **积分**：`POST {billing}/v2/billing/meter/get-user-resource`（CN）；Global 无 `/v2` 前缀优先 404 回落；套餐逐项钳负值再累加、**同套餐去重**（否则余额翻倍）；CycleEndTime 是 UTC+8 墙钟。
5. **跳转登录**：`POST {chat}/v2/plugin/auth/state?platform=CLI` → authUrl；`GET /v2/plugin/auth/token?state=` 轮询；`GET /v2/plugin/login/account?state=` 拿 uid/nickname/enterpriseId。
6. **CodeArts**：华为 SDK-HMAC-SHA256 签名（空值头剔除、canonical URI 尾斜杠、SignedHeaders 前多一空行）；DPoP ES256 续期；桌面凭据 `%APPDATA%\codearts\secretStorage\*.enc`（AES-GCM v10）。
7. **prompt_cache_key**：`wb2a-<uid8>-<sha256(uid|conv)[:16]hex>`，每请求必带（我们 conv 传空串——待改进）。

## 七、验证基线（交接时全部通过）

- `go test ./...` 9 包全绿；`GOOS=windows go build ./...` OK；`go vet ./...` OK。
- 面板五页可用：用量（统计卡+14 天趋势）、API Key（鉴权+计数）、账号（池仪表盘+跳转登录+积分余额）、模型（平台卡片+实时刷新）、日志（筛选+分页）。
- 真实链路：WorkBuddy 手机号跳转登录 ✓、积分 1108（与参考面板一致）✓、18 个真实模型 ✓、harness 小请求调用 ✓。
- 后台守护：`windowwatch.js`（job pwsh-ce463e0e4a1d4621）在跑，注意宿主机重启后需重新启动。

## 八、给接手人的第一周建议

1. 用 `docs/m0.md`~`architecture.md` 补全上下文，跑通本地 Docker 部署。
2. 复现 11-128：harness 连 DSM 发消息直到失败，确认 `data/diag-out-*.json` 生成 → 跑 `node tools/windowwatch.js <diag-out路径> %TEMP%` 等窗口期二分。
3. 拿到指纹片段 → 改 `sanitize.go` → 用窗口期内 curl 直连验证 → 提交。
4. 然后做 CodeArts 跳转登录（蓝图见上）。
5. 有疑问先查参考项目——90% 的答案已经在里面写好了。
