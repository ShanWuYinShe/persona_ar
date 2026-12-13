package com.persona.ar.data.api

import android.util.Log
import com.persona.ar.data.model.ActionType
import com.persona.ar.data.model.EmotionType
import com.persona.ar.data.preferences.PersonaSettingsCodec
import com.persona.ar.util.PersonaTextSanitizer
import okhttp3.*
import org.json.JSONObject
import java.net.URLEncoder
import java.util.concurrent.TimeUnit

/**
 * Persona AR 全双工低延迟连麦 WebSocket 客户端
 * 实现毫秒级 Barge-in 打断与流式思考态/回复接收
 */
class PersonaWebSocketClient {

    private val client = OkHttpClient.Builder()
        .pingInterval(20, TimeUnit.SECONDS)
        .connectTimeout(5, TimeUnit.SECONDS)
        .readTimeout(0, TimeUnit.MILLISECONDS)
        .build()

    private var webSocket: WebSocket? = null
    @Volatile
    private var isConnected = false
    @Volatile
    private var isConnecting = false

    var onReady: ((String) -> Unit)? = null
    var onInterruptAck: (() -> Unit)? = null
    var onAsrResult: ((String) -> Unit)? = null
    var onAsrEmpty: (() -> Unit)? = null
    var onThinkingStart: (() -> Unit)? = null
    var onStreamChunk: ((String) -> Unit)? = null
    var onResponseComplete: ((text: String, emotion: EmotionType, action: ActionType, expr: String, audioBase64: String?, affinity: Int, mood: String) -> Unit)? = null
    var onError: ((String) -> Unit)? = null
    var onDisconnected: ((code: Int, reason: String) -> Unit)? = null
    var onBalanceFen: ((Long) -> Unit)? = null

    fun connect(
        baseUrl: String = ApiClient.baseUrl,
        userId: String = "user_default",
        personaId: String? = null,
        voice: String? = null,
        gender: String? = null,
        personaName: String? = null,
        personaDesc: String? = null
    ) {
        if (isConnected || isConnecting) return
        val normalized = PersonaSettingsCodec.normalizeServerUrl(baseUrl)
        val encodedUser = runCatching { URLEncoder.encode(userId, "UTF-8") }.getOrDefault(userId)
        val personaQuery = personaId?.takeIf { it.isNotBlank() }?.let {
            val encodedPid = runCatching { URLEncoder.encode(it, "UTF-8") }.getOrDefault(it)
            "&persona_id=$encodedPid"
        } ?: ""
        val voiceQuery = voice?.takeIf { it.isNotBlank() }?.let {
            val encodedVoice = runCatching { URLEncoder.encode(it, "UTF-8") }.getOrDefault(it)
            "&voice=$encodedVoice"
        } ?: ""
        val genderQuery = gender?.takeIf { it.isNotBlank() }?.let {
            val encodedGender = runCatching { URLEncoder.encode(it, "UTF-8") }.getOrDefault(it)
            "&gender=$encodedGender"
        } ?: ""
        val nameQuery = personaName?.takeIf { it.isNotBlank() }?.let {
            val encodedName = runCatching { URLEncoder.encode(it, "UTF-8") }.getOrDefault(it)
            "&persona_name=$encodedName"
        } ?: ""
        val descQuery = personaDesc?.takeIf { it.isNotBlank() }?.let {
            val encodedDesc = runCatching { URLEncoder.encode(it, "UTF-8") }.getOrDefault(it)
            "&persona_desc=$encodedDesc"
        } ?: ""
        val wsPathUrl = normalized.replace("http://", "ws://").replace("https://", "wss://")
            .removeSuffix("/") + "/api/v1/ws/continuous?user_id=$encodedUser$personaQuery$voiceQuery$genderQuery$nameQuery$descQuery"
        val wsUrl = AuthSupport.withTokenQuery(wsPathUrl, ApiClient.authToken)

        isConnecting = true
        val request = Request.Builder().url(wsUrl).build()
        var createdSocket: WebSocket? = null
        createdSocket = client.newWebSocket(request, object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                if (this@PersonaWebSocketClient.webSocket !== webSocket) return
                isConnecting = false
                isConnected = true
                Log.d("PersonaWS", "WebSocket connected: $wsPathUrl")
            }

            override fun onMessage(webSocket: WebSocket, text: String) {
                if (this@PersonaWebSocketClient.webSocket !== webSocket) return
                try {
                    val obj = JSONObject(text)
                    when (obj.optString("type")) {
                        "ready" -> {
                            onReady?.invoke(obj.optString("message", "Ready"))
                        }
                        "interrupt_ack" -> {
                            onInterruptAck?.invoke()
                        }
                        "asr_result" -> {
                            val asrText = obj.optString("text")
                            if (asrText.isNotEmpty()) {
                                onAsrResult?.invoke(asrText)
                            }
                        }
                        "asr_empty" -> {
                            onAsrEmpty?.invoke()
                        }
                        "thinking_start" -> {
                            onThinkingStart?.invoke()
                        }
                        "stream_chunk" -> {
                            val delta = obj.optString("delta", "")
                            if (delta.isNotEmpty()) {
                                onStreamChunk?.invoke(delta)
                            }
                        }
                        "error" -> {
                            val errMsg = obj.optString("error").ifBlank { obj.optString("message", "连麦服务异常") }
                            onError?.invoke(errMsg)
                        }
                        "response_complete" -> {
                            val respText = PersonaTextSanitizer.stripControlTags(obj.optString("text"), stripTrailingPartial = false)
                            val emotionStr = obj.optString("emotion", "NEUTRAL")
                            val actionStr = obj.optString("action", "IDLE")
                            val expr = obj.optString("expression", "SMILE")
                            val audioBase64 = obj.optString("audio_base64").takeIf { it.isNotEmpty() }
                            val affinity = obj.optInt("current_affinity", 0)
                            val mood = obj.optString("mood", "陪伴中")

                            if (obj.has("balance_fen") && !obj.isNull("balance_fen")) {
                                onBalanceFen?.invoke(obj.optLong("balance_fen"))
                            }
                            val emotion = try { EmotionType.valueOf(emotionStr) } catch (e: Exception) { EmotionType.NEUTRAL }
                            val action = try { ActionType.valueOf(actionStr) } catch (e: Exception) { ActionType.IDLE }

                            onResponseComplete?.invoke(respText, emotion, action, expr, audioBase64, affinity, mood)
                        }
                    }
                } catch (e: Exception) {
                    Log.e("PersonaWS", "Error parsing WebSocket message: $e")
                }
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                if (this@PersonaWebSocketClient.webSocket !== webSocket) return
                isConnecting = false
                isConnected = false
                this@PersonaWebSocketClient.webSocket = null
                Log.w("PersonaWS", "WebSocket failure: ${t.message}")
                val httpCode = response?.code
                if (httpCode == 401 || httpCode == 402) {
                    onError?.invoke("HTTP $httpCode")
                } else {
                    onError?.invoke(t.message ?: "Network error")
                }
            }

            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                if (this@PersonaWebSocketClient.webSocket !== webSocket) return
                isConnecting = false
                isConnected = false
                this@PersonaWebSocketClient.webSocket = null
                Log.d("PersonaWS", "WebSocket closed: code=$code $reason")
                onDisconnected?.invoke(code, reason.ifBlank { "连接已断开 ($code)" })
            }
        })
        webSocket = createdSocket
    }

    /**
     * 用户发声瞬间触发打断
     */
    fun sendSpeechStart() {
        val payload = JSONObject().apply {
            put("type", "speech_start")
            put("timestamp", System.currentTimeMillis())
        }
        webSocket?.send(payload.toString())
    }

    /**
     * 发送录音音频数据进行全双工 ASR 识别与连麦应答
     */
    fun sendAudioMessage(audioBase64: String, format: String = "wav", personaId: String? = null) {
        val payload = JSONObject().apply {
            put("type", "audio_message")
            put("audio_base64", audioBase64)
            put("audio_format", format)
            if (!personaId.isNullOrBlank()) {
                put("persona_id", personaId)
            }
            put("timestamp", System.currentTimeMillis())
        }
        webSocket?.send(payload.toString())
    }

    /**
     * 发送文本或断句后的对话内容
     */
    fun sendTextMessage(text: String, audioBase64: String? = null, personaId: String? = null) {
        val payload = JSONObject().apply {
            put("type", "text_message")
            put("text", text)
            if (!personaId.isNullOrBlank()) {
                put("persona_id", personaId)
            }
            if (audioBase64 != null) {
                put("audio_base64", audioBase64)
            }
        }
        webSocket?.send(payload.toString())
    }

    fun disconnect() {
        val oldSocket = webSocket
        webSocket = null
        isConnecting = false
        isConnected = false
        try {
            oldSocket?.close(1000, "Client disconnect")
        } catch (e: Exception) {
            e.printStackTrace()
        }
    }
}
