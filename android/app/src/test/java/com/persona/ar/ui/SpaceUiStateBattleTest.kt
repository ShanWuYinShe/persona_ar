package com.persona.ar.ui

import com.persona.ar.data.space.SpaceBattle
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 练习模式在 UI 派生状态上的判定回归：模式标记、木桩血量与百分比、攻击目标。
 * 练习模式没有真人对手，攻击固定打向训练木桩，因此 battleTarget 必须为 null。
 */
class SpaceUiStateBattleTest {

    private fun neighbor(id: String, distance: Double) = SpaceNeighborUi(
        id = id,
        displayName = id,
        personaId = "hoshino",
        isHost = false,
        roomX = 0.0,
        roomZ = 0.0,
        roomYaw = 0.0,
        stance = "STANDING",
        distanceMeters = distance,
        bearingDegrees = 0.0
    )

    private fun practiceState(active: Boolean = true, dummyHp: Int = 86) = SpaceUiState(
        roomId = "r_solo",
        selfId = "p_h",
        isHost = true,
        participants = emptyList(),
        neighbors = emptyList(),
        battle = SpaceBattle(
            active = active,
            practice = true,
            dummyHp = dummyHp,
            hps = mapOf("p_h" to 100)
        )
    )

    @Test
    fun `practice battle exposes dummy hp and has no attack target`() {
        val state = practiceState().copy(neighbors = listOf(neighbor("p_g", 1.2)))
        assertTrue(state.battleActive)
        assertTrue(state.battlePractice)
        assertEquals(86, state.battleDummyHp)
        assertEquals(86, state.battleDummyHpPercent)
        assertTrue(state.battleSelfAlive)
        assertNull("练习模式没有真人攻击目标", state.battleTarget)
    }

    @Test
    fun `competitive battle keeps nearest alive neighbor as target`() {
        val state = SpaceUiState(
            roomId = "r_arena",
            selfId = "p_h",
            isHost = true,
            neighbors = listOf(neighbor("p_far", 3.0), neighbor("p_near", 1.2)),
            battle = SpaceBattle(
                active = true,
                hps = mapOf("p_h" to 100, "p_far" to 100, "p_near" to 100)
            )
        )
        assertFalse(state.battlePractice)
        assertEquals(0, state.battleDummyHp)
        assertEquals("p_near", state.battleTarget?.id)
    }

    @Test
    fun `competitive battle skips downed neighbors`() {
        val state = SpaceUiState(
            roomId = "r_arena",
            selfId = "p_h",
            isHost = true,
            neighbors = listOf(neighbor("p_down", 1.0), neighbor("p_alive", 2.0)),
            battle = SpaceBattle(
                active = true,
                hps = mapOf("p_h" to 100, "p_down" to 0, "p_alive" to 100)
            )
        )
        assertEquals("p_alive", state.battleTarget?.id)
    }

    @Test
    fun `ended practice keeps practice flag without active battle`() {
        val state = practiceState(active = false, dummyHp = 44)
        assertFalse(state.battleActive)
        assertTrue("结束后仍保留练习标记，用于展示练习结果", state.battlePractice)
        assertEquals(44, state.battleDummyHp)
        assertEquals(44, state.battleDummyHpPercent)
        assertNull(state.battleTarget)
    }
}
