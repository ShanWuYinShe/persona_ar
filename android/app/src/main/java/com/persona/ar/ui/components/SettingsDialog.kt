package com.persona.ar.ui.components

import android.content.ClipData
import android.content.ClipboardManager
import android.content.Context

import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.selection.SelectionContainer
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.AccountCircle
import androidx.compose.material.icons.filled.AutoAwesome
import androidx.compose.material.icons.filled.ChatBubble
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.Dns
import androidx.compose.material.icons.filled.Mic
import androidx.compose.material.icons.filled.Psychology
import androidx.compose.material.icons.filled.Settings
import androidx.compose.material.icons.filled.Star
import androidx.compose.material.icons.filled.Visibility
import androidx.compose.material.icons.filled.VisibilityOff
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.PasswordVisualTransformation
import androidx.compose.ui.text.input.VisualTransformation
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import com.persona.ar.character.skeleton.SkeletonStance
import com.persona.ar.data.model.ActionType
import com.persona.ar.data.model.BillingLedgerPolicy
import com.persona.ar.data.model.MembershipPlan
import com.persona.ar.data.model.BubbleDisplayMode
import com.persona.ar.data.model.VoiceMode
import com.persona.ar.data.model.formatBalanceFen
import kotlinx.coroutines.delay

/**
 * 卡通二游风格的系统与交互设置公告板
 * 严守专业规范：全矢量图标，绝不使用系统 Emoji 字符代替图标。
 */
@Composable
fun SettingsDialog(
    partnerName: String = "星野",
    currentStance: SkeletonStance = SkeletonStance.STANDING,
    currentVoiceMode: VoiceMode,
    currentBubbleMode: BubbleDisplayMode,
    currentShowDirectionHint: Boolean = true,
    currentShowGuideHints: Boolean = true,
    currentShowNearbyTags: Boolean = true,
    currentLongPressHaptic: Boolean = true,
    currentServerUrl: String,
    isServerReachable: Boolean = false,
    isServerProbing: Boolean = false,
    serverProbeOk: Boolean? = null,
    serverProbeStatus: String? = null,
    currentLlmProvider: String = "mock",
    currentLlmBaseUrl: String = "https://api.deepseek.com",
    currentLlmApiKey: String = "",
    currentLlmModel: String = "deepseek-chat",
    currentAsrProvider: String = "mock",
    currentAsrBaseUrl: String = "https://api.openai.com/v1",
    currentAsrApiKey: String = "",
    currentAsrModel: String = "whisper-1",
    currentAsrLanguage: String = "zh",
    onDismiss: () -> Unit,
    onSelectVoiceMode: (VoiceMode) -> Unit,
    onSelectBubbleMode: (BubbleDisplayMode) -> Unit,
    onToggleDirectionHint: (Boolean) -> Unit = {},
    onToggleGuideHints: (Boolean) -> Unit = {},
    onToggleNearbyTags: (Boolean) -> Unit = {},
    onToggleLongPressHaptic: (Boolean) -> Unit = {},
    onUpdateServerUrl: (String) -> Unit,
    onTestServerConnection: (serverUrl: String, llmProvider: String, llmBaseUrl: String, llmApiKey: String, llmModel: String) -> Unit = { _, _, _, _, _ -> },
    onUpdateLlmConfig: (provider: String, baseUrl: String, apiKey: String, model: String) -> Unit = { _, _, _, _ -> },
    onUpdateAsrConfig: (provider: String, baseUrl: String, apiKey: String, model: String) -> Unit = { _, _, _, _ -> },
    onApplySettings: ((
        serverUrl: String,
        llmProvider: String,
        llmBaseUrl: String,
        llmApiKey: String,
        llmModel: String,
        asrProvider: String,
        asrBaseUrl: String,
        asrApiKey: String,
        asrModel: String,
        asrLanguage: String
    ) -> Unit)? = null,
    currentAuthUsername: String = "",
    currentBalanceFen: Long = 0L,
    authTodayCalls: Long = 0L,
    authTodayCostFen: Long = 0L,
    isLoggedIn: Boolean = false,
    isAuthLoading: Boolean = false,
    authMessage: String? = null,
    currentInviteCode: String = "",
    checkinCheckedInToday: Boolean = false,
    checkinAmountFen: Long = 0L,
    checkinStreak: Int = 0,
    isCheckinLoading: Boolean = false,
    // 会员：状态、套餐（价格/权益）与购买中标记
    membershipActive: Boolean = false,
    membershipPlan: String = "",
    membershipExpiresAt: String? = null,
    membershipDiscountPercent: Int = 100,
    membershipPlans: List<MembershipPlan> = emptyList(),
    isMembershipLoading: Boolean = false,
    onPurchaseMembership: (planId: String) -> Unit = {},
    onExportAccount: () -> Unit = {},
    onDeleteAccount: (password: String, confirmForfeit: Boolean) -> Unit = { _, _ -> },
    authSuccessMessage: String? = null,
    passwordChangeSuccessCount: Int = 0,
    onLogin: (username: String, password: String) -> Unit = { _, _ -> },
    onRegister: (username: String, password: String, inviteCode: String) -> Unit = { _, _, _ -> },
    onRedeem: (code: String) -> Unit = {},
    onOpenPay: () -> Unit = {},
    onLogout: () -> Unit = {},
    onCheckin: () -> Unit = {},
    onOpenBilling: () -> Unit = {},
    onChangePassword: (oldPassword: String, newPassword: String) -> Unit = { _, _ -> },
    /** 点击后立即触发 3D 手办动作照出（无需等待对话） */
    onPreviewAction: (ActionType) -> Unit = {},
    /** 直接切换到站立姿态 */
    onStand: () -> Unit = {},
    /** 直接切换到桌沿垂腿坐姿 */
    onSit: () -> Unit = {}
) {
    var serverInput by remember { mutableStateOf(currentServerUrl) }
    var selectedStance by remember(currentStance) { mutableStateOf(currentStance) }
    var selectedVoiceMode by remember { mutableStateOf(currentVoiceMode) }
    var selectedBubbleMode by remember { mutableStateOf(currentBubbleMode) }
    var llmProvider by remember { mutableStateOf(currentLlmProvider) }
    var llmBaseUrl by remember { mutableStateOf(currentLlmBaseUrl) }
    var llmApiKey by remember { mutableStateOf(currentLlmApiKey) }
    var llmModel by remember { mutableStateOf(currentLlmModel) }
    var showLlmApiKey by remember { mutableStateOf(false) }
    var asrProvider by remember { mutableStateOf(currentAsrProvider) }
    var asrBaseUrl by remember { mutableStateOf(currentAsrBaseUrl) }
    var asrApiKey by remember { mutableStateOf(currentAsrApiKey) }
    var asrModel by remember { mutableStateOf(currentAsrModel) }
    var asrLanguage by remember { mutableStateOf(currentAsrLanguage) }
    var showAsrApiKey by remember { mutableStateOf(false) }
    var showModelCredits by remember { mutableStateOf(false) }
    var showMembershipConfirm by remember { mutableStateOf(false) }
    var showDeleteAccount by remember { mutableStateOf(false) }
    var deleteAccountPassword by remember { mutableStateOf("") }
    var deleteAccountConfirmForfeit by remember { mutableStateOf(false) }
    var authUsernameInput by remember { mutableStateOf(currentAuthUsername) }
    var authPassword by remember { mutableStateOf("") }
    var showAuthPassword by remember { mutableStateOf(false) }
    var redeemCodeInput by remember { mutableStateOf("") }
    var inviteCodeInput by remember { mutableStateOf("") }
    var showChangePassword by remember { mutableStateOf(false) }
    var oldPasswordInput by remember { mutableStateOf("") }
    var newPasswordInput by remember { mutableStateOf("") }
    var confirmPasswordInput by remember { mutableStateOf("") }
    var showChangePasswordValues by remember { mutableStateOf(false) }
    var passwordChangeError by remember { mutableStateOf<String?>(null) }
    var inviteCopied by remember { mutableStateOf(false) }
    val clipboardContext = LocalContext.current

    LaunchedEffect(inviteCopied) {
        if (inviteCopied) {
            delay(2000)
            inviteCopied = false
        }
    }
    // 改密成功（ViewModel 用返回 token 续期后计数）：清输入并收起修改区
    LaunchedEffect(passwordChangeSuccessCount) {
        if (passwordChangeSuccessCount > 0) {
            oldPasswordInput = ""
            newPasswordInput = ""
            confirmPasswordInput = ""
            showChangePassword = false
            passwordChangeError = null
        }
    }

    val borderColor = Color(0xFF281C38)
    val surfaceCream = Color(0xFFFFFDF9)
    val sectionBg = Color(0xFFFFF5EB)

    Dialog(onDismissRequest = onDismiss) {
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .fillMaxHeight(0.92f)
                .clip(RoundedCornerShape(24.dp))
                .background(surfaceCream)
                .border(2.dp, borderColor, RoundedCornerShape(24.dp))
                .padding(20.dp)
        ) {
            Column(modifier = Modifier.fillMaxWidth()) {
                // 固定头部（不随内容滚动）：标题与关闭按钮始终可见
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Box(
                            modifier = Modifier
                                .size(32.dp)
                                .clip(CircleShape)
                                .background(Color(0xFFFFD54F))
                                .border(1.5.dp, borderColor, CircleShape),
                            contentAlignment = Alignment.Center
                        ) {
                            Icon(
                                imageVector = Icons.Filled.Settings,
                                contentDescription = null,
                                tint = borderColor,
                                modifier = Modifier.size(18.dp)
                            )
                        }
                        Spacer(modifier = Modifier.width(10.dp))
                        Text(
                            text = "系统与互动设置",
                            color = borderColor,
                            fontSize = 17.sp,
                            fontWeight = FontWeight.Black
                        )
                    }
                    IconButton(
                        onClick = onDismiss,
                        modifier = Modifier.size(44.dp)
                    ) {
                        Box(
                            modifier = Modifier
                                .size(34.dp)
                                .clip(CircleShape)
                                .background(Color(0xFFFFE0E8))
                                .border(1.5.dp, borderColor, CircleShape),
                            contentAlignment = Alignment.Center
                        ) {
                            Icon(
                                imageVector = Icons.Default.Close,
                                contentDescription = "关闭",
                                tint = Color(0xFFFF5277),
                                modifier = Modifier.size(18.dp)
                            )
                        }
                    }
                }

                Spacer(modifier = Modifier.height(12.dp))

                // 内容区：可滚动，头部保持固定，滚到任何位置都能点到关闭
                Column(
                    modifier = Modifier
                        .weight(1f, fill = false)
                        .fillMaxWidth()
                        .verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(16.dp)
                ) {

                // 1. 语音对讲方式设置
                SectionContainer(
                    icon = Icons.Filled.Mic,
                    title = "语音交流互动机制",
                    sectionBg = sectionBg,
                    borderColor = borderColor
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(8.dp)
                    ) {
                        GameOptionChip(
                            title = "随时打断·连麦",
                            subtitle = "如同真人同室交流",
                            isSelected = selectedVoiceMode == VoiceMode.CONTINUOUS_NATURAL,
                            activeColor = Color(0xFF00E676),
                            onClick = { selectedVoiceMode = VoiceMode.CONTINUOUS_NATURAL },
                            modifier = Modifier.weight(1f)
                        )
                        GameOptionChip(
                            title = "按住说话·对讲",
                            subtitle = "街机手柄式呼叫",
                            isSelected = selectedVoiceMode == VoiceMode.HOLD_TO_TALK,
                            activeColor = Color(0xFFFF5277),
                            onClick = { selectedVoiceMode = VoiceMode.HOLD_TO_TALK },
                            modifier = Modifier.weight(1f)
                        )
                    }
                    Text(
                        text = if (selectedVoiceMode == VoiceMode.CONTINUOUS_NATURAL)
                            "• 连麦模式: 开启监听后，${partnerName}说话期间你随时开口即可瞬间掐断播音，静音自动断句发送"
                        else
                            "• 对讲模式: 按住底部的麦克风按钮蓄力说话，松开后即刻发送",
                        color = Color(0xFF6B587B),
                        fontSize = 10.sp,
                        lineHeight = 14.sp
                    )
                }

                // 2. 对话气泡显示策略
                SectionContainer(
                    icon = Icons.Filled.ChatBubble,
                    title = "对白气泡显示策略",
                    sectionBg = sectionBg,
                    borderColor = borderColor
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        GameMiniChip(
                            title = "停留常驻",
                            isSelected = selectedBubbleMode == BubbleDisplayMode.PERSISTENT,
                            activeColor = Color(0xFF7B61FF),
                            onClick = { selectedBubbleMode = BubbleDisplayMode.PERSISTENT },
                            modifier = Modifier.weight(1f)
                        )
                        GameMiniChip(
                            title = "5秒自动淡出",
                            isSelected = selectedBubbleMode == BubbleDisplayMode.AUTO_FADE_OUT,
                            activeColor = Color(0xFFFFB300),
                            onClick = { selectedBubbleMode = BubbleDisplayMode.AUTO_FADE_OUT },
                            modifier = Modifier.weight(1f)
                        )
                        GameMiniChip(
                            title = "完全不显示",
                            isSelected = selectedBubbleMode == BubbleDisplayMode.HIDDEN,
                            activeColor = Color(0xFF00B0FF),
                            onClick = { selectedBubbleMode = BubbleDisplayMode.HIDDEN },
                            modifier = Modifier.weight(1f)
                        )
                    }
                    Text(
                        text = when (selectedBubbleMode) {
                            BubbleDisplayMode.PERSISTENT -> "• 常驻模式: 完整保留对白记录，方便随时回看"
                            BubbleDisplayMode.AUTO_FADE_OUT -> "• 5秒淡出: 播放结束5秒后自动隐去，视野干净不挡风景"
                            BubbleDisplayMode.HIDDEN -> "• 纯净模式: 零文字遮挡，完全凭借${partnerName}的神态动作与萌音交流"
                        },
                        color = Color(0xFF6B587B),
                        fontSize = 10.sp,
                        lineHeight = 14.sp
                    )
                }

                // 2.5 画面显示开关：方位提示 / 状态引导 / 附近名牌
                SectionContainer(
                    icon = Icons.Filled.Visibility,
                    title = "画面显示与沉浸",
                    sectionBg = sectionBg,
                    borderColor = borderColor
                ) {
                    DisplayToggleRow(
                        title = "出画方位提示",
                        subtitle = "伙伴被移出视野时，在屏幕正中央显示方向箭头与距离",
                        checked = currentShowDirectionHint,
                        onCheckedChange = onToggleDirectionHint
                    )
                    DisplayToggleRow(
                        title = "状态引导提示",
                        subtitle = "扫描平面 / 轻触召唤 / 追踪丢失等顶部提示胶囊",
                        checked = currentShowGuideHints,
                        onCheckedChange = onToggleGuideHints
                    )
                    DisplayToggleRow(
                        title = "附近替身名牌",
                        subtitle = "同房间伙伴的名字、距离与互动入口",
                        checked = currentShowNearbyTags,
                        onCheckedChange = onToggleNearbyTags
                    )
                    DisplayToggleRow(
                        title = "长按震动反馈",
                        subtitle = "长按模型进入拖动时轻震一下，不需要可关闭",
                        checked = currentLongPressHaptic,
                        onCheckedChange = onToggleLongPressHaptic
                    )
                    Text(
                        text = "• 主界面右侧「沉浸」一键隐藏全部 HUD；沉浸状态下右上角「退出沉浸」单击恢复。除这两个按钮外，点按/双击实景都不会切换沉浸。",
                        color = Color(0xFF6B587B),
                        fontSize = 10.sp,
                        lineHeight = 14.sp
                    )
                }

                // 3. 3D 手办动作演出预览（同时也是真机动作回归验证入口）
                SectionContainer(
                    icon = Icons.Filled.AutoAwesome,
                    title = "3D 动作演出预览",
                    sectionBg = sectionBg,
                    borderColor = borderColor
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Text(
                            text = "点右侧「收起观赏」会关掉设置面板直接看手办；主界面左下「动作」也能随时触发动作。",
                            color = Color(0xFF6B587B),
                            fontSize = 10.sp,
                            lineHeight = 14.sp,
                            modifier = Modifier.weight(1f)
                        )
                        Spacer(modifier = Modifier.width(6.dp))
                        GameMiniChip(
                            title = "收起观赏",
                            isSelected = false,
                            activeColor = Color(0xFFFF4E8E),
                            onClick = onDismiss,
                            horizontalPadding = 10.dp
                        )
                    }
                    val actionRows = listOf(
                        listOf(
                            "挥手" to ActionType.WAVE,
                            "点头" to ActionType.NOD,
                            "摇头" to ActionType.SHAKE_HEAD,
                            "鞠躬" to ActionType.BOW
                        ),
                        listOf(
                            "跳跃" to ActionType.JUMP,
                            "噘嘴" to ActionType.POUT,
                            "害羞" to ActionType.BLUSH,
                            "打哈欠" to ActionType.YAWN
                        ),
                        listOf(
                            "打瞌睡" to ActionType.SLEEP,
                            "得意" to ActionType.SMUG,
                            "待机" to ActionType.IDLE
                        )
                    )
                    for (row in actionRows) {
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(6.dp)
                        ) {
                            for ((label, action) in row) {
                                GameMiniChip(
                                    title = label,
                                    isSelected = false,
                                    activeColor = Color(0xFF00B0FF),
                                    onClick = { onPreviewAction(action) },
                                    modifier = Modifier.weight(1f)
                                )
                            }
                        }
                    }
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        GameOptionChip(
                            title = "站立姿态",
                            subtitle = "站直在桌面",
                            isSelected = selectedStance == SkeletonStance.STANDING,
                            activeColor = Color(0xFF00B0FF),
                            onClick = {
                                selectedStance = SkeletonStance.STANDING
                                onStand()
                            },
                            modifier = Modifier.weight(1f)
                        )
                        GameOptionChip(
                            title = "桌沿垂腿坐",
                            subtitle = "坐在桌面边缘",
                            isSelected = selectedStance == SkeletonStance.SITTING,
                            activeColor = Color(0xFFE65100),
                            onClick = {
                                selectedStance = SkeletonStance.SITTING
                                onSit()
                            },
                            modifier = Modifier.weight(1f)
                        )
                    }
                }

                // 4. 后端 API 地址与连通性测试
                SectionContainer(
                    icon = Icons.Filled.Dns,
                    title = "情感中枢服务器地址",
                    sectionBg = sectionBg,
                    borderColor = borderColor
                ) {
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.SpaceBetween,
                        verticalAlignment = Alignment.CenterVertically
                    ) {
                        Row(
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(5.dp)
                        ) {
                            val effectiveOnline = serverProbeOk ?: isServerReachable
                            Box(
                                modifier = Modifier
                                    .size(8.dp)
                                    .clip(CircleShape)
                                    .background(if (effectiveOnline) Color(0xFF00C853) else Color(0xFF9E8EA8))
                            )
                            Text(
                                text = if (effectiveOnline) "服务在线" else "离线 / 端侧陪伴模式",
                                fontSize = 11.sp,
                                fontWeight = FontWeight.Bold,
                                color = if (effectiveOnline) Color(0xFF2E7D32) else Color(0xFF7A6888)
                            )
                        }
                        GameMiniChip(
                            title = if (isServerProbing) "探测中..." else "测试连接",
                            isSelected = false,
                            activeColor = Color(0xFF00B0FF),
                            onClick = {
                                if (!isServerProbing) {
                                    onTestServerConnection(serverInput, llmProvider, llmBaseUrl, llmApiKey, llmModel)
                                }
                            },
                            horizontalPadding = 10.dp
                        )
                    }

                    OutlinedTextField(
                        value = serverInput,
                        onValueChange = { serverInput = it },
                        textStyle = LocalTextStyle.current.copy(
                            color = borderColor,
                            fontSize = 12.sp,
                            fontWeight = FontWeight.Medium
                        ),
                        singleLine = true,
                        placeholder = { Text("例如 http://192.168.1.5:8000/", fontSize = 11.sp, color = Color(0xFF9E8EA8)) },
                        colors = OutlinedTextFieldDefaults.colors(
                            focusedContainerColor = Color.White,
                            unfocusedContainerColor = Color.White,
                            focusedBorderColor = Color(0xFFFF5277),
                            unfocusedBorderColor = borderColor.copy(alpha = 0.3f)
                        ),
                        shape = RoundedCornerShape(12.dp),
                        modifier = Modifier.fillMaxWidth()
                    )

                    serverProbeStatus?.let { probeMsg ->
                        Text(
                            text = probeMsg,
                            fontSize = 10.5.sp,
                            fontWeight = FontWeight.Medium,
                            lineHeight = 14.sp,
                            color = when (serverProbeOk) {
                                true -> Color(0xFF2E7D32)
                                false -> Color(0xFFC62828)
                                null -> Color(0xFF6B587B)
                            }
                        )
                    }
                }

                // 4.5 账号与余额（服务端计费闸门：登录且有余额才能用服务端大模型）
                SectionContainer(
                    icon = Icons.Filled.AccountCircle,
                    title = "账号与余额",
                    sectionBg = sectionBg,
                    borderColor = borderColor
                ) {
                    if (!isLoggedIn) {
                        Text(
                            text = "登录或注册服务端账号后可使用服务端大模型；余额不足时可用兑换码充值。在下方配置本机大模型则无需登录。",
                            fontSize = 10.sp,
                            color = Color(0xFF6B587B),
                            lineHeight = 14.sp
                        )
                        OutlinedTextField(
                            value = authUsernameInput,
                            onValueChange = { authUsernameInput = it },
                            label = { Text("用户名", fontSize = 10.sp) },
                            singleLine = true,
                            textStyle = LocalTextStyle.current.copy(fontSize = 11.sp),
                            colors = OutlinedTextFieldDefaults.colors(
                                focusedContainerColor = Color.White,
                                unfocusedContainerColor = Color.White
                            ),
                            shape = RoundedCornerShape(10.dp),
                            modifier = Modifier.fillMaxWidth()
                        )
                        OutlinedTextField(
                            value = authPassword,
                            onValueChange = { authPassword = it },
                            label = { Text("密码", fontSize = 10.sp) },
                            singleLine = true,
                            visualTransformation = if (showAuthPassword) VisualTransformation.None else PasswordVisualTransformation(),
                            trailingIcon = {
                                IconButton(onClick = { showAuthPassword = !showAuthPassword }) {
                                    Icon(
                                        imageVector = if (showAuthPassword) Icons.Filled.VisibilityOff else Icons.Filled.Visibility,
                                        contentDescription = if (showAuthPassword) "隐藏密码" else "显示密码",
                                        modifier = Modifier.size(18.dp)
                                    )
                                }
                            },
                            textStyle = LocalTextStyle.current.copy(fontSize = 11.sp),
                            colors = OutlinedTextFieldDefaults.colors(
                                focusedContainerColor = Color.White,
                                unfocusedContainerColor = Color.White
                            ),
                            shape = RoundedCornerShape(10.dp),
                            modifier = Modifier.fillMaxWidth()
                        )
                        OutlinedTextField(
                            value = inviteCodeInput,
                            onValueChange = { inviteCodeInput = it },
                            label = { Text("邀请码（可选）", fontSize = 10.sp) },
                            singleLine = true,
                            textStyle = LocalTextStyle.current.copy(fontSize = 11.sp),
                            colors = OutlinedTextFieldDefaults.colors(
                                focusedContainerColor = Color.White,
                                unfocusedContainerColor = Color.White
                            ),
                            shape = RoundedCornerShape(10.dp),
                            modifier = Modifier.fillMaxWidth()
                        )
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(6.dp)
                        ) {
                            GameMiniChip(
                                title = if (isAuthLoading) "登录中..." else "登录",
                                isSelected = false,
                                activeColor = Color(0xFF00B0FF),
                                onClick = { if (!isAuthLoading) onLogin(authUsernameInput, authPassword) },
                                modifier = Modifier.weight(1f)
                            )
                            GameMiniChip(
                                title = if (isAuthLoading) "注册中..." else "注册",
                                isSelected = false,
                                activeColor = Color(0xFFFF5277),
                                onClick = { if (!isAuthLoading) onRegister(authUsernameInput, authPassword, inviteCodeInput) },
                                modifier = Modifier.weight(1f)
                            )
                        }
                    } else {
                        Text(
                            text = "已登录：" + currentAuthUsername,
                            fontSize = 12.sp,
                            fontWeight = FontWeight.Bold,
                            color = borderColor
                        )
                        Text(
                            text = "余额：" + formatBalanceFen(currentBalanceFen) + "（今日调用 " + authTodayCalls + " 次 · 消耗 " + formatBalanceFen(authTodayCostFen) + "）",
                            fontSize = 11.sp,
                            color = Color(0xFF6B587B),
                            lineHeight = 14.sp
                        )
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp)
                        ) {
                            Text(
                                text = if (membershipActive) {
                                    "会员：" + (membershipExpiresAt?.take(10)?.let { "有效期至 $it" } ?: "已开通") +
                                        "（LLM 计费 " + (membershipDiscountPercent.coerceIn(1, 100) / 10) + " 折）"
                                } else {
                                    "会员：未开通"
                                },
                                fontSize = 11.sp,
                                fontWeight = FontWeight.Bold,
                                color = if (membershipActive) Color(0xFFB8860B) else Color(0xFF6B587B),
                                modifier = Modifier.weight(1f)
                            )
                            val vipPlan = membershipPlans.firstOrNull { it.id == "vip30" } ?: membershipPlans.firstOrNull()
                            GameMiniChip(
                                title = when {
                                    isMembershipLoading -> "开通中..."
                                    vipPlan == null -> "开通会员"
                                    membershipActive -> "续费 " + formatBalanceFen(vipPlan.priceFen)
                                    else -> "开通 " + formatBalanceFen(vipPlan.priceFen)
                                },
                                isSelected = membershipActive,
                                activeColor = Color(0xFFB8860B),
                                onClick = { if (!isMembershipLoading && vipPlan != null) showMembershipConfirm = true },
                                horizontalPadding = 10.dp
                            )
                        }
                        Text(
                            text = "邀请码",
                            fontSize = 11.sp,
                            fontWeight = FontWeight.Bold,
                            color = borderColor
                        )
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            verticalAlignment = Alignment.CenterVertically,
                            horizontalArrangement = Arrangement.spacedBy(6.dp)
                        ) {
                            SelectionContainer(modifier = Modifier.weight(1f)) {
                                Text(
                                    text = currentInviteCode.ifBlank { "暂未获取到邀请码" },
                                    fontSize = 13.sp,
                                    fontWeight = FontWeight.Bold,
                                    color = borderColor,
                                    maxLines = 1,
                                    overflow = TextOverflow.Ellipsis
                                )
                            }
                            GameMiniChip(
                                title = "复制",
                                isSelected = false,
                                activeColor = Color(0xFF7B61FF),
                                onClick = {
                                    val code = currentInviteCode.trim()
                                    if (code.isNotEmpty()) {
                                        val clipboard = clipboardContext.getSystemService(Context.CLIPBOARD_SERVICE) as? ClipboardManager
                                        clipboard?.setPrimaryClip(ClipData.newPlainText("邀请码", code))
                                        inviteCopied = true
                                    }
                                },
                                horizontalPadding = 10.dp
                            )
                        }
                        if (inviteCopied) {
                            Text(text = "已复制邀请码", fontSize = 10.sp, color = Color(0xFF2E7D32))
                        }
                        Text(
                            text = "邀请好友，双方得余额：把邀请码发给好友，好友注册时填写后，双方都能获得余额奖励。",
                            fontSize = 10.sp,
                            color = Color(0xFF6B587B),
                            lineHeight = 14.sp
                        )
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(6.dp)
                        ) {
                            GameMiniChip(
                                title = if (isCheckinLoading) "签到中..." else BillingLedgerPolicy.checkinButtonText(checkinCheckedInToday, checkinAmountFen, checkinStreak),
                                isSelected = checkinCheckedInToday,
                                activeColor = Color(0xFF00C853),
                                onClick = { if (!isCheckinLoading) onCheckin() },
                                modifier = Modifier.weight(1f)
                            )
                            GameMiniChip(
                                title = "账单",
                                isSelected = false,
                                activeColor = Color(0xFF00B0FF),
                                onClick = onOpenBilling,
                                modifier = Modifier.weight(1f)
                            )
                        }
                        OutlinedTextField(
                            value = redeemCodeInput,
                            onValueChange = { redeemCodeInput = it },
                            label = { Text("兑换码", fontSize = 10.sp) },
                            singleLine = true,
                            textStyle = LocalTextStyle.current.copy(fontSize = 11.sp),
                            colors = OutlinedTextFieldDefaults.colors(
                                focusedContainerColor = Color.White,
                                unfocusedContainerColor = Color.White
                            ),
                            shape = RoundedCornerShape(10.dp),
                            modifier = Modifier.fillMaxWidth()
                        )
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(6.dp)
                        ) {
                            GameMiniChip(
                                title = if (isAuthLoading) "兑换中..." else "兑换充值",
                                isSelected = false,
                                activeColor = Color(0xFF00C853),
                                onClick = { if (!isAuthLoading) onRedeem(redeemCodeInput) },
                                modifier = Modifier.weight(1f)
                            )
                            GameMiniChip(
                                title = "退出登录",
                                isSelected = false,
                                activeColor = Color(0xFFFF5277),
                                onClick = onLogout,
                                modifier = Modifier.weight(1f)
                            )
                        }
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(6.dp)
                        ) {
                            GameMiniChip(
                                title = "充值",
                                isSelected = false,
                                activeColor = Color(0xFFFF5277),
                                onClick = onOpenPay,
                                modifier = Modifier.weight(1f)
                            )
                            GameMiniChip(
                                title = if (showChangePassword) "收起修改密码" else "修改密码",
                                isSelected = showChangePassword,
                                activeColor = Color(0xFFFF9100),
                                onClick = { showChangePassword = !showChangePassword },
                                modifier = Modifier.weight(1f)
                            )
                        }
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(6.dp)
                        ) {
                            GameMiniChip(
                                title = "导出我的数据",
                                isSelected = false,
                                activeColor = Color(0xFF00B0FF),
                                onClick = onExportAccount,
                                modifier = Modifier.weight(1f)
                            )
                            GameMiniChip(
                                title = "注销账号",
                                isSelected = false,
                                activeColor = Color(0xFFFF5252),
                                onClick = { deleteAccountPassword = ""; deleteAccountConfirmForfeit = false; showDeleteAccount = true },
                                modifier = Modifier.weight(1f)
                            )
                        }
                        if (showChangePassword) {
                            OutlinedTextField(
                                value = oldPasswordInput,
                                onValueChange = { oldPasswordInput = it },
                                label = { Text("旧密码", fontSize = 10.sp) },
                                singleLine = true,
                                visualTransformation = if (showChangePasswordValues) VisualTransformation.None else PasswordVisualTransformation(),
                                trailingIcon = {
                                    IconButton(onClick = { showChangePasswordValues = !showChangePasswordValues }) {
                                        Icon(
                                            imageVector = if (showChangePasswordValues) Icons.Filled.VisibilityOff else Icons.Filled.Visibility,
                                            contentDescription = if (showChangePasswordValues) "隐藏密码" else "显示密码",
                                            modifier = Modifier.size(18.dp)
                                        )
                                    }
                                },
                                textStyle = LocalTextStyle.current.copy(fontSize = 11.sp),
                                colors = OutlinedTextFieldDefaults.colors(
                                    focusedContainerColor = Color.White,
                                    unfocusedContainerColor = Color.White
                                ),
                                shape = RoundedCornerShape(10.dp),
                                modifier = Modifier.fillMaxWidth()
                            )
                            OutlinedTextField(
                                value = newPasswordInput,
                                onValueChange = { newPasswordInput = it },
                                label = { Text("新密码", fontSize = 10.sp) },
                                singleLine = true,
                                visualTransformation = if (showChangePasswordValues) VisualTransformation.None else PasswordVisualTransformation(),
                                textStyle = LocalTextStyle.current.copy(fontSize = 11.sp),
                                colors = OutlinedTextFieldDefaults.colors(
                                    focusedContainerColor = Color.White,
                                    unfocusedContainerColor = Color.White
                                ),
                                shape = RoundedCornerShape(10.dp),
                                modifier = Modifier.fillMaxWidth()
                            )
                            OutlinedTextField(
                                value = confirmPasswordInput,
                                onValueChange = { confirmPasswordInput = it },
                                label = { Text("确认新密码", fontSize = 10.sp) },
                                singleLine = true,
                                visualTransformation = if (showChangePasswordValues) VisualTransformation.None else PasswordVisualTransformation(),
                                textStyle = LocalTextStyle.current.copy(fontSize = 11.sp),
                                colors = OutlinedTextFieldDefaults.colors(
                                    focusedContainerColor = Color.White,
                                    unfocusedContainerColor = Color.White
                                ),
                                shape = RoundedCornerShape(10.dp),
                                modifier = Modifier.fillMaxWidth()
                            )
                            passwordChangeError?.let { err ->
                                Text(
                                    text = err,
                                    fontSize = 11.sp,
                                    fontWeight = FontWeight.Bold,
                                    color = Color(0xFFC62828),
                                    lineHeight = 14.sp
                                )
                            }
                            GameMiniChip(
                                title = if (isAuthLoading) "修改中..." else "确认修改密码",
                                isSelected = false,
                                activeColor = Color(0xFFFF9100),
                                onClick = {
                                    passwordChangeError = when {
                                        oldPasswordInput.isEmpty() || newPasswordInput.isEmpty() || confirmPasswordInput.isEmpty() ->
                                            "请填写旧密码、新密码和确认密码"
                                        newPasswordInput != confirmPasswordInput -> "两次输入的新密码不一致"
                                        newPasswordInput == oldPasswordInput -> "新密码不能与旧密码相同"
                                        else -> null
                                    }
                                    if (passwordChangeError == null && !isAuthLoading) {
                                        onChangePassword(oldPasswordInput, newPasswordInput)
                                    }
                                },
                                modifier = Modifier.fillMaxWidth()
                            )
                        }
                    }
                    authMessage?.let { msg ->
                        Text(
                            text = msg,
                            fontSize = 11.sp,
                            fontWeight = FontWeight.Bold,
                            color = Color(0xFFC62828),
                            lineHeight = 14.sp
                        )
                    }
                    authSuccessMessage?.let { msg ->
                        Text(
                            text = msg,
                            fontSize = 11.sp,
                            fontWeight = FontWeight.Bold,
                            color = Color(0xFF2E7D32),
                            lineHeight = 14.sp
                        )
                    }
                }

                // 5. 大语言模型对话引擎配置 (LLM API)
                SectionContainer(
                    icon = Icons.Filled.Psychology,
                    title = "本机大模型（仅本机直连，不上传服务端）",
                    sectionBg = sectionBg,
                    borderColor = borderColor
                ) {
                    Text(
                        text = "系统内置时走服务端对话链路；选择 DeepSeek / OpenAI / Ollama 或自定义端点后，App 只用你填写的 Base URL、Key 与模型名直连该接口，密钥不会上传服务端。",
                        fontSize = 10.sp,
                        color = Color.Gray,
                        lineHeight = 14.sp
                    )

                    // 厂商预置选择（先判定是否 mock，避免残余 URL 导致双选中）
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        listOf("DeepSeek", "OpenAI", "Ollama", "系统内置").forEach { pName ->
                            val isSel = when (pName) {
                                "DeepSeek" -> llmProvider != "mock" && llmBaseUrl.contains("deepseek", ignoreCase = true)
                                "OpenAI" -> llmProvider != "mock" && llmBaseUrl.contains("openai", ignoreCase = true)
                                "Ollama" -> llmProvider == "ollama" || (llmProvider != "mock" && llmBaseUrl.contains("11434"))
                                else -> llmProvider == "mock"
                            }
                            GameMiniChip(
                                title = pName,
                                isSelected = isSel,
                                activeColor = Color(0xFF673AB7),
                                onClick = {
                                    when (pName) {
                                        "DeepSeek" -> {
                                            llmProvider = "openai"
                                            llmBaseUrl = "https://api.deepseek.com"
                                            llmModel = "deepseek-chat"
                                        }
                                        "OpenAI" -> {
                                            llmProvider = "openai"
                                            llmBaseUrl = "https://api.openai.com"
                                            llmModel = "gpt-4o-mini"
                                        }
                                        "Ollama" -> {
                                            llmProvider = "ollama"
                                            llmBaseUrl = "http://10.0.2.2:11434"
                                            llmModel = "qwen2.5:7b"
                                        }
                                        else -> {
                                            llmProvider = "mock"
                                            llmBaseUrl = ""
                                            llmModel = "builtin-heuristic"
                                        }
                                    }
                                },
                                modifier = Modifier.weight(1f)
                            )
                        }
                    }

                    if (llmProvider != "mock") {
                        // API 密钥输入（默认掩码遮罩 + 显隐切换）
                        OutlinedTextField(
                            value = llmApiKey,
                            onValueChange = { llmApiKey = it },
                            label = { Text("API Key 密钥", fontSize = 10.sp) },
                            singleLine = true,
                            visualTransformation = if (showLlmApiKey) VisualTransformation.None else PasswordVisualTransformation(),
                            trailingIcon = {
                                IconButton(onClick = { showLlmApiKey = !showLlmApiKey }) {
                                    Icon(
                                        imageVector = if (showLlmApiKey) Icons.Filled.VisibilityOff else Icons.Filled.Visibility,
                                        contentDescription = if (showLlmApiKey) "隐藏密钥" else "显示密钥",
                                        modifier = Modifier.size(18.dp)
                                    )
                                }
                            },
                            textStyle = LocalTextStyle.current.copy(fontSize = 11.sp),
                            colors = OutlinedTextFieldDefaults.colors(
                                focusedContainerColor = Color.White,
                                unfocusedContainerColor = Color.White
                            ),
                            shape = RoundedCornerShape(10.dp),
                            modifier = Modifier.fillMaxWidth()
                        )

                        // Base URL
                        OutlinedTextField(
                            value = llmBaseUrl,
                            onValueChange = { llmBaseUrl = it },
                            singleLine = true,
                            label = { Text("API 端点地址 (Base URL)", fontSize = 10.sp) },
                            textStyle = LocalTextStyle.current.copy(fontSize = 11.sp),
                            colors = OutlinedTextFieldDefaults.colors(
                                focusedContainerColor = Color.White,
                                unfocusedContainerColor = Color.White
                            ),
                            shape = RoundedCornerShape(10.dp),
                            modifier = Modifier.fillMaxWidth()
                        )

                        // 模型名称
                        OutlinedTextField(
                            value = llmModel,
                            onValueChange = { llmModel = it },
                            singleLine = true,
                            label = { Text("模型标识 (Model Name)", fontSize = 10.sp) },
                            textStyle = LocalTextStyle.current.copy(fontSize = 11.sp),
                            colors = OutlinedTextFieldDefaults.colors(
                                focusedContainerColor = Color.White,
                                unfocusedContainerColor = Color.White
                            ),
                            shape = RoundedCornerShape(10.dp),
                            modifier = Modifier.fillMaxWidth()
                        )
                    }
                }

                // 5. 语音识别 (ASR) 引擎配置
                SectionContainer(
                    icon = Icons.Filled.Mic,
                    title = "语音识别 (ASR) 引擎设置",
                    sectionBg = sectionBg,
                    borderColor = borderColor
                ) {
                    Text(
                        text = "选择语音识别服务商，支持 OpenAI Whisper 官方、Groq 极速转写或内置离线智能降级。",
                        fontSize = 11.sp,
                        color = Color(0xFF6E5E80),
                        lineHeight = 15.sp
                    )

                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(6.dp)
                    ) {
                        GameMiniChip(
                            title = "Whisper 官方",
                            isSelected = asrProvider == "whisper",
                            activeColor = Color(0xFF00B0FF),
                            onClick = {
                                asrProvider = "whisper"
                                asrBaseUrl = "https://api.openai.com/v1"
                                asrModel = "whisper-1"
                            },
                            modifier = Modifier.weight(1f)
                        )
                        GameMiniChip(
                            title = "Groq 极速",
                            isSelected = asrProvider == "groq",
                            activeColor = Color(0xFFFF9100),
                            onClick = {
                                asrProvider = "groq"
                                asrBaseUrl = "https://api.groq.com/openai/v1"
                                asrModel = "whisper-large-v3"
                            },
                            modifier = Modifier.weight(1f)
                        )
                        GameMiniChip(
                            title = "内置降级",
                            isSelected = asrProvider == "mock",
                            activeColor = Color(0xFF7B61FF),
                            onClick = {
                                asrProvider = "mock"
                                asrBaseUrl = ""
                                asrModel = "heuristic-mock"
                            },
                            modifier = Modifier.weight(1f)
                        )
                    }

                    if (asrProvider != "mock") {
                        OutlinedTextField(
                            value = asrBaseUrl,
                            onValueChange = { asrBaseUrl = it },
                            singleLine = true,
                            label = { Text("ASR API Base URL", fontSize = 10.sp) },
                            textStyle = LocalTextStyle.current.copy(fontSize = 11.sp),
                            colors = OutlinedTextFieldDefaults.colors(
                                focusedContainerColor = Color.White,
                                unfocusedContainerColor = Color.White
                            ),
                            shape = RoundedCornerShape(10.dp),
                            modifier = Modifier.fillMaxWidth()
                        )

                        OutlinedTextField(
                            value = asrApiKey,
                            onValueChange = { asrApiKey = it },
                            label = { Text("ASR API Key", fontSize = 10.sp) },
                            singleLine = true,
                            visualTransformation = if (showAsrApiKey) VisualTransformation.None else PasswordVisualTransformation(),
                            trailingIcon = {
                                IconButton(onClick = { showAsrApiKey = !showAsrApiKey }) {
                                    Icon(
                                        imageVector = if (showAsrApiKey) Icons.Filled.VisibilityOff else Icons.Filled.Visibility,
                                        contentDescription = if (showAsrApiKey) "隐藏密钥" else "显示密钥",
                                        modifier = Modifier.size(18.dp)
                                    )
                                }
                            },
                            textStyle = LocalTextStyle.current.copy(fontSize = 11.sp),
                            colors = OutlinedTextFieldDefaults.colors(
                                focusedContainerColor = Color.White,
                                unfocusedContainerColor = Color.White
                            ),
                            shape = RoundedCornerShape(10.dp),
                            modifier = Modifier.fillMaxWidth()
                        )

                        OutlinedTextField(
                            value = asrModel,
                            onValueChange = { asrModel = it },
                            singleLine = true,
                            label = { Text("ASR 模型标识 (Model Name)", fontSize = 10.sp) },
                            textStyle = LocalTextStyle.current.copy(fontSize = 11.sp),
                            colors = OutlinedTextFieldDefaults.colors(
                                focusedContainerColor = Color.White,
                                unfocusedContainerColor = Color.White
                            ),
                            shape = RoundedCornerShape(10.dp),
                            modifier = Modifier.fillMaxWidth()
                        )

                        Text(
                            text = "语音识别偏好语种",
                            fontSize = 10.sp,
                            color = Color(0xFF6E5E80),
                            fontWeight = FontWeight.Medium
                        )
                        Row(
                            modifier = Modifier.fillMaxWidth(),
                            horizontalArrangement = Arrangement.spacedBy(6.dp)
                        ) {
                            listOf("zh" to "中文", "ja" to "日语", "en" to "英文", "auto" to "自动").forEach { (langCode, label) ->
                                GameMiniChip(
                                    title = label,
                                    isSelected = asrLanguage == langCode || (langCode == "auto" && asrLanguage.isBlank()),
                                    activeColor = Color(0xFF00B0FF),
                                    onClick = { asrLanguage = langCode },
                                    modifier = Modifier.weight(1f)
                                )
                            }
                        }
                    }
                }

                // 6. 作品致谢：角色模型作者与来源（动态读取 assets/models/*.persona.json，满足署名要求）
                SectionContainer(
                    icon = Icons.Filled.Star,
                    title = "作品致谢",
                    sectionBg = sectionBg,
                    borderColor = borderColor
                ) {
                    Text(
                        text = "角色模型来自各自作者，署名与来源汇总见此处。",
                        color = Color(0xFF6B587B),
                        fontSize = 10.sp,
                        lineHeight = 14.sp
                    )
                    GameMiniChip(
                        title = "查看角色来源",
                        isSelected = false,
                        activeColor = Color(0xFF00B0FF),
                        onClick = { showModelCredits = true },
                        modifier = Modifier.fillMaxWidth()
                    )
                }

                // 底部按钮栏
                Text(
                    text = "连接与模型配置点此保存；对话方式、气泡、显示开关等改动即时生效。",
                    fontSize = 10.sp,
                    color = Color.Gray,
                    lineHeight = 14.sp,
                    modifier = Modifier.fillMaxWidth()
                )
                Spacer(modifier = Modifier.height(4.dp))
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.End,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    TextButton(
                        onClick = onDismiss,
                        modifier = Modifier
                            .heightIn(min = 44.dp)
                            .padding(end = 8.dp)
                    ) {
                        Text(text = "取消", color = Color(0xFF7A6B88), fontSize = 13.sp, fontWeight = FontWeight.Bold)
                    }
                    Button(
                        onClick = {
                            onSelectVoiceMode(selectedVoiceMode)
                            onSelectBubbleMode(selectedBubbleMode)
                            val applyHandler = onApplySettings
                            if (applyHandler != null) {
                                applyHandler(
                                    serverInput.trim(),
                                    llmProvider,
                                    llmBaseUrl.trim(),
                                    llmApiKey.trim(),
                                    llmModel.trim(),
                                    asrProvider,
                                    asrBaseUrl.trim(),
                                    asrApiKey.trim(),
                                    asrModel.trim(),
                                    asrLanguage
                                )
                            } else {
                                onUpdateServerUrl(serverInput.trim())
                                onUpdateLlmConfig(llmProvider, llmBaseUrl.trim(), llmApiKey.trim(), llmModel.trim())
                                onUpdateAsrConfig(asrProvider, asrBaseUrl.trim(), asrApiKey.trim(), asrModel.trim())
                            }
                            onDismiss()
                        },
                        colors = ButtonDefaults.buttonColors(
                            containerColor = Color(0xFFFF5277)
                        ),
                        shape = RoundedCornerShape(14.dp),
                        enabled = serverInput.trim().isNotEmpty(),
                        modifier = Modifier
                            .heightIn(min = 44.dp)
                            .border(1.8.dp, borderColor, RoundedCornerShape(14.dp))
                    ) {
                        Text(
                            text = "保存连接配置",
                            color = Color.White,
                            fontSize = 13.sp,
                            fontWeight = FontWeight.Black
                        )
                    }
                }
            }
            }
        }
    }

    if (showModelCredits) {
        ModelCreditsDialog(onDismiss = { showModelCredits = false })
    }

    if (showDeleteAccount) {
        AlertDialog(
            onDismissRequest = { showDeleteAccount = false },
            title = { Text("注销账号", fontWeight = FontWeight.Bold, color = Color(0xFFD32F2F)) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text("注销后将无法登录此账号，旧登录凭证立即失效，用户名与邀请码会被释放。", fontSize = 12.sp)
                    Text("注销后，该账号的长期记忆与各角色聊天历史将被删除且无法恢复；账单流水将去标识化保留用于对账。", fontSize = 11.sp, color = Color(0xFF6B587B))
                    Text("如账号仍有余额或未到期会员，注销将立即作废这些剩余权益。", fontSize = 11.sp, color = Color(0xFFD32F2F))
                    Row(verticalAlignment = Alignment.CenterVertically) {
                        Checkbox(
                            checked = deleteAccountConfirmForfeit,
                            onCheckedChange = { deleteAccountConfirmForfeit = it }
                        )
                        Text("我已知晓并同意放弃剩余余额与会员权益（如有）", fontSize = 11.sp, color = Color(0xFF6B587B))
                    }
                    OutlinedTextField(
                        value = deleteAccountPassword,
                        onValueChange = { deleteAccountPassword = it },
                        label = { Text("输入登录密码确认", fontSize = 11.sp) },
                        singleLine = true,
                        visualTransformation = PasswordVisualTransformation(),
                        modifier = Modifier.fillMaxWidth()
                    )
                }
            },
            confirmButton = {
                TextButton(
                    enabled = deleteAccountPassword.isNotBlank() && deleteAccountConfirmForfeit && !isAuthLoading,
                    onClick = { showDeleteAccount = false; onDeleteAccount(deleteAccountPassword, deleteAccountConfirmForfeit) }
                ) { Text("确认注销", color = Color(0xFFD32F2F), fontWeight = FontWeight.Bold) }
            },
            dismissButton = {
                TextButton(onClick = { showDeleteAccount = false }) { Text("取消") }
            }
        )
    }

    if (showMembershipConfirm) {
        val plan = membershipPlans.firstOrNull { it.id == "vip30" } ?: membershipPlans.firstOrNull()
        AlertDialog(
            onDismissRequest = { showMembershipConfirm = false },
            title = { Text(if (membershipActive) "续费会员月卡" else "开通会员月卡", fontWeight = FontWeight.Bold) },
            text = {
                Column(verticalArrangement = Arrangement.spacedBy(6.dp)) {
                    Text(
                        text = plan?.let { (if (membershipActive) "续费" else "开通") + it.label + "：" + formatBalanceFen(it.priceFen) + " / " + it.days + " 天" }
                            ?: "会员月卡：¥10.00 / 30 天",
                        fontSize = 13.sp,
                        fontWeight = FontWeight.Bold
                    )
                    (plan?.benefits ?: emptyList()).forEach { benefit ->
                        Text(text = "· " + benefit, fontSize = 12.sp)
                    }
                    Text(
                        text = if (membershipActive) "续费天数将叠加在当前到期时间之后。" else "开通后立即生效，外部 LLM 调用按会员价计费。",
                        fontSize = 11.sp,
                        color = Color(0xFF6B587B)
                    )
                }
            },
            confirmButton = {
                TextButton(onClick = {
                    showMembershipConfirm = false
                    plan?.let { onPurchaseMembership(it.id) }
                }) {
                    Text("确认支付 " + (plan?.let { formatBalanceFen(it.priceFen) } ?: "¥10.00"), color = Color(0xFFB8860B), fontWeight = FontWeight.Bold)
                }
            },
            dismissButton = {
                TextButton(onClick = { showMembershipConfirm = false }) { Text("取消") }
            }
        )
    }
}

@Composable
private fun SectionContainer(
    icon: ImageVector,
    title: String,
    sectionBg: Color,
    borderColor: Color,
    content: @Composable ColumnScope.() -> Unit
) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(16.dp))
            .background(sectionBg)
            .border(1.5.dp, borderColor.copy(alpha = 0.2f), RoundedCornerShape(16.dp))
            .padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp)
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Icon(
                imageVector = icon,
                contentDescription = null,
                tint = borderColor,
                modifier = Modifier.size(16.dp)
            )
            Spacer(modifier = Modifier.width(6.dp))
            Text(
                text = title,
                color = borderColor,
                fontSize = 13.sp,
                fontWeight = FontWeight.Bold
            )
        }
        content()
    }
}

@Composable
private fun GameOptionChip(
    title: String,
    subtitle: String,
    isSelected: Boolean,
    activeColor: Color,
    onClick: () -> Unit,
    modifier: Modifier = Modifier
) {
    val borderColor = Color(0xFF281C38)
    Box(
        modifier = modifier
            .heightIn(min = 44.dp)
            .clip(RoundedCornerShape(12.dp))
            .background(if (isSelected) activeColor else Color.White)
            .border(
                width = if (isSelected) 2.dp else 1.2.dp,
                color = if (isSelected) borderColor else borderColor.copy(alpha = 0.25f),
                shape = RoundedCornerShape(12.dp)
            )
            .clickable { onClick() }
            .padding(vertical = 8.dp, horizontal = 10.dp),
        contentAlignment = Alignment.Center
    ) {
        Column(horizontalAlignment = Alignment.CenterHorizontally) {
            Text(
                text = title,
                fontSize = 11.sp,
                fontWeight = FontWeight.Black,
                color = if (isSelected) Color.White else borderColor,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis
            )
            Text(
                text = subtitle,
                fontSize = 9.sp,
                fontWeight = FontWeight.Normal,
                color = if (isSelected) Color.White.copy(alpha = 0.9f) else Color(0xFF887A99),
                maxLines = 1,
                overflow = TextOverflow.Ellipsis
            )
        }
    }
}

@Composable
internal fun GameMiniChip(
    title: String,
    isSelected: Boolean,
    activeColor: Color,
    onClick: () -> Unit,
    modifier: Modifier = Modifier,
    horizontalPadding: androidx.compose.ui.unit.Dp = 2.dp
) {
    val borderColor = Color(0xFF281C38)
    Box(
        modifier = modifier
            .heightIn(min = 44.dp)
            .clip(RoundedCornerShape(10.dp))
            .background(if (isSelected) activeColor else Color.White)
            .border(
                width = if (isSelected) 1.8.dp else 1.2.dp,
                color = if (isSelected) borderColor else borderColor.copy(alpha = 0.25f),
                shape = RoundedCornerShape(10.dp)
            )
            .clickable { onClick() }
            .padding(horizontal = horizontalPadding, vertical = 8.dp),
        contentAlignment = Alignment.Center
    ) {
        Text(
            text = title,
            fontSize = 10.sp,
            fontWeight = if (isSelected) FontWeight.Black else FontWeight.Bold,
            color = if (isSelected) Color.White else Color(0xFF483A5A),
            maxLines = 1,
            overflow = TextOverflow.Ellipsis
        )
    }
}

/** 显示开关行：左侧标题+说明，右侧 Material3 Switch。 */
@Composable
private fun DisplayToggleRow(
    title: String,
    subtitle: String,
    checked: Boolean,
    onCheckedChange: (Boolean) -> Unit
) {
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .padding(vertical = 2.dp),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Column(modifier = Modifier.weight(1f)) {
            Text(
                text = title,
                color = Color(0xFF281C38),
                fontSize = 12.sp,
                fontWeight = FontWeight.Bold
            )
            Text(
                text = subtitle,
                color = Color(0xFF6B587B),
                fontSize = 10.sp,
                lineHeight = 13.sp
            )
        }
        Spacer(modifier = Modifier.width(8.dp))
        Switch(
            checked = checked,
            onCheckedChange = onCheckedChange,
            colors = SwitchDefaults.colors(
                checkedThumbColor = Color.White,
                checkedTrackColor = Color(0xFF7B61FF),
                uncheckedThumbColor = Color.White,
                uncheckedTrackColor = Color(0xFFB9AEC9)
            )
        )
    }
}

/**
 * 作品致谢弹窗：动态读取 assets/models 目录下的 persona.json 文件并逐行列出「名称 · 作者（版本）」。
 * 角色会持续增加，故不硬编码列表；将来接入需署名模型时在此处即可看到作者署名。
 */
@Composable
private fun ModelCreditsDialog(onDismiss: () -> Unit) {
    val context = LocalContext.current
    val credits = remember { loadPersonaCredits(context) }
    val borderColor = Color(0xFF281C38)
    val surfaceCream = Color(0xFFFFFDF9)

    Dialog(onDismissRequest = onDismiss) {
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .fillMaxHeight(0.85f)
                .clip(RoundedCornerShape(24.dp))
                .background(surfaceCream)
                .border(2.dp, borderColor, RoundedCornerShape(24.dp))
                .padding(20.dp)
        ) {
            Column(modifier = Modifier.fillMaxWidth()) {
                Row(
                    modifier = Modifier.fillMaxWidth(),
                    horizontalArrangement = Arrangement.SpaceBetween,
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Text(
                        text = "作品致谢",
                        color = borderColor,
                        fontSize = 17.sp,
                        fontWeight = FontWeight.Black
                    )
                    IconButton(
                        onClick = onDismiss,
                        modifier = Modifier.size(44.dp)
                    ) {
                        Box(
                            modifier = Modifier
                                .size(34.dp)
                                .clip(CircleShape)
                                .background(Color(0xFFFFE0E8))
                                .border(1.5.dp, borderColor, CircleShape),
                            contentAlignment = Alignment.Center
                        ) {
                            Icon(
                                imageVector = Icons.Default.Close,
                                contentDescription = "关闭",
                                tint = Color(0xFFFF5277),
                                modifier = Modifier.size(18.dp)
                            )
                        }
                    }
                }
                Spacer(modifier = Modifier.height(12.dp))
                Text(
                    text = "以下角色模型来自各自作者，按原许可证使用；CC0 模型可自由使用，需署名模型已在此列出",
                    color = Color(0xFF6B587B),
                    fontSize = 11.sp,
                    lineHeight = 16.sp
                )
                Spacer(modifier = Modifier.height(12.dp))
                Column(
                    modifier = Modifier
                        .weight(1f, fill = false)
                        .fillMaxWidth()
                        .verticalScroll(rememberScrollState()),
                    verticalArrangement = Arrangement.spacedBy(8.dp)
                ) {
                    if (credits.isEmpty()) {
                        Text(
                            text = "暂未读取到角色模型来源。",
                            color = Color(0xFF6B587B),
                            fontSize = 12.sp,
                            lineHeight = 17.sp
                        )
                    }
                    credits.forEach { credit ->
                        val authorDisplay = credit.author.ifBlank { "未知作者" }
                        val line = if (credit.version.isNotBlank()) {
                            "${credit.name} · $authorDisplay（${credit.version}）"
                        } else {
                            "${credit.name} · $authorDisplay"
                        }
                        Text(
                            text = line,
                            color = borderColor,
                            fontSize = 12.sp,
                            lineHeight = 17.sp
                        )
                    }
                }
            }
        }
    }
}

/** 动态读取 assets/models 下全部 *.persona.json 的署名信息，按 id 排序；单个文件失败时跳过该条。 */
private fun loadPersonaCredits(context: Context): List<PersonaCredit> =
    try {
        (context.assets.list("models") ?: emptyArray())
            .filter { it.endsWith(".persona.json") }
            .sorted()
            .mapNotNull { file ->
                try {
                    parsePersonaCredit(
                        context.assets.open("models/$file").bufferedReader().use { it.readText() }
                    )
                } catch (e: Exception) {
                    null
                }
            }
            .sortedBy { it.id }
    } catch (e: Exception) {
        emptyList()
    }
