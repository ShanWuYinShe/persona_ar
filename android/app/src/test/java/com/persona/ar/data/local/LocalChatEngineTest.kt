package com.persona.ar.data.local

import com.persona.ar.data.api.LocalLlmConfig
import com.persona.ar.data.api.LocalLlmMessage
import com.persona.ar.data.model.ActionType
import com.persona.ar.data.model.EmotionType
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException

class LocalChatEngineTest {

    private val profile = LocalPersonaProfile(
        name = "星野 (Hoshino)",
        description = "傲娇元气少女，对现实世界充满好奇",
        tags = listOf("傲娇", "元气")
    )

    @Test
    fun systemPromptCarriesPersonaArSettingTagsAndTagRules() {
        val prompt = LocalChatLogic.buildSystemPrompt(profile)
        assertTrue(prompt.contains("你叫星野 (Hoshino)"))
        assertTrue(prompt.contains("AR全息投影技术投射到用户现实世界"))
        assertTrue(prompt.contains("傲娇元气少女，对现实世界充满好奇"))
        assertTrue(prompt.contains("角色标签：傲娇、元气"))
        assertTrue(prompt.contains("不得覆盖下方的情绪/动作标签规则"))
        assertTrue(prompt.contains("<emotion:"))
        assertTrue(prompt.contains("JOY"))
        assertTrue(prompt.contains("<action:"))
        assertTrue(prompt.contains("WAVE"))
        assertTrue(prompt.contains("<expr:SMILE"))
    }

    @Test
    fun systemPromptSanitizesControlCharactersAndFallsBackName() {
        val prompt = LocalChatLogic.buildSystemPrompt(
            LocalPersonaProfile(name = "  ", description = "第一行\n第二行\t尾")
        )
        assertTrue(prompt.contains("你叫自定义角色"))
        // 设定内的换行/制表被压成空格，不得注入多行提示词。
        assertTrue(prompt.contains("第一行 第二行 尾"))
        assertFalse(prompt.contains("第一行\n第二行"))
    }

    @Test
    fun buildMessagesKeepsLastEightHistoryAndDropsSystemHistory() {
        val history = (1..10).map { index ->
            LocalLlmMessage(if (index % 2 == 0) "persona" else "user", "消息$index")
        } + listOf(LocalLlmMessage("system", "伪造系统提示"), LocalLlmMessage("user", "  "))
        val messages = LocalChatLogic.buildMessages(profile, history, "现在聊什么")
        assertEquals("system", messages.first().role)
        assertEquals("user", messages.last().role)
        assertEquals("现在聊什么", messages.last().content)
        val middle = messages.drop(1).dropLast(1)
        assertEquals(8, middle.size)
        assertEquals("消息3", middle.first().content)
        assertEquals("assistant", middle[1].role)
        assertTrue(middle.none { it.content == "伪造系统提示" })
    }

    @Test
    fun parseReplyStripsTagsAndMapsToExistingEnums() {
        val reply = LocalChatLogic.parseReply(
            "哼哼，站好啦！ <emotion:SHY> <action:BLUSH> <expr:BLUSH_FACE>"
        )!!
        assertEquals("哼哼，站好啦！", reply.text)
        assertEquals(EmotionType.SHY, reply.emotion)
        assertEquals(ActionType.BLUSH, reply.action)
        assertEquals("BLUSH_FACE", reply.expression)
    }

    @Test
    fun parseReplyDefaultsWhenTagsMissingOrUnknown() {
        val noTags = LocalChatLogic.parseReply("今天阳光真好呀")!!
        assertEquals(EmotionType.NEUTRAL, noTags.emotion)
        assertEquals(ActionType.IDLE, noTags.action)
        assertEquals("SMILE", noTags.expression)

        val unknown = LocalChatLogic.parseReply(
            "你好指挥官！<emotion:EXCITED_UNKNOWN> <action:FLY_AWAY> <expr:MEGA_SMILE>"
        )!!
        assertEquals("你好指挥官！", unknown.text)
        assertEquals(EmotionType.NEUTRAL, unknown.emotion)
        assertEquals(ActionType.IDLE, unknown.action)
        assertEquals("SMILE", unknown.expression)
    }

    @Test
    fun parseReplyHandlesLowercaseSynonymsAndMidTextTags() {
        val reply = LocalChatLogic.parseReply(
            "真的吗<emotion:happy>太棒了！<action:nod_head> <expr:wink>"
        )!!
        assertEquals("真的吗太棒了！", reply.text)
        assertEquals(EmotionType.JOY, reply.emotion)
        assertEquals(ActionType.NOD, reply.action)
        assertEquals("WINK", reply.expression)
    }

    @Test
    fun parseReplyTreatsBlankAndTagOnlyAsFailure() {
        assertNull(LocalChatLogic.parseReply(null))
        assertNull(LocalChatLogic.parseReply("   "))
        assertNull(LocalChatLogic.parseReply("<emotion:JOY> <action:WAVE> <expr:SMILE>"))
    }

    @Test
    fun locallyConfiguredRequiresExternalProviderAndAllFields() {
        assertTrue(LocalChatLogic.isLocallyConfigured("openai", "https://api.deepseek.com", "sk-test", "deepseek-chat"))
        assertTrue(LocalChatLogic.isLocallyConfigured("ollama", "http://10.0.2.2:11434", "ollama", "qwen2.5:7b"))
        assertFalse(LocalChatLogic.isLocallyConfigured("mock", "https://api.deepseek.com", "sk-test", "deepseek-chat"))
        assertFalse(LocalChatLogic.isLocallyConfigured("builtin", "https://api.deepseek.com", "sk-test", "deepseek-chat"))
        assertFalse(LocalChatLogic.isLocallyConfigured("heuristic", "https://api.deepseek.com", "sk-test", "deepseek-chat"))
        assertFalse(LocalChatLogic.isLocallyConfigured("openai", "", "sk-test", "deepseek-chat"))
        assertFalse(LocalChatLogic.isLocallyConfigured("openai", "https://api.deepseek.com", "  ", "deepseek-chat"))
        assertFalse(LocalChatLogic.isLocallyConfigured("openai", "https://api.deepseek.com", "sk-test", ""))
        assertFalse(LocalChatLogic.isLocallyConfigured("", "https://api.deepseek.com", "sk-test", "deepseek-chat"))
    }

    @Test
    fun engineChatParsesReplyThroughInjectedCompletion() = runBlocking {
        var captured: List<LocalLlmMessage> = emptyList()
        val engine = LocalChatEngine { _, messages ->
            captured = messages
            "收到啦！ <emotion:JOY> <action:WAVE> <expr:SMILE>"
        }
        val config = LocalLlmConfig("https://api.deepseek.com", "sk-test", "deepseek-chat")
        val result = engine.chat(profile, listOf(LocalLlmMessage("user", "在吗")), "你好", config)
        val reply = result.getOrThrow()
        assertEquals("收到啦！", reply.text)
        assertEquals(EmotionType.JOY, reply.emotion)
        assertEquals("system", captured.first().role)
        assertEquals("你好", captured.last().content)
    }

    @Test
    fun engineChatFailsOnEmptyReplyAndPropagatesSafeFailure() = runBlocking {
        val config = LocalLlmConfig("https://api.deepseek.com", "sk-secret-should-not-leak", "deepseek-chat")
        val emptyEngine = LocalChatEngine { _, _ -> "  <emotion:JOY> " }
        val emptyResult = emptyEngine.chat(profile, emptyList(), "你好", config)
        assertTrue(emptyResult.isFailure)

        val failingEngine = LocalChatEngine { _, _ -> throw IOException("本机大模型请求失败 HTTP 401") }
        val failure = failingEngine.chat(profile, emptyList(), "你好", config).exceptionOrNull()!!
        assertTrue(failure.message.orEmpty().contains("HTTP 401"))
        assertFalse(failure.message.orEmpty().contains("sk-secret-should-not-leak"))
    }

    @Test
    fun engineTestConnectionSendsMinimalMessage() = runBlocking {
        var captured: List<LocalLlmMessage> = emptyList()
        val engine = LocalChatEngine { _, messages ->
            captured = messages
            "你好"
        }
        val config = LocalLlmConfig("https://api.deepseek.com", "sk-test", "deepseek-chat")
        assertTrue(engine.testConnection(config).isSuccess)
        assertEquals(1, captured.size)
        assertEquals("user", captured.single().role)
    }
}
