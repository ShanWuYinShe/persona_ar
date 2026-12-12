package com.persona.ar.character.filament

import org.junit.Assert.assertEquals
import org.junit.Test

class FigureSizingMathTest {

    @Test
    fun boost_isOneAtReferenceDistance() {
        assertEquals(1f, FigureSizingMath.distanceBoost(0.65f), 1e-4f)
    }

    @Test
    fun boost_growsWhenFar() {
        assertEquals(2f, FigureSizingMath.distanceBoost(1.30f), 1e-4f)
    }

    @Test
    fun boost_isClampedForNearAndVeryFar() {
        assertEquals(1f, FigureSizingMath.distanceBoost(0.2f), 1e-4f)
        assertEquals(FigureSizingMath.MAX_BOOST, FigureSizingMath.distanceBoost(9f), 1e-4f)
    }

    @Test
    fun boost_coversTrackerReestimateRange() {
        // 切换角色/重新锚定时距离可能被重估到 4m 左右，此时仍需明显放大
        assertEquals(6.15f, FigureSizingMath.distanceBoost(4.0f), 1e-2f)
    }
}
