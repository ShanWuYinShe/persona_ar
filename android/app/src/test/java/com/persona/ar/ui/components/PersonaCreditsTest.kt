package com.persona.ar.ui.components

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

class PersonaCreditsTest {

    @Test
    fun parse_fullPersonaJson() {
        val json = """
        {
          "id": "hoshino",
          "name": "星野 (Hoshino)",
          "author": "Persona Studio Official",
          "version": "1.2.0",
          "description": "投射在现实中的二次元少女"
        }
        """.trimIndent()
        assertEquals(
            PersonaCredit(id = "hoshino", name = "星野 (Hoshino)", author = "Persona Studio Official", version = "1.2.0"),
            parsePersonaCredit(json)
        )
    }

    @Test
    fun parse_cc0AuthorWithParentheses() {
        val json =
            "{\"id\":\"vivi\",\"name\":\"Vivi\",\"author\":\"VRoid Project (pixiv Inc.)\",\"version\":\"1.0.0\"}"
        val credit = parsePersonaCredit(json)
        assertEquals("VRoid Project (pixiv Inc.)", credit?.author)
        assertEquals("1.0.0", credit?.version)
        assertEquals("Vivi", credit?.name)
    }

    @Test
    fun parse_missingAuthorAndVersion_defaultsEmpty() {
        val json = "{\"id\":\"seed-san\",\"name\":\"Seed-san\"}"
        assertEquals(
            PersonaCredit(id = "seed-san", name = "Seed-san", author = "", version = ""),
            parsePersonaCredit(json)
        )
    }

    @Test
    fun parse_missingName_returnsNull() {
        assertNull(parsePersonaCredit("{\"id\":\"x\",\"author\":\"A\",\"version\":\"1.0.0\"}"))
    }

    @Test
    fun parse_missingId_returnsNull() {
        assertNull(parsePersonaCredit("{\"name\":\"X\",\"author\":\"A\"}"))
    }

    @Test
    fun parse_blankName_returnsNull() {
        assertNull(parsePersonaCredit("{\"id\":\"x\",\"name\":\"  \"}"))
    }

    @Test
    fun parse_invalidJson_returnsNull() {
        assertNull(parsePersonaCredit("not json at all"))
        assertNull(parsePersonaCredit(""))
    }

    @Test
    fun parse_escapedQuotesInNameIsUnescaped() {
        val json = "{\"id\":\"quote\",\"name\":\"A \\\"quoted\\\" Name\",\"author\":\"Auth\"}"
        assertEquals("A \"quoted\" Name", parsePersonaCredit(json)?.name)
    }
}
