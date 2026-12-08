package com.persona.ar.data.space

import com.google.gson.annotations.SerializedName

/**
 * 共享空间（Space）协议 v1 的数据模型。
 *
 * 约定：
 * - JSON 字段为 snake_case，使用 [SerializedName] 映射，Gson 可直接反序列化；
 * - 坐标单位为米，只关心水平桌面平面 (x, z)，y 轴向上；
 * - 角度单位为「度」，时间戳为毫秒。
 */

/** 桌面平面上的一个校准点（位于参与者本地 AR 世界坐标系） */
data class SpacePoint(
    val x: Double,
    val z: Double
)

/**
 * 本地坐标系 → 房间坐标系的二维相似变换：
 * `p_room = scale * R(yawDeg) * p_local + (originX, originZ)`。
 * 房间系由房主的两点校准定义，A 对应 (0,0)，B 对应 (0, d)。
 */
data class SpaceTransform(
    @SerializedName("origin_x") val originX: Double,
    @SerializedName("origin_z") val originZ: Double,
    @SerializedName("yaw_deg") val yawDeg: Double,
    val scale: Double,
    val valid: Boolean,
    val quality: Double
)

/** 房间内的一名成员；距离与方位由服务端以当前连接自己的位姿为基准计算 */
data class SpaceParticipant(
    val id: String,
    @SerializedName("display_name") val displayName: String,
    @SerializedName("persona_id") val personaId: String,
    @SerializedName("is_host") val isHost: Boolean,
    val x: Double,
    val z: Double,
    val yaw: Double,
    val stance: String,
    val online: Boolean,
    @SerializedName("updated_at") val updatedAt: Long,
    @SerializedName("calibration_ready") val calibrationReady: Boolean,
    @SerializedName("distance_meters") val distanceMeters: Double,
    @SerializedName("bearing_degrees") val bearingDegrees: Double
)

/** 当前连接自己在房间中的身份；未完成双方校准或变换无效时 transform 为 null */
data class SpaceSelf(
    val id: String,
    @SerializedName("is_host") val isHost: Boolean,
    @SerializedName("calibration_ready") val calibrationReady: Boolean,
    val transform: SpaceTransform?
)

/** 房间快照：REST 与 WebSocket 共用的唯一权威结构 */
data class SpaceSnapshot(
    @SerializedName("room_id") val roomId: String,
    val code: String,
    @SerializedName("host_id") val hostId: String,
    val calibrated: Boolean,
    val participants: List<SpaceParticipant>,
    val self: SpaceSelf?,
    /** 当前对战状态；从未开战或服务端已清空时为 null */
    val battle: SpaceBattle? = null
)

/** POST /rooms 创建房间请求 */
data class SpaceCreateRequest(
    @SerializedName("display_name") val displayName: String,
    @SerializedName("persona_id") val personaId: String,
    /** 稳定安装用户 ID；用于服务端保证同一用户同时只有一个在场替身。 */
    @SerializedName("user_id") val userId: String = ""
)

/** POST /rooms/join 加入房间请求 */
data class SpaceJoinRequest(
    val code: String,
    @SerializedName("display_name") val displayName: String,
    @SerializedName("persona_id") val personaId: String,
    @SerializedName("user_id") val userId: String = ""
)

/** POST /rooms 与 POST /rooms/join 的响应 */
data class SpaceSessionResponse(
    @SerializedName("room_id") val roomId: String,
    val code: String,
    @SerializedName("host_id") val hostId: String,
    @SerializedName("self_id") val selfId: String,
    val snapshot: SpaceSnapshot
)

/** POST /rooms/{roomId}/calibrate 请求：a/b 为参与者本机世界坐标系下桌面平面上的两点 */
data class SpaceCalibrateRequest(
    @SerializedName("participant_id") val participantId: String,
    val a: SpacePoint,
    val b: SpacePoint
)

/** POST /rooms/{roomId}/calibrate 响应 */
data class SpaceCalibrateResponse(
    val ok: Boolean,
    @SerializedName("waiting_for_peer") val waitingForPeer: Boolean,
    val snapshot: SpaceSnapshot
)

/** WebSocket type=pose 消息（服务端广播的成员位姿） */
data class SpacePoseMessage(
    @SerializedName("participant_id") val participantId: String,
    val x: Double,
    val z: Double,
    val yaw: Double,
    val stance: String,
    @SerializedName("updated_at") val updatedAt: Long
)

/** WebSocket type=interaction 消息（一次成员间互动） */
data class SpaceInteractionMessage(
    val id: String,
    @SerializedName("room_id") val roomId: String,
    @SerializedName("from_id") val fromId: String,
    @SerializedName("from_name") val fromName: String,
    @SerializedName("target_id") val targetId: String,
    val kind: String,
    @SerializedName("created_at") val createdAt: Long
)

/**
 * 房间对战状态（快照里的 battle 字段）。
 *
 * 服务端对 ended_at / winner_id 使用 omitempty，因此全部字段都带默认值：
 * Kotlin 会因此生成无参构造，Gson 反序列化时缺失字段保持默认值而不是 null。
 */
data class SpaceBattle(
    val active: Boolean = false,
    @SerializedName("started_at") val startedAt: Long = 0L,
    @SerializedName("ended_at") val endedAt: Long = 0L,
    @SerializedName("winner_id") val winnerId: String = "",
    /** 练习模式：单人开战，没有真人对手，攻击一律打向训练木桩 */
    val practice: Boolean = false,
    /** 练习模式训练木桩剩余血量（0..100）；竞技模式为 0 */
    @SerializedName("dummy_hp") val dummyHp: Int = 0,
    /** 全量血量：participantId → 剩余 HP（0..100） */
    val hps: Map<String, Int> = emptyMap()
)

/** WebSocket type=battle 下行帧（started / hit / down / dummy_down / ended / guard） */
data class SpaceBattleMessage(
    @SerializedName("room_id") val roomId: String = "",
    val kind: String = "",
    @SerializedName("from_id") val fromId: String = "",
    @SerializedName("from_name") val fromName: String = "",
    @SerializedName("target_id") val targetId: String = "",
    val action: String = "",
    val damage: Int = 0,
    /** 练习模式帧标记；竞技模式下服务端省略该字段，默认 false */
    val practice: Boolean = false,
    /** 练习模式训练木桩剩余血量；竞技模式下服务端省略该字段，默认 0 */
    @SerializedName("dummy_hp") val dummyHp: Int = 0,
    /** 服务端裁定后的全量血量，客户端不得自行扣血 */
    val hps: Map<String, Int> = emptyMap(),
    @SerializedName("winner_id") val winnerId: String = "",
    val at: Long = 0L
)

/** 对战上行动作取值（与协议一致） */
object SpaceBattleAction {
    const val ATTACK = "attack"
    const val GUARD = "guard"

    fun isSupported(action: String): Boolean = action == ATTACK || action == GUARD
}

/** 对战下行帧 kind 白名单（与协议一致） */
object SpaceBattleKind {
    const val STARTED = "started"
    const val HIT = "hit"
    const val DOWN = "down"
    /** 练习模式木桩被击倒并重置满血 */
    const val DUMMY_DOWN = "dummy_down"
    const val ENDED = "ended"
    const val GUARD = "guard"

    val ALL: List<String> = listOf(STARTED, HIT, DOWN, DUMMY_DOWN, ENDED, GUARD)

    fun isSupported(kind: String): Boolean = kind in ALL
}

/**
 * 对战 v1 规则常量与纯函数。
 *
 * 服务端是冷却与伤害的唯一裁定方，客户端只做展示与「格挡按钮本地置灰」的体验兜底，
 * 不得据此自行扣血或判定胜负。
 */
object SpaceBattleRules {
    const val MAX_HP = 100
    const val ATTACK_DAMAGE = 14
    const val ATTACK_COOLDOWN_MS = 900L
    const val GUARD_DURATION_MS = 2_000L
    const val GUARD_COOLDOWN_MS = 5_000L

    /** 血量百分比（0..100，四舍五入）；非正数归零，超过上限按满血 */
    fun hpPercent(hp: Int, maxHp: Int = MAX_HP): Int {
        if (maxHp <= 0) return 0
        val clamped = hp.coerceIn(0, maxHp)
        return ((clamped.toLong() * 100L + maxHp / 2) / maxHp).toInt()
    }

    /** 冷却剩余毫秒：已就绪时为 0，不会出现负数 */
    fun cooldownRemainingMs(nowMs: Long, readyAtMs: Long): Long =
        (readyAtMs - nowMs).coerceAtLeast(0L)

    fun isReady(nowMs: Long, readyAtMs: Long): Boolean = nowMs >= readyAtMs
}

/** 位姿 stance 的协议取值（服务端只接受这两种，非法值回落到 STANDING） */
object SpaceStance {
    const val STANDING = "STANDING"
    const val SITTING = "SITTING"

    /** 任意输入归一化为协议允许的 stance */
    fun normalize(raw: String?): String = if (raw == SITTING) SITTING else STANDING
}

/** 成员互动类型白名单（与协议一致） */
object SpaceInteractionKind {
    /** 挥手 */
    const val WAVE = "wave"
    /** 比心 */
    const val HEART = "heart"
    /** 打招呼 */
    const val GREET = "greet"
    /** 点头 */
    const val NOD = "nod"

    val ALL: List<String> = listOf(WAVE, HEART, GREET, NOD)

    fun isSupported(kind: String): Boolean = kind in ALL
}
