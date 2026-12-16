package com.persona.ar.ui

import com.persona.ar.ar.ARSpatialAnchor
import com.persona.ar.ar.ARTrackingStatus
import com.persona.ar.character.CharacterVisualState
import com.persona.ar.character.loader.ModelDownloadState
import com.persona.ar.data.model.Announcement
import com.persona.ar.data.model.BubbleDisplayMode
import com.persona.ar.data.model.ChatMessage
import com.persona.ar.data.model.MemoryItem
import com.persona.ar.data.model.PersonaModelManifest
import com.persona.ar.data.model.PersonaStatus
import com.persona.ar.data.model.LedgerEntry
import com.persona.ar.data.model.MembershipPlan
import com.persona.ar.data.model.PayAmountDefaults
import com.persona.ar.data.model.PayOrderStatus
import com.persona.ar.data.model.PayPhase
import com.persona.ar.data.model.PayProvider
import com.persona.ar.data.model.VoiceMode

data class PersonaUiState(
    val arTrackingStatus: ARTrackingStatus = ARTrackingStatus.PLANE_DETECTED,
    val spatialAnchor: ARSpatialAnchor = ARSpatialAnchor(),
    /** 非 0 时触发 CameraXView 重新采集周围真实特征点（放置、拖拽结束或重置后） */
    val resetFeaturesSignal: Long = 0L,
    val visualState: CharacterVisualState = CharacterVisualState(),
    val personaStatus: PersonaStatus? = null,
    val messages: List<ChatMessage> = emptyList(),
    // 专属情感回忆手账系统
    val isMemoryNotebookOpen: Boolean = false,
    val memories: List<MemoryItem> = emptyList(),
    val isMemoryLoading: Boolean = false,
    // 羁绊与进阶成长经验体系 (Bond EXP & Level)
    val bondLevel: Int = 1,
    val bondExp: Int = 45,
    val bondExpNext: Int = 100,
    val bondLevelTitle: String = "初遇契约",
    val bondLevelUpNotice: String? = null,
    // 动态纸片人模型系统 (商城与工坊资产包)
    val activeModel: PersonaModelManifest? = null,
    val installedModels: List<PersonaModelManifest> = emptyList(),
    val storeModels: List<PersonaModelManifest> = emptyList(),
    /** 运行时模型下载状态，key 为角色 id */
    val downloadStates: Map<String, ModelDownloadState> = emptyMap(),
    val isStoreOpen: Boolean = false,
    val previewModel: PersonaModelManifest? = null,
    // 对讲模式与气泡策略（设置中可调）
    val voiceMode: VoiceMode = VoiceMode.CONTINUOUS_NATURAL,
    val bubbleDisplayMode: BubbleDisplayMode = BubbleDisplayMode.PERSISTENT,
    // 画面 HUD 显示开关（设置中可调，持久化）
    val showDirectionHint: Boolean = true,
    val showGuideHints: Boolean = true,
    val showNearbyTags: Boolean = true,
    /** 长按模型进入拖动的触感反馈（设置中可调，持久化） */
    val longPressHaptic: Boolean = true,
    /** 首次使用引导是否已完成（完成过就不再显示） */
    val onboardingDone: Boolean = false,
    // 实时录音/对讲状态与音浪跳动柱
    val isRecording: Boolean = false,
    val isContinuousActive: Boolean = false,
    val micVolume: Float = 0f,
    val isSpeaking: Boolean = false,
    val isUserSpeaking: Boolean = false,
    val isLoading: Boolean = false,
    /** 切换人格后新外观 GLB 仍在准备/安装中（渲染就绪后自动收起） */
    val isFigureLoading: Boolean = false,
    val isSettingsOpen: Boolean = false,
    val serverBaseUrl: String = "http://10.0.2.2:8000/",
    val isServerReachable: Boolean = false,
    val isServerProbing: Boolean = false,
    val serverProbeOk: Boolean? = null,
    val serverProbeStatus: String? = null,
    // 大语言模型接入配置 (OpenAI / DeepSeek / 本地 Ollama)
    val llmProvider: String = "mock",
    val llmBaseUrl: String = "https://api.deepseek.com",
    val llmApiKey: String = "",
    val llmModel: String = "deepseek-chat",
    // 语音识别 ASR 接入配置 (Whisper / Groq / 智能降级)
    val asrProvider: String = "mock",
    val asrBaseUrl: String = "https://api.openai.com/v1",
    val asrApiKey: String = "",
    val asrModel: String = "whisper-1",
    val asrLanguage: String = "zh",
    // 大模型流式输出打字机状态 (WebSocket / SSE)
    val streamingText: String? = null,
    // 触碰与羁绊即时浮空动画粒子 (Floating FX)
    val floatingTouchFx: List<FloatingTouchFxItem> = emptyList(),
    // 共享物理空间（附近的其他替身、两点评分校准与互动）
    val spaceState: SpaceUiState = SpaceUiState(),
    val errorMessage: String? = null,
    // 账号与余额（服务端计费闸门）：token 非空即已登录；余额为服务端返回的分，本地仅展示缓存
    val authToken: String = "",
    val authUsername: String = "",
    val balanceFen: Long = 0L,
    val authTodayCalls: Long = 0L,
    val authTodayCostFen: Long = 0L,
    val isAuthLoading: Boolean = false,
    val inviteCode: String = "",
    val checkinCheckedInToday: Boolean = false,
    val checkinAmountFen: Long = 0L,
    val checkinStreak: Int = 0,
    val isCheckinLoading: Boolean = false,
    // 会员：状态、可购套餐与购买中标记
    val membershipActive: Boolean = false,
    val membershipPlan: String = "",
    val membershipExpiresAt: String? = null,
    val membershipDiscountPercent: Int = 100,
    val membershipPlans: List<MembershipPlan> = emptyList(),
    val isMembershipLoading: Boolean = false,
    // 运营公告：服务端生效列表与本次会话已关闭的公告 id
    val announcements: List<Announcement> = emptyList(),
    val dismissedAnnouncementIds: Set<String> = emptySet(),
    val authMessage: String? = null,
    /** 成功类账号提示（签到/改密成功），与红色错误 authMessage 分开渲染。 */
    val authSuccessMessage: String? = null,
    /** 改密成功计数：设置页据此清旧/新密码输入并收起修改区。 */
    val passwordChangeSuccessCount: Int = 0,
    // 账单（余额流水）：对话框开关、已加载页与翻页/错误态
    val isLedgerOpen: Boolean = false,
    val ledgerEntries: List<LedgerEntry> = emptyList(),
    val ledgerHasMore: Boolean = false,
    val isLedgerLoading: Boolean = false,
    val isLedgerLoadingMore: Boolean = false,
    val ledgerError: String? = null,
    // 充值（支付渠道与订单轮询）：对话框打开、渠道/预设、所选金额与渠道、等待态订单
    val isPayDialogOpen: Boolean = false,
    val payPhase: PayPhase = PayPhase.IDLE,
    val payProviders: List<PayProvider> = emptyList(),
    val payPresetsFen: List<Long> = PayAmountDefaults.DEFAULT_PRESETS_FEN,
    val payMinFen: Long = PayAmountDefaults.MIN_FEN,
    val payMaxFen: Long = PayAmountDefaults.MAX_FEN,
    val paySelectedAmountFen: Long = PayAmountDefaults.DEFAULT_PRESETS_FEN[2],
    val paySelectedProviderId: String = "",
    val payOrderId: String? = null,
    val payOrderStatus: PayOrderStatus? = null,
    val payUrlToOpen: String? = null,
    val payMessage: String? = null
) {
    val isLoggedIn: Boolean
        get() = authToken.isNotBlank()

    /** 是否处于外部支付等待态（已下单且未终态）。 */
    val isPayWaiting: Boolean
        get() = payPhase == PayPhase.WAITING && !payOrderId.isNullOrBlank()
}

data class FloatingTouchFxItem(
    val id: Long = System.currentTimeMillis(),
    val text: String,
    val x: Float = 0.5f,
    val y: Float = 0.5f
)
