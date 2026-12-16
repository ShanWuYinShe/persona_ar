package com.persona.ar.ui

import androidx.compose.animation.AnimatedVisibility
import androidx.compose.animation.core.*
import androidx.compose.animation.fadeIn
import androidx.compose.animation.fadeOut
import androidx.compose.foundation.background
import androidx.compose.foundation.border
import androidx.compose.foundation.clickable
import androidx.compose.foundation.layout.*
import androidx.compose.foundation.shape.CircleShape
import androidx.compose.foundation.shape.RoundedCornerShape
import androidx.compose.material.icons.Icons
import androidx.compose.material.icons.filled.AccessibilityNew
import androidx.compose.material.icons.filled.AirlineSeatReclineNormal
import androidx.compose.material.icons.filled.CameraAlt
import androidx.compose.material.icons.filled.Favorite
import androidx.compose.material.icons.filled.Groups
import androidx.compose.material.icons.filled.PhotoCamera
import androidx.compose.material.icons.filled.Psychology
import androidx.compose.material.icons.filled.Visibility
import androidx.compose.material.icons.filled.VisibilityOff
import androidx.compose.material.icons.filled.Warning
import androidx.compose.material3.Button
import androidx.compose.material3.ButtonDefaults
import androidx.compose.material3.CircularProgressIndicator
import androidx.compose.material3.Icon
import androidx.compose.material3.OutlinedButton
import androidx.compose.material3.Surface
import androidx.compose.material3.AlertDialog
import androidx.compose.material3.TextButton
import androidx.compose.material3.Text
import androidx.compose.runtime.*
import androidx.compose.ui.Alignment
import androidx.compose.ui.Modifier
import androidx.compose.ui.draw.alpha
import androidx.compose.ui.draw.clip
import androidx.compose.ui.draw.scale
import androidx.compose.ui.graphics.Brush
import androidx.compose.ui.graphics.Color
import androidx.compose.ui.input.pointer.pointerInput
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.text.font.FontWeight
import androidx.compose.ui.unit.dp
import androidx.compose.ui.unit.sp
import com.persona.ar.ar.CameraXView
import com.persona.ar.data.model.AnnouncementPolicy
import com.persona.ar.BuildConfig
import com.persona.ar.ar.HuaweiAREngineCameraView
import com.persona.ar.character.Character3DRenderer
import com.persona.ar.character.skeleton.SkeletonStance
import com.persona.ar.ui.components.BillingDialog
import com.persona.ar.ui.components.ChatOverlay
import com.persona.ar.ui.components.MemoryNotebookDialog
import com.persona.ar.ui.components.PayDialog
import com.persona.ar.ui.components.PersonaStoreDialog
import com.persona.ar.ui.components.RemoteAvatarTags
import com.persona.ar.ui.components.SettingsDialog
import com.persona.ar.ui.components.SpaceDialog
import com.persona.ar.ui.components.SpaceDialogState
import com.persona.ar.ui.components.SpaceInteractionSheet
import com.persona.ar.ui.components.StatusBadge
import com.persona.ar.ui.components.VoiceInputBar
import com.persona.ar.ui.components.buildRemoteAvatarRenderList
import com.persona.ar.ui.components.buildRemoteFigureSpecs
import com.persona.ar.util.SnapshotHelper
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.withContext

/**
 * Persona AR 核心主界面（深度融入用户日常使用场景）
 * 核心升级：
 * 1. 沉浸陪伴模式：单击空白现实背景一键隐藏所有 UI 控件，专享静默桌宠陪伴
 * 2. 纯净 AR 快门合影：一键截取现实无 UI 纯净合影并带有快门闪光反馈
 * 3. 拟人思考态反馈：AI 推理延迟时浮现萌系思考泡泡，杜绝“以为卡死”的焦虑
 * 4. 空间摆放引导：角色脚底带有轻量落桌与缩放手势指引
 */
@Composable
fun PersonaMainScreen(
    viewModel: PersonaViewModel,
    hasCameraPermission: Boolean,
    onRequestCameraPermission: () -> Unit = {},
    onOpenAppSettings: () -> Unit = {},
    modifier: Modifier = Modifier
) {
    val uiState by viewModel.uiState.collectAsState()
    val context = LocalContext.current
    val coroutineScope = rememberCoroutineScope()
    var isUiVisible by remember { mutableStateOf(true) } // 沉浸陪伴模式开关
    var actionDrawerOpen by remember { mutableStateOf(false) } // 动作/互动抽屉展开时收起对白气泡
    var isShutterFlashing by remember { mutableStateOf(false) } // 快门白闪效果
    var snapshotToastText by remember { mutableStateOf<String?>(null) }
    val shortPartnerName = remember(uiState.activeModel, uiState.personaStatus) {
        (uiState.activeModel?.name ?: uiState.personaStatus?.name ?: "星野")
            .substringBefore(" ")
            .substringBefore("（")
            .substringBefore("(")
            .ifBlank { "星野" }
    }
    // 附近其他用户的替身：房间坐标经本机校准逆变换落回当前 AR 世界（未校准则为空）
    val personaModels = remember(uiState.installedModels, uiState.storeModels) {
        (uiState.installedModels + uiState.storeModels).associateBy { it.id }
    }
    val remoteAvatars = remember(
        uiState.spatialAnchor,
        uiState.spaceState.calibrated,
        uiState.spaceState.transform,
        uiState.spaceState.neighbors
    ) {
        // 房间未完成双方校准前，服务端可能回退广播成员本地坐标；
        // 直接渲染会把替身放到错误位置，宁可不显示也不误导用户。
        if (!uiState.spaceState.calibrated) emptyList()
        else buildRemoteAvatarRenderList(
            anchor = uiState.spatialAnchor,
            transform = uiState.spaceState.transform,
            neighbors = uiState.spaceState.neighbors
        )
    }
    // 同一批替身转成 Filament 场景规格：真 3D GLB，最多 MAX_REMOTE_FIGURES 个，避免额外场景
    val remoteFigures = remember(remoteAvatars, personaModels) {
        buildRemoteFigureSpecs(remoteAvatars, personaModels)
    }
    // 名牌点击与 3D 本体点击复用同一入口：打开 SpaceInteractionSheet
    val openSpaceInteraction: (String) -> Unit = { id -> viewModel.setSpaceInteractionTarget(id) }

    BoxWithConstraints(
        modifier = modifier
            .fillMaxSize()
            .background(Color.Black)
    ) {
        // 1. 现实摄像头画面透传层 (集成 6DoF 视觉特征跟踪、真实相机 FOV 读取与全光谱环境光学探针)
        var cameraFrameProvider by remember { mutableStateOf<(() -> android.graphics.Bitmap?)?>(null) }
        var figureFrameProvider by remember { mutableStateOf<(() -> android.graphics.Bitmap?)?>(null) }

        if (hasCameraPermission) {
            if (viewModel.isHuaweiEngineAvailable) {
                HuaweiAREngineCameraView(
                    modifier = Modifier.fillMaxSize(),
                    onSessionReady = { session -> viewModel.onHuaweiSessionReady(session) },
                    onSessionDisposed = { viewModel.onHuaweiSessionReleased() }
                )
            } else {
                CameraXView(
                    modifier = Modifier.fillMaxSize(),
                    focusAnchorNormX = uiState.spatialAnchor.screenX,
                    focusAnchorNormY = uiState.spatialAnchor.screenY,
                    isAnchored = uiState.spatialAnchor.isAnchored,
                    isDragging = uiState.spatialAnchor.isDragging,
                    resetFeaturesSignal = uiState.resetFeaturesSignal,
                    isFocusTriggered = uiState.spatialAnchor.isCameraFocusing,
                    imuBasisProvider = { r, u, f -> viewModel.snapshotImuWorldBasis(r, u, f) },
                    onVisualAnchorObserved = { obs, r, u, f -> viewModel.onVisualAnchorObserved(obs, r, u, f) },
                    onCameraIntrinsicsChanged = { effFov, aspect -> viewModel.onCameraIntrinsicsChanged(effFov, aspect) },
                    onFocusStateChanged = { isFocusing ->
                        viewModel.onCameraFocusStateChanged(isFocusing)
                    },
                    onEnvironmentLightChanged = { lum, isLow ->
                        viewModel.onEnvironmentalLightChanged(lum, isLow)
                    },
                    onOpticalProfileChanged = { profile ->
                        viewModel.onOpticalProfileChanged(profile)
                    },
                    onFrameCaptureReady = { provider ->
                        cameraFrameProvider = provider
                    }
                )
            }
        } else {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(Color(0xFF14121A)),
                contentAlignment = Alignment.Center
            ) {
                Column(
                    modifier = Modifier
                        .padding(horizontal = 32.dp)
                        .clip(RoundedCornerShape(22.dp))
                        .background(Color(0xF5FFFDF9))
                        .border(2.dp, Color(0xFF281C38), RoundedCornerShape(22.dp))
                        .padding(22.dp),
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(12.dp)
                ) {
                    Icon(
                        imageVector = Icons.Filled.CameraAlt,
                        contentDescription = null,
                        tint = Color(0xFFFF4E8E),
                        modifier = Modifier.size(36.dp)
                    )
                    Text(
                        text = "需要相机权限以开启 AR 实景融合",
                        color = Color(0xFF281C38),
                        fontSize = 15.sp,
                        fontWeight = FontWeight.Black
                    )
                    Text(
                        text = "授予相机权限后，可将 ${shortPartnerName} 真实投射在地面或桌面并与环境光影实时互动。",
                        color = Color(0xFF6B587B),
                        fontSize = 12.sp,
                        lineHeight = 18.sp
                    )
                    Row(
                        modifier = Modifier.fillMaxWidth(),
                        horizontalArrangement = Arrangement.spacedBy(10.dp)
                    ) {
                        OutlinedButton(
                            onClick = onOpenAppSettings,
                            shape = RoundedCornerShape(12.dp),
                            modifier = Modifier
                                .weight(1f)
                                .heightIn(min = 44.dp)
                        ) {
                            Text("系统设置", fontSize = 12.sp, fontWeight = FontWeight.Bold, color = Color(0xFF281C38))
                        }
                        Button(
                            onClick = onRequestCameraPermission,
                            shape = RoundedCornerShape(12.dp),
                            colors = ButtonDefaults.buttonColors(containerColor = Color(0xFFFF4E8E)),
                            modifier = Modifier
                                .weight(1f)
                                .heightIn(min = 44.dp)
                        ) {
                            Text("授权相机", fontSize = 12.sp, fontWeight = FontWeight.Black, color = Color.White)
                        }
                    }
                }
            }
        }

        // 2. 纯 3D 手办现实空间投射层 (Filament PBR + 全身体态骨骼 + 6DoF 360° 空间定位)
        if (hasCameraPermission) {
            Character3DRenderer(
                visualState = uiState.visualState,
                trackingStatus = uiState.arTrackingStatus,
                spatialAnchor = uiState.spatialAnchor,
                partnerName = uiState.activeModel?.name ?: "星野",
                onTapPlace = { x, y -> viewModel.onTapPlaceAnchor(x, y) },
                onTransformGesture = { scale, yaw -> viewModel.onTransformAnchor(scale, yaw) },
                onDragStart = { x, y -> viewModel.onDragStart(x, y) },
                onDragTo = { x, y -> viewModel.onDragTo(x, y) },
                onDragEnd = { viewModel.onDragEnd() },
                onTouchPart = { part, x, y -> viewModel.onTouchPart(part, x, y) },
                // 直接点远端替身 3D 本体：与名牌点击走同一入口，弹出 SpaceInteractionSheet
                onRemoteAvatarTap = openSpaceInteraction,
                onFigureCaptureReady = { provider -> figureFrameProvider = provider },
                onFigureReady = { viewModel.onFigureReady() },
                calibrationMode = uiState.spaceState.calibrationStep in 1..2,
                calibrationPoints = uiState.spaceState.calibrationScreens,
                onCalibrationTap = { x, y -> viewModel.onSpaceCalibrationTap(x, y) },
                remoteFigures = remoteFigures,
                showGuideHints = uiState.showGuideHints && isUiVisible,
                showDirectionHint = uiState.showDirectionHint && isUiVisible,
                longPressHaptic = uiState.longPressHaptic,
                modifier = Modifier.fillMaxSize()
            )
            // 2.2 附近替身名牌层：在 3D 手办层之上、HUD 之下，只有名牌自身接收点击
            if (uiState.showNearbyTags && remoteAvatars.isNotEmpty()) {
                RemoteAvatarTags(
                    avatars = remoteAvatars,
                    onAvatarTap = openSpaceInteraction,
                    modifier = Modifier.fillMaxSize()
                )
            }
        }

        // 3. 拟人思考态反馈泡泡 (当后端 AI 推理延迟时展示，化解用户等待焦虑，带韵律思考光点)
        AnimatedVisibility(
            visible = uiState.isLoading,
            enter = fadeIn(animationSpec = tween(250)),
            exit = fadeOut(animationSpec = tween(300)),
            modifier = Modifier
                .align(Alignment.Center)
                .offset(y = (-150).dp)
        ) {
            val thinkTransition = rememberInfiniteTransition(label = "thinkDots")
            val dot1Offset by thinkTransition.animateFloat(
                initialValue = 0f, targetValue = -3.5f,
                animationSpec = infiniteRepeatable(tween(380, easing = FastOutSlowInEasing), repeatMode = RepeatMode.Reverse),
                label = "d1"
            )
            val dot2Offset by thinkTransition.animateFloat(
                initialValue = 0f, targetValue = -3.5f,
                animationSpec = infiniteRepeatable(tween(380, delayMillis = 120, easing = FastOutSlowInEasing), repeatMode = RepeatMode.Reverse),
                label = "d2"
            )
            val dot3Offset by thinkTransition.animateFloat(
                initialValue = 0f, targetValue = -3.5f,
                animationSpec = infiniteRepeatable(tween(380, delayMillis = 240, easing = FastOutSlowInEasing), repeatMode = RepeatMode.Reverse),
                label = "d3"
            )

            Surface(
                shape = RoundedCornerShape(18.dp),
                color = Color.Transparent,
                shadowElevation = 5.dp
            ) {
                Row(
                    modifier = Modifier
                        .background(
                            Brush.linearGradient(
                                listOf(Color(0xF5FFFDF9), Color(0xEEF8F0FF))
                            )
                        )
                        .border(
                            1.5.dp,
                            Brush.linearGradient(
                                listOf(Color(0xFFFF5277), Color(0xFF9C27B0))
                            ),
                            RoundedCornerShape(18.dp)
                        )
                        .padding(horizontal = 14.dp, vertical = 8.dp),
                    verticalAlignment = Alignment.CenterVertically
                ) {
                    Icon(
                        imageVector = Icons.Filled.Psychology,
                        contentDescription = null,
                        tint = Color(0xFFFF5277),
                        modifier = Modifier.size(18.dp)
                    )
                    Spacer(modifier = Modifier.width(6.dp))
                    Text(
                        text = "唔... 让${shortPartnerName}想想看哦",
                        color = Color(0xFF281C38),
                        fontSize = 12.sp,
                        fontWeight = FontWeight.Bold
                    )
                    Spacer(modifier = Modifier.width(5.dp))
                    Row(
                        verticalAlignment = Alignment.CenterVertically,
                        horizontalArrangement = Arrangement.spacedBy(2.5.dp)
                    ) {
                        Box(
                            modifier = Modifier
                                .offset(y = dot1Offset.dp)
                                .size(4.dp)
                                .clip(CircleShape)
                                .background(Color(0xFFFF5277))
                        )
                        Box(
                            modifier = Modifier
                                .offset(y = dot2Offset.dp)
                                .size(4.dp)
                                .clip(CircleShape)
                                .background(Color(0xFFFF7597))
                        )
                        Box(
                            modifier = Modifier
                                .offset(y = dot3Offset.dp)
                                .size(4.dp)
                                .clip(CircleShape)
                                .background(Color(0xFFFFB300))
                        )
                    }
                }
            }
        }

        // 4. 顶部 HUD (支持沉浸陪伴淡出)
        AnimatedVisibility(
            visible = isUiVisible,
            enter = fadeIn(),
            exit = fadeOut(),
            modifier = Modifier.align(Alignment.TopCenter)
        ) {
            StatusBadge(
                status = uiState.personaStatus,
                activeModel = uiState.activeModel,
                isAnchored = uiState.spatialAnchor.isAnchored,
                currentEmotion = uiState.visualState.emotion,
                bondLevel = uiState.bondLevel,
                bondExp = uiState.bondExp,
                bondExpNext = uiState.bondExpNext,
                bondTitle = uiState.bondLevelTitle,
                isServerReachable = uiState.isServerReachable,
                onResetAnchor = { viewModel.onResetAnchor() },
                onOpenStore = { viewModel.setStoreOpen(true) },
                onOpenMemoryNotebook = { viewModel.setMemoryNotebookOpen(true) },
                onOpenSettings = { viewModel.setSettingsOpen(true) }
            )
        }

        // 5. 右侧悬浮功能组：3D姿态切换、实景视野感知 (Vision AI) 与纯净 AR 合影
        AnimatedVisibility(
            visible = isUiVisible && hasCameraPermission,
            enter = fadeIn(),
            exit = fadeOut(),
            modifier = Modifier
                .align(Alignment.CenterEnd)
                .padding(end = 16.dp)
        ) {
            Column(
                verticalArrangement = Arrangement.spacedBy(12.dp),
                horizontalAlignment = Alignment.CenterHorizontally
            ) {
                // S. 伴侣 3D 体态切换（已锚定后支持随时切换站姿 / 桌沿坐姿）
                if (uiState.spatialAnchor.isAnchored) {
                    val isSitting = uiState.spatialAnchor.skeletonStance == SkeletonStance.SITTING
                    Column(
                        horizontalAlignment = Alignment.CenterHorizontally,
                        verticalArrangement = Arrangement.spacedBy(3.dp)
                    ) {
                        Box(
                            modifier = Modifier
                                .size(48.dp)
                                .clip(CircleShape)
                                .background(if (isSitting) Color(0xFFFF8F00) else Color(0xE6FFFDF9))
                                .border(1.8.dp, if (isSitting) Color(0xFFFFB300) else Color(0xFF281C38), CircleShape)
                                .clickable { viewModel.onToggleSkeletonStance() },
                            contentAlignment = Alignment.Center
                        ) {
                            Icon(
                                imageVector = if (isSitting) Icons.Filled.AirlineSeatReclineNormal else Icons.Filled.AccessibilityNew,
                                contentDescription = if (isSitting) "当前坐姿 (点击切换站姿)" else "当前站姿 (点击切换坐姿)",
                                tint = if (isSitting) Color.White else Color(0xFF281C38),
                                modifier = Modifier.size(22.dp)
                            )
                        }
                        Text(
                            text = if (isSitting) "坐姿" else "站姿",
                            color = Color.White,
                            fontSize = 9.sp,
                            fontWeight = FontWeight.Bold,
                            modifier = Modifier
                                .clip(RoundedCornerShape(6.dp))
                                .background(Color(0xAA281C38))
                                .padding(horizontal = 5.dp, vertical = 1.dp)
                        )
                    }
                }

                // N. 共享空间：发现附近其他用户的现实替身，并直接互动
                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(3.dp)
                ) {
                    val nearbyCount = uiState.spaceState.visibleNeighbors.size
                    val inRoom = uiState.spaceState.isInRoom
                    Box(
                        modifier = Modifier
                            .size(48.dp)
                            .clip(CircleShape)
                            .background(if (inRoom) Color(0xFF00E5FF) else Color(0xE6FFFDF9))
                            .border(1.8.dp, Color(0xFF00E5FF), CircleShape)
                            .clickable { viewModel.setSpaceDialogOpen(true) },
                        contentAlignment = Alignment.Center
                    ) {
                        Icon(
                            imageVector = Icons.Filled.Groups,
                            contentDescription = "附近的人与共享空间",
                            tint = if (inRoom) Color(0xFF281C38) else Color(0xFF0091EA),
                            modifier = Modifier.size(22.dp)
                        )
                        if (nearbyCount > 0) {
                            Box(
                                modifier = Modifier
                                    .align(Alignment.TopEnd)
                                    .offset(x = 2.dp, y = (-2).dp)
                                    .size(18.dp)
                                    .clip(CircleShape)
                                    .background(Color(0xFFFF5277))
                                    .border(1.dp, Color.White, CircleShape),
                                contentAlignment = Alignment.Center
                            ) {
                                Text(
                                    text = if (nearbyCount > 9) "9+" else "$nearbyCount",
                                    color = Color.White,
                                    fontSize = 8.sp,
                                    fontWeight = FontWeight.Black
                                )
                            }
                        }
                    }
                    Text(
                        text = "附近",
                        color = Color.White,
                        fontSize = 9.sp,
                        fontWeight = FontWeight.Bold,
                        modifier = Modifier
                            .clip(RoundedCornerShape(6.dp))
                            .background(Color(0xAA281C38))
                            .padding(horizontal = 5.dp, vertical = 1.dp)
                    )
                }

                // A. 实景视野多模态交互纽扣 (让二次元伴侣看懂眼前真实场景与物体)
                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(3.dp)
                ) {
                    Box(
                        modifier = Modifier
                            .size(48.dp)
                            .clip(CircleShape)
                            .background(Color(0xE6FFFDF9))
                            .border(1.8.dp, Color(0xFF00E5FF), CircleShape)
                            .clickable {
                                val realCameraBitmap = cameraFrameProvider?.invoke()
                                viewModel.onVisionInteract(realCameraBitmap)
                            },
                        contentAlignment = Alignment.Center
                    ) {
                        Icon(
                            imageVector = Icons.Filled.Visibility,
                            contentDescription = "实景视野感知",
                            tint = Color(0xFF0091EA),
                            modifier = Modifier.size(22.dp)
                        )
                    }
                    Text(
                        text = "看实景",
                        color = Color.White,
                        fontSize = 9.sp,
                        fontWeight = FontWeight.Bold,
                        modifier = Modifier
                            .clip(RoundedCornerShape(6.dp))
                            .background(Color(0xAA281C38))
                            .padding(horizontal = 5.dp, vertical = 1.dp)
                    )
                }

                // B. 纯净 AR 快照合影纽扣
                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(3.dp)
                ) {
                    Box(
                        modifier = Modifier
                            .size(48.dp)
                            .clip(CircleShape)
                            .background(Color(0xE6FFFDF9))
                            .border(1.8.dp, Color(0xFF281C38), CircleShape)
                            .clickable {
                                isShutterFlashing = true
                                coroutineScope.launch {
                                    val quote = uiState.messages.lastOrNull { it.sender != com.persona.ar.data.model.MessageSender.USER }?.text
                                        ?: "我就站在你的现实世界中哦~"
                                    val realCameraBitmap = cameraFrameProvider?.invoke()
                                    val real3DFigureBitmap = figureFrameProvider?.invoke()
                                    val savedUri = withContext(Dispatchers.IO) {
                                        SnapshotHelper.captureAndSavePolaroid(
                                            context = context,
                                            visualState = uiState.visualState,
                                            quote = quote.take(30),
                                            cameraFrameBitmap = realCameraBitmap,
                                            figure3DBitmap = real3DFigureBitmap
                                        )
                                    }
                                    snapshotToastText = if (savedUri != null) {
                                        "拍立得合影已保存至系统相册 (Pictures/PersonaAR)"
                                    } else {
                                        "合影保存失败，请检查相册存储权限"
                                    }
                                }
                            },
                        contentAlignment = Alignment.Center
                    ) {
                        Icon(
                            imageVector = Icons.Filled.CameraAlt,
                            contentDescription = "纯净 AR 合影拍摄",
                            tint = Color(0xFF281C38),
                            modifier = Modifier.size(22.dp)
                        )
                    }
                    Text(
                        text = "合影",
                        color = Color.White,
                        fontSize = 9.sp,
                        fontWeight = FontWeight.Bold,
                        modifier = Modifier
                            .clip(RoundedCornerShape(6.dp))
                            .background(Color(0xAA281C38))
                            .padding(horizontal = 5.dp, vertical = 1.dp)
                    )
                }

                // M. 一键沉浸：隐藏全部 HUD，只保留实景与手办
                Column(
                    horizontalAlignment = Alignment.CenterHorizontally,
                    verticalArrangement = Arrangement.spacedBy(3.dp)
                ) {
                    Box(
                        modifier = Modifier
                            .size(48.dp)
                            .clip(CircleShape)
                            .background(Color(0xE6FFFDF9))
                            .border(1.8.dp, Color(0xFF281C38), CircleShape)
                            .clickable { isUiVisible = false },
                        contentAlignment = Alignment.Center
                    ) {
                        Icon(
                            imageVector = Icons.Filled.VisibilityOff,
                            contentDescription = "一键沉浸模式",
                            tint = Color(0xFF281C38),
                            modifier = Modifier.size(22.dp)
                        )
                    }
                    Text(
                        text = "沉浸",
                        color = Color.White,
                        fontSize = 9.sp,
                        fontWeight = FontWeight.Bold,
                        modifier = Modifier
                            .clip(RoundedCornerShape(6.dp))
                            .background(Color(0xAA281C38))
                            .padding(horizontal = 5.dp, vertical = 1.dp)
                    )
                }
            }
        }

        // 5.1 沉浸模式退出入口：HUD 隐藏后保留一个轻量按钮，不用只靠双击摸索
        if (!isUiVisible) {
            Row(
                modifier = Modifier
                    .align(Alignment.TopEnd)
                    .padding(top = 92.dp, end = 16.dp)
                    .clip(RoundedCornerShape(20.dp))
                    .background(Color(0xCC281C38))
                    .clickable { isUiVisible = true }
                    .padding(horizontal = 12.dp, vertical = 8.dp),
                verticalAlignment = Alignment.CenterVertically
            ) {
                Icon(
                    imageVector = Icons.Filled.Visibility,
                    contentDescription = null,
                    tint = Color.White,
                    modifier = Modifier.size(16.dp)
                )
                Spacer(modifier = Modifier.width(6.dp))
                Text(
                    text = "退出沉浸",
                    color = Color.White,
                    fontSize = 11.sp,
                    fontWeight = FontWeight.Bold
                )
            }
        }

        // 6. 底部聊天对白与主对讲区域 (支持沉浸陪伴淡出)
        AnimatedVisibility(
            visible = isUiVisible,
            enter = fadeIn(),
            exit = fadeOut(),
            modifier = Modifier
                .align(Alignment.BottomCenter)
                .fillMaxWidth()
        ) {
            Column(modifier = Modifier.fillMaxWidth()) {
                // 动作抽屉本身占半屏高，展开时收起对白气泡，避免文字被压住
                AnimatedVisibility(
                    visible = !actionDrawerOpen,
                    enter = fadeIn(),
                    exit = fadeOut()
                ) {
                    ChatOverlay(
                        messages = uiState.messages,
                        displayMode = uiState.bubbleDisplayMode,
                        isSpeaking = uiState.isSpeaking,
                        partnerName = uiState.visualState.name.ifBlank { "星野 Hoshino" },
                        partnerColorHex = uiState.visualState.model?.previewColorHex ?: "#FF5277",
                        currentEmotion = uiState.visualState.emotion,
                        streamingText = uiState.streamingText,
                        modifier = Modifier.fillMaxWidth()
                    )
                }

                VoiceInputBar(
                    voiceMode = uiState.voiceMode,
                    isRecording = uiState.isRecording,
                    isContinuousActive = uiState.isContinuousActive,
                    isUserSpeaking = uiState.isUserSpeaking,
                    micVolume = uiState.micVolume,
                    isLoading = uiState.isLoading,
                    onSendMessage = { text -> viewModel.sendMessage(text) },
                    onToggleContinuous = { viewModel.toggleContinuousListening() },
                    onStartHoldVoice = { viewModel.startHoldRecording() },
                    onStopHoldVoice = { viewModel.stopHoldRecording() },
                    onTouchPart = { part -> viewModel.onTouchPart(part) },
                    onPreviewAction = { action -> viewModel.previewAction(action) },
                    onInteractSheetChange = { open -> actionDrawerOpen = open },
                    modifier = Modifier.fillMaxWidth()
                )
            }
        }

        // 7. 快门白闪特效与拍摄成功提示
        if (isShutterFlashing) {
            Box(
                modifier = Modifier
                    .fillMaxSize()
                    .background(Color.White.copy(alpha = 0.85f))
            )
            LaunchedEffect(Unit) {
                delay(120)
                isShutterFlashing = false
            }
        }

        // 用户已经成功把伙伴召唤出来 → 说明引导已经达成，自动收起（不必再点「知道啦」）
        LaunchedEffect(uiState.spatialAnchor.isAnchored) {
            if (uiState.spatialAnchor.isAnchored && !uiState.onboardingDone) {
                viewModel.dismissOnboarding()
            }
        }

        // 首次使用引导：只出现一次，说明「扫平面 → 轻触召唤 → 长按拖动/旋转」三步
        if (isUiVisible && !uiState.onboardingDone) {
            Column(
                modifier = Modifier
                    .align(Alignment.BottomCenter)
                    .padding(horizontal = 18.dp)
                    .padding(bottom = 200.dp)
                    .clip(RoundedCornerShape(18.dp))
                    .background(Color(0xF7FFFDF9))
                    .border(1.5.dp, Color(0xFF281C38), RoundedCornerShape(18.dp))
                    .padding(start = 16.dp, end = 16.dp, top = 14.dp, bottom = 8.dp),
                verticalArrangement = Arrangement.spacedBy(6.dp)
            ) {
                Text(
                    text = "第一次见面？三步把她请到桌上",
                    color = Color(0xFF281C38),
                    fontSize = 13.sp,
                    fontWeight = FontWeight.Black
                )
                Text(
                    text = "① 手机对着桌面慢慢平移，等锚点环出现\n② 轻触画面召唤伙伴\n③ 长按伙伴进入调整，再拖动移动；双指旋转 / 缩放",
                    color = Color(0xFF6B587B),
                    fontSize = 11.sp,
                    lineHeight = 17.sp
                )
                Row(modifier = Modifier.align(Alignment.End)) {
                    TextButton(onClick = { viewModel.dismissOnboarding() }) {
                        Text(
                            text = "知道啦",
                            color = Color(0xFFFF4E8E),
                            fontSize = 12.sp,
                            fontWeight = FontWeight.Black
                        )
                    }
                }
            }
        }

        // 切换人格后新外观仍在准备：给出明确提示，避免「点了没反应」
        if (isUiVisible && uiState.isFigureLoading) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                modifier = Modifier
                    .align(Alignment.Center)
                    .clip(RoundedCornerShape(16.dp))
                    .background(Color(0xE6281C38))
                    .padding(horizontal = 16.dp, vertical = 10.dp)
            ) {
                CircularProgressIndicator(
                    modifier = Modifier.size(14.dp),
                    strokeWidth = 2.dp,
                    color = Color(0xFF00E5FF)
                )
                Text(
                    text = "正在准备 ${uiState.activeModel?.name ?: "伙伴"} 的专属外观…",
                    color = Color.White,
                    fontSize = 12.sp,
                    fontWeight = FontWeight.Bold
                )
            }
        }

        snapshotToastText?.let { toastMsg ->
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(6.dp),
                modifier = Modifier
                    .align(Alignment.Center)
                    .clip(RoundedCornerShape(16.dp))
                    .background(Color(0xE6281C38))
                    .padding(horizontal = 18.dp, vertical = 10.dp)
            ) {
                Icon(
                    imageVector = Icons.Filled.PhotoCamera,
                    contentDescription = null,
                    tint = Color.White,
                    modifier = Modifier.size(16.dp)
                )
                Text(
                    text = toastMsg,
                    color = Color.White,
                    fontSize = 12.sp,
                    fontWeight = FontWeight.Bold
                )
            }
            LaunchedEffect(toastMsg) {
                delay(2200)
                snapshotToastText = null
            }
        }

        // 错误或权限提示条
        uiState.errorMessage?.let { errMsg ->
            Row(
                verticalAlignment = Alignment.CenterVertically,
                horizontalArrangement = Arrangement.spacedBy(8.dp),
                modifier = Modifier
                    .align(Alignment.TopCenter)
                    .padding(top = 74.dp, start = 16.dp, end = 16.dp)
                    .clip(RoundedCornerShape(14.dp))
                    .background(Color(0xF2FFF3E0))
                    .border(1.5.dp, Color(0xFFFF6D00), RoundedCornerShape(14.dp))
                    .clickable { viewModel.dismissError() }
                    .padding(horizontal = 14.dp, vertical = 8.dp)
            ) {
                Icon(
                    imageVector = Icons.Filled.Warning,
                    contentDescription = null,
                    tint = Color(0xFFE65100),
                    modifier = Modifier.size(16.dp)
                )
                Text(
                    text = errMsg,
                    color = Color(0xFF4E2600),
                    fontSize = 11.5.sp,
                    fontWeight = FontWeight.Bold
                )
            }
            LaunchedEffect(errMsg) {
                delay(4000)
                viewModel.dismissError()
            }
        }

        // 8. 羁绊进阶升级祝贺横幅
        uiState.bondLevelUpNotice?.let { notice ->
            Box(
                modifier = Modifier
                    .align(Alignment.TopCenter)
                    .padding(top = 70.dp)
                    .clip(RoundedCornerShape(16.dp))
                    .background(Color(0xFFFFF0F5))
                    .border(2.dp, Color(0xFFFF4E8E), RoundedCornerShape(16.dp))
                    .clickable { viewModel.dismissBondNotice() }
                    .padding(horizontal = 16.dp, vertical = 8.dp)
            ) {
                Text(
                    text = notice,
                    color = Color(0xFF281C38),
                    fontSize = 13.sp,
                    fontWeight = FontWeight.Black
                )
            }
            LaunchedEffect(notice) {
                delay(3500)
                viewModel.dismissBondNotice()
            }
        }

        // 9. 触碰互动即时浮空动画粒子 (Floating Touch & Bond FX - 严格在点击处绽放并随风浮空)
        uiState.floatingTouchFx.forEach { fx ->
            val animProgress = remember(fx.id) { Animatable(0f) }
            LaunchedEffect(fx.id) {
                animProgress.animateTo(1f, animationSpec = tween(1100, easing = LinearOutSlowInEasing))
            }
            val targetX = (maxWidth * fx.x).coerceIn(50.dp, maxWidth - 50.dp)
            val baseY = (maxHeight * fx.y).coerceIn(80.dp, maxHeight - 120.dp)
            val offsetY = baseY - (70.dp * animProgress.value)
            val alpha = (1f - animProgress.value).coerceIn(0f, 1f)
            val scale = (0.7f + (1f - animProgress.value) * 0.35f).coerceIn(0.5f, 1.05f)

            Box(
                modifier = Modifier
                    .offset(x = targetX - 45.dp, y = offsetY)
                    .alpha(alpha)
                    .scale(scale)
                    .clip(RoundedCornerShape(16.dp))
                    .background(
                        Brush.horizontalGradient(
                            listOf(Color(0xFFFF5277), Color(0xFFFF2A6D))
                        )
                    )
                    .border(1.5.dp, Color(0xFF281C38), RoundedCornerShape(16.dp))
                    .padding(horizontal = 12.dp, vertical = 6.dp)
            ) {
                Row(
                    verticalAlignment = Alignment.CenterVertically,
                    horizontalArrangement = Arrangement.spacedBy(4.dp)
                ) {
                    Icon(
                        imageVector = Icons.Filled.Favorite,
                        contentDescription = null,
                        tint = Color.White,
                        modifier = Modifier.size(12.dp)
                    )
                    Text(
                        text = fx.text,
                        color = Color.White,
                        fontSize = 11.5.sp,
                        fontWeight = FontWeight.Black
                    )
                }
            }
        }

        // 9.5 共享空间状态提示：等待对方校准 / 操作反馈
        if (uiState.spaceState.waitingForPeer) {
            Row(
                verticalAlignment = Alignment.CenterVertically,
                modifier = Modifier
                    .align(Alignment.TopCenter)
                    .padding(top = 152.dp)
                    .clip(RoundedCornerShape(16.dp))
                    .background(Color(0xF2281C38))
                    .border(1.2.dp, Color(0xFF00E5FF), RoundedCornerShape(16.dp))
                    .clickable { viewModel.cancelSpaceCalibration() }
                    .padding(horizontal = 14.dp, vertical = 8.dp)
            ) {
                Text(
                    text = "已提交校准点，等待对方在相同两点采集 · 点击取消",
                    color = Color.White,
                    fontSize = 11.sp,
                    fontWeight = FontWeight.Medium
                )
            }
        }

        uiState.spaceState.toastText?.let { toast ->
            Row(
                verticalAlignment = Alignment.CenterVertically,
                modifier = Modifier
                    .align(Alignment.TopCenter)
                    .padding(top = 206.dp)
                    .clip(RoundedCornerShape(16.dp))
                    .background(Color(0xF2FFFDF9))
                    .border(1.6.dp, Color(0xFF00E5FF), RoundedCornerShape(16.dp))
                    .padding(horizontal = 14.dp, vertical = 7.dp)
            ) {
                Text(
                    text = toast,
                    color = Color(0xFF281C38),
                    fontSize = 11.sp,
                    fontWeight = FontWeight.Black
                )
            }
        }

        // 9.6 点击附近替身名牌后的快捷互动面板
        val interactionAvatar = remoteAvatars.firstOrNull { it.id == uiState.spaceState.interactionTargetId }
        if (interactionAvatar != null) {
            SpaceInteractionSheet(
                avatar = interactionAvatar,
                onDismiss = { viewModel.setSpaceInteractionTarget(null) },
                onInteract = { id, kind -> viewModel.onSpaceInteract(id, kind) }
            )
        }

        // 10. 弹窗层
        if (uiState.spaceState.isDialogOpen) {
            val space = uiState.spaceState
            SpaceDialog(
                state = SpaceDialogState(
                    roomCode = space.roomCode,
                    calibrated = space.calibrated,
                    isHost = space.isHost,
                    selfCalibrated = space.selfCalibrated,
                    waitingForPeer = space.waitingForPeer,
                    calibrationStep = space.calibrationStep,
                    participants = space.participants,
                    selfId = space.selfId,
                    battle = space.battle,
                    battleLastEvent = space.battleLastEvent,
                    battleTarget = space.battleTarget,
                    lastInteractionText = null,
                    errorText = space.errorText,
                    isBusy = space.isBusy
                ),
                onDismiss = { viewModel.setSpaceDialogOpen(false) },
                onCreateRoom = { viewModel.createSpaceRoom() },
                onJoinRoom = { code -> viewModel.joinSpaceRoom(code) },
                onLeaveRoom = { viewModel.leaveSpaceRoom() },
                onStartCalibration = { viewModel.startSpaceCalibration() },
                onCancelCalibration = { viewModel.cancelSpaceCalibration() },
                onInteract = { targetId, kind -> viewModel.onSpaceInteract(targetId, kind) },
                onStartBattle = { viewModel.startBattle() },
                onBattleAttack = { targetId -> viewModel.battleAttack(targetId) },
                onBattleGuard = { viewModel.battleGuard() },
                onEndBattle = { viewModel.endBattle() }
            )
        }

        if (uiState.isMemoryNotebookOpen) {
            MemoryNotebookDialog(
                partnerName = uiState.activeModel?.name ?: uiState.personaStatus?.name ?: "星野",
                bondLevel = uiState.bondLevel,
                bondTitle = uiState.bondLevelTitle,
                memories = uiState.memories,
                isLoading = uiState.isMemoryLoading,
                onDismiss = { viewModel.setMemoryNotebookOpen(false) },
                onCreateMemory = { content, category, importance ->
                    viewModel.createMemory(content, category, importance)
                },
                onDeleteMemory = { id ->
                    viewModel.deleteMemory(id)
                }
            )
        }

        if (uiState.isStoreOpen) {
            PersonaStoreDialog(
                activeModel = uiState.activeModel,
                installedModels = uiState.installedModels,
                storeModels = uiState.storeModels,
                downloadStates = uiState.downloadStates,
                onDismiss = { viewModel.setStoreOpen(false) },
                onSwitchModel = { id ->
                    viewModel.switchPersonaModel(id)
                    viewModel.setStoreOpen(false)
                },
                onInstallModel = { id ->
                    viewModel.installModelFromStore(id)
                },
                onRemoveModel = { id ->
                    viewModel.removeDownloadedModel(id)
                }
            )
        }

        if (uiState.isSettingsOpen) {
            SettingsDialog(
                partnerName = shortPartnerName,
                currentStance = uiState.spatialAnchor.skeletonStance,
                currentVoiceMode = uiState.voiceMode,
                currentBubbleMode = uiState.bubbleDisplayMode,
                currentShowDirectionHint = uiState.showDirectionHint,
                currentShowGuideHints = uiState.showGuideHints,
                currentShowNearbyTags = uiState.showNearbyTags,
                currentLongPressHaptic = uiState.longPressHaptic,
                currentServerUrl = uiState.serverBaseUrl,
                isServerReachable = uiState.isServerReachable,
                isServerProbing = uiState.isServerProbing,
                serverProbeOk = uiState.serverProbeOk,
                serverProbeStatus = uiState.serverProbeStatus,
                currentLlmProvider = uiState.llmProvider,
                currentLlmBaseUrl = uiState.llmBaseUrl,
                currentLlmApiKey = uiState.llmApiKey,
                currentLlmModel = uiState.llmModel,
                currentAsrProvider = uiState.asrProvider,
                currentAsrBaseUrl = uiState.asrBaseUrl,
                currentAsrApiKey = uiState.asrApiKey,
                currentAsrModel = uiState.asrModel,
                currentAsrLanguage = uiState.asrLanguage,
                currentAuthUsername = uiState.authUsername,
                currentBalanceFen = uiState.balanceFen,
                authTodayCalls = uiState.authTodayCalls,
                authTodayCostFen = uiState.authTodayCostFen,
                isLoggedIn = uiState.isLoggedIn,
                isAuthLoading = uiState.isAuthLoading,
                authMessage = uiState.authMessage,
                currentInviteCode = uiState.inviteCode,
                checkinCheckedInToday = uiState.checkinCheckedInToday,
                checkinAmountFen = uiState.checkinAmountFen,
                checkinStreak = uiState.checkinStreak,
                isCheckinLoading = uiState.isCheckinLoading,
                membershipActive = uiState.membershipActive,
                membershipPlan = uiState.membershipPlan,
                membershipExpiresAt = uiState.membershipExpiresAt,
                membershipDiscountPercent = uiState.membershipDiscountPercent,
                membershipPlans = uiState.membershipPlans,
                isMembershipLoading = uiState.isMembershipLoading,
                onPurchaseMembership = { planId -> viewModel.purchaseMembership(planId) },
                authSuccessMessage = uiState.authSuccessMessage,
                passwordChangeSuccessCount = uiState.passwordChangeSuccessCount,
                onLogin = { u, pw -> viewModel.login(u, pw) },
                onRegister = { u, pw, invite -> viewModel.register(u, pw, invite) },
                onRedeem = { code -> viewModel.redeem(code) },
                onOpenPay = { viewModel.openPayDialog() },
                onLogout = { viewModel.logout() },
                onCheckin = { viewModel.checkIn() },
                onOpenBilling = { viewModel.openBilling() },
                onExportAccount = { viewModel.exportAccountData() },
                onDeleteAccount = { password, confirmForfeit -> viewModel.deleteAccount(password, confirmForfeit) },
                onChangePassword = { oldPw, newPw -> viewModel.changePassword(oldPw, newPw) },
                onDismiss = { viewModel.setSettingsOpen(false) },
                onSelectVoiceMode = { mode -> viewModel.setVoiceMode(mode) },
                onSelectBubbleMode = { mode -> viewModel.setBubbleDisplayMode(mode) },
                onToggleDirectionHint = { enabled -> viewModel.setShowDirectionHint(enabled) },
                onToggleGuideHints = { enabled -> viewModel.setShowGuideHints(enabled) },
                onToggleNearbyTags = { enabled -> viewModel.setShowNearbyTags(enabled) },
                onToggleLongPressHaptic = { enabled -> viewModel.setLongPressHaptic(enabled) },
                onUpdateServerUrl = { url -> viewModel.updateServerUrl(url) },
                onTestServerConnection = { url, lp, lbu, lk, lm ->
                    viewModel.testServerConnection(url, lp, lbu, lk, lm)
                },
                onUpdateLlmConfig = { provider, baseUrl, apiKey, model ->
                    viewModel.updateLlmConfig(provider, baseUrl, apiKey, model)
                },
                onUpdateAsrConfig = { provider, baseUrl, apiKey, model ->
                    viewModel.updateAsrConfig(provider, baseUrl, apiKey, model)
                },
                onApplySettings = { url, lp, lbu, lk, lm, ap, abu, ak, am, al ->
                    viewModel.applySettings(url, lp, lbu, lk, lm, ap, abu, ak, am, al)
                },
                onPreviewAction = { action -> viewModel.previewAction(action) },
                onStand = { viewModel.setSkeletonStance(SkeletonStance.STANDING) },
                onSit = { viewModel.setSkeletonStance(SkeletonStance.SITTING) }
            )
        }

        val visibleAnnouncement = AnnouncementPolicy.nextVisible(uiState.announcements, uiState.dismissedAnnouncementIds)
        if (visibleAnnouncement != null) {
            AlertDialog(
                onDismissRequest = { viewModel.dismissAnnouncement(visibleAnnouncement.id) },
                title = { Text(text = visibleAnnouncement.title.ifBlank { "公告" }, fontWeight = FontWeight.Bold) },
                text = { Text(text = visibleAnnouncement.body, fontSize = 14.sp) },
                confirmButton = {
                    TextButton(onClick = { viewModel.dismissAnnouncement(visibleAnnouncement.id) }) {
                        Text("知道了")
                    }
                }
            )
        }

        if (uiState.isPayDialogOpen) {
            PayDialog(
                phase = uiState.payPhase,
                providers = uiState.payProviders,
                presetsFen = uiState.payPresetsFen,
                selectedAmountFen = uiState.paySelectedAmountFen,
                selectedProviderId = uiState.paySelectedProviderId,
                isDebug = BuildConfig.DEBUG,
                payUrlToOpen = uiState.payUrlToOpen,
                message = uiState.payMessage,
                onDismiss = { viewModel.closePayDialog() },
                onSelectAmount = { fen -> viewModel.selectPayAmount(fen) },
                onSelectProvider = { id -> viewModel.selectPayProvider(id) },
                onCreateOrder = { viewModel.createPayOrder() },
                onRetry = { viewModel.retryPay() },
                onCheckNow = { viewModel.onPayResume() },
                onPayUrlConsumed = { viewModel.consumePayUrl() }
            )
        }

        if (uiState.isLedgerOpen) {
            BillingDialog(
                entries = uiState.ledgerEntries,
                hasMore = uiState.ledgerHasMore,
                isLoading = uiState.isLedgerLoading,
                isLoadingMore = uiState.isLedgerLoadingMore,
                errorMessage = uiState.ledgerError,
                onDismiss = { viewModel.closeBilling() },
                onLoadMore = { viewModel.loadMoreLedger() },
                onRetry = { viewModel.refreshLedger() }
            )
        }
    }
}
