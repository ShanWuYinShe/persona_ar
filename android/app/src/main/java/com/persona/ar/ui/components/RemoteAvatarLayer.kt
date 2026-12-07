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
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.geometry.Size
import androidx.compose.ui.graphics.Color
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
import com.persona.ar.character.filament.MAX_REMOTE_FIGURES
import com.persona.ar.character.filament.RemoteFigureSpec
import com.persona.ar.character.skeleton.SkeletonStance
import com.persona.ar.data.model.ActionType
import com.persona.ar.data.model.PersonaModelManifest
import com.persona.ar.data.space.SpaceMath
import com.persona.ar.data.space.SpaceStance
import com.persona.ar.data.space.SpaceTransform
import com.persona.ar.ui.SpaceNeighborUi
import kotlin.math.abs
import kotlin.math.roundToInt
import kotlin.math.sqrt

/**
 * 附近其他用户的「现实替身」纯数据：
 * - 房间坐标经本机 local→room 逆变换落回当前 AR 世界，脚点严格站在本机桌面平面上；
 * - world→screen 投影同时用于 3D 替身（FigureScene 同场景渲染）与名牌/地面环，保证位置一致；
 * - 当前版本最多渲染 [MAX_REMOTE_FIGURES] 个 3D 替身，超出只保留最近的名牌/方位，控制老机型性能。
 */
data class RemoteAvatarRenderUi(
    val id: String,
    val displayName: String,
    val personaId: String,
    val manifest: PersonaModelManifest? = null,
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
    limit: Int = MAX_REMOTE_FIGURES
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

/**
 * 将替身列表转成 FigureScene 的 3D 规格：按 persona 取对应 manifest 与 GLB 路径，
 * 用版本+色板+资产路径组成 assetKey（变化时才重新加载/风格化，避免每帧重载）。
 */
fun buildRemoteFigureSpecs(
    avatars: List<RemoteAvatarRenderUi>,
    models: Map<String, PersonaModelManifest>,
    limit: Int = MAX_REMOTE_FIGURES
): List<RemoteFigureSpec> = avatars.take(limit).map { avatar ->
    val manifest = models[avatar.personaId] ?: avatar.manifest
    val path = manifest?.modelAsset?.ifBlank { "models/hoshino/figure.glb" }
        ?: "models/hoshino/figure.glb"
    val assetKey = listOf(
        avatar.personaId,
        manifest?.version ?: "0",
        manifest?.hairColorHex ?: "",
        manifest?.eyeColorHex ?: "",
        manifest?.skirtColorHex ?: "",
        manifest?.previewColorHex ?: "",
        path
    ).joinToString("|")
    RemoteFigureSpec(
        id = avatar.id,
        assetKey = assetKey,
        modelAssetPath = path,
        manifest = manifest,
        worldX = avatar.worldX,
        worldY = avatar.worldY,
        worldZ = avatar.worldZ,
        yawDegrees = avatar.yawDegrees,
        stance = avatar.stance,
        action = avatar.action,
        actionStartedAtNanos = avatar.actionStartedAtNanos,
        inView = avatar.inView
    )
}

/** 远端替身名牌与地面光晕层：纯展示 + 名牌可点，用于直接对替身发起互动。 */
@Composable
fun RemoteAvatarTags(
    avatars: List<RemoteAvatarRenderUi>,
    onAvatarTap: (String) -> Unit,
    modifier: Modifier = Modifier
) {
    if (avatars.isEmpty()) return
    BoxWithConstraints(modifier = modifier.fillMaxSize()) {
        Canvas(modifier = Modifier.fillMaxSize()) {
            avatars.filter { it.inView }.forEach { avatar ->
                // Filament 视图的屏幕 X 与 SpatialMath3D 的投影符号相反；地面环跟随 3D 模型，取镜像坐标
                val cx = size.width * (1f - avatar.footNormX)
                val cy = size.height * avatar.footNormY
                if (cx !in -size.width * 0.1f..size.width * 1.1f || cy !in 0f..size.height * 1.1f) return@forEach
                val ringW = 54f
                drawOval(
                    color = SpaceCyan.copy(alpha = 0.55f),
                    topLeft = Offset(cx - ringW, cy - ringW * 0.32f),
                    size = Size(ringW * 2f, ringW * 0.64f),
                    style = Stroke(width = 1.8f)
                )
                drawCircle(color = SpacePink.copy(alpha = 0.85f), radius = 2.6f, center = Offset(cx, cy))
            }
        }

        avatars.filter { it.inView }.forEach { avatar ->
            val tagWidth = 152.dp
            // 右侧有站姿/附近/看桌面/合影竖排操作栏，名牌安全区必须让出约 92dp，避免文字被按钮压住
            val rightRailSafe = 92.dp
            val maxX = (maxWidth - rightRailSafe - tagWidth / 2f).coerceAtLeast(tagWidth / 2f)
            // 名牌对准 3D 模型的脚点/身体中线；headNormX 在相机有滚转时会把名牌甩到屏幕中央，
            // 与同场景渲染的 3D 替身明显错位。
            val rawX = maxWidth * (1f - avatar.footNormX)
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
