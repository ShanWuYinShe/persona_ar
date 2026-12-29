# 多实例共享存储与部署评估

> 状态：设计评估 / 迁移路线；Phase 1 Postgres、Phase 2 Redis、可扩缩 Compose/nginx、GHCR 镜像发布/拉取，以及独立共享数据栈/导入/备份脚本均已具备。默认仍为 file + memory 单副本，切换与扩副本需按维护窗口和验收清单单独执行。
> 相关：[跨项目支付中心设计评估](payment-center.md)。

## 结论

- 仓库默认仍是文件后端 + 进程内限流/配额/Space。显式设置 `STORAGE_BACKEND=postgres` 与 `SHARED_STATE_BACKEND=redis` 后，业务事实进入同一个 Postgres，限流、LLM 两级日配额与 Space 房间状态由 Redis 共享，跨实例消息通过 Pub/Sub 投递。
- 默认配置下**不要**把 `persona-brain` 扩成多副本或给 nginx 配多个上游；只有先切换到 Postgres + Redis 并完成双实例验收后才可扩副本。
- 如果确实需要水平扩展，推荐目标：**Postgres（权威、可事务的业务数据）+ Redis（限流/配额/Space 协同）+ 可选共享 TTS 缓存**；按第 5 节分期迁移。

## 1. 当前状态（按代码与线上部署核对）

### 1.1 部署拓扑

- `deploy/docker-compose.yml`：默认 `BRAIN_REPLICAS=1` 个 `persona-brain` + 单个 `nginx`（edge/ipvlan 网络）；不固定 `container_name`，Compose 可按副本参数创建同名服务实例。数据通过 `./data:/app/data`、`./secrets:/run/secrets:ro` 绑定挂载。
- `deploy/docker-compose.shared.yml`：可选叠加栈，启动本站独立 `postgres:18.4-alpine` 与 `redis:8.4-alpine`；只加入 `internal: true` 的 `data` 网络，不发布端口，数据落 `postgres_data` / `redis_data` 命名卷，不复用其他项目的数据库。
- nginx 用变量形式解析 `persona-brain:8000`；官方代理模块在多 A 记录间 round-robin，resolver 5s 缓存并在扩缩后 reload。
- `deploy/scale.sh` 在 2+ 副本前校验 Postgres/Redis 环境，扩容后逐个等待 healthy、reload nginx 并核对 DNS 地址数；回缩到 1 副本不需要共享后端。
- `.github/workflows/container-images.yml` 在 PR 构建、在 `main`/`v*` tag 推送 GHCR；`deploy/pull.sh` 按目标 tag 拉取（共享栈模式同时拉取 Postgres/Redis）并复用扩缩脚本完成健康/DNS 校验。
- server 运行镜像内置 `/app/persona-import`；`deploy/import-files.sh` 在应用停止时执行 dry-run/apply，`deploy/backup-postgres.sh` 对专用 Postgres 做 `pg_dump --format=custom` 与保留轮转。
- `/metrics`、`/healthz` 都是单进程视图；`deploy/backup.sh` 打包 `deploy/data`，`deploy/backup-postgres.sh` 备份业务数据库（需自行加 cron）。

### 1.2 持久化数据（均位于 `deploy/data`，由单进程互斥锁保护）

| 文件 | 归属 | 写入方式 | 说明 |
| --- | --- | --- | --- |
| `billing/accounts.json` | `billing.Store` | 内存 map 修改后全量 JSON，tmp + rename | 账号、余额、会员、token 版本等 |
| `billing/codes.json` | `billing.Store` | 全量 JSON，tmp + rename | 一次性兑换码与核销人 |
| `billing/orders.json` | `pay.Store` | 全量 JSON，tmp + rename | 充值订单、退款记录 |
| `billing/ledger.jsonl` | `billing.Store` | 逐条追加写 + `Sync`；注销去标识化时全量重写 | 余额变化、充值、消费、退款流水 |
| `billing/admin_audit.jsonl` | `billing.Store` | 追加写 | 管理员操作审计 |
| `billing/announcements.json` | `billing.Store` | 全量 JSON，tmp + rename | 运营公告 |
| `billing/auth_secret` | `billing.Store` | 首次生成落盘 | 未配置 `AUTH_SECRET` 时的兜底；生产用环境变量 |
| `memories.json` | `persona.MemoryManager` | 内存 `map[userID][]MemoryItem` 变化后全量重写 | 长期记忆 |
| `user_states.json` | `persona.Engine` | 内存 `map[userID_personaID]*UserState` 全量重写 | 好感度、心情、对话次数、最近历史消息 |
| `tts_cache/v2/...` | `tts.Synthesizer` | 内容寻址临时文件 + rename | 可重建的音频缓存 |

这些文件的并发安全都依赖**进程内** `sync.Mutex/RWMutex`。跨进程时：没有文件锁、没有事务、没有 CAS；两个实例各自 READ-MODIFY-WRITE 后 `rename`，后写覆盖先写。

### 1.3 进程内状态（memory/file 默认，redis 模式共享运行态）

- **限流桶**：`SHARED_STATE_BACKEND=memory` 时，IP、聊天、认证与支付下单令牌桶在进程内 map；切到 `redis` 后使用共享 Lua 令牌桶。
- **LLM 日配额**：memory 模式下每账号 + 全局每日调用计数在内存里、按 UTC 日重置；切到 `redis` 后两级检查与计数原子共享，Redis 故障时拒绝外部调用并回退启发式。
- **Space 房间**：memory 模式的 `space.Hub` 在进程内保存房间；Redis 模式的 `space.RedisHub` 把房间/成员/校准/战斗/单替身索引放入 Redis，存在同房锁与 45s presence 心跳。每实例只保留本地 WebSocket 队列，通过 Pub/Sub 接收快照、位姿、互动、对战与踢线事件。
- **指标与运行信息**：`metrics` 注册表、`uptime_seconds`、`serviceStartedAt` 为进程本地；`/metrics` 需按实例分别抓取汇总。
- **配置**：LLM 供应商配置在 `llm.Manager` 内存；运行配置来自环境变量/启动加载。

### 1.4 如果仍用 file + memory 直接起两个实例会怎样

- **资金/权益丢失**：并发充值、兑换、购买会员、退款分别修改同一 JSON，后写覆盖；余额与流水不一致。
- **重复兑换/重复扣费/超卖**：兑换码可被两个实例同时核销；同一账号的余额在两边都通过校验后分别扣减；退款可重复退。
- **支付回调竞争**：同一订单通知落到两个实例时，订单状态机各自读写同一 `orders.json`，可能重复入账或丢状态。
- **Space 分裂**：同一房间码在 A 创建的成员，B 上看不见；跨实例不能互相广播位姿/互动，单替身约束失效。
- **限额失效**：IP 限流、LLM 每日配额约放大 N 倍。
- **排障复杂**：日志与指标分散，备份 tar 多写者下无一致快照。

### 1.5 已具备的配套

- `/metrics` 与 `/healthz` 可用于单实例监控；`deploy/backup.sh` 与 `deploy/backup-postgres.sh` 分别覆盖文件缓存与数据库事实。
- 对话/记忆/好感度已按登录账号 id 隔离（2026-12 合规修复），数据可按账号分区，便于后续导入数据库。

## 2. 方案对比

| 方案 | 说明 | 结论 |
| --- | --- | --- |
| **A. Postgres + Redis** | 业务事实进 Postgres，事务/唯一约束/行锁解决扣费与幂等；Redis 放限流、配额、Space 房间与 pub/sub | **推荐**；一次性改造量最大，但语义正确、可回滚 |
| B. SQLite（本地或共享卷） | 本地 SQLite 仍是单写者单节点；共享 NFS/WAL 的锁语义不可靠，易损坏 | 否；不解决水平扩展，还多一次迁移 |
| C. Redis 作为主存储 | Redis 做账本/流水，持久化与事务不满足资金数据要求 | 否；只能做缓存/临时状态 |
| D. 主备 + 选主（本地盘） | leader 持锁写，备机回放；或共享盘主备切换 | 否；只解决高可用不解决水平扩展，仍需共享数据/选主，复杂度不低 |
| E. 托管 Postgres + 托管 Redis | 架构同 A，运维外包/付费 | 备选；若未来上云可把 A 的组件换成托管服务 |

## 3. 目标架构（方案 A）

```text
客户端 / App
   │ HTTPS / WSS
   ▼
nginx（TLS、多上游负载均衡）
   │
   ├──────────────┬──────────────┐
   ▼              ▼              ▼
persona-brain × N（无状态实例）
   │              │              │
   ▼              ▼              ▼
Postgres       Redis        共享缓存（可选）
账号/订单/流水  限流/LLM日配额   TTS 音频
公告/记忆/状态  Space 房间/广播
```

- **Postgres 是唯一权威**：账号、兑换码、订单、流水、审计、公告、记忆、聊天状态。
- **Redis 仅放可丢失/可重建的共享状态**：令牌桶、每日配额计数、Space 房间与在线状态、跨实例广播。
- **TTS 缓存**可保留每实例本地（缓存 miss 只是重新合成）或放对象存储；不属于资金/账号事实。
- 实例本身无状态，会话认证仍按 token + `accounts.token_version` 校验，无需 sticky session。

### 3.1 Postgres 表草案

| 表 | 关键列 / 约束 | 来源 |
| --- | --- | --- |
| `accounts` | `id` PK、`username` UNIQUE、`password_hash`、`balance_fen`、`membership_*`、`token_version`、`banned`、邀请码与邀请人、时间戳 | `accounts.json` |
| `redeem_codes` | `code` PK、`amount_fen`、`created_by`、`redeemed_by`、`redeemed_at` | `codes.json` |
| `orders` | `id` PK、`account_id`、`amount_fen`、`provider`、`status`、`refunded_fen`、`channel_txn_id`、时间戳；渠道流水号建唯一索引（按渠道） | `orders.json` |
| `refunds` | 或 JSONB 随订单；建议独立表带 `order_id`、`refund_id`、金额、原因、状态、时间 | `orders.json` |
| `ledger` | `id` 自增、`ts`、`account_id`、`type`、`delta_fen`、`cost_fen`、`balance_after`、`note`；索引 `(account_id, ts DESC)` | `ledger.jsonl` |
| `admin_audit` | `id` 自增、`ts`、`actor`、`action`、`target`、`detail` | `admin_audit.jsonl` |
| `announcements` | `id` PK、`title`、`body`、`starts_at`、`ends_at`、`created_at`、`created_by` | `announcements.json` |
| `memories` | `id` PK、`user_id`、`persona_id`、`category`、`content`、`importance`、`ts`；索引 `(user_id, persona_id)` | `memories.json` |
| `user_states` | PK `(user_id, persona_id)`、`affinity`、`mood`、`dialogue_count`、`history` JSONB、`updated_at` | `user_states.json` |
| `user_active_persona` | `user_id` PK、`persona_id` | 同上 |

金额统一用 `bigint` 分；时间用 `timestamptz`；`history` 仅保留每状态最近消息（客户端上限 40 条），用 JSONB 避免过度拆表。

### 3.2 必须放进事务/约束的关键路径

| 场景 | 数据库保证 |
| --- | --- |
| 兑换码 | 单条 `UPDATE redeem_codes SET redeemed_by=$acct, redeemed_at=now() WHERE code=$code AND redeemed_by IS NULL RETURNING amount_fen`；余额增加、流水插入同事务 |
| 对话/购买扣费 | 事务内锁定账号行（`SELECT ... FOR UPDATE` 或条件 `UPDATE` 带 `balance_fen >= cost`），写流水与余额在同一事务 |
| 充值/支付回调 | 订单状态迁移带 `WHERE status = 'pending'`（受影响行数为 0 即幂等返回）；渠道交易号唯一约束；入账与订单更新同事务 |
| 退款 | 锁订单，校验 `amount_fen - refunded_fen >= 本次退款`，更新 `refunded_fen`、扣余额、写流水同一事务 |
| 会员购买/赠送 | 权益天数计算与余额/流水在同一事务，避免并发续费丢天数 |
| 账号注销 | 事务内删除账号、记忆、聊天状态、活跃角色，流水去标识化（`username` 置「已注销用户」）；数据量大时可改为后台任务，但账号立即失效 |
| 每日签到/邀请 | 用唯一约束或行锁保证同日不重复领取；邀请双方奖励同事务发放 |

### 3.3 代码改造边界

- 在 `billing.Store`、`pay.Store`、`persona.MemoryManager`、`persona.Engine` 现有方法上抽仓储接口；Postgres 实现保持当前方法签名与错误语义，handler 改动尽量小。
- 新增版本化 SQL 迁移（启动时自动迁移或独立 migrate 命令）；测试用 Postgres 服务容器跑真实事务测试，文件实现保留作单机回退。
- 通过 `STORAGE_BACKEND=file|postgres` 之类的开关切换，切换前不改线上行为；稳定后再删旧文件写路径。
- 上线前用两份实现跑同一组接口契约测试与并发测试；余额守恒校验：`sum(accounts.balance_fen)` 与累计流水对照。

## 4. 进程内状态的共享化

| 状态 | 方案 |
| --- | --- |
| IP/聊天/认证限流 | Redis 原子计数或 token bucket（Lua），key 含 IP/接口；超限返回 429/Retry-After 不变 |
| LLM 每日配额 | Redis 按 UTC 日期的 per-account/global 计数（原子脚本同时判两级），带过期；或从 Postgres 流水/调用表派生。当前 `llm/quota.go` 的内存计数在多副本下等于额度 ×N |
| Space 房间 | Redis Hash 存房间/成员/校准/战斗状态，成员心跳 TTL；跨实例广播用 Pub/Sub（每实例订阅房间频道，向本实例 WS 连接下发）；单实例可保留现有 Hub 实现 |
| 指标 | 每实例暴露 `/metrics`，Prometheus 按服务发现或静态多 target 抓取；无需共享 |
| 配置 | 环境变量/启动配置即可；热更新的 LLM 配置如需跨实例一致可放数据库并通知 |

## 5. 分期迁移与验收

### Phase 0：默认单副本（扩缩编排已具备）

- 默认 `BRAIN_REPLICAS=1`；`deploy/scale.sh 1` 可随时回到单副本。文件/内存默认配置仍禁止扩副本，`deploy/scale.sh 2+` 会先校验 Postgres + Redis。
- 何时启动迁移：单实例 CPU/内存持续接近上限（当前限制 1 CPU/512M）、需要滚动发布零停机、或需要多节点容灾/多地域接入。

### Phase 1：仓储层 + Postgres 双实现

- 已抽 `billing.Backend`、`pay.Backend`、`persona.MemoryStore` / `persona.StateStore`，并提供版本化迁移、Postgres 实现及文件/Postgres 契约与并发测试；默认构造仍走文件后端，不改线上。
- 已覆盖并发兑换、扣费、支付确认/退款、记忆原子去重与对话状态行锁更新。Postgres 的 `CompletePaidAtomic` / `CompleteRefundAtomic` 可在同一事务内完成订单状态与余额/流水，`pay.Service` 需显式调用 `EnableAtomicSettlement` 才启用；文件回调路径保持不变。
- 已提供 `cmd/persona-import` 读取现有 `deploy/data`，先校验账号/流水/订单/退款一致性，再在空的目标库中单事务导入并回查数量与金额；默认 dry-run，不修改数据库。
- 服务启动时按 `STORAGE_BACKEND=file|postgres` 装配全局存储：`postgres` 会连接并迁移数据库，把 billing、pay、persona 指向同一个 `pgstore`，要求显式 `DATABASE_URL` 与 `AUTH_SECRET`；`/healthz` 上报实际 `storage_backend`。
- 验收：文件实现与 Postgres 实现的行为测试、Postgres 并发测试与真实 CI 集成测试全绿。

### Phase 2：Redis 共享状态

- 已实现 `SHARED_STATE_BACKEND=redis`：全局 IP 令牌桶、聊天/认证/支付下单令牌桶与 LLM 用户/全局 UTC 日配额均使用 Redis Lua 原子执行；`memory` 保持默认本地实现。
- Redis 模式要求 `STORAGE_BACKEND=postgres`，可由 `REDIS_KEY_PREFIX` 隔离多套部署。令牌桶在 Redis 故障时回退进程内限流以保可用性；LLM 配额故障时拒绝外部调用并回退启发式，避免成本失控。
- `space.RedisHub` 共享房间/成员/校准/战斗状态、空间码与稳定用户单替身索引；房间 JSON 以全局+房间 Redis 锁串行更新，45s presence 心跳处理实例崩溃，Pub/Sub 驱动跨实例个性化快照、位姿、互动、对战和踢线。
- 最终验收：两个实例共享限流与配额；房间内 A/B 分别连不同实例可互见、位姿广播、互动、对战与单替身 409 均正常；实例崩溃后 presence 到期可自动清理。

### Phase 3：切换（维护窗口）

- 预先拉取数据库镜像 → 停写并备份 `deploy/data` → `import-files.sh` dry-run/apply 迁移 JSON/JSONL → 核对账号数、余额合计、流水与订单 → 设置 `STORAGE_BACKEND=postgres` / `DATABASE_URL` / 相同 `AUTH_SECRET` 与 `SHARED_STATE_BACKEND=redis` / `REDIS_URL` / `REDIS_KEY_PREFIX` → 单实例启动并冒烟对账 → `backup-postgres.sh` 留存基线备份 → 按双实例验收清单扩副本。
- 使用仓库自带数据栈时设置 `COMPOSE_SHARED_DATA=1`，由脚本自动叠加 `docker-compose.shared.yml`；连接外部/托管实例时保持 `0`，直接填写外部 DSN。
- 扩缩命令：`deploy/scale.sh 2` / `deploy/scale.sh 1`；脚本会等待全部副本健康，reload nginx 并验证 `persona-brain` DNS 地址数。nginx 多上游由 Compose 服务 DNS + `resolver` 动态解析，不再使用固定上游 IP。
- 镜像部署：CI 生成 `ghcr.io/shanwuyinshe/persona-ar-brain:<tag>` 与 `persona-ar-nginx:<tag>`；服务器执行 `deploy/pull.sh <v*或sha-*> <副本数>`，不再依赖服务器 Go 构建环境。
- 回滚：保留文件数据与旧镜像；若切换后发现异常，停新实例、切回文件后端（切换后新写入的数据需按切换方案处理，因此窗口内应避免新写入或设计双写）。

#### 文件数据导入

导入器读取 `billing/{accounts,codes,orders,announcements}.json`、`billing/{ledger,admin_audit}.jsonl`、`memories.json` 与 `user_states.json`。服务器已停止 `persona-brain` 后，用运行镜像内置的导入器做 dry-run；dry-run 不连接或修改数据库：

```bash
cd /home/workuser/persona_ar/deploy
./import-files.sh
```

`import-files.sh` 会检查 `persona-brain` 已停止、读取已写入 `.env` 的 `DATABASE_URL`（不输出凭据），并对**尚无业务数据**的空库执行导入；`--apply` 会自动启动专用 Postgres、应用版本化迁移并单事务写入：

```bash
./import-files.sh --apply
```

- 导入器在一个事务内写入全部表，提交前回查各表数量、账号余额合计与流水累计；失败整体回滚。
- 目标库任一业务表非空时直接拒绝，不执行合并或覆盖；重复执行不会重复写入。
- 账号当前余额必须与 `ledger.jsonl` 的逐账号累计一致，每条流水的 `balance_after` 也必须连续；订单的 `refunded_fen` 必须等于成功退款合计，否则拒绝导入。
- 历史重复记忆按 `user/persona/category/content` 合并并保留较高 importance 与较新时间戳；缺失/重复邀请码和旧 `token_version` 会按现行规则补齐。
- `auth_secret` 与 `tts_cache/` 不导入。切换前必须通过环境变量配置与旧部署相同的 `AUTH_SECRET`，否则已登录 token 会失效；TTS 缓存按需重建。

#### 运行时切换

`STORAGE_BACKEND` 默认 `file`。切到 Postgres 时需同时配置：

- `STORAGE_BACKEND=postgres`
- `DATABASE_URL`：独立业务库连接串，只放在部署环境变量或未入库的 `.env`
- `AUTH_SECRET`：与切库前文件部署相同的 HMAC 密钥；Postgres 模式不读取文件版 `auth_secret`

启动时会自动执行版本化迁移；失败则拒绝启动，不回落文件后端。可通过 `GET /healthz` 的 `storage_backend` 核对实际后端。切库后新写入只进入 Postgres，回滚时必须按维护窗口方案处理切换后的新数据，不能直接把文件副本当作最新数据。

启用 Postgres 后，`deploy/backup.sh` 只覆盖旧文件/TTS 缓存，不再覆盖账号、账务与对话事实；专用栈使用 `deploy/backup-postgres.sh` 生成带 SHA256 的 custom-format dump，切换后立即做一次基线备份并配置 cron。更高要求的部署应再配置 PITR 并完成恢复演练。

限流与 LLM 配额默认继续使用内存；配置 `SHARED_STATE_BACKEND=redis`、`REDIS_URL` 和独立 `REDIS_KEY_PREFIX` 后切换为共享实现，`/healthz` 的 `shared_state_backend` 会显示实际值。Redis 只保存可丢失/可重建状态，不参与资金或账号事实。

### Phase 4：下线旧文件写路径

- 稳定运行并完成一次全量对账后移除 file 写实现与迁移脚本的在线入口。

### 验收清单（多实例完成标准）

- 2 个实例同时在线，杀掉任一实例无数据丢失、无重复入账；
- 并发兑换/充值/退款/购买/聊天扣费余额守恒，同一支付通知重复投递只入账一次；
- 同一 Space 房间成员跨实例可见、位姿/互动/战斗同步，单替身 409 跨实例有效；
- 全局限流/LLM 配额不被副本数放大；
- 数据迁移前后账号数、余额合计、流水条数、已付订单金额一致，且回滚方案演练通过。

## 6. 待决策

- 当前专用栈方案已提供本站独立的 Postgres/Redis；是否改用托管实例、跨项目共享，仍需单独评审资源隔离、凭据与备份策略。
- 数据迁移可接受的停机/维护窗口与备份保留策略；
- 是否需要先做只读副本/主备高可用（与水平扩展不同的问题）；
- 预算与运维归属。

## 7. 复核方法

- 持久化文件：`ls deploy/data deploy/data/billing`；计费路径定义见 `server/internal/billing/billing.go`、`pay.go`、`announcements.go`、`audit.go`。
- 内存状态：`server/internal/api/ratelimit.go`、`chat_ratelimit.go`、`server/internal/llm/quota.go`、`server/internal/space/hub.go`、`server/internal/metrics/metrics.go`。
- 共享栈编排：检查 `deploy/docker-compose.shared.yml` 的 internal 网络、Postgres 18 数据卷 `/var/lib/postgresql`、健康检查与 `deploy/compose-env.sh` 的 `COMPOSE_SHARED_DATA` 开关。
- 扩缩/迁移：检查 `deploy/docker-compose.yml` 的 `deploy.replicas`、`deploy/scale.sh` 的前置校验、`deploy/import-files.sh` 的停写门禁与 `deploy/nginx/default.conf.template` 的 `resolver` / 变量 `proxy_pass`。
- 指标由 `GET /metrics` 提供；文件缓存与数据库备份分别由 `deploy/backup.sh`、`deploy/backup-postgres.sh` 提供。
