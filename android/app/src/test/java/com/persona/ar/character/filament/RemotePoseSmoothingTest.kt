package com.persona.ar.character.filament

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class RemotePoseSmoothingTest {

    @Test
    fun `平滑系数在半个半衰期时约为 0_29`() {
        val a = smoothingAlpha(REMOTE_POSE_HALF_LIFE_NANOS / 2)
        assertEquals(0.29f, a, 0.02f)
    }

    @Test
    fun `平滑系数边界`() {
        assertEquals(0f, smoothingAlpha(0L), 1e-6f)
        assertEquals(1f, smoothingAlpha(10_000_000_000L), 1e-4f)
        assertEquals(1f, smoothingAlpha(16_000_000L, halfLifeNanos = 0L), 1e-6f)
    }

    @Test
    fun `角度插值走最短弧`() {
        // 170° → -170° 走 20° 短弧，中点为 ±180°（归一化后统一为 -180°）
        val crossed = lerpAngleDegrees(170f, -170f, 0.5f)
        assertEquals(-180f, crossed, 0.5f)
        val back = lerpAngleDegrees(-170f, 170f, 0.5f)
        assertEquals(-180f, back, 0.5f)
        assertEquals(10f, lerpAngleDegrees(0f, 20f, 0.5f), 1e-3f)
    }

    @Test
    fun `跳变吸附判定`() {
        assertTrue(shouldSnapRemotePose(false, 0f, 0f))
        assertFalse(shouldSnapRemotePose(true, 0.3f, 20f))
        assertTrue(shouldSnapRemotePose(true, 2f, 0f))
        assertTrue(shouldSnapRemotePose(true, 0.2f, 120f))
    }
}