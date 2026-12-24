# M17 · 声明式会话头、请求体隔离与缓存命中率

**方案 B · 已签字，2026-12-24 本地实施**　基线 `563ac5c`。限定四种标准对话协议与 Admin。沿用粘性开关、路由优先级、熔断和结算规则。不做账号池、代理独占、厂商分支或云端实测，不改客户页面与 `paymux`。

## 1. 配置契约

`OutboundProfile` 在 `providers.outbound_profile_json` 内追加三个可选字符串，兼容旧 JSON。

| 字段 | 缺省与约束 |
| --- | --- |
| `session_id_header` | 默认空。非空须匹配 `^[A-Za-z0-9-]{1,64}$`，即使关闭也校验。 |
| `session_id_mode` | 空或 `off` 关闭注入。`forward`、`auto_fingerprint`、`auto_random` 均须配置头名。Admin 关闭时省略头名，保留请求体策略。 |
| `session_body_isolation` | 空或 `preserve` 沿用原编码。其余仅允许 `rewrite`、`strip`。 |

`Validate()` 忽略大小写拒绝 Authorization、Proxy-Authorization、Host、Content-Type、Content-Length、Transfer-Encoding、Connection、Cookie、X-Api-Key、X-Goog-Api-Key、Anthropic-Version。

`Endpoint()` 去掉末尾斜线后，优先裁掉完整的自定义 `VersionPrefix`，未匹配才裁已知前缀，再追加一次。已知表中 `/provider/v1` 先于 `/v1`。Go 和 Admin 的 **Command Code** 预设使用 Chat、`https://api.commandcode.ai/provider/v1`、`prefix`、`/provider/v1`、`CommandCode-Session-Id`、`auto_fingerprint`、`strip`。

## 2. 每个请求只解析一次

**提取。** L5 在 `SelectCandidates` 前调用 L4，按下列顺序取首个有效字符串。头名和占位符忽略大小写，去首尾空白，跳过空值、`null`、`undefined` 和含非可打印 ASCII 的值。

`CommandCode-Session-Id` → `X-Claude-Code-Session-Id` → `Session-Id` → `Session_id` → `X-Session-Id` → `X-Session-Affinity` → `X-Deepseek-Harness-Session-Id` → `Agent-Session-Id` → `X-Conversation-Id` → `Conversation-Id` → `prompt_cache_key` → Responses 的 `conversation`（字符串或对象的 `id`）→ `metadata.user_id`。

**种子。** 显式值优先，记 `explicit`。关闭头部注入仍支持显式粘性和独立的请求体隔离。缺值时 `forward` 不发头，`auto_random` 使用请求级 UUIDv4，记 `random`。`auto_fingerprint` 遇到 Responses 有 `previous_response_id` 且无有效 `conversation`，或单轮首条用户文本去空白后不足 32 个 UTF-8 字节，也用随机种子。其余记 `fingerprint`，对规范模型、系统指令和首条用户文本分字段取摘要。第二轮起额外纳入首条助手文本及有序工具调用 ID、名称、参数，含 Responses 独立 `function_call`，忽略后续轮次。

**路由。** L2 用 `SHA256(api_key_id + ":" + seed)` 查找及绑定。L4 用同一种子派生 `SHA256(provider.ID + ":" + api_key_id + ":" + seed)`，输出 ASCII，随机分支用 UUID 格式。混合模式按候选配置从同一解析结果取值，指纹只匹配启用指纹的路由，随机键不写粘性表。第二轮新键未命中时，可沿用长首轮的健康路由，仅绑定新键。短首轮随机时不保证跨轮命中。L2 不依赖 L4。

**出站。** 每次尝试从原请求独立编码。仅 `CloudProvider == ""` 的标准对话注入，启用时覆盖同名静态头，缺值时移除该头。鉴权、嵌入和模型探针不变。`PrepareSameProtocolBody` 与 `EncodeRequest` 共用规则。

- `rewrite` 仅在来源携带下述键之一时写同一派生 ID。Chat/Responses 用 `prompt_cache_key`，Anthropic 用 `metadata.user_id`，跨协议按目标映射，Gemini 不新增。脏值无种子时删除。同协议 JSON/SSE 若回显改写值，只还原对应客户字段。
- `strip` 删除两键及因此变空的 `metadata`。两种策略均保留其他元数据，不改写 `conversation` 或 `previous_response_id`。

## 3. 仅运营可见的用量契约

两库同名追加 `migrations/{sqlite,postgres}/0015_session_observability.sql`，保留 0001–0014 和历史行。

```sql
ALTER TABLE usage_records ADD COLUMN session_source TEXT NOT NULL DEFAULT ''
  CHECK (session_source IN ('', 'explicit', 'fingerprint', 'random'));
```

- 成功按最终服务方、失败按最后实际发出的尝试记来源。无种子、未发出及历史数据记空。只持久化枚举，禁止记录会话 ID、哈希或提示片段。`UsageRecord.SessionSource` 用 `json:"-"`，私有 `pendingUsage` 独立保存枚举以支持结算重放，旧快照缺省为空。
- `GET /api/v1/admin/usage` 的 `data[]` 与 `/{request_id}` 的 `record` 均由 `AdminUsageItem.SessionSource string` 显式输出 `json:"session_source,omitempty"`。省略筛选参数查全部，`?session_source=` 查空来源，非法值返回 400。列表与汇总共用参数化条件，汇总不分页。
- `UsageSummary` 增加 `by_session_source: [{session_source, requests, input_tokens, cached_input_tokens, cache_hit_bps}]`，包含命中的空来源组，无数据为 `[]`。沿用 M6，按组先求和，再取 `floor(10000 × 缓存读 / (普通输入 + 缓存读 + 缓存写))`，分母为零返回 0。Admin 提供筛选、重置、列表及详情徽标和分组命中率对照。
- 客户 JSON 键和类型不变。在 `/v1/usage` 响应副本中将已有 `provider_id`、`route_id` 置空，`upstream_model` 显示公开模型，存储和 Admin 保留原值。普通 `/v1/*` CORS 只增 `Session-Id, X-Session-Id, X-Session-Affinity, X-Conversation-Id`，媒体规则不变。`sanitizeUpstreamError` 在截断前忽略大小写脱敏配置头名、回显值和厂商标识。

## 4. 实施范围与验收

下表为实际物理行数，`+` 表示新增。Go 文件省略 `.go`。每个生产文件 ≤600 行，无新增顶层包。

| 目录 | 文件与 LOC |
| --- | --- |
| `internal/domain`、`store` | `outbound_profile` 311、`m1_entities` 312、`m5_admin` 199。存储 `usage` 127、`recovery` 116、`m5_console` 379。两份新 SQL 各 2。 |
| `internal/router`、`catalog` | `router` 492、`+session` 105、`outbound_presets` 46。 |
| `internal/protocol` | `+session` 156、`+session_body` 76、`ir` 95、`request_decode` 413、`outbound` 208、`request_encode` 317、`response_codec` 379、`sse` 469。 |
| `internal/api` | `+dataplane_session` 31、`dataplane` 475、`dataplane_relay` 252、`admin_console` 485、`cors` 104、`errors` 258。 |
| `web/src/apps/admin` | `providerProfiles.ts` 57、`types.ts` 208、`types-ops.ts` 509、`requestLogFormat.ts` 34。TSX 文件 `ProviderProfileFields` 239、`ProviderFormDrawer` 366、`RequestLogsFilters` 286、`RequestLogsView` 293、`requestLogColumns` 191、`RequestDetailDrawer` 203。中英 `i18n/{en,zh}-{catalog,ops}.ts` 各 82 / 459。 |
| 验证 | 六包新增 `m17_session_test.go`，扩展迁移、结算重放、白标防火墙和前端产物扫描。新增 `web/e2e/m17-session.spec.ts`。M16、M17 共用 `m6-developer-fixtures.ts` 的路由币种初始化逻辑。 |

| 回归组 | 通过条件 |
| --- | --- |
| 配置与解析 | 先复现导致 404 的重复路径。任意多段前缀幂等，旧 JSON、保留头、非法模式、10 头与 3 字段优先级、脏值回退全部覆盖。 |
| 路由与协议 | 4×4 同跨协议、流式与非流式、31/32 字节、链式退化、纯工具回复、多轮粘性、并发随机、跨 Key 和故障切换的头体隔离。三种请求体策略、静态头冲突、云端头禁用、嵌入及探针均验证。 |
| 存储与白标 | 双库迁移一致，SQLite 和 PostgreSQL 新库及 0014 升级、重跑、非法值、失败重放、分页之外的分组比率、详情一致。以非空数据检查用量、Portal、CORS、400 和回显无泄露。 |
| 本地门禁 | 双平台 vet、指定七包、全量 Go、前端七项门禁。用嵌入式二进制执行 Playwright 桌面与移动双主题测试，检查预设、关闭提交、日志筛选和详情。 |

## 5. 本地验收记录

2026-12-24，实施提交 `3a768f5`。使用本机 HTTP 上游、临时数据库和嵌入式二进制，未调用商业上游，未部署。

- 修复前复现重复路径、保留头校验缺失和客户用量中的路由值泄露。修复后 20 个 M17 顶层测试通过，协议矩阵包含 4×4×2×3 共 96 个子用例。HTTP 测试验证首个上游 503、切换协议后 200、两跳头体一致且派生值不同，以及白标 400 和 CORS。
- Windows 工作区 `gofmt -l .` 列出 152 个 CRLF 文件。仅转换换行的副本与直接导出的 Git 暂存区各 405 个 Go 文件均无输出。Linux、Windows amd64 的 `CGO_ENABLED=0 go vet ./...` 通过。全量 Go 26 包与 DAG、LOC 检查通过。Linux `-race` 首轮通过 25 包，`internal/compute` 中 4 个既有 Modal 测试在 root 容器内执行 `unshare` 被拒。相同镜像以普通用户复测整个包通过。
- PostgreSQL 16 与 SQLite 新库、0014 升级、重复迁移、非法值拒绝、筛选和加权汇总均通过。配置 PostgreSQL 后七包禁用测试缓存复测，无跳过。临时数据库已回收。
- 前端七项检查通过，白标扫描覆盖 6 个公开产物，Admin 1,432 个中英键对齐。构建仍提示 `vendor` 与 `vischart` 块超过 500 kB。Playwright 97 通过，1 个既有桌面专用测试在移动端按声明跳过。M17 四项双主题桌面及移动测试均验证 60.00% 命中率、筛选、详情和关闭提交。首次全量运行暴露 M16 测试固定使用美元与共享库币种冲突，现按库内币种创建测试路由。
