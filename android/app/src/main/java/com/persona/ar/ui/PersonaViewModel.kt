package com.persona.ar.ui

import android.Manifest
import android.app.Application
import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context
import android.content.pm.PackageManager
import android.graphics.Bitmap
import android.util.Base64
import androidx.core.content.ContextCompat
import androidx.lifecycle.AndroidViewModel
import androidx.lifecycle.viewModelScope
import com.persona.ar.ar.ARSpatialAnchor
import com.persona.ar.ar.ARTrackerType
import com.persona.ar.ar.ARTrackingStatus
import com.persona.ar.ar.EnvironmentalOpticalProfile
import com.persona.ar.ar.HuaweiAREngineSession
import com.persona.ar.ar.UniversalSensorSurfaceTracker
import com.persona.ar.ar.VisualAnchorObservation
import com.persona.ar.audio.AudioPlayer
import com.persona.ar.audio.VoiceRecorder
import com.persona.ar.character.animation.ActionTiming
import com.persona.ar.character.loader.PersonaModelManager
import com.persona.ar.character.skeleton.SkeletonStance
import com.persona.ar.data.api.ApiClient
import com.persona.ar.data.api.LocalLLMClient
import com.persona.ar.data.api.LocalLlmConfig
import com.persona.ar.data.api.LocalLlmMessage
import com.persona.ar.data.api.PersonaWebSocketClient
import com.persona.ar.data.local.LocalChatEngine
import com.persona.ar.data.local.LocalChatLogic
import com.persona.ar.data.local.LocalChatReply
import com.persona.ar.data.local.LocalPersonaProfile
import com.persona.ar.data.api.SpaceApi
import com.persona.ar.data.api.SpaceWebSocketClient
import com.persona.ar.data.api.spaceBodyOrThrow
import com.persona.ar.data.space.SpaceCalibrateRequest
import com.persona.ar.data.space.SpaceBattle
import com.persona.ar.data.space.SpaceBattleAction
import com.persona.ar.data.space.SpaceBattleKind
import com.persona.ar.data.space.SpaceBattleMessage
import com.persona.ar.data.space.SpaceBattleRules
import com.persona.ar.data.space.SpaceCreateRequest
import com.persona.ar.data.space.SpaceInteractionMessage
import com.persona.ar.data.space.SpaceJoinRequest
import com.persona.ar.data.space.SpaceMath
import com.persona.ar.data.space.SpaceParticipant
import com.persona.ar.data.space.SpacePoint
import com.persona.ar.data.space.SpacePoseMessage
import com.persona.ar.data.space.SpaceSnapshot
import com.persona.ar.data.space.SpaceStance
import com.persona.ar.data.space.SpaceTransform
import com.persona.ar.data.model.ActionType
import com.persona.ar.data.model.AuthErrorKind
import com.persona.ar.data.model.AuthException
import com.persona.ar.data.model.BillingLedgerPolicy
import com.persona.ar.data.model.BubbleDisplayMode
import com.persona.ar.data.model.ChatMessage
import com.persona.ar.data.model.EmotionType
import com.persona.ar.data.model.formatBalanceFen
import com.persona.ar.data.model.MessageSender
import com.persona.ar.data.model.PersonaModelManifest
import com.persona.ar.data.model.TouchPart
import com.persona.ar.ar.SpatialMath3D
import com.persona.ar.BuildConfig
import com.persona.ar.data.model.VoiceMode
import com.persona.ar.data.model.PayAmountValidator
import com.persona.ar.data.model.PayErrorMapper
import com.persona.ar.data.model.PayException
import com.persona.ar.data.model.PayOrderStatus
import com.persona.ar.data.model.PayPhase
import com.persona.ar.data.model.PayPollPolicy
import com.persona.ar.data.model.PayProviderPolicy
import com.persona.ar.data.preferences.PersonaPreferences
import com.persona.ar.data.preferences.PersonaSettingsCodec
import com.persona.ar.data.preferences.PersonaSettingsSnapshot
import com.persona.ar.data.repository.PersonaRepository
import com.persona.ar.util.MemoryCategoryMapper
import com.persona.ar.util.PersonaTextSanitizer
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.delay
import kotlinx.coroutines.isActive
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext
import java.io.ByteArrayOutputStream

class PersonaViewModel(application: Application) : AndroidViewModel(application) {

    private val repository = PersonaRepository()
    private val localChatEngine = LocalChatEngine(LocalLLMClient())
    private val audioPlayer = AudioPlayer(application)
    private val voiceRecorder = VoiceRecorder()
    private val universalTracker = UniversalSensorSurfaceTracker(application)
    /** 当前设备是否安装并支持华为 AR Engine；仅此时走华为 SLAM，其余设备保持自研 tracker。 */
    val isHuaweiEngineAvailable: Boolean = HuaweiAREngineSession.isAvailable(application)
    @Volatile private var huaweiSession: HuaweiAREngineSession? = null
    private var huaweiCollectJob: Job? = null
    private val modelManager = PersonaModelManager(application)
    private val preferences = PersonaPreferences(application)
    private val wsClient = PersonaWebSocketClient()
    private val spaceWs = SpaceWebSocketClient()
    private var spacePublishJob: Job? = null
    @Volatile private var spaceRoomId: String? = null
    @Volatile private var spaceSelfId: String? = null
    @Volatile private var spaceTransform: SpaceTransform? = null
    @Volatile private var spaceParticipants: List<SpaceParticipant> = emptyList()
    @Volatile private var selfRoomX = 0.0
    @Volatile private var selfRoomZ = 0.0
    @Volatile private var selfRoomYaw = 0.0
    @Volatile private var selfRoomPoseValid = false
    private var spaceToastToken = 0L
    private val spaceDisplayName: String = "旅人" + (1000..9999).random()
    private val vibrator = if (android.os.Build.VERSION.SDK_INT >= android.os.Build.VERSION_CODES.S) {
        application.getSystemService(android.os.VibratorManager::class.java)?.defaultVibrator
    } else {
        @Suppress("DEPRECATION")
        application.getSystemService(android.content.Context.VIBRATOR_SERVICE) as? android.os.Vibrator
    }

    private val _uiState = MutableStateFlow(PersonaUiState())
    val uiState: StateFlow<PersonaUiState> = _uiState.asStateFlow()

    private val createdAtMillis = System.currentTimeMillis()
    private var interactionEpoch = 0L
    private var voiceTurnEpoch = 0L
    private var pendingWsTurnEpoch = 0L
    private var rawStreamingText = ""
    private var lastAuthPromptKind: AuthErrorKind? = null
    private var payPollJob: Job? = null
    private val loginPromptText = "请先登录后使用服务端大模型，可在设置 · 账号与余额中登录或注册"
    private val balancePromptText = "服务端大模型余额不足，请充值或在设置中配置本机大模型"

    private fun activePersonaId(): String =
        _uiState.value.activeModel?.id ?: modelManager.activeModel.value.id

    /** 当前角色的音色与性别：服务端优先用 voice，缺省时按 gender 选默认男/女声。 */
    private data class ActivePersonaParams(
        val voice: String?,
        val gender: String?,
        val name: String?,
        val desc: String?
    )

    /** 当前角色的音色/性别与人设文案：服务端优先用 voice，没有内置注册表时用 name/desc 生成人设提示词。 */
    private fun activePersonaParams(): ActivePersonaParams {
        val model = _uiState.value.activeModel ?: modelManager.activeModel.value
        return ActivePersonaParams(
            voice = model.defaultVoice.takeIf { it.isNotBlank() },
            gender = model.gender.takeIf { it.isNotBlank() },
            name = model.name.takeIf { it.isNotBlank() },
            desc = model.description.takeIf { it.isNotBlank() }
        )
    }

    init {
        restorePersistedSettings()
        repository.onBalanceFenUpdated = { fen ->
            _uiState.update { it.copy(balanceFen = fen) }
            persistCurrentSettings()
        }
        setupAudioPlayer()
        setupVoiceRecorder()
        setupWebSocket()
        setupSpace()
        setupSensors()
        setupModelManager()
        viewModelScope.launch { modelManager.refreshRemoteCatalog() }
        observeServerReachability()
        // 对话状态/记忆接口已按登录账号鉴权：未登录不触发 401 请求，登录成功后再加载。
        if (_uiState.value.isLoggedIn) {
            loadInitialStatus()
            loadMemories()
        }
        refreshAuthMe()
    }

    private fun restorePersistedSettings() {
        val snapshot = preferences.load()
        ApiClient.baseUrl = snapshot.serverBaseUrl
        ApiClient.authToken = snapshot.authToken
        modelManager.restorePersistedState(snapshot.activeModelId, snapshot.installedModelIds)
        val restoredActive = modelManager.activeModel.value
        _uiState.update {
            it.copy(
                serverBaseUrl = snapshot.serverBaseUrl,
                llmProvider = snapshot.llmProvider,
                llmBaseUrl = snapshot.llmBaseUrl,
                llmApiKey = snapshot.llmApiKey,
                llmModel = snapshot.llmModel,
                asrProvider = snapshot.asrProvider,
                asrBaseUrl = snapshot.asrBaseUrl,
                asrApiKey = snapshot.asrApiKey,
                asrModel = snapshot.asrModel,
                asrLanguage = snapshot.asrLanguage,
                voiceMode = snapshot.resolvedVoiceMode(),
                bubbleDisplayMode = snapshot.resolvedBubbleDisplayMode(),
                showDirectionHint = snapshot.showDirectionHint,
                showGuideHints = snapshot.showGuideHints,
                showNearbyTags = snapshot.showNearbyTags,
                longPressHaptic = snapshot.longPressHaptic,
                onboardingDone = snapshot.onboardingDone,
                activeModel = restoredActive,
                installedModels = modelManager.installedModels.value,
                storeModels = modelManager.storeModels.value,
                visualState = it.visualState.copy(
                    name = restoredActive.name,
                    model = restoredActive
                ),
                bondLevel = snapshot.bondLevel,
                bondExp = snapshot.bondExp,
                bondExpNext = snapshot.bondExpNext,
                bondLevelTitle = getBondTitleForLevel(snapshot.bondLevel),
                authToken = snapshot.authToken,
                authUsername = snapshot.authUsername,
                balanceFen = snapshot.balanceFen,
                inviteCode = snapshot.inviteCode,
                checkinCheckedInToday = snapshot.checkinCheckedInToday,
                checkinAmountFen = snapshot.checkinAmountFen,
                checkinStreak = snapshot.checkinStreak
            )
        }
    }

    private fun persistCurrentSettings() {
        val state = _uiState.value
        preferences.save(
            PersonaSettingsSnapshot(
                serverBaseUrl = state.serverBaseUrl,
                llmProvider = state.llmProvider,
                llmBaseUrl = state.llmBaseUrl,
                llmApiKey = state.llmApiKey,
                llmModel = state.llmModel,
                asrProvider = state.asrProvider,
                asrBaseUrl = state.asrBaseUrl,
                asrApiKey = state.asrApiKey,
                asrModel = state.asrModel,
                asrLanguage = state.asrLanguage,
                voiceMode = state.voiceMode.name,
                bubbleDisplayMode = state.bubbleDisplayMode.name,
                showDirectionHint = state.showDirectionHint,
                showGuideHints = state.showGuideHints,
                showNearbyTags = state.showNearbyTags,
                longPressHaptic = state.longPressHaptic,
                onboardingDone = state.onboardingDone,
                activeModelId = state.activeModel?.id ?: modelManager.activeModel.value.id,
                installedModelIds = modelManager.installedModels.value.map { it.id },
                bondLevel = state.bondLevel,
                bondExp = state.bondExp,
                bondExpNext = state.bondExpNext,
                authToken = state.authToken,
                authUsername = state.authUsername,
                balanceFen = state.balanceFen,
                inviteCode = state.inviteCode,
                checkinCheckedInToday = state.checkinCheckedInToday,
                checkinAmountFen = state.checkinAmountFen,
                checkinStreak = state.checkinStreak
            )
        )
    }

    private fun observeServerReachability() {
        viewModelScope.launch {
            repository.isServerReachable.collect { reachable ->
                _uiState.update { it.copy(isServerReachable = reachable) }
            }
        }
    }

    private fun setupModelManager() {
        viewModelScope.launch {
            modelManager.activeModel.collect { active ->
                _uiState.update { current ->
                    current.copy(
                        activeModel = active,
                        arTrackingStatus = if (!current.spatialAnchor.isAnchored) {
                            ARTrackingStatus.PLANE_DETECTED
                        } else {
                            current.arTrackingStatus
                        },
                        visualState = current.visualState.copy(
                            name = active.name,
                            model = active
                        )
                    )
                }
            }
        }
        viewModelScope.launch {
            modelManager.installedModels.collect { installed ->
                _uiState.update { it.copy(installedModels = installed) }
            }
        }
        viewModelScope.launch {
            modelManager.storeModels.collect { store ->
                _uiState.update { it.copy(storeModels = store) }
            }
        }
        viewModelScope.launch {
            modelManager.downloadStates.collect { states ->
                _uiState.update { it.copy(downloadStates = states) }
            }
        }
    }

    private fun playPersonaVoice(audioBase64: String?, fallbackText: String, emotion: EmotionType = EmotionType.NEUTRAL) {
        val anchor = _uiState.value.spatialAnchor
        audioPlayer.updateSpatialAudio(anchor.screenX, anchor.scaleFactor)
        if (!audioBase64.isNullOrEmpty()) {
            // 服务端真人神经网络语音；音频损坏/播放失败时 AudioPlayer 自动用 fallbackText 回退端侧 TTS
            audioPlayer.playAudioBase64(audioBase64, emotion.name, fallbackText)
        } else {
            audioPlayer.speakTextFallback(fallbackText, emotion.name)
        }
    }

    private fun setupAudioPlayer() {
        // 服务端语音播放失败（网络返回损坏音频/解码失败）时，AudioPlayer 已自动回退端侧 TTS，这里只记录
        audioPlayer.onPlaybackError = { reason ->
            android.util.Log.w("PersonaViewModel", "服务端语音播放失败，已回退端侧 TTS: " + reason)
        }
        audioPlayer.onAmplitudeUpdate = { amplitude ->
            _uiState.update { current ->
                current.copy(
                    visualState = current.visualState.copy(lipSyncAmplitude = amplitude),
                    isSpeaking = amplitude > 0.05f
                )
            }
        }
        audioPlayer.onPlaybackFinished = {
            _uiState.update { current ->
                current.copy(
                    visualState = current.visualState.copy(lipSyncAmplitude = 0f),
                    isSpeaking = false
                )
            }
        }
    }

    private fun setupVoiceRecorder() {
        voiceRecorder.onVolumeUpdate = { volume ->
            _uiState.update { it.copy(micVolume = volume) }
        }

        voiceRecorder.onSpeechDetected = {
            voiceTurnEpoch++
            rawStreamingText = ""
            if (_uiState.value.isSpeaking) {
                audioPlayer.interrupt()
            }
            if (_uiState.value.isContinuousActive) {
                wsClient.sendSpeechStart()
            }
            _uiState.update {
                it.copy(
                    isUserSpeaking = true,
                    isLoading = false,
                    streamingText = null
                )
            }
        }

        voiceRecorder.onSilenceCompleted = {
            _uiState.update { it.copy(isUserSpeaking = false) }
            onContinuousSpeechFinished()
        }
    }

    private fun setupWebSocket() {
        wsClient.onBalanceFen = { fen ->
            _uiState.update { it.copy(balanceFen = fen) }
            persistCurrentSettings()
        }
        wsClient.onInterruptAck = {
            rawStreamingText = ""
            audioPlayer.interrupt()
            _uiState.update { it.copy(isLoading = false, streamingText = null) }
        }
        wsClient.onAsrEmpty = {
            _uiState.update { it.copy(isLoading = false, isUserSpeaking = false) }
        }
        wsClient.onAsrResult = { userSpeechText ->
            if (_uiState.value.isContinuousActive && pendingWsTurnEpoch == voiceTurnEpoch) {
                val userMsg = ChatMessage(
                    sender = MessageSender.USER,
                    text = userSpeechText
                )
                _uiState.update { current ->
                    current.copy(
                        messages = current.messages + userMsg,
                        isLoading = true,
                        streamingText = ""
                    )
                }
            }
        }
        wsClient.onThinkingStart = {
            if (_uiState.value.isContinuousActive && pendingWsTurnEpoch == voiceTurnEpoch) {
                rawStreamingText = ""
                _uiState.update { it.copy(isLoading = true, streamingText = "", errorMessage = null) }
            }
        }
        wsClient.onStreamChunk = { chunk ->
            if (_uiState.value.isContinuousActive && pendingWsTurnEpoch == voiceTurnEpoch) {
                rawStreamingText += chunk
                val sanitized = PersonaTextSanitizer.stripControlTags(rawStreamingText)
                _uiState.update { current ->
                    current.copy(streamingText = sanitized)
                }
            }
        }
        wsClient.onError = { err ->
            android.util.Log.w("PersonaViewModel", "连麦通道异常: $err")
            rawStreamingText = ""
            val wasContinuous = _uiState.value.isContinuousActive
            if (wasContinuous) {
                voiceTurnEpoch++
                voiceRecorder.stopListening()
            }
            _uiState.update { current ->
                current.copy(
                    isLoading = false,
                    streamingText = null,
                    isUserSpeaking = false,
                    isContinuousActive = false,
                    isRecording = false,
                    micVolume = 0f,
                    errorMessage = when {
                        err.contains("4401") || err.contains("401") -> {
                            if (lastAuthPromptKind == AuthErrorKind.LOGIN_REQUIRED) current.errorMessage
                            else { lastAuthPromptKind = AuthErrorKind.LOGIN_REQUIRED; loginPromptText }
                        }
                        err.contains("4402") || err.contains("402") -> {
                            if (lastAuthPromptKind == AuthErrorKind.INSUFFICIENT_BALANCE) current.errorMessage
                            else { lastAuthPromptKind = AuthErrorKind.INSUFFICIENT_BALANCE; balancePromptText }
                        }
                        wasContinuous || current.isLoading -> "连接中断了，请再试一次"
                        else -> current.errorMessage
                    }
                )
            }
        }
        wsClient.onDisconnected = { code, _ ->
            when (code) {
                4401 -> notifyLoginRequired()
                4402 -> notifyInsufficientBalance()
            }
            rawStreamingText = ""
            if (_uiState.value.isContinuousActive) {
                voiceTurnEpoch++
                voiceRecorder.stopListening()
                _uiState.update { current ->
                    current.copy(
                        isLoading = false,
                        streamingText = null,
                        isUserSpeaking = false,
                        isContinuousActive = false,
                        isRecording = false,
                        micVolume = 0f
                    )
                }
            }
        }
        wsClient.onResponseComplete = { respText, emotion, action, expr, audioBase64, affinity, mood ->
            if (!_uiState.value.isContinuousActive || pendingWsTurnEpoch != voiceTurnEpoch) {
                rawStreamingText = ""
                _uiState.update { it.copy(isLoading = false, streamingText = null) }
            } else {
                rawStreamingText = ""
                val cleanText = PersonaTextSanitizer.stripControlTags(respText, stripTrailingPartial = false)
                val actionStartNanos = System.nanoTime()
                _uiState.update { current ->
                    val personaMsg = ChatMessage(
                        sender = MessageSender.PERSONA,
                        text = cleanText,
                        emotion = emotion
                    )
                    val isShy = emotion == EmotionType.SHY || action == ActionType.BLUSH
                    current.copy(
                        isLoading = false,
                        streamingText = null,
                        errorMessage = null,
                        messages = current.messages + personaMsg,
                        visualState = current.visualState.copy(
                            emotion = emotion,
                            action = action,
                            actionStartedAtNanos = actionStartNanos,
                            expression = expr,
                            blushIntensity = if (isShy) 0.85f else 0f
                        ),
                        personaStatus = current.personaStatus?.copy(
                            affinity = affinity,
                            mood = mood
                        )
                    )
                }
                playPersonaVoice(audioBase64, cleanText, emotion)
                scheduleActionReset(action, actionStartNanos)
                addBondExp(3)
            }
        }
    }

    /** 动作对应的情绪（让 3D 体态/表情在动作期间同步，而不是只动肢体） */
    private fun emotionForAction(action: ActionType): EmotionType? = when (action) {
        ActionType.WAVE, ActionType.JUMP, ActionType.NOD -> EmotionType.JOY
        ActionType.SMUG -> EmotionType.CONFIDENT
        ActionType.BLUSH, ActionType.BOW -> EmotionType.SHY
        ActionType.POUT, ActionType.SHAKE_HEAD -> EmotionType.ANGRY
        ActionType.YAWN, ActionType.SLEEP -> EmotionType.SLEEPY
        else -> null
    }

    /**
     * 动作自然结束后的回落：把 action 复位到 IDLE，并恢复温和情绪与待机表情。
     * 以「动作开始时间戳」作为令牌，避免连续触发动作时旧协程把新动作清掉。
     */
    private fun scheduleActionReset(action: ActionType, startedAtNanos: Long) {
        val duration = ActionTiming.durationOf(action)
        if (duration <= 0f) return
        viewModelScope.launch {
            delay((duration * 1000f).toLong() + 120L)
            _uiState.update { current ->
                if (current.visualState.actionStartedAtNanos != startedAtNanos) {
                    current
                } else {
                    current.copy(
                        visualState = current.visualState.copy(
                            action = ActionType.IDLE,
                            actionStartedAtNanos = 0L,
                            emotion = EmotionType.NEUTRAL,
                            expression = "SMILE",
                            blushIntensity = 0f
                        )
                    )
                }
            }
        }
    }

    /**
     * 手动触发一次动作演出：设置页「3D 动作预览」与对话/触摸共用。
     * 既方便用户直接欣赏 3D 手办的全部动作，也作为真机动作回归验证入口。
     */
    fun previewAction(action: ActionType) {
        interactionEpoch++
        if (action == ActionType.SIT) {
            setSkeletonStance(SkeletonStance.SITTING)
            return
        }
        if (action == ActionType.IDLE) {
            // 待机复位：清空动作与触摸反应，平滑回到自然呼吸状态
            _uiState.update { current ->
                current.copy(
                    visualState = current.visualState.copy(
                        action = ActionType.IDLE,
                        actionStartedAtNanos = 0L,
                        blushIntensity = 0f,
                        emotion = EmotionType.NEUTRAL,
                        expression = "SMILE",
                        touchReaction = null,
                        touchReactionStartedAtNanos = 0L
                    )
                )
            }
            return
        }
        val startedAt = System.nanoTime()
        _uiState.update { current ->
            current.copy(
                visualState = current.visualState.copy(
                    action = action,
                    actionStartedAtNanos = startedAt,
                    blushIntensity = if (action == ActionType.BLUSH) 0.85f else 0f,
                    emotion = emotionForAction(action) ?: current.visualState.emotion,
                    expression = when (action) {
                        ActionType.WAVE, ActionType.NOD, ActionType.JUMP, ActionType.BOW -> "SMILE"
                        ActionType.BLUSH -> "BLUSH_FACE"
                        ActionType.SMUG -> "SMUG"
                        ActionType.POUT, ActionType.SHAKE_HEAD -> "POUT"
                        ActionType.YAWN, ActionType.SLEEP -> "SLEEPY"
                        ActionType.IDLE, ActionType.SIT -> current.visualState.expression
                    }
                )
            )
        }
        scheduleActionReset(action, startedAt)
    }

    /**
     * 华为 AR Engine 相机视图创建后注入 session；只采集它的锚点/追踪状态，
     * 不启动自研 UniversalSensorSurfaceTracker，避免两套相机/位姿源同时工作。
     */
    fun onHuaweiSessionReady(session: HuaweiAREngineSession) {
        huaweiSession = session
        huaweiCollectJob?.cancel()
        huaweiCollectJob = viewModelScope.launch {
            launch {
                session.spatialAnchor.collect { tracked ->
                    _uiState.update { current ->
                        current.copy(
                            spatialAnchor = tracked,
                            visualState = current.visualState.copy(
                                scale = tracked.scaleFactor,
                                cameraPitchDegrees = tracked.cameraPitchDegrees,
                                cameraRollDegrees = tracked.cameraRollDegrees
                            )
                        )
                    }
                    if (tracked.isAnchored) {
                        val pan = when {
                            tracked.isInView -> ((tracked.screenX - 0.5f) * 2f).coerceIn(-1f, 1f)
                            else -> (tracked.azimuthDeltaDegrees / 45f).coerceIn(-1f, 1f)
                        }
                        audioPlayer.updateSpatialAudio((pan + 1f) / 2f, tracked.scaleFactor)
                    }
                }
            }
            launch {
                session.trackingStatus.collect { status ->
                    _uiState.update { it.copy(arTrackingStatus = status) }
                }
            }
        }
    }

    fun onHuaweiSessionReleased() {
        huaweiCollectJob?.cancel()
        huaweiCollectJob = null
        huaweiSession = null
    }

    private fun setupSensors() {
        android.util.Log.i("HuaweiAREngine", "route huawei=$isHuaweiEngineAvailable")
        if (isHuaweiEngineAvailable) {
            _uiState.update { current ->
                current.copy(
                    arTrackingStatus = ARTrackingStatus.SEARCHING_PLANE,
                    spatialAnchor = current.spatialAnchor.copy(
                        trackerType = ARTrackerType.HUAWEI_AR_ENGINE,
                        planeTypeDescription = "华为 AR Engine 待放置"
                    )
                )
            }
            return
        }
        universalTracker.start()
        viewModelScope.launch {
            universalTracker.spatialAnchor.collect { tracked ->
                _uiState.update { current ->
                    val optical = calculateOpticalParams(
                        screenX = tracked.screenX,
                        screenY = tracked.screenY,
                        scaleFactor = tracked.scaleFactor,
                        bloomBleedFactor = tracked.bloomIntensity
                    )
                    val mergedAnchor = tracked.copy(
                        chromaticAberrationIntensity = optical.chromaticAberration,
                        chromaticAngleRad = optical.chromaticAngle,
                        depthOfFieldBlur = optical.depthOfFieldBlur,
                        isMacroProximity = optical.isMacroProximity
                    )
                    val effectiveEnvLight = (tracked.lightIntensity * tracked.lensVignetteFactor).coerceIn(0.18f, 1.35f)
                    val mergedVisual = current.visualState.copy(
                        scale = tracked.scaleFactor,
                        environmentalLighting = effectiveEnvLight,
                        isLowLight = tracked.isLowLight,
                        ambientColorTemp = tracked.ambientColorTemp,
                        ambientTintRed = (tracked.ambientTintRed * 0.7f + tracked.localSurfaceTintRed * 0.3f).coerceIn(0.75f, 1.30f),
                        ambientTintGreen = (tracked.ambientTintGreen * 0.7f + tracked.localSurfaceTintGreen * 0.3f).coerceIn(0.75f, 1.30f),
                        ambientTintBlue = (tracked.ambientTintBlue * 0.7f + tracked.localSurfaceTintBlue * 0.3f).coerceIn(0.75f, 1.30f),
                        sensorGrainIntensity = tracked.sensorGrainIntensity,
                        gazeShiftX = tracked.cameraGazeOffsetX,
                        gazeShiftY = tracked.cameraGazeOffsetY,
                        inertialSwayAngle = tracked.inertialSwayAngle,
                        chromaticAberrationIntensity = optical.chromaticAberration,
                        chromaticAngleRad = optical.chromaticAngle,
                        bloomIntensity = optical.bloomIntensity,
                        depthOfFieldBlur = optical.depthOfFieldBlur,
                        isMacroProximity = optical.isMacroProximity,
                        lightDirectionX = tracked.lightDirectionX,
                        lightDirectionY = tracked.lightDirectionY,
                        lightDirectionalStrength = tracked.lightDirectionalStrength,
                        cameraPitchDegrees = tracked.cameraPitchDegrees,
                        cameraRollDegrees = tracked.cameraRollDegrees,
                        lensVignetteFactor = tracked.lensVignetteFactor,
                        isCameraFocusing = tracked.isCameraFocusing,
                        skeletonStance = tracked.skeletonStance
                    )
                    if (current.spatialAnchor == mergedAnchor && current.visualState == mergedVisual) {
                        current
                    } else {
                        current.copy(
                            spatialAnchor = mergedAnchor,
                            visualState = mergedVisual
                        )
                    }
                }

                // 空间声场方位实时联动（随镜头平移/绕圈公转同步平移声相）
                if (tracked.isAnchored) {
                    val pan = if (tracked.isInView) {
                        ((tracked.screenX - 0.5f) * 2f).coerceIn(-1f, 1f)
                    } else {
                        (tracked.azimuthDeltaDegrees / 45f).coerceIn(-1f, 1f)
                    }
                    audioPlayer.updateSpatialAudio(
                        normalizedScreenX = (pan + 1f) / 2f,
                        scaleFactor = tracked.scaleFactor
                    )
                }
            }
        }
    }

    fun snapshotImuWorldBasis(outRight: FloatArray, outUp: FloatArray, outForward: FloatArray): Boolean {
        return universalTracker.snapshotImuWorldBasis(outRight, outUp, outForward)
    }

    fun onVisualAnchorObserved(
        obs: VisualAnchorObservation,
        basisRight: FloatArray,
        basisUp: FloatArray,
        basisForward: FloatArray
    ) {
        universalTracker.onVisualAnchorObserved(obs, basisRight, basisUp, basisForward)
    }

    fun onCameraIntrinsicsChanged(effectiveVerticalFovDeg: Float, viewportAspect: Float) {
        universalTracker.updateCameraIntrinsics(effectiveVerticalFovDeg, viewportAspect)
    }

    private fun loadInitialStatus() {
        if (!_uiState.value.isLoggedIn) return
        viewModelScope.launch {
            val currentActive = modelManager.activeModel.value
            // 确保服务端切换至本地持久化的当前伙伴
            repository.switchPersona(currentActive.id)
            val currentState = _uiState.value
            // 本机 LLM 配置只存本机，绝不在启动时下发服务端。
            if (currentState.asrProvider != "mock") {
                repository.updateAsrConfig(
                    currentState.asrProvider,
                    currentState.asrBaseUrl,
                    currentState.asrApiKey,
                    currentState.asrModel,
                    currentState.asrLanguage
                )
            }
            val result = repository.getStatus(
                personaId = currentActive.id,
                fallbackPartnerName = currentActive.name
            )
            result.onSuccess { status ->
                val greeting = getCircadianGreeting(currentActive.id, currentActive.name, currentActive.greetingText)
                _uiState.update { state ->
                    val nextMessages = if (state.messages.isEmpty()) {
                        listOf(
                            ChatMessage(
                                sender = MessageSender.PERSONA,
                                text = greeting
                            )
                        )
                    } else {
                        state.messages
                    }
                    state.copy(
                        personaStatus = status,
                        messages = nextMessages
                    )
                }
            }
        }
    }

    private fun getCircadianGreeting(personaId: String, partnerName: String, baseGreeting: String): String {
        val hour = java.util.Calendar.getInstance().get(java.util.Calendar.HOUR_OF_DAY)
        return when (personaId) {
            "luna" -> when (hour) {
                in 0..5 -> "哼，这个点还不睡？本魔女可不是因为担心你才亮着魔导灯陪你熬夜的哦。"
                in 6..9 -> "早安，愚蠢又准时的使魔。今天也要乖乖在本魔女身边报到才行。"
                in 11..13 -> "喂，都午休时间了还在发呆？赶紧去补充能量，别饿晕在本魔女桌上。"
                in 17..19 -> "夕阳不错吧？今天的烦心事就统统交给本魔女替你清零好了。"
                in 22..23 -> "夜深了哦，笨蛋使魔。勉强准你早点去休息，明天也要继续回应我。"
                else -> baseGreeting
            }
            "airi" -> when (hour) {
                in 0..5 -> "这么晚学长还在忙碌吗…累了的话一定要早点休息，艾莉会一直守着你的~"
                in 6..9 -> "学长早上好呀！迎着晨光和你开启新的一天，觉得心里满满的都是干劲呢~"
                in 11..13 -> "已经是中午啦，学长记得去吃一顿暖呼呼的午饭，好好犒劳一下自己哦！"
                in 17..19 -> "学长今天辛苦了，傍晚的时候就稍微放慢节奏，跟我聊聊天吧~"
                in 22..23 -> "夜深了呢，今天也辛苦学长啦，早点盖好被子做个甜美的梦吧~ 晚安。"
                else -> baseGreeting
            }
            "cyber_k" -> when (hour) {
                in 0..5 -> "深夜模式已激活，指挥官。人体生物钟提醒建议尽快进入休眠，本机继续待命护航。"
                in 6..9 -> "早安，指挥官。全息环境校准与今日日常模块初始化完毕，祝您今日行动高效。"
                in 11..13 -> "已进入正午能量补给窗口，建议指挥官暂时离线用膳，本机持续保持桌面警戒。"
                in 17..19 -> "日暮低功耗巡航开启。指挥官，今日任务已近尾声，可开启放松对话。"
                in 22..23 -> "夜间静音守护协议启动，请指挥官准备休息，明晨本机将第一时间唤醒。"
                else -> baseGreeting
            }
            else -> when (hour) {
                in 0..5 -> "这么晚还在现实世界忙碌呀？要注意休息哦，${partnerName}就在书桌前静静陪着你呢。"
                in 6..9 -> "早上好！新的一天充满元气，今天的阳光和空气感觉都很棒呢~"
                in 11..13 -> "已经到午休时间啦，记得按时吃顿美味的午饭补充体力哦！"
                in 17..19 -> "傍晚好呀，今天一整天辛苦了，和我聊聊今天遇到的趣事吧！"
                in 22..23 -> "夜深了呢，准备好睡个香甜的好觉了吗？晚安哦~"
                else -> baseGreeting
            }
        }
    }

    /**
     * 本机 LLM 直连（仅文字对话入口）：已配置用户自有 LLM 时直接调用用户填写的接口，全程不经过服务端；
     * 未配置或网络/解析/空回复失败均返回 null，由调用方回退现有服务端对话链路。
     * 失败只记一行不含 key 的原因（异常信息来自本机客户端自造，key 从不进入异常与日志）。
     */
    private suspend fun tryLocalChat(
        text: String,
        historyBeforeSend: List<ChatMessage>
    ): LocalChatReply? {
        val state = _uiState.value
        if (!LocalChatLogic.isLocallyConfigured(state.llmProvider, state.llmBaseUrl, state.llmApiKey, state.llmModel)) {
            return null
        }
        val model = state.activeModel ?: modelManager.activeModel.value
        val profile = LocalPersonaProfile(name = model.name, description = model.description, tags = model.tags)
        val history = historyBeforeSend.takeLast(LocalChatLogic.HISTORY_LIMIT).map { message ->
            LocalLlmMessage(
                role = if (message.sender == MessageSender.USER) "user" else "assistant",
                content = message.text
            )
        }
        val config = LocalLlmConfig(baseUrl = state.llmBaseUrl, apiKey = state.llmApiKey, model = state.llmModel)
        return localChatEngine.chat(profile, history, text, config).fold(
            onSuccess = { it },
            onFailure = { error ->
                android.util.Log.w(
                    "PersonaViewModel",
                    "本机大模型直连失败，回退服务端：${sanitizedLocalLlmFailureReason(error, state.llmApiKey)}"
                )
                null
            }
        )
    }

    /** 失败原因脱敏：即便异常信息意外含 key 也替换掉，并截断，避免整行日志带入凭据。 */
    private fun sanitizedLocalLlmFailureReason(error: Throwable, apiKey: String): String {
        val raw = error.message?.takeIf { it.isNotBlank() } ?: error.javaClass.simpleName
        val withoutKey = if (apiKey.isNotBlank()) raw.replace(apiKey, "***") else raw
        return withoutKey.take(160)
    }

    // --- 账号与余额（服务端计费闸门） ---

    private fun isLocallyConfiguredNow(): Boolean {
        val s = _uiState.value
        return LocalChatLogic.isLocallyConfigured(s.llmProvider, s.llmBaseUrl, s.llmApiKey, s.llmModel)
    }

    private fun notifyAuthPrompt(kind: AuthErrorKind, message: String) {
        if (lastAuthPromptKind == kind) return
        lastAuthPromptKind = kind
        _uiState.update { it.copy(errorMessage = message) }
    }

    private fun notifyLoginRequired() = notifyAuthPrompt(AuthErrorKind.LOGIN_REQUIRED, loginPromptText)

    private fun notifyInsufficientBalance(balanceFen: Long? = null) {
        if (balanceFen != null) {
            _uiState.update { it.copy(balanceFen = balanceFen) }
            persistCurrentSettings()
        }
        notifyAuthPrompt(AuthErrorKind.INSUFFICIENT_BALANCE, balancePromptText)
    }

    private fun resetAuthPrompt() {
        lastAuthPromptKind = null
    }

    private fun handleAuthError(error: AuthException) {
        when (error.kind) {
            AuthErrorKind.ACCOUNT_BANNED, AuthErrorKind.TOKEN_REVOKED -> handleSessionInvalidation(error)
            AuthErrorKind.LOGIN_REQUIRED, AuthErrorKind.INVALID_CREDENTIALS -> notifyLoginRequired()
            AuthErrorKind.INSUFFICIENT_BALANCE -> notifyInsufficientBalance(error.balanceFen)
            else -> _uiState.update { it.copy(errorMessage = error.message) }
        }
    }

    /** 封禁/令牌失效的统一收尾：提示 + 清本地 token 回未登录（账单/邀请/签到状态一并清）。返回 true 表示已处理。 */
    private fun handleSessionInvalidation(error: AuthException): Boolean {
        if (error.kind != AuthErrorKind.ACCOUNT_BANNED && error.kind != AuthErrorKind.TOKEN_REVOKED) return false
        clearAllSessionState(error.message)
        _uiState.update { it.copy(errorMessage = error.message) }
        return true
    }

    private fun clearAllSessionState(authMessage: String? = null) {
        ApiClient.authToken = ""
        payPollJob?.cancel()
        payPollJob = null
        _uiState.update { current ->
            current.copy(
                authToken = "",
                authUsername = "",
                balanceFen = 0L,
                authTodayCalls = 0L,
                authTodayCostFen = 0L,
                inviteCode = "",
                checkinCheckedInToday = false,
                checkinAmountFen = 0L,
                checkinStreak = 0,
                isCheckinLoading = false,
                isAuthLoading = false,
                authMessage = authMessage,
                authSuccessMessage = null,
                announcements = emptyList(),
                dismissedAnnouncementIds = emptySet(),
                isLedgerOpen = false,
                ledgerEntries = emptyList(),
                ledgerHasMore = false,
                isLedgerLoading = false,
                isLedgerLoadingMore = false,
                ledgerError = null,
                isPayDialogOpen = false,
                payPhase = PayPhase.IDLE,
                payOrderId = null,
                payOrderStatus = null,
                payUrlToOpen = null,
                payMessage = null
            )
        }
        persistCurrentSettings()
    }

    // 发送前闸门：已登录或已配置本机 LLM 时放行；两者皆无时提示登录、不发请求。
    private fun serverGateBlocked(): Boolean {
        if (_uiState.value.isLoggedIn) return false
        if (isLocallyConfiguredNow()) return false
        notifyLoginRequired()
        return true
    }

    fun register(username: String, password: String, inviteCode: String = "") =
        authWithCredentials(username, password, register = true, inviteCode = inviteCode)

    fun login(username: String, password: String) = authWithCredentials(username, password, register = false)

    private fun authWithCredentials(username: String, password: String, register: Boolean, inviteCode: String = "") {
        val name = username.trim()
        if (name.isEmpty() || password.isEmpty()) {
            _uiState.update { it.copy(authMessage = "请输入用户名和密码") }
            return
        }
        _uiState.update { it.copy(isAuthLoading = true, authMessage = null, authSuccessMessage = null) }
        viewModelScope.launch {
            val result = if (register) repository.register(name, password, inviteCode) else repository.login(name, password)
            result.fold(
                onSuccess = { resp ->
                    val token = resp.token.trim()
                    if (token.isEmpty()) {
                        _uiState.update { it.copy(isAuthLoading = false, authMessage = "登录响应缺少令牌，请稍后重试") }
                        return@fold
                    }
                    ApiClient.authToken = token
                    val account = resp.account
                    _uiState.update { current ->
                        val checkin = account?.checkin
                        current.copy(
                            isAuthLoading = false,
                            authToken = token,
                            authUsername = account?.username?.takeIf { it.isNotBlank() } ?: name,
                            balanceFen = account?.balanceFen ?: current.balanceFen,
                            inviteCode = account?.inviteCode?.takeIf { it.isNotBlank() } ?: current.inviteCode,
                            checkinCheckedInToday = checkin?.checkedInToday ?: current.checkinCheckedInToday,
                            checkinAmountFen = checkin?.amountFen ?: current.checkinAmountFen,
                            checkinStreak = checkin?.streak ?: current.checkinStreak,
                            authMessage = null
                        )
                    }
                    resetAuthPrompt()
                    persistCurrentSettings()
                    // 登录/注册响应的 account 可能不带邀请码与签到状态，紧接着用 /auth/me 补齐
                    refreshAuthMe()
                    // 对话状态、好感度与记忆按账号隔离，登录后重新加载该账号的数据。
                    loadInitialStatus()
                    loadMemories()
                },
                onFailure = { e ->
                    val authError = e as? AuthException
                    if (authError != null && handleSessionInvalidation(authError)) return@fold
                    _uiState.update { current ->
                        current.copy(
                            isAuthLoading = false,
                            authMessage = (e as? AuthException)?.message ?: "登录失败，请稍后重试"
                        )
                    }
                }
            )
        }
    }

    fun refreshAuthMe() {
        if (!_uiState.value.isLoggedIn) return
        viewModelScope.launch {
            repository.me().fold(
                onSuccess = { resp ->
                    val account = resp.account
                    val checkin = resp.checkin ?: account?.checkin
                    val inviteCode = account?.inviteCode?.takeIf { it.isNotBlank() } ?: resp.inviteCode
                    _uiState.update { current ->
                        current.copy(
                            authUsername = account?.username?.takeIf { it.isNotBlank() } ?: current.authUsername,
                            balanceFen = account?.balanceFen ?: current.balanceFen,
                            authTodayCalls = resp.usage?.todayCalls ?: current.authTodayCalls,
                            authTodayCostFen = resp.usage?.todayCostFen ?: current.authTodayCostFen,
                            inviteCode = inviteCode.takeIf { it.isNotBlank() } ?: current.inviteCode,
                            checkinCheckedInToday = checkin?.checkedInToday ?: current.checkinCheckedInToday,
                            checkinAmountFen = checkin?.amountFen ?: current.checkinAmountFen,
                            checkinStreak = checkin?.streak ?: current.checkinStreak,
                            membershipActive = resp.membership?.active ?: current.membershipActive,
                            membershipPlan = resp.membership?.plan ?: current.membershipPlan,
                            membershipExpiresAt = resp.membership?.expiresAt ?: current.membershipExpiresAt,
                            membershipDiscountPercent = resp.membership?.discountPercent ?: current.membershipDiscountPercent
                        )
                    }
                    persistCurrentSettings()
                    refreshAnnouncements()
                },
                onFailure = { e ->
                    val authError = e as? AuthException
                    if (authError != null && handleSessionInvalidation(authError)) {
                        // 封禁/失效已在 helper 内清会话并提示
                    } else if (authError != null && (authError.kind == AuthErrorKind.LOGIN_REQUIRED || authError.kind == AuthErrorKind.INVALID_CREDENTIALS)) {
                        clearAllSessionState()
                        notifyLoginRequired()
                    }
                }
            )
        }
    }

    /** 拉取当前生效的运营公告；失败静默（非关键路径）。 */
    fun refreshAnnouncements() {
        viewModelScope.launch {
            repository.announcements().fold(
                onSuccess = { resp ->
                    _uiState.update { it.copy(announcements = resp.announcements) }
                },
                onFailure = { /* 公告失败不打扰用户 */ }
            )
        }
    }

    /** 本次会话关闭公告（同一 id 不再弹出，重启后若服务端仍生效会再次展示）。 */
    fun dismissAnnouncement(id: String) {
        if (id.isBlank()) return
        _uiState.update { it.copy(dismissedAnnouncementIds = it.dismissedAnnouncementIds + id) }
    }

    fun redeem(code: String) {
        if (!_uiState.value.isLoggedIn) {
            notifyLoginRequired()
            return
        }
        val trimmed = code.trim()
        if (trimmed.isEmpty()) {
            _uiState.update { it.copy(authMessage = "请输入兑换码") }
            return
        }
        _uiState.update { it.copy(isAuthLoading = true, authMessage = null) }
        viewModelScope.launch {
            repository.redeem(trimmed).fold(
                onSuccess = { resp ->
                    val balance = resp.account?.balanceFen ?: resp.balanceFen
                    _uiState.update { current ->
                        current.copy(
                            isAuthLoading = false,
                            balanceFen = balance ?: current.balanceFen,
                            authUsername = resp.account?.username?.takeIf { it.isNotBlank() } ?: current.authUsername,
                            authMessage = "兑换成功，当前余额 " + formatBalanceFen(balance ?: current.balanceFen)
                        )
                    }
                    resetAuthPrompt()
                    persistCurrentSettings()
                },
                onFailure = { e ->
                    val authError = e as? AuthException
                    if (authError != null && handleSessionInvalidation(authError)) return@fold
                    _uiState.update { current ->
                        current.copy(
                            isAuthLoading = false,
                            authMessage = (e as? AuthException)?.message ?: "兑换失败，请稍后重试"
                        )
                    }
                }
            )
        }
    }

    /** 导出本人账号数据：成功把 JSON 复制到剪贴板并提示。 */
    fun exportAccountData() {
        if (!_uiState.value.isLoggedIn) {
            notifyLoginRequired()
            return
        }
        _uiState.update { it.copy(authMessage = null, authSuccessMessage = null) }
        viewModelScope.launch {
            repository.exportAccount().fold(
                onSuccess = { json ->
                    val text = json.toString()
                    val copied = runCatching {
                        val cm = getApplication<Application>().getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
                        cm?.setPrimaryClip(ClipData.newPlainText("persona_ar_account", text))
                        cm != null
                    }.getOrDefault(false)
                    _uiState.update { current ->
                        current.copy(
                            authSuccessMessage = if (copied) "账号数据（JSON）已复制到剪贴板，共 " + text.length + " 字符" else "数据已导出，但复制到剪贴板失败"
                        )
                    }
                },
                onFailure = { e ->
                    val authError = e as? AuthException
                    if (authError != null && handleSessionInvalidation(authError)) return@fold
                    _uiState.update { current -> current.copy(authMessage = authError?.message ?: "导出失败，请稍后重试") }
                }
            )
        }
    }

    /** 注销账号：密码确认；仍有余额或会员时需 confirmForfeit=true 明确确认放弃剩余权益。 */
    fun deleteAccount(password: String, confirmForfeit: Boolean = false) {
        if (!_uiState.value.isLoggedIn) {
            notifyLoginRequired()
            return
        }
        val pw = password.trim()
        if (pw.isEmpty()) {
            _uiState.update { it.copy(authMessage = "请输入密码确认注销") }
            return
        }
        _uiState.update { it.copy(authMessage = null, authSuccessMessage = null) }
        viewModelScope.launch {
            repository.deleteAccount(pw, confirmForfeit).fold(
                onSuccess = {
                    clearAllSessionState()
                    _uiState.update { current -> current.copy(authSuccessMessage = "账号已注销，感谢使用") }
                },
                onFailure = { e ->
                    val authError = e as? AuthException
                    if (authError != null && handleSessionInvalidation(authError)) return@fold
                    _uiState.update { current -> current.copy(authMessage = authError?.message ?: "注销失败，请稍后重试") }
                }
            )
        }
    }

    /** 退出登录：先通知服务端吊销令牌（尽力而为），再清本地会话。 */
    fun logout() {
        viewModelScope.launch {
            repository.logoutOnServer()
            resetAuthPrompt()
            clearAllSessionState()
            // 清除上一账号在界面上的对话内容/好感与回忆，避免换号登录时短暂泄露。
            _uiState.update {
                it.copy(
                    messages = emptyList(),
                    personaStatus = null,
                    memories = emptyList(),
                    isMemoryNotebookOpen = false
                )
            }
        }
    }

    /** 今日签到：成功刷新余额并提示奖励；409 已签到视为正常状态并同步连签天数。 */
    fun checkIn() {
        if (!_uiState.value.isLoggedIn) {
            notifyLoginRequired()
            return
        }
        if (_uiState.value.isCheckinLoading) return
        _uiState.update { it.copy(isCheckinLoading = true, authMessage = null, authSuccessMessage = null) }
        viewModelScope.launch {
            repository.checkin().fold(
                onSuccess = { resp ->
                    _uiState.update { current ->
                        current.copy(
                            isCheckinLoading = false,
                            balanceFen = resp.balanceFen ?: current.balanceFen,
                            checkinCheckedInToday = true,
                            checkinAmountFen = resp.amountFen,
                            checkinStreak = resp.streak,
                            authSuccessMessage = BillingLedgerPolicy.checkinSuccessText(resp.amountFen, resp.streak)
                        )
                    }
                    resetAuthPrompt()
                    persistCurrentSettings()
                },
                onFailure = { e ->
                    val authError = e as? AuthException
                    when {
                        authError != null && handleSessionInvalidation(authError) -> Unit
                        authError?.kind == AuthErrorKind.ALREADY_CHECKED_IN -> {
                            val streak = authError.streak ?: _uiState.value.checkinStreak
                            _uiState.update { current ->
                                current.copy(
                                    isCheckinLoading = false,
                                    checkinCheckedInToday = true,
                                    checkinStreak = streak,
                                    checkinAmountFen = authError.amountFen ?: current.checkinAmountFen,
                                    balanceFen = authError.balanceFen ?: current.balanceFen,
                                    authSuccessMessage = authError.amountFen?.let {
                                        BillingLedgerPolicy.checkinSuccessText(it, streak)
                                    } ?: BillingLedgerPolicy.alreadyCheckedInText(streak)
                                )
                            }
                            persistCurrentSettings()
                            refreshAuthMe()
                        }
                        else -> _uiState.update { current ->
                            current.copy(
                                isCheckinLoading = false,
                                authMessage = authError?.message ?: "签到失败，请稍后重试"
                            )
                        }
                    }
                }
            )
        }
    }

    /** 刷新会员状态与套餐（打开设置/购买后调用）；失败静默，不打扰用户。 */
    fun refreshMembership() {
        if (!_uiState.value.isLoggedIn) return
        viewModelScope.launch {
            repository.membership().fold(
                onSuccess = { resp ->
                    val m = resp.membership
                    _uiState.update { current ->
                        current.copy(
                            membershipActive = m?.active ?: current.membershipActive,
                            membershipPlan = m?.plan ?: current.membershipPlan,
                            membershipExpiresAt = m?.expiresAt ?: current.membershipExpiresAt,
                            membershipDiscountPercent = m?.discountPercent ?: current.membershipDiscountPercent,
                            membershipPlans = resp.plans.ifEmpty { current.membershipPlans }
                        )
                    }
                },
                onFailure = { /* 会员信息非关键路径，失败保持旧值 */ }
            )
        }
    }

    /** 余额购买/续费会员：成功刷新余额与会员状态；余额不足提示充值；旧 token 失效按统一逻辑退出。 */
    fun purchaseMembership(planId: String) {
        if (!_uiState.value.isLoggedIn) {
            notifyLoginRequired()
            return
        }
        if (_uiState.value.isMembershipLoading) return
        val id = planId.trim()
        if (id.isEmpty()) {
            _uiState.update { it.copy(authMessage = "会员套餐无效，请稍后重试") }
            return
        }
        _uiState.update { it.copy(isMembershipLoading = true, authMessage = null, authSuccessMessage = null) }
        viewModelScope.launch {
            repository.purchaseMembership(id).fold(
                onSuccess = { resp ->
                    val m = resp.membership
                    _uiState.update { current ->
                        current.copy(
                            isMembershipLoading = false,
                            balanceFen = resp.balanceFen ?: current.balanceFen,
                            membershipActive = m?.active ?: true,
                            membershipPlan = m?.plan ?: current.membershipPlan,
                            membershipExpiresAt = m?.expiresAt ?: current.membershipExpiresAt,
                            membershipDiscountPercent = m?.discountPercent ?: current.membershipDiscountPercent,
                            authSuccessMessage = "会员已开通" + (m?.expiresAt?.take(10)?.let { "，有效期至 $it" } ?: "")
                        )
                    }
                    resetAuthPrompt()
                    persistCurrentSettings()
                    refreshMembership()
                },
                onFailure = { e ->
                    val authError = e as? AuthException
                    when {
                        authError != null && handleSessionInvalidation(authError) -> Unit
                        authError?.kind == AuthErrorKind.INSUFFICIENT_BALANCE -> _uiState.update { current ->
                            current.copy(
                                isMembershipLoading = false,
                                authMessage = "余额不足，请先充值后再开通会员"
                            )
                        }
                        else -> _uiState.update { current ->
                            current.copy(
                                isMembershipLoading = false,
                                authMessage = authError?.message ?: "会员开通失败，请稍后重试"
                            )
                        }
                    }
                }
            )
        }
    }

    /** 修改密码：成功后旧 token 失效，立即用响应新 token 无缝续期。 */
    fun changePassword(oldPassword: String, newPassword: String) {
        if (!_uiState.value.isLoggedIn) {
            notifyLoginRequired()
            return
        }
        if (oldPassword.isEmpty() || newPassword.isEmpty()) {
            _uiState.update { it.copy(authMessage = "请填写旧密码和新密码") }
            return
        }
        _uiState.update { it.copy(isAuthLoading = true, authMessage = null, authSuccessMessage = null) }
        viewModelScope.launch {
            repository.changePassword(oldPassword, newPassword).fold(
                onSuccess = { resp ->
                    val token = resp.token.trim()
                    if (token.isEmpty()) {
                        // 服务端已改密但未返回新 token：旧 token 已失效，只能回登录页
                        clearAllSessionState("密码已修改，请重新登录")
                        return@fold
                    }
                    ApiClient.authToken = token
                    val account = resp.account
                    _uiState.update { current ->
                        val checkin = account?.checkin
                        current.copy(
                            isAuthLoading = false,
                            authToken = token,
                            authUsername = account?.username?.takeIf { it.isNotBlank() } ?: current.authUsername,
                            balanceFen = account?.balanceFen ?: current.balanceFen,
                            inviteCode = account?.inviteCode?.takeIf { it.isNotBlank() } ?: current.inviteCode,
                            checkinCheckedInToday = checkin?.checkedInToday ?: current.checkinCheckedInToday,
                            checkinAmountFen = checkin?.amountFen ?: current.checkinAmountFen,
                            checkinStreak = checkin?.streak ?: current.checkinStreak,
                            authSuccessMessage = "密码修改成功，已保持登录",
                            passwordChangeSuccessCount = current.passwordChangeSuccessCount + 1
                        )
                    }
                    resetAuthPrompt()
                    persistCurrentSettings()
                    refreshAuthMe()
                },
                onFailure = { e ->
                    val authError = e as? AuthException
                    if (authError != null && handleSessionInvalidation(authError)) return@fold
                    _uiState.update { current ->
                        current.copy(
                            isAuthLoading = false,
                            authMessage = authError?.message ?: "修改密码失败，请稍后重试"
                        )
                    }
                }
            )
        }
    }

    // --- 账单（余额流水，仅本人） ---

    fun openBilling() {
        if (!_uiState.value.isLoggedIn) {
            notifyLoginRequired()
            return
        }
        _uiState.update { it.copy(isLedgerOpen = true) }
        loadLedgerPage(before = null, replace = true)
    }

    fun closeBilling() {
        _uiState.update { it.copy(isLedgerOpen = false) }
    }

    fun refreshLedger() {
        if (!_uiState.value.isLoggedIn) return
        loadLedgerPage(before = null, replace = true)
    }

    fun loadMoreLedger() {
        val state = _uiState.value
        if (!state.ledgerHasMore || state.isLedgerLoading || state.isLedgerLoadingMore) return
        loadLedgerPage(before = BillingLedgerPolicy.nextBefore(state.ledgerEntries), replace = false)
    }

    private fun loadLedgerPage(before: String?, replace: Boolean) {
        if (!_uiState.value.isLoggedIn) return
        _uiState.update { it.copy(isLedgerLoading = replace, isLedgerLoadingMore = !replace, ledgerError = null) }
        viewModelScope.launch {
            repository.ledger(before = before).fold(
                onSuccess = { resp ->
                    _uiState.update { current ->
                        val base = if (replace) emptyList() else current.ledgerEntries
                        current.copy(
                            ledgerEntries = BillingLedgerPolicy.mergePage(base, resp.entries),
                            ledgerHasMore = resp.hasMore,
                            isLedgerLoading = false,
                            isLedgerLoadingMore = false,
                            ledgerError = null
                        )
                    }
                },
                onFailure = { e ->
                    val authError = e as? AuthException
                    if (authError != null && handleSessionInvalidation(authError)) return@fold
                    _uiState.update { current ->
                        current.copy(
                            isLedgerLoading = false,
                            isLedgerLoadingMore = false,
                            ledgerError = authError?.message ?: "账单加载失败，请稍后重试"
                        )
                    }
                }
            )
        }
    }

    // --- 充值（支付渠道与订单轮询） ---

    fun openPayDialog() {
        val state = _uiState.value
        if (!state.isLoggedIn) {
            notifyLoginRequired()
            _uiState.update { it.copy(isPayDialogOpen = true, payPhase = PayPhase.SELECTING, payMessage = PayErrorMapper.LOGIN_REQUIRED_MESSAGE) }
            return
        }
        _uiState.update { it.copy(isPayDialogOpen = true, payUrlToOpen = null) }
        // 等待态重开不重置订单；终态/选择态重开重新拉渠道（金额与已选渠道尽量保留）。
        if (state.payPhase != PayPhase.WAITING) loadPayProviders()
    }

    fun closePayDialog() {
        // 关闭对话框不取消等待态轮询：用户可能只是切到外部支付页，重开/回前台仍可续查。
        _uiState.update { it.copy(isPayDialogOpen = false, payUrlToOpen = null) }
    }

    fun selectPayAmount(amountFen: Long) {
        if (_uiState.value.payPhase == PayPhase.WAITING || _uiState.value.payPhase == PayPhase.CREATING) return
        _uiState.update { it.copy(paySelectedAmountFen = amountFen, payMessage = null) }
    }

    fun selectPayProvider(providerId: String) {
        if (_uiState.value.payPhase == PayPhase.WAITING || _uiState.value.payPhase == PayPhase.CREATING) return
        _uiState.update { it.copy(paySelectedProviderId = providerId, payMessage = null) }
    }

    fun consumePayUrl() {
        _uiState.update { it.copy(payUrlToOpen = null) }
    }

    private fun loadPayProviders() {
        _uiState.update { it.copy(payPhase = PayPhase.LOADING, payMessage = null) }
        viewModelScope.launch {
            repository.payProviders().fold(
                onSuccess = { resp ->
                    val minFen = resp.minFen.takeIf { it > 0 } ?: com.persona.ar.data.model.PayAmountDefaults.MIN_FEN
                    val maxFen = resp.maxFen.takeIf { it >= minFen } ?: com.persona.ar.data.model.PayAmountDefaults.MAX_FEN
                    val presets = PayAmountValidator.sanitizedPresets(resp.presets, minFen, maxFen)
                    val visible = PayProviderPolicy.visibleProviders(resp.providers, BuildConfig.DEBUG)
                    _uiState.update { current ->
                        current.copy(
                            payPhase = PayPhase.SELECTING,
                            payProviders = visible,
                            payPresetsFen = presets,
                            payMinFen = minFen,
                            payMaxFen = maxFen,
                            paySelectedAmountFen = if (current.paySelectedAmountFen in presets) current.paySelectedAmountFen else presets.firstOrNull() ?: minFen,
                            paySelectedProviderId = if (visible.any { it.id == current.paySelectedProviderId }) current.paySelectedProviderId else visible.firstOrNull()?.id ?: "",
                            payMessage = if (visible.isEmpty()) PayErrorMapper.PROVIDER_UNAVAILABLE_MESSAGE else null
                        )
                    }
                },
                onFailure = { e ->
                    _uiState.update { current ->
                        current.copy(
                            payPhase = PayPhase.SELECTING,
                            payProviders = emptyList(),
                            payMessage = (e as? PayException)?.message ?: "支付渠道加载失败，请稍后重试"
                        )
                    }
                }
            )
        }
    }

    fun createPayOrder() {
        val state = _uiState.value
        if (!state.isLoggedIn) {
            notifyLoginRequired()
            _uiState.update { it.copy(payMessage = PayErrorMapper.LOGIN_REQUIRED_MESSAGE) }
            return
        }
        val providerId = state.paySelectedProviderId.trim()
        if (providerId.isEmpty() || state.payProviders.none { it.id == providerId }) {
            _uiState.update { it.copy(payMessage = PayErrorMapper.PROVIDER_UNAVAILABLE_MESSAGE) }
            return
        }
        PayAmountValidator.validate(state.paySelectedAmountFen, state.payMinFen, state.payMaxFen)?.let { errorText ->
            _uiState.update { it.copy(payMessage = errorText) }
            return
        }
        _uiState.update { it.copy(payPhase = PayPhase.CREATING, payMessage = null, payUrlToOpen = null) }
        viewModelScope.launch {
            val result = repository.createPayOrder(providerId, state.paySelectedAmountFen)
            val created = result.getOrNull()
            if (created == null) {
                val failure = result.exceptionOrNull() as? PayException
                _uiState.update { current -> current.copy(payPhase = PayPhase.SELECTING, payMessage = failure?.message ?: "下单失败，请稍后重试") }
                return@launch
            }
            val orderId = created.orderId.trim()
            if (orderId.isEmpty()) {
                _uiState.update { it.copy(payPhase = PayPhase.SELECTING, payMessage = "下单响应缺少订单号，请稍后重试") }
                return@launch
            }
            val status = PayOrderStatus.fromWire(created.status)
            val shouldOpenPayUrl = status != PayOrderStatus.PAID && status != PayOrderStatus.CLOSED && status != PayOrderStatus.FAILED
            _uiState.update { current ->
                current.copy(
                    payOrderId = orderId,
                    payOrderStatus = status,
                    // 已终态（如 mock 立即 paid）不再外跳支付页。
                    payUrlToOpen = if (shouldOpenPayUrl) created.payUrl?.trim()?.takeIf { it.isNotEmpty() } else null
                )
            }
            when (status) {
                PayOrderStatus.PAID -> finishPayPaid(null)
                PayOrderStatus.CLOSED, PayOrderStatus.FAILED -> finishPayFailed("订单已关闭或支付失败，请重新下单")
                else -> {
                    _uiState.update { it.copy(payPhase = PayPhase.WAITING) }
                    startPayPolling(orderId)
                }
            }
        }
    }

    fun retryPay() {
        payPollJob?.cancel()
        payPollJob = null
        _uiState.update { current ->
            current.copy(
                payPhase = PayPhase.SELECTING,
                payOrderId = null,
                payOrderStatus = null,
                payUrlToOpen = null,
                payMessage = null
            )
        }
        loadPayProviders()
    }

    /** 页面回前台：等待态立即查一次订单（用户可能已支付返回），同时刷新 /auth/me；非等待态行为同原 refreshAuthMe。 */
    fun onPayResume() {
        val state = _uiState.value
        if (!state.isPayWaiting) {
            refreshAuthMe()
            return
        }
        val orderId = state.payOrderId?.trim().orEmpty()
        if (orderId.isEmpty()) {
            refreshAuthMe()
            return
        }
        viewModelScope.launch {
            val terminal = pollPayOrderOnce(orderId)
            if (terminal) {
                payPollJob?.cancel()
                payPollJob = null
            } else {
                refreshAuthMe()
            }
        }
    }

    private fun startPayPolling(orderId: String) {
        payPollJob?.cancel()
        payPollJob = viewModelScope.launch {
            val startedAtMs = System.currentTimeMillis()
            while (isActive) {
                delay(PayPollPolicy.INTERVAL_MS)
                // 订单已切换/已终态时停止本轮轮询。 
                if (_uiState.value.payOrderId != orderId || _uiState.value.payPhase != PayPhase.WAITING) break
                val elapsedMs = System.currentTimeMillis() - startedAtMs
                if (PayPollPolicy.isTimedOut(elapsedMs)) {
                    finishPayTimeout()
                    break
                }
                val terminal = pollPayOrderOnce(orderId)
                if (terminal) break
                if (PayPollPolicy.isTimedOut(System.currentTimeMillis() - startedAtMs)) {
                    finishPayTimeout()
                    break
                }
            }
        }
    }

    /** 查一次订单并处理终态；请求失败不中断（返回 false 继续轮询到超时）。返回 true 表示已终态。 */
    private suspend fun pollPayOrderOnce(orderId: String): Boolean {
        val result = repository.payOrder(orderId)
        val order = result.getOrNull() ?: return false
        val status = PayOrderStatus.fromWire(order.status)
        _uiState.update { it.copy(payOrderStatus = status) }
        return when (status) {
            PayOrderStatus.PAID -> { finishPayPaid(order.balanceFen); true }
            PayOrderStatus.CLOSED -> { finishPayFailed("订单已关闭，请重新下单"); true }
            PayOrderStatus.FAILED -> { finishPayFailed("支付失败，请重新下单"); true }
            else -> false
        }
    }

    private fun finishPayTimeout() {
        _uiState.update { current ->
            current.copy(
                payPhase = PayPhase.FAILED,
                payUrlToOpen = null,
                payMessage = "支付等待超时，请确认是否已完成支付；如已支付余额会自动刷新，也可重新下单"
            )
        }
    }

    private fun finishPayFailed(message: String) {
        _uiState.update { current -> current.copy(payPhase = PayPhase.FAILED, payUrlToOpen = null, payMessage = message) }
    }

    /** 已支付：调 /auth/me 刷新余额（失败时回退订单里的 balance_fen），再提示成功余额。 */
    private suspend fun finishPayPaid(orderBalanceFen: Long?) {
        var refreshedBalance: Long? = null
        val meResult = repository.me()
        val meResp = meResult.getOrNull()
        if (meResp != null) {
            val account = meResp.account
            refreshedBalance = account?.balanceFen
            _uiState.update { current ->
                current.copy(
                    authUsername = account?.username?.takeIf { it.isNotBlank() } ?: current.authUsername,
                    authTodayCalls = meResp.usage?.todayCalls ?: current.authTodayCalls,
                    authTodayCostFen = meResp.usage?.todayCostFen ?: current.authTodayCostFen
                )
            }
        }
        val finalBalance = refreshedBalance ?: orderBalanceFen ?: _uiState.value.balanceFen
        _uiState.update { current ->
            current.copy(
                payPhase = PayPhase.SUCCEEDED,
                payOrderStatus = PayOrderStatus.PAID,
                balanceFen = finalBalance,
                payUrlToOpen = null,
                payMessage = "充值成功，余额 " + formatBalanceFen(finalBalance)
            )
        }
        resetAuthPrompt()
        persistCurrentSettings()
    }


    fun sendMessage(text: String) {
        if (text.isBlank()) return
        if (serverGateBlocked()) return
        val personaId = activePersonaId()

        val userMessage = ChatMessage(
            sender = MessageSender.USER,
            text = text
        )

        val historyBeforeSend = _uiState.value.messages
        _uiState.update {
            it.copy(
                messages = it.messages + userMessage,
                isLoading = true,
                errorMessage = null
            )
        }

        viewModelScope.launch {
            // 本机直连优先：已配置用户自有 LLM 时直接用其接口回复，全程不请求服务端；失败回退服务端。
            val localReply = tryLocalChat(text, historyBeforeSend)
            if (localReply != null) {
                val actionStartNanos = System.nanoTime()
                val personaMessage = ChatMessage(
                    sender = MessageSender.PERSONA,
                    text = localReply.text,
                    emotion = localReply.emotion
                )
                _uiState.update { current ->
                    current.copy(
                        isLoading = false,
                        messages = current.messages + personaMessage,
                        visualState = current.visualState.copy(
                            emotion = localReply.emotion,
                            action = localReply.action,
                            actionStartedAtNanos = actionStartNanos,
                            expression = localReply.expression
                        ),
                        personaStatus = current.personaStatus?.let { status ->
                            status.copy(affinity = status.affinity + 2)
                        }
                    )
                }
                audioPlayer.speakTextFallback(localReply.text, localReply.emotion.name)
                scheduleActionReset(localReply.action, actionStartNanos)
                addBondExp(2)
                return@launch
            }
            val p = activePersonaParams()
            val result = repository.sendChat(
                text,
                personaId = personaId,
                voice = p.voice,
                gender = p.gender,
                personaName = p.name,
                personaDesc = p.desc
            )
            _uiState.update { it.copy(isLoading = false) }

            result.onSuccess { resp ->
                val actionStartNanos = System.nanoTime()
                val personaMessage = ChatMessage(
                    sender = MessageSender.PERSONA,
                    text = resp.text,
                    emotion = resp.emotion
                )

                _uiState.update { current ->
                    current.copy(
                        messages = current.messages + personaMessage,
                        visualState = current.visualState.copy(
                            emotion = resp.emotion,
                            action = resp.action,
                            actionStartedAtNanos = actionStartNanos,
                            expression = resp.expression
                        ),
                        personaStatus = current.personaStatus?.copy(
                            affinity = resp.currentAffinity,
                            mood = resp.mood
                        )
                    )
                }
                playPersonaVoice(resp.audioBase64, resp.text, resp.emotion)
                scheduleActionReset(resp.action, actionStartNanos)
                addBondExp(3)
            }.onFailure { e ->
                _uiState.update { it.copy(isLoading = false) }
                if (e is AuthException) handleAuthError(e)
            }
        }
    }

    /**
     * 实景多模态视野交互 (Vision AI)
     * 将物理摄像头采集的当前画面帧传输至视觉大脑，让二次元伴侣看懂指挥官面前的现实世界并给出治愈反馈。
     */
    fun onVisionInteract(cameraBitmap: Bitmap?, prompt: String = "") {
        val partnerName = _uiState.value.activeModel?.name ?: "星野"
        if (cameraBitmap == null || cameraBitmap.isRecycled) {
            sendMessage(prompt.ifBlank { "${partnerName}，看看我们眼前的现实世界~" })
            return
        }
        if (serverGateBlocked()) {
            cameraBitmap.recycle()
            return
        }

        viewModelScope.launch {
            val personaId = activePersonaId()
            _uiState.update { it.copy(isLoading = true) }
            val displayPrompt = prompt.ifBlank { "✦ 视野交互：看看眼前 ✦" }
            val userMessage = ChatMessage(
                sender = MessageSender.USER,
                text = displayPrompt,
                timestamp = System.currentTimeMillis()
            )
            _uiState.update { it.copy(messages = it.messages + userMessage) }

            val base64 = withContext(Dispatchers.IO) {
                var scaled: Bitmap? = null
                try {
                    val maxDim = maxOf(cameraBitmap.width, cameraBitmap.height)
                    val scale = if (maxDim > 720) 720f / maxDim else 1.0f
                    val targetW = (cameraBitmap.width * scale).toInt().coerceAtLeast(1)
                    val targetH = (cameraBitmap.height * scale).toInt().coerceAtLeast(1)
                    val targetBmp = if (scale < 1.0f) {
                        Bitmap.createScaledBitmap(cameraBitmap, targetW, targetH, true).also { scaled = it }
                    } else {
                        cameraBitmap
                    }
                    val stream = ByteArrayOutputStream()
                    targetBmp.compress(Bitmap.CompressFormat.JPEG, 80, stream)
                    val bytes = stream.toByteArray()
                    Base64.encodeToString(bytes, Base64.NO_WRAP)
                } finally {
                    scaled?.takeIf { it !== cameraBitmap && !it.isRecycled }?.recycle()
                    cameraBitmap.takeIf { !it.isRecycled }?.recycle()
                }
            }

            val p = activePersonaParams()
            val result = repository.sendVisionInteract(
                base64,
                prompt,
                partnerName = partnerName,
                personaId = personaId,
                voice = p.voice,
                gender = p.gender,
                personaName = p.name,
                personaDesc = p.desc
            )
            result.onSuccess { resp ->
                val personaMessage = ChatMessage(
                    sender = MessageSender.PERSONA,
                    text = resp.text,
                    emotion = resp.emotion,
                    timestamp = System.currentTimeMillis()
                )

                val actionStartNanos = System.nanoTime()
                _uiState.update { current ->
                    val pose = when (resp.emotion) {
                        EmotionType.SHY -> "SHY"
                        EmotionType.ANGRY -> "POUT"
                        EmotionType.SLEEPY -> "SLEEPY"
                        EmotionType.CONFIDENT -> "SMUG"
                        else -> when (resp.action) {
                            ActionType.BLUSH -> "SHY"
                            ActionType.POUT -> "POUT"
                            ActionType.SLEEP, ActionType.YAWN -> "SLEEPY"
                            ActionType.SMUG -> "SMUG"
                            else -> "DEFAULT"
                        }
                    }
                    current.copy(
                        messages = current.messages + personaMessage,
                        isLoading = false,
                        visualState = current.visualState.copy(
                            emotion = resp.emotion,
                            action = resp.action,
                            actionStartedAtNanos = actionStartNanos,
                            expression = resp.expression,
                            blushIntensity = if (resp.emotion == EmotionType.SHY || resp.action == ActionType.BLUSH) 0.85f else 0f
                        ),
                        personaStatus = current.personaStatus?.copy(
                            affinity = resp.currentAffinity,
                            mood = resp.mood
                        )
                    )
                }
                playPersonaVoice(resp.audioBase64, resp.text, resp.emotion)
                scheduleActionReset(resp.action, actionStartNanos)
                addBondExp(4)
            }.onFailure { e ->
                _uiState.update { it.copy(isLoading = false) }
                if (e is AuthException) handleAuthError(e)
            }
        }
    }

    fun onTouchPart(part: TouchPart, touchX: Float = 0.5f, touchY: Float = 0.45f) {
        val (expGain, fxText) = when (part) {
            TouchPart.HEAD -> Pair(3, "+3 羁绊 摸摸头 ❤️")
            TouchPart.CHEEK -> Pair(2, "+2 羁绊 戳戳脸 ✨")
            TouchPart.HAND -> Pair(4, "+4 羁绊 牵小手 🤝")
            TouchPart.BODY -> Pair(5, "+5 羁绊 拥抱 💕")
        }

        // 触感微震动联动
        triggerHapticFeedback(part)

        // 1. 端侧即时 3D 骨骼动作与 VRM 表情反馈 (Zero GMS 毫秒级零延迟触发)
        val touchReactionStartNanos = System.nanoTime()
        val myEpoch = ++interactionEpoch
        val touchBlush = when (part) {
            TouchPart.HEAD -> 0.72f
            TouchPart.CHEEK -> 0f
            TouchPart.HAND -> 0.35f
            TouchPart.BODY -> 0.85f
        }
        val touchAction = when (part) {
            TouchPart.HEAD -> ActionType.NOD
            TouchPart.CHEEK -> ActionType.POUT
            TouchPart.HAND -> ActionType.WAVE
            TouchPart.BODY -> ActionType.BLUSH
        }
        val touchEmotion = when (part) {
            TouchPart.HEAD -> EmotionType.JOY
            TouchPart.CHEEK -> EmotionType.ANGRY
            TouchPart.HAND -> EmotionType.SHY
            TouchPart.BODY -> EmotionType.SHY
        }
        val touchExpr = when (part) {
            TouchPart.HEAD -> "JOY"
            TouchPart.CHEEK -> "POUT"
            TouchPart.HAND -> "WINK"
            TouchPart.BODY -> "BLUSH_FACE"
        }

        _uiState.update { current ->
            current.copy(
                visualState = current.visualState.copy(
                    blushIntensity = touchBlush,
                    action = touchAction,
                    emotion = touchEmotion,
                    expression = touchExpr,
                    actionStartedAtNanos = touchReactionStartNanos,
                    touchReaction = part,
                    touchReactionStartedAtNanos = touchReactionStartNanos
                )
            )
        }

        // 触摸反应动作与表情 2.6 秒后自动同步复位（以开始时间戳为令牌，避免连点误清）
        viewModelScope.launch {
            delay(2700L)
            _uiState.update { current ->
                if (current.visualState.touchReactionStartedAtNanos != touchReactionStartNanos) current
                else current.copy(
                    visualState = current.visualState.copy(
                        touchReaction = null,
                        touchReactionStartedAtNanos = 0L,
                        emotion = EmotionType.NEUTRAL,
                        action = if (current.visualState.action == touchAction) ActionType.IDLE else current.visualState.action,
                        actionStartedAtNanos = if (current.visualState.action == touchAction) 0L else current.visualState.actionStartedAtNanos,
                        blushIntensity = if (current.visualState.blushIntensity == touchBlush) 0f else current.visualState.blushIntensity
                    )
                )
            }
        }

        // 触发即时浮空动画粒子
        val fxItem = FloatingTouchFxItem(
            text = fxText,
            x = touchX,
            y = touchY
        )
        _uiState.update { current ->
            current.copy(floatingTouchFx = current.floatingTouchFx + fxItem)
        }
        viewModelScope.launch {
            delay(1200L)
            _uiState.update { current ->
                current.copy(floatingTouchFx = current.floatingTouchFx.filter { it.id != fxItem.id })
            }
        }

        viewModelScope.launch {
            val p = activePersonaParams()
            val result = repository.sendTouch(
                part,
                personaId = activePersonaId(),
                voice = p.voice,
                gender = p.gender,
                personaName = p.name,
                personaDesc = p.desc
            )
            result.onSuccess { resp ->
                val personaMessage = ChatMessage(
                    sender = MessageSender.PERSONA,
                    text = resp.text,
                    emotion = resp.emotion
                )

                // 若端侧 2.6s 专属触摸动作仍在播放，保留本地专属触摸动作与开始时刻不被异步回复打断/跳帧，
                // 仅同步气泡文本、语音、好感度与非冲突表情状态。
                val actionStartNanos = System.nanoTime()
                val staleInteraction = interactionEpoch != myEpoch
                var keepTouchPoseActive = false
                _uiState.update { current ->
                    val stillInThisTouch = !staleInteraction &&
                        current.visualState.touchReactionStartedAtNanos == touchReactionStartNanos
                    keepTouchPoseActive = stillInThisTouch
                    when {
                        staleInteraction -> current.copy(
                            messages = current.messages + personaMessage,
                            personaStatus = current.personaStatus?.copy(affinity = resp.currentAffinity)
                        )
                        stillInThisTouch -> current.copy(
                            messages = current.messages + personaMessage,
                            visualState = current.visualState.copy(
                                emotion = resp.emotion
                            ),
                            personaStatus = current.personaStatus?.copy(
                                affinity = resp.currentAffinity
                            )
                        )
                        else -> current.copy(
                            messages = current.messages + personaMessage,
                            visualState = current.visualState.copy(
                                emotion = resp.emotion,
                                action = resp.action,
                                actionStartedAtNanos = actionStartNanos,
                                expression = resp.expression
                            ),
                            personaStatus = current.personaStatus?.copy(
                                affinity = resp.currentAffinity
                            )
                        )
                    }
                }
                playPersonaVoice(resp.audioBase64, resp.text, resp.emotion)
                if (!staleInteraction && !keepTouchPoseActive) {
                    scheduleActionReset(resp.action, actionStartNanos)
                }
                addBondExp(expGain)
            }
        }
    }

    private fun triggerHapticFeedback(part: TouchPart) {
        try {
            if (vibrator?.hasVibrator() == true) {
                if (android.os.Build.VERSION.SDK_INT >= android.os.Build.VERSION_CODES.O) {
                    val effect = when (part) {
                        // 摸头：顺毛轻抚柔波微振
                        TouchPart.HEAD -> android.os.VibrationEffect.createWaveform(
                            longArrayOf(0, 18, 45, 14),
                            intArrayOf(0, 110, 0, 75),
                            -1
                        )
                        // 戳脸：如果冻般弹性双弹跳微颤
                        TouchPart.CHEEK -> android.os.VibrationEffect.createWaveform(
                            longArrayOf(0, 15, 30, 22),
                            intArrayOf(0, 180, 0, 130),
                            -1
                        )
                        // 牵手：指尖持续温热微颤
                        TouchPart.HAND -> android.os.VibrationEffect.createWaveform(
                            longArrayOf(0, 24, 38, 24),
                            intArrayOf(0, 130, 0, 130),
                            -1
                        )
                        // 拥抱：双拍心跳律动 (Lub-dub 心跳感)
                        TouchPart.BODY -> android.os.VibrationEffect.createWaveform(
                            longArrayOf(0, 32, 70, 48),
                            intArrayOf(0, 210, 0, 190),
                            -1
                        )
                    }
                    vibrator.vibrate(effect)
                } else {
                    @Suppress("DEPRECATION")
                    vibrator.vibrate(25L)
                }
            }
        } catch (_: Throwable) {}
    }

    /**
     * 手动触发星野慵懒打瞌睡休眠姿态 (Sleepy Nap Mode)
     */
    fun triggerSleepyNap() {
        _uiState.update { current ->
            current.copy(
                visualState = current.visualState.copy(
                    emotion = EmotionType.SLEEPY,
                    action = ActionType.SLEEP,
                    actionStartedAtNanos = System.nanoTime()
                )
            )
        }
    }

    // --- 动态模型与商城系统 ---

    private var figureLoadingWatchdog: Job? = null

    /** 新外观安装完成：收起「正在准备外观」提示。 */
    fun onFigureReady() {
        figureLoadingWatchdog?.cancel()
        _uiState.update { it.copy(isFigureLoading = false) }
    }

    /** 切换人格后立即提示，并在 20s 看门狗到点时兜底收起（避免异常路径一直转圈）。 */
    private fun markFigureLoading() {
        figureLoadingWatchdog?.cancel()
        // 未锚定时 3D 视图不会挂载、也就不存在「正在加载」；挂了提示只会一直转圈，等看门狗兜底。
        if (!_uiState.value.spatialAnchor.isAnchored) {
            _uiState.update { it.copy(isFigureLoading = false) }
            return
        }
        _uiState.update { it.copy(isFigureLoading = true) }
        figureLoadingWatchdog = viewModelScope.launch {
            delay(20_000)
            _uiState.update { it.copy(isFigureLoading = false) }
        }
    }

    fun switchPersonaModel(modelId: String) {
        if (modelManager.switchModel(modelId)) {
            markFigureLoading()
            interactionEpoch++
            voiceTurnEpoch++
            rawStreamingText = ""
            val newModel = modelManager.activeModel.value
            val greeting = getCircadianGreeting(newModel.id, newModel.name, newModel.greetingText)
            audioPlayer.interrupt()
            val wasContinuous = _uiState.value.isContinuousActive
            _uiState.update { current ->
                current.copy(
                    activeModel = newModel,
                    isLoading = false,
                    streamingText = null,
                    visualState = current.visualState.copy(
                        name = newModel.name,
                        model = newModel,
                        emotion = EmotionType.NEUTRAL,
                        action = ActionType.IDLE,
                        actionStartedAtNanos = 0L,
                        expression = "SMILE",
                        blushIntensity = 0f,
                        touchReaction = null,
                        touchReactionStartedAtNanos = 0L
                    ),
                    messages = listOf(
                        ChatMessage(
                            sender = MessageSender.PERSONA,
                            text = greeting
                        )
                    )
                )
            }
            if (wasContinuous) {
                wsClient.disconnect()
                val p = activePersonaParams()
                wsClient.connect(
                    _uiState.value.serverBaseUrl,
                    personaId = modelId,
                    voice = p.voice,
                    gender = p.gender,
                    personaName = p.name,
                    personaDesc = p.desc
                )
            }
            persistCurrentSettings()
            viewModelScope.launch {
                repository.switchPersona(modelId)
                repository.getStatus(personaId = modelId, fallbackPartnerName = newModel.name)
                    .onSuccess { status ->
                        _uiState.update { it.copy(personaStatus = status) }
                    }
                loadMemories()
            }
        }
    }

    fun installModelFromStore(modelId: String) {
        val manifest = modelManager.storeModels.value.find { it.id == modelId }
        if (manifest?.remoteUrl != null) {
            if (modelManager.isDownloaded(modelId)) {
                persistCurrentSettings()
                switchPersonaModel(modelId)
                return
            }
            viewModelScope.launch {
                val ok = modelManager.downloadModel(modelId)
                if (ok) {
                    persistCurrentSettings()
                    switchPersonaModel(modelId)
                } else {
                    _uiState.update { it.copy(errorMessage = "模型下载失败，请检查网络后重试") }
                }
            }
            return
        }
        if (modelManager.installModelFromStore(modelId)) {
            persistCurrentSettings()
            switchPersonaModel(modelId)
        }
    }

    fun removeDownloadedModel(modelId: String) {
        if (modelManager.removeDownloadedModel(modelId)) {
            persistCurrentSettings()
        }
    }

    fun setStoreOpen(isOpen: Boolean) {
        _uiState.update { it.copy(isStoreOpen = isOpen) }
    }

    fun setPreviewModel(model: PersonaModelManifest?) {
        _uiState.update { it.copy(previewModel = model) }
    }

    // --- 对讲模式控制 ---

    private fun hasRecordAudioPermission(): Boolean {
        return ContextCompat.checkSelfPermission(
            getApplication(),
            Manifest.permission.RECORD_AUDIO
        ) == PackageManager.PERMISSION_GRANTED
    }

    fun toggleContinuousListening() {
        val nextActive = !_uiState.value.isContinuousActive
        if (nextActive && !hasRecordAudioPermission()) {
            _uiState.update {
                it.copy(errorMessage = "需要麦克风权限才能开启全双工连麦，请授权后重试")
            }
            return
        }
        if (nextActive && serverGateBlocked()) return
        voiceTurnEpoch++
        rawStreamingText = ""
        if (nextActive) {
            _uiState.update {
                it.copy(
                    isContinuousActive = true,
                    isRecording = true,
                    errorMessage = null
                )
            }
            val p = activePersonaParams()
            wsClient.connect(
                _uiState.value.serverBaseUrl,
                personaId = activePersonaId(),
                voice = p.voice,
                gender = p.gender,
                personaName = p.name,
                personaDesc = p.desc
            )
            voiceRecorder.startListening(isContinuousMode = true)
        } else {
            audioPlayer.interrupt()
            wsClient.disconnect()
            voiceRecorder.stopListening()
            _uiState.update {
                it.copy(
                    isContinuousActive = false,
                    isRecording = false,
                    isUserSpeaking = false,
                    isLoading = false,
                    streamingText = null,
                    micVolume = 0f
                )
            }
        }
    }

    private fun onContinuousSpeechFinished() {
        val wavBytes = voiceRecorder.getAndResetRecordedWav()
        if (!_uiState.value.isContinuousActive) return
        if (wavBytes != null && wavBytes.size > 44 + 3200) {
            val audioBase64 = android.util.Base64.encodeToString(wavBytes, android.util.Base64.NO_WRAP)
            pendingWsTurnEpoch = voiceTurnEpoch
            wsClient.sendAudioMessage(audioBase64, "wav", personaId = activePersonaId())
        }
    }

    fun startHoldRecording() {
        if (_uiState.value.voiceMode != VoiceMode.HOLD_TO_TALK) return
        if (!hasRecordAudioPermission()) {
            _uiState.update {
                it.copy(errorMessage = "需要麦克风权限才能按住对讲，请授权后重试")
            }
            return
        }
        if (_uiState.value.isSpeaking) {
            audioPlayer.interrupt()
        }
        _uiState.update { it.copy(isRecording = true, errorMessage = null) }
        voiceRecorder.startListening(isContinuousMode = false)
    }

    fun stopHoldRecording() {
        if (_uiState.value.voiceMode != VoiceMode.HOLD_TO_TALK) return
        if (!_uiState.value.isRecording) return
        voiceRecorder.stopListening()
        val wavBytes = voiceRecorder.getAndResetRecordedWav()
        // 至少约 300ms 有效录音（44B WAV 头 + 9600B 16kHz 16-bit PCM）
        if (wavBytes == null || wavBytes.size <= 44 + 9600) {
            _uiState.update {
                it.copy(
                    isRecording = false,
                    micVolume = 0f,
                    isLoading = false,
                    errorMessage = "按住说话时间太短啦，请再多说一点哦~"
                )
            }
            return
        }

        _uiState.update { it.copy(isRecording = false, micVolume = 0f, isLoading = true, errorMessage = null) }
        viewModelScope.launch {
            val result = repository.transcribeAudio(wavBytes)
            result.onSuccess { text ->
                if (text.isBlank()) {
                    _uiState.update {
                        it.copy(
                            isLoading = false,
                            errorMessage = "未识别到清晰语音，请靠近麦克风重试"
                        )
                    }
                } else {
                    sendMessage(text)
                }
            }.onFailure { err ->
                android.util.Log.w("PersonaViewModel", "语音识别失败", err)
                if (err is AuthException) {
                    _uiState.update { it.copy(isLoading = false) }
                    handleAuthError(err)
                } else {
                    _uiState.update {
                        it.copy(
                            isLoading = false,
                            errorMessage = "语音识别暂时不可用，请稍后重试"
                        )
                    }
                }
            }
        }
    }

    fun setVoiceMode(mode: VoiceMode) {
        voiceTurnEpoch++
        rawStreamingText = ""
        audioPlayer.interrupt()
        wsClient.disconnect()
        voiceRecorder.stopListening()
        _uiState.update {
            it.copy(
                voiceMode = mode,
                isContinuousActive = false,
                isRecording = false,
                isUserSpeaking = false,
                isLoading = false,
                streamingText = null,
                micVolume = 0f
            )
        }
        persistCurrentSettings()
    }

    fun setBubbleDisplayMode(mode: BubbleDisplayMode) {
        _uiState.update { it.copy(bubbleDisplayMode = mode) }
        persistCurrentSettings()
    }

    /** 出画方位提示开关：关闭后屏幕中央不再绘制方向箭头与信息胶囊。 */
    fun setShowDirectionHint(enabled: Boolean) {
        _uiState.update { it.copy(showDirectionHint = enabled) }
        persistCurrentSettings()
    }

    /** 顶部 AR 状态引导胶囊开关（扫描/召唤/追踪丢失等提示）。 */
    fun setShowGuideHints(enabled: Boolean) {
        _uiState.update { it.copy(showGuideHints = enabled) }
        persistCurrentSettings()
    }

    /** 长按模型进入拖动时的触感反馈开关。 */
    fun setLongPressHaptic(enabled: Boolean) { _uiState.update { it.copy(longPressHaptic = enabled) }; persistCurrentSettings() }

    /** 首次使用引导：点「知道啦」后持久化完成标记，之后不再出现。 */
    fun dismissOnboarding() {
        if (_uiState.value.onboardingDone) return
        _uiState.update { it.copy(onboardingDone = true) }
        persistCurrentSettings()
    }

    /** 附近替身名牌开关。 */
    fun setShowNearbyTags(enabled: Boolean) {
        _uiState.update { it.copy(showNearbyTags = enabled) }
        persistCurrentSettings()
    }

    private var lastMacroProximityNotifyTimestamp = 0L

    private data class OpticalCalculations(
        val chromaticAberration: Float,
        val chromaticAngle: Float,
        val bloomIntensity: Float,
        val depthOfFieldBlur: Float,
        val isMacroProximity: Boolean
    )

    private fun calculateOpticalParams(
        screenX: Float,
        screenY: Float,
        scaleFactor: Float,
        bloomBleedFactor: Float
    ): OpticalCalculations {
        val dx = (screenX - 0.5f) * 2f
        val dy = (screenY - 0.5f) * 2f
        val radialDist = kotlin.math.sqrt(dx * dx + dy * dy).coerceIn(0f, 1.414f)
        val chromaticAngle = kotlin.math.atan2(dy, dx)
        val chromaticAberration = (radialDist * 0.72f).coerceIn(0f, 1f)
        val isMacro = scaleFactor >= 1.50f
        val dofBlur = (kotlin.math.abs(scaleFactor - 1.0f) * 0.38f).coerceIn(0f, 0.65f)

        return OpticalCalculations(
            chromaticAberration = chromaticAberration,
            chromaticAngle = chromaticAngle,
            bloomIntensity = bloomBleedFactor,
            depthOfFieldBlur = dofBlur,
            isMacroProximity = isMacro
        )
    }

    fun onTapPlaceAnchor(screenX: Float, screenY: Float) {
        if (isHuaweiEngineAvailable) {
            audioPlayer.updateSpatialAudio(screenX, 1.0f)
            huaweiSession?.requestPlacement(screenX, screenY)
            _uiState.update { it.copy(arTrackingStatus = ARTrackingStatus.SEARCHING_PLANE) }
            return
        }
        audioPlayer.updateSpatialAudio(screenX, 1.0f)
        universalTracker.anchorToDesktop(screenX, screenY)
        universalTracker.updateCameraFocus(true, System.currentTimeMillis())
        val anchored = universalTracker.spatialAnchor.value
        _uiState.update { current ->
            current.copy(
                arTrackingStatus = ARTrackingStatus.ANCHORED,
                spatialAnchor = anchored,
                resetFeaturesSignal = System.nanoTime()
            )
        }
    }

    fun onTransformAnchor(scaleMultiplier: Float, rotationYawDelta: Float) {
        if (isHuaweiEngineAvailable) {
            huaweiSession?.updateScale(scaleMultiplier)
            huaweiSession?.updateRotation(rotationYawDelta)
            val anchor = huaweiSession?.spatialAnchor?.value ?: _uiState.value.spatialAnchor
            audioPlayer.updateSpatialAudio(anchor.screenX, anchor.scaleFactor)
            _uiState.update { it.copy(spatialAnchor = anchor) }
            return
        }
        val wasMacro = universalTracker.spatialAnchor.value.isMacroProximity
        universalTracker.updateScale(scaleMultiplier)
        universalTracker.updateRotation(rotationYawDelta)
        val anchor = universalTracker.spatialAnchor.value
        audioPlayer.updateSpatialAudio(anchor.screenX, anchor.scaleFactor)

        val nowMacro = anchor.scaleFactor >= 1.50f
        if (!wasMacro && nowMacro) {
            val now = System.currentTimeMillis()
            if (now - lastMacroProximityNotifyTimestamp > 20_000L) {
                lastMacroProximityNotifyTimestamp = now
                val careMessage = ChatMessage(
                    sender = MessageSender.PERSONA,
                    text = "指挥官突然靠得好近呀... 稍微有点心跳加速呢 (⁄ ⁄•⁄ω⁄•⁄ ⁄) 💕",
                    emotion = EmotionType.SHY,
                    timestamp = now
                )
                _uiState.update { state ->
                    state.copy(
                        messages = state.messages + careMessage,
                        visualState = state.visualState.copy(
                            emotion = EmotionType.SHY,
                            expression = "BLUSH_FACE"
                        )
                    )
                }
            }
        }
    }

    fun onResetAnchor() {
        if (isHuaweiEngineAvailable) {
            huaweiSession?.resetAnchor()
            audioPlayer.updateSpatialAudio(0.5f, 1.0f)
            _uiState.update { it.copy(arTrackingStatus = ARTrackingStatus.PLANE_DETECTED) }
            return
        }
        universalTracker.resetAnchor()
        audioPlayer.updateSpatialAudio(0.5f, 1.0f)
        _uiState.update { current ->
            current.copy(
                arTrackingStatus = ARTrackingStatus.PLANE_DETECTED,
                resetFeaturesSignal = 0L
            )
        }
    }

    /** 设置 3D 骨骼体态（站立 ↔ 桌沿垂腿坐姿） */
    fun setSkeletonStance(stance: SkeletonStance) {
        if (isHuaweiEngineAvailable) {
            huaweiSession?.updateSkeletonStance(stance)
            val startedAt = System.nanoTime()
            _uiState.update { current ->
                current.copy(
                    spatialAnchor = current.spatialAnchor.copy(skeletonStance = stance),
                    visualState = current.visualState.copy(
                        skeletonStance = stance,
                        action = if (stance == SkeletonStance.SITTING) ActionType.SIT else current.visualState.action,
                        actionStartedAtNanos = startedAt
                    )
                )
            }
            return
        }
        universalTracker.updateSkeletonStance(stance)
        val startedAt = System.nanoTime()
        _uiState.update { current ->
            val nextAction = when {
                stance == SkeletonStance.SITTING -> ActionType.SIT
                current.visualState.action == ActionType.SIT -> ActionType.IDLE
                else -> current.visualState.action
            }
            val nextStarted = if (nextAction != current.visualState.action || nextAction == ActionType.SIT) {
                startedAt
            } else {
                current.visualState.actionStartedAtNanos
            }
            current.copy(
                spatialAnchor = current.spatialAnchor.copy(skeletonStance = stance),
                visualState = current.visualState.copy(
                    skeletonStance = stance,
                    action = nextAction,
                    actionStartedAtNanos = nextStarted
                )
            )
        }
    }

    /**
     * 切换骨骼姿态 (站立 STANDING / 坐姿 SITTING)
     */
    fun onToggleSkeletonStance() {
        val nextStance = if (_uiState.value.spatialAnchor.skeletonStance == SkeletonStance.STANDING) {
            SkeletonStance.SITTING
        } else {
            SkeletonStance.STANDING
        }
        setSkeletonStance(nextStance)
    }

    /**
     * 开始拖拽 3D 模型重定位（射线-桌面水平面求交，零回弹零乱跑）
     */
    fun onDragStart(screenX: Float, screenY: Float) {
        if (isHuaweiEngineAvailable) {
            huaweiSession?.beginDrag(screenX, screenY)
            return
        }
        universalTracker.beginDrag(screenX, screenY)
        universalTracker.updateCameraFocus(false)
    }

    /**
     * 拖拽移动 3D 模型（严格落在手指所在物理桌面水平面射线交点）
     */
    fun onDragTo(screenX: Float, screenY: Float) {
        if (isHuaweiEngineAvailable) {
            huaweiSession?.dragTo(screenX, screenY)
            return
        }
        val updated = universalTracker.dragTo(screenX, screenY)
        audioPlayer.updateSpatialAudio(updated.screenX, updated.scaleFactor)
    }

    /**
     * 结束拖拽：稳停在用户松手位置，刷新该处特征点并对焦测光
     */
    fun onDragEnd() {
        if (isHuaweiEngineAvailable) {
            huaweiSession?.endDrag()
            return
        }
        val ended = universalTracker.endDrag()
        universalTracker.updateCameraFocus(true, System.currentTimeMillis())
        audioPlayer.updateSpatialAudio(ended.screenX, ended.scaleFactor)
        _uiState.update { current ->
            current.copy(
                spatialAnchor = ended,
                resetFeaturesSignal = System.nanoTime()
            )
        }
    }

    fun onCameraFocusStateChanged(isFocusing: Boolean) {
        universalTracker.updateCameraFocus(isFocusing)
    }

    private var lastLightNotifyTimestamp = 0L

    /**
     * 现实环境全光谱光学特征实时注入（6 方向环境光色、局部桌面底色、锁定世界主光与相机参数）
     */
    fun onOpticalProfileChanged(profile: EnvironmentalOpticalProfile) {
        val prevLowLight = universalTracker.spatialAnchor.value.isLowLight
        universalTracker.updateOpticalMetadata(profile)

        // 现实光照突变时触发伴侣温柔关怀 (防抖 30 秒，且屏蔽启动前 5 秒相机测光初始化抖动)
        val now = System.currentTimeMillis()
        if (!prevLowLight && profile.isLowLight && now - createdAtMillis > 5_000L && now - lastLightNotifyTimestamp > 30_000L) {
            lastLightNotifyTimestamp = now
            val partnerName = _uiState.value.activeModel?.name ?: "星野"
            val careMessage = ChatMessage(
                sender = MessageSender.PERSONA,
                text = "唔... 周围光线变暗了呢，在暗处看屏幕要当心眼睛哦，${partnerName}会一直陪着你的~",
                emotion = EmotionType.SHY,
                timestamp = now
            )
            _uiState.update { state ->
                state.copy(
                    messages = state.messages + careMessage,
                    visualState = state.visualState.copy(
                        emotion = EmotionType.SHY,
                        expression = "SMILE"
                    )
                )
            }
        }
    }

    /**
     * 现实环境光照突变辅助钩子（真实光学与低光提醒已统一由 onOpticalProfileChanged 触发，避免重复消息）
     */
    fun onEnvironmentalLightChanged(luminance: Float, isLowLight: Boolean) {
        // 仅保留接口兼容；低光状态统一由 onOpticalProfileChanged 原子注入并触发一次提醒
    }

    fun applySettings(
        serverUrl: String,
        llmProvider: String,
        llmBaseUrl: String,
        llmApiKey: String,
        llmModel: String,
        asrProvider: String,
        asrBaseUrl: String,
        asrApiKey: String,
        asrModel: String,
        asrLanguage: String = "zh"
    ) {
        val normalizedUrl = PersonaSettingsCodec.normalizeServerUrl(serverUrl)
        val serverChanged = normalizedUrl != _uiState.value.serverBaseUrl
        ApiClient.baseUrl = normalizedUrl
        _uiState.update {
            it.copy(
                serverBaseUrl = normalizedUrl,
                llmProvider = llmProvider,
                llmBaseUrl = llmBaseUrl.trim(),
                llmApiKey = llmApiKey,
                llmModel = llmModel.trim(),
                asrProvider = asrProvider,
                asrBaseUrl = asrBaseUrl.trim(),
                asrApiKey = asrApiKey,
                asrModel = asrModel.trim(),
                asrLanguage = asrLanguage
            )
        }
        persistCurrentSettings()
        if (serverChanged && _uiState.value.isContinuousActive) {
            wsClient.disconnect()
            val p = activePersonaParams()
            wsClient.connect(
                normalizedUrl,
                personaId = activePersonaId(),
                voice = p.voice,
                gender = p.gender,
                personaName = p.name,
                personaDesc = p.desc
            )
        }
        viewModelScope.launch {
            // 本机 LLM 配置只存本机 SharedPreferences（上文 persistCurrentSettings 已落盘），绝不下发服务端。
            repository.updateAsrConfig(asrProvider, asrBaseUrl.trim(), asrApiKey, asrModel.trim(), asrLanguage)
            if (serverChanged) refreshAuthMe()
            if (serverChanged) {
                val active = modelManager.activeModel.value
                repository.switchPersona(active.id)
                repository.getStatus(personaId = active.id, fallbackPartnerName = active.name)
                    .onSuccess { status -> _uiState.update { it.copy(personaStatus = status) } }
                loadMemories()
            }
        }
    }

    fun setSettingsOpen(isOpen: Boolean) {
        _uiState.update {
            it.copy(
                isSettingsOpen = isOpen,
                serverProbeStatus = if (!isOpen) null else it.serverProbeStatus
            )
        }
        if (isOpen && _uiState.value.isLoggedIn) refreshMembership()
    }

    fun dismissError() {
        resetAuthPrompt()
        _uiState.update { it.copy(errorMessage = null) }
    }

    fun updateServerUrl(newUrl: String) {
        val normalized = PersonaSettingsCodec.normalizeServerUrl(newUrl)
        val changed = normalized != _uiState.value.serverBaseUrl
        ApiClient.baseUrl = normalized
        _uiState.update { it.copy(serverBaseUrl = normalized) }
        persistCurrentSettings()
        if (changed) {
            if (_uiState.value.isContinuousActive) {
                wsClient.disconnect()
                val p = activePersonaParams()
                wsClient.connect(
                    normalized,
                    personaId = activePersonaId(),
                    voice = p.voice,
                    gender = p.gender,
                    personaName = p.name,
                    personaDesc = p.desc
                )
            }
            loadInitialStatus()
            loadMemories()
        }
    }

    fun testServerConnection(
        candidateUrl: String,
        llmProvider: String,
        llmBaseUrl: String,
        llmApiKey: String,
        llmModel: String
    ) {
        val normalized = PersonaSettingsCodec.normalizeServerUrl(candidateUrl)
        _uiState.update {
            it.copy(
                isServerProbing = true,
                serverProbeOk = null,
                serverProbeStatus = "正在探测 $normalized ..."
            )
        }
        viewModelScope.launch {
            // 服务端只探活情感中枢本身；LLM 改为本机直连最小探测，key 绝不发给服务端。
            val report = repository.probeServerAndEngines(targetUrl = normalized)
            val localStatus = if (
                LocalChatLogic.isLocallyConfigured(llmProvider, llmBaseUrl, llmApiKey, llmModel)
            ) {
                val config = LocalLlmConfig(baseUrl = llmBaseUrl, apiKey = llmApiKey, model = llmModel)
                localChatEngine.testConnection(config).fold(
                    onSuccess = { "本机大模型直连可用（仅本机直连，未上传服务端）" },
                    onFailure = { error ->
                        "本机大模型直连失败：${sanitizedLocalLlmFailureReason(error, llmApiKey)}（未上传服务端）"
                    }
                )
            } else {
                "系统内置模式（未配置本机大模型）"
            }
            _uiState.update {
                it.copy(
                    isServerProbing = false,
                    serverProbeOk = report.isOnline,
                    serverProbeStatus = "服务端：${report.summary}；$localStatus"
                )
            }
        }
    }

    fun updateLlmConfig(provider: String, baseUrl: String, apiKey: String, model: String) {
        _uiState.update {
            it.copy(
                llmProvider = provider,
                llmBaseUrl = baseUrl,
                llmApiKey = apiKey,
                llmModel = model
            )
        }
        // 本机 LLM 配置只更新本机 SharedPreferences，不再同步到服务端。
        resetAuthPrompt()
        persistCurrentSettings()
    }

    fun updateAsrConfig(provider: String, baseUrl: String, apiKey: String, model: String, language: String = "zh") {
        _uiState.update {
            it.copy(
                asrProvider = provider,
                asrBaseUrl = baseUrl,
                asrApiKey = apiKey,
                asrModel = model,
                asrLanguage = language
            )
        }
        persistCurrentSettings()
        viewModelScope.launch {
            repository.updateAsrConfig(provider, baseUrl, apiKey, model, language)
        }
    }

    // --- 专属情感回忆手账管理 ---

    fun setMemoryNotebookOpen(isOpen: Boolean) {
        _uiState.update { it.copy(isMemoryNotebookOpen = isOpen) }
        if (isOpen) {
            loadMemories()
        }
    }

    fun loadMemories() {
        if (!_uiState.value.isLoggedIn) {
            _uiState.update { it.copy(isMemoryLoading = false) }
            return
        }
        val activePersonaId = modelManager.activeModel.value.id
        viewModelScope.launch {
            _uiState.update { it.copy(isMemoryLoading = true) }
            val result = repository.getMemories(personaId = activePersonaId)
            result.onSuccess { memoryList ->
                _uiState.update { it.copy(memories = memoryList, isMemoryLoading = false) }
            }.onFailure {
                _uiState.update { it.copy(isMemoryLoading = false) }
            }
        }
    }

    fun createMemory(content: String, category: String = "daily", importance: Int = 3) {
        if (content.isBlank()) return
        val activePersonaId = modelManager.activeModel.value.id
        val backendCategory = MemoryCategoryMapper.toBackendCategory(category)
        viewModelScope.launch {
            val result = repository.createMemory(
                content = content,
                category = backendCategory,
                importance = importance,
                personaId = activePersonaId
            )
            result.onSuccess { newMemory ->
                _uiState.update { it.copy(memories = listOf(newMemory) + it.memories) }
                addBondExp(15) // 手动书写回忆大幅提升羁绊经验
            }
        }
    }

    fun deleteMemory(memoryId: String) {
        viewModelScope.launch {
            val result = repository.deleteMemory(memoryId)
            result.onSuccess {
                _uiState.update { current ->
                    current.copy(memories = current.memories.filterNot { it.id == memoryId })
                }
            }
        }
    }

    // --- 羁绊成长与升级体系 ---

    fun addBondExp(points: Int) {
        _uiState.update { current ->
            var newExp = current.bondExp + points
            var newLevel = current.bondLevel
            var nextThreshold = current.bondExpNext
            var levelUpNotice: String? = null

            while (newExp >= nextThreshold && newLevel < 10) {
                newExp -= nextThreshold
                newLevel += 1
                nextThreshold = (nextThreshold * 1.5).toInt()
                val title = getBondTitleForLevel(newLevel)
                levelUpNotice = "🎉 羁绊升级！达到 Lv.$newLevel【$title】"
            }

            current.copy(
                bondLevel = newLevel,
                bondExp = newExp,
                bondExpNext = nextThreshold,
                bondLevelTitle = getBondTitleForLevel(newLevel),
                bondLevelUpNotice = levelUpNotice ?: current.bondLevelUpNotice
            )
        }
        persistCurrentSettings()
    }

    fun dismissBondNotice() {
        _uiState.update { it.copy(bondLevelUpNotice = null) }
    }

    private fun getBondTitleForLevel(level: Int): String {
        return when (level) {
            1 -> "初遇契约"
            2 -> "朝夕相伴"
            3 -> "心有灵犀"
            4 -> "并肩同行"
            5 -> "灵魂共鸣"
            6 -> "情深意重"
            7 -> "命运相连"
            8 -> "无言默契"
            9 -> "深邃羁绊"
            else -> "至臻誓约"
        }
    }

    // ===================== 共享物理空间：附近替身 / 两点评分校准 / 互动 =====================

    private fun setupSpace() {
        spaceWs.onReady = { snapshot -> applySpaceSnapshot(snapshot) }
        spaceWs.onSnapshot = { snapshot -> applySpaceSnapshot(snapshot) }
        spaceWs.onPose = { pose -> onSpacePoseReceived(pose) }
        spaceWs.onInteraction = { message -> onSpaceInteractionReceived(message) }
        spaceWs.onBattle = { message -> onSpaceBattleReceived(message) }
        spaceWs.onError = { error ->
            updateSpace { it.copy(errorText = error, isBusy = false) }
        }
        spaceWs.onClosed = {
            if (spaceRoomId != null) {
                updateSpace { it.copy(errorText = "共享空间连接已断开，请重新进入", isBusy = false) }
            }
        }
    }

    private fun updateSpace(block: (SpaceUiState) -> SpaceUiState) {
        _uiState.update { it.copy(spaceState = block(it.spaceState)) }
    }

    private fun applySpaceSnapshot(snapshot: SpaceSnapshot) {
        val previous = _uiState.value.spaceState
        spaceRoomId = snapshot.roomId
        val self = snapshot.self
        val resolvedSelfId = self?.id ?: previous.selfId ?: spaceSelfId
        if (resolvedSelfId != null) spaceSelfId = resolvedSelfId

        val transform = self?.transform?.takeIf { it.valid }
        spaceTransform = transform
        spaceParticipants = snapshot.participants

        val selfParticipant = snapshot.participants.firstOrNull { it.id == spaceSelfId }
        if (selfParticipant != null && selfParticipant.updatedAt > 0) {
            selfRoomX = selfParticipant.x
            selfRoomZ = selfParticipant.z
            selfRoomYaw = selfParticipant.yaw
            selfRoomPoseValid = true
        }

        val calibrated = snapshot.calibrated && transform != null
        val selfCalibrated = self?.calibrationReady == true
        val waitingForPeer = selfCalibrated && !calibrated
        val neighbors = buildSpaceNeighborList(snapshot.participants, previous.neighbors)
        val participants = withLocalNeighborMetrics(snapshot.participants)
        val justCalibrated = calibrated && !previous.calibrated

        updateSpace { state ->
            state.copy(
                roomId = snapshot.roomId,
                roomCode = snapshot.code,
                selfId = spaceSelfId,
                selfDisplayName = spaceDisplayName,
                isHost = snapshot.hostId == spaceSelfId,
                calibrated = calibrated,
                selfCalibrated = selfCalibrated,
                waitingForPeer = waitingForPeer,
                transform = transform,
                participants = participants,
                neighbors = neighbors,
                battle = snapshot.battle,
                isBusy = false,
                errorText = null,
                calibrationStep = if (calibrated) 0 else if (state.calibrationStep == 3) 3 else state.calibrationStep
            )
        }

        if (justCalibrated) {
            showSpaceToast("空间对齐完成，附近的伙伴已就位")
            startSpacePoseLoop()
        }
    }

    private fun buildSpaceNeighborList(
        participants: List<SpaceParticipant>,
        previousNeighbors: List<SpaceNeighborUi>
    ): List<SpaceNeighborUi> {
        val prevById = previousNeighbors.associateBy { it.id }
        val self = participants.firstOrNull { it.id == spaceSelfId && it.updatedAt > 0 }
        val hasSelf = selfRoomPoseValid || self != null
        val selfX = if (selfRoomPoseValid) selfRoomX else self?.x ?: 0.0
        val selfZ = if (selfRoomPoseValid) selfRoomZ else self?.z ?: 0.0
        val selfYaw = if (selfRoomPoseValid) selfRoomYaw else self?.yaw ?: 0.0
        return participants
            .filter { it.id != spaceSelfId }
            .map { p ->
                val hasPose = p.updatedAt > 0
                val distance = if (hasSelf && hasPose) {
                    SpaceMath.distanceMeters(selfX, selfZ, p.x, p.z)
                } else {
                    p.distanceMeters
                }
                val bearing = if (hasSelf && hasPose) {
                    SpaceMath.bearingDegrees(selfX, selfZ, selfYaw, p.x, p.z)
                } else {
                    p.bearingDegrees
                }
                val prev = prevById[p.id]
                SpaceNeighborUi(
                    id = p.id,
                    displayName = p.displayName,
                    personaId = p.personaId,
                    isHost = p.isHost,
                    roomX = p.x,
                    roomZ = p.z,
                    roomYaw = p.yaw,
                    stance = p.stance,
                    distanceMeters = distance,
                    bearingDegrees = bearing,
                    online = p.online,
                    hasPose = hasPose,
                    action = prev?.action ?: ActionType.IDLE,
                    actionStartedAtNanos = prev?.actionStartedAtNanos ?: 0L
                )
            }
            .sortedBy { it.distanceMeters }
    }

    /**
     * 附近成员的距离/方位必须按「本机相机 → 对方替身」计算，而不是两个锚点之间的房间距离；
     * 否则会出现房间面板显示「正后方 164°」、AR 名牌却显示「正前方 10°」的严重错位。
     */
    private fun withLocalNeighborMetrics(participants: List<SpaceParticipant>): List<SpaceParticipant> {
        val t = _uiState.value.spaceState.transform ?: spaceTransform ?: return participants
        if (!t.valid) return participants
        val anchor = _uiState.value.spatialAnchor
        if (!anchor.isAnchored || !anchor.isWorldAnchored) return participants
        val right = floatArrayOf(anchor.cameraRightX, anchor.cameraRightY, anchor.cameraRightZ)
        val forward = floatArrayOf(anchor.cameraForwardX, anchor.cameraForwardY, anchor.cameraForwardZ)
        return participants.map { p ->
            if (p.id == spaceSelfId || p.updatedAt <= 0) {
                p
            } else {
                val (localX, localZ, _) = SpaceMath.roomToLocal(t, p.x, p.z, p.yaw)
                val wx = localX.toFloat()
                val wz = localZ.toFloat()
                val wy = anchor.worldAnchorY
                val dx = wx - anchor.cameraPosX
                val dy = wy - anchor.cameraPosY
                val dz = wz - anchor.cameraPosZ
                val distance = kotlin.math.sqrt(dx * dx + dy * dy + dz * dz).coerceIn(0.05f, 20f)
                val bearing = SpatialMath3D.computeAzimuthDeltaDegrees(
                    wx,
                    wy + 0.11f,
                    wz,
                    anchor.cameraPosX,
                    anchor.cameraPosY,
                    anchor.cameraPosZ,
                    right,
                    forward
                )
                p.copy(distanceMeters = distance.toDouble(), bearingDegrees = bearing.toDouble())
            }
        }
    }

    private fun onSpacePoseReceived(message: SpacePoseMessage) {
        if (message.participantId == spaceSelfId) {
            selfRoomX = message.x
            selfRoomZ = message.z
            selfRoomYaw = message.yaw
            selfRoomPoseValid = true
        }
        val current = spaceParticipants
        if (current.none { it.id == message.participantId }) return
        val updatedParticipants = current.map { p ->
            if (p.id != message.participantId) p
            else p.copy(
                x = message.x,
                z = message.z,
                yaw = message.yaw,
                stance = message.stance,
                updatedAt = message.updatedAt,
                online = true
            )
        }
        spaceParticipants = updatedParticipants
        val participants = withLocalNeighborMetrics(updatedParticipants)
        val neighbors = buildSpaceNeighborList(updatedParticipants, _uiState.value.spaceState.neighbors)
        updateSpace { it.copy(participants = participants, neighbors = neighbors) }
    }

    private fun startSpacePoseLoop() {
        spacePublishJob?.cancel()
        spacePublishJob = viewModelScope.launch {
            while (isActive) {
                publishSpacePose()
                // 服务端节流 100ms：本机 120ms 上报既能跟上走动，又不会刷爆 WebSocket
                delay(120L)
            }
        }
    }

    private fun publishSpacePose() {
        val space = _uiState.value.spaceState
        val transform = space.transform ?: spaceTransform
        if (space.roomId == null || !space.calibrated || transform == null || !transform.valid) return
        val anchor = _uiState.value.spatialAnchor
        if (!anchor.isAnchored) return

        val (roomX, roomZ, roomYaw) = SpaceMath.localToRoom(
            transform,
            anchor.worldAnchorX.toDouble(),
            anchor.worldAnchorZ.toDouble(),
            anchor.rotationYaw.toDouble()
        )
        selfRoomX = roomX
        selfRoomZ = roomZ
        selfRoomYaw = roomYaw
        selfRoomPoseValid = true

        // 服务端持有本机 local→room 变换：客户端上报本机原始位姿，由服务端换算成房间坐标后广播。
        // 若这里再手动 localToRoom 会二次变换，远端替身与距离都会被搬错位置。
        spaceWs.sendPose(
            anchor.worldAnchorX.toDouble(),
            anchor.worldAnchorZ.toDouble(),
            anchor.rotationYaw.toDouble(),
            if (anchor.skeletonStance == SkeletonStance.SITTING) SpaceStance.SITTING else SpaceStance.STANDING
        )

        val participants = withLocalNeighborMetrics(spaceParticipants)
        val neighbors = buildSpaceNeighborList(spaceParticipants, space.neighbors)
        updateSpace { it.copy(participants = participants, neighbors = neighbors) }
    }

    fun createSpaceRoom() {
        val space = _uiState.value.spaceState
        if (space.isBusy || space.isInRoom) return
        updateSpace { it.copy(isBusy = true, errorText = null) }
        val personaId = activePersonaId()
        viewModelScope.launch {
            runCatching {
                SpaceApi.service().createRoom(
                    SpaceCreateRequest(spaceDisplayName, personaId, preferences.spaceUserId())
                ).spaceBodyOrThrow()
            }.onSuccess { response ->
                enterSpaceRoom(response.roomId, response.selfId, response.code)
                applySpaceSnapshot(response.snapshot)
                showSpaceToast("共享空间已创建，空间码 ${response.code}")
            }.onFailure { error ->
                updateSpace { it.copy(isBusy = false, errorText = error.message ?: "创建共享空间失败") }
            }
        }
    }

    fun joinSpaceRoom(rawCode: String) {
        val code = rawCode.trim().uppercase()
        if (code.length < 4) {
            updateSpace { it.copy(errorText = "请输入正确的共享空间码") }
            return
        }
        val space = _uiState.value.spaceState
        if (space.isBusy) return
        if (space.isInRoom) leaveSpaceRoom()
        updateSpace { it.copy(isBusy = true, errorText = null) }
        val personaId = activePersonaId()
        viewModelScope.launch {
            runCatching {
                SpaceApi.service().joinRoom(
                    SpaceJoinRequest(code, spaceDisplayName, personaId, preferences.spaceUserId())
                ).spaceBodyOrThrow()
            }.onSuccess { response ->
                enterSpaceRoom(response.roomId, response.selfId, response.code)
                applySpaceSnapshot(response.snapshot)
                showSpaceToast("已进入共享空间 ${response.code}")
            }.onFailure { error ->
                updateSpace { it.copy(isBusy = false, errorText = error.message ?: "加入共享空间失败") }
            }
        }
    }

    private fun enterSpaceRoom(roomId: String, selfId: String, code: String) {
        spaceRoomId = roomId
        spaceSelfId = selfId
        spaceTransform = null
        selfRoomPoseValid = false
        updateSpace {
            it.copy(
                roomId = roomId,
                roomCode = code,
                selfId = selfId,
                selfDisplayName = spaceDisplayName,
                isDialogOpen = true,
                isBusy = false,
                battle = null,
                battleLastEvent = null,
                errorText = null
            )
        }
        spaceWs.disconnect()
        spaceWs.connect(ApiClient.baseUrl, roomId, selfId)
        startSpacePoseLoop()
    }

    fun leaveSpaceRoom() {
        val space = _uiState.value.spaceState
        val roomId = space.roomId
        val selfId = space.selfId ?: spaceSelfId
        spacePublishJob?.cancel()
        spacePublishJob = null
        spaceWs.disconnect()
        spaceRoomId = null
        spaceSelfId = null
        spaceTransform = null
        spaceParticipants = emptyList()
        selfRoomPoseValid = false
        _uiState.update { it.copy(spaceState = SpaceUiState()) }
        if (roomId != null && selfId != null) {
            viewModelScope.launch {
                runCatching {
                    SpaceApi.service().leaveRoom(roomId, mapOf("participant_id" to selfId))
                }
            }
        }
    }

    fun setSpaceDialogOpen(open: Boolean) {
        updateSpace { it.copy(isDialogOpen = open, errorText = null) }
        val space = _uiState.value.spaceState
        if (open && space.roomId != null) refreshSpaceSnapshot()
    }

    private fun refreshSpaceSnapshot() {
        val roomId = spaceRoomId ?: return
        val selfId = spaceSelfId ?: return
        viewModelScope.launch {
            runCatching {
                SpaceApi.service().getRoom(roomId, selfId).spaceBodyOrThrow()
            }.onSuccess { snapshot -> applySpaceSnapshot(snapshot) }
        }
    }

    fun dismissSpaceError() {
        updateSpace { it.copy(errorText = null) }
    }

    fun startSpaceCalibration() {
        val space = _uiState.value.spaceState
        if (space.roomId == null) {
            updateSpace { it.copy(errorText = "请先创建或加入一个共享空间") }
            return
        }
        if (!_uiState.value.spatialAnchor.isAnchored) {
            updateSpace { it.copy(errorText = "请先把伙伴放到地面或桌面上，再采集校准点") }
            return
        }
        updateSpace {
            it.copy(
                calibrationStep = 1,
                calibrationScreens = emptyList(),
                calibrationWorldPoints = emptyList(),
                waitingForPeer = false,
                isDialogOpen = false,
                errorText = null
            )
        }
        showSpaceToast("请在地面/桌面上轻触参照点 A")
    }

    /** AR 层两次校准点击入口：第一次记 A，第二次记 B 并提交双方对齐 */
    fun onSpaceCalibrationTap(normalizedX: Float, normalizedY: Float) {
        val space = _uiState.value.spaceState
        if (space.calibrationStep != 1 && space.calibrationStep != 2) return
        val point = universalTracker.pointOnSupportPlane(normalizedX, normalizedY)
        if (point == null) {
            showSpaceToast("这里看不到地面/桌面，请稍微俯视后再点")
            return
        }
        val screen = normalizedX to normalizedY
        val world = point[0].toDouble() to point[2].toDouble()
        val screens = space.calibrationScreens + screen
        val worlds = space.calibrationWorldPoints + world

        if (space.calibrationStep == 1) {
            updateSpace {
                it.copy(
                    calibrationStep = 2,
                    calibrationScreens = screens,
                    calibrationWorldPoints = worlds
                )
            }
            showSpaceToast("已记录 A，请再点选相距至少 15cm 的参照点 B")
            return
        }

        val a = space.calibrationWorldPoints[0]
        if (SpaceMath.distanceMeters(a.first, a.second, world.first, world.second) < 0.15) {
            updateSpace {
                it.copy(
                    calibrationStep = 1,
                    calibrationScreens = emptyList(),
                    calibrationWorldPoints = emptyList()
                )
            }
            showSpaceToast("两个点太近了，请重新点选相距至少 15cm 的两个参照点")
            return
        }
        updateSpace {
            it.copy(
                calibrationStep = 3,
                calibrationScreens = screens,
                calibrationWorldPoints = worlds,
                isBusy = true
            )
        }
        submitSpaceCalibration(a, world)
    }

    private fun submitSpaceCalibration(a: Pair<Double, Double>, b: Pair<Double, Double>) {
        val roomId = spaceRoomId ?: return
        android.util.Log.i(
            "SpaceCalibration",
            "local A=(${a.first}, ${a.second}) B=(${b.first}, ${b.second}) baseline=${SpaceMath.distanceMeters(a.first, a.second, b.first, b.second)}"
        )
        val selfId = spaceSelfId ?: return
        viewModelScope.launch {
            runCatching {
                SpaceApi.service().calibrate(
                    roomId,
                    SpaceCalibrateRequest(
                        participantId = selfId,
                        a = SpacePoint(a.first, a.second),
                        b = SpacePoint(b.first, b.second)
                    )
                ).spaceBodyOrThrow()
            }.onSuccess { response ->
                applySpaceSnapshot(response.snapshot)
                val calibrated = response.snapshot.calibrated && response.snapshot.self?.transform?.valid == true
                if (calibrated) {
                    updateSpace { it.copy(calibrationStep = 0, waitingForPeer = false, isBusy = false) }
                    showSpaceToast("空间对齐完成，附近伙伴已就位")
                    startSpacePoseLoop()
                } else {
                    updateSpace { it.copy(calibrationStep = 0, waitingForPeer = true, isBusy = false) }
                    showSpaceToast("已提交校准点，等待对方在相同的两点采集…")
                }
            }.onFailure { error ->
                updateSpace {
                    it.copy(
                        calibrationStep = 0,
                        isBusy = false,
                        errorText = error.message ?: "校准提交失败"
                    )
                }
            }
        }
    }

    fun cancelSpaceCalibration() {
        updateSpace {
            it.copy(
                calibrationStep = 0,
                calibrationScreens = emptyList(),
                calibrationWorldPoints = emptyList(),
                waitingForPeer = false
            )
        }
    }

    fun setSpaceInteractionTarget(targetId: String?) {
        updateSpace { it.copy(interactionTargetId = targetId) }
    }

    fun onSpaceInteract(targetId: String, kind: String) {
        val neighbor = _uiState.value.spaceState.neighbors.firstOrNull { it.id == targetId }
        spaceWs.sendInteraction(targetId, kind)
        updateSpace { it.copy(interactionTargetId = null) }
        showSpaceToast("已向 ${neighbor?.displayName ?: "附近的人"}${spaceInteractionLabel(kind)}")
    }

    // ===================== 对战 v1：房主开战 / 攻击格挡 / 结束 =====================
    // 对战只由房主在面板里显式点击发起，不在快照或 WS 回调里自动开战（房间未校准时尤其不能自动开战）。

    fun startBattle() {
        val space = _uiState.value.spaceState
        when {
            space.roomId == null -> {
                updateSpace { it.copy(errorText = "请先创建或加入一个共享空间") }
                return
            }
            !space.isHost -> {
                updateSpace { it.copy(errorText = "只有房主可以发起对战") }
                return
            }
            space.battleActive -> {
                updateSpace { it.copy(errorText = "对战已经开始了") }
                return
            }
        }
        updateSpace { it.copy(errorText = null) }
        val practice = space.participants.size < 2
        spaceWs.startBattle()
        showSpaceToast(
            if (practice) {
                "已开始单人练习，攻击训练木桩"
            } else {
                "已发起对战，全员 ${SpaceBattleRules.MAX_HP} 血"
            }
        )
    }

    /**
     * 攻击：竞技模式打向界面传入的最近邻居，练习模式固定打训练木桩（忽略 targetId）。
     * 冷却、伤害与目标合法性都由服务端裁定。
     */
    fun battleAttack(targetId: String) {
        val space = _uiState.value.spaceState
        when {
            !space.battleActive -> {
                updateSpace { it.copy(errorText = "对战尚未开始") }
                return
            }
            !space.battleSelfAlive -> {
                updateSpace { it.copy(errorText = "你已经倒下，无法行动") }
                return
            }
            space.battlePractice -> {
                updateSpace { it.copy(errorText = null) }
                spaceWs.battleAction(SpaceBattleAction.ATTACK, "", practice = true)
                showSpaceToast("攻击训练木桩")
                return
            }
            space.visibleNeighbors.none { it.id == targetId } -> {
                updateSpace { it.copy(errorText = "附近没有可攻击的对手") }
                return
            }
        }
        val target = space.visibleNeighbors.first { it.id == targetId }
        updateSpace { it.copy(errorText = null) }
        spaceWs.battleAction(SpaceBattleAction.ATTACK, target.id)
        showSpaceToast("攻击 ${target.displayName}")
    }

    /** 格挡：2 秒内伤害减半，冷却由服务端裁定；界面另外做 5s 本地置灰 */
    fun battleGuard() {
        val space = _uiState.value.spaceState
        when {
            !space.battleActive -> {
                updateSpace { it.copy(errorText = "对战尚未开始") }
                return
            }
            !space.battleSelfAlive -> {
                updateSpace { it.copy(errorText = "你已经倒下，无法行动") }
                return
            }
        }
        updateSpace { it.copy(errorText = null) }
        spaceWs.battleAction(SpaceBattleAction.GUARD, "")
        showSpaceToast("进入格挡，2 秒内伤害减半")
    }

    /** 房主提前结束对战（例如有人要离开） */
    fun endBattle() {
        val space = _uiState.value.spaceState
        when {
            !space.isHost -> {
                updateSpace { it.copy(errorText = "只有房主可以结束对战") }
                return
            }
            !space.battleActive -> {
                updateSpace { it.copy(errorText = "对战尚未开始") }
                return
            }
        }
        updateSpace { it.copy(errorText = null) }
        spaceWs.endBattle()
        showSpaceToast("已结束对战")
    }

    private fun onSpaceInteractionReceived(message: SpaceInteractionMessage) {
        viewModelScope.launch {
            if (message.targetId == spaceSelfId) {
                val fromName = message.fromName.ifBlank { "附近的人" }
                val action = spaceInteractionAction(message.kind)
                val startedAt = System.nanoTime()
                updateSpace { state ->
                    state.copy(
                        neighbors = state.neighbors.map { neighbor ->
                            if (neighbor.id == message.fromId) {
                                neighbor.copy(action = action, actionStartedAtNanos = startedAt)
                            } else neighbor
                        }
                    )
                }
                showSpaceToast("$fromName${spaceInteractionLabel(message.kind)}")
                addSpaceFloatingFx("$fromName${spaceInteractionLabel(message.kind)}")
                delay((ActionTiming.durationOf(action) * 1000f).toLong().coerceAtLeast(1200L))
                updateSpace { state ->
                    state.copy(
                        neighbors = state.neighbors.map { neighbor ->
                            if (neighbor.id == message.fromId && neighbor.actionStartedAtNanos == startedAt) {
                                neighbor.copy(action = ActionType.IDLE, actionStartedAtNanos = 0L)
                            } else neighbor
                        }
                    )
                }
            } else if (message.fromId == spaceSelfId) {
                val targetName = _uiState.value.spaceState.neighbors
                    .firstOrNull { it.id == message.targetId }?.displayName ?: "对方"
                showSpaceToast("已向 $targetName${spaceInteractionLabel(message.kind)}")
            }
        }
    }

    /**
     * 对战下行帧：帧里带服务端裁定的全量 hps，直接覆盖而不是本地扣血。
     * started 表示新一局开始，ended 表示本局结束（winnerId 为空代表房主提前结束）。
     */
    private fun onSpaceBattleReceived(message: SpaceBattleMessage) {
        val previous = _uiState.value.spaceState
        if (message.roomId.isNotBlank() && spaceRoomId != null && message.roomId != spaceRoomId) return
        val previousBattle = previous.battle
        val active = when (message.kind) {
            SpaceBattleKind.STARTED -> true
            SpaceBattleKind.ENDED -> false
            else -> previousBattle?.active ?: true
        }
        val practice = if (message.kind == SpaceBattleKind.STARTED) {
            message.practice
        } else {
            previousBattle?.practice ?: message.practice
        }
        val dummyHp = if (practice) {
            message.dummyHp.takeIf { it > 0 } ?: previousBattle?.dummyHp ?: 0
        } else {
            0
        }
        val battle = SpaceBattle(
            active = active,
            startedAt = if (message.kind == SpaceBattleKind.STARTED) {
                message.at
            } else {
                previousBattle?.startedAt ?: message.at
            },
            endedAt = if (message.kind == SpaceBattleKind.ENDED) {
                message.at
            } else {
                previousBattle?.endedAt ?: 0L
            },
            winnerId = if (message.kind == SpaceBattleKind.ENDED) {
                message.winnerId
            } else {
                previousBattle?.winnerId ?: ""
            },
            practice = practice,
            dummyHp = dummyHp,
            hps = message.hps.ifEmpty { previousBattle?.hps.orEmpty() }
        )
        updateSpace { state ->
            state.copy(battle = battle, battleLastEvent = message, errorText = null)
        }

        fun nameOf(id: String): String =
            previous.participants.firstOrNull { it.id == id }?.displayName ?: "附近的人"

        val selfId = previous.selfId
        val senderName = message.fromName.ifBlank { nameOf(message.fromId) }
        val toast = when (message.kind) {
            SpaceBattleKind.STARTED ->
                if (message.practice) {
                    "$senderName 开始单人练习，攻击训练木桩"
                } else {
                    "$senderName 发起对战，全员 ${SpaceBattleRules.MAX_HP} 血"
                }
            SpaceBattleKind.GUARD ->
                if (message.fromId == selfId) "你进入格挡，2 秒内伤害减半" else "$senderName 进入格挡"
            SpaceBattleKind.HIT -> when {
                message.practice && message.fromId == selfId -> "命中训练木桩，-${message.damage}"
                message.practice -> "$senderName 命中训练木桩，-${message.damage}"
                message.targetId == selfId -> "你被 $senderName 命中，-${message.damage}"
                message.fromId == selfId -> "你命中了 ${nameOf(message.targetId)}，-${message.damage}"
                else -> "$senderName 命中 ${nameOf(message.targetId)}，-${message.damage}"
            }
            SpaceBattleKind.DUMMY_DOWN -> "木桩被击倒 · 已重置"
            SpaceBattleKind.DOWN ->
                if (message.targetId == selfId) "你已倒下" else "${nameOf(message.targetId)} 倒下了"
            SpaceBattleKind.ENDED -> when {
                message.practice -> "单人练习已结束"
                message.winnerId.isBlank() -> "对战已结束"
                message.winnerId == selfId -> "你赢得了对战！"
                else -> "对战结束，胜者：${nameOf(message.winnerId)}"
            }
            else -> null
        }
        toast?.let { showSpaceToast(it) }
    }

    private fun spaceInteractionLabel(kind: String): String = when (kind) {
        "wave" -> "挥了挥手"
        "heart" -> "比了个心"
        "greet" -> "打了个招呼"
        "nod" -> "点了点头"
        else -> "打了招呼"
    }

    private fun spaceInteractionAction(kind: String): ActionType = when (kind) {
        "wave" -> ActionType.WAVE
        "heart" -> ActionType.BLUSH
        "greet" -> ActionType.BOW
        "nod" -> ActionType.NOD
        else -> ActionType.NOD
    }

    private fun showSpaceToast(text: String) {
        val token = ++spaceToastToken
        updateSpace { it.copy(toastText = text) }
        viewModelScope.launch {
            delay(2800L)
            if (spaceToastToken == token) {
                updateSpace { it.copy(toastText = null) }
            }
        }
    }

    private fun addSpaceFloatingFx(text: String) {
        val fx = FloatingTouchFxItem(text = text, x = 0.5f, y = 0.22f)
        _uiState.update { it.copy(floatingTouchFx = it.floatingTouchFx + fx) }
        viewModelScope.launch {
            delay(1600L)
            _uiState.update { current ->
                current.copy(floatingTouchFx = current.floatingTouchFx.filter { it.id != fx.id })
            }
        }
    }

    override fun onCleared() {
        super.onCleared()
        spacePublishJob?.cancel()
        spacePublishJob = null
        spaceWs.disconnect()
        wsClient.disconnect()
        audioPlayer.release()
        voiceRecorder.release()
        universalTracker.stop()
    }
}
