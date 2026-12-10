package com.persona.ar.ar

import android.content.Context
import android.util.Log
import com.huawei.hiar.ARAnchor
import com.huawei.hiar.ARConfigBase
import com.huawei.hiar.AREnginesApk
import com.huawei.hiar.ARFrame
import com.huawei.hiar.ARHitResult
import com.huawei.hiar.ARPlane
import com.huawei.hiar.ARPose
import com.huawei.hiar.ARSession
import com.huawei.hiar.ARWorldTrackingConfig
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlin.math.abs
import kotlin.math.asin
import kotlin.math.atan
import kotlin.math.atan2
import kotlin.math.hypot
import kotlin.math.sqrt

/**
 * 华为 AR Engine 空间追踪适配器。
 *
 * 只在设备已安装并支持 AR Engine 时启用；负责 ARSession 生命周期、
 * 相机纹理绑定、相机位姿、平面/语义与命中结果到 [ARSpatialAnchor] 的映射。
 * 非华为设备不会创建该类实例，继续使用 [UniversalSensorSurfaceTracker]。
 */
class HuaweiAREngineSession(private val context: Context) {

    companion object {
        private const val TAG = "HuaweiAREngine"

        /** AR Engine 服务是否已安装且可用；不抛异常，供路由层安全判断。 */
        fun isAvailable(context: Context): Boolean {
            val ready = runCatching { AREnginesApk.isAREngineApkReady(context) }
            Log.i(TAG, "isAvailable ctx=${context.javaClass.simpleName} ready=${ready.getOrNull()} err=${ready.exceptionOrNull()?.javaClass?.simpleName}")
            return ready.getOrDefault(false)
        }
    }

    private var session: ARSession? = null
    @Volatile private var anchor: ARAnchor? = null
    private var lastFrame: ARFrame? = null
    @Volatile private var pendingPlacement: FloatArray? = null
    @Volatile private var dragWorld: FloatArray? = null
    @Volatile private var pendingAnchorWorld: FloatArray? = null
    private var dragActive = false
    private var dragPlaneY = 0f
    @Volatile private var cameraTextureReady = false
    @Volatile private var sessionResumed = false
    private var displayWidth = 1
    private var displayHeight = 1
    private var displayRotation = 0
    private var frameCount = 0L
    private val dragLastScreen = FloatArray(2)
    /** 抓取偏移（世界 x/z）：按下点落点与模型当前位置之差，拖拽全程保持不变 */
    private var dragGrabOffsetX = 0f
    private var dragGrabOffsetZ = 0f

    private val _spatialAnchor = MutableStateFlow(
        ARSpatialAnchor(
            trackerType = ARTrackerType.HUAWEI_AR_ENGINE,
            planeTypeDescription = "华为 AR Engine"
        )
    )
    val spatialAnchor: StateFlow<ARSpatialAnchor> = _spatialAnchor.asStateFlow()

    private val _trackingStatus = MutableStateFlow(ARTrackingStatus.INITIALIZING)
    val trackingStatus: StateFlow<ARTrackingStatus> = _trackingStatus.asStateFlow()

    /** 主线程调用：创建并配置 ARSession。 */
    fun start(): Boolean {
        if (session != null) return true
        return runCatching {
            val ar = ARSession(context)
            val config = ARWorldTrackingConfig(ar).apply {
                planeFindingMode = ARConfigBase.PlaneFindingMode.HORIZONTAL_ONLY
            }
            ar.configure(config)
            session = ar
            _trackingStatus.value = ARTrackingStatus.SEARCHING_PLANE
            true
        }.onFailure { Log.e(TAG, "ARSession create failed", it) }.getOrDefault(false)
    }

    /**
     * GL 线程创建相机纹理后回调主线程：绑定相机纹理并 resume。
     * AR Engine 与 CameraX 不能同时占用相机，因此华为路径必须由 AR Engine 提供纹理。
     */
    fun attachCameraTexture(textureId: Int, width: Int, height: Int, rotation: Int): Boolean {
        val ar = session ?: return false
        displayWidth = width.coerceAtLeast(1)
        displayHeight = height.coerceAtLeast(1)
        displayRotation = rotation
        return runCatching {
            ar.setCameraTextureName(textureId)
            ar.setDisplayGeometry(displayRotation, displayWidth, displayHeight)
            // surface 重建时会再次 attach；此时 session 已 resume，不能重复 resume。
            if (!sessionResumed) {
                ar.resume()
                sessionResumed = true
            }
            cameraTextureReady = true
            Log.i(TAG, "camera texture attached ${displayWidth}x${displayHeight} rotation=$displayRotation resumed=$sessionResumed")
            true
        }.onFailure { Log.e(TAG, "attach camera texture failed", it) }.getOrDefault(false)
    }

    fun onResume() {
        if (!cameraTextureReady || sessionResumed) return
        runCatching {
            session?.resume()
            sessionResumed = true
            Log.i(TAG, "session resumed by lifecycle")
        }.onFailure { Log.e(TAG, "resume failed", it) }
    }

    fun onPause() {
        runCatching { session?.pause() }.onFailure { Log.e(TAG, "pause failed", it) }
        sessionResumed = false
    }

    fun onDestroy() {
        runCatching { anchor?.detach() }
        anchor = null
        pendingAnchorWorld = null
        dragWorld = null
        dragActive = false
        runCatching { session?.stop() }
        session = null
        cameraTextureReady = false
        sessionResumed = false
    }

    /** GL 线程调用：更新相机纹理/位姿，并处理挂起的放置请求。 */
    fun update(width: Int, height: Int, rotation: Int, cameraTextureId: Int): ARFrame? {
        val safeW = width.coerceAtLeast(1)
        val safeH = height.coerceAtLeast(1)
        val geometryChanged = safeW != displayWidth || safeH != displayHeight || rotation != displayRotation
        displayWidth = safeW
        displayHeight = safeH
        displayRotation = rotation
        val ar = session ?: return null
        return runCatching {
            // AR Engine 文档要求 camera texture 在 GL 线程每帧绑定后再 update；
            // 但 setDisplayGeometry 只在尺寸/旋转变化时调用，避免每帧重置内部跟踪状态。
            ar.setCameraTextureName(cameraTextureId)
            if (geometryChanged) ar.setDisplayGeometry(displayRotation, displayWidth, displayHeight)
            val frame = ar.update()
            lastFrame = frame
            frameCount++
            pendingPlacement?.let {
                pendingPlacement = null
                placeLocked(frame, it[0], it[1])
            }
            publishLocked(frame)
            frame
        }.onFailure { Log.e(TAG, "frame update failed", it) }.getOrNull()
    }

    /** UI 线程调用：请求在下一帧做命中检测并锚定。 */
    fun requestPlacement(screenX: Float, screenY: Float) {
        pendingPlacement = floatArrayOf(screenX.coerceIn(0f, 1f), screenY.coerceIn(0f, 1f))
    }

    /** UI 线程调用：开始拖拽已放置的模型，锁定当前桌面平面高度，并记录手指抓取点与模型的偏移。 */
    fun beginDrag(screenX: Float = 0.5f, screenY: Float = 0.5f) {
        val current = _spatialAnchor.value
        if (anchor == null && !current.isAnchored) return
        dragActive = true
        dragPlaneY = if (anchor != null) current.worldAnchorY else current.cameraPosY - 0.45f
        dragWorld = floatArrayOf(current.worldAnchorX, current.worldAnchorY, current.worldAnchorZ)
        // 抓取偏移：按下点对应的桌面落点与模型当前位置之差，后续每帧都加上它，
        // 保证「抓哪跟哪」——手指相对模型的位置全程不变，而不是把脚底硬拽到指尖。
        dragGrabOffsetX = 0f
        dragGrabOffsetZ = 0f
        val hit = FloatArray(3)
        rayPlaneHit(screenX.coerceIn(0f, 1f), screenY.coerceIn(0f, 1f), hit)
        dragGrabOffsetX = current.worldAnchorX - hit[0]
        dragGrabOffsetZ = current.worldAnchorZ - hit[2]
    }

    /** UI 线程调用：拖拽跟手；用相机基与视线求交固定桌面平面，不依赖帧间尺度递推。 */
    fun dragTo(screenX: Float, screenY: Float) {
        if (!dragActive) return
        val nx = screenX.coerceIn(0f, 1f)
        val ny = screenY.coerceIn(0f, 1f)
        val hit = FloatArray(3)
        rayPlaneHit(nx, ny, hit)
        val out = floatArrayOf(
            hit[0] + dragGrabOffsetX,
            dragPlaneY,
            hit[2] + dragGrabOffsetZ
        )
        dragWorld = out
        dragLastScreen[0] = nx
        dragLastScreen[1] = ny
        // 立即发布：不等下一帧相机回调（最多 33ms），否则快速/小幅拖动会有明显「拖不住」的阻尼感。
        val current = _spatialAnchor.value
        _spatialAnchor.value = current.copy(
            isAnchored = true,
            isDragging = true,
            worldAnchorX = out[0],
            worldAnchorY = out[1],
            worldAnchorZ = out[2]
        )
    }

    /** 屏幕归一化坐标 → 固定桌面平面落点（与 dragTo 同一套相机基与求交）。 */
    private fun rayPlaneHit(nx: Float, ny: Float, out: FloatArray) {
        val s = _spatialAnchor.value
        val ray = FloatArray(3)
        SpatialMath3D.screenToWorldRay(
            nx, ny,
            s.effectiveVerticalFovDegrees,
            s.cameraAspect,
            floatArrayOf(s.cameraRightX, s.cameraRightY, s.cameraRightZ),
            floatArrayOf(s.cameraUpX, s.cameraUpY, s.cameraUpZ),
            floatArrayOf(s.cameraForwardX, s.cameraForwardY, s.cameraForwardZ),
            ray
        )
        SpatialMath3D.intersectRayWithHorizontalPlane(
            s.cameraPosX, s.cameraPosY, s.cameraPosZ, ray, dragPlaneY,
            fallbackDistance = 0.9f, outPoint = out
        )
    }

    /** UI 线程调用：松手落锚，把桌面位置固定到 AR 会话，避免漂移。 */
    fun endDrag() {
        if (!dragActive) return
        dragActive = false
        val world = dragWorld
        dragWorld = null
        if (world == null) return
        // 先按视觉位置保留落点（不依赖 createAnchor(ARPose)：本机 3.0.0.11 会抛 ARResourceExhaustedException），
        // 再在下一帧用 hitTest 命中水平平面创建真实锚点；无平面时模型停在落点，不回弹。
        pendingAnchorWorld = world
        pendingPlacement = floatArrayOf(dragLastScreen[0], dragLastScreen[1])
        Log.i(TAG, "drag released world=(${world[0]},${world[1]},${world[2]})")
    }

    fun resetAnchor() {
        runCatching { anchor?.detach() }
        anchor = null
        pendingAnchorWorld = null
        dragWorld = null
        dragActive = false
        _spatialAnchor.value = _spatialAnchor.value.copy(
            isAnchored = false,
            isWorldAnchored = false,
            planeTypeDescription = "华为 AR Engine 待放置"
        )
        _trackingStatus.value = ARTrackingStatus.PLANE_DETECTED
    }

    fun updateScale(scaleMultiplier: Float) {
        val next = (_spatialAnchor.value.scaleFactor * scaleMultiplier).coerceIn(0.4f, 2.2f)
        _spatialAnchor.value = _spatialAnchor.value.copy(scaleFactor = next)
    }

    fun updateRotation(yawDeltaDegree: Float) {
        val next = (_spatialAnchor.value.rotationYaw + yawDeltaDegree) % 360f
        _spatialAnchor.value = _spatialAnchor.value.copy(rotationYaw = next)
    }

    fun updateSkeletonStance(stance: com.persona.ar.character.skeleton.SkeletonStance) {
        _spatialAnchor.value = _spatialAnchor.value.copy(skeletonStance = stance)
    }

    private fun placeLocked(frame: ARFrame, xNorm: Float, yNorm: Float) {
        val hitList = runCatching {
            frame.hitTest(xNorm * displayWidth, yNorm * displayHeight)
        }.getOrDefault(emptyList())
        val horizontal = hitList.firstOrNull { hit ->
            val plane = hit.trackable as? ARPlane ?: return@firstOrNull false
            plane.type == ARPlane.PlaneType.HORIZONTAL_UPWARD_FACING &&
                runCatching { plane.isPoseInPolygon(hit.hitPose) }.getOrDefault(true)
        }
        if (horizontal == null) {
            // 没有水平向上平面时不能落真实锚点（接受任意命中会把模型锚到墙面），
            // 也不能让用户「点了没反应」：按拖拽路径同样的相机基，把轻触射线投到相机下方 35cm 的
            // 假想桌面上，先渲染出来；之后拖拽/再次点击仍会走真实 hitTest 建锚。
            val pointCount = runCatching { frame.pointCloud?.points?.remaining()?.div(3) }.getOrNull()
            val planes = runCatching { session?.allPlanes?.size }.getOrNull()
            val tracking = frame.camera.trackingState == com.huawei.hiar.ARTrackable.TrackingState.TRACKING
            val s = _spatialAnchor.value
            if (!tracking || s.cameraAspect <= 0f) {
                Log.i(TAG, "place miss: hits=${hitList.size} planes=$planes pointCloud=$pointCount track=${frame.trackingState} 无水平向上平面")
                return
            }
            val fallbackWorld = FloatArray(3)
            SpatialMath3D.estimateFallbackAnchor(
                xNorm, yNorm, s.effectiveVerticalFovDegrees, s.cameraAspect,
                floatArrayOf(s.cameraRightX, s.cameraRightY, s.cameraRightZ),
                floatArrayOf(s.cameraUpX, s.cameraUpY, s.cameraUpZ),
                floatArrayOf(s.cameraForwardX, s.cameraForwardY, s.cameraForwardZ),
                s.cameraPosX, s.cameraPosY, s.cameraPosZ, 0.35f, 0.9f, fallbackWorld
            )
            pendingAnchorWorld = fallbackWorld
            Log.i(TAG, "place fallback: planes=$planes 无水平向上平面 → 估算落点 (" +
                "${fallbackWorld[0]},${fallbackWorld[1]},${fallbackWorld[2]})")
            publishLocked(frame)
            return
        }
        runCatching { anchor?.detach() }
        anchor = horizontal.createAnchor()
        pendingAnchorWorld = null
        Log.i(TAG, "anchor created id=${anchor?.id} distance=${horizontal.distance}")
        publishLocked(frame)
    }

    private fun publishLocked(frame: ARFrame) {
        val camera = frame.camera
        val pose = camera.displayOrientedPose
        val camPos = pose.translationOrZero()
        val right = pose.xAxisOrIdentity()
        val up = pose.yAxisOrIdentity()
        val back = pose.zAxisOrIdentity()
        val forward = floatArrayOf(-back[0], -back[1], -back[2])
        SpatialMath3D.normalize3(right)
        SpatialMath3D.normalize3(up)
        SpatialMath3D.normalize3(forward)

        val (fov, aspect) = frameFovAspect(frame)

        val anchorPose = anchor?.pose
        val world = dragWorld ?: pendingAnchorWorld ?: anchorPose?.translationOrZero() ?: run {
            floatArrayOf(camPos[0] + forward[0] * 0.65f, camPos[1] + forward[1] * 0.65f, camPos[2] + forward[2] * 0.65f)
        }
        val inView = runCatching {
            val out = FloatArray(3)
            SpatialMath3D.projectWorldToScreen(
                world[0], world[1] + SpatialMath3D.MODEL_CENTER_HEIGHT_METERS, world[2],
                camPos[0], camPos[1], camPos[2], right, up, forward, fov, aspect, out
            )
        }.getOrDefault(false)
        val screen = FloatArray(3)
        runCatching {
            SpatialMath3D.projectWorldToScreen(
                world[0], world[1], world[2],
                camPos[0], camPos[1], camPos[2], right, up, forward, fov, aspect, screen
            )
        }
        val angles = FloatArray(2)
        SpatialMath3D.computeViewDirectionAngles(
            world[0], world[1] + SpatialMath3D.MODEL_CENTER_HEIGHT_METERS, world[2],
            camPos[0], camPos[1], camPos[2], right, up, forward, angles
        )
        val dx = world[0] - camPos[0]
        val dy = world[1] - camPos[1]
        val dz = world[2] - camPos[2]
        val distance = sqrt(dx * dx + dy * dy + dz * dz).coerceIn(0.10f, 8f)
        val horizontal = hypot(dx.toDouble(), dz.toDouble()).toFloat()
        val planes = runCatching { frame.let { session?.getAllPlanes() ?: emptyList() } }.getOrDefault(emptyList())
        val planeLabel = planes.firstOrNull { p ->
            anchorPose != null && runCatching { p.isPoseInPolygon(anchorPose) }.getOrDefault(false)
        }?.label ?: planes.firstOrNull()?.label
        // 待提交锚点期间模型已经按目标位置渲染，按“已放置”处理，避免回弹/闪烁。
        val anchoredNow = anchor != null || pendingAnchorWorld != null
        val newStatus = when {
            camera.trackingState != com.huawei.hiar.ARTrackable.TrackingState.TRACKING -> ARTrackingStatus.TRACKING_LOST
            anchoredNow -> ARTrackingStatus.ANCHORED
            planes.isNotEmpty() -> ARTrackingStatus.PLANE_DETECTED
            else -> ARTrackingStatus.SEARCHING_PLANE
        }
        if (newStatus != _trackingStatus.value) {
            Log.i(TAG, "status ${_trackingStatus.value} -> $newStatus anchor=${anchor != null} camTrack=${camera.trackingState} planes=${planes.size}")
        }
        _trackingStatus.value = newStatus
        _spatialAnchor.value = _spatialAnchor.value.copy(
            trackerType = ARTrackerType.HUAWEI_AR_ENGINE,
            isAnchored = anchoredNow,
            isWorldAnchored = anchor != null,
            worldAnchorX = world[0],
            worldAnchorY = world[1],
            worldAnchorZ = world[2],
            cameraPosX = camPos[0],
            cameraPosY = camPos[1],
            cameraPosZ = camPos[2],
            cameraRightX = right[0], cameraRightY = right[1], cameraRightZ = right[2],
            cameraUpX = up[0], cameraUpY = up[1], cameraUpZ = up[2],
            cameraForwardX = forward[0], cameraForwardY = forward[1], cameraForwardZ = forward[2],
            effectiveVerticalFovDegrees = fov,
            cameraAspect = aspect,
            screenX = screen[0].coerceIn(0f, 1f),
            screenY = screen[1].coerceIn(0f, 1f),
            distanceMeters = distance,
            horizontalDistanceMeters = horizontal,
            bearingDegrees = angles[0],
            azimuthDeltaDegrees = angles[0],
            elevationDegrees = angles[1],
            isInView = inView,
            cameraPitchDegrees = Math.toDegrees(asin(-forward[1].toDouble())).toFloat(),
            planeTypeDescription = planeLabel.toChineseDescription(anchor != null),
            deskTextureConfidence = 1f,
            visualTrackingConfidence = if (camera.trackingState == com.huawei.hiar.ARTrackable.TrackingState.TRACKING) 1f else 0f
        )
    }

    private fun frameFovAspect(frame: ARFrame): Pair<Float, Float> {
        val aspect = displayWidth.toFloat() / displayHeight.toFloat().coerceAtLeast(1f)
        val fov = runCatching {
            val m = FloatArray(16)
            frame.camera.getProjectionMatrix(m, 0, 0.1f, 100f)
            val cot = m[5]
            if (abs(cot) > 1e-4f) Math.toDegrees(2.0 * atan(1.0 / cot.toDouble())).toFloat() else 62f
        }.getOrDefault(62f).coerceIn(35f, 88f)
        return fov to aspect
    }

    private fun ARPose.translationOrZero(): FloatArray = floatArrayOf(tx(), ty(), tz())
    private fun ARPose.xAxisOrIdentity(): FloatArray = runCatching { getXAxis() }.getOrDefault(floatArrayOf(1f, 0f, 0f))
    private fun ARPose.yAxisOrIdentity(): FloatArray = runCatching { getYAxis() }.getOrDefault(floatArrayOf(0f, 1f, 0f))
    private fun ARPose.zAxisOrIdentity(): FloatArray = runCatching { getZAxis() }.getOrDefault(floatArrayOf(0f, 0f, 1f))

    private fun ARPlane.SemanticPlaneLabel?.toChineseDescription(anchored: Boolean): String {
        val label = when (this) {
            ARPlane.SemanticPlaneLabel.PLANE_TABLE -> "桌面"
            ARPlane.SemanticPlaneLabel.PLANE_FLOOR -> "地面"
            ARPlane.SemanticPlaneLabel.PLANE_SEAT -> "座椅面"
            ARPlane.SemanticPlaneLabel.PLANE_WALL -> "墙面"
            ARPlane.SemanticPlaneLabel.PLANE_CEILING -> "天花板"
            ARPlane.SemanticPlaneLabel.PLANE_DOOR -> "门面"
            ARPlane.SemanticPlaneLabel.PLANE_WINDOW -> "窗面"
            ARPlane.SemanticPlaneLabel.PLANE_BED -> "床面"
            else -> "平面"
        }
        return "华为 AR Engine · $label" + if (anchored) "（已锚定）" else ""
    }
}
