# 第三方来源说明

`all2api` 的设计参考了以下公开项目。当前 M0 只记录事实与边界，没有迁移其受限代码文件。

| 项目 | 许可证/声明 | 参考范围 |
| --- | --- | --- |
| `CyKuang-2001/workbuddy2api` | MIT LICENSE；README 含“仅供个人学习研究、不得共享转售、禁止未经授权再分发”等额外声明 | OpenAI 路由形态、上游调用链、错误分类思路 |
| `CyKuang-2001/workbuddy2api-trae-qoder-minimax-panel` | MIT；上游仓库含多平台面板 | 多账号管理面板思路、Provider 列表 |
| `2951461586/CodeArts2API` | Apache-2.0 | 分层边界、凭据复用、签名转发、限流思路 |
| `aiprofesserzhaofeng8-jpg/codearts2api-panel` | Apache-2.0 | 模块化单体、前端工程与目标目录结构 |

## 代码使用原则

- 不整文件复制第三方代码。
- 只记录协议事实、字段含义和调用链结论。
- 实现使用本项目自己的结构、命名和测试。
- 若未来必须迁移代码，需逐项记录来源、许可和授权范围。

## 依赖引入记录

- `modernc.org/sqlite v1.34.5`（Go 1.22 兼容版本，纯 Go 无 CGO）：仅用于 Windows 平台读取 CodeArts Agent 的 `state.vscdb`（SQLite）。标准库无 SQLite 解析器，自研解析器复杂且易错，故引入该库；Linux/Docker 构建不受影响（Windows 专属文件被 build tag 排除）。记录于 M3 Task 5。

## M3 迁移记录（Apache-2.0 来源）

以下文件从 `2951461586/CodeArts2API`（Apache-2.0）迁移，保留来源注记与 `internal/provider/codearts/third_party/LICENSE`：

- `internal/provider/codearts/signer.go` / `signer_test.go`：SDK-HMAC-SHA256 签名算法与金标准向量，算法逐字节不变。
- `internal/provider/codearts/dpop.go`：DPoP ES256 JWS 生成、JWK 解析与公钥派生。

## WorkBuddy 特别说明

`workbuddy2api/README.md:374-395` 明确限制用途与再分发。公开版本的 WorkBuddy Provider 必须采用重写实现，避免复制其受限资源。
