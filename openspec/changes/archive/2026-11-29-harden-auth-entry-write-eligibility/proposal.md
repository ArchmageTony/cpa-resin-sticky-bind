# Proposal

## Why

同步器目前会把空 provider 或 `unknown` provider 的宿主条目视为可写对象，并允许兜底代理配置触发保存。同时，嵌套来源会被静默转换为 basename，导致非凭证 JSON 被写入代理配置，甚至产生脱离原路径的新文件。需要在读取和修改条目前建立明确的写入资格边界，避免同步器扩大宿主对通用 JSON 的宽松纳管行为。

## What Changes

- **BREAKING**: 空 provider 和规范化后的 `unknown` provider 一律跳过，不再因 include 列表为空或配置 `other_proxy_url` 而写入。
- **BREAKING**: 对可识别的嵌套、目录穿越或来源不一致条目采取 fail-closed，不再通过 `filepath.Base` 静默转换保存目标。
- **BREAKING**: 要求参与自动同步的条目具有可核实的文件来源元数据；缺少这些元数据的旧宿主条目将跳过。运行时条目、禁用条目及既有 provider 过滤规则保持原有优先级。
- 保留非空自定义 provider、`include_providers`、`exclude_providers`、`proxy_by_type`、`other_proxy_url` 和 legacy 配置的现有语义，不引入静态 provider 白名单或统一 token 字段要求。
- 增加针对通用 JSON、嵌套来源、未知 provider、自定义 provider 和路径异常的回归测试，并更新公开配置说明。

## Capabilities

### New Capabilities

- `auth-entry-write-safety`: 定义宿主 auth 条目在自动绑定代理前必须满足的身份、来源和保存目标安全条件，以及拒绝时的可观测行为。

### Modified Capabilities

- 无。

## Impact

- 影响 `internal/stickybind` 的 provider 资格判断、auth 读取结果和保存目标决策，以及对应单元测试。
- 更新 README 与示例配置中的自动同步边界和跳过原因说明。
- 不新增第三方依赖，不改变 CPA 插件 ABI，不修改 CPA 的 auth 扫描或纳管逻辑。
- 依赖嵌套路径平铺或 `unknown` provider 自动写入的既有用法将停止；其他正常根目录凭证的代理解析行为不变。
