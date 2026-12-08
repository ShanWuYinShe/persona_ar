package com.persona.ar.ui.components

import androidx.compose.foundation.ExperimentalFoundationApi
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.combinedClickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.foundation.text.KeyboardOptions
import androidx.compose.foundation.verticalScroll
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.Add
import androidx.compose.material.icons.filled.Check
import androidx.compose.material.icons.filled.Close
import androidx.compose.material.icons.filled.ContentCopy
import androidx.compose.material.icons.filled.Favorite
import androidx.compose.material.icons.filled.Groups
import androidx.compose.material.icons.filled.MoreVert
import androidx.compose.material.icons.filled.Person
import androidx.compose.material.icons.filled.PlayArrow
import androidx.compose.material.icons.filled.Warning
import androidx.compose.material3.*
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.vector.ImageVector
import androidx.compose.ui.platform.LocalClipboardManager
import androidx.compose.ui.text.AnnotatedString
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.input.KeyboardCapitalization
import androidx.compose.ui.text.input.KeyboardType
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import androidx.compose.ui.window.Dialog
import com.persona.ar.data.space.SpaceBattle
import com.persona.ar.data.space.SpaceBattleKind
import com.persona.ar.data.space.SpaceBattleMessage
import com.persona.ar.data.space.SpaceBattleRules
import com.persona.ar.data.space.SpaceInteractionKind
import com.persona.ar.data.space.SpaceMath
import com.persona.ar.data.space.SpaceParticipant
import com.persona.ar.ui.SpaceNeighborUi
import kotlinx.coroutines.delay
import java.util.Locale
import kotlin.math.abs
import kotlin.math.roundToInt

// 配色沿用全局卡通二游风格：深紫轮廓、奶白底、粉与青点缀
private val SpaceDeepPurple = Color(0xFF281C38)
private val SpaceCream = Color(0xFFFFFDF9)
private val SpacePink = Color(0xFFFF5277)
private val SpaceCyan = Color(0xFF00E5FF)
private val SpaceSectionBg = Color(0xFFFFF5EB)
private val SpaceMuted = Color(0xFF6B587B)

/**
 * 共享空间对话框的纯展示状态（不持有 ViewModel，全部由外部驱动）。
 *
 * @param calibrationStep 0=未开始 1=等待轻触 A 点 2=等待轻触 B 点 3=已提交
 */
data class SpaceDialogState(
    val roomCode: String? = null,
    val calibrated: Boolean = false,
    val isHost: Boolean = false,
    val selfCalibrated: Boolean = false,
    val waitingForPeer: Boolean = false,
    val calibrationStep: Int = 0,
    val participants: List<SpaceParticipant> = emptyList(),
    val selfId: String? = null,
    /** 当前对战状态；null 表示本房间还没开过战 */
    val battle: SpaceBattle? = null,
    /** 最近一条对战下行帧，用于展示谁命中了谁 */
    val battleLastEvent: SpaceBattleMessage? = null,
    /** 默认攻击目标：距离自己最近且仍存活的可见邻居 */
    val battleTarget: SpaceNeighborUi? = null,
    val lastInteractionText: String? = null,
    val errorText: String? = null,
    val isBusy: Boolean = false
)

/**
 * 共享空间对话框：创建/加入房间、展示空间码、双人校准引导、成员距离与方位、成员互动。
 * 使用 [Dialog] 承载，不在页面根节点叠全屏遮罩。
 */
@Composable
fun SpaceDialog(
    state: SpaceDialogState,
    onDismiss: () -> Unit,
    onCreateRoom: () -> Unit,
    onJoinRoom: (String) -> Unit,
    onLeaveRoom: () -> Unit,
    onStartCalibration: () -> Unit,
    onCancelCalibration: () -> Unit,
    onInteract: (String, String) -> Unit,
    onStartBattle: () -> Unit,
    onBattleAttack: (String) -> Unit,
    onBattleGuard: () -> Unit,
    onEndBattle: () -> Unit,
    modifier: Modifier = Modifier
) {
    Dialog(onDismissRequest = onDismiss) {
        Box(
            modifier = modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(20.dp))
                .background(SpaceCream)
                .border(2.dp, SpaceDeepPurple, RoundedCornerShape(20.dp))
                .padding(18.dp)
        ) {
            Column(
                modifier = Modifier
                    .fillMaxWidth()
                    .verticalScroll(rememberScrollState()),
                verticalArrangement = Arrangement.spacedBy(14.dp)
            ) {
                SpaceHeader(isBusy = state.isBusy, onDismiss = onDismiss)
                if (state.roomCode.isNullOrBlank()) {
                    SpaceLobbyContent(
                        state = state,
                        onCreateRoom = onCreateRoom,
                        onJoinRoom = onJoinRoom
                    )
                } else {
                    SpaceRoomContent(
                        state = state,
                        onStartCalibration = onStartCalibration,
                        onCancelCalibration = onCancelCalibration,
                        onInteract = onInteract,
                        onStartBattle = onStartBattle,
                        onBattleAttack = onBattleAttack,
                        onBattleGuard = onBattleGuard,
                        onEndBattle = onEndBattle,
                        onLeaveRoom = onLeaveRoom,
                        onDismiss = onDismiss
                    )
                }
            }
        }
    }
}

@Composable
private fun SpaceHeader(isBusy: Boolean, onDismiss: () -> Unit) {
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
                    .background(SpaceCyan)
                    .border(1.5.dp, SpaceDeepPurple, CircleShape),
                contentAlignment = Alignment.Center
            ) {
                Icon(
                    imageVector = Icons.Filled.Groups,
                    contentDescription = null,
                    tint = SpaceDeepPurple,
                    modifier = Modifier.size(18.dp)
                )
            }
            Spacer(modifier = Modifier.width(10.dp))
            Text(
                text = "共享空间",
                color = SpaceDeepPurple,
                fontSize = 17.sp,
                fontWeight = FontWeight.Black
            )
            if (isBusy) {
                Spacer(modifier = Modifier.width(8.dp))
                CircularProgressIndicator(
                    modifier = Modifier.size(16.dp),
                    color = SpacePink,
                    strokeWidth = 2.dp
                )
            }
        }
        IconButton(onClick = onDismiss, modifier = Modifier.size(44.dp)) {
            Box(
                modifier = Modifier
                    .size(34.dp)
                    .clip(CircleShape)
                    .background(Color(0xFFFFE0E8))
                    .border(1.5.dp, SpaceDeepPurple, CircleShape),
                contentAlignment = Alignment.Center
            ) {
                Icon(
                    imageVector = Icons.Filled.Close,
                    contentDescription = "关闭共享空间",
                    tint = SpacePink,
                    modifier = Modifier.size(18.dp)
                )
            }
        }
    }
}

@Composable
private fun SpaceLobbyContent(
    state: SpaceDialogState,
    onCreateRoom: () -> Unit,
    onJoinRoom: (String) -> Unit
) {
    var joinCode by remember { mutableStateOf("") }

    Text(
        text = "和好友围坐同一张桌子时，创建或加入同一个共享空间，就能看到彼此的位置与朝向，并互相挥手、比心、打招呼。",
        color = SpaceMuted,
        fontSize = 11.sp,
        lineHeight = 16.sp
    )

    Button(
        onClick = onCreateRoom,
        enabled = !state.isBusy,
        modifier = Modifier
            .fillMaxWidth()
            .heightIn(min = 48.dp)
            .border(1.8.dp, SpaceDeepPurple, RoundedCornerShape(14.dp)),
        colors = ButtonDefaults.buttonColors(containerColor = SpacePink),
        shape = RoundedCornerShape(14.dp)
    ) {
        Icon(
            imageVector = Icons.Filled.Add,
            contentDescription = null,
            tint = Color.White,
            modifier = Modifier.size(18.dp)
        )
        Spacer(modifier = Modifier.width(6.dp))
        Text(
            text = "创建共享空间",
            color = Color.White,
            fontSize = 14.sp,
            fontWeight = FontWeight.Black
        )
    }

    SpaceSection(title = "加入好友的空间", icon = Icons.Filled.Person) {
        Text(
            text = "输入好友发来的 6 位空间码",
            color = SpaceMuted,
            fontSize = 10.sp
        )
        OutlinedTextField(
            value = joinCode,
            onValueChange = { raw ->
                joinCode = raw.filter { it.isLetterOrDigit() }.uppercase().take(6)
            },
            singleLine = true,
            placeholder = {
                Text(
                    text = "例如 A7K2Q9",
                    color = Color(0xFF9E8EA8),
                    fontSize = 12.sp
                )
            },
            textStyle = LocalTextStyle.current.copy(
                color = SpaceDeepPurple,
                fontSize = 15.sp,
                fontWeight = FontWeight.Bold,
                letterSpacing = 2.sp
            ),
            keyboardOptions = KeyboardOptions(
                capitalization = KeyboardCapitalization.Characters,
                keyboardType = KeyboardType.Ascii
            ),
            colors = OutlinedTextFieldDefaults.colors(
                focusedContainerColor = Color.White,
                unfocusedContainerColor = Color.White,
                focusedBorderColor = SpacePink,
                unfocusedBorderColor = SpaceDeepPurple.copy(alpha = 0.3f)
            ),
            shape = RoundedCornerShape(12.dp),
            modifier = Modifier.fillMaxWidth()
        )
        Button(
            onClick = { onJoinRoom(joinCode) },
            enabled = joinCode.length == 6 && !state.isBusy,
            modifier = Modifier
                .fillMaxWidth()
                .heightIn(min = 44.dp)
                .border(1.5.dp, SpaceDeepPurple.copy(alpha = 0.25f), RoundedCornerShape(12.dp)),
            colors = ButtonDefaults.buttonColors(
                containerColor = SpaceCyan,
                disabledContainerColor = Color(0xFFE6E0EC)
            ),
            shape = RoundedCornerShape(12.dp)
        ) {
            Text(
                text = "加入空间",
                color = if (joinCode.length == 6) SpaceDeepPurple else Color(0xFF9E8EA8),
                fontSize = 13.sp,
                fontWeight = FontWeight.Black
            )
        }
    }

    SpaceStatusMessages(state)
}

@Composable
private fun SpaceRoomContent(
    state: SpaceDialogState,
    onStartCalibration: () -> Unit,
    onCancelCalibration: () -> Unit,
    onInteract: (String, String) -> Unit,
    onStartBattle: () -> Unit,
    onBattleAttack: (String) -> Unit,
    onBattleGuard: () -> Unit,
    onEndBattle: () -> Unit,
    onLeaveRoom: () -> Unit,
    onDismiss: () -> Unit
) {
    val roomCode = state.roomCode ?: return

    SpaceCodeCard(roomCode = roomCode, isBusy = state.isBusy)
    SpaceCalibrationSection(
        state = state,
        onStartCalibration = onStartCalibration,
        onCancelCalibration = onCancelCalibration
    )
    SpaceMembersSection(state = state, onInteract = onInteract)
    SpaceBattleSection(
        state = state,
        onStartBattle = onStartBattle,
        onBattleAttack = onBattleAttack,
        onBattleGuard = onBattleGuard,
        onEndBattle = onEndBattle
    )

    SpaceStatusMessages(state)

    Row(
        modifier = Modifier.fillMaxWidth(),
        horizontalArrangement = Arrangement.End,
        verticalAlignment = Alignment.CenterVertically
    ) {
        TextButton(
            onClick = onLeaveRoom,
            enabled = !state.isBusy,
            modifier = Modifier
                .heightIn(min = 44.dp)
                .padding(end = 8.dp)
        ) {
            Text(
                text = "离开空间",
                color = SpacePink,
                fontSize = 13.sp,
                fontWeight = FontWeight.Bold
            )
        }
        Button(
            onClick = onDismiss,
            colors = ButtonDefaults.buttonColors(containerColor = SpacePink),
            shape = RoundedCornerShape(14.dp),
            modifier = Modifier
                .heightIn(min = 44.dp)
                .border(1.8.dp, SpaceDeepPurple, RoundedCornerShape(14.dp))
        ) {
            Text(
                text = "关闭",
                color = Color.White,
                fontSize = 13.sp,
                fontWeight = FontWeight.Black
            )
        }
    }
}

@OptIn(ExperimentalFoundationApi::class)
@Composable
private fun SpaceCodeCard(roomCode: String, isBusy: Boolean) {
    val clipboard = LocalClipboardManager.current
    var copied by remember { mutableStateOf(false) }
    val copyCode = {
        clipboard.setText(AnnotatedString(roomCode))
        copied = true
    }
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(16.dp))
            .background(SpaceDeepPurple)
            .combinedClickable(
                enabled = !isBusy,
                onClick = copyCode,
                onLongClick = copyCode
            )
            .padding(horizontal = 16.dp, vertical = 14.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp)
    ) {
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.SpaceBetween,
            verticalAlignment = Alignment.CenterVertically
        ) {
            Text(
                text = "空间码",
                color = SpaceCream.copy(alpha = 0.75f),
                fontSize = 10.sp,
                fontWeight = FontWeight.Bold
            )
            Icon(
                imageVector = Icons.Filled.ContentCopy,
                contentDescription = "复制空间码",
                tint = SpaceCyan,
                modifier = Modifier.size(18.dp)
            )
        }
        Text(
            text = roomCode.chunked(1).joinToString(" "),
            color = SpaceCyan,
            fontSize = 26.sp,
            fontWeight = FontWeight.Black,
            letterSpacing = 2.sp
        )
        Text(
            text = if (copied) "已复制到剪贴板，发给好友即可加入" else "点击或长按复制，发给好友即可加入",
            color = SpaceCream.copy(alpha = 0.85f),
            fontSize = 10.sp
        )
    }
}

@Composable
private fun SpaceCalibrationSection(
    state: SpaceDialogState,
    onStartCalibration: () -> Unit,
    onCancelCalibration: () -> Unit
) {
    SpaceSection(title = "双人校准", icon = Icons.Filled.Check) {
        Text(
            text = "在地面/桌面上放置两个相距≥15cm 的固定参照点，先由房主依次轻触 A、B，再由其他人轻触相同两点。",
            color = SpaceMuted,
            fontSize = 10.sp,
            lineHeight = 15.sp
        )
        Text(
            text = if (state.isHost) {
                "你是房主：请先完成 A、B 两点校准，其他人再跟进。"
            } else {
                "你是访客：等房主完成校准后，再依次轻触同一对参照点。"
            },
            color = if (state.isHost) SpacePink else SpaceMuted,
            fontSize = 10.sp,
            fontWeight = FontWeight.Bold
        )
        Row(verticalAlignment = Alignment.CenterVertically) {
            Box(
                modifier = Modifier
                    .size(8.dp)
                    .clip(CircleShape)
                    .background(calibrationStatusColor(state))
            )
            Spacer(modifier = Modifier.width(6.dp))
            Text(
                text = calibrationStatusText(state),
                color = calibrationStatusColor(state),
                fontSize = 10.5.sp,
                fontWeight = FontWeight.Bold,
                modifier = Modifier.weight(1f)
            )
        }
        Row(
            modifier = Modifier.fillMaxWidth(),
            horizontalArrangement = Arrangement.spacedBy(8.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            Button(
                onClick = onStartCalibration,
                enabled = !state.isBusy,
                colors = ButtonDefaults.buttonColors(containerColor = SpacePink),
                shape = RoundedCornerShape(12.dp),
                modifier = Modifier.heightIn(min = 44.dp)
            ) {
                Text(
                    text = if (state.calibrationStep == 0) "开始校准" else "重新校准",
                    color = Color.White,
                    fontSize = 12.sp,
                    fontWeight = FontWeight.Black
                )
            }
            if (state.calibrationStep > 0 || state.selfCalibrated) {
                TextButton(
                    onClick = onCancelCalibration,
                    enabled = !state.isBusy,
                    modifier = Modifier.heightIn(min = 44.dp)
                ) {
                    Text(
                        text = "取消校准",
                        color = SpaceMuted,
                        fontSize = 12.sp,
                        fontWeight = FontWeight.Bold
                    )
                }
            }
        }
    }
}

private fun calibrationStatusText(state: SpaceDialogState): String = when {
    state.calibrated -> "双方校准完成，已可精确同步位置与朝向"
    state.calibrationStep == 1 -> "请轻触地面/桌面上的 A 点（第一个固定参照点）"
    state.calibrationStep == 2 -> "请再轻触 B 点（与 A 点相距至少 15cm）"
    state.waitingForPeer || state.calibrationStep == 3 -> "校准点已提交，等待对方轻触同一对参照点"
    state.selfCalibrated -> "校准点已提交，等待对方完成校准"
    else -> "尚未校准，成员位置暂按房间坐标估算"
}

private fun calibrationStatusColor(state: SpaceDialogState): Color = when {
    state.calibrated -> Color(0xFF2E7D32)
    state.calibrationStep == 1 || state.calibrationStep == 2 -> SpacePink
    state.waitingForPeer || state.calibrationStep == 3 || state.selfCalibrated -> Color(0xFFE65100)
    else -> SpaceMuted
}

@Composable
private fun SpaceMembersSection(
    state: SpaceDialogState,
    onInteract: (String, String) -> Unit
) {
    SpaceSection(title = "房间成员（${state.participants.size}）", icon = Icons.Filled.Person) {
        if (state.participants.isEmpty()) {
            Text(
                text = "等待成员加入…",
                color = SpaceMuted,
                fontSize = 11.sp
            )
        } else {
            if (!state.calibrated) {
                Text(
                    text = "校准后可见精确距离",
                    color = Color(0xFFE65100),
                    fontSize = 10.sp,
                    fontWeight = FontWeight.Bold
                )
            }
            for (participant in state.participants) {
                SpaceMemberRow(
                    participant = participant,
                    calibrated = state.calibrated,
                    isBusy = state.isBusy,
                    onInteract = onInteract
                )
            }
        }
    }
}

@Composable
private fun SpaceMemberRow(
    participant: SpaceParticipant,
    calibrated: Boolean,
    isBusy: Boolean,
    onInteract: (String, String) -> Unit
) {
    var menuExpanded by remember(participant.id) { mutableStateOf(false) }

    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(12.dp))
            .background(Color.White)
            .border(1.2.dp, SpaceDeepPurple.copy(alpha = 0.18f), RoundedCornerShape(12.dp))
            .padding(10.dp),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Box(
            modifier = Modifier
                .size(32.dp)
                .clip(CircleShape)
                .background(if (participant.isHost) SpacePink else SpaceCyan),
            contentAlignment = Alignment.Center
        ) {
            Text(
                text = participant.displayName.take(1).ifBlank { "?" },
                color = if (participant.isHost) Color.White else SpaceDeepPurple,
                fontSize = 13.sp,
                fontWeight = FontWeight.Black
            )
        }
        Spacer(modifier = Modifier.width(8.dp))
        Column(
            modifier = Modifier.weight(1f),
            verticalArrangement = Arrangement.spacedBy(2.dp)
        ) {
            Row(verticalAlignment = Alignment.CenterVertically) {
                Text(
                    text = participant.displayName,
                    color = SpaceDeepPurple,
                    fontSize = 12.sp,
                    fontWeight = FontWeight.Black,
                    maxLines = 1,
                    overflow = TextOverflow.Ellipsis,
                    modifier = Modifier.weight(1f, fill = false)
                )
                Spacer(modifier = Modifier.width(5.dp))
                SpaceRoleBadge(isHost = participant.isHost)
                Spacer(modifier = Modifier.width(5.dp))
                Box(
                    modifier = Modifier
                        .size(6.dp)
                        .clip(CircleShape)
                        .background(if (participant.online) Color(0xFF00C853) else Color(0xFFBDBDBD))
                )
            }
            Text(
                text = memberMetaText(participant, calibrated),
                color = SpaceMuted,
                fontSize = 10.sp,
                maxLines = 2,
                overflow = TextOverflow.Ellipsis
            )
        }
        Spacer(modifier = Modifier.width(6.dp))
        Box {
            Row(
                modifier = Modifier
                    .heightIn(min = 44.dp)
                    .clip(RoundedCornerShape(10.dp))
                    .background(if (menuExpanded) SpaceDeepPurple else Color.White)
                    .border(1.5.dp, SpaceDeepPurple, RoundedCornerShape(10.dp))
                    .clickable(enabled = !isBusy) { menuExpanded = true }
                    .padding(horizontal = 8.dp, vertical = 6.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Text(
                    text = "互动",
                    color = if (menuExpanded) SpaceCream else SpaceDeepPurple,
                    fontSize = 10.sp,
                    fontWeight = FontWeight.Black
                )
                Icon(
                    imageVector = Icons.Filled.MoreVert,
                    contentDescription = "与${participant.displayName}互动",
                    tint = if (menuExpanded) SpaceCream else SpaceDeepPurple,
                    modifier = Modifier.size(14.dp)
                )
            }
            DropdownMenu(
                expanded = menuExpanded,
                onDismissRequest = { menuExpanded = false }
            ) {
                DropdownMenuItem(
                    text = {
                        Text(
                            text = "挥手",
                            color = SpaceDeepPurple,
                            fontSize = 12.sp,
                            fontWeight = FontWeight.Bold
                        )
                    },
                    enabled = !isBusy,
                    onClick = {
                        menuExpanded = false
                        onInteract(participant.id, SpaceInteractionKind.WAVE)
                    }
                )
                DropdownMenuItem(
                    text = {
                        Text(
                            text = "比心",
                            color = SpaceDeepPurple,
                            fontSize = 12.sp,
                            fontWeight = FontWeight.Bold
                        )
                    },
                    enabled = !isBusy,
                    onClick = {
                        menuExpanded = false
                        onInteract(participant.id, SpaceInteractionKind.HEART)
                    }
                )
                DropdownMenuItem(
                    text = {
                        Text(
                            text = "打招呼",
                            color = SpaceDeepPurple,
                            fontSize = 12.sp,
                            fontWeight = FontWeight.Bold
                        )
                    },
                    enabled = !isBusy,
                    onClick = {
                        menuExpanded = false
                        onInteract(participant.id, SpaceInteractionKind.GREET)
                    }
                )
            }
        }
    }
}

/** 成员距离与方位文案：未校准时统一提示，校准后给出「1.2 m · 右前方 37°」 */
private fun memberMetaText(participant: SpaceParticipant, calibrated: Boolean): String {
    if (!calibrated) return "校准后可见精确距离"
    if (participant.distanceMeters <= 0.0) return "就在你身边"
    val distance = String.format(Locale.US, "%.1f m", participant.distanceMeters)
    val sector = spaceBearingSectorLabel(participant.bearingDegrees)
    val degrees = abs(participant.bearingDegrees).roundToInt()
    return "$distance · $sector $degrees°"
}

/** 8 扇区方位词（bearing 正=右侧，[-180,180)） */
private fun spaceBearingSectorLabel(bearingDegrees: Double): String {
    val bearing = SpaceMath.wrapDegrees(bearingDegrees)
    return when {
        bearing >= -22.5 && bearing < 22.5 -> "正前方"
        bearing >= 22.5 && bearing < 67.5 -> "右前方"
        bearing >= 67.5 && bearing < 112.5 -> "正右方"
        bearing >= 112.5 && bearing < 157.5 -> "右后方"
        bearing >= 157.5 || bearing < -157.5 -> "正后方"
        bearing >= -157.5 && bearing < -112.5 -> "左后方"
        bearing >= -112.5 && bearing < -67.5 -> "正左方"
        else -> "左前方"
    }
}

@Composable
private fun SpaceRoleBadge(isHost: Boolean) {
    Box(
        modifier = Modifier
            .clip(RoundedCornerShape(6.dp))
            .background(if (isHost) SpacePink else SpaceCyan.copy(alpha = 0.25f))
            .padding(horizontal = 5.dp, vertical = 1.dp)
    ) {
        Text(
            text = if (isHost) "房主" else "访客",
            color = if (isHost) Color.White else SpaceDeepPurple,
            fontSize = 8.sp,
            fontWeight = FontWeight.Black
        )
    }
}

/**
 * 对战区块：未开战时房主可发起（单人自动进入练习模式）；进行中展示血条与攻击/格挡。
 *
 * 竞技模式展示全员血条、攻击最近邻居；练习模式展示训练木桩血条和固定打木桩的攻击按钮。
 * 伤害与胜负以服务端 battle 帧的全量 hps / dummy_hp 为准，本地只做展示与格挡按钮冷却。
 */
@Composable
private fun SpaceBattleSection(
    state: SpaceDialogState,
    onStartBattle: () -> Unit,
    onBattleAttack: (String) -> Unit,
    onBattleGuard: () -> Unit,
    onEndBattle: () -> Unit
) {
    val battle = state.battle
    val activeBattle = battle?.takeIf { it.active }
    val memberCount = state.participants.size

    SpaceSection(title = "对战", icon = Icons.Filled.Favorite) {
        if (activeBattle == null) {
            if (battle != null) {
                SpaceBattleResult(state = state, battle = battle)
            } else {
                Text(
                    text = if (memberCount < 2) {
                        "单人也能练习：攻击训练木桩造成 ${SpaceBattleRules.ATTACK_DAMAGE} 点伤害，木桩倒地后自动满血重置。"
                    } else {
                        "全员 ${SpaceBattleRules.MAX_HP} 血：攻击造成 ${SpaceBattleRules.ATTACK_DAMAGE} 点伤害，格挡 2 秒内伤害减半。"
                    },
                    color = SpaceMuted,
                    fontSize = 10.sp,
                    lineHeight = 15.sp
                )
            }
            if (state.isHost) {
                Button(
                    onClick = onStartBattle,
                    enabled = !state.isBusy,
                    modifier = Modifier
                        .fillMaxWidth()
                        .heightIn(min = 44.dp)
                        .border(1.5.dp, SpaceDeepPurple.copy(alpha = 0.25f), RoundedCornerShape(12.dp)),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = SpacePink,
                        disabledContainerColor = Color(0xFFE6E0EC)
                    ),
                    shape = RoundedCornerShape(12.dp)
                ) {
                    Icon(
                        imageVector = Icons.Filled.PlayArrow,
                        contentDescription = null,
                        tint = Color.White,
                        modifier = Modifier.size(18.dp)
                    )
                    Spacer(modifier = Modifier.width(6.dp))
                    Text(
                        text = spaceBattleStartLabel(memberCount = memberCount, battle = battle),
                        color = Color.White,
                        fontSize = 13.sp,
                        fontWeight = FontWeight.Black
                    )
                }
            } else {
                Text(
                    text = "等待房主发起对战或练习",
                    color = SpaceMuted,
                    fontSize = 10.sp,
                    fontWeight = FontWeight.Bold
                )
            }
            return@SpaceSection
        }

        if (activeBattle.practice) {
            Text(
                text = "训练模式（单人） · 攻击 ${SpaceBattleRules.ATTACK_DAMAGE} 伤害 · 木桩倒地后重置",
                color = SpacePink,
                fontSize = 10.sp,
                fontWeight = FontWeight.Bold
            )
            SpaceDummyHpRow(hp = activeBattle.dummyHp)
            SpaceBattleEventLine(state)
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Button(
                    onClick = { onBattleAttack("") },
                    enabled = !state.isBusy,
                    modifier = Modifier
                        .weight(1f)
                        .heightIn(min = 44.dp)
                        .border(1.5.dp, SpaceDeepPurple.copy(alpha = 0.25f), RoundedCornerShape(12.dp)),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = SpacePink,
                        disabledContainerColor = Color(0xFFE6E0EC)
                    ),
                    shape = RoundedCornerShape(12.dp)
                ) {
                    Text(
                        text = "攻击木桩",
                        color = Color.White,
                        fontSize = 12.sp,
                        fontWeight = FontWeight.Black
                    )
                }
                SpaceBattleGuardButton(
                    enabled = !state.isBusy,
                    battleStartedAt = activeBattle.startedAt,
                    onGuard = onBattleGuard,
                    modifier = Modifier.weight(0.7f)
                )
            }
            Text(
                text = "没有真人对手：攻击固定打向木桩，格挡可用于练习动作",
                color = SpaceMuted,
                fontSize = 9.5.sp
            )
            if (state.isHost) {
                TextButton(
                    onClick = onEndBattle,
                    enabled = !state.isBusy,
                    modifier = Modifier.heightIn(min = 44.dp)
                ) {
                    Text(
                        text = "结束练习",
                        color = SpacePink,
                        fontSize = 12.sp,
                        fontWeight = FontWeight.Bold
                    )
                }
            }
            return@SpaceSection
        }

        Text(
            text = "对战进行中 · 攻击 ${SpaceBattleRules.ATTACK_DAMAGE} 伤害 · 格挡 2 秒内伤害减半",
            color = SpacePink,
            fontSize = 10.sp,
            fontWeight = FontWeight.Bold
        )
        for (participant in state.participants) {
            SpaceBattleHpRow(
                participant = participant,
                hp = activeBattle.hps[participant.id] ?: 0,
                isSelf = participant.id == state.selfId
            )
        }
        SpaceBattleEventLine(state)

        val selfHp = state.selfId?.let { activeBattle.hps[it] } ?: 0
        if (selfHp > 0) {
            val target = state.battleTarget
            Row(
                modifier = Modifier.fillMaxWidth(),
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Button(
                    onClick = { target?.let { onBattleAttack(it.id) } },
                    enabled = !state.isBusy && target != null,
                    modifier = Modifier
                        .weight(1f)
                        .heightIn(min = 44.dp)
                        .border(1.5.dp, SpaceDeepPurple.copy(alpha = 0.25f), RoundedCornerShape(12.dp)),
                    colors = ButtonDefaults.buttonColors(
                        containerColor = SpacePink,
                        disabledContainerColor = Color(0xFFE6E0EC)
                    ),
                    shape = RoundedCornerShape(12.dp)
                ) {
                    Text(
                        text = if (target != null) "攻击 · ${target.displayName}" else "攻击",
                        color = Color.White,
                        fontSize = 12.sp,
                        fontWeight = FontWeight.Black,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                }
                SpaceBattleGuardButton(
                    enabled = !state.isBusy,
                    battleStartedAt = activeBattle.startedAt,
                    onGuard = onBattleGuard,
                    modifier = Modifier.weight(0.7f)
                )
            }
            Text(
                text = if (target != null) {
                    "攻击目标：最近的可见邻居 ${target.displayName}"
                } else {
                    "附近暂无可攻击的可见邻居，攻击不可用"
                },
                color = SpaceMuted,
                fontSize = 9.5.sp
            )
        } else {
            Text(
                text = "你已倒下，等待本局结束",
                color = Color(0xFFC62828),
                fontSize = 10.sp,
                fontWeight = FontWeight.Bold
            )
        }

        if (state.isHost) {
            TextButton(
                onClick = onEndBattle,
                enabled = !state.isBusy,
                modifier = Modifier.heightIn(min = 44.dp)
            ) {
                Text(
                    text = "结束对战",
                    color = SpacePink,
                    fontSize = 12.sp,
                    fontWeight = FontWeight.Bold
                )
            }
        }
    }
}

/** 开始按钮文案：单人房间固定为练习模式，2 人及以上才是竞技对战 */
private fun spaceBattleStartLabel(memberCount: Int, battle: SpaceBattle?): String = when {
    memberCount < 2 && battle == null -> "开始练习"
    memberCount < 2 -> "再练一局"
    battle == null -> "开始对战"
    else -> "再来一局"
}

/** 单名成员的血条：名字 + HP/100 + 血量条（自己带「你」标记，倒下置灰） */
@Composable
private fun SpaceBattleHpRow(
    participant: SpaceParticipant,
    hp: Int,
    isSelf: Boolean
) {
    SpaceHpBar(
        label = participant.displayName + (if (isSelf) "（你）" else ""),
        hp = hp
    )
}

/** 练习模式的训练木桩血条：木桩被击倒后服务端会重置为满血 */
@Composable
private fun SpaceDummyHpRow(hp: Int) {
    SpaceHpBar(label = "训练木桩", hp = hp)
}

/** 通用血条：名字 + HP/100 + 进度条，血量越低颜色越紧张 */
@Composable
private fun SpaceHpBar(label: String, hp: Int) {
    val percent = SpaceBattleRules.hpPercent(hp)
    val isDown = hp <= 0
    val barColor = when {
        isDown -> Color(0xFFBDBDBD)
        percent <= 25 -> Color(0xFFE53935)
        percent <= 50 -> Color(0xFFFB8C00)
        else -> Color(0xFF43A047)
    }
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(10.dp))
            .background(Color.White)
            .border(1.2.dp, SpaceDeepPurple.copy(alpha = 0.18f), RoundedCornerShape(10.dp))
            .padding(horizontal = 9.dp, vertical = 7.dp),
        verticalArrangement = Arrangement.spacedBy(4.dp)
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Text(
                text = label,
                color = if (isDown) SpaceMuted else SpaceDeepPurple,
                fontSize = 11.sp,
                fontWeight = FontWeight.Black,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis,
                modifier = Modifier.weight(1f)
            )
            Text(
                text = "$hp/${SpaceBattleRules.MAX_HP}",
                color = if (isDown) SpaceMuted else barColor,
                fontSize = 10.5.sp,
                fontWeight = FontWeight.Black
            )
        }
        Box(
            modifier = Modifier
                .fillMaxWidth()
                .height(8.dp)
                .clip(CircleShape)
                .background(Color(0xFFEDE7F3))
        ) {
            Box(
                modifier = Modifier
                    .fillMaxWidth(percent / 100f)
                    .fillMaxHeight()
                    .clip(CircleShape)
                    .background(barColor)
            )
        }
    }
}

/** 上一局结果：竞技展示胜者与终局血量，练习只展示「已结束」与木桩血量 */
@Composable
private fun SpaceBattleResult(state: SpaceDialogState, battle: SpaceBattle) {
    if (battle.practice) {
        Text(
            text = "本次单人练习已结束",
            color = SpacePink,
            fontSize = 12.sp,
            fontWeight = FontWeight.Black
        )
        SpaceDummyHpRow(hp = battle.dummyHp)
        return
    }
    val winnerName = when {
        battle.winnerId.isBlank() -> null
        battle.winnerId == state.selfId -> "你"
        else -> state.participants.firstOrNull { it.id == battle.winnerId }?.displayName ?: "未知成员"
    }
    Text(
        text = if (winnerName == null) "本局对战已结束" else "本局胜者：$winnerName",
        color = if (winnerName == "你") Color(0xFF2E7D32) else SpacePink,
        fontSize = 12.sp,
        fontWeight = FontWeight.Black
    )
    for (participant in state.participants) {
        SpaceBattleHpRow(
            participant = participant,
            hp = battle.hps[participant.id] ?: 0,
            isSelf = participant.id == state.selfId
        )
    }
}

/** 最近一条对战事件（谁命中了谁 / 谁倒下），给面板内的玩家即时反馈 */
@Composable
private fun SpaceBattleEventLine(state: SpaceDialogState) {
    val event = state.battleLastEvent ?: return
    val text = spaceBattleEventText(state, event) ?: return
    Row(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(10.dp))
            .background(SpaceCyan.copy(alpha = 0.18f))
            .padding(horizontal = 10.dp, vertical = 7.dp),
        verticalAlignment = Alignment.CenterVertically
    ) {
        Box(
            modifier = Modifier
                .size(6.dp)
                .clip(CircleShape)
                .background(SpaceCyan)
        )
        Spacer(modifier = Modifier.width(6.dp))
        Text(
            text = text,
            color = SpaceDeepPurple,
            fontSize = 10.sp,
            fontWeight = FontWeight.Bold
        )
    }
}

private fun spaceBattleEventText(state: SpaceDialogState, event: SpaceBattleMessage): String? {
    fun nameOf(id: String): String =
        if (id == state.selfId) "你" else state.participants.firstOrNull { it.id == id }?.displayName ?: "附近的人"
    val senderName = event.fromName.ifBlank { nameOf(event.fromId) }
    return when (event.kind) {
        SpaceBattleKind.STARTED ->
            if (event.practice) "$senderName 开始单人练习" else "$senderName 发起对战"
        SpaceBattleKind.GUARD ->
            if (event.fromId == state.selfId) "你进入格挡" else "$senderName 进入格挡"
        SpaceBattleKind.HIT ->
            if (event.practice) {
                "$senderName 命中训练木桩，-${event.damage}"
            } else {
                "$senderName 命中 ${nameOf(event.targetId)}，-${event.damage}"
            }
        SpaceBattleKind.DUMMY_DOWN -> "木桩被击倒 · 已重置"
        SpaceBattleKind.DOWN ->
            if (event.targetId == state.selfId) "你已倒下" else "${nameOf(event.targetId)} 倒下了"
        SpaceBattleKind.ENDED -> when {
            event.practice -> "单人练习已结束"
            event.winnerId.isBlank() -> "对战已结束"
            else -> "对战结束，胜者：${nameOf(event.winnerId)}"
        }
        else -> null
    }
}

/**
 * 格挡按钮：本地按 5s 冷却置灰（与服务端一致）。
 * 冷却状态按 battle.startedAt 重置，重开一局不会残留上一局的冷却。
 */
@Composable
private fun SpaceBattleGuardButton(
    enabled: Boolean,
    battleStartedAt: Long,
    onGuard: () -> Unit,
    modifier: Modifier = Modifier
) {
    var guardReadyAt by remember(battleStartedAt) { mutableStateOf(0L) }
    var nowMs by remember { mutableStateOf(System.currentTimeMillis()) }
    LaunchedEffect(guardReadyAt) {
        while (true) {
            val now = System.currentTimeMillis()
            nowMs = now
            if (now >= guardReadyAt) break
            delay(200L)
        }
    }
    val remainingMs = SpaceBattleRules.cooldownRemainingMs(nowMs, guardReadyAt)
    val coolingDown = remainingMs > 0L
    val remainingSeconds = ((remainingMs + 999L) / 1000L).toInt()
    Button(
        onClick = {
            nowMs = System.currentTimeMillis()
            guardReadyAt = nowMs + SpaceBattleRules.GUARD_COOLDOWN_MS
            onGuard()
        },
        enabled = enabled && !coolingDown,
        modifier = modifier
            .heightIn(min = 44.dp)
            .border(1.5.dp, SpaceDeepPurple.copy(alpha = 0.25f), RoundedCornerShape(12.dp)),
        colors = ButtonDefaults.buttonColors(
            containerColor = SpaceCyan,
            disabledContainerColor = Color(0xFFE6E0EC)
        ),
        shape = RoundedCornerShape(12.dp)
    ) {
        Text(
            text = if (coolingDown) "格挡 ${remainingSeconds}s" else "格挡",
            color = if (enabled && !coolingDown) SpaceDeepPurple else Color(0xFF9E8EA8),
            fontSize = 12.sp,
            fontWeight = FontWeight.Black,
            maxLines = 1
        )
    }
}

@Composable
private fun SpaceStatusMessages(state: SpaceDialogState) {
    state.lastInteractionText?.let { text ->
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(10.dp))
                .background(SpaceCyan.copy(alpha = 0.18f))
                .padding(horizontal = 10.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            Box(
                modifier = Modifier
                    .size(6.dp)
                    .clip(CircleShape)
                    .background(SpaceCyan)
            )
            Spacer(modifier = Modifier.width(6.dp))
            Text(
                text = text,
                color = SpaceDeepPurple,
                fontSize = 10.sp,
                fontWeight = FontWeight.Bold
            )
        }
    }
    state.errorText?.let { text ->
        Row(
            modifier = Modifier
                .fillMaxWidth()
                .clip(RoundedCornerShape(10.dp))
                .background(Color(0xFFFFE0E8))
                .padding(horizontal = 10.dp, vertical = 8.dp),
            verticalAlignment = Alignment.CenterVertically
        ) {
            Icon(
                imageVector = Icons.Filled.Warning,
                contentDescription = "错误",
                tint = SpacePink,
                modifier = Modifier.size(14.dp)
            )
            Spacer(modifier = Modifier.width(6.dp))
            Text(
                text = text,
                color = Color(0xFFC62828),
                fontSize = 10.sp,
                lineHeight = 14.sp
            )
        }
    }
}

@Composable
private fun SpaceSection(
    title: String,
    icon: ImageVector,
    content: @Composable ColumnScope.() -> Unit
) {
    Column(
        modifier = Modifier
            .fillMaxWidth()
            .clip(RoundedCornerShape(16.dp))
            .background(SpaceSectionBg)
            .border(1.5.dp, SpaceDeepPurple.copy(alpha = 0.2f), RoundedCornerShape(16.dp))
            .padding(12.dp),
        verticalArrangement = Arrangement.spacedBy(8.dp)
    ) {
        Row(verticalAlignment = Alignment.CenterVertically) {
            Icon(
                imageVector = icon,
                contentDescription = null,
                tint = SpaceDeepPurple,
                modifier = Modifier.size(16.dp)
            )
            Spacer(modifier = Modifier.width(6.dp))
            Text(
                text = title,
                color = SpaceDeepPurple,
                fontSize = 13.sp,
                fontWeight = FontWeight.Bold
            )
        }
        content()
    }
}
