package com.persona.ar.data.space

import kotlin.math.abs
import kotlin.math.atan2
import kotlin.math.cos
import kotlin.math.hypot
import kotlin.math.sin

/**
 * 共享空间坐标数学（纯 Kotlin，无 Android 依赖，可直接 JVM 单测）。
 *
 * 严格对应契约 1.1：
 * - p_room = s * R(θ) * p_local + t，其中 R(θ) 作用在 (x, z)：
 *   `x' = x*cosθ + z*sinθ`，`z' = -x*sinθ + z*cosθ`；
 * - yaw 口径为 atan2(x, z)，旋转后 `yaw_room = yaw_local + θ`；
 * - 角度对外一律使用「度」，内部换算为弧度，结果归一化到 [-180, 180)。
 */
object SpaceMath {

    private val DEG_TO_RAD = Math.PI / 180.0
    private val RAD_TO_DEG = 180.0 / Math.PI

    /** 把任意角度（度）归一化到 [-180, 180)；NaN / Infinity 兜底为 0 */
    fun wrapDegrees(deg: Double): Double {
        if (deg.isNaN() || deg.isInfinite()) return 0.0
        var wrapped = deg % 360.0
        if (wrapped >= 180.0) wrapped -= 360.0
        if (wrapped < -180.0) wrapped += 360.0
        // 去除 -0.0，避免日志与相等判断出现负零
        return if (wrapped == 0.0) 0.0 else wrapped
    }

    /** 本地坐标 → 房间坐标；返回 (x, z, yawDeg) */
    fun localToRoom(
        t: SpaceTransform,
        x: Double,
        z: Double,
        yawDeg: Double
    ): Triple<Double, Double, Double> {
        val theta = t.yawDeg * DEG_TO_RAD
        val cosTheta = cos(theta)
        val sinTheta = sin(theta)
        val rotatedX = x * cosTheta + z * sinTheta
        val rotatedZ = -x * sinTheta + z * cosTheta
        return Triple(
            t.scale * rotatedX + t.originX,
            t.scale * rotatedZ + t.originZ,
            wrapDegrees(yawDeg + t.yawDeg)
        )
    }

    /** 房间坐标 → 本地坐标（渲染远端替身用）；返回 (x, z, yawDeg) */
    fun roomToLocal(
        t: SpaceTransform,
        x: Double,
        z: Double,
        yawDeg: Double
    ): Triple<Double, Double, Double> {
        val theta = t.yawDeg * DEG_TO_RAD
        val cosTheta = cos(theta)
        val sinTheta = sin(theta)
        val dx = x - t.originX
        val dz = z - t.originZ
        // R(-θ) 作用于 (dx, dz)
        val rotatedX = dx * cosTheta - dz * sinTheta
        val rotatedZ = dx * sinTheta + dz * cosTheta
        // scale 为 0 属于无效变换（协议 valid=false），这里兜底为 1 避免产生 Infinity
        val invScale = if (abs(t.scale) < 1e-9) 1.0 else 1.0 / t.scale
        return Triple(
            rotatedX * invScale,
            rotatedZ * invScale,
            wrapDegrees(yawDeg - t.yawDeg)
        )
    }

    /** 水平面两点距离（米） */
    fun distanceMeters(ax: Double, az: Double, bx: Double, bz: Double): Double =
        hypot(bx - ax, bz - az)

    /**
     * 目标相对自己朝向的水平夹角（度）：正=右侧，负=左侧，[-180, 180)。
     * `targetYaw = atan2(tx - sx, tz - sz)`，`bearing = wrap(targetYaw - selfYaw)`。
     */
    fun bearingDegrees(
        selfX: Double,
        selfZ: Double,
        selfYaw: Double,
        targetX: Double,
        targetZ: Double
    ): Double {
        val targetYaw = atan2(targetX - selfX, targetZ - selfZ) * RAD_TO_DEG
        return wrapDegrees(targetYaw - selfYaw)
    }
}
