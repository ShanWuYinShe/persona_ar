package com.persona.ar.character.loader

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

class ModelPackMirrorTest {

    @Test
    fun githubUrl_getsMirrorFallbacks() {
        val url = "https://github.com/owner/repo/releases/download/v1/model.glb"
        val candidates = ModelPackRepository.candidateUrls(url)
        assertEquals(url, candidates.first())
        assertEquals(3, candidates.size)
        assertTrue(candidates[1].startsWith("https://ghproxy.net/"))
        assertTrue(candidates[2].startsWith("https://gh-proxy.com/"))
        assertTrue(candidates.all { it.endsWith(url) })
    }

    @Test
    fun nonGithubUrl_isUnchanged() {
        val url = "https://example.com/models/a.glb"
        assertEquals(listOf(url), ModelPackRepository.candidateUrls(url))
    }
}