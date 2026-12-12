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
}
