# Tasks

## 1. 测试基础与 provider 门禁

- [x] 1.1 为 `sync_test.go` 和 `backoff_lease_test.go` 增加统一的文件条目夹具，补齐一致的 ID、Name、Source、Path、AuthIndex，并让 mock 支持 Path 和读取计数；运行 `go test ./internal/stickybind/ -count=1`，确认既有代理、重绑和租约行为在夹具迁移后不变。
- [x] 1.2 在 `account_test.go` 与 `sync_test.go` 添加空/大小写混合 `unknown` provider 的表驱动用例，覆盖空 include、include 匹配和 `other_proxy_url`；实现 `account.go` 与 `sync.go` 的 `unknown_provider` 读取前拒绝，并验证 GetAuth、SaveAuth 调用均为零，其他 provider 过滤测试保持通过。

## 2. 文件来源与保存目标门禁

- [x] 2.1 在 `sync.go` 实现文件来源、非空 Path、单段 JSON Name 和 path-like ID 校验，拒绝目录穿越与可识别嵌套身份；添加缺失来源/Path、嵌套 ID 配 basename、有效 provider 嵌套来源及自定义 opaque ID 用例，运行同步包测试并核对 `invalid_auth_source`、`nested_auth_source`、`unsafe_save_name` 原因。
- [x] 2.2 在 `sync.go` 增加 GetAuth 后的 AuthIndex、Path、Name 一致性检查，删除自动补扩展名和 basename 转换；为每种不匹配及不安全返回名称添加测试，确认返回 `source_mismatch` 或 `unsafe_save_name`，且 SaveAuth 和源 JSON 均不变。
- [x] 2.3 增加连续两轮同步的安全拒绝测试，检查 skipped 计数和日志原因稳定，SaveAuth 始终为零，`lastWritten` 与 `backoffSkips` 不发生变化；增加安全根目录自定义 provider 使用 `other_proxy_url` 的正向用例并运行 `go test ./internal/stickybind/ -count=1`。

## 3. 公开文档与迁移说明

- [x] 3.1 更新 `README.md` 和 `config.example.yaml`，说明 unknown/空 provider 不受兜底代理放行、仅同步可核实的根目录文件条目、新增跳过原因及 CPA 纳管不受本插件控制；检查示例只使用通用占位符且与现有配置字段一致。
- [x] 3.2 在 `CHANGELOG.md` 增加 Unreleased 条目，列出 unknown provider、嵌套平铺和缺失来源元数据三类 BREAKING 行为，以及升级观察项和回滚边界；核对说明不宣称清理既有文件或支持嵌套原位保存。

## 4. 整体验证

- [x] 4.1 对改动 Go 文件运行 `gofmt`，执行 `go test ./... -count=1`、`go vet ./...` 和 `scripts/build-local.sh`，确认全部通过且插件构建产物生成，无新增依赖或 ABI 改动。
- [x] 4.2 运行 `openspec validate harden-auth-entry-write-eligibility --type change --strict --no-interactive` 与 `git diff --check`，并审查最终 diff 仅包含本变更的实现、测试、文档和 OpenSpec artifacts。
