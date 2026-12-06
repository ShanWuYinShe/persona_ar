package com.persona.ar.ui.components

import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.gestures.detectTapGestures
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Surface
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.remember
import androidx.compose.animation.core.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Rect
import androidx.compose.ui.geometry.RoundRect
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.persona.ar.ar.ARSpatialAnchor
import com.persona.ar.ar.SpatialMath3D
import com.persona.ar.character.skeleton.SkeletonStance
import com.persona.ar.data.model.ActionType
import com.persona.ar.data.space.SpaceMath
import com.persona.ar.data.space.SpaceStance
import com.persona.ar.data.space.SpaceTransform
import com.persona.ar.ui.SpaceNeighborUi
import kotlin.math.abs
import kotlin.math.roundToInt
import kotlin.math.sqrt

/**
 * 附近其他用户的「现实替身」：
 * - 房间坐标经本机 local→room 逆变换落回当前 AR 世界，脚点严格站在本机桌面平面上；
 * - 当前版本用 Compose Canvas 绘制全息替身（人物剪影 + 地面光晕 + 扫描线），
 *   与名牌共用同一套 world→screen 投影，保证「看到的位置」与「距离/方位」完全一致；
 * - 远端 3D GLB 多场景渲染在部分机型上 beginFrame 无法稳定呈现，先用全息替身保证共享世界可用，
 *   后续可在同一 Filament 场景内做多资产渲染升级。
 */
data class RemoteAvatarRenderUi(
    val id: String,
    val displayName: String,
    val personaId: String,
    val worldX: Float,
    val worldY: Float,
    val worldZ: Float,
    val yawDegrees: Float,
    val distanceMeters: Float,
    val bearingDegrees: Float,
    val stance: SkeletonStance,
    val action: ActionType,
    val actionStartedAtNanos: Long,
    val headNormX: Float,
    val headNormY: Float,
    val footNormX: Float,
    val footNormY: Float,
    val inView: Boolean
)

/** 模型资产默认 22cm 高（FigureScene.DEFAULT_FIGURE_HEIGHT_METERS），名牌按头顶上方一点投影。 */
private const val REMOTE_FIGURE_HEIGHT_METERS = 0.22f

private val SpaceCyan = Color(0xFF00E5FF)
private val SpacePink = Color(0xFFFF5277)
private val DeepPurple = Color(0xFF281C38)
private val Cream = Color(0xFFFFFDF9)

/**
 * 把房间坐标的附近成员换算成本机 AR 世界的可渲染替身列表（最近 [limit] 个）。
 * 未完成两点评分校准时返回空列表：宁可暂时看不到，也不把别人放到错误的位置。
 */
fun buildRemoteAvatarRenderList(
    anchor: ARSpatialAnchor,
    transform: SpaceTransform?,
    neighbors: List<SpaceNeighborUi>,
    limit: Int = 2
): List<RemoteAvatarRenderUi> {
    if (!anchor.isAnchored || !anchor.isWorldAnchored) return emptyList()
    val t = transform?.takeIf { it.valid } ?: return emptyList()
    val aspect = anchor.cameraAspect.coerceIn(0.30f, 2.20f)
    val right = floatArrayOf(anchor.cameraRightX, anchor.cameraRightY, anchor.cameraRightZ)
    val up = floatArrayOf(anchor.cameraUpX, anchor.cameraUpY, anchor.cameraUpZ)
    val forward = floatArrayOf(anchor.cameraForwardX, anchor.cameraForwardY, anchor.cameraForwardZ)
    val screen = FloatArray(3)
    val headScreen = FloatArray(3)
    return neighbors.asSequence()
        .filter { it.online && it.hasPose }
        .sortedBy { it.distanceMeters }
        .take(limit)
        .mapNotNull { neighbor ->
            val (localX, localZ, localYaw) = SpaceMath.roomToLocal(
                t, neighbor.roomX, neighbor.roomZ, neighbor.roomYaw
            )
            val wx = localX.toFloat()
            val wz = localZ.toFloat()
            val wy = anchor.worldAnchorY
            val headY = wy + REMOTE_FIGURE_HEIGHT_METERS * 1.02f
            val footVisible = SpatialMath3D.projectWorldToScreen(
                wx, wy, wz,
                anchor.cameraPosX, anchor.cameraPosY, anchor.cameraPosZ,
                right, up, forward,
                anchor.effectiveVerticalFovDegrees, aspect, screen
            )
            val headVisible = SpatialMath3D.projectWorldToScreen(
                wx, headY, wz,
                anchor.cameraPosX, anchor.cameraPosY, anchor.cameraPosZ,
                right, up, forward,
                anchor.effectiveVerticalFovDegrees, aspect, headScreen
            )
            val inView = footVisible || headVisible
            if (!inView) return@mapNotNull null

            val dx = wx - anchor.cameraPosX
            val dy = wy - anchor.cameraPosY
            val dz = wz - anchor.cameraPosZ
            val dist = sqrt(dx * dx + dy * dy + dz * dz).coerceIn(0.05f, 20f)
            val bearing = SpatialMath3D.computeAzimuthDeltaDegrees(
                wx, wy + REMOTE_FIGURE_HEIGHT_METERS * 0.5f, wz,
                anchor.cameraPosX, anchor.cameraPosY, anchor.cameraPosZ,
                right, forward
            )
            RemoteAvatarRenderUi(
                id = neighbor.id,
                displayName = neighbor.displayName,
                personaId = neighbor.personaId,
                worldX = wx,
                worldY = wy,
                worldZ = wz,
                yawDegrees = localYaw.toFloat(),
                distanceMeters = dist,
                bearingDegrees = bearing,
                stance = if (neighbor.stance == SpaceStance.SITTING) SkeletonStance.SITTING else SkeletonStance.STANDING,
                action = neighbor.action,
                actionStartedAtNanos = neighbor.actionStartedAtNanos,
                headNormX = headScreen[0].coerceIn(-0.2f, 1.2f),
                headNormY = headScreen[1].coerceIn(-0.2f, 1.2f),
                footNormX = screen[0].coerceIn(-0.2f, 1.2f),
                footNormY = screen[1].coerceIn(-0.2f, 1.2f),
                inView = inView
            )
        }
        .toList()
}

/** 远端替身全息层：纯 Canvas 绘制，不创建额外 Filament 场景，也不会拦截触摸。 */
@Composable
fun RemoteAvatarHolograms(
    avatars: List<RemoteAvatarRenderUi>,
    modifier: Modifier = Modifier
) {
    if (avatars.isEmpty()) return
    val transition = rememberInfiniteTransition(label = "remoteHologram")
    val bob by transition.animateFloat(
        initialValue = 0f,
        targetValue = 1f,
        animationSpec = infiniteRepeatable(
            animation = tween(1700, easing = FastOutSlowInEasing),
            repeatMode = RepeatMode.Reverse
        ),
        label = "remoteBob"
    )
    val scan by transition.animateFloat(
        initialValue = 0f,
        targetValue = 1f,
        animationSpec = infiniteRepeatable(tween(2600, easing = LinearEasing), RepeatMode.Restart),
        label = "remoteScan"
    )
    Canvas(modifier = modifier.fillMaxSize()) {
        avatars.filter { it.inView }.forEach { avatar ->
            val cx = size.width * avatar.footNormX
            val cy = size.height * avatar.footNormY
            val height = (430f * (0.65f / avatar.distanceMeters)).coerceIn(90f, 380f)
            val topY = cy - height * 0.96f - bob * 5f
            drawRemoteHologram(
                centerX = cx,
                topY = topY,
                height = height,
                accent = personaAccent(avatar.personaId),
                scan = scan
            )
        }
    }
}

private fun personaAccent(personaId: String): Color = when (personaId) {
    "luna" -> Color(0xFFDCE3FF)
    "airi" -> Color(0xFFFFB3D9)
    "cyber_k" -> Color(0xFF58F0FF)
    else -> Color(0xFF9BE8FF)
}

private fun DrawScope.drawRemoteHologram(
    centerX: Float,
    topY: Float,
    height: Float,
    accent: Color,
    scan: Float
) {
    val h = height
    val headR = h * 0.095f
    val headCy = topY + headR
    val bodyTop = topY + headR * 1.9f
    val bodyBottom = topY + h * 0.66f
    val bodyHalfW = h * 0.115f
    val footY = topY + h

    // 脚下全息光圈：与真实世界脚点严格对齐
    drawOval(
        color = accent.copy(alpha = 0.16f),
        topLeft = Offset(centerX - h * 0.22f, footY - h * 0.045f),
        size = Size(h * 0.44f, h * 0.09f)
    )
    drawOval(
        color = accent.copy(alpha = 0.80f),
        topLeft = Offset(centerX - h * 0.20f, footY - h * 0.04f),
        size = Size(h * 0.40f, h * 0.08f),
        style = Stroke(width = 1.8f)
    )

    // 身体/裙摆
    val bodyPath = Path().apply {
        addRoundRect(
            RoundRect(
                rect = Rect(
                    left = centerX - bodyHalfW,
                    top = bodyTop,
                    right = centerX + bodyHalfW,
                    bottom = bodyBottom
                ),
                radiusX = bodyHalfW * 0.55f,
                radiusY = bodyHalfW * 0.55f
            )
        )
    }
    drawPath(
        path = bodyPath,
        brush = Brush.verticalGradient(
            colors = listOf(accent.copy(alpha = 0.72f), accent.copy(alpha = 0.38f)),
            startY = bodyTop,
            endY = bodyBottom
        )
    )

    // 双腿
    val legTop = bodyBottom - h * 0.02f
    val legSpread = bodyHalfW * 0.55f
    drawLine(accent.copy(alpha = 0.55f), Offset(centerX - legSpread, legTop), Offset(centerX - legSpread * 1.1f, footY), strokeWidth = h * 0.035f, cap = StrokeCap.Round)
    drawLine(accent.copy(alpha = 0.55f), Offset(centerX + legSpread, legTop), Offset(centerX + legSpread * 1.1f, footY), strokeWidth = h * 0.035f, cap = StrokeCap.Round)

    // 双臂（自然下垂略外展）
    val shoulderY = bodyTop + h * 0.06f
    drawLine(accent.copy(alpha = 0.62f), Offset(centerX - bodyHalfW, shoulderY), Offset(centerX - bodyHalfW * 1.9f, bodyTop + h * 0.31f), strokeWidth = h * 0.030f, cap = StrokeCap.Round)
    drawLine(accent.copy(alpha = 0.62f), Offset(centerX + bodyHalfW, shoulderY), Offset(centerX + bodyHalfW * 1.9f, bodyTop + h * 0.31f), strokeWidth = h * 0.030f, cap = StrokeCap.Round)

    // 头部与双马尾
    drawCircle(
        color = accent.copy(alpha = 0.88f),
        radius = headR,
        center = Offset(centerX, headCy)
    )
    drawCircle(
        color = Color.White.copy(alpha = 0.28f),
        radius = headR * 0.72f,
        center = Offset(centerX - headR * 0.18f, headCy - headR * 0.22f)
    )
    val hairTop = headCy - headR * 0.95f
    drawOval(
        color = accent.copy(alpha = 0.75f),
        topLeft = Offset(centerX - headR * 1.15f, hairTop),
        size = Size(headR * 2.3f, headR * 1.45f)
    )
    drawOval(
        color = accent.copy(alpha = 0.42f),
        topLeft = Offset(centerX - headR * 2.0f, headCy - headR * 0.2f),
        size = Size(headR * 0.75f, headR * 1.9f)
    )
    drawOval(
        color = accent.copy(alpha = 0.42f),
        topLeft = Offset(centerX + headR * 1.25f, headCy - headR * 0.2f),
        size = Size(headR * 0.75f, headR * 1.9f)
    )

    // 全息扫描线（自上而下循环）
    val scanY = topY + h * scan
    if (scanY in topY..footY) {
        drawLine(
            color = Color.White.copy(alpha = 0.16f),
            start = Offset(centerX - bodyHalfW * 1.9f, scanY),
            end = Offset(centerX + bodyHalfW * 1.9f, scanY),
            strokeWidth = 1.4f
        )
    }
}

/** 远端替身名牌层：纯展示 + 名牌可点，用于直接对替身发起互动。 */
@Composable
fun RemoteAvatarTags(
    avatars: List<RemoteAvatarRenderUi>,
    onAvatarTap: (String) -> Unit,
    modifier: Modifier = Modifier
) {
    if (avatars.isEmpty()) return
    BoxWithConstraints(modifier = modifier.fillMaxSize()) {
        avatars.filter { it.inView }.forEach { avatar ->
            val tagWidth = 152.dp
            // 右侧有站姿/附近/看桌面/合影竖排操作栏，名牌安全区必须让出约 92dp，避免文字被按钮压住
            val rightRailSafe = 92.dp
            val maxX = (maxWidth - rightRailSafe - tagWidth / 2f).coerceAtLeast(tagWidth / 2f)
            val rawX = maxWidth * avatar.headNormX
            val x = rawX.coerceIn(tagWidth / 2f, maxX)
            val rawY = maxHeight * avatar.headNormY
            val y = rawY.coerceIn(118.dp, (maxHeight - 190.dp).coerceAtLeast(118.dp))
            val bearingText = "${bearingSectorLabel(avatar.bearingDegrees)} ${abs(avatar.bearingDegrees).roundToInt()}°"
            Row(
                modifier = Modifier
                    .offset(x = x - tagWidth / 2f, y = y - 44.dp)
                    .width(tagWidth)
                    .clip(RoundedCornerShape(12.dp))
                    .background(Color(0xF2FFFDF9))
                    .border(1.6.dp, DeepPurple, RoundedCornerShape(12.dp))
                    .clickable { onAvatarTap(avatar.id) }
                    .padding(horizontal = 8.dp, vertical = 5.dp)
                    .semantics {
                        contentDescription = "附近替身 ${avatar.displayName}，$bearingText，距离 ${formatDistanceLabel(avatar.distanceMeters)}，点击互动"
                    },
                verticalAlignment = Alignment.CenterVertically
            ) {
                Box(
                    modifier = Modifier
                        .size(7.dp)
                        .clip(CircleShape)
                        .background(SpaceCyan)
                )
                Spacer(modifier = Modifier.width(5.dp))
                Column(modifier = Modifier.weight(1f, fill = false)) {
                    Text(
                        text = avatar.displayName,
                        color = DeepPurple,
                        fontSize = 10.5.sp,
                        fontWeight = FontWeight.Black,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                    Text(
                        text = "${formatDistanceLabel(avatar.distanceMeters)} · $bearingText",
                        color = Color(0xFF6B5878),
                        fontSize = 9.sp,
                        fontWeight = FontWeight.Bold,
                        maxLines = 1,
                        overflow = TextOverflow.Ellipsis
                    )
                }
            }
        }
    }
}

/** 点击附近替身后的快捷互动面板（不依赖 ViewModel，全部由回调驱动）。 */
@Composable
fun SpaceInteractionSheet(
    avatar: RemoteAvatarRenderUi?,
    onDismiss: () -> Unit,
    onInteract: (targetId: String, kind: String) -> Unit
) {
    if (avatar == null) return
    Box(
        modifier = Modifier
            .fillMaxSize()
            .pointerInput(avatar.id) { detectTapGestures { onDismiss() } },
        contentAlignment = Alignment.Center
    ) {
        Surface(
            modifier = Modifier
                .widthIn(max = 320.dp)
                .pointerInput(Unit) { detectTapGestures { } },
            shape = RoundedCornerShape(20.dp),
            color = Cream,
            border = androidx.compose.foundation.BorderStroke(2.dp, DeepPurple),
            shadowElevation = 12.dp
        ) {
            Column(modifier = Modifier.padding(18.dp)) {
                Text(
                    text = "遇见了 ${avatar.displayName} 的替身",
                    color = DeepPurple,
                    fontSize = 15.sp,
                    fontWeight = FontWeight.Black
                )
                Spacer(modifier = Modifier.height(4.dp))
                Text(
                    text = "${formatDistanceLabel(avatar.distanceMeters)} · ${bearingSectorLabel(avatar.bearingDegrees)} ${abs(avatar.bearingDegrees).roundToInt()}° · 用动作向对方打个招呼",
                    color = Color(0xFF6B5878),
                    fontSize = 11.sp,
                    lineHeight = 16.sp
                )
                Spacer(modifier = Modifier.height(12.dp))
                Row(
                    horizontalArrangement = Arrangement.spacedBy(8.dp),
                    modifier = Modifier.fillMaxWidth()
                ) {
                    InteractionChip(label = "挥手", color = SpaceCyan) { onInteract(avatar.id, "wave") }
                    InteractionChip(label = "比心", color = SpacePink) { onInteract(avatar.id, "heart") }
                    InteractionChip(label = "打招呼", color = Color(0xFFFFA000)) { onInteract(avatar.id, "greet") }
                }
                Spacer(modifier = Modifier.height(8.dp))
                Text(
                    text = "点击空白处取消",
                    color = Color(0xFF9E8EA8),
                    fontSize = 10.sp,
                    modifier = Modifier.align(Alignment.CenterHorizontally)
                )
            }
        }
    }
}

@Composable
private fun RowScope.InteractionChip(label: String, color: Color, onClick: () -> Unit) {
    Box(
        modifier = Modifier
            .weight(1f)
            .clip(RoundedCornerShape(12.dp))
            .background(color.copy(alpha = 0.16f))
            .border(1.4.dp, color, RoundedCornerShape(12.dp))
            .clickable(onClick = onClick)
            .heightIn(min = 42.dp)
            .padding(vertical = 9.dp),
        contentAlignment = Alignment.Center
    ) {
        Text(
            text = label,
            color = DeepPurple,
            fontSize = 12.sp,
            fontWeight = FontWeight.Black
        )
    }
}
