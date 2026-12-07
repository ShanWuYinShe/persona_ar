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
    val self: SpaceSelf?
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
