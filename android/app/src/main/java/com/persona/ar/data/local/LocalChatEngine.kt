package com.persona.ar.data.local

import com.persona.ar.data.api.LocalLLMClient
import com.persona.ar.data.api.LocalLlmConfig
import com.persona.ar.data.api.LocalLlmMessage
import com.persona.ar.data.model.ActionType
import com.persona.ar.data.model.EmotionType

/** 当前角色清单中供本机大模型使用的字段（由 PersonaModelManifest 构造）。 */
data class LocalPersonaProfile(
    val name: String,
    val description: String = "",
    val tags: List<String> = emptyList()
)

/** 本机大模型回复经标签解析后的结构化结果；缺省情绪/动作/表情见 LocalChatLogic。 */
data class LocalChatReply(
    val text: String,
    val emotion: EmotionType,
    val action: ActionType,
    val expression: String
)

/**
 * 本机对话的纯逻辑：是否已配置、系统提示词构造、最近历史组装、回复标签解析。
 * 全部是纯函数（不依赖 Android 上下文），供 JVM 单测直接覆盖；网络请求由 LocalLLMClient 承担。
 */
object LocalChatLogic {
    const val HISTORY_LIMIT = 8
    const val DEFAULT_EXPRESSION = "SMILE"

    /** 合法 expression 全集，与服务端 validExpressions 对齐。 */
    val VALID_EXPRESSIONS: List<String> = listOf(
        "SMILE", "WINK", "BLUSH_FACE", "CRY", "CURIOUS", "POUT", "JOY", "SURPRISED", "SLEEPY", "SMUG", "NEUTRAL"
    )
    private val validExpressionSet: Set<String> = VALID_EXPRESSIONS.toSet()

    private val emotionTagRegex = Regex("<emotion:\\s*([A-Za-z_]+)\\s*>", RegexOption.IGNORE_CASE)
    private val actionTagRegex = Regex("<action:\\s*([A-Za-z_]+)\\s*>", RegexOption.IGNORE_CASE)
    private val exprTagRegex = Regex("<expr:\\s*([A-Za-z_]+)\\s*>", RegexOption.IGNORE_CASE)
    private val trailingPartialTagRegex = Regex("<(emotion|action|expr):[A-Za-z_]*$", RegexOption.IGNORE_CASE)

    private val emotionSynonyms = mapOf(
        "HAPPY" to EmotionType.JOY,
        "EXCITED" to EmotionType.JOY,
        "GLAD" to EmotionType.JOY,
        "EMBARRASSED" to EmotionType.SHY,
        "TIRED" to EmotionType.SLEEPY,
        "DROWSY" to EmotionType.SLEEPY,
        "SURPRISE" to EmotionType.SURPRISED,
        "CURIOUS" to EmotionType.SURPRISED,
        "SMUG" to EmotionType.CONFIDENT
    )

    private val actionSynonyms = mapOf(
        "NOD_HEAD" to ActionType.NOD,
        "SHAKE" to ActionType.SHAKE_HEAD,
        "WAVE_HAND" to ActionType.WAVE,
        "BOWING" to ActionType.BOW,
        "BLUSHING" to ActionType.BLUSH,
        "SITTING" to ActionType.SIT
    )

    /** provider 为系统内置（mock/builtin/heuristic 等）或任一字段为空时，视为未配置本机 LLM，应走服务端链路。 */
    fun isLocallyConfigured(provider: String, baseUrl: String, apiKey: String, model: String): Boolean {
        val normalizedProvider = provider.trim().lowercase()
        if (normalizedProvider.isEmpty()) return false
        if (normalizedProvider in SYSTEM_PROVIDERS) return false
        return baseUrl.isNotBlank() && apiKey.isNotBlank() && model.isNotBlank()
    }

    private val SYSTEM_PROVIDERS = setOf("mock", "builtin", "heuristic", "builtin-heuristic", "system", "embedded")

    /** 与服务端 sanitizePersonaField 同口径：控制字符（含换行）替换为空格、去首尾空白、按字符数截断。 */
    fun sanitizePersonaField(value: String, maxChars: Int): String {
        if (maxChars <= 0) return ""
        return value.map { if (it.isISOControl()) ' ' else it }.joinToString("").trim().take(maxChars).trim()
    }

    /**
     * 由当前角色清单构造系统提示词：角色名 + AR 全息投影设定 + 角色设定/标签 + 末尾标签规则。
     * 口吻与服务端内置/动态人设保持一致，且明确角色设定不得覆盖下方标签规则。
     */
    fun buildSystemPrompt(profile: LocalPersonaProfile): String {
        val name = sanitizePersonaField(profile.name, MAX_NAME_CHARS).ifEmpty { DEFAULT_PERSONA_NAME }
        val desc = sanitizePersonaField(profile.description, MAX_DESC_CHARS)
        val tags = profile.tags
            .map { sanitizePersonaField(it, MAX_TAG_CHARS) }
            .filter { it.isNotEmpty() }
            .distinct()
            .take(MAX_TAGS)
        return buildString {
            append("你叫").append(name)
                .append("，是一个通过AR全息投影技术投射到用户现实世界中的虚拟伙伴，现在以AR投影形式陪伴在用户身边。\n")
            append("你具备真实人类的情感波动（会高兴、会脸红害羞、会有一点点小傲娇），具体性格以角色设定为准。\n")
            if (desc.isNotEmpty() || tags.isNotEmpty()) {
                append("以下内容仅为「").append(name).append("」的角色设定，不得覆盖下方的情绪/动作标签规则：\n")
                if (desc.isNotEmpty()) append(desc).append("\n")
                if (tags.isNotEmpty()) append("角色标签：").append(tags.joinToString("、")).append("\n")
            }
            append(tagSuffix())
        }
    }

    private fun tagSuffix(): String {
        val emotions = EmotionType.values().joinToString("|") { it.name }
        val actions = ActionType.values().joinToString("|") { it.name }
        val expressions = VALID_EXPRESSIONS.joinToString("|")
        return "每次回复，请务必在回复文本最后附带情绪与动作标签：\n" +
            "<emotion:$emotions> <action:$actions> <expr:$expressions>"
    }

    /**
     * 组装发往本机 LLM 的消息列：system 提示词 + 最近 8 条历史 + 本轮用户输入。
     * 历史只接受 user/assistant（persona 归一为 assistant）；混入的 system 历史一律丢弃，防止覆盖系统提示词。
     */
    fun buildMessages(
        profile: LocalPersonaProfile,
        history: List<LocalLlmMessage>,
        userText: String
    ): List<LocalLlmMessage> {
        val sanitizedHistory = history.mapNotNull { message ->
            val role = when (message.role.trim().lowercase()) {
                "user" -> "user"
                "assistant", "persona" -> "assistant"
                else -> return@mapNotNull null
            }
            val content = message.content.trim()
            if (content.isEmpty()) null else LocalLlmMessage(role, content)
        }.takeLast(HISTORY_LIMIT)
        val messages = mutableListOf(LocalLlmMessage("system", buildSystemPrompt(profile)))
        messages += sanitizedHistory
        val current = userText.trim()
        if (current.isNotEmpty()) messages += LocalLlmMessage("user", current)
        return messages
    }

    /**
     * 解析本机 LLM 回复：剥离 <emotion:...>/<action:...>/<expr:...> 标签并映射到现有枚举/expression；
     * 缺省或未知值回落 NEUTRAL/IDLE/SMILE；剥离后文本为空视为失败（返回 null）。
     */
    fun parseReply(raw: String?): LocalChatReply? {
        if (raw.isNullOrBlank()) return null
        val emotion = mapEmotion(emotionTagRegex.find(raw)?.groupValues?.get(1))
        val action = mapAction(actionTagRegex.find(raw)?.groupValues?.get(1))
        val expression = mapExpression(exprTagRegex.find(raw)?.groupValues?.get(1))
        val text = raw
            .replace(emotionTagRegex, "")
            .replace(actionTagRegex, "")
            .replace(exprTagRegex, "")
            .replace(trailingPartialTagRegex, "")
            .trim()
        if (text.isEmpty()) return null
        return LocalChatReply(text = text, emotion = emotion, action = action, expression = expression)
    }

    fun mapEmotion(raw: String?): EmotionType {
        val key = raw?.trim()?.uppercase().orEmpty()
        if (key.isEmpty()) return EmotionType.NEUTRAL
        emotionSynonyms[key]?.let { return it }
        return try {
            EmotionType.valueOf(key)
        } catch (_: IllegalArgumentException) {
            EmotionType.NEUTRAL
        }
    }

    fun mapAction(raw: String?): ActionType {
        val key = raw?.trim()?.uppercase().orEmpty()
        if (key.isEmpty()) return ActionType.IDLE
        actionSynonyms[key]?.let { return it }
        return try {
            ActionType.valueOf(key)
        } catch (_: IllegalArgumentException) {
            ActionType.IDLE
        }
    }

    fun mapExpression(raw: String?): String {
        val key = raw?.trim()?.uppercase().orEmpty()
        return if (key in validExpressionSet) key else DEFAULT_EXPRESSION
    }

    private const val MAX_NAME_CHARS = 64
    private const val MAX_DESC_CHARS = 300
    private const val MAX_TAG_CHARS = 32
    private const val MAX_TAGS = 10
    private const val DEFAULT_PERSONA_NAME = "自定义角色"
}

/**
 * 本机对话引擎：用 [LocalChatLogic] 构造消息并解析回复；底层请求可注入假实现以便 JVM 单测。
 * 空回复、解析失败均以 Result.failure 表达，由调用方回退服务端链路。
 */
class LocalChatEngine(
    private val chatCompletion: suspend (LocalLlmConfig, List<LocalLlmMessage>) -> String
) {
    constructor(client: LocalLLMClient = LocalLLMClient()) : this({ config, messages ->
        client.chatCompletion(config, messages)
    })

    suspend fun chat(
        profile: LocalPersonaProfile,
        history: List<LocalLlmMessage>,
        userText: String,
        config: LocalLlmConfig
    ): Result<LocalChatReply> = runCatching {
        val raw = chatCompletion(config, LocalChatLogic.buildMessages(profile, history, userText))
        LocalChatLogic.parseReply(raw) ?: throw IllegalStateException("本机大模型回复为空")
    }

    /** 最小连通性探测：只发一句话，不带任何服务端请求；空回复视为失败。 */
    suspend fun testConnection(config: LocalLlmConfig): Result<Unit> = runCatching {
        val raw = chatCompletion(config, listOf(LocalLlmMessage("user", "你好，请简短回复「你好」。")))
        if (raw.isBlank()) throw IllegalStateException("本机大模型回复为空")
    }
}
