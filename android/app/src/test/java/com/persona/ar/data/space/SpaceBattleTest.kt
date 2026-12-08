package com.persona.ar.data.space

import com.google.gson.Gson
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 对战协议（快照 battle 字段 + battle 下行帧）的 Gson 解析回归，
 * 以及 HP 百分比 / 冷却剩余这类与服务端无关的纯函数。
 */
class SpaceBattleTest {

    private val gson = Gson()

    private val activeSnapshotJson = """{"room_id":"r_battle","code":"B7X2Q1","host_id":"p_h","calibrated":true,"participants":[],"battle":{"active":true,"started_at":1765000000000,"hps":{"p_h":86,"p_g":100}}}"""

    @Test
    fun `snapshot battle deserializes snake case state and full hps`() {
        val snapshot = gson.fromJson(activeSnapshotJson, SpaceSnapshot::class.java)
        val battle = requireNotNull(snapshot.battle)
        assertTrue(battle.active)
        assertEquals(1765000000000L, battle.startedAt)
        assertEquals("未结束的一局 ended_at 应为 0", 0L, battle.endedAt)
        assertEquals("未结束的一局 winner_id 应为空", "", battle.winnerId)
        assertEquals(2, battle.hps.size)
        assertEquals(86, battle.hps["p_h"] ?: -1)
        assertEquals(100, battle.hps["p_g"] ?: -1)
    }

    @Test
    fun `snapshot without battle keeps battle null`() {
        val json = """{"room_id":"r_1","code":"AAAAAA","host_id":"p_h","calibrated":false,"participants":[]}"""
        val snapshot = gson.fromJson(json, SpaceSnapshot::class.java)
        assertNull("没有 battle 字段时必须为 null", snapshot.battle)
    }

    @Test
    fun `practice snapshot deserializes practice flag and dummy hp`() {
        val json = """{"room_id":"r_solo","code":"SOLO01","host_id":"p_h","calibrated":false,"participants":[],"battle":{"active":true,"started_at":1765000000000,"practice":true,"dummy_hp":86,"hps":{"p_h":100}}}"""
        val battle = requireNotNull(gson.fromJson(json, SpaceSnapshot::class.java).battle)
        assertTrue(battle.active)
        assertTrue("单人开局应标记练习模式", battle.practice)
        assertEquals(86, battle.dummyHp)
        assertEquals(100, battle.hps["p_h"] ?: -1)
    }

    @Test
    fun `competitive battle defaults practice flag and dummy hp`() {
        val battle = requireNotNull(gson.fromJson(activeSnapshotJson, SpaceSnapshot::class.java).battle)
        assertFalse("竞技对战不应带练习标记", battle.practice)
        assertEquals(0, battle.dummyHp)
    }

    @Test
    fun `ended battle snapshot keeps winner id and ended at`() {
        val json = """{"room_id":"r_battle","code":"B7X2Q1","host_id":"p_h","calibrated":true,"participants":[],"battle":{"active":false,"started_at":1765000000000,"ended_at":1765000030000,"winner_id":"p_g","hps":{"p_h":0,"p_g":58}}}"""
        val battle = requireNotNull(gson.fromJson(json, SpaceSnapshot::class.java).battle)
        assertFalse(battle.active)
        assertEquals(1765000030000L, battle.endedAt)
        assertEquals("p_g", battle.winnerId)
        assertEquals(0, battle.hps["p_h"] ?: -1)
        assertEquals(58, battle.hps["p_g"] ?: -1)
    }

    @Test
    fun `battle hit frame deserializes full hps`() {
        val json = """{"type":"battle","kind":"hit","room_id":"r_battle","from_id":"p_g","from_name":"阿澈","target_id":"p_h","action":"attack","damage":14,"hps":{"p_h":86,"p_g":100},"at":1765000005000}"""
        val message = gson.fromJson(json, SpaceBattleMessage::class.java)
        assertEquals(SpaceBattleKind.HIT, message.kind)
        assertEquals("r_battle", message.roomId)
        assertEquals("p_g", message.fromId)
        assertEquals("阿澈", message.fromName)
        assertEquals("p_h", message.targetId)
        assertEquals(SpaceBattleAction.ATTACK, message.action)
        assertEquals(14, message.damage)
        assertEquals(86, message.hps["p_h"] ?: -1)
        assertEquals(100, message.hps["p_g"] ?: -1)
        assertEquals(1765000005000L, message.at)
        assertEquals("", message.winnerId)
    }

    @Test
    fun `battle ended frame defaults omitted optional fields`() {
        val json = """{"type":"battle","kind":"ended","room_id":"r_battle","hps":{"p_h":0,"p_g":58},"winner_id":"p_g","at":1765000020000}"""
        val message = gson.fromJson(json, SpaceBattleMessage::class.java)
        assertEquals(SpaceBattleKind.ENDED, message.kind)
        assertEquals("", message.fromId)
        assertEquals("", message.fromName)
        assertEquals("", message.targetId)
        assertEquals("", message.action)
        assertEquals(0, message.damage)
        assertEquals("p_g", message.winnerId)
        assertEquals(0, message.hps["p_h"] ?: -1)
    }

    @Test
    fun `battle guard frame has no target or damage`() {
        val json = """{"type":"battle","kind":"guard","room_id":"r_battle","from_id":"p_h","from_name":"小林","action":"guard","hps":{"p_h":86,"p_g":74},"at":1765000006000}"""
        val message = gson.fromJson(json, SpaceBattleMessage::class.java)
        assertEquals(SpaceBattleKind.GUARD, message.kind)
        assertEquals(SpaceBattleAction.GUARD, message.action)
        assertEquals("", message.targetId)
        assertEquals(0, message.damage)
        assertEquals(74, message.hps["p_g"] ?: -1)
    }

    @Test
    fun `dummy down frame deserializes reset dummy hp`() {
        val json = """{"type":"battle","kind":"dummy_down","room_id":"r_solo","from_id":"p_h","from_name":"小林","action":"attack","damage":14,"practice":true,"dummy_hp":100,"hps":{"p_h":100},"at":1765000009000}"""
        val message = gson.fromJson(json, SpaceBattleMessage::class.java)
        assertEquals(SpaceBattleKind.DUMMY_DOWN, message.kind)
        assertTrue(message.practice)
        assertEquals("木桩倒地后服务端会重置为满血", 100, message.dummyHp)
        assertEquals(14, message.damage)
        assertEquals("", message.targetId)
        assertEquals("", message.winnerId)
    }

    @Test
    fun `hp percent clamps into zero to one hundred`() {
        assertEquals(100, SpaceBattleRules.hpPercent(100))
        assertEquals(86, SpaceBattleRules.hpPercent(86))
        assertEquals(1, SpaceBattleRules.hpPercent(1))
        assertEquals(0, SpaceBattleRules.hpPercent(0))
        assertEquals(0, SpaceBattleRules.hpPercent(-14))
        assertEquals(100, SpaceBattleRules.hpPercent(140))
        assertEquals(25, SpaceBattleRules.hpPercent(50, maxHp = 200))
        assertEquals(0, SpaceBattleRules.hpPercent(50, maxHp = 0))
    }

    @Test
    fun `cooldown remaining never goes negative`() {
        assertEquals(900L, SpaceBattleRules.cooldownRemainingMs(nowMs = 1_000L, readyAtMs = 1_900L))
        assertEquals(0L, SpaceBattleRules.cooldownRemainingMs(1_900L, 1_900L))
        assertEquals(0L, SpaceBattleRules.cooldownRemainingMs(2_000L, 1_900L))
        assertFalse(SpaceBattleRules.isReady(1_000L, 1_900L))
        assertTrue(SpaceBattleRules.isReady(1_900L, 1_900L))
        assertTrue(SpaceBattleRules.isReady(2_000L, 1_900L))
    }

    @Test
    fun `battle kind and action whitelist match protocol`() {
        assertEquals(listOf("started", "hit", "down", "dummy_down", "ended", "guard"), SpaceBattleKind.ALL)
        assertTrue(SpaceBattleKind.isSupported("started"))
        assertTrue(SpaceBattleKind.isSupported("guard"))
        assertTrue(SpaceBattleKind.isSupported("dummy_down"))
        assertFalse(SpaceBattleKind.isSupported("revive"))
        assertTrue(SpaceBattleAction.isSupported("attack"))
        assertTrue(SpaceBattleAction.isSupported("guard"))
        assertFalse(SpaceBattleAction.isSupported("heal"))
    }
}
