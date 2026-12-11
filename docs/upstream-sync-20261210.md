# 官方代码增量合并阶段报告
## 当前进度
2026-12-11 已完成一批通过兼容性审查的官方更新移植，改动保存在当前 `main` 工作区中，未创建提交。官方最终差异已完成模块级兼容性筛选；涉及既有业务行为的更新保留当前实现并单独标为暂缓。生产环境集成仍待验证。本报告只记录实际完成及测试覆盖范围。
## 官方版本和范围
| 项目 | 版本或数量 |
| --- | --- |
| 合并前当前项目 HEAD | `5b5df8bdd05b0fdd1afe4a228502a56fa471c820` |
| 共同祖先 | `b9bc6f0e21fb3b87267475912fc7c31fa0494d6e`，2026-05-22 |
| 前一轮官方 main HEAD | `7572c75985e9b30d17d2a162e7acf17b256bbb16`，2026-12-09 |
| 本轮获取的最新官方 main HEAD | `bdad0460966bd8f20c3931d6d2b04f7f602b450a`，2026-12-10 |
| 官方祖先之后的提交 | 980 个，其中 949 个非合并提交 |
| 本报告可匹配到快照的官方 commit 来源 | 66 个，883 个非合并提交未在本报告中逐项匹配 |
| 当前项目祖先之后的提交 | 813 个 |
| 本轮移植来源 | 继续增补 Gemini 4 thinking level、Playground 长文本换行、渠道级 TLS opt-in、Kling 4.0 比例和 xAI token 明细 |
| 前一快照本地引用 | `upstream/quantumnous-main-20261210` |
| 最新官方快照本地引用 | `upstream/quantumnous-main-20261210-latest`，本轮远端连接失败，未能刷新快照 |
| 合并前版本本地引用 | `backup/pre-upstream-sync-20261210` |
此前已通过 GitHub API 和 Git fetch 取得记录中的官方 HEAD。当前重新访问 GitHub 超时，本轮沿用该固定快照继续审查。前端实际使用 `web/src` 下的 React 18、Semi Design 和 Vite，本次根据实际代码结构适配。官方涉及 React 19、前端结构迁移、relaykit 和插件体系的大量更新仍需单独评估。
2026-12-11 追加审查：固定快照相对共同祖先共有 949 个非合并提交。将报告中记录的短哈希与该提交集匹配，66 个提交有逐项来源记录，883 个尚未在报告中逐项匹配。这个差额表示待核对提交的上限，不等于 883 个确定可移植的更新，也不表示它们全部缺失，部分更新可能已由当前项目实现、后续提交覆盖或因业务行为差异而暂缓。再次执行 `git ls-remote` 失败并返回连接重置，无法确认 2026-12-10 固定快照之后是否已有官方更新。
## 已移植更新
本轮复核后，DeepSeek role、Gemini embedding 计费取值、Vertex access token 缓存替换、手动禁用渠道状态保护、Redis 取消状态码、OpenAI 首响应计时 predicate、footer HTML sanitizer、Cloudflare embedding 响应转换和 Ali 响应格式优先级等会改变现有运行语义的移植已撤回。相应官方更新列为暂缓。
此前 6 项更新的验证和保护说明见下文。之后新增的兼容部分如下。
- `0f9f668c6` 请求 zstd 解压，复用现有 zstd 依赖，保持原请求大小限制、错误响应和请求体关闭行为。
- `2cf177ac4` 增加 copier 对嵌套 `json.RawMessage` 的深复制，保留 nil、显式空值、0 和 false 语义。
- `0d0d396f4` 改写未完成任务状态查询以使用状态范围条件，同时保留 H3 放大继续轮询、生成任务调度排除条件、NULL 语义、排序和分页。
- `718a4e7f9` 增加 Vertex AI 的 us/eu 专属 API 主机，保留 global、普通 region 和自定义代理 base URL。
- `8b41defbe` 仅登记 Gemini GA 图像模型名称，沿用已有管理员 allowlist 控制启用。当前默认配置未被修改。
- `0c2af9780` 让 SSE data replacer 传播写入错误，保留原同步机制和成功帧格式。
- `4193734a2` 将 Gin 访问日志和 panic 恢复输出接入当前日志轮换 writer，保留原 panic 响应与客户端行为。
- `08f88d25e` 增加 Tencent TokenHub 单 key 分发路径。旧 TC3/多段 key 分发保持原有适配器、鉴权和调用方式。
- `6eb6f35ed` 为 PostgreSQL 返回 JSON string 的读取增加兼容，只更改 Scanner 输入，不改数据库列、迁移或 Value 写入类型。
- `876903a8e` 为火山引擎模型发现增加 404 后的 `/api/v3/models` fallback，同时保留原代理路径、请求头和 special-base 路由。其他错误状态不重试。
- `0c7aceb83` 增加 Claude Opus 4.8 的请求模型名称和 AWS Bedrock、Vertex 映射，并扩展原有 thinking/effort 转换条件。新模型价格配置未按 4.7 费率推定，待核价。
- `3374f251e` 增加 GPT Image 2.6 的 complexity、markup、svg、frame_count 和 frame_duration_ms JSON 转发，以及 multipart markup 文件转发。新字段仅由相应模型转发，旧模型的未知字段过滤与 mask、image[] 行为保留。
- `49271d2d8` 将 Claude safeguards 作为 RawMessage 从 Claude 客户端请求传至 Bedrock，其他 Claude 转换渠道不转发该 Bedrock 专属字段。
- `767a82b87` 合并所有 Anthropic beta 请求头行，并传递 thinking.block_binding，保留单行、渠道 header 设置和 effort 后缀处理。Bedrock beta 仍由现有运行时 header 覆盖优先规则控制。
- `55515dbae` 修复裸 `[DONE]` 标记处理，并保留本项目上游流错误识别和精确 marker 行为。
- 最新 tip `bdad04609` 的高级自定义渠道原生 Gemini 流 URL 修复已经检查。当前项目尚无官方高级自定义渠道转换器，本地原生 Gemini 和 Vertex 流式路径已使用各自现有实现，未将官方新增渠道体系带入。
- `30748c655` 访问日志查询凭据脱敏。只在日志格式化时隐藏 API key、token、secret、signature 等敏感查询值，普通查询参数仍可见；OAuth 回调隐藏整段查询。原始请求 URL 和 RequestURI 保持不变。测试覆盖常见及大小写/编码凭据键、畸形查询片段、普通参数、OAuth 查询隐藏和请求对象不变。[官方提交](https://github.com/QuantumNous/new-api/commit/30748c6558bc97de49ff74871cfec717e50f3322)
- `caa32a301` 移除 Claude SSE data 行内多余的换行符。沿用现有 `CustomEvent` 产生的帧分隔符，事件内容和顺序不变，避免多余空行。新增字节级测试验证完整帧输出。[官方提交](https://github.com/QuantumNous/new-api/commit/caa32a3012fad325b51c737f3d4c897671742a27)
- `45746eee4` 增加可选 HTTP/2 上游连接健康探测。新增环境变量默认关闭，未配置时三个现有 HTTP transport 完全保持原行为；启用后只设置 Go HTTP/2 transport 的 PING 参数，不改变请求参数、响应结构或下游 SSE 心跳。[官方提交](https://github.com/QuantumNous/new-api/commit/45746eee4de25ab1eb75d4b7fbb8de2199483ea)
- `bd6bb5301` 支持 `HOST` 环境变量指定监听地址。空值继续监听所有网卡，配置后只改变服务监听绑定和启动日志地址，端口、路由、请求参数、响应结构和业务逻辑不变。[官方提交](https://github.com/QuantumNous/new-api/commit/bd6bb53019fb7e21804b31ab7365c9b2097f4b6c)
- `34003e9c2` 稳定渠道亲和用量缓存测试的 key。使用 test name 和原子序号替换纳秒时钟值，避免 Windows 连续运行时缓存 key 碰撞。只改测试代码，不改生产逻辑。[官方提交](https://github.com/QuantumNous/new-api/commit/34003e9c2eed2c20e617f583fdfe54bf1bf42237)
- `811212067` 渠道状态原因提示允许任意位置换行。只调整长字符串在 tooltip 中的展示，短文本和渠道状态行为保持不变。[官方提交](https://github.com/QuantumNous/new-api/commit/8112120673bf593eb62e3a297dafca32a4605eb6)
- `a0bf6a8a4` 为 Vertex API-key 模式增加可选 Project ID。该值只在显式配置时加入 Gemini、Claude publisher URL 的项目/位置路径；留空仍使用现有 express-mode URL，自定义 Base URL、区域和 JSON 服务账号模式保持原处理。现有经典管理页增加 API-key 专属输入，并随 `settings` 保存，不要求用户迁移现有渠道。[官方提交](https://github.com/QuantumNous/new-api/commit/a0bf6a8a412764bc296a8e27cf8c4aaa3f3f0ed9)
- `ce8fc49e4` 的渠道标签事务修复。批量更新标签后，通过同一个 GORM 事务读取渠道，再重建能力记录。验证覆盖设置标签、清空标签、未选中渠道、渠道启停状态、优先级、权重、缓存失效及能力写入失败回滚。[官方提交](https://github.com/QuantumNous/new-api/commit/ce8fc49e4b1a874aa917dce4f1a8416c52ec8ec0)
- `76f7dafd2` 的音频扩展名大小写兼容。音频解析器按扩展名的小写值选择，未知扩展名的错误文本保留原始输入。验证 `.wav`、`.WAV`、`.Wav` 的时长解析、大写 MP3 的格式识别及未知扩展名错误兼容。[官方提交](https://github.com/QuantumNous/new-api/commit/76f7dafd2b82fc305533ce6a3065b3de2d338bae)
- `feefe09f2` 的 TLS 配置对象隔离部分。默认传输、模型同步、倍率同步，以及 HTTP、HTTPS、SOCKS5、SOCKS5H 代理客户端分别克隆 TLS 配置。当前项目的代理客户端缓存和连接管理继续参与调用。验证覆盖配置对象独立性、TLS 开关值和代理缓存复用。本提交中的 Waffo 商户校验改动另行评估。[官方提交](https://github.com/QuantumNous/new-api/commit/feefe09f2781429e039c3f7ba88da7f29492e98c)
- `fde819b05` 的匿名分组查询修复。公开分组接口仅为已认证的正数用户 ID 查询用户分组。验证匿名接口在用户数据库不可用时返回公开分组响应。[官方提交](https://github.com/QuantumNous/new-api/commit/fde819b05adfb057059f5efddf24b74fbdf97160)
- `f0c94957f` 的火山引擎上游模型发现。将渠道类型 45 加入本项目实际使用的共享模型发现集合，接入现有创建、编辑和模型映射选择入口。验证覆盖原有渠道集合，以及创建和编辑对应的后端处理入口，使用本地上游返回模型列表。官方 React 19 页面测试根据当前项目结构重新实现。[官方提交](https://github.com/QuantumNous/new-api/commit/f0c94957fda7c60da9d3a354875cfdf4e7a45e6a)
- `94b521664` Vertex API version opt-in：增加渠道级 `vertex_api_version` 设置，默认为现有 `v1`，显式设置 `v1beta1` 才切换 Gemini/Imagen 路径。Claude、Open Source、代理 base URL 逻辑不变，classic 前端可读写该设置。[官方提交](https://github.com/QuantumNous/new-api/commit/94b521664599d416fead8e57d8318717c0e29058)
- `52c173038` Gemini Argon 请求字段：为当前 Gemini DTO 增加 `continuationToken`、`mediaProcessing` 的 camelCase/snake_case 解码和原样上游序列化，不改变已有字段映射。[官方提交](https://github.com/QuantumNous/new-api/commit/52c173038e3551618ef7c62f2e4db62ca43a8f69)

- `c76452d22` Playground 输入框长文本换行：将 `break-all` 只应用于聊天输入框，允许无空格长文本换行，不影响视频及 URL 输入字段。[官方提交](https://github.com/QuantumNous/new-api/commit/c76452d22412be45eb708f2618748f7aac46703d)
- `669d77497`、`a85f7e844` Gemini 4 thinking level 映射：仅新增对 Gemini 4 family 的 thinking level 归一化。Argon 的 `xhigh`/`max` 映射为 `high`，Hydrogen/Neon 的 `xhigh`/`max` 保留为 `xhigh`，其他 Gemini family 的级别维持当前处理。OpenAI effort suffix、`-thinking`/`-nothinking` 别名分别按新模型支持的 level 转换，不再向这些模型发送不支持的 thinking budget。[官方提交](https://github.com/QuantumNous/new-api/commit/669d774976369e986f03b6e24fff1042f6f94832) [后续修正](https://github.com/QuantumNous/new-api/commit/a85f7e844d79e705d63d8a3ae38e05624861995)

- `c6741c36a` 渠道级 TLS 证书验证开关：加入 `tls_insecure_skip_verify` 可选设置，默认关闭；API 请求、图片/Gemini/Vertex 等模型发现、Codex 用量、视频/MJ 媒体代理、任务提交与轮询使用隔离的渠道级 transport。Vertex service account 和 OAuth 凭证交换继续使用默认证书验证，保留全局 `TLS_INSECURE_SKIP_VERIFY` 语义。classic 渠道编辑页添加开关。[官方提交](https://github.com/QuantumNous/new-api/commit/c6741c36a9a1a729554ad94ee99f21602a214a23)
- `ac1330c5c` Kling 4.0 支持 4:3 与 3:4 尺寸：在现有任务适配器中仅对 `kling-4.0` 映射 `1440x1080` 和 `1080x1440`。其他 Kling 型号和尺寸继续走原有比例映射。[官方提交](https://github.com/QuantumNous/new-api/commit/ac1330c5c86c3dccd560068706321050de15ea16)
- `651d5a213` xAI 流式用量明细：在已有 prompt、completion、total token 统计之外保留上游 prompt/completion token details，供现有 OpenAI 兼容响应和日志使用，不改变总量计算或计费入口。[官方提交](https://github.com/QuantumNous/new-api/commit/651d5a213fc81e7447e88cd35364695ee664bf09)

## 文件修改和原因
| 文件 | 修改原因 |
| `common/audio.go` | 按小写扩展名选择现有解析器 |
| `common/init.go` | 默认传输持有独立 TLS 配置对象 |
| `controller/group.go` | 匿名公开分组请求跳过用户分组读取 |
| `controller/model_sync.go` | 模型同步客户端克隆 TLS 配置 |
| `controller/ratio_sync.go` | 倍率同步客户端克隆 TLS 配置 |

| `model/channel.go` | 在渠道标签更新事务内读取新标签 |
| `service/http_client.go` | 默认及各类代理客户端克隆 TLS 配置，并隔离渠道级证书验证 opt-in transport |
| `dto/channel_settings.go`、`web/src/components/table/channels/modals/EditChannelModal.jsx` | 保存、展示渠道级 TLS 证书验证开关，默认关闭 |
| `controller/channel.go`、`controller/channel-billing.go`、`controller/channel_upstream_update.go`、`controller/codex_usage.go`、`controller/video_proxy.go` | 模型发现、渠道用量和媒体代理应用渠道 TLS 设置 |
| `relay/channel/api_request.go`、`relay/channel/aws/relay-aws.go`、`relay/channel/coze/relay-coze.go`、`relay/mjproxy_handler.go`、`relay/relay_task.go` | Relay、任务提交、渠道客户端和图片代理应用渠道 TLS 设置 |
| `relay/channel/task/*/adaptor.go`、`relay/channel/task/taskcommon/helpers.go`、`service/task_polling.go` | 任务渠道提交/轮询复用创建任务时的渠道 TLS 设置 |
| `service/http_client_tls_test.go`、`controller/channel_tls_option_test.go` | 验证默认校验、显式 opt-in 和代理客户端缓存隔离 |
| `web/src/constants/channel.constants.js` | 为现有模型发现入口增加火山引擎支持 |
| `common/copy.go`、`common/custom-event.go`、`common/sys_log.go`、`main.go` | RawMessage 深拷贝、SSE 写错误传播和日志轮换接入 |
| `middleware/gzip.go`、`middleware/logger.go` | zstd 请求解压、日志轮换 writer 和访问日志凭据脱敏 |
| `model/main.go`、`model/task.go`、`model/channel.go` | JSON Scanner 类型兼容、状态范围查询和事务内标签读取 |
| `controller/channel.go`、`controller/channel-billing.go`、`controller/channel_upstream_update.go` | 火山引擎模型发现 404 fallback 与响应状态识别 |
| `dto/claude.go`、`dto/openai_image.go`、`relay/claude_handler.go`、`relay/channel/claude/*`、`relay/channel/aws/*`、`relay/channel/vertex/adaptor.go` | 新模型适配、Anthropic beta 与 thinking 字段以及 Bedrock safeguards |
| `relay/helper/stream_scanner.go`、`relay/helper/common.go` | 裸终止标志兼容和 Claude SSE 帧分隔 |
| `relay/common/relay_utils.go` | 日志 URL 凭据脱敏 |
| `model/channel.go` | 在渠道标签事务中重建能力记录 |
| `relay/common/override.go` | 缓存参数覆盖中的已编译正则，限制为 256 个 LRU 项以避免请求模式无限增长，保留原正则引擎、验证顺序和替换结果 |
| `dto/channel_settings.go`、`relay/channel/vertex/adaptor.go`、`web/src/components/table/channels/modals/EditChannelModal.jsx` | Vertex API-key Project ID 和可选 API version 设置、URL 组装和 classic 管理页保存 |
| `relay/channel/gemini/relay-gemini.go` | Gemini 4 thinkingLevel 及新模型 thinking suffix/budget 兼容 |
| `relay/channel/task/kling/adaptor.go`、`relay/channel/task/kling/aspect_ratio_test.go` | Kling 4.0 专属新增 4:3、3:4 尺寸映射并验证其他模型比例兼容 |
| `relay/channel/xai/text.go` | 保留 xAI 流式响应的输入和输出 token 明细，保持原总 token 计算 |
| `web/src/pages/Playground/playground-v2.css` | Playground chat 输入框长文本换行 |
| `dto/gemini.go` | Gemini continuationToken 和 mediaProcessing 输入字段兼容 |
| `dto/gemini_argon_fields_compat_test.go` | 验证 Gemini 新字段 camelCase/snake_case 输入及序列化 |
| `common/constants.go`、`common/init.go`、`service/http_client.go`、`.env.example` | 可选 HTTP/2 上游健康探测配置，默认关闭 |
| `main.go`、`common/sys_log.go`、`.env.example` | HOST 监听地址支持，空值保持原有监听行为；启动日志函数保留旧的单 port 调用兼容性 |
| `service/channel_affinity_usage_cache_test.go` | 用 test name 加原子序号隔离缓存测试 key，避免反复运行碰撞 |
| `web/src/components/table/channels/ChannelsColumnDefs.jsx` | 自动禁用原因 tooltip 对长字符串启用任意位置换行 |
| `relay/channel/tencent/dispatch.go`、`relay/relay_adaptor.go`、`relay/common/relay_info.go` | TokenHub 单 key 路由和流选项兼容 |
| `common/audio_case_test.go` | 移植官方音频扩展名回归测试 |
| `controller/channel_volcengine_discovery_test.go` | 验证创建和编辑的模型发现处理入口 |
| `controller/group_public_test.go` | 验证匿名公开分组接口 |
| `model/channel_tag_transaction_test.go` | 验证标签与能力一致性、缓存失效及事务回滚 |
| `service/http_client_tls_test.go` | 验证直接连接及代理客户端的 TLS 配置隔离 |
| `web/src/constants/channel.constants.test.js` | 验证火山引擎和全部原有模型发现渠道类型 |
| `controller/channel_volcengine_fallback_test.go` | 覆盖原路径成功、404 fallback、特殊 base、鉴权头和其他状态 |
| `relay/channel/openai/image_26_compat_test.go` | 覆盖 Image 2.6 JSON 零值/null、旧模型过滤、multipart markup、mask 和 image[] |
| `relay/common/relay_utils_log_test.go`、`middleware/logger_sanitize_test.go` | 验证访问日志 query 凭据脱敏、普通参数保留、OAuth 查询隐藏以及请求 URL 不变 |
| `relay/helper/claude_chunk_test.go` | 验证 Claude SSE 输出包含一个规范的帧分隔符 |
| `relay/channel/vertex/adaptor_api_key_project_compat_test.go` | 验证 Vertex Project ID 空值兼容、区域 URL、stream URL、API version 默认值及 beta opt-in |
| `relay/channel/gemini/gemini4_thinking_compat_test.go` | 验证 Gemini 4 Argon、Hydrogen、Neon 和 Carbon 的 level、thinking/nothinking suffix、budget 映射及旧系列兼容 |
| `service/http2_health_compat_test.go` | 验证 HTTP/2 探测默认关闭，以及直连和代理 transport 的 opt-in 参数 |
| `relay/channel/aws/relay_aws_test.go`、`relay/channel/claude/opus48_compat_test.go`、`relay/claude_handler_test.go` | 覆盖 Opus 4.8 原生与 Chat 转换、Bedrock 跨区映射、thinking 及 beta header |
| `relay/helper/stream_scanner_test.go` | 覆盖裸 `[DONE]` 精确终止语义 |
| `docs/upstream-sync-20261210.md` | 保存本阶段来源、范围、结果、问题和恢复方法 |
当前工作区包含 Git 跟踪文件修改和项目原有未跟踪文件，本轮未执行暂存、提交或推送。原有文件保护与恢复材料见下文。
## 当前项目自定义功能保护
分析历史和现有调用链时重点识别了下列项目实现。
| 功能 | 现有实现和本轮保护范围 |
| 服务商和分站 | 服务商域名与 IP 地址兼容、定价同步、成本预扣、主站模型可见性及站点权限继续采用当前实现 |
| 折扣和资金来源 | 用户专属模型折扣、服务商缓存折扣、按秒计价、钱包本金、奖励额度和仅钱包模型规则采用当前调用链 |
| 订阅 | 服务商所属订阅、自定义额度、全局限额、待生效订阅、恢复和空投保留在当前模型及服务中 |
| MiniMax H3 | 独立排队、生成与放大状态、终态后计费恢复、本地结果持久化和错误兼容继续采用当前实现 |
| 任务渠道 | 当前 AutoDL、Sora、Hailuo 等适配器保留在现有渠道分发与轮询体系中 |
| 模型协议 | Kimi 和 DeepSeek 的参数校验、思考参数转换、缓存 token 处理及动态工具兼容仍由当前转换链处理 |
| 用户与管理 | 微信登录、服务号配置、站点权限、问卷、验证码、消费返佣和邮件流程采用当前实现 |
| 前端 | 当前 React 18、Semi Design 页面、路由、模型映射操作和模型测试流程继续使用现有组件 |
| 限流和代理 | 本项目 Redis Lua 脚本加载兼容、限流计数规则、代理客户端缓存及连接回收保留在当前实现中 |
代码范围检查与功能运行验证分别记录。以上保留范围可以从版本差异核查，生产环境中的完整业务运行状态仍需要集成验证。
## 冲突处理和暂缓部分
本轮按提交阅读和手工适配补丁，差异以工作区文件保留。
| 官方更新 | 分析结果和处理 |
| `0d0d396f4` 任务状态索引查询 | 已使用范围条件替换终态排除列表，并以 SQLite 与旧查询结果逐项比较状态、action、progress、NULL、时间边界和分页结果。保留成功后继续放大的 MiniMax H3 特例以及生成任务调度排除条件 |
| `1c0b4d647` 订阅结算封顶 | 涉及本项目自定义订阅、资金来源和额度结算语义，暂缓接入 |
| `34b194212` 定价页关闭后的 root 权限 | 当前 HeaderNavModuleAuth 的关闭开关会拒绝所有身份。官方增加 root bypass 会改变当前管理员/公开访问策略，暂不修改鉴权行为 |
| `b518d0033` relay response-header timeout | 官方增加 1800 秒默认超时会改变现有长请求运行行为。当前配置未设置该项，暂缓改变默认或超时语义 |
| `080997bf2` Claude 流输出后的重试处理 | 涉及现有响应状态、重试、上游错误和计费调用链，兼容验证待完成 |
| `b69778632` OpenAI 首响应时间统计 | 未合并，改变现有性能统计计时触发条件 |
| `0bee5d441` Ali 图片响应格式 | 未合并，改变现有 context 与请求字段冲突时的优先级 |
| `c53dcf335` Gemini 缓存 token 响应 | 未合并，改变 Gemini 客户端响应中的 usage 字段 |
| `6e40d9a63` 页脚 HTML 消毒 | 未合并，改变当前自定义页脚的 HTML 渲染策略 |
| `5911c8cca` Redis 限流的客户端取消处理 | 未合并，改变现有限流取消请求的响应状态和上下文行为 |
| `3333fc676` Gemini inline audio 计费 | 未合并，会改变现有音频输入估算与计费来源 |
| `83b18fe6c` 渠道创建返回 ID 映射 | 未合并，会扩展已有创建接口的响应结构 |
| `3546e9382` GPT-6.2 请求参数规则 | 暂缓，当前项目没有相同的 relaykit capability 层，待按现有 OpenAI 转换入口单独核验 |
| `caa32a301` Claude SSE data 行换行 | 已移除重复换行，测试确认事件名、数据内容及帧边界保持正确 |
| `3a407cc9b` 已删除用户的 token | 未合并。该更新会把现有接口在特定场景下的状态码从 500 改为 401，并改变错误消息。按保护现有接口行为的要求已撤回 |
| `0409deccf` DeepSeek developer role | 未合并，转换客户端消息角色会改变现有上游请求 |
| `45746eee4` HTTP/2 health checks | 已移植为默认关闭的可选配置，直连和 HTTP/SOCKS 代理 transport 定向测试通过 |
| `a0bf6a8a4` Vertex API-key Project ID | 已增加 API-key 专属可选设置。空值 URL 完全遵循旧 express 方式，配置值只作用于 Vertex publisher API URL；URL 定向测试和前端生产构建通过 |
| `34003e9c2` 渠道亲和缓存测试稳定性 | 定向测试以 `-count=20` 连续运行两轮均通过，仅测试辅助 key 策略有变化 |
| `811212067` 长渠道状态原因换行 | 前端状态 tooltip 增加 `overflow-wrap:anywhere`，Vite 构建通过 |
| `48a6c87f9` OAuth inviter persistence | 当前项目已有创建事务向 `InsertWithTx` 传入 `inviterId`，并在事务后调用 `FinalizeOAuthUserCreation(inviterId)`，官方改动已被现有实现覆盖，无需重复修改 |
| `9b473a3fe` 2FA lockout window | 未合并。会改变锁定窗口过期后的失败计数和再次锁定行为，属于现有认证逻辑变化 |
| `4407b8470` task polling at 100% progress | 未合并。当前任务查询包含 MiniMax H3 特例、调度排除和状态索引条件，直接移除 progress 条件会改变现有任务轮询范围 |
| `433830b4e` multi-key auto recovery | 未合并。会改变自动禁用渠道在重新启用单 key 后的状态恢复逻辑，需结合当前手动禁用保护重新设计 |
| `2de51a19e` Redis cluster hash tags | 未合并。当前项目没有官方 user auth fence/version 脚本结构，单独替换 key 格式会造成旧缓存和当前脚本不兼容 |
| `51a1ceeae` DeepSeek endpoint metadata | 未合并。会改变现有 `/models` endpoint 列表和客户端能力声明 |
| `1a395c76a` Epay RSA 回调商户 ID | 当前锁定的 `go-epay v0.0.4` 配置没有签名类型或 RSA 验签配置，无法安全区分 RSA 与 MD5 回调。未修改现有支付回调逻辑，也未升级支付依赖 |
| `5cc159213` 插件 multipart 请求 | 当前项目没有官方 `relay/channel/task/jsplugin` 插件请求描述器入口，未将官方插件架构批量带入现有任务渠道 |
| `48f9df96e` 私有插件任务媒体下载 | 官方逻辑依赖插件执行快照和任务插件 content descriptor。本地视频代理已有独立 SSRF、渠道和计费逻辑，待为现有任务渠道建立兼容信任边界后再接入 |
| `7e6596728` 大型流事件的写入期限预算 | 本地没有对应的 30 秒逐次写入期限，也没有官方 Responses WebSocket/插件路由入口。该更新会增加全局 SSE 写期限策略，待单独核对服务端 timeout、慢客户端与取消行为后适配 |
| `d6ab606bd` MiniMax-H3-Max | 官方实现只在 Hailuo provider plugin 中。本地使用自定义 Hailuo task channel 和计费适配，没有相同插件/schema 入口，模型时长、分辨率与费率需一起评估后再接入 |
| `5f56c685d` Gemini 流终止帧 | 关联官方 relaykit 转换器拆分，需要按本项目实际转换路径评估 |
| `16369071a` Playground 路径归一化 | 关联官方高级自定义渠道和提供商插件路径过滤，当前项目需要单独审阅相应路由行为 |
| `e2a0c4b16` Redis 脚本丢失恢复 | 本项目已有 `EvalScript`，通过 `SCRIPT LOAD` 和 `EVALSHA` 兼容现有 Redis ACL，保留当前恢复机制 |
| `9c2c370a6` SQLite 默认 DSN 参数 | 官方依赖 WAL、pragma 和事务锁默认配置，当前项目的 DSN 默认值不同，暂缓以保护部署行为 |
| `feefe09f2` Waffo 商户字段校验部分 | 与本项目支付配置和回调兼容性相关，独立评估 |
| 前端结构迁移、relaykit、tokenkit 和插件体系 | 影响当前定制前端、协议转换、token 统计和任务渠道，需要分模块设计兼容方案 |
| 依赖升级和部署配置更新 | 待关联功能的兼容性分析完成后逐项评估 |
| 其余官方提交 | 最新快照中涉及插件体系、前端架构迁移、relaykit/tokenkit、认证、支付、计费、渠道状态、任务超时和依赖升级的改动会改变当前项目运行语义，按保护现有功能原则保留当前实现，未强行移植 |
## 后端编译和测试
| 验证 | 实际结果 |
| 合并前 `go build ./...` | 通过 |
| 移植后 `go build ./...` | 通过 |
| 本轮复核后 `relay/common`、Vertex、AWS、bare `[DONE]` 与渠道标签事务定向测试通过 |
| 本轮继续后 `go build ./...` | 通过 |
| 本轮继续后 `go test ./relay/channel/vertex -count=1` | 通过 |
| 本轮继续后 `go test ./service -run TestRelayHTTP2HealthChecksAreOptInAcrossTransports -count=1` | 通过 |
| 本轮新增 HOST 启动日志定向测试 | 通过 |
| 本轮 `go test ./service -run TestObserveChannelAffinityUsageCacheByRelayFormat -count=20` | 连续两轮通过。修复了测试之间缓存 key 冲突 |
| 本轮 `go test ./service -count=1` | 仍有两项失败：`TestSanitizeURLError/IP_with_port` 对错误 URL 脱敏占位符的预期不一致，`TestSubmitMiniMaxH3TaskMarksSubmissionFailure` 对错误文本期望与实际脱敏结果不一致。其余 service 测试通过 |
| `go test ./relay/helper -run 'TestStreamScannerHandler_BareDoneMarker|TestStreamScannerHandler_Done' -count=1` | 通过 |
| `go test ./relay/common -run TestApplyParamOverrideRegexReplace -count=20` | 通过 |
| `go test ./middleware -run TestRedisRateLimitersPreserveCanceledRequestErrorHandling -count=1` | 通过，现有取消请求响应语义保持不变 |
| `go test ./model -run TestBatchSetChannelTag -count=1` | 通过 |
| `go test ./relay/channel/claude -run TestOpus48 -count=1` | 通过 |
| 本轮 `go test ./dto ./relay/channel/vertex -count=1` | 通过，覆盖 Gemini 新字段与 Vertex API version |
| 本轮 `go test ./relay/channel/gemini -run TestGemini4Thinking -count=1` | 通过，覆盖 Gemini 4 effort、budget、thinking/nothinking alias 和既有 Gemini 模型行为 |
| 本轮 `go test ./service -run 'Test(ChannelTLSInsecureSettingIsOptIn|HTTPClientsHaveIndependentTLSConfigs)' -count=1` | 通过，自签 HTTPS 验证默认失败、渠道 opt-in 成功，且安全/不安全代理缓存分离 |
| 本轮 `go test ./controller -run TestFetchModelsChannelTLSVerificationIsOptIn -count=1` | 通过，模型发现接口验证 opt-in 行为 |
| 本轮 `go test ./controller -run 'Test(FetchModelsChannelTLSVerificationIsOptIn|VideoProxy)' -count=1` | 通过 |
| 本轮任务渠道、AWS、Coze、Ollama、Gemini 和 Vertex 测试包编译检查 | 通过，使用 `-run '^$'` 编译测试二进制 |
| 本轮 `go build ./...` | 通过 |
| 本轮 `go test ./relay/channel/task/kling -count=1` | 通过，覆盖 Kling 4.0 4:3/3:4 新映射及其他型号旧回退行为 |
| 本轮 `go test ./relay/channel/xai -count=1` | 通过编译检查，当前包无测试文件 |
| 本轮 `go test ./... -count=1` | 未通过。失败包括既有 `relay/channel/api_request_test.go` 缺少测试辅助函数、controller 公开通知测试的空数据库 panic、model JSON scanner 测试的空 JSON 断言，以及若干既有 service/model 测试的数据隔离或断言问题；未发现由本轮 Kling/XAI 改动引入的编译错误 |
| 本轮 `git diff --check` | 通过 |
| 本轮 `go test ./relay/channel/gemini ./dto ./relay/channel/vertex -count=1` | 通过 |
| `go test ./relay/channel/claude -count=1` | 失败，3 项文件转换断言失败，与报告中合并前基线失败相同；本轮相关定向用例通过 |
| 合并前 `go test ./...` | 失败，包含测试编译错误、panic 和断言失败 |
| 之前记录的全量 `go test ./... -count=1` | 失败，6 个包失败，28 个包通过。该结果不是本轮重新运行的全量测试 |
| 新增后端回归测试定向运行 | 通过，覆盖本轮音频、限流、标签、TLS、公开分组和模型发现改动 |
| `common`、`middleware`、`model`、`relay`、`relay/common`、`relay/helper`、`router`、`setting/...`、`dto`、`types`、`pkg/...` 整包回归 | 通过，有测试的包均完成运行，其余包报告无测试文件 |
| controller 服务商域名、部分订阅支付、微信和视频代理相关定向回归 | 失败，微信配置测试有缓存头断言失败 |
| 合并前独立工作树运行上述 controller 业务回归 | 同样出现微信配置生命周期、校验和权限隔离测试失败 |
| controller 问卷、模型列表、服务商定价同步、用户折扣和订阅套餐相关扩大回归 | 失败，两个用户模型折扣候选列表测试断言失败 |
| 合并前独立工作树运行上述 controller 扩大回归 | 同样出现这两个用户模型折扣候选列表测试失败 |
| service 代理 TLS、服务商缓存折扣、按秒计价、用户折扣、预扣、计费、资金来源和返佣相关定向回归 | 通过 |
| `git diff --check` | 通过 |
全量测试失败明细如下。近期新增行为改动撤回后，原有测试仍存在以下失败。
- `relay/channel` 的 `api_request_test.go` 引用缺失的 `newHTTPRequestTraceState`、`buildHTTPRequestErrorLog` 和 `loggingResponseBody`，导致测试编译失败。
- `controller` 的 `TestGetNoticeLanguageAndProviderVisibility` 在服务商通知分支遇到空数据库对象并 panic，后续测试可能被中断。
- `relay/channel/claude` 的三个文件内容转换测试断言失败。
- `relay/channel/task/autodl` 的 `TestParseTaskResultSuccessRequiresURL` 失败。
- `relay/channel/task/sora` 的 `TestMiniMaxH3UpscaleCompletedResultUsesFinalURL` 和 `TestParseTaskResultTemporarilyRewritesLocalTopLevelURL` 失败。
- `service` 的 URL 脱敏、两个渠道亲和使用缓存和 MiniMax H3 提交失败状态测试断言失败，其中亲和缓存用例在不同运行中表现存在差异。
- 扩大 controller 回归后，微信配置的生命周期、校验和权限隔离测试期望 `Cache-Control` 为 `no-store`，当前实现返回 `no-store, private`。在合并前独立工作树中复现相同结果。
- controller 的 `TestGetUserModelDiscountCandidatesForMainUser` 和 `TestGetUserModelDiscountCandidatesForProviderUser` 返回的候选模型比测试期望更多。在合并前独立工作树中复现相同断言失败。
这些失败继续列为待处理问题。定向测试通过的范围以实际命令为准。
本轮新增更新的定向验证中，VolcEngine 创建/编辑 fallback、GPT Image 2.6 JSON 与 multipart、Bedrock safeguards 与 Opus 4.8 映射、Claude Opus 4.8 effort 和裸 `[DONE]` 终止标记测试通过。Claude 渠道和 service 的整包测试仍包含上列基线失败。前端 `bun test` 的 2 个文件、12 项断言通过，生产构建完成。
部分业务回归使用的原始命令如下，日志保存在恢复材料的 `verification` 目录。
```powershell
go test ./controller -run 'Test(Provider|UserModel|Subscription|Wechat|Video|Questionnaire|VolcEngine|GetUserGroups|ModelList)' -count=1
go test ./controller -run 'Questionnaire|ModelList|ApplyProviderPricing|PlanProvider|GetUserModels|UserModelDiscount|SubscriptionPlan' -count=1
go test ./service -run 'HTTPClients|Provider|Discount|WalletFunding|SettleBilling|CacheQuota|MainConsumeRebate' -count=1
```
## 前端构建和测试
| Bun 版本 | 1.3.14 |
| `bun pm ls` | 完成依赖读取，当前使用已安装依赖 |
| 合并前 `bun run build` | 首次因 Windows 文件锁报 EBUSY，重试通过 |
| 移植后 `bun test` | 2 个测试文件，12 个测试通过 |
| 本轮 `bun run i18n:sync` | 通过，新增 Vertex Project ID、API version 和 TLS 开关文本在 7 个 locale 中同步 |
| 本轮 `bun run i18n:lint` | 失败，报告 722 项潜在问题，涉及现有硬编码字符串与扫描器误报，本轮未批量修改无关翻译 |


| 独立类型检查 | 当前 package.json 中无 typecheck 脚本，当前前端以 JSX 为主，本轮完成现有构建脚本验证 |
| 浏览器端交互回归 | 待验证，包括 TLS 开关保存和反复切换、Vertex 项目 ID/API version 设置、Playground 输入展示、火山引擎创建、编辑和模型映射选择操作 |
构建输出包含 Browserslist 数据过旧、Sass API 弃用、lottie-web 的 eval 使用及大体积 chunk 警告。合并前构建已重新生成 Git 忽略的 `web/dist`，移植后构建产物输出到独立临时目录。
## 数据库、集成和部署验证
- SQLite 临时数据库中完成渠道标签一致性、能力重建及失败回滚验证。
- 当前环境的 `TEST_MYSQL_DSN` 和 `TEST_POSTGRES_DSN` 均为空，MySQL 与 PostgreSQL 实库验证待执行。相关生产改动使用 GORM 查询和现有事务。
- 测试使用临时 SQLite 数据库、miniredis 和本地 HTTP 上游，真实上游渠道、支付、微信、邮件及生产数据库集成验证待执行。
- 当前环境找不到 `docker` 命令，Docker 镜像构建验证待执行。
- 当前 Go 环境 `CGO_ENABLED=0`，未配置 gcc，本轮并发数据竞争检查待配置相应工具链后执行。
## 基线和恢复方法
恢复材料保存在 `F:/gowork/allrouter-merge-baseline-20261210-153437`。Git bundle 已通过 `git bundle verify` 校验。全部 104 个原有未跟踪文件均已与完整归档逐项核对 SHA-256，核对结果一致。另已在新的临时目录中实际克隆 bundle、解压完整归档，并核对恢复后的 HEAD 和全部 104 个文件哈希。
| 材料 | 用途 |
| `repository.bundle` | 恢复合并前 HEAD 及其完整可达提交历史 |
| `untracked-files-complete.tar.gz` | 恢复全部 104 个原有未跟踪文件 |
| `untracked-paths-no-bom.txt` | 核对原有未跟踪文件清单 |
| `baseline-commit.txt` | 核对合并前提交 |
| `verification/` | 保存本轮回归日志和测试生成的模型审计 CSV |
可以在新的空目录中创建合并前代码副本，完整保留当前工作区以便继续审阅。以下命令在 PowerShell 中执行，目标目录应选择新的空路径。
git clone F:/gowork/allrouter-merge-baseline-20261210-153437/repository.bundle F:/gowork/allrouter-restored-20261210
tar -xzf F:/gowork/allrouter-merge-baseline-20261210-153437/untracked-files-complete.tar.gz -C F:/gowork/allrouter-restored-20261210
git -C F:/gowork/allrouter-restored-20261210 rev-parse HEAD
预期 HEAD 为 `5b5df8bdd05b0fdd1afe4a228502a56fa471c820`。构建依赖、Git 忽略的环境文件、构建产物及运行数据需要从原有部署材料恢复，代码归档的范围以表中材料为准。
另有用于核对基线失败的独立工作树，位于 `C:/Users/22079/AppData/Local/Temp/allrouter-upstream-baseline-validation`，内容为合并前提交和原有未跟踪文件。
## 后续待办和验收状态
已验证的兼容移植可以从当前工作区差异逐文件审阅。官方其余提交、上述核心业务冲突、现有测试失败、三数据库实库矩阵、浏览器交互和生产集成仍有待处理。整项任务的最终验收条件仍需继续核实。
