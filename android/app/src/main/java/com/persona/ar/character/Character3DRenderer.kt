package com.persona.ar.character

import android.graphics.Bitmap
import androidx.compose.runtime.Composable
import androidx.compose.ui.Modifier
import com.persona.ar.ar.ARCoreOverlay
import com.persona.ar.ar.ARSpatialAnchor
import com.persona.ar.ar.ARTrackingStatus
import com.persona.ar.character.filament.RemoteFigureSpec
import com.persona.ar.data.model.TouchPart

/**
 * AR 3D 空间渲染器（唯一 3D 实景交互入口）
 */
@Composable
fun Character3DRenderer(
    visualState: CharacterVisualState,
    onTouchPart: (TouchPart, Float, Float) -> Unit,
    /** 直接点击远端替身 3D 本体时回调替身 id（复用名牌点击的互动面板入口） */
    onRemoteAvatarTap: (String) -> Unit = {},
    modifier: Modifier = Modifier,
    trackingStatus: ARTrackingStatus = ARTrackingStatus.ANCHORED,
    spatialAnchor: ARSpatialAnchor = ARSpatialAnchor(isAnchored = true),
    partnerName: String = "星野",
    onTapPlace: (Float, Float) -> Unit = { _, _ -> },
    onTransformGesture: (Float, Float) -> Unit = { _, _ -> },
    onDragStart: (Float, Float) -> Unit = { _, _ -> },
    onDragTo: (Float, Float) -> Unit = { _, _ -> },
    onDragEnd: () -> Unit = {},
    onFigureCaptureReady: (((() -> Bitmap?)) -> Unit)? = null,
    calibrationMode: Boolean = false,
    calibrationPoints: List<Pair<Float, Float>> = emptyList(),
    onCalibrationTap: (Float, Float) -> Unit = { _, _ -> },
    remoteFigures: List<RemoteFigureSpec> = emptyList(),
    showGuideHints: Boolean = true,
    showDirectionHint: Boolean = true,
    longPressHaptic: Boolean = true,
    /** 本机手办资产安装完成（切换人格后收起准备中提示） */
    onFigureReady: () -> Unit = {}
) {
    ARCoreOverlay(
        onFigureReady = onFigureReady,
        trackingStatus = trackingStatus,
        spatialAnchor = spatialAnchor,
        visualState = visualState,
        partnerName = partnerName,
        onTapPlace = onTapPlace,
        onTransformGesture = onTransformGesture,
        onDragStart = onDragStart,
        onDragTo = onDragTo,
        onDragEnd = onDragEnd,
        onTouchPart = onTouchPart,
        onRemoteAvatarTap = onRemoteAvatarTap,
        onFigureCaptureReady = onFigureCaptureReady,
        calibrationMode = calibrationMode,
        calibrationPoints = calibrationPoints,
        onCalibrationTap = onCalibrationTap,
        remoteFigures = remoteFigures,
        showGuideHints = showGuideHints,
        showDirectionHint = showDirectionHint,
        longPressHaptic = longPressHaptic,
        modifier = modifier
    )
}
