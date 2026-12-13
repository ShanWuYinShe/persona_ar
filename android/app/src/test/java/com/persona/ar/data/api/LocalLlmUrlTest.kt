package com.persona.ar.data.api

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class LocalLlmUrlTest {

    @Test
    fun appendsV1AndChatCompletionsWhenMissing() {
        assertEquals(
            "https://api.deepseek.com/v1/chat/completions",
            LocalLlmUrl.normalizeChatCompletionsUrl("https://api.deepseek.com")
        )
        assertEquals(
            "http://10.0.2.2:11434/v1/chat/completions",
            LocalLlmUrl.normalizeChatCompletionsUrl("http://10.0.2.2:11434")
        )
        assertEquals(
            "https://example.com/api/v1/chat/completions",
            LocalLlmUrl.normalizeChatCompletionsUrl("https://example.com/api")
        )
    }

    @Test
    fun keepsExistingV1AndStripsTrailingSlashes() {
        assertEquals(
            "https://api.openai.com/v1/chat/completions",
            LocalLlmUrl.normalizeChatCompletionsUrl("https://api.openai.com/v1")
        )
        assertEquals(
            "https://api.openai.com/v1/chat/completions",
            LocalLlmUrl.normalizeChatCompletionsUrl("https://api.openai.com/v1///")
        )
        assertEquals(
            "https://api.deepseek.com/v1/chat/completions",
            LocalLlmUrl.normalizeChatCompletionsUrl("  https://api.deepseek.com/  ")
        )
    }

    @Test
    fun alreadyNormalizedUrlIsIdempotent() {
        assertEquals(
            "https://api.openai.com/v1/chat/completions",
            LocalLlmUrl.normalizeChatCompletionsUrl("https://api.openai.com/v1/chat/completions")
        )
    }

    @Test
    fun rejectsNonHttpSchemeMissingSchemeAndCredentialsInUrl() {
        assertNull(LocalLlmUrl.normalizeChatCompletionsUrl("ftp://example.com"))
        assertNull(LocalLlmUrl.normalizeChatCompletionsUrl("api.deepseek.com"))
        assertNull(LocalLlmUrl.normalizeChatCompletionsUrl(""))
        assertNull(LocalLlmUrl.normalizeChatCompletionsUrl("   "))
        // key 不得拼进 URL query：带 query 的 Base URL 直接视为非法。
        assertNull(LocalLlmUrl.normalizeChatCompletionsUrl("https://example.com/v1?api_key=secret"))
        assertNull(LocalLlmUrl.normalizeChatCompletionsUrl("https://example.com/v1#frag"))
        assertNull(LocalLlmUrl.normalizeChatCompletionsUrl("https://user:pass@example.com/v1"))
        assertFalse(LocalLlmUrl.isValidBaseUrl("ftp://example.com"))
        assertTrue(LocalLlmUrl.isValidBaseUrl("https://example.com/v1"))
    }

    @Test
    fun buildChatCompletionBodyCarriesModelMessagesTemperatureAndMaxTokens() {
        val body = LocalLLMClient.buildChatCompletionBody(
            model = "deepseek-chat",
            messages = listOf(
                LocalLlmMessage("system", "系统提示"),
                LocalLlmMessage("user", "你好")
            )
        )
        assertTrue(body.contains("\"model\":\"deepseek-chat\""))
        assertTrue(body.contains("\"role\":\"system\""))
        assertTrue(body.contains("\"content\":\"系统提示\""))
        assertTrue(body.contains("\"temperature\":0.8"))
        // 跟随默认值，避免改常量后测试漂移（推理模型需要更大预算，见 LocalLLMClient 注释）
        assertTrue(body.contains("\"max_tokens\":${LocalLLMClient.DEFAULT_MAX_TOKENS}"))
    }

    @Test
    fun extractContentReadsMessageDeltaAndTextChoices() {
        assertEquals(
            "你好呀",
            LocalLLMClient.extractContent("{\"choices\":[{\"message\":{\"content\":\"你好呀\"}}]}")
        )
        assertEquals(
            "流式你好",
            LocalLLMClient.extractContent("{\"choices\":[{\"delta\":{\"content\":\"流式你好\"}}]}")
        )
        assertNull(LocalLLMClient.extractContent("{\"choices\":[]}"))
        assertNull(LocalLLMClient.extractContent("not-json"))
    }
}
