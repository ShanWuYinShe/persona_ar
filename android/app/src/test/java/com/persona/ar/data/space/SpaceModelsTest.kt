package com.persona.ar.data.space

import com.google.gson.Gson
import com.google.gson.JsonParser
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class SpaceModelsTest {

    private val gson = Gson()

    /** 契约 1.2 中给出的权威快照样例 */
    private val snapshotJson = """{"room_id":"r_ab12cd","code":"A7K2Q9","host_id":"p_h","calibrated":true,"participants":[{"id":"p_h","display_name":"小林","persona_id":"hoshino","is_host":true,"x":0.0,"z":0.0,"yaw":0.0,"stance":"STANDING","online":true,"updated_at":1765000000000,"calibration_ready":true,"distance_meters":1.24,"bearing_degrees":37.5}],"self":{"id":"p_h","is_host":true,"calibration_ready":true,"transform":{"origin_x":-0.4,"origin_z":0.7,"yaw_deg":52.0,"scale":1.0,"valid":true,"quality":0.96}}}"""

    @Test
    fun `contract snapshot json deserializes into models`() {
        val snapshot = gson.fromJson(snapshotJson, SpaceSnapshot::class.java)
        assertEquals("r_ab12cd", snapshot.roomId)
        assertEquals("A7K2Q9", snapshot.code)
        assertEquals("p_h", snapshot.hostId)
        assertTrue(snapshot.calibrated)

        assertEquals(1, snapshot.participants.size)
        val participant = snapshot.participants[0]
        assertEquals("p_h", participant.id)
        assertEquals("小林", participant.displayName)
        assertEquals("hoshino", participant.personaId)
        assertTrue(participant.isHost)
        assertEquals(0.0, participant.x, 0.0)
        assertEquals(0.0, participant.z, 0.0)
        assertEquals(0.0, participant.yaw, 0.0)
        assertEquals(SpaceStance.STANDING, participant.stance)
        assertTrue(participant.online)
        assertEquals(1765000000000L, participant.updatedAt)
        assertTrue(participant.calibrationReady)
        assertEquals(1.24, participant.distanceMeters, 0.0)
        assertEquals(37.5, participant.bearingDegrees, 0.0)

        val self = snapshot.self
        assertEquals("p_h", self?.id)
        assertTrue(self?.isHost == true)
        assertTrue(self?.calibrationReady == true)
        val transform = self?.transform
        assertEquals(-0.4, transform?.originX ?: Double.NaN, 0.0)
        assertEquals(0.7, transform?.originZ ?: Double.NaN, 0.0)
        assertEquals(52.0, transform?.yawDeg ?: Double.NaN, 0.0)
        assertEquals(1.0, transform?.scale ?: Double.NaN, 0.0)
        assertTrue(transform?.valid == true)
        assertEquals(0.96, transform?.quality ?: Double.NaN, 0.0)
    }

    @Test
    fun `missing transform and missing self deserialize to null`() {
        val selfWithoutTransform = """{"room_id":"r_1","code":"AAAAAA","host_id":"p_h","calibrated":false,"participants":[],"self":{"id":"p_h","is_host":true,"calibration_ready":false}}"""
        val snapshotA = gson.fromJson(selfWithoutTransform, SpaceSnapshot::class.java)
        assertNull("缺失 transform 时必须为 null", snapshotA.self?.transform)
        assertFalse(snapshotA.calibrated)

        val withoutSelf = """{"room_id":"r_2","code":"BBBBBB","host_id":"p_h","calibrated":false,"participants":[]}"""
        val snapshotB = gson.fromJson(withoutSelf, SpaceSnapshot::class.java)
        assertNull("缺失 self 时必须为 null", snapshotB.self)
        assertTrue(snapshotB.participants.isEmpty())
    }

    @Test
    fun `create room request serializes snake case fields`() {
        val json = gson.toJson(SpaceCreateRequest(displayName = "小林", personaId = "hoshino"))
        val obj = JsonParser.parseString(json).asJsonObject
        assertEquals("小林", obj.get("display_name").asString)
        assertEquals("hoshino", obj.get("persona_id").asString)
        assertFalse("不得输出驼峰字段", obj.has("displayName"))
        assertFalse("不得输出驼峰字段", obj.has("personaId"))
    }

    @Test
    fun `join room request serializes snake case fields`() {
        val json = gson.toJson(SpaceJoinRequest(code = "A7K2Q9", displayName = "阿澈", personaId = "luna"))
        val obj = JsonParser.parseString(json).asJsonObject
        assertEquals("A7K2Q9", obj.get("code").asString)
        assertEquals("阿澈", obj.get("display_name").asString)
        assertEquals("luna", obj.get("persona_id").asString)
    }

    @Test
    fun `calibrate request serializes participant and nested points`() {
        val request = SpaceCalibrateRequest(
            participantId = "p_h",
            a = SpacePoint(x = -0.35, z = 0.82),
            b = SpacePoint(x = 0.18, z = 0.90)
        )
        val obj = JsonParser.parseString(gson.toJson(request)).asJsonObject
        assertEquals("p_h", obj.get("participant_id").asString)
        val a = obj.getAsJsonObject("a")
        assertEquals(-0.35, a.get("x").asDouble, 0.0)
        assertEquals(0.82, a.get("z").asDouble, 0.0)
        val b = obj.getAsJsonObject("b")
        assertEquals(0.18, b.get("x").asDouble, 0.0)
        assertEquals(0.90, b.get("z").asDouble, 0.0)
    }

    @Test
    fun `session response deserializes room id and snapshot`() {
        val json = """{"room_id":"r_ab12cd","code":"A7K2Q9","host_id":"p_xxx","self_id":"p_xxx","snapshot":""" + snapshotJson + """}"""
        val response = gson.fromJson(json, SpaceSessionResponse::class.java)
        assertEquals("r_ab12cd", response.roomId)
        assertEquals("A7K2Q9", response.code)
        assertEquals("p_xxx", response.hostId)
        assertEquals("p_xxx", response.selfId)
        assertEquals("p_h", response.snapshot.hostId)
        assertEquals(1, response.snapshot.participants.size)
    }

    @Test
    fun `calibrate response deserializes waiting flag`() {
        val json = """{"ok":true,"waiting_for_peer":false,"snapshot":""" + snapshotJson + """}"""
        val response = gson.fromJson(json, SpaceCalibrateResponse::class.java)
        assertTrue(response.ok)
        assertFalse(response.waitingForPeer)
        assertTrue(response.snapshot.calibrated)
    }

    @Test
    fun `pose websocket payload deserializes snake case fields`() {
        val json = """{"type":"pose","participant_id":"p_g","x":0.1,"z":0.2,"yaw":12.0,"stance":"SITTING","updated_at":1765000000000}"""
        val pose = gson.fromJson(json, SpacePoseMessage::class.java)
        assertEquals("p_g", pose.participantId)
        assertEquals(0.1, pose.x, 0.0)
        assertEquals(0.2, pose.z, 0.0)
        assertEquals(12.0, pose.yaw, 0.0)
        assertEquals(SpaceStance.SITTING, pose.stance)
        assertEquals(1765000000000L, pose.updatedAt)
    }

    @Test
    fun `interaction message deserializes snake case fields`() {
        val json = """{"type":"interaction","id":"i_xxx","room_id":"r_x","from_id":"p_g","from_name":"阿澈","target_id":"p_h","kind":"wave","created_at":1765000000000}"""
        val interaction = gson.fromJson(json, SpaceInteractionMessage::class.java)
        assertEquals("i_xxx", interaction.id)
        assertEquals("r_x", interaction.roomId)
        assertEquals("p_g", interaction.fromId)
        assertEquals("阿澈", interaction.fromName)
        assertEquals("p_h", interaction.targetId)
        assertEquals(SpaceInteractionKind.WAVE, interaction.kind)
        assertEquals(1765000000000L, interaction.createdAt)
    }

    @Test
    fun `stance normalize falls back to standing`() {
        assertEquals(SpaceStance.STANDING, SpaceStance.normalize("STANDING"))
        assertEquals(SpaceStance.SITTING, SpaceStance.normalize("SITTING"))
        assertEquals(SpaceStance.STANDING, SpaceStance.normalize("SIT"))
        assertEquals(SpaceStance.STANDING, SpaceStance.normalize(null))
        assertEquals(SpaceStance.STANDING, SpaceStance.normalize(""))
    }

    @Test
    fun `interaction kind whitelist matches protocol`() {
        assertTrue(SpaceInteractionKind.isSupported(SpaceInteractionKind.WAVE))
        assertTrue(SpaceInteractionKind.isSupported(SpaceInteractionKind.HEART))
        assertTrue(SpaceInteractionKind.isSupported(SpaceInteractionKind.GREET))
        assertTrue(SpaceInteractionKind.isSupported(SpaceInteractionKind.NOD))
        assertFalse(SpaceInteractionKind.isSupported("hug"))
        assertEquals(listOf("wave", "heart", "greet", "nod"), SpaceInteractionKind.ALL)
    }
}
