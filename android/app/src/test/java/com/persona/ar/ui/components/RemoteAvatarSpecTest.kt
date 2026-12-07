package com.persona.ar.ui.components

import com.persona.ar.character.filament.MAX_REMOTE_FIGURES
import com.persona.ar.character.skeleton.SkeletonStance
import com.persona.ar.data.model.ActionType
import com.persona.ar.data.model.PersonaModelManifest
import com.persona.ar.data.model.PersonaModelType
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class RemoteAvatarSpecTest {

    private fun avatar(
        id: String,
        personaId: String = "hoshino",
        manifest: PersonaModelManifest? = null,
        inView: Boolean = true
) = RemoteAvatarRenderUi(
        id = id,
        displayName = id,
        personaId = personaId,
        manifest = manifest,
        worldX = 0.25f,
        worldY = -0.12f,
        worldZ = -1.6f,
        yawDegrees = 200f,
        distanceMeters = 1.6f,
        bearingDegrees = 12f,
        stance = SkeletonStance.STANDING,
        action = ActionType.WAVE,
        actionStartedAtNanos = 123L,
        headNormX = 0.5f,
        headNormY = 0.45f,
        footNormX = 0.5f,
        footNormY = 0.6f,
        inView = inView
    )

    private fun manifest(
        id: String = "hoshino",
        version: String = "1.2.0",
        modelAsset: String = "models/hoshino/figure.glb",
        hair: String = "#6B4E71"
) = PersonaModelManifest(
        id = id,
        name = id,
        version = version,
        modelType = PersonaModelType.GLTF_3D,
        modelAsset = modelAsset,
        description = "test",
        greetingText = "test",
        hairColorHex = hair
    )

    @Test
    fun `maps manifest and GLB path from persona id`() {
        val specs = buildRemoteFigureSpecs(
            avatars = listOf(avatar("p1", personaId = "luna")),
            models = mapOf("luna" to manifest(id = "luna", hair = "#E0E2EB"))
        )
        assertEquals(1, specs.size)
        val spec = specs.single()
        assertEquals("p1", spec.id)
        assertEquals("luna", spec.manifest?.id)
        assertEquals("models/hoshino/figure.glb", spec.modelAssetPath)
        assertTrue(spec.assetKey.contains("luna"))
        assertTrue(spec.assetKey.contains("#E0E2EB"))
        assertEquals(0.25f, spec.worldX, 1e-4f)
        assertEquals(200f, spec.yawDegrees, 1e-4f)
        assertEquals(ActionType.WAVE, spec.action)
    }

    @Test
    fun `asset key changes when version or palette changes`() {
        val a = buildRemoteFigureSpecs(
            listOf(avatar("p1")),
            mapOf("hoshino" to manifest(version = "1.2.0", hair = "#6B4E71"))
        ).single()
        val b = buildRemoteFigureSpecs(
            listOf(avatar("p1")),
            mapOf("hoshino" to manifest(version = "1.2.1", hair = "#6B4E71"))
        ).single()
        val c = buildRemoteFigureSpecs(
            listOf(avatar("p1")),
            mapOf("hoshino" to manifest(version = "1.2.0", hair = "#FF0000"))
        ).single()
        assertTrue(a.assetKey != b.assetKey)
        assertTrue(a.assetKey != c.assetKey)
    }

    @Test
    fun `caps 3D figures at performance limit`() {
        val avatars = (0 until 5).map { avatar("p$it") }
        val specs = buildRemoteFigureSpecs(avatars, emptyMap())
        assertEquals(MAX_REMOTE_FIGURES, specs.size)
        assertEquals(listOf("p0", "p1"), specs.map { it.id })
    }

    @Test
    fun `falls back to avatar manifest and default path`() {
        val own = manifest(id = "airi", modelAsset = "")
        val specs = buildRemoteFigureSpecs(
            listOf(avatar("p1", personaId = "airi", manifest = own)),
            emptyMap()
        )
        assertEquals("airi", specs.single().manifest?.id)
        assertEquals("models/hoshino/figure.glb", specs.single().modelAssetPath)
    }
}