package com.persona.ar.character.animation

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class FigureAppearTest {

    @Test
    fun `starts at 88 percent and reaches full scale at duration`() {
        assertEquals(FigureAppear.START_SCALE, FigureAppear.scaleAt(0L), 1e-5f)
        assertEquals(1f, FigureAppear.scaleAt(FigureAppear.DURATION_NANOS), 1e-5f)
        assertEquals(1f, FigureAppear.scaleAt(FigureAppear.DURATION_NANOS * 5), 1e-5f)
    }

    @Test
    fun `curve is monotonic and stays within bounds`() {
        var last = FigureAppear.scaleAt(0L)
        var step = 0L
        while (step <= FigureAppear.DURATION_NANOS) {
            val s = FigureAppear.scaleAt(step)
            assertTrue("t=$step 缩放不应回退（$last → $s）", s >= last - 1e-6f)
            assertTrue("t=$step 缩放应在 0.88..1.0 之间，实际 $s", s in FigureAppear.START_SCALE - 1e-5f..1f + 1e-5f)
            last = s
            step += FigureAppear.DURATION_NANOS / 32
        }
        assertEquals(1f, last, 1e-5f)
    }

    @Test
    fun `ease out front loads the motion`() {
        val half = FigureAppear.scaleAt(FigureAppear.DURATION_NANOS / 2)
        val linearMid = FigureAppear.START_SCALE + (1f - FigureAppear.START_SCALE) * 0.5f
        assertTrue("半程应已完成大部分放大（easeOut），half=$half linear=$linearMid", half > linearMid + 0.03f)
    }

    @Test
    fun `negative elapsed clamps to start scale`() {
        assertEquals(FigureAppear.START_SCALE, FigureAppear.scaleAt(-5_000_000L), 1e-5f)
    }
}
