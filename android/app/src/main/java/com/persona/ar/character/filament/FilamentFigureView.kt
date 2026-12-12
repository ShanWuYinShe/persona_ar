package com.persona.ar.character.filament

import android.graphics.Bitmap
import android.util.Log
import android.view.Choreographer
import android.view.TextureView
import androidx.compose.foundation.layout.Spacer
import androidx.compose.runtime.*
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalContext
import androidx.compose.ui.viewinterop.AndroidView
import com.google.android.filament.android.UiHelper
import com.persona.ar.data.model.PersonaModelManifest
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext

private const val TAG = "FilamentFigureView"

/**
 * 真 3D 手办 Compose 层：TextureView 承载透明 Filament SwapChain，
 * Choreographer 驱动每帧渲染，暴露 GPU 拾取接口、头顶屏幕投影坐标与透明 3D 帧截图句柄（供真 3D 合影）。
 */
@Composable
fun FilamentFigureView(
    frameState: FigureFrameState,
    modelAssetPath: String?,
    activeModel: PersonaModelManifest? = null,
    modifier: Modifier = Modifier,
    /** 首次/切换后的模型资产安装完成（用于收起「正在准备外观」提示） */
    onModelReady: () -> Unit = {},
    onHeadScreenPosition: ((Float, Float) -> Unit)? = null,
    onPickPartRequestReady: (((Int, Int, (FigurePickResult) -> Unit) -> Unit) -> Unit)? = null,
    onFigureCaptureReady: (((() -> Bitmap?)) -> Unit)? = null
) {
    // 换角色时在同一 Scene 内二次 createAsset，新资产的渲染实体会继承上一份资产的残留变换
    // （实测世界缩放 0.2 → 0.005，模型缩成几十像素）。直接在原场景换资产无法干净复原，
    // 因此在角色变化时先卸载 3D 视图、等旧场景销毁后再挂一套全新场景（等价冷启动）。
    val modelKey = activeModel?.let { "${it.id}:${it.version}" } ?: modelAssetPath ?: "local"
    var showScene by remember { mutableStateOf(true) }
    var generation by remember { mutableIntStateOf(0) }
    var initialized by remember { mutableStateOf(false) }
    LaunchedEffect(modelKey) {
        if (!initialized) {
            initialized = true
            return@LaunchedEffect
        }
        showScene = false
        withFrameNanos { }
        withFrameNanos { }
        generation++
        showScene = true
    }
    if (showScene) {
        key(generation) {
            FilamentFigureViewScene(
                frameState = frameState,
                modelAssetPath = modelAssetPath,
                activeModel = activeModel,
                modifier = modifier,
                onModelReady = onModelReady,
                onHeadScreenPosition = onHeadScreenPosition,
                onPickPartRequestReady = onPickPartRequestReady,
                onFigureCaptureReady = onFigureCaptureReady
            )
        }
    }
}

@Composable
private fun FilamentFigureViewScene(
    frameState: FigureFrameState,
    modelAssetPath: String?,
    activeModel: PersonaModelManifest? = null,
    modifier: Modifier = Modifier,
    onModelReady: () -> Unit = {},
    onHeadScreenPosition: ((Float, Float) -> Unit)? = null,
    onPickPartRequestReady: (((Int, Int, (FigurePickResult) -> Unit) -> Unit) -> Unit)? = null,
    onFigureCaptureReady: (((() -> Bitmap?)) -> Unit)? = null
) {
    val context = LocalContext.current
    val scene = remember {
        runCatching { FigureScene(context.applicationContext) }
            .onFailure { Log.e(TAG, "Filament 场景创建失败", it) }
            .getOrNull()
    }
    if (scene == null) {
        Spacer(modifier)
        return
    }

    val uiHelper = remember {
        UiHelper(UiHelper.ContextErrorPolicy.DONT_CHECK).apply {
            isOpaque = false
            setRenderCallback(scene.surfaceCallback)
        }
    }
    val latestFrame by rememberUpdatedState(frameState)
    val latestHeadCallback by rememberUpdatedState(onHeadScreenPosition)
    val textureViewRef = remember { mutableStateOf<TextureView?>(null) }

    DisposableEffect(scene) {
        onPickPartRequestReady?.invoke { x, y, cb ->
            scene.requestPick(x, y, cb)
        }
        onFigureCaptureReady?.invoke {
            textureViewRef.value?.bitmap
        }

        val choreographer = Choreographer.getInstance()
        val callback = object : Choreographer.FrameCallback {
            override fun doFrame(nanos: Long) {
                scene.render(latestFrame.copy(timeNanos = nanos))
                latestHeadCallback?.invoke(scene.latestHeadScreenX, scene.latestHeadScreenY)
                choreographer.postFrameCallback(this)
            }
        }
        choreographer.postFrameCallback(callback)
        onDispose {
            choreographer.removeFrameCallback(callback)
            uiHelper.detach()
            scene.destroy()
        }
    }

    LaunchedEffect(
        scene,
        modelAssetPath,
        activeModel?.id,
        activeModel?.version,
        activeModel?.hairColorHex,
        activeModel?.eyeColorHex,
        activeModel?.skirtColorHex,
        activeModel?.previewColorHex
    ) {
        val path = modelAssetPath ?: return@LaunchedEffect
        val targetModel = activeModel
        val model = withContext(Dispatchers.IO) {
            runCatching { scene.loadModelAsset(path, targetModel) }
                .onFailure { Log.e(TAG, "读取/解析模型失败: $path (${targetModel?.id})", it) }
                .getOrNull()
        }
        model?.let {
            scene.installAsset(it)
            onModelReady()
        }
    }

    // 附近替身复用本机手办同一份 FilamentAsset（单 GLB），每个 persona 只加载关键覆盖贴图。
    // 本地模型切换时 key 变化，会先挂起 specs，等新 asset 就绪后由 RemoteFigureGroup 补建实例。
    val remoteSpecs = frameState.remoteFigures.take(MAX_REMOTE_FIGURES)
    val remoteLoadKey = remoteSpecs.joinToString("|") { "${it.id}:${it.assetKey}" } +
        "|local:${modelAssetPath}:${activeModel?.id}:${activeModel?.version}:" +
        "${activeModel?.hairColorHex}:${activeModel?.eyeColorHex}:${activeModel?.skirtColorHex}:${activeModel?.previewColorHex}"
    LaunchedEffect(scene, remoteLoadKey) {
        val baseReq = scene.remoteBaseRequest(remoteSpecs)
        if (baseReq != null) {
            val baseModel = withContext(Dispatchers.IO) {
                runCatching { scene.loadModelAsset(baseReq.modelAssetPath, null) }
                    .onFailure { Log.e(TAG, "加载附近替身共享 GLB 失败: ${baseReq.modelAssetPath}", it) }
                    .getOrNull()
            }
            if (baseModel != null) scene.installRemoteBase(baseModel)
        }
        for (spec in remoteSpecs) {
            val look = withContext(Dispatchers.IO) {
                runCatching { scene.loadRemoteLook(spec.manifest, spec.modelAssetPath) }
                    .onFailure { Log.e(TAG, "加载附近替身贴图失败: ${spec.manifest?.id}", it) }
                    .getOrNull()
            }
            scene.assignRemoteFigure(spec, look)
        }
        scene.releaseUnusedRemoteFigures(remoteSpecs.map { it.id }.toSet())
    }

    AndroidView(
        factory = { ctx ->
            TextureView(ctx).also {
                it.isOpaque = false
                textureViewRef.value = it
                uiHelper.attachTo(it)
            }
        },
        modifier = modifier
    )
}
