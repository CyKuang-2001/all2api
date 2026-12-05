# CodeArts Provider Implementation Plan

> **For agentic workers:** REQUIRED SUB-SKILL: Use superpowers:subagent-driven-development (recommended) or superpowers:executing-plans to implement this plan task-by-task. Steps use checkbox (`- [ ]`) syntax for tracking.

**Goal:** 在 all2api 中实现 CodeArts Provider，支持 AK/SK、session JSON、Windows DPAPI 三类凭据与 DPoP 续期，通过现有 OpenAI 兼容网关对外提供 `ca-*` 模型。

**Architecture:** Provider 适配器实现 `provider.Provider` 接口，不依赖 HTTP 层；签名字节级算法和 DPoP JWS 带 Apache-2.0 声明迁移并保留金标准测试，凭据加载、SSE、错误分类、配置与装配按 all2api 现有模式重写。Windows 专属代码用 build tag，Docker/Linux 走手工导入降级。

**Tech Stack:** Go 1.22，标准库，`modernc.org/sqlite`（仅 Windows DPAPI 读取路径），现有 Vue 前端不参与 M3。

**Spec:** `docs/superpowers/specs/2026-12-05-codearts-provider-design.md`

## Global Constraints

- Go 1.22，标准库优先，仅允许新增 `modernc.org/sqlite`（纯 Go，无 CGO）用于 Windows DPAPI 读取路径。
- `internal/provider/codearts` 不依赖 HTTP 层，只依赖 `context`、`protocol` 和私有算法文件。
- 不改 M1 的 `provider.Provider` 接口和 inference 错误处理；所有 CodeArts 错误对外统一 502，分类只记日志。
- 凭据不得写入 `state.json`、日志、Git 或 Docker 镜像；`auth_dir` 凭据文件 0600，续期写回 tmp+rename。
- 签名字节算法不得改写：CanonicalURI 每段编码后强制补尾斜杠；CanonicalHeaders 拼装时 SignedHeaders 前多一个空行。
- 不发送 `maas_type`；未知模型不静默回落，不执行签到/积分/运营活动，不做 `/v1/messages` 与 Responses API。
- Windows DPAPI 读取只在 `//go:build windows` 文件；非 Windows 返回 `ErrUnsupportedPlatform`，手工 AK/SK 与 session JSON 仍可用。
- 迁移的 `signer.go`/`dpop.go` 与测试文件保留来源与 Apache-2.0 许可注记。

## Review Focus

- 错误签名字节：CanonicalURI 尾斜杠、CanonicalHeaders 空行、URL 编码大写 %XX——金标准向量必须覆盖，否则所有上游请求 403/APIG.0301；owner Task 2。
- DPoP 公钥缺失：只私有 JWK、无 public JWK 时必须剥掉 `d` 派生公钥；owner Task 3。
- `UpstreamSessionID` 算法：必须是 `DomainID|AccessKey` 的 sha256 取 8 字节 hex，空值回退 `AccountLabel`；owner Task 4。
- session JSON 真实形状：字段在 `account`、`loginContext.pkcePair`、`loginContext.dpopKeyPair` 等嵌套路径；owner Task 4。
- Windows/Linux 构建：Windows DPAPI 文件不得污染 Linux 构建，非 Windows 手工导入仍可用；owner Task 5 和 Task 10。
- refresh_token 并发：同账号 refresh 必须串行，避免 refresh_token 轮转互相作废；owner Task 6。
- 无凭据模型列表：Docker/Linux 无 DPAPI、无凭据时 `/v1/models` 仍能返回配置兜底模型；owner Task 8 和 Task 9。
- 空 body 4xx：非流式空 body 4xx 必须用同一凭据改流式重试一次，不换号；owner Task 7。

---

### Task 1: 建立 CodeArts 配置与 Provider 骨架

**Files:**
- Create: `internal/provider/codearts/config.go`
- Create: `internal/provider/codearts/codearts.go`
- Create: `internal/provider/codearts/codearts_test.go`
- Modify: `internal/config/types.go`
- Modify: `configs/config.example.json`
- Test: `internal/provider/codearts/codearts_test.go`

**Interfaces:**
- Consumes: `protocol.ChatRequest`、`protocol.ChatResponse`、`protocol.StreamChunk`；现有 `provider.Provider` 接口。
- Produces: `codearts.Config`、`func DefaultConfig() Config`、`type Provider struct`、`func New(cfg Config) (*Provider, error)`、`func (p *Provider) Name() string`。后续任务补齐 `Models/Chat/ChatStream`。

- [ ] **Step 1: Write the failing test**

```go
package codearts

import "testing"

func TestProviderNameAndDefaultConfig(t *testing.T) {
	cfg := DefaultConfig()
	if cfg.Endpoint == "" || cfg.TokenEndpoint == "" {
		t.Fatalf("default endpoints empty: %+v", cfg)
	}
	p := &Provider{cfg: cfg}
	if p.Name() != "codearts" {
		t.Fatalf("name=%s", p.Name())
	}
}
```

- [ ] **Step 2: Run test to verify it fails**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/...`
Expected: FAIL with package/symbol missing.

- [ ] **Step 3: Implement config and Provider skeleton**

`Config` 至少包含 `Enable bool`、`AuthDir string`、`UserDataDir string`、`Endpoint string`、`TokenEndpoint string`、`Timeout time.Duration`、`Models []string`、`IdentityHeaders map[string]string`。`DefaultConfig` 使用设计文档 §5.9 的默认值。`Provider` 持有 `cfg Config`、`creds []*Credential`、HTTP client；`New` 暂时只校验必填字段与初始化 HTTP client，凭据加载由 Task 4 接入。

- [ ] **Step 4: Run test to verify it passes**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/...`
Expected: PASS.

- [ ] **Step 5: Add CodeArtsConfig to app config**

在 `internal/config/types.go` 增加 `CodeArtsConfig`，字段与 `codearts.Config` 对齐但时长用 `config.Duration`。`Default()` 增加默认 CodeArts 配置。`configs/config.example.json` 增加 `"codearts"` 段，`enable:false`。

- [ ] **Step 6: Verify config parses**

Write a test in `internal/config/config_test.go` that loads a JSON with `codearts.enable=true` and asserts `cfg.CodeArts.AuthDir` equals the provided value. Run the config package test and expect PASS.

- [ ] **Step 7: Commit**

```bash
git add internal/provider/codearts internal/config/types.go internal/config/config_test.go configs/config.example.json
git commit -m "feat: 添加 CodeArts 配置与 Provider 骨架"
```

### Task 2: 迁移 SDK-HMAC-SHA256 签名器与金标准测试

**Files:**
- Create: `internal/provider/codearts/signer.go`
- Create: `internal/provider/codearts/signer_test.go`
- Create: `internal/provider/codearts/third_party/LICENSE`
- Create: `internal/provider/codearts/third_party/NOTICE`
- Test: `internal/provider/codearts/signer_test.go`

**Interfaces:**
- Consumes: 无。
- Produces: `func signRequest(ak, sk, securityToken, method, rawURL string, body []byte, headers map[string]string) (map[string]string, error)`。

- [ ] **Step 1: Write failing tests by migrating golden vectors**

从 `codearts2api/internal/codearts/signer_test.go` 迁移金标准向量到本包，保留期望值不变。新增一条 `maas_type` 不存在时的 credit-only 向量，断言 `Authorization` 中的 `SignedHeaders` 不含 `maas_type`，且签名非空。

- [ ] **Step 2: Run test to verify it fails**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/... -run TestSign`
Expected: FAIL with `signRequest undefined`.

- [ ] **Step 3: Migrate signer implementation**

从 `codearts2api/internal/codearts/signer.go` 迁移 `signRequest`、`canonicalURI`、`canonicalQuery`、`jsURLEncode`、`sha256Hex`。保持算法逐字节不变；只改包名、注释语言和必要导出面。文件头注明来源与 Apache-2.0。复制 `LICENSE`/`NOTICE` 到 `third_party/`。

- [ ] **Step 4: Run tests to verify they pass**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/... -run TestSign`
Expected: PASS，全部金标准向量通过。

- [ ] **Step 5: Commit**

```bash
git add internal/provider/codearts/signer.go internal/provider/codearts/signer_test.go internal/provider/codearts/third_party
git commit -m "feat: 迁移 CodeArts 签名器与金标准测试"
```

### Task 3: 迁移 DPoP JWS 生成与测试

**Files:**
- Create: `internal/provider/codearts/dpop.go`
- Create: `internal/provider/codearts/dpop_test.go`
- Test: `internal/provider/codearts/dpop_test.go`

**Interfaces:**
- Consumes: 无。
- Produces: `func dpopProof(privateJWK, publicJWK json.RawMessage, htm, htu string) (string, error)`；`func publicJWKMap(privateJWK, publicJWK json.RawMessage) (map[string]any, error)`。

- [ ] **Step 1: Write failing DPoP test**

测试：给定参考项目测试中的 EC 私钥 JWK，调用 `dpopProof`，把 JWS 拆成三段，base64url 解 header 与 payload，断言 `alg=ES256`、`typ=dpop+jwt`、`jwk` 存在且不含 `d`，payload 含 `htm/htu/iat/jti`。另写 publicJWK 为空时也能从私钥派生且不含 `d` 的测试。

- [ ] **Step 2: Run test to verify it fails**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/... -run TestDPoP`
Expected: FAIL with `dpopProof undefined`.

- [ ] **Step 3: Migrate DPoP implementation**

从 `codearts2api/internal/codearts/refresh.go` 迁移 `dpopProof`、`parseECPrivateJWK`、`publicJWKMap`、`b64url`、`RandomHex` 及必要辅助函数。保持 ES256 JWS 拼装与签名逐字节语义不变；publicJWK 缺失时从私钥派生，并确保 header 不含 `d`。文件头注明来源与 Apache-2.0。

- [ ] **Step 4: Run tests to verify they pass**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/... -run TestDPoP`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add internal/provider/codearts/dpop.go internal/provider/codearts/dpop_test.go
git commit -m "feat: 迁移 CodeArts DPoP JWS 生成"
```

### Task 4: 凭据模型与 session JSON / AK-SK 导入

**Files:**
- Create: `internal/provider/codearts/credential.go`
- Create: `internal/provider/codearts/credential_test.go`
- Test: `internal/provider/codearts/credential_test.go`

**Interfaces:**
- Consumes: 无。
- Produces: `type CredentialKind string`；`const CredentialKindAKSK CredentialKind = "aksk"`；`type Session struct`；`func LoadCredentials(dir string) ([]*Session, error)`；`func (s *Session) Valid(margin time.Duration) bool`；`func (s *Session) HasRefresh() bool`；`func (s *Session) UpstreamSessionID() string`；`func SaveSessionAtomic(path string, s *Session) error`。

- [ ] **Step 1: Write failing credential tests**

测试三组：
1. AK/SK JSON：`credential_kind:"aksk"`、`access_key`/`secret_key`，`Valid(0)` 为 true，`HasRefresh()` 为 false，`UpstreamSessionID()` 稳定。
2. session JSON：字段位于 `account.label`、`domainId`、`credentials.accessKey/secretKey/securityToken`、`loginContext.pkcePair.codeVerifier`、`loginContext.dpopKeyPair.privateKeyJwk`；解析后 `HasRefresh()` 为 true。
3. `UpstreamSessionID()`：同 `DomainID|AccessKey` 一致，不同 AccessKey 不同，空 DomainID/AccessKey 时回退 AccountLabel。

- [ ] **Step 2: Run test to verify it fails**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/... -run TestCredential`
Expected: FAIL with symbols undefined.

- [ ] **Step 3: Implement credential model and loaders**

实现 `Session` 结构，字段按设计 §5.2；`Valid`：AKSK 短路 true，STS 检查 `ExpiresAt` 非零且在 margin 内，`ExpiresAt` 零值不可用；`HasRefresh` 按 `RefreshToken/DPoPPrivateJWK/CodeVerifier`；`UpstreamSessionID` 用 `DomainID|AccessKey` 的 sha256 前 8 字节 hex，空值回退 AccountLabel。`LoadCredentials` 读取 `auth_dir/*.json`，兼容 AK/SK 与参考 session 嵌套格式。`SaveSessionAtomic` 用 tmp+rename 和 0600 写回 JSON。

- [ ] **Step 4: Run tests to verify they pass**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/... -run TestCredential`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add internal/provider/codearts/credential.go internal/provider/codearts/credential_test.go
git commit -m "feat: 实现 CodeArts 凭据模型与导入"
```

### Task 5: Windows DPAPI 读取与 Linux 降级

**Files:**
- Create: `internal/provider/codearts/errors.go`
- Create: `internal/provider/codearts/session_windows.go`
- Create: `internal/provider/codearts/session_other.go`
- Create: `internal/provider/codearts/session_platform_test.go`
- Modify: `go.mod`
- Modify: `go.sum`
- Test: `internal/provider/codearts/session_platform_test.go`

**Interfaces:**
- Consumes: `Session` from Task 4。
- Produces: `var ErrUnsupportedPlatform error` 定义在平台无关的 `errors.go`（Task 7 也使用该文件，Task 5 先创建最小定义，Task 7 追加错误分类函数）；`func ReadDesktopSession(userDataDir string) (*Session, error)`。Windows 内部 helper 可私有。

- [ ] **Step 1: Write failing cross-platform test**

在非 Windows 测试中调用 `ReadDesktopSession("")` 断言 `errors.Is(err, ErrUnsupportedPlatform)`。另写 build-tag 为 windows 的测试文件检查符号存在即可（可在 CI Windows job 运行；本地 Linux 不跑）。

- [ ] **Step 2: Run test to verify it fails**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/... -run TestDesktopSession`
Expected: FAIL with symbols undefined.

- [ ] **Step 3: Implement non-Windows fallback**

`session_other.go` 使用 `//go:build !windows`，实现 `ReadDesktopSession` 返回 `ErrUnsupportedPlatform`。`ErrUnsupportedPlatform` 本身定义在平台无关的 `errors.go`，Windows 与非 Windows 文件都不能重复定义它。

- [ ] **Step 4: Implement Windows DPAPI reader**

`session_windows.go` 使用 `//go:build windows` 和 `modernc.org/sqlite` 读取 `%APPDATA%/codearts-agent/User/globalStorage/state.vscdb` 的 `ItemTable`，键为 `secret://{"extensionId":"huaweicloud.authentication","key":"HuaweiCloudSession"}`。从 `Local State` 的 `os_crypt.encrypted_key` 去 `DPAPI` 前缀后调用 `CryptUnprotectData`，得到 AES 主密钥；解 `v10:<nonce><ciphertext+tag>` 得到 session JSON，复用 Task 4 解析器。只读取，不回写 IDE 数据库。

- [ ] **Step 5: Run tests to verify they pass**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/...`
Expected: PASS，Linux 构建与测试通过。

- [ ] **Step 6: Add dependency documentation**

在 `docs/third-party-notes.md` 记录 `modernc.org/sqlite` 的用途、为何需要（Windows DPAPI 读取 state.vscdb）、为何标准库不满足（无 SQLite 解析器）。Commit 包含 go.mod/go.sum。

- [ ] **Step 7: Commit**

```bash
git add internal/provider/codearts/session_windows.go internal/provider/codearts/session_other.go internal/provider/codearts/session_platform_test.go go.mod go.sum docs/third-party-notes.md
git commit -m "feat: 支持 Windows DPAPI 读取 CodeArts 登录态"
```

### Task 6: DPoP 续期与按账号串行写回

**Files:**
- Create: `internal/provider/codearts/refresh.go`
- Create: `internal/provider/codearts/refresh_test.go`
- Test: `internal/provider/codearts/refresh_test.go`

**Interfaces:**
- Consumes: `dpopProof` from Task 3；`Session` / `SaveSessionAtomic` from Task 4。
- Produces: `type RefreshResult struct`；`func (p *Provider) refresh(ctx context.Context, s *Session) (*RefreshResult, error)`；`func (p *Provider) ensureFresh(ctx context.Context, s *Session) (*Session, error)`。

- [ ] **Step 1: Write failing refresh tests**

用 `httptest.Server` 做假 token endpoint：
1. 返回 `credentials` + `refresh_token`，断言请求 method/form/DPoP 头存在，解析出的 AK/SK/ExpiresAt 正确。
2. 返回 `result.credentials` 包装，断言也能解析。
3. 返回 `error_description`，断言错误包含该文本。
4. 两个 goroutine 同时调用 `ensureFresh`，断言 token endpoint 只被请求一次；写回路径文件权限 0600。

- [ ] **Step 2: Run test to verify it fails**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/... -run TestRefresh`
Expected: FAIL with symbols undefined.

- [ ] **Step 3: Implement refresh flow**

`refresh` POST `TokenEndpoint`，form 含 `client_id=codearts-agent`、`code_verifier`、`grant_type=refresh_token`、`refresh_token`，头 `DPoP: dpopProof(...)`、`Content-Type: application/x-www-form-urlencoded`。兼容 `credentials` 与 `result.credentials`。`ensureFresh` 按 `Session` 指针地址作为账号锁 key（Provider 内 map[string]*sync.Mutex），调用前检查 `Valid(30*time.Second)`；续期后整体替换凭据字段，写回 `s.SourcePath` 指向的 `auth_dir` 文件；DPAPI 来源无 SourcePath 时只内存替换。

- [ ] **Step 4: Run tests to verify they pass**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/... -run TestRefresh`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add internal/provider/codearts/refresh.go internal/provider/codearts/refresh_test.go
git commit -m "feat: 实现 CodeArts DPoP 续期"
```

### Task 7: 身份头、请求体、SSE 与错误分类

**Files:**
- Create: `internal/provider/codearts/headers.go`
- Create: `internal/provider/codearts/request.go`
- Create: `internal/provider/codearts/sse.go`
- Modify: `internal/provider/codearts/errors.go`（Task 5 已创建，追加 `classifyCodeArtsError`）
- Create: `internal/provider/codearts/transport_test.go`
- Test: `internal/provider/codearts/transport_test.go`

**Interfaces:**
- Consumes: `signRequest` from Task 2；`Session` from Task 4；`ensureFresh` from Task 6；`protocol.ChatRequest/ChatResponse/StreamChunk`。
- Produces: `func classifyCodeArtsError(status int, body []byte) string`；`func buildUpstreamBody(req *protocol.ChatRequest, actualModel string) ([]byte, error)`；`func (p *Provider) doChat(ctx context.Context, s *Session, model string, req *protocol.ChatRequest, stream bool) (*http.Response, error)`。

- [ ] **Step 1: Write failing transport tests**

用 `httptest.Server` 覆盖：
1. 请求头齐全：`plugin-name/version`、`ide-name/version`、`app-id`、`X-Language`、`x-ot-client-type/function`、`x-ot-session-id`、`user-msg-id`、`created-time`、`model-id/model-name`；不发送 `maas_type`；STS 带 `X-Security-token`，AK/SK 不带。
2. 请求体 model 等于剥前缀后的 `actual`，temperature/max_tokens 正确透传。
3. 上游 SSE 非流式聚合得到完整 content；流式逐 chunk emit 且对外 model 为 `ca-*`。
4. 非流式返回 4xx 且 body 为空时，只重试一次改为 `stream:true`，第二次成功返回 SSE。
5. `classifyCodeArtsError` 对 401/429/5xx/400 返回稳定分类字符串。

- [ ] **Step 2: Run test to verify it fails**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/... -run TestTransport`
Expected: FAIL with symbols undefined.

- [ ] **Step 3: Implement headers and request body**

`headers.go` 按设计 §5.6 构造身份头和签名头，调用 `signRequest`，签名 headers 包含默认头与 host。身份头值来自 Config.IdentityHeaders 覆盖四项，其余硬编码；`model-id`/`model-name` 与 body model 一致。`request.go` `buildUpstreamBody` 只序列化 `protocol.ChatRequest` 已有字段，强制 `stream` 参数由调用方决定，model 为 `actual`。

- [ ] **Step 4: Implement SSE and error classification**

`sse.go` 解析 `data:` 帧与 `[DONE]`，支持 `delta.content`/`message.content` 字符串，聚合非流式响应；流式回调输出公开模型名。`errors.go` 在 Task 5 的 `ErrUnsupportedPlatform` 定义之上追加 `classifyCodeArtsError`：从 `error_code` 解析分类，返回稳定字符串，只用于日志；不改 M1 错误映射。

- [ ] **Step 5: Implement doChat with empty-body 4xx stream retry**

`doChat` 先 `ensureFresh`，构造请求并发送。若 `stream==false` 且响应 4xx 且 body 为空，关闭响应后用同一凭据以 `stream=true` 重试一次；其他错误返回 error，记录分类日志。成功响应交 `Chat`/`ChatStream` 处理。

- [ ] **Step 6: Run tests to verify they pass**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/... -run TestTransport`
Expected: PASS。

- [ ] **Step 7: Commit**

```bash
git add internal/provider/codearts/headers.go internal/provider/codearts/request.go internal/provider/codearts/sse.go internal/provider/codearts/errors.go internal/provider/codearts/transport_test.go
git commit -m "feat: 实现 CodeArts 请求链与 SSE 处理"
```

### Task 8: 模型探测、配置兜底与 Provider 接口完成

**Files:**
- Modify: `internal/provider/codearts/codearts.go`
- Create: `internal/provider/codearts/models.go`
- Create: `internal/provider/codearts/models_test.go`
- Test: `internal/provider/codearts/models_test.go`

**Interfaces:**
- Consumes: `Session` from Task 4；`doChat` from Task 7；`Config.Models` from Task 1。
- Produces: `func (p *Provider) Models() []string`；`func (p *Provider) Chat(ctx context.Context, model string, req *protocol.ChatRequest) (*protocol.ChatResponse, error)`；`func (p *Provider) ChatStream(ctx context.Context, model string, req *protocol.ChatRequest, emit func(*protocol.StreamChunk) error) error`；`func resolveModel(model string) (actual string, ok bool)`。

- [ ] **Step 1: Write failing model and Chat tests**

用假上游覆盖：
1. `Models()` 在有有效凭据时探测 `/v1/model/builtin` 并返回 `ca-` 前缀模型；探测失败时返回 `Config.Models` 兜底。
2. `resolveModel("ca-glm-5.3")` 返回 `glm-5.3,true`；`resolveModel("glm-5.3")` 返回 `glm-5.3,true`；`resolveModel("other:x")` 不属于 ca 前缀时按裸名处理。
3. `Chat("ca-glm-5.3", ...)` 请求体 model 为 `glm-5.3`，上游 `model-id` 与 body 一致，聚合返回成功。
4. `ChatStream` 所有 chunk 对外 model 为 `ca-glm-5.3`。

- [ ] **Step 2: Run test to verify it fails**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/... -run TestModels`
Expected: FAIL with symbols undefined.

- [ ] **Step 3: Implement model resolution, discovery, Chat and ChatStream**

`resolveModel` 仅对精确 `ca-` 前缀剥离，否则把输入作为裸名（对标 WorkBuddy 的 `resolveModel`）。`Models()` 优先用第一个有效凭据 GET `/v1/model/builtin`，解析模型 id 并加 `ca-` 前缀；失败或无凭据返回 `Config.Models`（默认少量常见模型，如 `ca-glm-5.3`、`ca-deepseek-v4.1-flash`）。`Chat`/`ChatStream` 选第一个有效凭据，剥模型前缀，调用 `doChat`，按 SSE 聚合或逐块输出。

- [ ] **Step 4: Run tests to verify they pass**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/provider/codearts/... -run TestModels`
Expected: PASS。

- [ ] **Step 5: Commit**

```bash
git add internal/provider/codearts/codearts.go internal/provider/codearts/models.go internal/provider/codearts/models_test.go
git commit -m "feat: 完成 CodeArts Provider 接口"
```

### Task 9: 应用装配与端到端验证

**Files:**
- Modify: `internal/app/app.go`
- Create: `internal/app/codearts_app_test.go`
- Modify: `README.md`
- Modify: `docs/m0.md`
- Modify: `docs/third-party-notes.md`
- Test: `internal/app/codearts_app_test.go`

**Interfaces:**
- Consumes: `codearts.New`、Provider 接口；`config.CodeArtsConfig` from Task 1。
- Produces: 启用 CodeArts 后注册 `codearts` Provider 并把 `Models()` 写入 `domain.State`。

- [ ] **Step 1: Write failing app integration test**

用临时 `auth_dir` 放 AK/SK 凭据，配置 `CodeArts.Enable=true`，调用 `Build(cfg)`，断言注册表中存在 `codearts` Provider，state 中包含 `ca-*` 模型。另测无凭据但配置兜底模型时仍能构建并列出模型。

- [ ] **Step 2: Run test to verify it fails**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/app/... -run TestBuildWithCodeArts`
Expected: FAIL because app does not register CodeArts.

- [ ] **Step 3: Register CodeArts in app.Build**

按 WorkBuddy 装配模式，把 `config.CodeArtsConfig` 转成 `codearts.Config`，调用 `codearts.New`，注册到 registry，并把默认兜底模型（`codearts.Config.Models`）合并进 state。`Enable=false` 时不注册。**不要在 `app.Build` 中调用会发网络探测的 `Models()`**：`/v1/models` 运行时再动态探测；启动时只写配置兜底，避免网络失败拖慢或阻断启动。

- [ ] **Step 4: Run tests to verify they pass**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine go test ./internal/app/... -run TestBuildWithCodeArts`
Expected: PASS。

- [ ] **Step 5: Full verification**

Run:
```bash
docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine sh -c 'gofmt -l . && go test ./... && go vet ./...'
docker compose build
```
Expected: gofmt 无输出，所有测试与 vet 通过，Docker 镜像构建成功。

- [ ] **Step 6: Update docs**

`README.md` 增加 CodeArts 配置说明和 Docker/Linux 只能手工导入凭据的说明。`docs/m0.md` 增加 M3 完成记录。`docs/third-party-notes.md` 记录 signer/dpop 的 Apache-2.0 来源与迁移范围。

- [ ] **Step 7: Commit**

```bash
git add internal/app README.md docs/m0.md docs/third-party-notes.md
git commit -m "feat: 集成 CodeArts Provider 并完成 M3"
```

### Task 10: 整体验收与边界审查

**Files:**
- None (review-only task)
- Test: full suite

**Interfaces:**
- Consumes: 全部任务产出。
- Produces: 最终验证记录。

- [ ] **Step 1: Run full suite**

Run: `docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine sh -c 'gofmt -l . && go test ./... && go vet ./...'`
Expected: 全绿，gofmt 无输出。

- [ ] **Step 2: Cross-compile check**

Run:
```bash
docker run --rm -v "${PWD}:/src" -w /src golang:1.22-alpine sh -c 'GOOS=windows GOARCH=amd64 go build ./cmd/all2api && GOOS=linux GOARCH=amd64 go build ./cmd/all2api'
```
Expected: 两个平台都编译成功；Windows build 产物仅本地检查，不提交。

- [ ] **Step 3: Review Focus manual check**

逐项核对 Review Focus：签名向量、DPoP publicJWK 缺失、session ID、session JSON 嵌套、Linux/Windows 构建、refresh 串行、无凭据模型兜底、空 body 4xx 重试。任何未覆盖项回到 owner task 补测试。

- [ ] **Step 4: Commit verification notes**

```bash
git add docs/m0.md
git commit -m "docs: 记录 M3 验证结果"
```
