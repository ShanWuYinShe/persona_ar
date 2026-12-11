package com.persona.ar.character.loader

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 模型包下载校验的纯逻辑测试：大小、SHA-256 与错误文案。
 */
class ModelPackVerifierTest {

    private val payload = "persona-ar-model-pack".toByteArray()

    @Test
    fun sha256Hex_produces64HexChars() {
        val hex = ModelPackVerifier.sha256Hex(payload)
        assertEquals(64, hex.length)
        assertTrue(hex.matches(Regex("[0-9a-f]{64}")))
    }

    @Test
    fun sha256Hex_isStableAndSensitiveToContent() {
        assertEquals(ModelPackVerifier.sha256Hex(payload), ModelPackVerifier.sha256Hex(payload))
        assertTrue(ModelPackVerifier.sha256Hex(payload) != ModelPackVerifier.sha256Hex(ByteArray(0)))
    }

    @Test
    fun sizeMatches_zeroExpectedSkipsCheck() {
        assertTrue(ModelPackVerifier.sizeMatches(123L, 0L))
        assertTrue(ModelPackVerifier.sizeMatches(123L, 123L))
        assertFalse(ModelPackVerifier.sizeMatches(123L, 124L))
    }

    @Test
    fun hashMatches_blankExpectedSkipsCheck() {
        assertTrue(ModelPackVerifier.hashMatches("abc", null))
        assertTrue(ModelPackVerifier.hashMatches("abc", " "))
        assertTrue(ModelPackVerifier.hashMatches("ABCD", "abcd"))
        assertFalse(ModelPackVerifier.hashMatches("abcd", "abce"))
    }

    @Test
    fun rangeHeaderFor_zeroOrNegative_isNull() {
        assertEquals(null, ModelPackVerifier.rangeHeaderFor(0L))
        assertEquals(null, ModelPackVerifier.rangeHeaderFor(-1L))
    }

    @Test
    fun rangeHeaderFor_positive_isOpenEndedRange() {
        assertEquals("bytes=1024-", ModelPackVerifier.rangeHeaderFor(1024L))
        assertEquals("bytes=1-", ModelPackVerifier.rangeHeaderFor(1L))
    }

    @Test
    fun mismatchDescriptions_includeNumbers() {
        assertTrue(ModelPackVerifier.describeSizeMismatch(10L, 20L).contains("10"))
        assertTrue(ModelPackVerifier.describeSizeMismatch(10L, 20L).contains("20"))
        assertTrue(ModelPackVerifier.describeHashMismatch("abcdef123456", "abcdef654321").contains("校验不通过"))
    }
}
