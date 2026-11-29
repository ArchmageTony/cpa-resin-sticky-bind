# Design

## Context

同步决策集中在 `internal/stickybind/sync.go` 的 `Binder.decide`。宿主列表和读取结果已经提供 `ID`、`Source`、`Path`、`Name` 与 `AuthIndex`，`AuthGetResult.Path` 也已存在，因此无需扩展插件 ABI。当前代理解析和 provider 过滤是相互独立的纯逻辑，安全资格应在调用 `GetAuth` 和修改 JSON 前处理。

本设计只使用公开代码结构和通用示例，不依赖任何具体部署、账号或状态文件名称。

## Goals / Non-Goals

**Goals:**

- 用两层门禁阻止未知 provider 和不可安全保存的条目进入写入路径。
- 复用现有跳过统计与日志通道，让每次拒绝都有稳定原因且没有副作用。
- 保留非空自定义 provider 和现有代理配置的组合能力。
- 用真实文件来源元数据改造测试夹具，避免测试通过缺失元数据绕过新边界。

**Non-Goals:**

- 不修改 CPA 的通用 JSON 注册、auth 扫描或递归纳管行为。
- 不清理已存在的异常文件或已写入的 `proxy_url`。
- 不建立 provider 静态白名单，不解析各 provider 的凭证 schema。
- 不支持原位更新嵌套凭证；当前宿主保存接口只接受根目录 basename。
- 不新增 `auth_dir` 配置或引入条件保存 ABI。

## Decisions

### 1. 在读取前拒绝空或 unknown provider

`Binder.decide` 在既有 runtime/disabled 检查后，对 `firstNonEmpty(entry.Provider, entry.Type)` 做 trim 和小写规范化。结果为空或等于 `unknown` 时直接返回 `unknown_provider`；其余情况继续调用现有 include/exclude 过滤，并保留 `provider_filtered` 原因。

`ProviderAllowed` 同步收紧空/unknown 的返回值，避免其他调用方绕过同一身份约束。`ResolveProxyInput` 保持通用代理解析函数，不在其中混入条目资格判断。

选择这一位置是因为拒绝发生在 `GetAuth` 前，既无需读取无关 JSON，也不会被 `other_proxy_url` 重新放行。相比 `KnownProviders` 白名单或统一 token 字段检查，该方案不会排除非空自定义 provider。

### 2. 在读取前验证文件来源和可识别的嵌套身份

通过 provider 检查后，条目必须满足：

- `Source` 规范化后为 `file`，且 `Path` 非空；否则返回 `invalid_auth_source`。
- `Name` 必须是非空、单段、无绝对路径或 `..` 的 `.json` 文件名；否则返回 `unsafe_save_name`。
- `ID` 中任何 `..` 路径段均拒绝。对具有 JSON 文件路径形态的 ID，统一 slash 后必须是单段 basename；例如 `nested/credential.json` 和 `.plugin-state/state.json` 返回 `nested_auth_source`。

ID 只在其具有文件路径形态时参与嵌套判断，避免把自定义 provider 的非路径 opaque ID 错当文件路径。`Path` 是宿主 backing path，可以包含正常目录层级；没有宿主 auth root 时，不声称能对所有 opaque ID 条目证明绝对路径 containment。

### 3. 读取后再次核对身份，并保存原名称

`GetAuth` 返回后、解析和修改 JSON 前必须满足：

- 返回的 `AuthIndex` 与请求一致。
- 返回的 `Path` 非空，且规范化后与列表条目 `Path` 一致；否则返回 `source_mismatch`。
- 返回的 `Name` 非空，且与列表条目名称一致；否则返回 `source_mismatch`。
- 最终名称再次通过单段 `.json` 校验；不合格返回 `unsafe_save_name`。

保存名称直接使用已核对的名称。删除自动补 `.json` 和 `filepath.Base` 转换：来源不安全时跳过，而不是构造另一个看似安全的目标。由于 CPA 的 `host.auth.save` 自身也只保存 basename，仅删除插件侧 basename 转换并不足够。

### 4. 复用现有 skip 通道并保证无绑定状态更新

新门禁均返回 `ActionSkip`，由 `SyncOnce` 复用现有 skipped 计数和脱敏日志。拒绝路径不得调用 `SaveAuth`，不得写入 `lastWritten` 或清理/创建 `backoffSkips` 状态。

稳定原因限定为 `unknown_provider`、`invalid_auth_source`、`nested_auth_source`、`source_mismatch` 和 `unsafe_save_name`；已有 `runtime_only`、`disabled`、`provider_filtered` 等原因保持不变。

### 5. 测试夹具默认提供真实文件元数据

为同步测试增加统一的文件条目构造辅助逻辑，默认填充一致的 ID、Name、Source、Path 和 AuthIndex。mock `GetAuth` 返回对应 Path，并增加读取次数记录，以验证未知 provider 和无效来源在读取前即被拒绝。

正常用例通过夹具保留原有代理测试焦点；安全测试只覆盖被测门禁所需的元数据变化。另保留非空自定义 provider 使用 `other_proxy_url` 的正向用例，防止安全修复演变为内置类型白名单。

## Risks / Trade-offs

- [旧宿主未返回 Source 或 Path 时正常凭证也会被跳过] → 在发布说明中明确宿主元数据要求和 `invalid_auth_source` 诊断；不为缺失元数据增加隐式放行兼容路径。
- [有效嵌套凭证过去会被平铺，现在会停止同步] → 将其列为 BREAKING；需要支持时应由宿主先提供原位相对路径保存能力。
- [path-like ID 判断可能误伤使用类似文件名的 opaque ID] → 正向测试覆盖自定义 provider；若确属路径形态，则优先安全跳过并记录原因。
- [Get 与 Save 之间仍存在宿主侧竞态] → 读取后一致性检查降低误写概率，但不宣称原子保证；条件保存需要后续宿主 ABI 支持。
- [本修复不会阻止 CPA 继续列出通用 JSON] → 文档明确写入保护与宿主纳管是两个边界，不把 skipped 当作条目消失。

## Migration Plan

1. 先更新测试夹具并加入安全回归测试，再实现两层门禁，运行完整单元测试、格式化和静态检查。
2. 构建插件并核对无新增依赖、无 ABI 变更；在发布说明中列出三类 BREAKING 行为和新增跳过原因。
3. 使用现有配置加载新版本，观察正常根目录凭证仍被处理，不合格条目稳定跳过且没有新文件产生。
4. 如出现误伤，可回滚到上一插件二进制和对应发布说明；回滚不会自动清除旧版本已写入的字段或文件，执行前需保留相关配置与 auth 文件备份。
