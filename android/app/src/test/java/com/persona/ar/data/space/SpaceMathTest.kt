package com.persona.ar.data.space

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.math.cos
import kotlin.math.sin

class SpaceMathTest {

    private fun transform(
        originX: Double = 0.0,
        originZ: Double = 0.0,
        yawDeg: Double = 0.0,
        scale: Double = 1.0
    ) = SpaceTransform(
        originX = originX,
        originZ = originZ,
        yawDeg = yawDeg,
        scale = scale,
        valid = true,
        quality = 1.0
    )

    @Test
    fun `wrapDegrees normalizes into half open range`() {
        assertEquals(0.0, SpaceMath.wrapDegrees(0.0), 1e-12)
        assertEquals(37.5, SpaceMath.wrapDegrees(37.5), 1e-12)
        assertEquals(-37.5, SpaceMath.wrapDegrees(-37.5), 1e-12)
        assertEquals(-179.0, SpaceMath.wrapDegrees(181.0), 1e-12)
        assertEquals(179.0, SpaceMath.wrapDegrees(-181.0), 1e-12)
        assertEquals(-1.0, SpaceMath.wrapDegrees(359.0), 1e-12)
        assertEquals(0.0, SpaceMath.wrapDegrees(360.0), 1e-12)
        assertEquals(-180.0, SpaceMath.wrapDegrees(540.0), 1e-12)
    }

    @Test
    fun `wrapDegrees boundary at plus minus 180`() {
        assertEquals(-180.0, SpaceMath.wrapDegrees(180.0), 1e-12)
        assertEquals(-180.0, SpaceMath.wrapDegrees(-180.0), 1e-12)
        assertEquals(-179.0, SpaceMath.wrapDegrees(181.0), 1e-12)
        assertEquals(179.0, SpaceMath.wrapDegrees(-181.0), 1e-12)
    }

    @Test
    fun `localToRoom rotates 90 degrees as contract formula`() {
        // 契约 1.1：θ=90° 时 (1,0) → (0,-1)
        val (rx, rz, yaw) = SpaceMath.localToRoom(transform(yawDeg = 90.0), 1.0, 0.0, 0.0)
        assertEquals(0.0, rx, 1e-12)
        assertEquals(-1.0, rz, 1e-12)
        assertEquals(90.0, yaw, 1e-12)

        // 反方向样例：(0,1) 顺时针旋转 90° 后落在 (1,0)
        val (rx2, rz2, _) = SpaceMath.localToRoom(transform(yawDeg = 90.0), 0.0, 1.0, 0.0)
        assertEquals(1.0, rx2, 1e-12)
        assertEquals(0.0, rz2, 1e-12)
    }

    @Test
    fun `localToRoom applies scale and translation`() {
        val t = transform(originX = 0.5, originZ = -0.25, yawDeg = 0.0, scale = 2.0)
        val (rx, rz, yaw) = SpaceMath.localToRoom(t, x = 1.0, z = 1.5, yawDeg = 10.0)
        assertEquals(2.5, rx, 1e-12)
        assertEquals(2.75, rz, 1e-12)
        assertEquals(10.0, yaw, 1e-12)
    }

    @Test
    fun `roomToLocal reverses localToRoom within tolerance`() {
        val t = transform(originX = -0.4, originZ = 0.7, yawDeg = 52.0, scale = 1.15)
        val samples = listOf(
            Triple(-1.2, 0.35, -170.0),
            Triple(0.0, 0.0, 0.0),
            Triple(2.4, -1.8, 90.0),
            Triple(0.63, 2.1, 179.0),
            Triple(-3.0, -3.0, -45.0)
        )
        for ((x, z, yaw) in samples) {
            val (roomX, roomZ, roomYaw) = SpaceMath.localToRoom(t, x, z, yaw)
            val (localX, localZ, localYaw) = SpaceMath.roomToLocal(t, roomX, roomZ, roomYaw)
            assertEquals("x=$x 往返误差应小于 1e-9", x, localX, 1e-9)
            assertEquals("z=$z 往返误差应小于 1e-9", z, localZ, 1e-9)
            assertEquals("yaw=$yaw 往返误差应小于 1e-9", SpaceMath.wrapDegrees(yaw), localYaw, 1e-9)
        }
    }

    @Test
    fun `yaw shifts by transform yaw and wraps`() {
        assertEquals(47.0, SpaceMath.localToRoom(transform(yawDeg = 37.0), 0.0, 0.0, 10.0).third, 1e-12)
        assertEquals(-153.0, SpaceMath.localToRoom(transform(yawDeg = 37.0), 0.0, 0.0, 170.0).third, 1e-12)
        assertEquals(-90.0, SpaceMath.localToRoom(transform(yawDeg = 90.0), 0.0, 0.0, 180.0).third, 1e-12)
    }

    @Test
    fun `distanceMeters matches pythagorean samples`() {
        assertEquals(5.0, SpaceMath.distanceMeters(0.0, 0.0, 3.0, 4.0), 1e-12)
        assertEquals(10.0, SpaceMath.distanceMeters(1.0, 2.0, 7.0, 10.0), 1e-12)
        assertEquals(0.5, SpaceMath.distanceMeters(-0.15, 0.2, 0.15, 0.6), 1e-12)
        assertEquals(0.0, SpaceMath.distanceMeters(0.4, -0.4, 0.4, -0.4), 0.0)
    }

    @Test
    fun `bearingDegrees known samples with right side positive`() {
        // 正右方（+x）= +90°
        assertEquals(90.0, SpaceMath.bearingDegrees(0.0, 0.0, 0.0, 1.0, 0.0), 1e-12)
        // 正左方（-x）= -90°
        assertEquals(-90.0, SpaceMath.bearingDegrees(0.0, 0.0, 0.0, -1.0, 0.0), 1e-12)
        // 正前方（+z）
        assertEquals(0.0, SpaceMath.bearingDegrees(0.0, 0.0, 0.0, 0.0, 1.0), 1e-12)
        // 正后方（-z）归一化为 -180°
        assertEquals(-180.0, SpaceMath.bearingDegrees(0.0, 0.0, 0.0, 0.0, -1.0), 1e-12)
        // 自己朝右 30°，正前方的目标应在左前方 -30°
        assertEquals(-30.0, SpaceMath.bearingDegrees(0.0, 0.0, 30.0, 0.0, 1.0), 1e-12)
        // 目标在距离 1 米的右前方 45°
        val rad = Math.toRadians(45.0)
        assertEquals(45.0, SpaceMath.bearingDegrees(0.0, 0.0, 0.0, sin(rad), cos(rad)), 1e-12)
    }

    @Test
    fun `bearingDegrees covers eight directions around self`() {
        val angles = listOf(-180.0, -135.0, -90.0, -45.0, 0.0, 45.0, 90.0, 135.0, 180.0)
        val distance = 1.24
        for (angle in angles) {
            val rad = Math.toRadians(angle)
            val tx = sin(rad) * distance
            val tz = cos(rad) * distance
            assertEquals(
                "angle=$angle 的方位角应等于 wrap(angle)",
                SpaceMath.wrapDegrees(angle),
                SpaceMath.bearingDegrees(0.0, 0.0, 0.0, tx, tz),
                1e-9
            )
        }
    }

    @Test
    fun `roomToLocal with zero scale stays finite`() {
        val t = transform(originX = 1.0, originZ = 1.0, yawDeg = 30.0, scale = 0.0)
        val (x, z, yaw) = SpaceMath.roomToLocal(t, 2.0, 3.0, 50.0)
        assertTrue("x 不应为 NaN/Infinity", x.isFinite())
        assertTrue("z 不应为 NaN/Infinity", z.isFinite())
        assertEquals(20.0, yaw, 1e-12)
    }

}
