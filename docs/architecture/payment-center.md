# 跨项目支付中心（Payment Center）设计评估

> 状态：架构评估与建议，尚未创建独立支付服务，也未改动 persona_ar 的支付路由接线。多租户边界、经营主体与渠道范围确认后再进入实施。

## 1. 结论

- 支付类服务**可以**做成公共服务，而且多个项目都会用到支付时，推荐做成**独立的多租户支付中心服务**：统一对接渠道、维护订单/退款状态机、接收并验证渠道通知、向业务项目发签名事件与重试、做渠道对账。
- 它应当是「支付网关 + 支付订单/退款账本」，**不要**把 persona_ar 的账户余额、会员权益、LLM 扣费这类业务账放进支付中心。各项目自己的用户账户与权益留在各自业务侧。
- 如果只有同团队的一两个 Go 项目，可以先抽共享库/模块；按「很多项目都会用」的场景，独立服务更省重复建设（渠道证书、回调域名、验签、重试、对账都只做一份），代价是多一个服务与数据库的运维成本。
- **资金/合规前提**：如果多个经营主体共用同一个商户号收款再结算给各项目，可能涉及「二清」/代收代付等合规风险。推荐**每个项目/经营主体使用自己的商户号与渠道配置**，支付中心只负责技术路由、订单记录与对账，资金由渠道直接结算到对应商户。是否需要分账、同一主体多产品如何归集，须由财务/法务确认。
- 支付中心与业务系统之间**不要做跨服务同步事务**。推荐：支付中心在本地事务内落状态 + outbox 事件，再以至少一次（at-least-once）签名 Webhook 通知项目；项目侧按事件/订单幂等处理。对应的入账/退款幂等契约已在 persona_ar 落地（`billing.CreditPaymentRecharge`、`billing.DebitPaymentRefund`）。

## 2. 现状（persona_ar）

- `server/internal/pay` 已有可复用的支付内核：微信/支付宝/Mock 的 `Provider` / `RefundProvider`、渠道通知解析与验签、订单状态机（pending/paid/closed/failed）、退款状态机（processing/success/failed）、对账汇总与单测。当前持久化是 `orders.json` 文件 Store。
- Phase 1 已抽出 `pay.Backend` 接口，并在 `internal/pgstore` 提供 Postgres 订单/退款实现（行锁事务、支付确认幂等、退款防超退/重复结算）；`AtomicSettlementBackend` 可在同一数据库事务内完成订单状态与余额/流水。`STORAGE_BACKEND=postgres` 时运行时会复用该 `pgstore` 并启用原子结算，默认仍为文件 Store；独立支付中心与渠道迁移尚未实施。
- `persona` 长期记忆与对话状态也已抽出 `MemoryStore` / `StateStore`：文件后端保持默认，Postgres 后端以事务去重、状态行锁和历史截断保证多实例并发语义，尚未接线。
- 账户、余额、流水、会员、签到、兑换码都在 `internal/billing`；Postgres 实现位于 `internal/pgstore`。支付入账/退款已有幂等契约：`CreditPaymentRecharge(requestID, accountID, amountFen, note)` 与 `DebitPaymentRefund(requestID, accountID, amountFen, note)`，同一 `request_id` 只生效一次，冲突参数返回 `ErrIdempotencyConflict`；对应 `ledger` 的 `payment_recharge` / `payment_refund` 部分唯一索引。
- persona_ar 的业务余额来自支付成功事件后的业务入账；支付中心不应直接改 `accounts` / `ledger` 等业务表。

## 3. 共享形态对比

| 维度 | 共享 Go 库/模块 | 独立多租户支付中心（推荐） | 每个项目内嵌一份 |
| --- | --- | --- | --- |
| 渠道密钥/证书 | 每个项目各自保存配置 | 按 app/商户配置集中管理，可审计轮换 | 每项目重复保存 |
| 回调域名与验签 | 每项目部署回调 | 中心统一回调入口、验签、留档 | 重复实现，易出错 |
| 订单/退款状态机 | 每项目维护/升级 | 一处修复，所有项目受益 | 版本漂移 |
| 跨语言/跨仓库接入 | 仅 Go/同仓库方便 | HTTP API + SDK，任意项目可接 | 复制代码 |
| 故障域与扩缩容 | 跟业务进程同生共死 | 独立扩缩容、独立发布、集中告警 | 随各业务发布 |
| 对账与客服查询 | 各项目自行做 | 统一渠道对账、订单/退款查询与补单 | 各做一遍 |
| 初始/长期成本 | 低 / 渠道运维重复 | 多一个服务与 DB / 多项目摊薄 | 高且持续 |
| 适用场景 | 同团队少量 Go 项目、过渡期 | 多项目、多语言、长期公共能力 | 不推荐 |

推荐路线：先把 persona_ar 的支付内核与数据模型收敛（Phase 1 已在做），再提取为独立支付中心；persona_ar 变成它的一个业务调用方。

## 4. 职责边界

### 支付中心负责

- 应用/租户注册（`app_id`）、状态、可用渠道、IP 白名单与回调 URL 白名单。
- 渠道商户配置与密钥引用（微信/支付宝等商户号、证书、回调地址），密钥加密保存或放 KMS/密钥库。
- 支付订单：下单、渠道预下单/收银台 URL、过期关闭、渠道通知验签、状态迁移、渠道流水号映射。
- 退款：申请、渠道退款、同步/异步结果、失败原因、处理中状态、退款通知与重试。
- 相同订单/退款的并发请求与重复回调幂等（数据库唯一约束 + 行锁 + 状态机）。
- 业务事件：事务 outbox + 签名 Webhook 投递与指数退避重试、事件查询/重放。
- 渠道通知原文/验签审计留档；渠道账单对账与运营报表；管理后台（查单、退款、补单、事件重发、审计）。

### 支付中心不负责（留在业务项目）

- 用户账号、登录、设备/角色数据；余额钱包、会员、VIP 折扣、积分、优惠券、内容权益。
- LLM 用量计费、订阅套餐定义、价格策略（应用可决定金额，支付中心只校验订单金额一致）。
- 不保存业务密码/隐私；`account_ref` 应是业务侧引用或不透明标识，与用户身份映射留在项目内。
- 若未来确实需要公共钱包/账本，再单独设计「钱包服务」；不要让支付中心直接操作业务账号表。

## 5. 多租户数据模型（示意，实施时评审）

所有业务表带 `app_id`；金额一律 `bigint` 分（`amount_fen`），币种 `CNY`（如以后需要多币种再显式扩展）；时间 `timestamptz`。

- `apps(app_id PK, name, status, created_at, ...)`
- `app_channel_configs(id, app_id, provider, merchant_id, credential_ref, notify_url, enabled, limits, ...)`：每个 app 自己的商户配置；同一商户号是否可跨 app 复用由业务/财务决定，不默认共享。
- `payment_orders(id PK, app_id, out_trade_no, account_ref, provider, channel_config_id, amount_fen, currency, description, status, provider_trade_no, pay_url, expires_at, paid_at, closed_at, refunded_fen, metadata jsonb, created_at, updated_at)`
  - 唯一约束 `(app_id, out_trade_no)`：应用订单号在 app 内唯一。
  - 渠道流水唯一索引 `(provider, channel_config_id, provider_trade_no) WHERE provider_trade_no <> ''`。
  - 状态：`pending → paid | closed | failed`；`paid → refunding/partial_refunded/refunded` 可用独立退款汇总或字段表示。
- `refunds(id PK, app_id, order_id, app_refund_no, amount_fen, status, provider_refund_no, reason, failure_reason, created_at, finished_at)`
  - 唯一约束 `(app_id, app_refund_no)`；退款单 `id` 可作渠道 out_refund_no；状态 `processing → success | failed`，终态不可逆。
  - 追加退款前锁订单行，校验 `已退 + 处理中 + 本次 ≤ 订单金额`；失败释放处理中预留。
- `outbox_events(id bigserial PK, app_id, event_type, aggregate_id, payload jsonb, created_at, published_at)`
- `webhook_deliveries(event_id, app_id, target_url, status, attempts, next_attempt_at, last_error, delivered_at)`
- `channel_callbacks(id, provider, app_id?, channel_config_id?, raw_headers jsonb, raw_body bytea/text, verified, received_at, processed_at, order_id?, error)`：审计/排障，敏感字段脱敏。
- `app_api_clients(key_id PK, app_id, secret_hash, scopes, enabled, expires_at, last_used_at)` 或同类 API 凭据表。
- 管理与操作审计表：退款/补单/改配置等动作审计，不含明文密钥。

运营后台与 API 使用独立角色；业务数据库与支付中心数据库不共享账号/连接池；部署上线前确认备份与恢复演练。

## 6. 对外 API 与事件（建议 v1）

### 6.1 服务端到服务端 API

- 只对业务服务端开放；请求使用 app 级 API 凭据（如 `Authorization: Bearer <key_id>.<secret>` 或请求签名），禁用浏览器/客户端直连密钥。每个 app 的凭据只能访问自己的资源。
- 建议端点（路径最终以新服务定稿为准）：
  - `POST /v1/payment-orders`：`out_trade_no`、`amount_fen`、`channel`、`description`、`account_ref?`、`metadata?`、`expires_in_seconds?` → 返回订单号、状态、`pay_url`、过期时间。
  - `GET /v1/payment-orders/{id}`、`GET /v1/payment-orders?out_trade_no=...`：查单（业务侧状态以查询/事件双重确认）。
  - `POST /v1/payment-orders/{id}/close`：关闭待支付订单。
  - `POST /v1/refunds`：`order_id` 或 `out_trade_no`、`app_refund_no`、`amount_fen`、`reason` → 退款单；`GET /v1/refunds/{id}`。
  - 渠道回调端点：按 provider/商户配置路由，验签与解析后进入统一状态机。
- 幂等：
  - 下单以 `(app_id, out_trade_no)` 幂等：相同参数重试返回原订单（或原 `pay_url`）；金额/渠道等参数不一致返回 409。支持 `Idempotency-Key` 请求头用于防重复点击（失败/超时重试）。
  - 退款以 `(app_id, app_refund_no)` 幂等；同号同参数返回原退款单，参数不一致冲突。
  - 渠道回调由渠道流水唯一约束 + 订单行锁保证重复通知不重复变更状态；事件 outbox 与状态变更同事务。
- 金额/订单校验：支付中心记录 app 创建订单时的金额；渠道回调金额、商户、app 归属不符时拒绝并告警；业务侧收到成功事件后仍必须核对自己的业务订单金额与账号映射。

### 6.2 Webhook 事件

- 最小事件集：`payment.succeeded`、`payment.closed`（含过期）、`refund.succeeded`、`refund.failed`。
- 载荷示例（字段名实施时定稿）：`event_id`、`type`、`occurred_at`、`app_id`、`data`（订单号/商户单号/金额/渠道/渠道流水号/paid_at；退款事件附退款号/原订单/金额/状态）。
- 签名与校验：每个 app 独立 Webhook 密钥；请求头含 `X-Pay-Event-Id`、`X-Pay-Timestamp`、`X-Pay-Signature = hex(HMAC-SHA256(secret, timestamp + "." + rawBody))`；接收方校验时间窗（如 ±5 分钟）与签名，防重放；只用注册过的 HTTPS 回调地址（防 SSRF），不信任请求体里的任意 URL。
- 投递：至少一次；2xx 视为成功，非 2xx/超时指数退避重试（如 1m、5m、30m、2h、6h、24h，超过上限进死信并告警），支持后台按 `event_id` 重放。
- 消费方要求：事件处理必须幂等（按 `event_id` 或业务唯一键），状态单调（不能把 success 回退为 processing），乱序事件以查询 API/当前状态为准；事件只是通知，不应绕过签名、金额、归属校验。

## 7. 一致性、幂等与对账

### 7.1 支付中心内部

- 所有状态迁移在 Postgres 事务中完成：锁订单/退款行 → 校验前置状态 → 更新状态/汇总 → 写 outbox 事件 → commit；回调失败整笔回滚。
- 唯一约束兜底（app 内订单号、退款号、渠道流水号）；金额为整数分；不使用 Redis 作为支付/退款状态权威，Redis 仅可用于限流、缓存、短锁或队列加速。
- 对账：定时拉取渠道账单，与中心订单/退款逐笔核对，输出差异（金额、状态、渠道流水号），支持人工核查/补单；指标告警。

### 7.2 支付中心与业务系统（如 persona_ar）

无分布式事务，采用「最终一致 + 幂等消费 + 对账」：

1. 业务侧（persona_ar）创建本地充值意图/订单（`account_id`、金额、本地单号、状态待支付），调用支付中心 `POST /payment-orders`，用本地单号作 `out_trade_no` 保存 `pay_url`。
2. 用户支付 → 渠道通知 → 支付中心锁单、验签/核对金额、置 `paid`、写 outbox；同一通知/重复回调幂等。
3. 支付中心异步 Webhook `payment.succeeded` → persona_ar 验签/时间窗 → 按 `out_trade_no` 找本地订单 → 核对金额与归属 → 调用 `billing.CreditPaymentRecharge(event_id, account_id, amount_fen, note)` 幂等入账 → 标记本地已到账。重复事件返回 `credited=false`，不会重复加余额；入账失败返回非 2xx 让支付中心重试。
4. 退款：persona_ar 校验账户余额/业务规则后调用支付中心退款 API；支付中心完成渠道退款后发 `refund.succeeded` → persona_ar 用 `billing.DebitPaymentRefund(event_id, account_id, amount_fen, note)` **幂等扣回**本地余额并写退款流水。`DebitPaymentRefund` 余额不足时返回 `ErrInsufficientBalance` 且不占用 request_id；项目侧仍需明确「余额不足/已被消费」时的退款前置冻结或拒绝策略（例如余额不足则不允许发起退款）。
5. 对账：每日用支付中心按 app 汇总的已付/已退金额，对照业务侧充值/退款流水（如 persona_ar 的 `LedgerDaySums`）；差异告警人工核查。

失败模式：重复事件靠幂等键与唯一约束；丢事件靠重试 + 主动查询/轮询补偿；乱序靠状态单调与查单；业务侧长时间不可用由支付中心保留事件并重放；不可用期间订单状态仍以支付中心为准。

### 7.3 具体到 persona_ar 的接入草图（仅设计，未实施）

- persona_ar 保留本地充值意图/本地订单（含 `out_trade_no`、账号、金额、状态、支付中心订单号），用于账号映射、客服查询与对账；支付成功以支付中心事件+幂等入账落地。
- 现有 `internal/pay` 的渠道适配、订单/退款状态机、PG 存储实现迁入支付中心；persona_ar 不再持有渠道证书或接收渠道回调。
- 现有 `api/pay_routes.go` 改为调用支付中心客户端；`pay.Service` 本地实现只在迁移期作为回退开关。
- `billing.CreditPaymentRecharge(requestID, accountID, amountFen, note)` 可直接作为支付成功事件消费入口，`billing.DebitPaymentRefund(requestID, accountID, amountFen, note)` 作为退款成功事件消费入口（同一 `request_id` 只生效一次，参数冲突返回 `ErrIdempotencyConflict`）。
- 迁移前未完成的旧订单：保留旧链路直到终态/过期；历史订单归档查询；新订单切到支付中心。切换前先双跑对账。

## 8. 安全与合规要点

- **租户隔离**：`app_id` 只能来自已认证凭据，绝不信任请求体传入的 `app_id`；所有 SQL 带 `app_id` 过滤；管理后台按角色限制，防越权查/退其他项目订单。
- **密钥管理**：渠道私钥/平台证书、API secret、Webhook secret 放密钥库/KMS 或加密存储，日志/审计/错误响应禁止回显；支持轮换与过期；生产/沙箱配置隔离。
- **回调安全**：验签、时间戳/重放校验、金额与商户/应用绑定校验、原文留档脱敏、告警与限流。
- **运维安全**：HTTPS、网络访问控制、最小权限数据库账户、备份加密/PITR、审计日志；独立环境与凭据；不把支付数据库凭据给业务项目。
- **合规**：资金结算/二清、发票/税务、数据出境与个人信息保护需按实际经营主体评估；iOS/Android 虚拟商品可能必须走 Apple IAP / Google Play Billing，通常不纳入自有支付中心；如果项目涉及此类平台内购，需要单独设计收据验证/订阅通知链路。

## 9. 部署与运维（建议）

- 独立服务 + 独立 Postgres 实例/库（与 persona_ar 业务库分离）；无状态 API 可多副本；Webhook 投递 worker 用 outbox + `FOR UPDATE SKIP LOCKED` 避免重复/阻塞；定时对账任务独立运行。
- 可选 Redis 仅做限流、短缓存、通知去重加速或任务队列；不存唯一事实。
- 观测指标（按 app/provider）：下单数、支付成功数、失败/关闭数、回调失败数、退款数/失败数、Webhook 积压与最老未投递时间、重试次数、对账差异数；`/healthz` 与结构化日志（带 request_id/order_id，不带密钥）。
- 测试策略：渠道适配器契约测试、状态机/并发测试、Postgres 集成测试、签名/重放/金额不符安全测试、故障注入（回调丢失、Webhook 超时、重复投递、并发退款）。
- 演进：初期可与 API/worker/cron 同进程不同 goroutine/命令，随后按负载拆分；无需一开始微服务化多个组件。

## 10. 从 persona_ar 抽取的实施路线

1. **准备（当前 Phase 1 范围内）**：完成 persona_ar 剩余存储迁移/幂等契约（支付充值幂等与退款幂等扣款均已具备）；不把 persona_ar 的余额/会员与支付订单强行同库同事务。
2. **支付中心 MVP**：新建独立仓库/模块（Go + Postgres），迁移 `internal/pay` 渠道适配器、订单/退款状态机、迁移脚本与测试；新增 app/channel 配置、API 鉴权、幂等下单/退款、回调验签、outbox + Webhook 投递重试、最小管理 API（查单/退款/重放）。
3. **persona_ar 接入**：实现支付中心客户端；本地充值意图 ↔ 支付中心 `out_trade_no` 映射；Webhook 验签 + `CreditPaymentRecharge` 幂等入账；退款 API + 幂等扣款事件；灰度开关按账号/比例切流，与现有内嵌 pay 双跑对账。
4. **其他项目接入**：提供轻量 SDK（先 Go，HTTP/OpenAPI 可生成其他语言客户端）；每个项目注册 app、配置自己的商户号/回调 URL/Webhook secret；统一回调域名与证书。
5. **收敛**：双跑确认无差异后下线 persona_ar 内嵌渠道依赖，保留本地充值映射/客服查询与对账数据；历史文件订单归档；旧未完成订单走旧链路或人工处理完毕。

可复用：`Provider`/`RefundProvider` 接口与微信/支付宝/Mock 实现、通知解析与验签、订单/退款状态机与已有 Postgres 实现/集成测试、`CreditPaymentRecharge` / `DebitPaymentRefund` 幂等契约。需要重做：多租户 app/channel 模型与鉴权、对外 API、outbox/webhook、管理后台、对账任务、独立部署与监控。

## 11. 需要你确认的决策

1. **经营主体与商户号**：这些项目是同一公司/主体下的多个产品，还是多个独立主体？能否每个项目使用自己的微信/支付宝商户号？（决定资金合规与配置模型）
2. **覆盖的支付场景**：只需服务端/Android/Web 的微信、支付宝（现金充值），还是还包括 Apple IAP、Google Play、抖音支付、银联/云闪付、海外 Stripe 等？IAP/订阅通常不建议纳入同一网关。
3. **钱包是否公共化**：支付中心只负责支付订单/退款，余额/会员/优惠券留在各项目（推荐），还是希望统一钱包/余额服务？
4. **部署与接入面**：是否独立域名/独立服务器或沿用现有 workwork-server？预计接入项目数量、语言、日均订单/峰值回调量？
5. **入账模式**：接受 Webhook 异步最终一致 + 对账（推荐），还是业务要求同步到账？
6. **下一步**：是先在 persona_ar 内完成 Phase 1 剩余（persona 记忆/状态 PG、双跑验收），还是立即使支付中心 MVP 作为独立项目开工？

在取得上述确认前，本文只作为架构评估与实施边界参考，不构成对具体支付合规/法律意见。
