package com.persona.ar.data.api

import android.util.Log
import com.google.gson.Gson
import com.persona.ar.data.preferences.PersonaSettingsCodec
import com.persona.ar.data.space.SpaceBattleAction
import com.persona.ar.data.space.SpaceBattleKind
import com.persona.ar.data.space.SpaceBattleMessage
import com.persona.ar.data.space.SpaceInteractionKind
import com.persona.ar.data.space.SpaceInteractionMessage
import com.persona.ar.data.space.SpacePoseMessage
import com.persona.ar.data.space.SpaceSnapshot
import com.persona.ar.data.space.SpaceStance
import okhttp3.*
import org.json.JSONObject
import java.net.URLEncoder
import java.util.concurrent.TimeUnit

/**
 * 共享空间 WebSocket 客户端（契约 1.3 / 2.4）。
 *
 * - 连接地址：`{baseUrl}/api/v1/space/ws?room_id=...&participant_id=...`（http→ws / https→wss）；
 * - 服务端消息按 type 分发：ready / snapshot / pose / interaction / battle / error；
 * - 明确约定：**断开后不自动重连**，重连与状态清理由 ViewModel 层负责；
 * - 调用 [disconnect] 主动下线不会触发 [onClosed]（避免误触发上层重连）。
 */
class SpaceWebSocketClient {

    private val gson = Gson()

    private val client = OkHttpClient.Builder()
        .pingInterval(20, TimeUnit.SECONDS)
        .connectTimeout(5, TimeUnit.SECONDS)
        .readTimeout(0, TimeUnit.MILLISECONDS)
        .build()

    private var webSocket: WebSocket? = null
    @Volatile
    private var connected = false
    @Volatile
    private var connecting = false

    /** 连接成功后的首条消息（含自己的快照） */
    var onReady: ((SpaceSnapshot) -> Unit)? = null

    /** 成员加入/离开/校准变化后推送的最新快照 */
    var onSnapshot: ((SpaceSnapshot) -> Unit)? = null

    /** 成员位姿广播 */
    var onPose: ((SpacePoseMessage) -> Unit)? = null

    /** 成员间互动消息 */
    var onInteraction: ((SpaceInteractionMessage) -> Unit)? = null

    /** 对战下行帧（started / hit / down / ended / guard） */
    var onBattle: ((SpaceBattleMessage) -> Unit)? = null

    /** 服务端 error 类型消息或连接失败（文案可直接展示） */
    var onError: ((String) -> Unit)? = null

    /** 连接被对端关闭或网络异常断开（不含主动 [disconnect]） */
    var onClosed: (() -> Unit)? = null

    val isConnected: Boolean
        get() = connected

    fun connect(baseUrl: String, roomId: String, participantId: String) {
        if (connected || connecting) return
        if (roomId.isBlank() || participantId.isBlank()) return

        val normalized = PersonaSettingsCodec.normalizeServerUrl(baseUrl)
        val encodedRoom = encode(roomId)
        val encodedParticipant = encode(participantId)
        val wsBase = normalized.replace("http://", "ws://").replace("https://", "wss://")
        val wsPathUrl = wsBase.removeSuffix("/") +
            "/api/v1/space/ws?room_id=$encodedRoom&participant_id=$encodedParticipant"
        val wsUrl = AuthSupport.withTokenQuery(wsPathUrl, ApiClient.authToken)

        connecting = true
        val request = try {
            Request.Builder().url(wsUrl).build()
        } catch (e: IllegalArgumentException) {
            connecting = false
            Log.w(TAG, "共享空间 WebSocket 地址非法: $wsUrl")
            onError?.invoke("共享空间地址无效：${e.message}")
            return
        }
        var createdSocket: WebSocket? = null
        createdSocket = client.newWebSocket(request, object : WebSocketListener() {
            override fun onOpen(webSocket: WebSocket, response: Response) {
                if (this@SpaceWebSocketClient.webSocket !== webSocket) return
                connecting = false
                connected = true
                Log.d(TAG, "共享空间 WebSocket 已连接: $wsPathUrl")
            }

            override fun onMessage(webSocket: WebSocket, text: String) {
                if (this@SpaceWebSocketClient.webSocket !== webSocket) return
                try {
                    val obj = JSONObject(text)
                    when (obj.optString("type")) {
                        "ready" -> {
                            val snapshot = parseSnapshot(obj.optJSONObject("snapshot"))
                            if (snapshot != null) onReady?.invoke(snapshot)
                        }
                        "snapshot" -> {
                            val snapshot = parseSnapshot(obj.optJSONObject("snapshot"))
                            if (snapshot != null) onSnapshot?.invoke(snapshot)
                        }
                        "pose" -> {
                            val participantId = obj.optString("participant_id")
                            if (participantId.isNotEmpty()) {
                                onPose?.invoke(
                                    SpacePoseMessage(
                                        participantId = participantId,
                                        x = obj.optDouble("x", 0.0),
                                        z = obj.optDouble("z", 0.0),
                                        yaw = obj.optDouble("yaw", 0.0),
                                        stance = SpaceStance.normalize(obj.optString("stance")),
                                        updatedAt = obj.optLong("updated_at", System.currentTimeMillis())
                                    )
                                )
                            }
                        }
                        "interaction" -> {
                            val fromId = obj.optString("from_id")
                            if (fromId.isNotEmpty()) {
                                onInteraction?.invoke(
                                    SpaceInteractionMessage(
                                        id = obj.optString("id"),
                                        roomId = obj.optString("room_id"),
                                        fromId = fromId,
                                        fromName = obj.optString("from_name"),
                                        targetId = obj.optString("target_id"),
                                        kind = obj.optString("kind"),
                                        createdAt = obj.optLong("created_at", System.currentTimeMillis())
                                    )
                                )
                            }
                        }
                        "battle" -> {
                            val battle = parseBattle(obj)
                            if (battle != null) onBattle?.invoke(battle)
                        }
                        "error" -> {
                            val detail = obj.optString("detail").ifBlank { "共享空间服务异常" }
                            onError?.invoke(detail)
                        }
                    }
                } catch (e: Exception) {
                    Log.e(TAG, "解析共享空间消息失败: $e")
                }
            }

            override fun onFailure(webSocket: WebSocket, t: Throwable, response: Response?) {
                if (this@SpaceWebSocketClient.webSocket !== webSocket) return
                connecting = false
                connected = false
                this@SpaceWebSocketClient.webSocket = null
                Log.w(TAG, "共享空间 WebSocket 连接失败: ${t.message}")
                val httpCode = response?.code
                if (httpCode == 401) onError?.invoke("登录状态已失效，请重新登录后进入共享空间")
                else if (httpCode == 402) onError?.invoke("服务端大模型余额不足，请充值或在设置中配置本机大模型")
                else onError?.invoke(t.message ?: "共享空间连接失败")
                this@SpaceWebSocketClient.onClosed?.invoke()
            }

            override fun onClosed(webSocket: WebSocket, code: Int, reason: String) {
                if (this@SpaceWebSocketClient.webSocket !== webSocket) return
                connecting = false
                connected = false
                this@SpaceWebSocketClient.webSocket = null
                Log.d(TAG, "共享空间 WebSocket 已关闭: $code $reason")
                if (code == 4401) onError?.invoke("登录状态已失效，请重新登录后进入共享空间")
                else if (code == 4402) onError?.invoke("服务端大模型余额不足，请充值或在设置中配置本机大模型")
                this@SpaceWebSocketClient.onClosed?.invoke()
            }
        })
        webSocket = createdSocket
    }

    /** 上报自己的位姿（服务端节流到 10Hz，非法数值会被丢弃） */
    fun sendPose(x: Double, z: Double, yaw: Double, stance: String) {
        if (!connected) return
        if (!x.isFinite() || !z.isFinite() || !yaw.isFinite()) return
        val payload = JSONObject().apply {
            put("type", "pose")
            put("x", x)
            put("z", z)
            put("yaw", yaw)
            put("stance", SpaceStance.normalize(stance))
        }
        webSocket?.send(payload.toString())
    }

    /** 向指定成员发起互动；kind 不在白名单（wave/heart/greet/nod）时直接忽略 */
    fun sendInteraction(targetId: String, kind: String) {
        if (!connected) return
        if (targetId.isBlank() || !SpaceInteractionKind.isSupported(kind)) return
        val payload = JSONObject().apply {
            put("type", "interact")
            put("target_id", targetId)
            put("kind", kind)
        }
        webSocket?.send(payload.toString())
    }

    /** 房主发起对战：人数、是否已在战中等规则由服务端裁定 */
    fun startBattle() {
        if (!connected) return
        val payload = JSONObject().apply {
            put("type", "battle_start")
        }
        webSocket?.send(payload.toString())
    }

    /**
     * 发起攻击或格挡。
     * 竞技模式攻击必须带目标；练习模式没有真人对手，允许 target_id 为空（服务端会忽略）。
     * 格挡不需要 target_id。冷却与伤害由服务端裁定，本地只做参数防呆。
     */
    fun battleAction(action: String, targetId: String, practice: Boolean = false) {
        if (!connected) return
        if (!SpaceBattleAction.isSupported(action)) return
        if (action == SpaceBattleAction.ATTACK && targetId.isBlank() && !practice) return
        val payload = JSONObject().apply {
            put("type", "battle_action")
            put("action", action)
            if (targetId.isNotBlank()) put("target_id", targetId)
        }
        webSocket?.send(payload.toString())
    }

    /** 房主提前结束对战 */
    fun endBattle() {
        if (!connected) return
        val payload = JSONObject().apply {
            put("type", "battle_end")
        }
        webSocket?.send(payload.toString())
    }

    /** 主动断开：不触发 [onClosed]，也不会自动重连 */
    fun disconnect() {
        val oldSocket = webSocket
        webSocket = null
        connecting = false
        connected = false
        try {
            oldSocket?.close(1000, "Client disconnect")
        } catch (e: Exception) {
            Log.w(TAG, "关闭共享空间 WebSocket 时出现异常: $e")
        }
    }

    private fun parseSnapshot(json: JSONObject?): SpaceSnapshot? {
        if (json == null) return null
        return runCatching { gson.fromJson(json.toString(), SpaceSnapshot::class.java) }.getOrNull()
    }

    /** 解析 battle 下行帧；kind 不在白名单（started/hit/down/ended/guard）时丢弃 */
    private fun parseBattle(json: JSONObject): SpaceBattleMessage? =
        runCatching { gson.fromJson(json.toString(), SpaceBattleMessage::class.java) }
            .getOrNull()
            ?.takeIf { SpaceBattleKind.isSupported(it.kind) }

    private fun encode(raw: String): String =
        runCatching { URLEncoder.encode(raw, "UTF-8") }.getOrDefault(raw)

    private companion object {
        const val TAG = "SpaceWS"
    }
}
