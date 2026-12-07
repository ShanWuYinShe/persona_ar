package com.persona.ar.ui.components

import androidx.compose.animation.core.FastOutSlowInEasing
import androidx.compose.animation.core.RepeatMode
import androidx.compose.animation.core.animateFloat
import androidx.compose.animation.core.infiniteRepeatable
import androidx.compose.animation.core.rememberInfiniteTransition
import androidx.compose.animation.core.tween
import androidx.compose.foundation.Canvas
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.layout.BoxWithConstraints
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.Spacer
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.offset
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.widthIn
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material3.Text
import androidx.compose.runtime.Composable
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.remember
import androidx.compose.runtime.setValue
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.clip
import androidx.compose.ui.geometry.Offset
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.graphics.Path
import androidx.compose.ui.graphics.StrokeCap
import androidx.compose.ui.graphics.StrokeJoin
import androidx.compose.ui.graphics.drawscope.DrawScope
import androidx.compose.ui.graphics.drawscope.Stroke
import androidx.compose.ui.graphics.drawscope.rotate
import androidx.compose.ui.layout.onSizeChanged
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.contentDescription
import androidx.compose.ui.semantics.semantics
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.text.style.TextOverflow
import androidx.compose.ui.unit.IntSize
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.persona.ar.ar.ARSpatialAnchor
import java.util.Locale
import kotlin.math.PI
import kotlin.math.abs
import kotlin.math.atan2
import kotlin.math.cos
import kotlin.math.floor
import kotlin.math.sign
import kotlin.math.sin
import kotlin.math.sqrt

/** 方位箭头统一配色：青色箭头（沿用 AR 定位准心主色） */
private val ArrowCyan = Color(0xFF00E5FF)

/** 信息胶囊主行文字：深紫（与 HUD 状态栏同色） */
private val DirectionTextDeepPurple = Color(0xFF281C38)

/** 信息胶囊次行文字：浅一档的深紫，保证白底上的对比度 */
private val DirectionTextSubPurple = Color(0xFF5A4470)

/** 信息胶囊底色：白色 92% 不透明度，透出一点实景 AR 画面 */
private val DirectionPillBackground = Color(0xEBFFFFFF)

/** 8 个方位的文案，下标 0 为正前方，顺时针每 45° 一档 */
private val BearingSectors = listOf("正前方", "右前方", "右侧", "右后方", "正后方", "左后方", "左侧", "左前方")

/**
 * 出画精确方位箭头：角色被移出相机视野后，在屏幕安全区内指示伙伴的真实方位与距离。
 *
 * 设计要点：
 * - 仅当 visible && anchor.isAnchored && !anchor.isInView 时绘制，入画瞬间自动消失，不遮挡真实模型；
 * - 纯 Canvas 绘制（Path 箭头 + 渐变拖尾 + 罗盘刻度），不依赖图标字体，也不新增任何第三方库；
 * - 命中目标在身后（|方位角| > 90°）时箭头贴住左右边缘，避免归一化后整条方向线塌缩到屏幕中心；
 * - 整层不挂 pointerInput / clickable，所有触摸事件继续穿透到下层 AR 手势层；
 * - 无障碍语义提供一句完整播报（名称 + 方位 + 距离 + 仰角）。
 *
 * @param visible 上层是否允许显示（例如对话框展开、校准中等场景可整体关闭）
 * @param partnerName 伙伴称呼，仅用于无障碍播报，避免胶囊文字过长
 * @param anchor AR 空间锚点，只读取 isAnchored / isInView / bearingDegrees / elevationDegrees / distanceMeters
 */
@Composable
fun SpatialDirectionIndicator(
    visible: Boolean,
    partnerName: String,
    anchor: ARSpatialAnchor,
    modifier: Modifier = Modifier
) {
    // 未开启 / 未锚定 / 已入画（isInView）时直接不参与组合，杜绝残留遮挡
    if (!visible || !anchor.isAnchored || anchor.isInView) return

    // 箭头呼吸脉动：0.92~1.08 缓慢往复，提示「这里有个需要你转身看的目标」
    val infiniteTransition = rememberInfiniteTransition(label = "spatialDirectionPulse")
    val pulse by infiniteTransition.animateFloat(
        initialValue = 0.92f,
        targetValue = 1.08f,
        animationSpec = infiniteRepeatable(
            animation = tween(900, easing = FastOutSlowInEasing),
            repeatMode = RepeatMode.Reverse
        ),
        label = "spatialArrowPulse"
    )

    val density = LocalDensity.current
    // 胶囊尺寸用于 clamp 到安全区内（首帧未测量时按 0 处理，下一帧自动校正）
    var pillSizePx by remember { mutableStateOf(IntSize.Zero) }

    val contentDescriptionText = spatialDirectionDescription(
        partnerName = partnerName,
        bearingDegrees = anchor.bearingDegrees,
        elevationDegrees = anchor.elevationDegrees,
        distanceMeters = anchor.distanceMeters
    )

    BoxWithConstraints(
        modifier = modifier
            .fillMaxSize()
            // 整层只提供一句无障碍播报：名称 + 方位 + 距离 + 仰角
            .semantics(mergeDescendants = true) { contentDescription = contentDescriptionText },
        contentAlignment = Alignment.TopStart
    ) {
        // 兜底无界约束：测试/预览里若没给固定尺寸，按常见手机比例估算，避免 Infinity 参与布局运算
        val screenWidthDp = if (maxWidth.value.isFinite() && maxWidth > 0.dp) maxWidth else 360.dp
        val screenHeightDp = if (maxHeight.value.isFinite() && maxHeight > 0.dp) maxHeight else 640.dp
        // 右侧有竖排操作栏，箭头水平安全区让出 92dp，避免指向箭头被按钮遮住
        val horizontalInsetPx = with(density) { 92.dp.toPx() }
        val verticalInsetPx = with(density) { 120.dp.toPx() }
        val geometry = computeSpatialArrowGeometry(
            bearingDegrees = anchor.bearingDegrees,
            elevationDegrees = anchor.elevationDegrees,
            widthPx = with(density) { screenWidthDp.toPx() },
            heightPx = with(density) { screenHeightDp.toPx() },
            horizontalInsetPx = horizontalInsetPx,
            verticalInsetPx = verticalInsetPx
        )

        Canvas(modifier = Modifier.fillMaxSize()) {
            // 直接按画布真实尺寸重算几何，避免与布局尺寸出现半像素偏差
            val canvasGeometry = computeSpatialArrowGeometry(
                bearingDegrees = anchor.bearingDegrees,
                elevationDegrees = anchor.elevationDegrees,
                widthPx = size.width,
                heightPx = size.height,
                horizontalInsetPx = horizontalInsetPx,
                verticalInsetPx = verticalInsetPx
            )
            drawSpatialArrow(canvasGeometry, pulse)
        }

        // 信息胶囊跟随箭头，并 clamp 在安全区内：左右留 12dp，上下留 100dp（避开状态栏与底部输入栏）
        val pillWidthDp = with(density) { pillSizePx.width.toDp() }
        val pillHeightDp = with(density) { pillSizePx.height.toDp() }
        val arrowXDp = with(density) { geometry.arrowX.toDp() }
        val arrowYDp = with(density) { geometry.arrowY.toDp() }
        val minHorizontalPadding = 12.dp
        val maxPillLeft = (screenWidthDp - 92.dp - pillWidthDp).coerceAtLeast(minHorizontalPadding)
        val minVerticalPadding = 100.dp
        val maxPillTop = (screenHeightDp - minVerticalPadding - pillHeightDp).coerceAtLeast(minVerticalPadding)
        // 箭头在屏幕上半部时胶囊放它下方，否则放到上方，避免胶囊压住箭头本体
        val rawPillTop = if (arrowYDp <= screenHeightDp / 2f) {
            arrowYDp + 18.dp
        } else {
            arrowYDp - 18.dp - pillHeightDp
        }

        Column(
            modifier = Modifier
                .offset(
                    x = (arrowXDp - pillWidthDp / 2f).coerceIn(minHorizontalPadding, maxPillLeft),
                    y = rawPillTop.coerceIn(minVerticalPadding, maxPillTop)
                )
                .onSizeChanged { pillSizePx = it }
                .widthIn(max = 232.dp)
                .clip(RoundedCornerShape(16.dp))
                .background(DirectionPillBackground)
                .border(1.2.dp, ArrowCyan.copy(alpha = 0.45f), RoundedCornerShape(16.dp))
                .padding(horizontal = 12.dp, vertical = 7.dp),
            horizontalAlignment = Alignment.Start
        ) {
            Text(
                text = bearingSummary(anchor.bearingDegrees),
                color = DirectionTextDeepPurple,
                fontSize = 12.5.sp,
                fontWeight = FontWeight.Black,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis
            )
            Spacer(modifier = Modifier.height(2.dp))
            Text(
                text = "${formatDistanceLabel(anchor.distanceMeters)} · ${elevationHintLabel(anchor.elevationDegrees)}",
                color = DirectionTextSubPurple,
                fontSize = 10.sp,
                fontWeight = FontWeight.Bold,
                maxLines = 1,
                overflow = TextOverflow.Ellipsis
            )
        }
    }
}

/**
 * 把任意角度归一化到 [-180, 180)：正 = 右侧，负 = 左侧，与共享空间方位角口径一致。
 */
internal fun normalizeBearingDegrees(deg: Float): Float {
    if (deg.isNaN()) return 0f
    var normalized = deg % 360f
    if (normalized >= 180f) normalized -= 360f
    if (normalized < -180f) normalized += 360f
    return normalized
}

/**
 * 8 扇区方位文案：以正前方为中心的 45° 扇区，区间取 [下界, 上界)，
 * 例如 22.5° 归右前方、-22.5° 归正前方、-67.5° 归左前方（负向边界镜像归入更靠近正前方的扇区）。
 * 另外把 |方位| < 10° 明确收敛为「正前方」，避免细微追踪抖动来回切换文案。
 */
internal fun bearingSectorLabel(deg: Float): String {
    val normalized = normalizeBearingDegrees(deg)
    if (abs(normalized) < 10f) return BearingSectors[0]
    val sectorIndex = floor((normalized + 22.5f) / 45f).toInt()
    return BearingSectors[((sectorIndex % 8) + 8) % 8]
}

/**
 * 仰角提示文案：|仰角| < 4° 视为基本平视，否则给出方向与就近整数角度。
 */
internal fun elevationHintLabel(deg: Float): String {
    val safeDeg = if (deg.isNaN()) 0f else deg
    if (abs(safeDeg) < 4f) return "基本平视"
    return if (safeDeg > 0f) "略高于视线 ${formatAngleDegrees(safeDeg)}°" else "略低于视线 ${formatAngleDegrees(safeDeg)}°"
}

/**
 * 信息胶囊主行文案，例如「右前方 37.4°」：扇区词 + 一位小数绝对角度。
 * 方位/仰角来自相机视空间，倾斜手机时角度实时跟随画面中心。
 */
internal fun bearingSummary(deg: Float): String {
    val normalized = normalizeBearingDegrees(deg)
    return "${bearingSectorLabel(normalized)} ${formatAngleDegrees(normalized)}°"
}

/**
 * 距离文案，例如「1.2 m」：保留一位小数，负数（追踪抖动）钳制为 0。
 */
internal fun formatDistanceLabel(meters: Float): String = "${formatDistanceMeters(meters)} m"

/**
 * 距离数值文案（不带单位），供「1.2 米」这类中文播报复用。
 */
internal fun formatDistanceMeters(meters: Float): String {
    val safeMeters = if (meters.isNaN()) 0f else meters.coerceAtLeast(0f)
    return String.format(Locale.US, "%.1f", safeMeters)
}

/**
 * 无障碍完整播报文案，例如「星野 在你右前方约 37 度，距离 1.2 米，略低于视线 12°」。
 */
internal fun spatialDirectionDescription(
    partnerName: String,
    bearingDegrees: Float,
    elevationDegrees: Float,
    distanceMeters: Float
): String {
    val normalized = normalizeBearingDegrees(bearingDegrees)
    return "$partnerName 在你${bearingSectorLabel(normalized)}约 ${formatAngleDegrees(normalized)} 度，" +
        "距离 ${formatDistanceMeters(distanceMeters)} 米，${elevationHintLabel(elevationDegrees)}"
}

/** 一位小数的绝对角度，NaN 兜底 0，异常大值封顶，保证文案永不出现 NaN。 */
private fun formatAngleDegrees(deg: Float): String {
    if (deg.isNaN()) return "0.0"
    val magnitude = abs(deg).coerceAtMost(100000f)
    return String.format(Locale.US, "%.1f", magnitude)
}

/**
 * 箭头在屏幕上的落点与朝向（纯几何）：
 * - 水平分量 = sin(方位角)，|方位角| > 90°（目标在身后）时贴住左右边缘；
 * - 垂直分量 = -sin(仰角)，仰角为视空间角度（正=画面中心上方），箭头严格跟随上/下；
 * - 归一化后投影到以屏幕中心为圆心、rx = w/2 - 56dp、ry = h/2 - 120dp 的椭圆边缘。
 */
private data class SpatialArrowGeometry(
    val arrowX: Float,
    val arrowY: Float,
    val directionX: Float,
    val directionY: Float,
    val angleDegrees: Float
)

private fun computeSpatialArrowGeometry(
    bearingDegrees: Float,
    elevationDegrees: Float,
    widthPx: Float,
    heightPx: Float,
    horizontalInsetPx: Float,
    verticalInsetPx: Float
): SpatialArrowGeometry {
    val bearingRad = bearingDegrees * PI / 180.0
    val elevationRad = elevationDegrees * PI / 180.0
    var ux = if (abs(bearingDegrees) > 90f) sign(bearingDegrees) else sin(bearingRad).toFloat()
    var uy = -sin(elevationRad).toFloat()
    val length = sqrt(ux * ux + uy * uy)
    if (length > 1e-4f) {
        ux /= length
        uy /= length
    } else {
        // 退化输入（NaN / 双零）：默认指向正上方，保证箭头始终可见
        ux = 0f
        uy = -1f
    }
    val radiusX = (widthPx / 2f - horizontalInsetPx).coerceAtLeast(24f)
    val radiusY = (heightPx / 2f - verticalInsetPx).coerceAtLeast(24f)
    return SpatialArrowGeometry(
        arrowX = widthPx / 2f + ux * radiusX,
        arrowY = heightPx / 2f + uy * radiusY,
        directionX = ux,
        directionY = uy,
        angleDegrees = (atan2(uy, ux) * 180.0 / PI).toFloat()
    )
}

/** 两个角度之间的最小夹角（0..180），用于高亮与箭头朝向最接近的罗盘刻度。 */
private fun shortestAngleDeltaDegrees(a: Float, b: Float): Float {
    var delta = (a - b) % 360f
    if (delta > 180f) delta -= 360f
    if (delta < -180f) delta += 360f
    return abs(delta)
}

/**
 * 绘制箭头本体：渐变拖尾 + 8 点罗盘刻度 + 青色 Path 箭头（白色描边）。
 * 刻意不用 Unicode 箭头字符，保证各字体下形状一致、可精确旋转。
 */
private fun DrawScope.drawSpatialArrow(geometry: SpatialArrowGeometry, pulse: Float) {
    val centerX = geometry.arrowX
    val centerY = geometry.arrowY
    val directionX = geometry.directionX
    val directionY = geometry.directionY

    // 1. 渐变拖尾：从箭头中心沿反方向延伸 40dp，越靠近箭头越亮、尾端完全透明
    val trailLength = 40.dp.toPx()
    val tailX = centerX - directionX * trailLength
    val tailY = centerY - directionY * trailLength
    val trailHalfWidth = 4.5.dp.toPx() * pulse
    val normalX = -directionY
    val normalY = directionX
    val trailPath = Path().apply {
        moveTo(tailX, tailY)
        lineTo(centerX + normalX * trailHalfWidth, centerY + normalY * trailHalfWidth)
        lineTo(centerX - normalX * trailHalfWidth, centerY - normalY * trailHalfWidth)
        close()
    }
    drawPath(
        path = trailPath,
        brush = Brush.linearGradient(
            colors = listOf(ArrowCyan.copy(alpha = 0f), ArrowCyan.copy(alpha = 0.55f)),
            start = Offset(tailX, tailY),
            end = Offset(centerX, centerY)
        )
    )

    // 2. 罗盘刻度：箭头四周 8 个刻度点（正方向更长更亮），与箭头朝向最接近的一根加亮
    val ringRadius = 26.dp.toPx() * pulse
    val cardinalLength = 6.dp.toPx()
    val diagonalLength = 3.5.dp.toPx()
    for (index in 0 until 8) {
        val tickDegrees = index * 45f
        val tickRad = tickDegrees * PI / 180.0
        val cosRad = cos(tickRad).toFloat()
        val sinRad = sin(tickRad).toFloat()
        val isCardinal = index % 2 == 0
        val isActive = shortestAngleDeltaDegrees(tickDegrees, geometry.angleDegrees) <= 22.5f
        val outerRadius = ringRadius + if (isCardinal) cardinalLength else diagonalLength
        drawLine(
            color = ArrowCyan.copy(alpha = if (isActive) 0.95f else if (isCardinal) 0.45f else 0.25f),
            start = Offset(centerX + cosRad * ringRadius, centerY + sinRad * ringRadius),
            end = Offset(centerX + cosRad * outerRadius, centerY + sinRad * outerRadius),
            strokeWidth = if (isActive) 2.4.dp.toPx() else 1.4.dp.toPx(),
            cap = StrokeCap.Round
        )
    }

    // 3. 箭头本体：指向 +X，再整体绕锚点旋转到目标方位角
    val arrowLength = 15.dp.toPx() * pulse
    val wingHalfWidth = 7.dp.toPx() * pulse
    val tipX = centerX + arrowLength
    val backX = centerX - arrowLength * 0.85f
    val notchX = centerX - arrowLength * 0.3f
    val arrowPath = Path().apply {
        moveTo(tipX, centerY)
        lineTo(backX, centerY - wingHalfWidth)
        lineTo(notchX, centerY)
        lineTo(backX, centerY + wingHalfWidth)
        close()
    }
    rotate(degrees = geometry.angleDegrees, pivot = Offset(centerX, centerY)) {
        drawPath(path = arrowPath, color = ArrowCyan)
        drawPath(
            path = arrowPath,
            color = Color.White.copy(alpha = 0.95f),
            style = Stroke(width = 1.6.dp.toPx(), join = StrokeJoin.Round)
        )
    }
}
