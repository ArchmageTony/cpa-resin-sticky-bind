# auth-entry-write-safety Specification

## Purpose

约束自动代理绑定只处理具有明确 provider 身份和可核实文件来源的 auth 条目，并在保存前确认来源与目标一致，防止通用 JSON 或嵌套状态文件被修改、复制或纳管为新的凭证文件。

## Requirements

### Requirement: 拒绝未知 provider 身份

系统 SHALL 在读取 auth 内容和解析代理前拒绝空 provider 或规范化后为 `unknown` 的条目，且该拒绝 MUST NOT 被空 include 列表、include 匹配或任何兜底代理配置覆盖。

#### Scenario: 空 provider 使用默认配置

- **GIVEN** 一个文件来源条目的 provider 为空，且未配置 include 列表
- **WHEN** 同步器评估该条目
- **THEN** 系统以 `unknown_provider` 原因跳过，不读取其 JSON，也不调用保存

#### Scenario: unknown provider 配置兜底代理

- **GIVEN** 一个 provider 为 `Unknown` 的条目，且配置了 `other_proxy_url`
- **WHEN** 同步器评估该条目
- **THEN** 系统规范化 provider 后以 `unknown_provider` 跳过，不写入 `proxy_url`

### Requirement: 只处理可核实的文件来源

系统 SHALL 要求自动同步条目具有文件来源和非空 backing path，并 MUST 拒绝来源元数据缺失、运行时来源或身份中存在嵌套路径与目录穿越的条目。

#### Scenario: 通用 JSON 缺少文件来源

- **GIVEN** 一个具有非空 provider 但缺少文件来源或 backing path 的条目
- **WHEN** 同步器评估该条目
- **THEN** 系统以来源不符原因跳过，不读取或保存该条目

#### Scenario: 嵌套身份使用 basename 文件名

- **GIVEN** 一个条目 ID 为 `.plugin-state/state.json`、文件名为 `state.json`
- **WHEN** 同步器评估该条目
- **THEN** 系统识别 ID 中的嵌套路径并跳过，不因文件名已是 basename 而放行

### Requirement: 保存前保持来源与目标一致

系统 MUST 在修改 JSON 前核对列表条目、读取结果和保存目标的名称、路径及 auth 身份；发现不一致、嵌套或目录穿越时 SHALL fail closed，且 MUST NOT 通过 basename 转换修复目标。

#### Scenario: 嵌套来源具有有效 provider

- **GIVEN** 一个 provider 为 `codex`、条目 ID 为 `nested/credential.json` 且 backing path 对应该相对 ID 的文件条目
- **WHEN** 同步器评估该条目
- **THEN** 系统跳过该条目，不在 auth 根目录创建同名副本

#### Scenario: 读取结果与列表来源不一致

- **GIVEN** 列表条目通过初步资格检查，但读取结果返回不同的 backing path 或不安全的保存名称
- **WHEN** 同步器准备写入
- **THEN** 系统以来源或目标不安全原因跳过，且不调用保存

### Requirement: 保留有效 provider 的代理语义

除新增安全门禁外，系统 SHALL 保留非空内置或自定义 provider 的 include、exclude、专用代理、兜底代理及 legacy 代理解析行为，且 MUST NOT 要求所有 provider 具有统一 token 字段。

#### Scenario: 自定义 provider 使用兜底代理

- **GIVEN** 一个具有安全根目录文件来源的非空自定义 provider 条目，且配置了 `other_proxy_url`
- **WHEN** 同步器完成安全检查
- **THEN** 系统继续按现有兜底规则生成代理并保存原文件

#### Scenario: 既有 provider 过滤仍生效

- **GIVEN** 一个具有安全文件来源的非空 provider 条目被 include 或 exclude 规则排除
- **WHEN** 同步器评估该条目
- **THEN** 系统继续按既有 provider 过滤规则跳过

### Requirement: 安全跳过具有可观测性且无副作用

系统 SHALL 将安全门禁拒绝计入 skipped，记录不含凭证内容和代理秘密的稳定原因，并 MUST 保证拒绝路径不会修改源 JSON、创建新文件或更新绑定状态。

#### Scenario: 连续同步遇到不合格条目

- **GIVEN** 同步列表包含一个不符合写入资格的条目
- **WHEN** 连续执行多轮同步
- **THEN** 每轮均稳定报告对应跳过原因，保存次数保持为零，且不产生新的 auth 文件
