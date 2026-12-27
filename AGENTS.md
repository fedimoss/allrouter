# AGENTS.md — allrouter 协作指南与提交记录

本文件记录 allrouter 从提交 `ca1abbb45fb485fb233e4c1f81efbee0fbfbb56b` 开始的提交内容与当前约束，供后续 AI/开发者快速了解仓库状态。

- **仓库**：allrouter（`github.com/QuantumNous/new-api`，保留上游模块路径）
- **上游参考**：`D:\git\gitee.com\new-api`
- **当前主分支**：`main`
- **当前 HEAD**：`694d4991`（关闭 setup）
- **记录基线提交**：`ca1abbb45fb485fb233e4c1f81efbee0fbfbb56b`
- **通用开发约定**：以 `CLAUDE.md` 为准（JSON 包装、三数据库兼容、受保护标识、Relay DTO 零值、计费表达式等）。

---

## 一、提交历史（从 ca1abbb4 开始）

### 1. `ca1abbb4` — 合并上游,接入 relaykit 实现协议转换

**时间**：2026-12-26  
**目标**：合并上游协议转换能力，将 relaykit 作为本地独立模块接入宿主，替换/收敛旧跨协议转换路径。

**主要改动**：
- 升级到 Go 1.27 并同步上游依赖版本（当前关键版本：Gin 1.13.0、GORM 1.31.2、webauthn 0.18.2、waffo-pancake SDK 0.21.0、relaykit v0.3.8）；更新 `Dockerfile`、`Dockerfile.dev`。
- 新增本地独立模块 `relaykit/`（自带 `go.mod`）：
  - `relaykit/dto`：OpenAI/Claude/Gemini 请求、响应、usage、billing、channel settings、零值测试；
  - `relaykit/relayconvert`：`oai_chat`、`oai_responses`、`claude_messages`、`gemini_chat` 之间的同步/流式/工具调用/媒体/推理与 citations 转换；
  - `relaykit/match`、`relaykit/reasonmap`、`relayconvert/convmeta` 等支持包。
- 宿主 relay 层接入：
  - 新增 `relay/common/relaykit_meta.go`，扩展 `relay/common/relay_info.go`；
  - Claude 渠道新增 `relay/channel/claude/relay_responses.go`，调整 `adaptor.go`、`relay-claude.go`，支持 Responses 与 Claude Messages 互转；
  - Gemini 渠道新增 `relay/channel/gemini/relay_responses.go`，调整 `adaptor.go`、`relay-gemini.go`；
  - OpenAI 渠道新增 `relay/channel/openai/responses_via_chat.go`，重构 `chat_via_responses.go`、`helper.go`、`relay-openai.go`；
  - 更新 `relay/responses_handler.go`、`relay/chat_completions_via_responses.go` 以及 `responseschat`、`vertex`、`zhipu_4v`、`aws` 等适配器；
  - 新增 `relay/cross_protocol_test.go` 及 Claude/Gemini/OpenAI 转换测试。
- 依赖升级适配：`controller/passkey.go` 适配 webauthn 新接口。

**明确未迁移范围**：
- AdvancedCustom 渠道、Responses WebSocket、插件生态、新渠道类型、新前端及对应配置项。
- 保持现有 allrouter 多租户、服务商、计费、支付和经典前端结构。

---

### 2. `b0fe666a` — 修复上游已知的bug,不改动数据库

**时间**：2026-12-26  
**目标**：合并一批上游安全、错误处理、流式计费和渠道安全修复，不新增/修改数据库字段或自动迁移逻辑。

**主要改动**：
1. **构建/CI 环境**
   - `.github/workflows/release.yml`、`.github/workflows/electron-build.yml` 改为从 `go.mod` 读取 Go 版本；
   - `Dockerfile.dev` 更新到 Go 1.27.5 Alpine。
2. **关闭启动期自动迁移**
   - `model/main.go`：`migrateDB()`、`migrateLOGDB()` 直接返回 `nil`，启动期不再执行 GORM AutoMigrate；
   - `model/wechat_official_config.go`：保留安全增量迁移辅助函数（只创建缺失表/列/索引，不自动 DROP CONSTRAINT），但启动流程不再调用；
   - 部署/升级需手动执行 `docs/sql/allrouter.sql` 及对应 SQL。
3. **GORM 1.31.2 兼容**
   - `model/log.go`：`sumUsageStats`、`SumAdminCallUsedQuota`、`SumProviderUserUsedQuota` 因新版 `Scan` 会先清零目标结构体，改用独立 `quotaStat` 避免两个查询互相覆盖；
   - 适配升级后的依赖接口。
4. **渠道配置安全**
   - 新增 `controller/channel_security.go`：
     - 非 root 用户查看渠道时不返回完整 Key、Header/Param Override 和敏感连接配置；
     - 非 root 用户不能修改敏感渠道配置；
     - 渠道列表使用只读投影，避免读取时触发隐式修复写库；
     - 短 Key 预览统一脱敏。
   - 更新 `controller/channel.go`、`controller/channel_upstream_update.go`、`model/channel_cache.go` 及测试。
5. **错误信息脱敏**
   - 新增 `common/error_fields.go`，将网络/传输错误替换为稳定公开文案，并清理日志/任务记录中的诊断字段；
   - `types/error.go` 增加 `ErrOptionWithClientDetail` / `ForClient()`，隔离服务端诊断与客户端展示；
   - `controller/relay.go`、流式错误输出、媒体输入 token 估算等路径使用客户端安全错误；
   - 移除 `relay/channel/api_request_test.go` 中依赖已删除内部符号的过时测试。
6. **Relay/协议转换稳定性修复**
   - Claude 流式：`relay/channel/claude/relay-claude.go`、`relay_responses.go` 增加多段 thinking、`message_stop`、Gemini 兼容跳过、按已交付输出计费/重试、错误帧处理；
   - OpenAI：`helper.go`、`relay-openai.go`、`chat_via_responses.go` 处理 Claude 格式、流式错误、首响应、终帧补齐、工具调用与推理内容去重；
   - Gemini/AWS：`relay/gemini_handler.go`、`relay/channel/aws/relay-aws.go` 处理内联媒体、Base64、流式错误与用量；
   - `relay/common/stream_status.go`、`relay/common/relay_info.go`、`relay/helper/stream_scanner.go` 统一流状态与首响应判断；
   - `service/file_service.go`、`service/image.go`、`service/token_counter.go` 增加 Base64/媒体输入校验与错误分类；
   - 新增测试：`claude_stream_compat_test.go`、`claude_message_framing_test.go`、`stream_first_response_test.go`、`responses_stream_error_test.go`、`gemini_inline_media_test.go`、`file_service_base64_test.go`、`channel_cache_safety_test.go`、`channel_security*_test.go`、`relaykit_bridge_security_test.go` 等。
7. **日志展示**
   - `formatUserLogs` 对错误/退款日志内容及 `Other` 诊断字段做公开脱敏。

---

### 3. `694d4991` — 关闭 setup

**时间**：2026-12-27  
**目标**：数据库和管理员账号由部署流程预创建，禁止匿名 `/api/setup` 初始化或创建 root 账号。

**主要改动**：
- `controller/setup.go`：
  - 移除 `SetupRequest` 和原有 root 创建、选项写入逻辑；
  - `PostSetup` 固定返回 `403` 与 `{"success":false,"message":"系统初始化接口已禁用"}`；
  - `GetSetup` 保留只读状态查询。
- 新增 `controller/setup_test.go`，验证 `POST /api/setup` 返回 403。
- `/api/setup` 路由保留，但 POST 已不可用。

---

## 二、当前关键约束

1. **不改数据库/自动迁移**：启动期 GORM AutoMigrate 已禁用；新增字段或表结构需部署方手动执行 SQL，不能在应用启动时自动迁移。
2. **保持依赖版本**：不要降级 Go 1.27、GORM 1.31.2、webauthn 0.18.2、waffo-pancake SDK 0.21.0 等；需要适配时改代码而不是降依赖。
3. **多数据库兼容**：所有数据库代码必须同时兼容 SQLite、MySQL >= 5.7.8、PostgreSQL >= 9.6；优先 GORM，原始 SQL 注意列引用和布尔值差异。
4. **JSON 统一走 `common/json.go`**：业务代码使用 `common.Marshal/Unmarshal/UnmarshalJsonStr/DecodeJson/GetJsonType`，不要直接调用 `encoding/json` 的序列化函数。
5. **受保护标识**：不得修改/删除 `new-api`、`QuantumNous` 相关名称、模块路径、版权和归属信息。
6. **Relay 请求 DTO 零值**：可选标量字段使用指针 + `omitempty`，区分“未传”和“显式传 0/false”。
7. **relaykit 为本地独立模块**：修改 relaykit 后需在 `relaykit/` 目录使用 `GOWORK=off` 跑其测试。
8. **协议转换范围**：当前仅接入 relaykit 协议转换能力；AdvancedCustom、Responses WebSocket、插件生态、新渠道和新前端未迁移，除非明确要求。
9. **初始化接口**：`POST /api/setup` 保持禁用（403），不要恢复匿名初始化 root 账号逻辑。
10. **旧前端**：仓库 `web/src` 是当前维护的经典前端；修改前端后需要重新构建部署，不能只更新后端。

---

## 三、推荐验证命令

```bash
# 后端常规测试
go test ./common ./model ./service ./controller ./middleware ./router -count=1

# Relay 相关测试
go test ./relay ./relay/channel ./relay/channel/aws ./relay/channel/gemini ./relay/channel/openai ./relay/channel/task/... ./relay/common -count=1

# relaykit 独立模块
cd relaykit && GOWORK=off go test ./... -count=1

# 构建检查（根包 embed 前端 dist 时，仅检查受影响包）
go build ./common ./model ./service ./controller ./middleware ./router ./relay/... ./dto ./types ./setting/... ./pkg/...
```

**已知基线注意点**：
- `relay/channel/claude` 中 3 个旧的 `RequestOpenAI2ClaudeMessage` 单测对应已被 relaykit 替换的旧路径，属于基线已知失败。
- 测试可能生成 `relay/docs`，提交前清理。
- 根包 `go build ./...` 可能依赖前端 `web/dist` 嵌入产物，纯后端验证使用上面的包列表。

---

## 四、后续需要从上游合并的 Bug 修复

以下按上游 `D:\git\gitee.com\new-api` 的修复提交整理，均已核对**当前分支尚未包含或仅部分包含**。合并前应结合 allrouter 的多租户、服务商、经典前端、自定义支付/计费语义逐项适配并补充测试，不要直接整段覆盖。

> 背景：`0fb8bc033`、`eacc5ef50`、`e608ed091`、`cfa2d8fc3`、`11976406b`、`1e7d0932f` 六项此前实现过但已随代码还原，当前分支均不存在。

### 4.1 优先合并（不改数据库，改动相对集中）

| 上游提交 | 标题 | 当前问题 / 合并注意点 |
|---|---|---|
| `0fb8bc033` | fix(release): 修复 Linux amd64 发布包在无 AVX 的 CPU 上启动崩溃 (#8732) | Linux amd64 构建需要 `CGO_ENABLED=0`、`GOAMD64=v1`，并去除不兼容的静态链接参数；发布流程加 `qemu-x86_64 -cpu Westmere` 启动检查。 |
| `eacc5ef50` | fix(billing): apply the configured per-request price to audio usage (#8760) | 当前 `service/quota.go` 的音频按次结算只在 `MainSiteDiscount.Active()` 时写入 `ModelPrice`，导致配置的单次价格未生效；需保证预扣/结算/日志都使用配置价。 |
| `e608ed091` | fix(pancake): retry paid webhooks when order lookup fails (#8775) | 当前订单查询把“记录不存在”和数据库错误混在一起，数据库故障被当作 200 成功确认导致漏单；需区分 `gorm.ErrRecordNotFound` 与真实 DB 错误，后者返回可重试状态。 |
| `cfa2d8fc3` | fix(topup): unify credited quota calculation and stop scaling Creem amount (#8513) | 当前 `model/topup.go` 的 `GetQuotaToAdd` 仍分散计算且会截断/重复缩放，需统一到严格校验的入账额度函数（拒绝 NaN/Inf、越界、非法状态），同时保留 allrouter 现有 Epay/Waffo/Crypto 等自定义金额语义。 |
| `11976406b` | fix(topup): align payment quotes and order amounts across providers (#8784) | 当前各支付渠道报价/订单金额与 Stripe Checkout 数量存在取整偏差（TOKENS 模式尤为明显）；上游依赖 `73d610e31`/`ba83a025c` 的字段，若不改库需在现有字段上做兼容适配并加报价一致性测试。 |
| `1e7d0932f` | fix(auth): gate account emails and prevent email enumeration | 当前认证/邮箱/验证码路径仍存在开关快照不一致、邮箱枚举、Turnstile 会话缓存/无超时、SMTP 无超时等问题；需同步改进同时适配 allrouter 的服务商隔离邮件与经典前端（Turnstile 失败后重置组件），并补异步投递测试。 |
| `ad1988f70` | fix(stripe): retry failed payment fulfillment without duplicate credits (#8766) | 当前 `Recharge` 已有成功状态幂等，但 Stripe webhook 对所有错误统一返回 500，永久错误会被反复重试且错误分类丢失；需把“可重试故障”返回 503、永久无效订单确认 200，并确保重投不重复加额/不重复写审计日志。 |
| `b373c5fee` | fix(billing): settle Imagen and Jimeng charges by delivered images (#8774) | 当前 `GeminiImageHandler` 按预测列表长度、Jimeng 按响应数组长度计数，空载荷/过滤结果会多扣；按实际返回图片数结算。顺带修正 `relay/channel/jimeng/image.go` 直接使用 `encoding/json` 的问题，改用 `common.Marshal/Unmarshal`。 |
| `97eef98d8` | fix(billing): honor OpenAI Responses tool_usage web search counts (#8511) | 当前仓库缺少 `relay/channel/openai/web_search.go` 的精确计数逻辑，Responses 的 `tool_usage.web_search.num_requests` 可能被忽略或按条目误计；需合并精确整数解析、版本映射和回退计数并加计费测试。 |

### 4.2 需要数据库变更或架构配套（先做方案决策）

| 上游提交 | 标题 | 依赖 / 说明 |
|---|---|---|
| `73d610e31` | fix(topup): preserve exact token credits across checkout and manual fulfillment (#8765) | 上游在 `topups` 表新增 `credit_quota`、`fractional_units` 字段保存下单时精确额度；这是 `11976406b` 和 `ba83a025c` 的前置。若坚持不改库，需要设计不依赖新字段的兼容方案（并接受旧字段复用/精度限制），否则应准备手动迁移 SQL。 |
| `ba83a025c` | fix(stripe): align Checkout charges with discounts and token quantities (#8767) | 依赖 `73d610e31`，并新增 `checkout_money` 字段区分展示/结算金额；修复 Stripe 折扣、分组倍率取整、分数令牌数量以及 fulfillment 关闭时的新订单拒绝。allrouter 当前 Stripe 已有自定义 face-value 逻辑，需在保留现有汇率/套餐逻辑的前提下适配。 |
| `7ff301fbe` | fix(auth): 绑定与登录共用一次性验证码校验 (#8734) | 当前 `model/twofa.go` 仅用 `ValidateTOTPCode` 校验，同一 30 秒时间步的 TOTP 可被重复用于登录/启用/禁用/重置备用码。上游新增 `twofas.last_used_step` 字段做数据库条件更新，原子消费时间步；不改库则需设计等价的共享单次消费机制（推荐按上游加字段并准备手动迁移 SQL）。 |
| `ecb04deef` | fix(billing): 防止结算时钱包或订阅已扣款但令牌未更新 (#8733) | 上游依赖 `model/quota_reserve.go`、`model/quota_settlement.go` 等较新结算模块，当前 allrouter 不存在这些文件；需针对现有 `BillingSession`/`FundingSource` 自定义计费链评估“资金与令牌同事务结算、提交结果不明时禁止重扣”。 |
| `850ada42c` | fix(billing): reject wallet reservations based on stale Redis balances (#8761) | 同属上述新结算架构，修复多实例/批量模式下使用过期 Redis 余额预扣导致超扣。不能直接 cherry-pick，需先梳理 allrouter 当前 Redis 用户额度缓存与批量写入链路。 |
| `464c58998` | fix(notify): track settled wallet balance for low-quota reminders (#8537) | 当前低额度提醒使用请求开始时的 `relayInfo.UserQuota` 估算，批量写入/并发场景可能不准确；上游新增 `model/quota_reminder.go` 跟踪已结算余额，需按 allrouter 的 `service/quota.go`/通知链适配。 |
| `81ccb574d` | fix(billing): 按 Gemini 原生响应中的成品图数量结算 (#8736) | 上游引入 `EstimatedImageCount`、`UpdateImageCount`、`RequestedImageCount` 等阶梯计费图片计数基础设施，当前 allrouter 未完整具备；需连同 `fe1d2e19c` 一起评估，补原生请求按成品图结算、跳过思考草图和空载荷、流式缺少结束信号不下调预扣。 |
| `fe1d2e19c` | fix(gemini): preserve reserved image charges on client disconnect (#8759) | `81ccb574d` 的后续修复：区分客户端断开与上游正常结束，提前断开时保留已预扣图片费用并结算额外已返回图片。需与 `81ccb574d` 一并合并。 |

### 4.3 大范围/停机与账务一致性专项（单独排期）

| 上游提交 | 标题 | 说明 |
|---|---|---|
| `3ed5604e3` | fix(accounting): isolate failed batch writes and drain pending charges on shutdown (#8782) | 当前 `model/utils.go` 批量更新无停机排空、单条失败可能影响整批；需合并批量写入隔离、失败重试和退出前落盘，改动较大。 |
| `8f7a9d3f3` | fix(accounting): drain pending batch updates before shutdown (#7658) | 上述停机排空的前置/配套提交，涉及 `main.go` 优雅退出、`model/utils.go`、`service/billing_session.go` 等多处，需要完整回归。 |
| `cf85b18b4` | fix(dashboard): bound shutdown and cancel pending dashboard writes (#8801) | 仪表盘统计异步写数据库没有超时/取消，退出时可能阻塞或丢数据；涉及 `main.go`、`model/usedata.go`。 |
| `d59561fd6` | fix(billing): settle failed generations using upstream usage | 大范围跨渠道修复（Claude/Gemini/OpenAI/Cohere/Dify/Ollama/xAI 等），处理上游已返回 usage/部分输出后失败时的结算；`b0fe666a` 已覆盖部分流式交付计费，需逐渠道比对后拆分合并。 |

### 4.4 已核对无需重复合并的上游项

- `69b6fd004` 渠道敏感配置隐藏/权限：当前已有 `controller/channel_security.go` 及测试（`b0fe666a` 定制适配）。
- `712452ffe`、`48b80d5d8` Base64 变体与 Gemini inline Base64 规范化：当前 `service/file_service.go` 的 `decodeBase64Variant`/`NormalizeBase64Data` 与 `relay/gemini_handler.go` 已包含。
- `db1ea6e96` 个人日志统计按登录用户 ID 隔离：当前 `controller/log.go` 的 `GetLogsSelfStat` 已使用 `c.GetInt("id")` 与 `model.SumUserUsedQuota`。
- `caedc72f9` 订阅退款事务原子性：当前 `model/subscription.go` 已有 `refundSubscriptionPreConsumeTx` 单事务加锁实现，合并新改动前先对照差异。
- 2026-12-25 前后的 relaykit/Relay 协议转换修复已随 `ca1abbb4`/`b0fe666a` 同步；后续若上游继续更新 relaykit，按独立模块方式同步并跑 `relaykit` 测试。

### 4.5 其他已知事项

- 发布/Electron 工作流里版本注入仍写作 `-X 'new-api/common.Version=...'`，与模块实际路径 `github.com/QuantumNous/new-api` 不一致，版本号可能仍显示 `v0.0.0`；后续可改为完整导入路径。
- 当前启动期 AutoMigrate 已关闭；任何新增字段/索引的修复都必须同时提供 SQLite、MySQL、PostgreSQL 手动迁移 SQL，并在部署文档中说明执行顺序。
