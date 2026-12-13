package com.persona.ar.data.api

import com.google.gson.JsonArray
import com.google.gson.JsonObject
import com.google.gson.JsonParser
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import java.net.URI
import java.util.concurrent.TimeUnit

/** 本机直连大模型配置：仅存本机 SharedPreferences，绝不上传服务端、绝不写日志。 */
data class LocalLlmConfig(
    val baseUrl: String,
    val apiKey: String,
    val model: String
)

/** OpenAI 兼容接口的一条消息（system/user/assistant）。 */
data class LocalLlmMessage(
    val role: String,
    val content: String
)

/**
 * 本机大模型 Base URL 规范化（纯函数，可 JVM 单测）：
 * 去尾部斜杠；未以 `/v1` 结尾则补 `/v1`；再拼 `/chat/completions`；
 * 已以 `/chat/completions` 结尾视为已规范化（幂等）；只允许 http/https，且不带 query/fragment/userInfo，非法返回 null。
 */
object LocalLlmUrl {
    fun normalizeChatCompletionsUrl(baseUrl: String): String? {
        val trimmed = baseUrl.trim()
        if (trimmed.isEmpty() || trimmed.any { it.isWhitespace() }) return null
        val withoutTrailingSlash = trimmed.trimEnd('/')
        if (withoutTrailingSlash.isEmpty()) return null
        val uri = try {
            URI(withoutTrailingSlash)
        } catch (_: Exception) {
            return null
        }
        val scheme = uri.scheme?.lowercase() ?: return null
        if (scheme != "http" && scheme != "https") return null
        if (uri.host.isNullOrBlank()) return null
        // key 不得拼进 URL query；userInfo 同样可能携带凭据，一律拒绝。
        if (uri.rawQuery != null || uri.rawFragment != null || uri.userInfo != null) return null
        val path = uri.rawPath ?: ""
        val suffix = when {
            path.endsWith("/chat/completions") -> ""
            path.endsWith("/v1") -> "/chat/completions"
            else -> "/v1/chat/completions"
        }
        return withoutTrailingSlash + suffix
    }

    fun isValidBaseUrl(baseUrl: String): Boolean = normalizeChatCompletionsUrl(baseUrl) != null
}

/**
 * 客户端直连用户自配 LLM 的 OpenAI 兼容客户端：直接请求用户填写的 Base URL，不经过本项目服务端。
 * 本客户端不挂任何日志拦截器，Authorization 中的 key 只用于本次请求头，绝不记录、绝不拼进 URL。
 */
open class LocalLLMClient(
    private val httpClient: OkHttpClient = defaultHttpClient()
) {
    open suspend fun chatCompletion(
        config: LocalLlmConfig,
        messages: List<LocalLlmMessage>,
        temperature: Double = DEFAULT_TEMPERATURE,
        maxTokens: Int = DEFAULT_MAX_TOKENS
    ): String {
        val url = LocalLlmUrl.normalizeChatCompletionsUrl(config.baseUrl)
            ?: throw IllegalArgumentException("本机大模型 Base URL 非法（仅允许 http/https，且不能带查询参数）")
        val apiKey = config.apiKey.trim()
        require(apiKey.isNotEmpty()) { "本机大模型 API Key 未配置" }
        require(config.model.isNotBlank()) { "本机大模型模型名未配置" }
        require(messages.isNotEmpty()) { "本机大模型请求消息为空" }
        val bodyJson = buildChatCompletionBody(config.model.trim(), messages, temperature, maxTokens)
        return withContext(Dispatchers.IO) {
            val request = Request.Builder()
                .url(url)
                .header("Authorization", "Bearer $apiKey")
                .header("Accept", "application/json")
                .post(bodyJson.toRequestBody(JSON_MEDIA_TYPE))
                .build()
            httpClient.newCall(request).execute().use { response ->
                if (!response.isSuccessful) {
                    // 只报状态码：响应体可能回显片段，不进日志/异常信息。
                    throw IllegalStateException("本机大模型请求失败 HTTP ${response.code}")
                }
                val body = response.body?.string()
                    ?: throw IllegalStateException("本机大模型回复解析失败：响应为空")
                extractContent(body)
                    ?: throw IllegalStateException("本机大模型回复解析失败：缺少 choices 内容")
            }
        }
    }

    companion object {
        const val DEFAULT_TEMPERATURE = 0.8
        // 推理型模型（如 OpenRouter 的 ember）思考会占用 max_tokens；1024 会被思考吃光
        // 导致 content 为空，客户端误判失败并回退服务端。2048 在 ember 上实测可稳定拿到正文。
        const val DEFAULT_MAX_TOKENS = 2048
        private val JSON_MEDIA_TYPE = "application/json; charset=utf-8".toMediaType()

        fun defaultHttpClient(): OkHttpClient = OkHttpClient.Builder()
            // 任务约定超时 60s：整个调用与连接/读写均封顶 60s，不加日志拦截器（key 不落日志）。
            .callTimeout(60, TimeUnit.SECONDS)
            .connectTimeout(60, TimeUnit.SECONDS)
            .readTimeout(60, TimeUnit.SECONDS)
            .writeTimeout(60, TimeUnit.SECONDS)
            .build()

        /** 构造 OpenAI 兼容请求体：{"model":...,"messages":[...],"temperature":0.8,"max_tokens":1024}。 */
        fun buildChatCompletionBody(
            model: String,
            messages: List<LocalLlmMessage>,
            temperature: Double = DEFAULT_TEMPERATURE,
            maxTokens: Int = DEFAULT_MAX_TOKENS
        ): String {
            val messagesArray = JsonArray().apply {
                messages.forEach { message ->
                    add(JsonObject().apply {
                        addProperty("role", message.role)
                        addProperty("content", message.content)
                    })
                }
            }
            return JsonObject().apply {
                addProperty("model", model)
                add("messages", messagesArray)
                addProperty("temperature", temperature)
                addProperty("max_tokens", maxTokens)
            }.toString()
        }

        /** 从非流式响应中取首个 choice 文本（message.content 优先，其次 delta.content / text），解析失败返回 null。 */
        fun extractContent(responseBody: String): String? = try {
            val root = JsonParser.parseString(responseBody).asJsonObject
            val choices = root.getAsJsonArray("choices") ?: return null
            if (choices.size() == 0) return null
            val first = choices[0].asJsonObject
            val fromMessage = first.getAsJsonObject("message")?.get("content")?.takeIf { it.isJsonPrimitive }?.asString
            val fromDelta = first.getAsJsonObject("delta")?.get("content")?.takeIf { it.isJsonPrimitive }?.asString
            val fromText = first.get("text")?.takeIf { it.isJsonPrimitive }?.asString
            fromMessage ?: fromDelta ?: fromText
        } catch (_: Exception) {
            null
        }
    }
}
