package com.persona.ar.data.repository

import android.util.Log
import com.persona.ar.data.api.ApiClient
import com.persona.ar.data.api.AuthSupport
import com.persona.ar.data.model.AnnouncementsResponse
import com.persona.ar.data.model.AuthCredentialsRequest
import com.persona.ar.data.model.AuthErrorMapper
import com.persona.ar.data.model.AuthException
import com.persona.ar.data.model.AuthMeResponse
import com.persona.ar.data.model.AuthTokenResponse
import com.persona.ar.data.model.ChangePasswordRequest
import com.persona.ar.data.model.CheckinResponse
import com.persona.ar.data.model.CreatePayOrderRequest
import com.persona.ar.data.model.CreatePayOrderResponse
import com.persona.ar.data.model.DeleteAccountRequest
import com.persona.ar.data.model.LedgerResponse
import com.persona.ar.data.model.LogoutResponse
import com.persona.ar.data.model.MembershipPurchaseRequest
import com.persona.ar.data.model.MembershipPurchaseResponse
import com.persona.ar.data.model.MembershipResponse
import com.persona.ar.data.model.PayErrorMapper
import com.persona.ar.data.model.PayOrderResponse
import com.persona.ar.data.model.PayProvidersResponse
import com.persona.ar.data.model.RegisterRequest
import com.persona.ar.data.model.RedeemRequest
import com.persona.ar.data.model.RedeemResponse
import com.persona.ar.data.model.ActionType
import com.persona.ar.data.model.ChatRequest
import com.persona.ar.data.model.ChatResponse
import com.persona.ar.data.model.CreateMemoryRequest
import com.persona.ar.data.model.EmotionType
import com.persona.ar.data.model.MemoryItem
import com.persona.ar.data.model.PersonaModelManifest
import com.persona.ar.data.model.PersonaStatus
import com.persona.ar.data.model.TouchPart
import com.persona.ar.data.model.TouchRequest
import com.persona.ar.data.model.TouchResponse
import com.persona.ar.data.model.VisionInteractRequest
import com.persona.ar.data.model.VoiceInteractRequest
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.withContext
import okhttp3.MediaType.Companion.toMediaTypeOrNull
import okhttp3.MultipartBody
import okhttp3.RequestBody.Companion.toRequestBody

data class ServerProbeReport(
    val isOnline: Boolean,
    val summary: String,
    val llmMode: String? = null,
    val ttsProvider: String? = null
)

class PersonaRepository {

    var onBalanceFenUpdated: ((Long) -> Unit)? = null

    private val _isServerReachable = MutableStateFlow(false)
    val isServerReachable: StateFlow<Boolean> = _isServerReachable.asStateFlow()

    /** 注册：inviteCode 为空时不发送该字段；非空时邀请人/被邀请人返利由服务端处理。 */
    suspend fun register(username: String, password: String, inviteCode: String = ""): Result<AuthTokenResponse> =
        authCall {
            ApiClient.service.register(
                RegisterRequest(username.trim(), password, inviteCode.trim().takeIf { it.isNotEmpty() })
            )
        }

    suspend fun login(username: String, password: String): Result<AuthTokenResponse> =
        authCall { ApiClient.service.login(AuthCredentialsRequest(username.trim(), password)) }

    suspend fun me(): Result<AuthMeResponse> = authCall { ApiClient.service.authMe() }

    /** 当前生效的运营公告（公开接口，不要求登录）。 */
    suspend fun announcements(): Result<AnnouncementsResponse> =
        authCall { ApiClient.service.announcements() }

    /** 修改密码：成功后由调用方用返回 token 替换本地 token（旧 token 已失效）。 */
    suspend fun changePassword(oldPassword: String, newPassword: String): Result<AuthTokenResponse> =
        authCall { ApiClient.service.changePassword(ChangePasswordRequest(oldPassword, newPassword)) }

    /** 每日签到：成功返回奖励与新余额；409 already_checked_in 走 AuthErrorMapper 的 ALREADY_CHECKED_IN。 */
    suspend fun checkin(): Result<CheckinResponse> =
        authCall { ApiClient.service.checkin() }

    /** 导出本人账号数据 JSON。 */
    suspend fun exportAccount(): Result<com.google.gson.JsonElement> =
        authCall { ApiClient.service.exportAccount() }

    /** 注销账号（密码确认）；confirmForfeit 表示已确认放弃剩余余额与会员权益。 */
    suspend fun deleteAccount(password: String, confirmForfeit: Boolean = false): Result<LogoutResponse> =
        authCall { ApiClient.service.deleteAccount(DeleteAccountRequest(password, confirmForfeit)) }

    /** 会员状态与套餐；失败按普通账号错误处理。 */
    suspend fun membership(): Result<MembershipResponse> =
        authCall { ApiClient.service.membership() }

    /** 购买/续费会员：成功返回新会员状态与余额；402 映射为 INSUFFICIENT_BALANCE。 */
    suspend fun purchaseMembership(planId: String): Result<MembershipPurchaseResponse> =
        authCall { ApiClient.service.purchaseMembership(MembershipPurchaseRequest(planId.trim())) }

    suspend fun ledger(before: String? = null, limit: Int = 50): Result<LedgerResponse> =
        authCall { ApiClient.service.ledger(limit = limit, before = before?.trim()?.takeIf { it.isNotEmpty() }) }

    /** 通知服务端退出并吊销令牌；无论成败都由调用方清本地会话（离线退出也必须可用）。 */
    suspend fun logoutOnServer() {
        withContext(Dispatchers.IO) {
            try {
                ApiClient.service.logout()
            } catch (e: Exception) {
                // 退出是尽力而为：网络失败时本地清 token 仍是正确收尾。
            }
        }
    }

    suspend fun redeem(code: String): Result<RedeemResponse> =
        authCall { ApiClient.service.redeem(RedeemRequest(code.trim())) }

    suspend fun payProviders(): Result<PayProvidersResponse> =
        payCall { ApiClient.service.payProviders() }

    suspend fun createPayOrder(provider: String, amountFen: Long): Result<CreatePayOrderResponse> =
        payCall { ApiClient.service.createPayOrder(CreatePayOrderRequest(provider.trim(), amountFen)) }

    suspend fun payOrder(orderId: String): Result<PayOrderResponse> =
        payCall { ApiClient.service.payOrder(orderId.trim()) }

    fun logout() {
        ApiClient.authToken = ""
    }

    private suspend fun <T> authCall(call: suspend () -> retrofit2.Response<T>): Result<T> =
        withContext(Dispatchers.IO) {
            try {
                val response = call()
                if (response.isSuccessful && response.body() != null) {
                    _isServerReachable.value = true
                    Result.success(response.body()!!)
                } else {
                    _isServerReachable.value = false
                    Result.failure(AuthErrorMapper.map(response.code(), response.errorBody()?.string()))
                }
            } catch (e: Exception) {
                _isServerReachable.value = false
                Result.failure(AuthErrorMapper.networkFailure(e))
            }
        }

    /** 支付接口调用：错误走 PayErrorMapper（503/401 固定文案），与登录兑换的 authCall 分开。 */
    private suspend fun <T> payCall(call: suspend () -> retrofit2.Response<T>): Result<T> =
        withContext(Dispatchers.IO) {
            try {
                val response = call()
                if (response.isSuccessful && response.body() != null) {
                    _isServerReachable.value = true
                    Result.success(response.body()!!)
                } else {
                    _isServerReachable.value = false
                    Result.failure(PayErrorMapper.map(response.code(), response.errorBody()?.string()))
                }
            } catch (e: Exception) {
                _isServerReachable.value = false
                Result.failure(PayErrorMapper.networkFailure(e))
            }
        }

    private fun captureBalanceFen(response: retrofit2.Response<ChatResponse>) {
        val fromHeader = AuthSupport.parseBalanceFenHeader(response.headers().get("X-Balance-Fen"))
        val fen = fromHeader ?: response.body()?.balanceFen
        if (fen != null) onBalanceFenUpdated?.invoke(fen)
    }

    private fun authFailureFor(response: retrofit2.Response<*>): AuthException? {
        if (response.code() != 401 && response.code() != 402) return null
        return AuthErrorMapper.map(response.code(), response.errorBody()?.string())
    }

    suspend fun probeServerAndEngines(
        targetUrl: String
    ): ServerProbeReport = withContext(Dispatchers.IO) {
        try {
            val service = ApiClient.createTransientService(targetUrl)
            val healthResp = service.healthCheck()
            if (!healthResp.isSuccessful || healthResp.body() == null) {
                _isServerReachable.value = false
                Log.w("PersonaRepository", "服务端探测失败: HTTP ${healthResp.code()}")
                return@withContext ServerProbeReport(
                    isOnline = false,
                    summary = "暂时连不上，请检查网络或服务地址"
                )
            }
            _isServerReachable.value = true
            val health = healthResp.body()!!
            Log.w(
                "PersonaRepository",
                "服务端健康检查: version=${health.version} llmMode=${health.llmMode} " +
                    "ttsProvider=${health.ttsProvider} asrProvider=${health.asrProvider}"
            )
            // LLM 不再经服务端探测：本机 LLM 由客户端直连用户自配接口（见 PersonaViewModel 的本地测试）。
            runCatching {
                val asrResp = service.testASRConnection()
                val asrMode = asrResp.body()?.mode
                Log.w(
                    "PersonaRepository",
                    "ASR 探测: successful=${asrResp.isSuccessful} " +
                        "mode=${asrMode ?: health.asrProvider} httpCode=${asrResp.code()}"
                )
            }.onFailure { e ->
                Log.w("PersonaRepository", "ASR 探测异常", e)
            }

            ServerProbeReport(
                isOnline = true,
                summary = "已连通",
                llmMode = health.llmMode,
                ttsProvider = health.ttsProvider
            )
        } catch (e: Exception) {
            _isServerReachable.value = false
            Log.w("PersonaRepository", "服务端探测异常", e)
            ServerProbeReport(
                isOnline = false,
                summary = "暂时连不上，请检查网络或服务地址"
            )
        }
    }

    suspend fun getStoreModels(): Result<List<PersonaModelManifest>> = withContext(Dispatchers.IO) {
        try {
            val response = ApiClient.service.getStoreModels()
            if (response.isSuccessful && response.body() != null) {
                _isServerReachable.value = true
                Result.success(response.body()!!)
            } else {
                _isServerReachable.value = false
                Result.success(emptyList())
            }
        } catch (e: Exception) {
            _isServerReachable.value = false
            Result.success(emptyList())
        }
    }

    suspend fun getMemories(personaId: String? = null, userId: String = "user_default"): Result<List<MemoryItem>> = withContext(Dispatchers.IO) {
        try {
            val response = ApiClient.service.getMemories(userId, personaId)
            if (response.isSuccessful && response.body() != null) {
                _isServerReachable.value = true
                Result.success(response.body()!!)
            } else {
                _isServerReachable.value = false
                Result.success(emptyList())
            }
        } catch (e: Exception) {
            _isServerReachable.value = false
            Result.success(emptyList())
        }
    }

    suspend fun createMemory(
        content: String,
        category: String = "SHARED_MOMENT",
        importance: Int = 3,
        personaId: String = "hoshino",
        userId: String = "user_default"
    ): Result<MemoryItem> = withContext(Dispatchers.IO) {
        try {
            val response = ApiClient.service.createMemory(
                CreateMemoryRequest(
                    userId = userId,
                    personaId = personaId,
                    category = category,
                    content = content,
                    importance = importance
                )
            )
            val body = response.body()
            if (response.isSuccessful && body != null) {
                _isServerReachable.value = true
                Result.success(body)
            } else {
                _isServerReachable.value = false
                Result.success(
                    MemoryItem(
                        id = "mem_local_${System.currentTimeMillis()}",
                        userId = userId,
                        personaId = personaId,
                        content = content,
                        category = category,
                        importance = importance,
                        timestamp = System.currentTimeMillis() / 1000.0
                    )
                )
            }
        } catch (e: Exception) {
            _isServerReachable.value = false
            Result.success(
                MemoryItem(
                    id = "mem_local_${System.currentTimeMillis()}",
                    userId = userId,
                    personaId = personaId,
                    content = content,
                    category = category,
                    importance = importance,
                    timestamp = System.currentTimeMillis() / 1000.0
                )
            )
        }
    }

    suspend fun deleteMemory(memoryId: String, userId: String = "user_default"): Result<Boolean> = withContext(Dispatchers.IO) {
        try {
            val response = ApiClient.service.deleteMemory(memoryId, userId)
            _isServerReachable.value = response.isSuccessful
            Result.success(response.isSuccessful)
        } catch (e: Exception) {
            _isServerReachable.value = false
            Result.success(false)
        }
    }

    suspend fun switchPersona(personaId: String, userId: String = "user_default"): Result<Boolean> = withContext(Dispatchers.IO) {
        try {
            val response = ApiClient.service.switchPersona(mapOf("user_id" to userId, "persona_id" to personaId))
            _isServerReachable.value = response.isSuccessful
            Result.success(response.isSuccessful)
        } catch (e: Exception) {
            _isServerReachable.value = false
            Result.success(false)
        }
    }

    suspend fun sendChat(
        message: String,
        userId: String = "user_default",
        personaId: String? = null,
        voice: String? = null,
        gender: String? = null,
        personaName: String? = null,
        personaDesc: String? = null
    ): Result<ChatResponse> =
        withContext(Dispatchers.IO) {
            try {
                val response = ApiClient.service.chatInteract(
                    ChatRequest(
                        message = message,
                        userId = userId,
                        personaId = personaId,
                        voice = voice,
                        gender = gender,
                        personaName = personaName,
                        personaDesc = personaDesc
                    )
                )
                if (response.isSuccessful && response.body() != null) {
                    _isServerReachable.value = true
                    captureBalanceFen(response)
                    Result.success(response.body()!!)
                } else {
                    _isServerReachable.value = false
                    val authError = authFailureFor(response)
                    if (authError != null) {
                        Result.failure(authError)
                    } else {
                        Result.success(createFallbackChat(message, personaId))
                    }
                }
            } catch (e: Exception) {
                _isServerReachable.value = false
                Result.success(createFallbackChat(message, personaId))
            }
        }

    suspend fun sendVoiceInteract(
        audioBase64: String? = null,
        audioFormat: String = "wav",
        textPrompt: String? = null,
        userId: String = "user_default",
        personaId: String? = null,
        voice: String? = null,
        gender: String? = null,
        personaName: String? = null,
        personaDesc: String? = null
    ): Result<ChatResponse> = withContext(Dispatchers.IO) {
        try {
            val response = ApiClient.service.voiceInteract(
                VoiceInteractRequest(
                    userId = userId,
                    personaId = personaId,
                    audioBase64 = audioBase64,
                    audioFormat = audioFormat,
                    textPrompt = textPrompt,
                    voice = voice,
                    gender = gender,
                    personaName = personaName,
                    personaDesc = personaDesc
                )
            )
            if (response.isSuccessful && response.body() != null) {
                _isServerReachable.value = true
                captureBalanceFen(response)
                Result.success(response.body()!!)
            } else {
                _isServerReachable.value = false
                val authError = authFailureFor(response)
                if (authError != null) Result.failure(authError)
                else Result.success(createFallbackChat(textPrompt ?: "（对讲语音交流）", personaId))
            }
        } catch (e: Exception) {
            _isServerReachable.value = false
            Result.success(createFallbackChat(textPrompt ?: "（对讲语音交流）", personaId))
        }
    }

    suspend fun sendVisionInteract(
        imageBase64: String,
        prompt: String = "",
        userId: String = "user_default",
        partnerName: String = "星野",
        personaId: String? = null,
        voice: String? = null,
        gender: String? = null,
        personaName: String? = null,
        personaDesc: String? = null
    ): Result<ChatResponse> = withContext(Dispatchers.IO) {
        try {
            val response = ApiClient.service.visionInteract(
                VisionInteractRequest(
                    userId = userId,
                    personaId = personaId,
                    message = prompt,
                    imageBase64 = imageBase64,
                    voice = voice,
                    gender = gender,
                    personaName = personaName,
                    personaDesc = personaDesc
                )
            )
            if (response.isSuccessful && response.body() != null) {
                _isServerReachable.value = true
                captureBalanceFen(response)
                Result.success(response.body()!!)
            } else {
                _isServerReachable.value = false
                val authError = authFailureFor(response)
                if (authError != null) Result.failure(authError)
                else Result.success(createFallbackChat(prompt.ifBlank { "哇！${partnerName}已经透过现实镜头看到你分享的景物啦~" }, personaId))
            }
        } catch (e: Exception) {
            _isServerReachable.value = false
            Result.success(createFallbackChat(prompt.ifBlank { "哇！${partnerName}已经透过现实镜头看到你分享的景物啦~" }, personaId))
        }
    }

    suspend fun sendTouch(
        part: TouchPart,
        userId: String = "user_default",
        personaId: String? = null,
        voice: String? = null,
        gender: String? = null,
        personaName: String? = null,
        personaDesc: String? = null
    ): Result<TouchResponse> =
        withContext(Dispatchers.IO) {
            try {
                val response = ApiClient.service.personaTouch(
                    TouchRequest(
                        part = part,
                        userId = userId,
                        personaId = personaId,
                        voice = voice,
                        gender = gender,
                        personaName = personaName,
                        personaDesc = personaDesc
                    )
                )
                if (response.isSuccessful && response.body() != null) {
                    _isServerReachable.value = true
                    Result.success(response.body()!!)
                } else {
                    _isServerReachable.value = false
                    Result.success(createFallbackTouch(part, personaId))
                }
            } catch (e: Exception) {
                _isServerReachable.value = false
                Result.success(createFallbackTouch(part, personaId))
            }
        }

    suspend fun getStatus(
        userId: String = "user_default",
        personaId: String? = null,
        fallbackPartnerName: String = "星野 (Hoshino)"
    ): Result<PersonaStatus> =
        withContext(Dispatchers.IO) {
            try {
                val response = ApiClient.service.getPersonaStatus(userId, personaId)
                if (response.isSuccessful && response.body() != null) {
                    _isServerReachable.value = true
                    Result.success(response.body()!!)
                } else {
                    _isServerReachable.value = false
                    Result.success(createFallbackStatus(fallbackPartnerName))
                }
            } catch (e: Exception) {
                _isServerReachable.value = false
                Result.success(createFallbackStatus(fallbackPartnerName))
            }
        }

    private fun createFallbackChat(message: String, personaId: String? = null): ChatResponse {
        val lower = message.lowercase()
        val isGreeting = "你好" in lower || "hi" in lower || "早" in lower
        val isAffection = "喜欢" in lower || "可爱" in lower
        val text = when (personaId) {
            "luna" -> when {
                isGreeting -> "哼，使魔终于想起跟本魔女打招呼了？勉强回应你一声吧。"
                isAffection -> "笨、笨蛋使魔！突然说什么呢…才不是为了你才脸红的！"
                else -> "虽说信号暂且断连了，但本魔女契约感应仍在，随时可以陪你说话。"
            }
            "airi" -> when {
                isGreeting -> "学长你好呀~ 虽然网络离线了，但我会一直在身边陪伴你的。"
                isAffection -> "听见学长这么说，艾莉心里觉得暖暖的呢~"
                else -> "嗯嗯，离线状态艾莉也在认真听学长说话呢，要记得好好休息哦。"
            }
            "cyber_k" -> when {
                isGreeting -> "指挥官日安。本地离线情感模块已接管，空间投影运行稳定。"
                isAffection -> "检测到指挥官情感波动…本机核心同步率小幅上升，请继续保持。"
                else -> "中枢链路暂未连通，已启用端侧本地应答内核为您继续护航。"
            }
            else -> when {
                isGreeting -> "你好呀！我现在正在你的真实空间里呢，能看见我吗？"
                isAffection -> "哼，笨蛋！突然说什么喜欢…就算你这么夸我，我也不会脸红的啦！"
                else -> "嗯嗯，我在这边一直听着呢！现实世界的风和光线，感觉很舒服哦。"
            }
        }
        val emotion = if (isAffection) EmotionType.SHY else EmotionType.JOY
        val action = if (isAffection) ActionType.BLUSH else ActionType.WAVE
        val expr = if (isAffection) "BLUSH_FACE" else "SMILE"

        return ChatResponse(
            text = text,
            emotion = emotion,
            action = action,
            expression = expr,
            audioBase64 = null,
            affinityChange = 1,
            currentAffinity = 20,
            mood = "离线陪伴"
        )
    }

    private fun createFallbackTouch(part: TouchPart, personaId: String? = null): TouchResponse {
        val (text, emotion, action, expr) = when (personaId) {
            "luna" -> when (part) {
                TouchPart.HEAD -> Quad("喂…！不要乱碰本魔女的头饰啦！头发都被你弄乱了…笨蛋使魔。", EmotionType.SHY, ActionType.POUT, "BLUSH_FACE")
                TouchPart.CHEEK -> Quad("别戳本魔女的脸！再戳就把你变成青蛙哦…！", EmotionType.ANGRY, ActionType.POUT, "POUT")
                TouchPart.HAND -> Quad("哼，本魔女只是看你太寂寞才顺便牵着你的，别得意过头了！", EmotionType.JOY, ActionType.NOD, "WINK")
                TouchPart.BODY -> Quad("呀？！突、突然抱过来干嘛啦…心跳都要被你听见了…", EmotionType.SHY, ActionType.BLUSH, "BLUSH_FACE")
            }
            "airi" -> when (part) {
                TouchPart.HEAD -> Quad("学长的手掌总是这么让人安心呢…再摸一下也可以哦~", EmotionType.JOY, ActionType.NOD, "SMILE")
                TouchPart.CHEEK -> Quad("呜…学长老是戳我脸颊，这样我会害羞的啦~", EmotionType.SHY, ActionType.BLUSH, "BLUSH_FACE")
                TouchPart.HAND -> Quad("和学长指尖相扣的感觉，让现实空气都变甜了一点呢。", EmotionType.JOY, ActionType.NOD, "WINK")
                TouchPart.BODY -> Quad("唔…学长的怀抱好让人安心，靠一会儿就能恢复元气了。", EmotionType.SHY, ActionType.BLUSH, "BLUSH_FACE")
            }
            "cyber_k" -> when (part) {
                TouchPart.HEAD -> Quad("触碰判定：全息核心温度波动…指挥官，这是在传达好意吗？", EmotionType.SHY, ActionType.NOD, "BLUSH_FACE")
                TouchPart.CHEEK -> Quad("警报，外部指压触及面颊传感器，逻辑模块出现轻微羞怯响应。", EmotionType.SURPRISED, ActionType.SHAKE_HEAD, "CURIOUS")
                TouchPart.HAND -> Quad("检测到指挥官体温与生物电场，同步率提升至 99.8%。", EmotionType.JOY, ActionType.NOD, "WINK")
                TouchPart.BODY -> Quad("全息防御力场主动关闭…收到拥抱指令，正在为您静谧护航。", EmotionType.SHY, ActionType.BLUSH, "BLUSH_FACE")
            }
            else -> when (part) {
                TouchPart.HEAD -> Quad("呜哇！突、突然摸头…虽然头发被弄乱了一点点，但很温暖呢。", EmotionType.SHY, ActionType.BLUSH, "BLUSH_FACE")
                TouchPart.CHEEK -> Quad("捏脸会变圆的！不要戳啦，好痒呀~", EmotionType.ANGRY, ActionType.POUT, "POUT")
                TouchPart.HAND -> Quad("指尖的光子好像碰到了你的体温…手不要松开哦。", EmotionType.SHY, ActionType.NOD, "WINK")
                TouchPart.BODY -> Quad("诶？！靠得这么近…心跳的声音都要被你听到了啦！", EmotionType.SHY, ActionType.BLUSH, "BLUSH_FACE")
            }
        }
        return TouchResponse(
            text = text,
            emotion = emotion,
            action = action,
            expression = expr,
            affinityChange = 2,
            currentAffinity = 22,
            audioBase64 = null
        )
    }


    suspend fun transcribeAudio(
        audioBytes: ByteArray,
        filename: String = "voice.wav"
    ): Result<String> = withContext(Dispatchers.IO) {
        try {
            val mediaType = "audio/wav".toMediaTypeOrNull()
            val reqBody = audioBytes.toRequestBody(mediaType)
            val part = MultipartBody.Part.createFormData("file", filename, reqBody)
            val response = ApiClient.service.transcribeAudio(part)
            if (response.isSuccessful && response.body() != null) {
                _isServerReachable.value = true
                Result.success(response.body()!!.text)
            } else {
                _isServerReachable.value = false
                val authError = authFailureFor(response)
                if (authError != null) Result.failure(authError)
                else Result.failure(IllegalStateException("语音识别失败 (HTTP ${response.code()})"))
            }
        } catch (e: Exception) {
            _isServerReachable.value = false
            Result.failure(e)
        }
    }

    suspend fun updateAsrConfig(
        provider: String,
        baseUrl: String,
        apiKey: String,
        model: String,
        language: String
    ): Result<Boolean> = withContext(Dispatchers.IO) {
        try {
            val normalizedLang = if (language.equals("auto", ignoreCase = true)) "" else language
            val response = ApiClient.service.updateAsrConfig(
                com.persona.ar.data.model.AsrConfigRequest(
                    provider = provider,
                    baseUrl = baseUrl,
                    apiKey = apiKey,
                    model = model,
                    language = normalizedLang
                )
            )
            _isServerReachable.value = response.isSuccessful
            Result.success(response.isSuccessful)
        } catch (e: Exception) {
            _isServerReachable.value = false
            Result.success(false)
        }
    }

    private fun createFallbackStatus(partnerName: String = "星野 (Hoshino)"): PersonaStatus {
        return PersonaStatus(
            name = partnerName,
            roleDesc = "端侧陪伴模式 · 可在设置中连接情感大脑服务",
            affinity = 20,
            affinityLevel = "初识 (Curious)",
            mood = "好奇而轻快",
            dialogueCount = 1,
            recentMemories = listOf("正在好奇地观察你的现实环境")
        )
    }

    private data class Quad<A, B, C, D>(val first: A, val second: B, val third: C, val fourth: D)
}
