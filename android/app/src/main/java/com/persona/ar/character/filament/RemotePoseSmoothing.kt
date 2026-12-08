package com.persona.ar.character.filament

import kotlin.math.abs
import kotlin.math.exp
import kotlin.math.ln
import kotlin.math.roundToInt

/** 远端替身位姿平滑：网络 10Hz 左右的位姿直接渲染会一跳一跳，按帧做指数趋近。 */
internal const val REMOTE_POSE_HALF_LIFE_NANOS = 120_000_000L

/** 位置跳变超过该距离（米）直接吸附，避免把“瞬移/重新校准”平滑成一串漂移。 */
internal const val REMOTE_POSE_SNAP_DISTANCE_METERS = 1.2f

/** 朝向跳变超过该角度（度）直接吸附。 */
internal const val REMOTE_POSE_SNAP_YAW_DEGREES = 75f

/** 指数平滑系数：dt 为帧间隔，halfLife 为误差减半所需时间；0→0，远大于 halfLife→1。 */
internal fun smoothingAlpha(dtNanos: Long, halfLifeNanos: Long = REMOTE_POSE_HALF_LIFE_NANOS): Float {
    if (dtNanos <= 0L) return 0f
    if (halfLifeNanos <= 0L) return 1f
    val ratio = dtNanos.toDouble() / halfLifeNanos.toDouble()
    val alpha = 1.0 - exp(-ln(2.0) * ratio)
    return alpha.toFloat().coerceIn(0f, 1f)
}

/** 把角度归一化到 [-180, 180)。 */
internal fun normalizeDegrees(degrees: Float): Float {
    if (!degrees.isFinite()) return 0f
    var value = degrees % 360f
    if (value >= 180f) value -= 360f
    if (value < -180f) value += 360f
    return value
}

/** 按最短弧插值朝向，避免 179°→-179° 时绕一整圈。 */
internal fun lerpAngleDegrees(from: Float, to: Float, alpha: Float): Float {
    val delta = normalizeDegrees(to - from)
    return normalizeDegrees(from + delta * alpha.coerceIn(0f, 1f))
}

/** 单轴线性插值。 */
internal fun lerpFloat(from: Float, to: Float, alpha: Float): Float {
    val a = alpha.coerceIn(0f, 1f)
    return from + (to - from) * a
}

/** 是否应直接吸附（首次、超距、超角度）。 */
internal fun shouldSnapRemotePose(
    hasPrevious: Boolean,
    distanceMeters: Float,
    yawDeltaDegrees: Float
): Boolean {
    if (!hasPrevious) return true
    if (!distanceMeters.isFinite()) return true
    if (distanceMeters > REMOTE_POSE_SNAP_DISTANCE_METERS) return true
    if (abs(normalizeDegrees(yawDeltaDegrees)) > REMOTE_POSE_SNAP_YAW_DEGREES) return true
    return false
}