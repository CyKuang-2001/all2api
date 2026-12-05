# CodeArts Provider 设计

- 日期：2026-12-05
- 状态：待最终批准（开放问题已裁决，裁决见 §4.1）
- 阶段：M3
- 相关：`docs/architecture.md`、`docs/third-party-notes.md`、`internal/provider/provider.go`

## 1. 意图与原因

all2api 的目标是把积分制平台的调用统一转成 OpenAI 兼容 API。M2 已完成 WorkBuddy Provider。M3 要在同一套 `Provider` 接口下接入华为云 CodeArts Agent（码道），复用现有 OpenAI 兼容网关，不改对外协议。

CodeArts 与 WorkBuddy 的差别：上游要求华为云 SDK-HMAC-SHA256 签名、身份头族、按凭据复用的会话 ID；凭据有三种来源，其中 STS 凭据可续期。这些是 M3 的全部工作量。

## 2. 目标 / 非目标 / 反目标

### 目标
- 实现 `internal/provider/codearts`，满足现有 `provider.Provider` 接口（Name/Models/Chat/ChatStream）。
- 三种凭据来源：永久 AK/SK 手工录入、session JSON 导入、Windows DPAPI 自动读取本机 IDE 登录态。
- STS 凭据自动续期（DPoP ES256 JWS + refresh_token）。
- 对外 `/v1/chat/completions` 支持非流式与 SSE 流式。
- 假上游测试覆盖签名、续期、凭据加载、错误分类，不调用真实平台。
- 跨平台编译：Windows 带 DPAPI，Linux/Docker 降级为手工导入。

### 非目标
- 不做签到、积分查询、运营活动、成长任务、邀请码。
- 不做 Anthropic `/v1/messages`、Responses API 双协议。
- 不做多账号熔断/冷却（沿用首版单账号轮转）。
- 不做浏览器 OAuth 登录交互流程（session JSON 导入已覆盖同类凭据）。

### 反目标（做了就算失败）
- 把 `refresh_token`、`secret_key` 写进 `state.json`、日志或镜像。
- 凭据失效与上游临时故障混为一类，导致健康账号被熔断。
- 未知模型静默回落到别的计费模型。
- 每个请求换新 `x-ot-session-id`，打满每账号 3 个并发上限。

## 3. 约束

- 单进程模块化单体，Go 1.22，标准库优先。
- `Provider` 接口：`Name() string`、`Models() []string`、`Chat(ctx, model, req) (*ChatResponse, error)`、`ChatStream(ctx, model, req, emit) error`。
- 凭据只从运行目录读取，不进 `state.json`；日志只输出掩码。
- Windows 专属代码用 `//go:build windows`，非 Windows 提供 `ErrUnsupportedPlatform` 降级实现，保证 Docker 可编译。
- 上游协议事实来自 Apache-2.0 项目 `2951461586/CodeArts2API`，按 C 路径处理来源。

## 4. 方案选择（Approaches）

| 方案 | 做法 | 取舍 | 结论 |
| --- | --- | --- | --- |
| A 全量重写 | 从零实现签名器、DPoP、凭据、SSE、错误分类 | 架构最干净无第三方代码；但签名字节差异与 DPoP JWS 出错代价高 | 不选 |
| B 整包迁移 | 直接搬 `codearts2api/internal/codearts` | 签名已验证最快；但带入 store/sqlite 依赖，与 all2api 架构冲突 | 不选 |
| C 混合 | 签名器/DPoP JWS 带声明迁移；Provider/凭据/SSE/错误分类按 all2api 重写 | 正确性靠金标准测试，架构一致性靠重写 | **用户选定** |

选 C 的原因：签名与 DPoP 是字节级敏感代码，参考项目已有独立 Python 金标准测试，重写出错概率和排障成本都高；其余业务逻辑与 all2api 架构耦合，必须重写。

### 4.1 开放问题裁决（用户确认 + builder 审查后）

| 问题 | 裁决 | 依据 / 成本 |
| --- | --- | --- |
| 模型清单来源 | **动态探测 + 配置兜底**：有凭据时探测 `/v1/model/builtin`，失败或无凭据时用配置兜底模型；公开名 `ca-<真实模型>`，请求时剥 `ca-` 前缀发给上游 | 对标 WorkBuddy2api 的纯动态探测（handler.go:391-395、global_models.go:20-22），但加配置兜底避免 Docker 无凭据时列不出模型；成本是探测失败可能短暂显示兜底旧模型 |
| 错误分类透传 | **首版不改 M1 接口**：所有 Provider 错误对外 502，CodeArts 内部错误分类只记日志 | 用户确认；成本是 OpenAI 客户端无法区分 401/429/400，后续单独迭代 |
| SQLite / DPAPI 依赖 | 允许引入 `modernc.org/sqlite`（纯 Go，无 CGO），仅 Windows DPAPI 读取路径使用；Docker/Linux 仍可编译，`auth_dir` 手工导入不受影响 | 参考 `workbuddy2api-panel/go.mod` 已用该库；成本是 go.mod 多一个依赖 |
| session JSON 格式 | 严格兼容参考实现：顶层 `account.label`、`domainId`、`loginContext.pkcePair.codeVerifier`、`loginContext.dpopKeyPair.privateKeyJwk/publicKeyJwk`、`credentials` 等（`session.go:195-225`） | 用户选择完整兼容；成本是解析器字段较多 |
| 凭据写回路径 | DPAPI 来源不回写 IDE 的 `state.vscdb`；续期后写回 `auth_dir` 的 JSON 副本（tmp+rename，0600），避免破坏 IDE 数据库 | 参考实现的 IDE 回写有结构性风险；成本是 IDE 登录态与网关副本可能不同步 |
| 单账号换号语义 | 首版单账号，**不做失败换号重试**；§5.8 中“换号”统一改为“分类记录但不熔断” | 范围是非目标“不做多账号熔断/冷却”；成本是单账号失败即返回错误 |
| 配置类型落点 | 实现者在 `internal/config/types.go` 增补 `CodeArtsConfig`，`configs/config.example.json` 增示例，`app.Build` 按现有 WorkBuddy 模式注册 | 沿用 M2 已验证模式，无需用户决策 |
| identity_headers 覆盖范围 | 配置只覆盖 `plugin-name`/`plugin-version`/`ide-name`/`ide-version` 四项；`app-id`、`X-Language`、`x-ot-client-type`、`x-ot-function`、`model-id` 等其余头按协议默认硬编码 | 与参考 `UPSTREAM.md:64-65` 一致；成本是新增可覆盖头要改代码 |
| 请求体序列化 | 首版只透传 `protocol.ChatRequest` 已有字段（Model/Messages/Stream/Temperature/MaxTokens），其余字段不构造；`content` 为 `json.RawMessage` 原样保留 | M1 数据结构边界；成本是 tools / 多模态高级字段首版不支持 |
| 空 body 4xx 流式重试 | 仅当非流式请求返回 4xx 且 body 为空时，用同一凭据改为流式请求重试一次；重试前检查凭据有效性，不换号 | 参考 `SPEC.md:38`；成本是极端情况下可能多一次计费请求（只发生于空 body 拒绝场景） |
| 签名测试向量 | 迁移 `signer_test.go` 的金标准向量，并补一条**不带 `maas_type`** 的向量，确保实际头集合与 credit-only 通道一致 | builder 审查发现参考金标准含已下线的 benefit 头 |
| DPoP 公钥派生 | 公钥缺失时从 EC 私钥派生，明确剥掉 `d` 只保留 `x/y/kty/crv` | 参考 `refresh.go:196-217` |
| `UpstreamSessionID` 算法 | 复刻参考：`DomainID|AccessKey` 的 sha256 取 8 字节 hex（`ses_` 前缀），空值回退 `AccountLabel` | 参考 `session.go:118-131`，不用文档早先的简化描述 |
| 凭据文件安全 | `auth_dir` 文件 0600，续期写回 tmp+rename；日志只输出掩码 | 全局安全规则 |
| DPAPI 降级 | `session_other.go` 返回 `ErrUnsupportedPlatform` 时，`auth_dir` 的手工导入仍正常工作 | 目标明确包含 Docker 手工导入 |

## 5. 设计细节

### 5.1 目录结构

```text
internal/provider/codearts/
├── codearts.go         Provider 主体：Name/Models/Chat/ChatStream
├── config.go           配置结构、默认值
├── credential.go       三种凭据的归一化 Session 结构
├── session_json.go     session JSON 导入解析
├── session_windows.go  //go:build windows DPAPI 读取
├── session_other.go    //go:build !windows 降级返回 ErrUnsupportedPlatform
├── signer.go           [迁移] SDK-HMAC-SHA256 签名器
├── signer_test.go      [迁移] 金标准向量测试
├── dpop.go             [迁移] DPoP ES256 JWS 生成
├── dpop_test.go        [迁移] JWS 测试
├── refresh.go          续期流程（迁移算法 + 重写编排）
├── headers.go          身份头构造（纯函数）
├── sse.go              上游 SSE 解析与聚合（按 all2api 结构重写）
├── errors.go           错误分类（纯函数）
└── third_party/        Apache-2.0 LICENSE 与来源说明
```

### 5.2 凭据模型

```go
type Session struct {
    AccountLabel   string
    DomainID       string
    AccessKey      string
    SecretKey      string
    SecurityToken  string
    AccessToken    string
    ExpiresAt      time.Time
    RefreshToken   string
    CredentialKind CredentialKind // ""=STS, "aksk"=永久 AK/SK
    DPoPPrivateJWK json.RawMessage
    DPoPPublicJWK  json.RawMessage
    CodeVerifier   string
    raw            map[string]any // 续期回写时保留原字段
}
```

- `Valid(margin)`：永久 AK/SK 短路为 true；STS 按 `ExpiresAt` 判断。
- `HasRefresh()`：`RefreshToken != "" && len(DPoPPrivateJWK)>0 && CodeVerifier != ""`。
- `UpstreamSessionID()`：复刻参考算法 `ses_<sha256(DomainID|AccessKey)[:8]>`，空值回退 AccountLabel；纯函数，跨请求稳定，凭据轮换后自然变化。

### 5.3 凭据加载流程

1. **AK/SK 手工录入**：`auth_dir` 下 JSON，`credential_kind:"aksk"`，含 `access_key`/`secret_key`。
2. **session JSON 导入**：`auth_dir` 下 JSON，含 `access_key`/`secret_key`/`security_token`/`refresh_token`/DPoP/`code_verifier`。解析时保留 `raw` 供续期回写。
3. **Windows DPAPI**：`user_data_dir` 指向 CodeArts Agent 的 User Data；读 `Local State` 的 `os_crypt.encrypted_key`（去掉 `DPAPI` 前缀后 `CryptUnprotectData`）得 AES 主密钥；读 `state.vscdb` 的 `ItemTable` 中 `secret://{"extensionId":"huaweicloud.authentication","key":"HuaweiCloudSession"}`，值是 `v10:<12B nonce><AES-256-GCM>`，解出 session JSON。非 Windows 返回 `ErrUnsupportedPlatform`。
4. 启动时按配置顺序加载，任一凭据解析失败只记录并跳过该账号，不影响其他账号。

### 5.4 签名（迁移部分）

- 从 `codearts2api/internal/codearts/signer.go` 迁移 `signRequest`、`canonicalURI`、`canonicalQuery`、`jsURLEncode`、`sha256Hex`，以及 `signer_test.go` 金标准测试。
- 迁移时改包名与注释语言，保留算法逐字节不变，保留原始 LICENSE 与来源注记。
- 验收：金标准测试必须原样通过；任何 canonical 拼装改动导致失败即回退。

### 5.5 DPoP 续期（迁移算法 + 重写编排）

- 迁移 `dpopProof`（ES256 JWS，header 带 `jwk`，payload 含 `htm/htu/iat/jti`），公钥缺失时从私钥派生。
- 续期编排：`POST https://sts.cn-north-4.myhuaweicloud.com/v1/oauth2/tokens`，form 含 `client_id=codearts-agent`、`code_verifier`、`grant_type=refresh_token`、`refresh_token`，头带 `DPoP`。
- 响应兼容 `credentials` 与 `result.credentials` 两种包法。
- 续期后整体替换 Session 凭据字段，`ExpiresAt` 从 `expiration` 解析（失败用 `DefaultCredentialTTL`）。
- 条件写回：不回写 IDE 的 `state.vscdb`；续期后写回 `auth_dir` 的 JSON 副本（tmp+rename，0600）。按账号串行锁，防止 refresh_token 并发轮转互相作废。
- `ExpiresAt` 已过期的 STS 凭据，在 `Chat`/`ChatStream` 调用前触发续期；续期失败返回明确错误，不静默用旧凭据。

### 5.6 身份头（纯函数）

- 默认：`plugin-name=codemate_vscode`、`plugin-version=26.9.902`、`ide-name=VSCode`、`ide-version=26.9.902`、`app-id=CodeAgent3.0`、`X-Language=zh-cn`、`x-ot-client-type=IDE`、`x-ot-function=agent-general`。
- `x-ot-session-id`/`user-session-id`：`UpstreamSessionID()` 结果，按凭据稳定。
- 链路头：`x-ot-trace-id`/`x-ot-span-id`/`x-snap-traceid` 随机，`user-msg-id` 随机，`created-time` UTC ISO8601。
- `model-id`/`model-name`：与请求体 `model` 完全一致。
- `X-Security-token`：仅 STS 凭据携带。
- `Authorization`：签名器输出。
- 不发送 `maas_type`（benefit 通道已下线）。

### 5.7 请求与响应

- 上游端点：`POST https://snap-access.cn-north-4.myhuaweicloud.com/api/v2/chat/completions`。
- 模型清单：对标 WorkBuddy2api 的纯动态探测（handler.go:391-395），M3 采用**动态探测 + 配置兜底**：有凭据时探测 `/v1/model/builtin`，失败或无凭据时用配置兜底模型（默认少量常见模型）。
- 公开模型名 `ca-<actual>`，剥前缀后发给上游；模型名与身份头 `model-id` 一致。请求时 `resolveModel` 只对精确 `ca` 前缀剥离，其余视为裸名（参照 WorkBuddy `resolve_model.go`）。
- 未知模型直接报 `invalid_request_error`，不静默回落到别的计费模型。
- 上游本体是 OpenAI 兼容 SSE：非流式请求若返回 **4xx 且 body 为空**，用同一凭据改为流式请求重试一次并在本地聚合（不换号）；重试前检查凭据有效性。
- `stream:true` 走 SSE 透传，`[DONE]` 结束；对外模型名统一为公开名。
- 注释：知识库 `docs/UPSTREAM.md` 是事实来源，代码与它冲突时以它为准。

### 5.8 错误分类（纯函数）

- `statusFromCode` 从上游 `error_code` 取状态码（纯数字、标准状态码、`InferHub.xxx.404` 复合码），取不到兜底 400，绝不返回 200。
- 分类：凭据失效（session_dead/account_fault）、临时故障（soft_rate/server）、客户端请求错误（bad_params/prompt_too_long/model_blocked）、空回复拒绝。
- 首版分类只用于日志与内部记录；不改 M1 Provider 接口，所有错误对外统一 502（用户裁决，见 §4.1）。续期在调用前按凭据有效性主动触发，而非依据错误分类触发。

### 5.9 配置

```json
"codearts": {
  "enable": false,
  "auth_dir": "./auths/codearts",
  "user_data_dir": "",
  "endpoint": "https://snap-access.cn-north-4.myhuaweicloud.com",
  "token_endpoint": "https://sts.cn-north-4.myhuaweicloud.com/v1/oauth2/tokens",
  "timeout": "120s",
  "identity_headers": { "plugin-name": "codemate_vscode", "plugin-version": "26.9.902", "ide-name": "VSCode", "ide-version": "26.9.902" }
}
```

默认关闭；未配置凭据时不影响 echo 启动。

### 5.10 构建与部署

- `signer.go`/`dpop.go` 与平台无关；`session_windows.go` 用 build tag，Docker（linux/amd64）编译自动走 `session_other.go`。
- Windows exe 打包时带上 DPAPI 逻辑；安装包不做额外系统依赖。
- Docker 部署在 README 注明：CodeArts 需手工导入凭据，不能自动读 IDE 登录态。

## 6. 测试策略（TDD，先红后绿）

1. 签名金标准向量测试（迁移，先跑通迁移正确性）。
2. DPoP JWS 结构测试（header alg/typ/jwk、payload 字段、签名可验证）。
3. 凭据加载：AK/SK、session JSON、非 Windows DPAPI 降级。
4. `UpstreamSessionID()` 稳定性：同一凭据多次调用一致，不同凭据不同。
5. 身份头：默认头齐全、`x-ot-session-id` 稳定、`model-id` 与 body 一致、不发送 `maas_type`、STS 带 `X-Security-token`、AK/SK 不带。
6. 假上游端到端：非流式聚合、流式透传、空 body 4xx 流式重试、错误分类、续期触发与条件写回。
7. app 集成：启用 CodeArts 后模型注入状态、Provider 注册。

## 7. 风险与缓解

- 签名字节差异：金标准测试守住，迁移后原样通过才继续。
- DPoP 细节：迁移已实现代码 + 测试，公钥缺失从私钥派生的边界要覆盖。
- refresh_token 并发轮转：按账号串行锁，测试中并发调用验证。
- 上游协议漂移：身份头与模型清单可配置覆盖，不改代码即可跟随版本。
- 合规：第三方文件保留 Apache-2.0 LICENSE 与来源注记，见 `docs/third-party-notes.md`。

## 8. 交给实现者

- 按第 6 节顺序逐项 TDD，每项先看测试失败再写实现。
- 每个文件按第 5.1 节位置放；迁移文件在文件头注明来源与许可。
- 完成后更新 `README.md`、`docs/m0.md`、`docs/third-party-notes.md`。
- 不推送远端。
