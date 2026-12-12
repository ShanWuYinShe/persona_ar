package com.persona.ar.character.animation

import com.google.gson.JsonParser
import org.junit.Assert.assertEquals
import org.junit.Test

class GltfBoundsTest {

    @Test
    fun heightMeters_appliesNodeTranslationAndScale() {
        val json = """
        {
          "nodes": [ { "mesh": 0, "translation": [0, 1.0, 0], "scale": [1, 2, 1] } ],
          "meshes": [ { "primitives": [ { "attributes": { "POSITION": 0 } } ] } ],
          "accessors": [ { "min": [-0.5, -1.0, -0.5], "max": [0.5, 1.0, 0.5] } ]
        }
        """.trimIndent()
        // 节点缩放 2 倍 + 平移 1：高度 = 2 * 2 = 4m
        val root = JsonParser.parseString(json).asJsonObject
        assertEquals(4f, GltfBounds.heightMeters(root), 1e-3f)
    }

    @Test
    fun heightMeters_returnsZeroForMissingData() {
        val root = JsonParser.parseString("{}").asJsonObject
        assertEquals(0f, GltfBounds.heightMeters(root), 1e-4f)
    }

    @Test
    fun heightMeters_returnsZeroForAbsurdValues() {
        val json = """
        {
          "nodes": [ { "mesh": 0 } ],
          "meshes": [ { "primitives": [ { "attributes": { "POSITION": 0 } } ] } ],
          "accessors": [ { "min": [0, 0, 0], "max": [0, 1e37, 0] } ]
        }
        """.trimIndent()
        val root = JsonParser.parseString(json).asJsonObject
        assertEquals(0f, GltfBounds.heightMeters(root), 1e-4f)
    }
}
