# 共享物理空间与对战协议（Space v1）

> 服务端：`server/internal/space` + `server/internal/api/space_routes.go`。本文数值/字段均标 `file:line`，以代码为准。

部署模式：默认 `SHARED_STATE_BACKEND=memory` 使用单实例 `Hub`；配置 Redis 后启用 `RedisHub`，房间事实、单替身索引与 presence 心跳进入 Redis，各实例只保留本地 WebSocket 队列并通过 Pub/Sub 同步快照、位姿、互动与对战。Redis 故障返回 503，不把共享模式静默降级为实例内房间。

## 1. 坐标约定

- **上报口径**：客户端用 WS `pose` 帧上报**本地 AR 世界位姿** `(x, z, yaw)`（米/度），服务端存本地值（`space_routes.go:154-159` → `hub.UpdatePose`）。
- **服务端变换**：服务端为每人持有 local→room 二维相似变换（旋转+缩放+平移），广播 **room 坐标**（`hub.go:79-91` 的 `Transform`，`Apply` 在 `hub.go:266-271`）。房主校准点 A→`(0,0)`、B→`(0,d)` 定义房间系，`d` 为房主本地基线长（`hub.go:3-6`，求解见 `hub.go:235-239`）。
- **渲染口径**：客户端渲染远端替身时用 `self.transform` 做 **roomToLocal 逆变换**（公式 `hub.go:273`；服务端 `InverseApply` 在 `hub.go:290-293`）。
- **禁止预变换上报**：不要在客户端先 `localToRoom` 再上报——服务端还会再 `Apply` 一次（`roomPose` 在 `hub.go:387-393`），会二次变换导致位置/距离全错。只上报原始本地位姿。
- 位姿节流 10Hz（`PoseMinInterval=100ms`，`hub.go:29-30`）；`yaw` 归一化到 `[-180,180)`（`hub.go:187-197`）。

## 2. REST 接口（前缀 `/api/v1/space`，`space_routes.go:52-60`）

| 接口 | 请求字段（JSON） | 成功响应关键字段 |
|---|---|---|
| `POST /rooms` 创建 | `display_name`、`persona_id`、`user_id`（`space_routes.go:29-33`） | `Session{room_id, code, host_id, self_id, snapshot}`（`hub.go:130-136`） |
| `POST /rooms/join` 加入 | `code`、`display_name`、`persona_id`、`user_id`（`space_routes.go:35-40`） | 同上 `Session` |
| `POST /rooms/:room_id/leave` 离开 | `participant_id`（`space_routes.go:42-44`） | `{"ok": true}`（`space_routes.go:121`） |
| `GET /rooms/:room_id?self_id=` 快照 | query `self_id`（`space_routes.go:126`） | `RoomSnapshot{room_id, code, host_id, calibrated, participants, self, battle?}`（`hub.go:118-127`） |
| `POST /rooms/:room_id/calibrate` 校准 | `participant_id`、`a{x,z}`、`b{x,z}`（`space_routes.go:46-50`；`Point` 在 `hub.go:73-77`） | `CalibrateResult{ok, waiting_for_peer, snapshot}`（`hub.go:139-143`） |

- **校准语义**：房主与访客轻触**同一对物理点** A/B；基线须 ≥0.15m（`MinBaselineMeters`，`hub.go:24`，过短回 400）。`calibrated` 仅当房主与至少一名访客都 `calibrationReady`（有校准且 `transform.Valid`，`hub.go:382-384`）才为 `true`（判定 `hub.go:958-969`）。`self.transform` 是本人 local→room 变换（无有效变换时为 `null`，`hub.go:1012-1015`）。重复校准以最后一次为准（`hub.go:584-588`）。
- **错误码映射**（统一 `{"detail": "..."}`，`space_routes.go:64-80`）：404 房间/码/成员/目标不存在（`:66-70`）；400 基线过短/位姿非法/互动类型非法（`:71-74`）；**409 单替身约束**——同一 `user_id` 已有在场替身时创建/加入被拒（`ErrUserAlreadyDeployed`，`hub.go:56`，校验在 `hub.go:478-480`/`513-515`，跨房间扫描在 `hub.go:854-867`）；Redis 共享模式运行态故障返回 503；其余 500。`user_id` 为空跳过该校验（`hub.go:856-858`）。
- 空房 TTL：空房保留 10 分钟后由后台 sweep 删除（`defaultEmptyRoomTTL=10*time.Minute`，`hub.go:43`；清理在 `hub.go:458-462`）。

## 3. WebSocket

- **连接**：`GET /api/v1/space/ws?room_id=&participant_id=`（注册 `space_routes.go:60`，参数校验 `space_routes.go:171-183`）。连上后先收 `ready {type, self_id, snapshot}`（`hub.go:145-150`），成员变化时收 `snapshot {type, snapshot}`（`hub.go:152-156`）。

上行帧（`type` 字段分发，`space_routes.go:258-296`）：

| type | 字段 | 说明 |
|---|---|---|
| `pose` | `x, z, yaw, stance`（`space_routes.go:154-159`） | 本地位姿；`stance` 仅 `STANDING`/`SITTING`，非法回落站立（`hub.go:31-34,296-301`） |
| `interact` | `target_id, kind`（`space_routes.go:161-164`） | `kind` 白名单 `wave`/`heart`/`greet`/`nod`（`hub.go:60-65`） |
| `battle_start` | 无（`space_routes.go:277-280`） | 仅房主；重复开局报错 |
| `battle_action` | `action, target_id`（`space_routes.go:166-169`） | `action` = `attack`/`guard`（见 §4） |
| `battle_end` | 无（`space_routes.go:290-293`） | 仅房主提前结束 |

下行帧：

| type | 字段 | 说明 |
|---|---|---|
| `pose` | `participant_id, x, z, yaw, stance, updated_at`（`hub.go:158-167`） | room 坐标（未校准回退本地值，见 §5） |
| `interaction` | `id, room_id, from_id, from_name, target_id, kind, created_at`（`hub.go:170-179`） | 转发给目标与发送者（`hub.go:789-792`） |
| `battle` | 见 §4（`battle.go:62-76`） | 服务端裁定后广播全房 |
| `error` | `type, detail`（`hub.go:181-185`） | 单连接定向错误，不广播；未知类型也回此帧（`space_routes.go:294-295`） |

- 快照里成员位姿字段为 `id, display_name, persona_id, is_host, x, z, yaw, stance, online, updated_at, calibration_ready, distance_meters, bearing_degrees`（`hub.go:93-108`，room 坐标）。

## 4. 对战规则

- **模式判定**：房主 `battle_start` 时，房间仅 1 人 → 练习模式；≥2 人 → 竞技模式（`practice := len(participants) < 2`，`battle.go:144`）。练习开局后第二人加入不自动切换、但新成员满血入场（`hub.go:529-534`），须房主结束重开才回竞技。
- **数值**：满血 100（`BattleMaxHP`，`battle.go:13`）；普通攻击伤害 14（`battle.go:15`）、冷却 900ms（`battle.go:17`）；格挡持续 2s（`battle.go:19`）内受伤减半（`damage /= 2`，`battle.go:259-261`，即 14→7）、格挡冷却 5s（`battle.go:21`）。冷却由服务端时间戳裁定（`battle.go:196-200,217-224`）。
- **练习模式**：不判胜负、不自动结束；攻击忽略 `target_id` 全打训练木桩（`battle.go:220-222`），木桩 100 血（`battle.go:146-148`），归零立即重置满血并广播 `dummy_down`（`battle.go:227-230`）；格挡仅作动作练习，仍走 2s/5s 规则（`battle.go:195-215`）。
- **结束条件**：竞技模式目标血量归零判负（`battle.go:264-267`），仅剩 ≤1 人存活自动结束并在 `ended` 帧带 `winner_id`（`battle.go:272-280`）；成员退出时对剩余存活者裁定获胜（`battle.go:340-365`，练习模式跳过）；房主 `battle_end` 提前结束、`winner_id` 为空（`battle.go:318-335`）。
- **`battle` 帧**（`type:"battle"`，结构 `battle.go:62-76`：恒有 `kind, room_id, hps, at`，按 kind 选带 `from_id/from_name/target_id/action/damage/practice/dummy_hp/winner_id`；其中 `practice`/`dummy_hp`/`winner_id` 等为 `omitempty`，无值时省略、竞技帧不出现（`battle.go:66-75`））：

| kind | 携带字段（除恒有外） | 触发 |
|---|---|---|
| `started` | `from_id, from_name, practice, dummy_hp`（`battle.go:157-167`） | 开局，`hps` 全员满血 |
| `hit` | `from_id, from_name, target_id, action, damage`；练习时另有 `practice, dummy_hp` 无 `target_id`（`battle.go:231-243,282-294`） | 命中未致倒下 |
| `down` | 同 `hit`（`battle.go:270-273`） | 目标归零但场上仍 >1 人 |
| `dummy_down` | 同练习 `hit`，但 `dummy_hp` 已重置为 100（`battle.go:226-243`） | 木桩归零 |
| `ended` | 自然结束带 `winner_id`（`battle.go:274-294`）；房主结束无 `winner_id`、带 `practice/dummy_hp`（`battle.go:326-335`）；退出裁定带 `winner_id`、无动作字段（`battle.go:358-365`） | 对局结束 |
| `guard` | `from_id, from_name, action:"guard"`，练习时带 `practice, dummy_hp`（`battle.go:202-213`） | 格挡成功 |

- **状态快照**：`snapshot.battle` / `BattleState{active, started_at, ended_at?, winner_id?, practice, dummy_hp, hps}`（`battle.go:38-46`）。非法动作回 `error` 帧，常见文案见 `battle.go:26-33`（非房主/已开始/未开始/冷却/目标无效/目标已倒/自身已倒/未知动作）。竞技模式 `target_id` 为空、自打或不存在均判无效（`battle.go:247-256`）。

## 5. 常见坑

- **未校准不可信**：未校准时 `broadcastPoseLocked` 回退广播本地原始位姿冒充 room 坐标（`hub.go:1050-1055`，注释原文）。客户端必须以 `snapshot.calibrated` 为准：未校准时**不得渲染远端替身、不得显示精确距离/方位**（`distance_meters`/`bearing_degrees` 仅在双方都有 room 位姿时才填，`hub.go:998-1001`）。
- **血量以服务端为准**：`battle` 帧与快照的 `hps` 都是**全量血量表**（`battle.go:78-84`），不是增量。客户端不得自行扣血，只按 `hps`/`dummy_hp` 渲染血条；伤害数值只看 `damage` 字段做飘字/特效。
- **先本地变换再上报会双重变换**（见 §1）；**先连 WS 后校准**亦可，但校准完成前远端位姿不可信。
