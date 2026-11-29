# Changelog

## 0.3.0

- **BREAKING**: 空 provider 与规范化后为 `unknown` 的 provider 一律跳过（`unknown_provider`），不再因 `include_providers` 为空或配置了 `other_proxy_url` 兜底而被写入 `proxy_url`
- **BREAKING**: 嵌套/路径形 ID 条目不再自动平铺保存（`nested_auth_source`）——此前 `nested/credential.json` 会被 basename 转换后在 auth 根目录创建同名副本；目录穿越 ID 同样拒绝
- **BREAKING**: 参与自动同步的条目必须具有可核实的文件来源元数据（`source=file` 且 backing path 非空，`invalid_auth_source`）；缺少元数据的旧宿主条目将跳过。`auth.get` 返回的索引/路径/名称与列表不一致时跳过（`source_mismatch`），返回名不安全时跳过（`unsafe_save_name`）；插件侧不再自动补 `.json` 扩展名或做 basename 转换
- 安全拒绝全部计入 `skipped` 并输出稳定脱敏日志，不修改源 JSON、不创建新文件、不更新 `lastWritten` / `write_backoff` 状态；非空自定义 provider 具有安全根目录文件来源时，`proxy_by_type` / `other_proxy_url` / 旧链路行为不变
- 升级观察: 正常根目录凭证每轮仍应出现 `bound` / `unchanged` 日志；若大量条目以 `invalid_auth_source` 跳过，说明宿主 `auth.list` 未返回来源元数据；嵌套凭证如需继续同步，需宿主提供原位相对路径保存能力（本版本不支持嵌套原位保存，也不会清理旧版本已写入的字段或文件）
- 回滚边界: 直接回退到上一插件二进制即可恢复旧行为；回滚不会自动清除新版本已写入的 `proxy_url` 或已创建的文件，执行前请自行备份相关配置与 auth 文件

## 0.2.4

- 修复: 热升级/重载后旧版本实例未停止, 新旧两个同步循环以不同配置互相覆写同一凭证的 `proxy_url`。新增单活实例租约: 每个实例启动时生成随机实例 ID 并记日志, 同步循环启动时写入租约文件 (`lease_file`, 默认 `plugins/data/cpa-resin-sticky-bind/instance.lease`, 相对 CPA 工作目录), 最新声明者为准; 发现租约被其他实例持有的旧实例记录 warn 并停止同步。租约文件不可读写时放行 (不影响同步)
- 修复: `write_backoff` 不再永久生效——连续退让 10 轮后重试写入一次; 首次退让输出 warn, 包含凭证名与脱敏后的现值/目标值; 配置变化时清空写入历史与退让计数

## 0.2.3

- 修复: 账号只产出 ASCII（非 ASCII 字符折叠 + 确定性 hash 后缀保唯一）——auth_id 回退到中文文件名时不再生成含裸中文 userinfo 的 `proxy_url`（Go `url.Parse` 判非法, Lamplighter 等消费方报 "proxy_url 无效"）
- 修复: 无限重绑循环——比较逻辑容忍"裸非 ASCII 旧绑定 vs 转义后目标"（视为同一逻辑地址）; 新增收敛保护, 同一目标写过后仍未落盘则自动 backoff 跳过, 防止外部回写导致的每轮重写风暴
- 修复: 日志令牌泄漏——`RedactProxyURL` / `RedactTypedProxyURL` 在 URL 无法解析时按结构掩码处理, 绝不回显原始凭据
- 新增: 每轮同步输出配置摘要日志（strategy / rebind / 行数）, 便于现场核对页面保存的配置是否到达插件

## 0.2.2

- 修复: `{account}` 替换未做 URL 转义, 非 ASCII 账号（auth_id 回退到中文文件名）写入的 `proxy_url` 含裸中文 userinfo, `url.Parse` 判为非法, 导致 Lamplighter 等消费方报 "proxy_url 无效"。现按 userinfo 规则（与 `url.UserPassword` 一致）对替换值百分号转义, 代理拨号方解码后行为与 0.1.x 相同; 已损坏的绑定在 `rebind_on_change` 开启时自动自愈

## 0.2.1

- 粘性判定改为 `{account}` 占位符约定: 代理地址中包含 `{account}` 即为账号级粘性（按 Account 策略逐凭证替换）; 不包含则整类凭证共用、原样直连——Resin 与普通供应商代理可按类型自由混用
- 移除 `sticky_by_type` / `expand_sticky_account`（被占位符约定取代）与 `proxy_token`（令牌直接内联在各行 URL 中）
- 管理页"运行状态"改为可编辑"基本设置"面板: 总开关 / Account 策略（下拉）/ 同步间隔 / 改代理自动跟随均可直接修改; 全局代理入口字段移除, "other" 行即全局兜底
- `rebind_on_change`（默认关闭）: 开启后改动代理会自动重写该类型已绑定凭证; 关闭时保持 v0.1 行为（只写空 `proxy_url`）
- 弃用旧链路（`resin_proxy_url` + 平台解析）: 仅在 `other_proxy_url` 为空时兜底, 仅为兼容 v0.1 配置保留
- 页面保存走 CPA 管理 API `PATCH /v0/management/plugins/:id/config`（复用管理面板密钥, 服务端渲染恒脱敏）

## 0.2.0

- 按凭证类型的代理配置: 新增 `proxy_by_type`（每类型完整代理 URL）、`other_proxy_url`（未匹配类型兜底）
- Resin 粘性写法: 每行用户名不含点时自动按凭证补全 `平台.账号`；含点视为完整身份整类共用；`sticky_by_type` 可按行关闭（普通代理）
- 解析优先级: `proxy_by_type[type]` → `other_proxy_url` → 旧链路 `resin_proxy_url` + 平台解析（v0.1 配置完全兼容）
- `rebind_on_change`（默认关闭）: 开启后改动代理会自动重写该类型已绑定凭证; 关闭时保持 v0.1 行为（只写空 `proxy_url`）
- 管理页面重做: 纯中文表单、浅色/深色主题（跟随系统 + 手动切换）、运行时类型发现（内置 CPA 类型 ∪ `host.auth.list` 实际类型 ∪ other 兜底）、凭证计数
- 页面保存走 CPA 管理 API `PATCH /v0/management/plugins/:id/config`（复用管理面板密钥，页面渲染始终脱敏令牌）
- 旧 `resin_proxy_url` 无令牌时不再阻断同步（仅禁用回退链路）
- 本地构建 SDK checkout 迁移到 `tmp/`（已 gitignore），`scripts/build-local.sh` 支持 `CPA_SRC` 覆盖

## 0.1.2

- 修复状态页 404: 接受 host 传入的完整 resource 路径
- 同时注册 Resources 与 legacy GET+Menu 路由

## 0.1.1

- 修复: CPA 要求至少一种 capability, 注册空 capabilities 导致 `invalid metadata or no capabilities`
- 声明 `management_api` 并提供状态页 / 手动 sync
- 支持 `socks5h://<token>@host:port` (token 写在 username)

## 0.1.0

- 首个可用版本
- Scheduler 风格周期对账: `host.auth.list` / `get` / `save`
- 完整 `resin_proxy_url` 配置 + `proxy_token_env`
- Account 策略: `auth_id` / `email` / `sub` / `filename`
- Platform: 全局默认 + provider / auth_id 覆盖
- 默认不覆盖已有 `proxy_url`
- token 脱敏日志
- 插件商店 `registry.json` 与多架构 CI 发版
