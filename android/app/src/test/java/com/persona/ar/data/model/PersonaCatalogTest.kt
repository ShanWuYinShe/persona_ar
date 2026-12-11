package com.persona.ar.data.model

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class PersonaCatalogTest {

    private val sample = """
    {
      "version": 1,
      "models": [
        {
          "id": "vivi_demo",
          "name": "Vivi Demo",
          "author": "VRoid Project (pixiv Inc.)",
          "version": "1.0.0",
          "description": "演示角色",
          "previewColorHex": "#FFFF7043",
          "defaultVoice": "zh-CN-XiaoyiNeural",
          "greetingText": "你好，我是演示角色",
          "tags": ["3D模型", "CC0"],
          "modelAsset": "models/vivi_demo/figure.glb",
          "remoteUrl": "https://example.com/vivi.glb",
          "remoteSha256": "a0f6d624433d7087",
          "remoteBytes": 6867360,
          "downloadsCount": 0,
          "rating": 4.5
        }
      ]
    }
    """.trimIndent()

    @Test
    fun parse_readsAllFields() {
        val catalog = PersonaCatalogParser.parse(sample)
        assertNotNull(catalog)
        assertEquals(1, catalog!!.version)
        assertEquals(1, catalog.models.size)
        val model = catalog.models.first()
        assertEquals("vivi_demo", model.id)
        assertEquals("Vivi Demo", model.name)
        assertEquals("VRoid Project (pixiv Inc.)", model.author)
        assertEquals("https://example.com/vivi.glb", model.remoteUrl)
        assertEquals(6867360L, model.remoteBytes)
        assertTrue(model.tags.contains("CC0"))
        assertEquals(false, model.isInstalled)
    }

    @Test
    fun parse_returnsNullForBrokenJson() {
        assertNull(PersonaCatalogParser.parse("not-json"))
        assertNull(PersonaCatalogParser.parse("{}"))
    }

    @Test
    fun merge_keepsLocalAndAppendsRemoteOnly() {
        val local = listOf(manifest("hoshino"), manifest("vivi"))
        val remote = listOf(
            manifest("vivi"),
            manifest("newbie"),
            manifest("no_url", url = null)
        )
        val merged = PersonaCatalogMerger.merge(local, remote)
        assertEquals(listOf("hoshino", "vivi", "newbie"), merged.map { it.id })
        assertEquals("local-vivi", merged.first { it.id == "vivi" }.name)
    }

    private fun manifest(id: String, url: String? = "https://example.com/$id.glb") = PersonaModelManifest(
        id = id,
        name = if (id == "vivi") "local-vivi" else id,
        description = "",
        greetingText = "hi",
        remoteUrl = url
    )
}
