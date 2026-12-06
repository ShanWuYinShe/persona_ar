package com.persona.ar.ui

import com.persona.ar.data.model.ActionType
import com.persona.ar.data.space.SpaceParticipant
import com.persona.ar.data.space.SpaceTransform

/**
 * 共享空间在 UI 层的投影状态（ViewModel 持有；不直接暴露协议原始快照）。
 */
data class SpaceNeighborUi(
    val id: String,
    val displayName: String,
    val personaId: String,
    val isHost: Boolean,
    val roomX: Double,
    val roomZ: Double,
    val roomYaw: Double,
    val stance: String,
    val distanceMeters: Double,
    val bearingDegrees: Double,
    val online: Boolean = true,
    /** 对方是否已上报过真实位姿；false 时不应渲染替身 */
    val hasPose: Boolean = true,
    /** 最近一次收到该成员互动时临时播放的动作（挥手/比心等），播完回落 IDLE */
    val action: ActionType = ActionType.IDLE,
    val actionStartedAtNanos: Long = 0L
)

data class SpaceUiState(
    val isDialogOpen: Boolean = false,
    val roomId: String? = null,
    val roomCode: String? = null,
    val selfId: String? = null,
    val selfDisplayName: String = "",
    val isHost: Boolean = false,
    val calibrated: Boolean = false,
    /** 自己是否已提交两个校准点（对方可能还在采集） */
    val selfCalibrated: Boolean = false,
    val waitingForPeer: Boolean = false,
    val transform: SpaceTransform? = null,
    /** 房间成员原始列表（含自己），供共享空间面板展示；距离/方位取本机实时口径 */
    val participants: List<SpaceParticipant> = emptyList(),
    val neighbors: List<SpaceNeighborUi> = emptyList(),
    /** 0=未在校准；1=等待轻触 A；2=等待轻触 B；3=已提交等待对方/房间对齐 */
    val calibrationStep: Int = 0,
    /** 已采集校准点的屏幕归一化坐标（用于 AR 层绘制 A/B 标记） */
    val calibrationScreens: List<Pair<Float, Float>> = emptyList(),
    /** 已采集的本地世界坐标点（x, z） */
    val calibrationWorldPoints: List<Pair<Double, Double>> = emptyList(),
    val isBusy: Boolean = false,
    val errorText: String? = null,
    val toastText: String? = null,
    /** 当前点开互动面板的成员 id；null 表示面板关闭 */
    val interactionTargetId: String? = null
) {
    val isInRoom: Boolean get() = roomId != null

    val calibrationActive: Boolean get() = calibrationStep in 1..3

    /** 可渲染/可交互的附近替身（已上报位姿的成员，按距离排序） */
    val visibleNeighbors: List<SpaceNeighborUi>
        get() = neighbors.filter { it.online && it.hasPose && it.id != selfId }.sortedBy { it.distanceMeters }
}