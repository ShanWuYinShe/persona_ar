package com.persona.ar.ar

import android.content.Context
import android.hardware.Sensor
import android.hardware.SensorEvent
import android.hardware.SensorEventListener
import android.hardware.SensorManager
import com.persona.ar.character.skeleton.SkeletonStance
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlin.math.abs
import kotlin.math.atan2
import kotlin.math.cos
import kotlin.math.hypot
import kotlin.math.max
import kotlin.math.sin
import kotlin.math.sqrt

/**
 * 零 GMS 依赖的通用 6DoF 视觉-惯性空间锚定与追踪引擎。
 *
 * 核心能力：
 * 1. 基于 6 轴 `TYPE_GAME_ROTATION_VECTOR`（无磁偏漂移）与 `SpatialMath3D` 重力校平参考系，
 *    世界 +Y 轴严格对齐地球重力正上方；
 * 2. 融合 `CameraEnvironmentalAnalyzer` 稀疏光流观测，在手机绕桌面移动时反解真实 6DoF 相机轨道位置，
 *    支持拿着手机绕模型所在位置 360° 观察正面/侧面/背面，模型稳固停留于物理桌面原位；
 * 3. 射线-水平面求交摆放与拖拽重定位：保证屏幕拖拽指哪拖到哪，松手零回弹、零乱跑；
 * 4. 线程安全状态锁 (`stateLock`) 彻底消除传感器线程、光流线程与 UI 线程的数据竞争。
 */
class UniversalSensorSurfaceTracker(context: Context) : SensorEventListener {

    private val sensorManager = context.getSystemService(Context.SENSOR_SERVICE) as? SensorManager
    private val gameRotationVectorSensor = sensorManager?.getDefaultSensor(Sensor.TYPE_GAME_ROTATION_VECTOR)
    private val rotationVectorSensor = sensorManager?.getDefaultSensor(Sensor.TYPE_ROTATION_VECTOR)
    private val gravitySensor = sensorManager?.getDefaultSensor(Sensor.TYPE_GRAVITY)
    private val accelerometer = sensorManager?.getDefaultSensor(Sensor.TYPE_ACCELEROMETER)

    private val _spatialAnchor = MutableStateFlow(ARSpatialAnchor())
    val spatialAnchor: StateFlow<ARSpatialAnchor> = _spatialAnchor.asStateFlow()

    private val _trackingStatus = MutableStateFlow(ARTrackingStatus.PLANE_DETECTED)
    val trackingStatus: StateFlow<ARTrackingStatus> = _trackingStatus.asStateFlow()

    private val stateLock = Any()

    // 姿态滤波值
    private var pitch = 45f
    private var roll = 0f
    private var yaw = 0f
    private val rotAlpha = 0.28f

    // 传感器 3×3 旋转矩阵 (行主序 Device -> ENU)
    private val rawRotationMatrix = FloatArray(9)
    private val currentRotationMatrix = FloatArray(9) { if (it % 4 == 0) 1f else 0f }
    private val orientationAngles = FloatArray(3)

    // 锚定参考坐标系
    private val anchorRotationMatrix = FloatArray(9) { if (it % 4 == 0) 1f else 0f }
    private var anchorYawRad = 0f
    private var useGravityLeveling = true
    private var hasAnchorPose = false
    private var hasLiveSensorData = false

    // 相机实时世界坐标系正交基 & 6DoF 相机位置
    private val camRight = floatArrayOf(1f, 0f, 0f)
    private val camUp = floatArrayOf(0f, 1f, 0f)
    private val camForward = floatArrayOf(0f, 0f, -1f)
    private val camPos = floatArrayOf(0f, 0f, 0f)
    private val targetCamPos = floatArrayOf(0f, 0f, 0f)

    // 世界空间模型脚底坐标 (支撑桌面为水平面 Y = planeY)
    private var worldAnchorX = 0f
    private var worldAnchorY = -0.12f
    private var worldAnchorZ = -0.65f
    private var planeY = -0.12f

    // 视觉追踪融合状态
    private var visualEstimatedDistance = 0.65f
    private var currentCamHeightAbovePlane = 0.12f
    private var visualConfidence = 0f
    private var activeVisualKeyframeId = -1
    private var keyframeReferenceDistance = 0.65f
    private var hasAcceptedVisualBasis = false
    private val lastAcceptedBasisForward = floatArrayOf(0f, 0f, -1f)
    private val lastAcceptedBasisUp = floatArrayOf(0f, 1f, 0f)
    private var isDragging = false
    private var dragGrabOffsetX = 0f
    private var dragGrabOffsetZ = 0f

    // 桌面平面 3D 地标（由关键帧特征反投影得到，按特征槽位索引；换帧时整组重建）
    private val MAX_LANDMARKS = 16
    private val landmarkX = FloatArray(MAX_LANDMARKS * 3)
    private val landmarkValid = BooleanArray(MAX_LANDMARKS)
    private var landmarkKeyframeId = -1
    private var landmarkCount = 0
    private var lastVisualSolveNanos = 0L
    private val tmpLandmark = FloatArray(3)
    private val tmpLandmarkPoints = FloatArray(MAX_LANDMARKS * 3)
    private val tmpObsX = FloatArray(MAX_LANDMARKS)
    private val tmpObsY = FloatArray(MAX_LANDMARKS)

    // 真实相机内参 (由 CameraXView 实时注入)
    private var verticalFovDegrees = 62f
    private var viewportAspect = 1080f / 2340f

    // 复用临时向量
    private val tmpRay = FloatArray(3)
    private val tmpHit = FloatArray(3)
    private val tmpProj = FloatArray(3)
    private val tmpProjFoot = FloatArray(3)
    private val tmpViewAngles = FloatArray(2)
    private val tmpVisualProj = FloatArray(3)

    fun start() {
        val sensorToUse = gameRotationVectorSensor ?: rotationVectorSensor ?: gravitySensor ?: accelerometer
        sensorToUse?.let {
            sensorManager?.registerListener(this, it, SensorManager.SENSOR_DELAY_GAME)
        }
    }

    fun stop() {
        sensorManager?.unregisterListener(this)
    }

    /** 由 CameraXView / 视口更新真实相机垂直视场角与视口宽高比 */
    fun updateCameraIntrinsics(effectiveVerticalFovDeg: Float, aspect: Float) {
        synchronized(stateLock) {
            verticalFovDegrees = effectiveVerticalFovDeg.coerceIn(35f, 88f)
            viewportAspect = aspect.coerceIn(0.35f, 2.5f)
        }
    }

    /** 线程安全快照当前相机世界正交基（供 CameraX 帧分析做 IMU 旋转先验预测） */
    fun snapshotImuWorldBasis(outRight: FloatArray, outUp: FloatArray, outForward: FloatArray): Boolean {
        synchronized(stateLock) {
            updateCurrentCameraBasisLocked()
            System.arraycopy(camRight, 0, outRight, 0, 3)
            System.arraycopy(camUp, 0, outUp, 0, 3)
            System.arraycopy(camForward, 0, outForward, 0, 3)
            return true
        }
    }

    override fun onSensorChanged(event: SensorEvent?) {
        if (event == null) return
        when (event.sensor.type) {
            Sensor.TYPE_GAME_ROTATION_VECTOR, Sensor.TYPE_ROTATION_VECTOR -> {
                val rot = FloatArray(9)
                val ori = FloatArray(3)
                SensorManager.getRotationMatrixFromVector(rot, event.values)
                SensorManager.getOrientation(rot, ori)
                val curYaw = Math.toDegrees(ori[0].toDouble()).toFloat()
                val rawDownPitch = (-Math.toDegrees(ori[1].toDouble()).toFloat()).coerceIn(0f, 90f)
                val curRoll = Math.toDegrees(ori[2].toDouble()).toFloat()
                synchronized(stateLock) {
                    hasLiveSensorData = true
                }
                applyOrientationFilter(rot, curYaw, rawDownPitch, curRoll)
            }
            Sensor.TYPE_GRAVITY, Sensor.TYPE_ACCELEROMETER -> {
                val gx = event.values[0]
                val gy = event.values[1]
                val gz = event.values[2]
                val downPitch = Math.toDegrees(atan2(gz.toDouble(), gy.toDouble())).toFloat().coerceIn(0f, 90f)
                val curRoll = Math.toDegrees(atan2(-gx.toDouble(), sqrt((gy * gy + gz * gz).toDouble()))).toFloat()
                synchronized(stateLock) {
                    applyOrientationFilterLocked(currentRotationMatrix, yaw, downPitch, curRoll)
                }
            }
        }
    }

    internal fun applyOrientationFilter(rawRot: FloatArray, targetYaw: Float, targetPitch: Float, targetRoll: Float) {
        synchronized(stateLock) {
            // 单元测试直接调用此方法注入非单位旋转矩阵时，自动标记具备真实姿态数据
            if (!isNearIdentity(rawRot)) {
                hasLiveSensorData = true
            }
            applyOrientationFilterLocked(rawRot, targetYaw, targetPitch, targetRoll)
        }
    }

    private fun applyOrientationFilterLocked(rawRot: FloatArray, targetYaw: Float, targetPitch: Float, targetRoll: Float) {
        if (abs(targetPitch - pitch) > 0.18f) {
            pitch += rotAlpha * (targetPitch - pitch)
        }
        if (abs(targetRoll - roll) > 0.18f) {
            roll += rotAlpha * (targetRoll - roll)
        }
        yaw += rotAlpha * shortestAngleDelta(yaw, targetYaw)

        for (i in 0 until 9) {
            currentRotationMatrix[i] += rotAlpha * (rawRot[i] - currentRotationMatrix[i])
        }
        orthonormalizeEnuMatrix(currentRotationMatrix)

        // 若最初侧置桌边锚定、随后用户拿起手机竖屏手持，无缝过渡至严格重力校平
        if (hasAnchorPose && !useGravityLeveling && hasLiveSensorData) {
            val rawRollDeg = abs(Math.toDegrees(atan2(currentRotationMatrix[6].toDouble(), currentRotationMatrix[7].toDouble())))
            if (rawRollDeg < 35.0) {
                anchorYawRad = SpatialMath3D.extractAnchorYawRad(currentRotationMatrix)
                useGravityLeveling = true
            }
        }

        // 相机位置平滑追随目标轨道位置（消除 30Hz 视觉帧与 200Hz IMU 间的微锯齿）
        if (hasAnchorPose && !isDragging) {
            // 1.5mm 死区：解算噪声不推着画面抖，真实移动仍然跟随
            val ddx = targetCamPos[0] - camPos[0]
            val ddy = targetCamPos[1] - camPos[1]
            val ddz = targetCamPos[2] - camPos[2]
            if (ddx * ddx + ddy * ddy + ddz * ddz > 2.25e-6f) {
                val posLerp = 0.25f
                camPos[0] += ddx * posLerp
                camPos[1] += ddy * posLerp
                camPos[2] += ddz * posLerp
            }
        }

        val currentAnchor = _spatialAnchor.value
        if (currentAnchor.isAnchored && hasAnchorPose) {
            updateCurrentCameraBasisLocked()
            emitProjectedStateLocked(currentAnchor)
        } else {
            _spatialAnchor.value = currentAnchor.copy(
                cameraPitchDegrees = pitch,
                cameraRollDegrees = roll,
                effectiveVerticalFovDegrees = verticalFovDegrees
            )
        }
    }

    private fun updateCurrentCameraBasisLocked() {
        if (!hasAnchorPose || !hasLiveSensorData) {
            camRight[0] = 1f; camRight[1] = 0f; camRight[2] = 0f
            camUp[0] = 0f; camUp[1] = 1f; camUp[2] = 0f
            camForward[0] = 0f; camForward[1] = 0f; camForward[2] = -1f
            return
        }
        if (useGravityLeveling) {
            SpatialMath3D.sensorMatrixToWorldBasis(currentRotationMatrix, anchorYawRad, camRight, camUp, camForward)
        } else {
            SpatialMath3D.sensorMatrixToAnchoredBasis(currentRotationMatrix, anchorRotationMatrix, camRight, camUp, camForward)
        }
    }

    /**
     * 接收来自 CameraX 稀疏光流的桌面锚点屏幕观测，融合 IMU 反解 6DoF 相机位置（支持 360° 绕模型走动）。
     */
    fun onVisualAnchorObserved(
        obs: VisualAnchorObservation,
        basisRight: FloatArray,
        basisUp: FloatArray,
        basisForward: FloatArray
    ) {
        synchronized(stateLock) {
            val currentAnchor = _spatialAnchor.value
            if (!currentAnchor.isAnchored || !hasAnchorPose || isDragging) return

            if (obs.isLost || obs.inlierCount < 3) {
                visualConfidence = (visualConfidence * 0.7f).coerceAtLeast(0f)
                return
            }

            // 没有特征明细（旧调用/纯锚点观测）时保留旧射线-尺度融合，保证兼容与兜底
            if (obs.features.size < 3) {
                applyRayScaleFusionLocked(obs, basisRight, basisUp, basisForward)
                return
            }

            // 关键帧切换时：用切换瞬间的相机位姿把关键帧特征反投影到桌面平面，得到固定世界 3D 地标
            if (obs.keyframeId != landmarkKeyframeId) {
                rebuildLandmarksLocked(obs, basisRight, basisUp, basisForward)
            }

            if (solvePlanarCameraLocked(obs, basisRight, basisUp, basisForward)) {
                visualConfidence = obs.confidence
                hasAcceptedVisualBasis = true
                System.arraycopy(basisForward, 0, lastAcceptedBasisForward, 0, 3)
                System.arraycopy(basisUp, 0, lastAcceptedBasisUp, 0, 3)
                lastVisualSolveNanos = System.nanoTime()
                return
            }

            // 地标几何退化（特征贴近地平线）时退回旧的射线-尺度融合；已有足够地标但解算被离群点拒绝时保持原位
            if (landmarkCount < 3) {
                applyRayScaleFusionLocked(obs, basisRight, basisUp, basisForward)
            } else {
                visualConfidence = (visualConfidence * 0.85f).coerceAtLeast(0f)
            }
        }
    }

    /**
     * 关键帧切换时重建地面 3D 地标：关键帧图像点用当前相机位姿反投影到支撑平面 Y = planeY。
     * 关键帧模板始终取自当前帧（初始化/换帧都在当前帧提取），因此当前位姿就是关键帧的拍摄位姿。
     */
    private fun rebuildLandmarksLocked(
        obs: VisualAnchorObservation,
        basisRight: FloatArray,
        basisUp: FloatArray,
        basisForward: FloatArray
    ) {
        landmarkKeyframeId = obs.keyframeId
        landmarkValid.fill(false)
        landmarkCount = 0
        for (f in obs.features) {
            if (f.index < 0 || f.index >= MAX_LANDMARKS) continue
            val ok = SpatialMath3D.backProjectScreenToPlane(
                screenX = f.keyNormX,
                screenY = f.keyNormY,
                verticalFovDeg = verticalFovDegrees,
                aspect = viewportAspect,
                camPosX = camPos[0],
                camPosY = camPos[1],
                camPosZ = camPos[2],
                camRight = basisRight,
                camUp = basisUp,
                camForward = basisForward,
                planeY = planeY,
                outPoint = tmpLandmark
            )
            if (!ok) continue
            landmarkX[f.index * 3] = tmpLandmark[0]
            landmarkX[f.index * 3 + 1] = tmpLandmark[1]
            landmarkX[f.index * 3 + 2] = tmpLandmark[2]
            landmarkValid[f.index] = true
            landmarkCount++
        }
    }

    /**
     * 用当前关键帧的地标 + 本帧匹配点 + IMU 旋转基线性解算相机世界坐标。
     * 解算结果直接由「本帧旋转 + 地标观测」决定，不做帧间位移递推，因此同一轨迹往返可复现。
     */
    private fun solvePlanarCameraLocked(
        obs: VisualAnchorObservation,
        basisRight: FloatArray,
        basisUp: FloatArray,
        basisForward: FloatArray
    ): Boolean {
        var n = 0
        for (f in obs.features) {
            if (f.index < 0 || f.index >= MAX_LANDMARKS || !landmarkValid[f.index]) continue
            if (n >= MAX_LANDMARKS) break
            tmpLandmarkPoints[n * 3] = landmarkX[f.index * 3]
            tmpLandmarkPoints[n * 3 + 1] = landmarkX[f.index * 3 + 1]
            tmpLandmarkPoints[n * 3 + 2] = landmarkX[f.index * 3 + 2]
            tmpObsX[n] = f.obsNormX
            tmpObsY[n] = f.obsNormY
            n++
        }
        if (n < 3) return false

        val result = PlanarPoseSolver.solveCameraPosition(
            verticalFovDeg = verticalFovDegrees,
            aspect = viewportAspect,
            camRight = basisRight,
            camUp = basisUp,
            camForward = basisForward,
            landmarks = tmpLandmarkPoints,
            count = n,
            obsX = tmpObsX,
            obsY = tmpObsY,
            priorX = camPos[0],
            priorY = camPos[1],
            priorZ = camPos[2]
        )
        if (!result.valid) return false
        if (result.cameraY < planeY + 0.08f || result.cameraY > planeY + 1.80f) return false

        val anchorDx = result.cameraX - worldAnchorX
        val anchorDz = result.cameraZ - worldAnchorZ
        val anchorHDist = hypot(anchorDx.toDouble(), anchorDz.toDouble()).toFloat()
        if (anchorHDist < 0.18f || anchorHDist > 3.20f) return false

        // 位移上限守卫：单帧解算不允许瞬移（长时间丢失后的重捕获允许较大步长）
        val now = System.nanoTime()
        if (lastVisualSolveNanos != 0L) {
            val dt = ((now - lastVisualSolveNanos) / 1_000_000_000.0).toFloat().coerceIn(0.03f, 4.0f)
            val maxStep = (0.28f + 2.6f * dt).coerceAtMost(2.4f)
            val jump = sqrt(
                (result.cameraX - targetCamPos[0]) * (result.cameraX - targetCamPos[0]) +
                    (result.cameraY - targetCamPos[1]) * (result.cameraY - targetCamPos[1]) +
                    (result.cameraZ - targetCamPos[2]) * (result.cameraZ - targetCamPos[2])
            )
            if (jump > maxStep) return false
        }

        targetCamPos[0] = result.cameraX
        targetCamPos[1] = result.cameraY
        targetCamPos[2] = result.cameraZ
        currentCamHeightAbovePlane = (result.cameraY - planeY).coerceIn(0.10f, 1.80f)
        val dx = worldAnchorX - result.cameraX
        val dy = worldAnchorY - result.cameraY
        val dz = worldAnchorZ - result.cameraZ
        visualEstimatedDistance = sqrt(dx * dx + dy * dy + dz * dz).coerceIn(0.18f, 3.20f)
        return true
    }

    /**
     * 旧版单锚点射线-尺度融合：仅在关键帧地标不足 3 枚、无法进行平面多视几何解算时兜底。
     */
    private fun applyRayScaleFusionLocked(
        obs: VisualAnchorObservation,
        basisRight: FloatArray,
        basisUp: FloatArray,
        basisForward: FloatArray
    ) {
        val basisRotChanged = if (!hasAcceptedVisualBasis) {
            true
        } else {
            val dotFwd = basisForward[0] * lastAcceptedBasisForward[0] +
                basisForward[1] * lastAcceptedBasisForward[1] +
                basisForward[2] * lastAcceptedBasisForward[2]
            val dotUp = basisUp[0] * lastAcceptedBasisUp[0] +
                basisUp[1] * lastAcceptedBasisUp[1] +
                basisUp[2] * lastAcceptedBasisUp[2]
            dotFwd < 0.99997f || dotUp < 0.99997f
        }

        SpatialMath3D.projectWorldToScreen(
            wx = worldAnchorX,
            wy = worldAnchorY,
            wz = worldAnchorZ,
            camPosX = camPos[0],
            camPosY = camPos[1],
            camPosZ = camPos[2],
            camRight = basisRight,
            camUp = basisUp,
            camForward = basisForward,
            verticalFovDeg = verticalFovDegrees,
            aspect = viewportAspect,
            outScreen = tmpVisualProj
        )
        val screenDelta = hypot(
            (obs.trackedScreenX - tmpVisualProj[0]).toDouble(),
            (obs.trackedScreenY - tmpVisualProj[1]).toDouble()
        ).toFloat()

        val hasSignificantScaleChange: Boolean
        if (obs.keyframeId > 0) {
            if (obs.keyframeId != activeVisualKeyframeId) {
                activeVisualKeyframeId = obs.keyframeId
                keyframeReferenceDistance = visualEstimatedDistance
            }
            val rawKeyScale = if (obs.inlierCount >= 4) obs.keyframeScaleRatio.coerceIn(0.75f, 1.35f) else 1f
            hasSignificantScaleChange = abs(rawKeyScale - 1f) > 0.032f && obs.inlierCount >= 5
            if (hasSignificantScaleChange) {
                val targetVisualDist = (keyframeReferenceDistance / rawKeyScale).coerceIn(0.24f, 2.20f)
                visualEstimatedDistance += (targetVisualDist - visualEstimatedDistance) * 0.25f
            }
        } else {
            val rawStepScale = if (obs.inlierCount >= 4) obs.scaleRatio.coerceIn(0.95f, 1.05f) else 1f
            hasSignificantScaleChange = abs(rawStepScale - 1f) > 0.025f
            if (hasSignificantScaleChange) {
                visualEstimatedDistance = (visualEstimatedDistance / rawStepScale).coerceIn(0.24f, 2.20f)
            }
        }

        if (!basisRotChanged && screenDelta < 0.015f && !hasSignificantScaleChange) {
            visualConfidence = obs.confidence
            return
        }

        SpatialMath3D.screenToWorldRay(
            screenX = obs.trackedScreenX,
            screenY = obs.trackedScreenY,
            verticalFovDeg = verticalFovDegrees,
            aspect = viewportAspect,
            camRight = basisRight,
            camUp = basisUp,
            camForward = basisForward,
            outDir = tmpRay
        )

        val dirY = tmpRay[1]
        val targetDist: Float
        if (dirY < -0.22f && currentCamHeightAbovePlane > 0.14f) {
            val planeDist = (currentCamHeightAbovePlane / (-dirY)).coerceIn(0.24f, 2.20f)
            targetDist = planeDist * 0.68f + visualEstimatedDistance * 0.32f
            if (obs.inlierCount >= 5 && (basisRotChanged || hasSignificantScaleChange)) {
                val observedH = visualEstimatedDistance * (-dirY)
                currentCamHeightAbovePlane = (currentCamHeightAbovePlane * 0.97f + observedH * 0.03f).coerceIn(0.14f, 1.50f)
            }
        } else {
            targetDist = visualEstimatedDistance
        }

        targetCamPos[0] = worldAnchorX - targetDist * tmpRay[0]
        targetCamPos[1] = max(worldAnchorY - targetDist * tmpRay[1], planeY + 0.06f)
        targetCamPos[2] = worldAnchorZ - targetDist * tmpRay[2]

        System.arraycopy(basisForward, 0, lastAcceptedBasisForward, 0, 3)
        System.arraycopy(basisUp, 0, lastAcceptedBasisUp, 0, 3)
        hasAcceptedVisualBasis = true
        visualConfidence = obs.confidence
    }

    /**
     * 点击屏幕桌面执行 3D 物理空间锚定：固定支撑水平面 `Y = planeY`，放置脚底锚点 `M`。
     */
    fun anchorToDesktop(screenX: Float, screenY: Float) {
        synchronized(stateLock) {
            val sx = screenX.coerceIn(0.05f, 0.95f)
            val sy = screenY.coerceIn(0.15f, 0.95f)

            if (hasLiveSensorData) {
                val rawRollDeg = abs(Math.toDegrees(atan2(currentRotationMatrix[6].toDouble(), currentRotationMatrix[7].toDouble())))
                if (rawRollDeg <= 45.0) {
                    useGravityLeveling = true
                    anchorYawRad = SpatialMath3D.extractAnchorYawRad(currentRotationMatrix)
                } else {
                    useGravityLeveling = false
                    System.arraycopy(currentRotationMatrix, 0, anchorRotationMatrix, 0, 9)
                }
            } else {
                useGravityLeveling = false
                System.arraycopy(currentRotationMatrix, 0, anchorRotationMatrix, 0, 9)
            }

            hasAnchorPose = true
            camPos[0] = 0f; camPos[1] = 0f; camPos[2] = 0f
            targetCamPos[0] = 0f; targetCamPos[1] = 0f; targetCamPos[2] = 0f
            landmarkValid.fill(false)
            landmarkKeyframeId = -1
            landmarkCount = 0
            lastVisualSolveNanos = 0L
            updateCurrentCameraBasisLocked()

            val initialDistance = 0.65f
            visualEstimatedDistance = initialDistance
            keyframeReferenceDistance = initialDistance
            activeVisualKeyframeId = -1
            hasAcceptedVisualBasis = false
            SpatialMath3D.screenToWorldRay(
                screenX = sx,
                screenY = sy,
                verticalFovDeg = verticalFovDegrees,
                aspect = viewportAspect,
                camRight = camRight,
                camUp = camUp,
                camForward = camForward,
                outDir = tmpRay
            )

            worldAnchorX = camPos[0] + tmpRay[0] * initialDistance
            worldAnchorY = camPos[1] + tmpRay[1] * initialDistance
            worldAnchorZ = camPos[2] + tmpRay[2] * initialDistance
            planeY = worldAnchorY
            currentCamHeightAbovePlane = (camPos[1] - planeY).coerceAtLeast(0.18f)

            // 锚定时记录世界主光方位：若已有屏幕光源信号则投影成物理世界向量并锁定
            val cur = _spatialAnchor.value
            val ldx = cur.lightDirectionX
            val ldy = cur.lightDirectionY
            val wlX = ldx * camRight[0] - 0.55f * camForward[0] + (-0.3f) * camUp[0]
            val wlY = -(1.15f + (-ldy).coerceIn(0f, 1f) * 0.9f)
            val wlZ = ldx * camRight[2] - 0.55f * camForward[2] + (-0.3f) * camUp[2]
            val wlLen = sqrt(wlX * wlX + wlY * wlY + wlZ * wlZ).coerceAtLeast(1e-4f)

            val anchorAngles = FloatArray(2)
            SpatialMath3D.computeViewDirectionAngles(
                targetX = worldAnchorX,
                targetY = worldAnchorY + SpatialMath3D.MODEL_CENTER_HEIGHT_METERS,
                targetZ = worldAnchorZ,
                camPosX = camPos[0],
                camPosY = camPos[1],
                camPosZ = camPos[2],
                camRight = camRight,
                camUp = camUp,
                camForward = camForward,
                outAngles = anchorAngles
            )
            _spatialAnchor.value = cur.copy(
                screenX = sx,
                screenY = sy,
                isAnchored = true,
                isWorldAnchored = true,
                worldAnchorX = worldAnchorX,
                worldAnchorY = worldAnchorY,
                worldAnchorZ = worldAnchorZ,
                cameraPosX = camPos[0],
                cameraPosY = camPos[1],
                cameraPosZ = camPos[2],
                cameraRightX = camRight[0],
                cameraRightY = camRight[1],
                cameraRightZ = camRight[2],
                cameraForwardX = camForward[0],
                cameraForwardY = camForward[1],
                cameraForwardZ = camForward[2],
                cameraUpX = camUp[0],
                cameraUpY = camUp[1],
                cameraUpZ = camUp[2],
                effectiveVerticalFovDegrees = verticalFovDegrees,
                cameraAspect = viewportAspect,
                hasWorldLightDir = true,
                worldLightDirX = wlX / wlLen,
                worldLightDirY = wlY / wlLen,
                worldLightDirZ = wlZ / wlLen,
                isInView = true,
                azimuthDeltaDegrees = anchorAngles[0],
                bearingDegrees = anchorAngles[0],
                elevationDegrees = anchorAngles[1],
                horizontalDistanceMeters = (hypot(tmpRay[0].toDouble(), tmpRay[2].toDouble()) * initialDistance).toFloat(),
                orbitRelativeYawDegrees = 0f,
                distanceMeters = initialDistance,
                cameraPitchDegrees = pitch,
                cameraRollDegrees = roll,
                planeTypeDescription = "桌面实景 6DoF 空间锁定"
            )
            _trackingStatus.value = ARTrackingStatus.ANCHORED
        }
    }

    /**
     * 开始在物理水平桌面上拖拽模型：在按下点求交平面记录抓取偏移，避免瞬移。
     */
    fun beginDrag(screenX: Float, screenY: Float) {
        synchronized(stateLock) {
            if (!hasAnchorPose) return
            isDragging = true
            updateCurrentCameraBasisLocked()
            SpatialMath3D.screenToWorldRay(
                screenX, screenY, verticalFovDegrees, viewportAspect,
                camRight, camUp, camForward, tmpRay
            )
            SpatialMath3D.intersectRayWithHorizontalPlane(
                camPos[0], camPos[1], camPos[2], tmpRay,
                planeY, visualEstimatedDistance, outPoint = tmpHit
            )
            dragGrabOffsetX = worldAnchorX - tmpHit[0]
            dragGrabOffsetZ = worldAnchorZ - tmpHit[2]
            _spatialAnchor.value = _spatialAnchor.value.copy(isDragging = true)
        }
    }

    /**
     * 拖拽移动模型：将当前手指屏幕绝对坐标射线求交至同一物理桌面平面 `Y = planeY`，
     * 绝不重置世界坐标基，指哪拖到哪，绝不乱跑或弹回。
     */
    fun dragTo(screenX: Float, screenY: Float): ARSpatialAnchor {
        synchronized(stateLock) {
            if (!hasAnchorPose) return _spatialAnchor.value
            if (!isDragging) beginDrag(screenX, screenY)

            updateCurrentCameraBasisLocked()
            val clampedX = screenX.coerceIn(0.04f, 0.96f)
            val clampedY = screenY.coerceIn(0.12f, 0.94f)
            SpatialMath3D.screenToWorldRay(
                clampedX, clampedY, verticalFovDegrees, viewportAspect,
                camRight, camUp, camForward, tmpRay
            )
            SpatialMath3D.intersectRayWithHorizontalPlane(
                camPos[0], camPos[1], camPos[2], tmpRay,
                planeY, visualEstimatedDistance, outPoint = tmpHit
            )

            var nextX = tmpHit[0] + dragGrabOffsetX
            var nextZ = tmpHit[2] + dragGrabOffsetZ

            // 限制相对于当前相机的合理水平半径 (0.24m..2.60m)，避免平视边缘时拉到过远
            val dx = nextX - camPos[0]
            val dz = nextZ - camPos[2]
            val hDist = hypot(dx.toDouble(), dz.toDouble()).toFloat()
            if (hDist > 2.60f) {
                val k = 2.60f / hDist
                nextX = camPos[0] + dx * k
                nextZ = camPos[2] + dz * k
            } else if (hDist < 0.22f) {
                val safeLen = hDist.coerceAtLeast(1e-4f)
                val k = 0.22f / safeLen
                nextX = camPos[0] + (if (hDist > 1e-4f) dx * k else camForward[0] * 0.22f)
                nextZ = camPos[2] + (if (hDist > 1e-4f) dz * k else camForward[2] * 0.22f)
            }

            worldAnchorX = nextX
            worldAnchorY = planeY
            worldAnchorZ = nextZ

            val prevAnchor = _spatialAnchor.value
            val prevScreenX = prevAnchor.screenX
            emitProjectedStateLocked(prevAnchor)
            val after = _spatialAnchor.value
            val speedX = (after.screenX - prevScreenX) * 260f
            val sway = (-speedX).coerceIn(-16f, 16f)
            val updated = after.copy(isDragging = true, inertialSwayAngle = sway)
            _spatialAnchor.value = updated
            return updated
        }
    }

    /** 结束拖拽：稳停在用户松手位置，更新视觉参考距离 */
    fun endDrag(): ARSpatialAnchor {
        synchronized(stateLock) {
            isDragging = false
            val dx = worldAnchorX - camPos[0]
            val dy = worldAnchorY - camPos[1]
            val dz = worldAnchorZ - camPos[2]
            visualEstimatedDistance = sqrt(dx * dx + dy * dy + dz * dz).coerceIn(0.24f, 2.60f)
            keyframeReferenceDistance = visualEstimatedDistance
            activeVisualKeyframeId = -1
            hasAcceptedVisualBasis = false
            targetCamPos[0] = camPos[0]
            targetCamPos[1] = camPos[1]
            targetCamPos[2] = camPos[2]
            val updated = _spatialAnchor.value.copy(
                isDragging = false,
                inertialSwayAngle = 0f,
                distanceMeters = visualEstimatedDistance
            )
            _spatialAnchor.value = updated
            return updated
        }
    }

    /**
     * 把屏幕轻触点投影到当前已知的支撑平面，返回世界坐标 (x, planeY, z)。
     * 供共享空间「两点评分校准」采集同一物理桌面的两个参照点。
     */
    fun pointOnSupportPlane(screenX: Float, screenY: Float): FloatArray? {
        synchronized(stateLock) {
            if (!hasAnchorPose || !_spatialAnchor.value.isAnchored) return null
            updateCurrentCameraBasisLocked()
            val p = FloatArray(3)
            val ok = SpatialMath3D.backProjectScreenToPlane(
                screenX = screenX.coerceIn(0.02f, 0.98f),
                screenY = screenY.coerceIn(0.02f, 0.98f),
                verticalFovDeg = verticalFovDegrees,
                aspect = viewportAspect,
                camPosX = camPos[0],
                camPosY = camPos[1],
                camPosZ = camPos[2],
                camRight = camRight,
                camUp = camUp,
                camForward = camForward,
                planeY = planeY,
                outPoint = p
            )
            return if (ok) p else null
        }
    }

    private fun emitProjectedStateLocked(base: ARSpatialAnchor) {
        // 方向提示指向模型视觉中心（脚底上方 11cm），而不是只指向脚底锚点；
        // 且方位/仰角都取当前相机视空间，手机俯仰时以画面中心为 0°。
        val targetY = worldAnchorY + SpatialMath3D.MODEL_CENTER_HEIGHT_METERS
        val isInView = SpatialMath3D.projectWorldToScreen(
            wx = worldAnchorX,
            wy = targetY,
            wz = worldAnchorZ,
            camPosX = camPos[0],
            camPosY = camPos[1],
            camPosZ = camPos[2],
            camRight = camRight,
            camUp = camUp,
            camForward = camForward,
            verticalFovDeg = verticalFovDegrees,
            aspect = viewportAspect,
            outScreen = tmpProj
        )
        // 屏幕锚点仍投影脚底，供地面 AO/对焦环使用
        SpatialMath3D.projectWorldToScreen(
            wx = worldAnchorX,
            wy = worldAnchorY,
            wz = worldAnchorZ,
            camPosX = camPos[0],
            camPosY = camPos[1],
            camPosZ = camPos[2],
            camRight = camRight,
            camUp = camUp,
            camForward = camForward,
            verticalFovDeg = verticalFovDegrees,
            aspect = viewportAspect,
            outScreen = tmpProjFoot
        )
        val projX = tmpProjFoot[0]
        val projY = tmpProjFoot[1]

        val dx = worldAnchorX - camPos[0]
        val dyCenter = targetY - camPos[1]
        val dyFoot = worldAnchorY - camPos[1]
        val dz = worldAnchorZ - camPos[2]
        // 距离仍以脚底锚点口径计算，保持追踪稳定测试/距离文案不因模型高度变化跳变
        val dist = sqrt(dx * dx + dyFoot * dyFoot + dz * dz).coerceIn(0.22f, 3.0f)
        val horizontalDist = hypot(dx.toDouble(), dz.toDouble()).toFloat()

        SpatialMath3D.computeViewDirectionAngles(
            targetX = worldAnchorX,
            targetY = targetY,
            targetZ = worldAnchorZ,
            camPosX = camPos[0],
            camPosY = camPos[1],
            camPosZ = camPos[2],
            camRight = camRight,
            camUp = camUp,
            camForward = camForward,
            outAngles = tmpViewAngles
        )
        val azimuthDelta = tmpViewAngles[0]
        val elevationDeg = tmpViewAngles[1]

        // 计算相机绕模型公转时的相对水平角度（用于 360° 观察时眼神在合理范围内随动）
        val vx = camPos[0] - worldAnchorX
        val vz = camPos[2] - worldAnchorZ
        val yawRad = Math.toRadians(base.rotationYaw.toDouble()).toFloat()
        // 模型自身正面 (+Z rotated by yaw)
        val frontX = sin(yawRad)
        val frontZ = cos(yawRad)
        val rightX = cos(yawRad)
        val rightZ = -sin(yawRad)
        val dotFront = vx * frontX + vz * frontZ
        val dotRight = vx * rightX + vz * rightZ
        val orbitRelYaw = Math.toDegrees(atan2(dotRight.toDouble(), dotFront.toDouble())).toFloat()

        // 结合画面偏移与绕圈角度计算自然眼神偏移：正面/侧面柔和看镜头，转到背后(>95°)眼神回正避免扭脖
        val absOrbit = abs(orbitRelYaw)
        val gazeAtten = when {
            absOrbit <= 70f -> 1f
            absOrbit >= 105f -> 0f
            else -> 1f - (absOrbit - 70f) / 35f
        }
        val safeZ = tmpProj[2].coerceAtLeast(0.12f)
        val viewX = dx * camRight[0] + dyCenter * camRight[1] + dz * camRight[2]
        val viewY = dx * camUp[0] + dyCenter * camUp[1] + dz * camUp[2]
        val gazeX = ((-viewX / safeZ) * 0.7f + (orbitRelYaw / 75f) * 0.55f).coerceIn(-1f, 1f) * gazeAtten
        val gazeY = (-viewY / safeZ).coerceIn(-1f, 1f) * gazeAtten

        _spatialAnchor.value = base.copy(
            screenX = projX,
            screenY = projY,
            distanceMeters = dist,
            isWorldAnchored = true,
            worldAnchorX = worldAnchorX,
            worldAnchorY = worldAnchorY,
            worldAnchorZ = worldAnchorZ,
            cameraPosX = camPos[0],
            cameraPosY = camPos[1],
            cameraPosZ = camPos[2],
            cameraRightX = camRight[0],
            cameraRightY = camRight[1],
            cameraRightZ = camRight[2],
            cameraForwardX = camForward[0],
            cameraForwardY = camForward[1],
            cameraForwardZ = camForward[2],
            cameraUpX = camUp[0],
            cameraUpY = camUp[1],
            cameraUpZ = camUp[2],
            effectiveVerticalFovDegrees = verticalFovDegrees,
            cameraAspect = viewportAspect,
            isInView = isInView,
            azimuthDeltaDegrees = azimuthDelta,
            bearingDegrees = azimuthDelta,
            elevationDegrees = elevationDeg,
            horizontalDistanceMeters = horizontalDist,
            orbitRelativeYawDegrees = orbitRelYaw,
            visualTrackingConfidence = visualConfidence,
            cameraGazeOffsetX = gazeX,
            cameraGazeOffsetY = gazeY,
            cameraPitchDegrees = pitch,
            cameraRollDegrees = roll
        )
    }

    /** 供视觉光流模块更新的环境光学字段写回（线程安全，不覆盖 6DoF 位姿） */
    fun updateOpticalMetadata(profile: EnvironmentalOpticalProfile) {
        synchronized(stateLock) {
            val cur = _spatialAnchor.value
            val effectiveLighting = (profile.luminance * 0.42f + profile.localSurfaceLuminance * 0.58f).coerceIn(0.18f, 1.35f)
            // 若强光源较明确且尚未锁定世界方向，或置信度显著高时极缓慢校准世界方向光
            var nextHasWorldLight = cur.hasWorldLightDir
            var wlX = cur.worldLightDirX
            var wlY = cur.worldLightDirY
            var wlZ = cur.worldLightDirZ
            if (cur.isAnchored && profile.lightDirectionalStrength > 0.35f) {
                val candX = profile.lightDirectionX * camRight[0] - 0.55f * camForward[0]
                val candY = -(1.15f + (-profile.lightDirectionY).coerceIn(0f, 1f) * 0.9f)
                val candZ = profile.lightDirectionX * camRight[2] - 0.55f * camForward[2]
                val len = sqrt(candX * candX + candY * candY + candZ * candZ).coerceAtLeast(1e-4f)
                val nx = candX / len; val ny = candY / len; val nz = candZ / len
                if (!nextHasWorldLight) {
                    nextHasWorldLight = true
                    wlX = nx; wlY = ny; wlZ = nz
                } else {
                    // 极慢阻尼（0.02），只响应真实室内灯切换，绕圈走动时阴影稳固不动
                    wlX += (nx - wlX) * 0.02f
                    wlY += (ny - wlY) * 0.02f
                    wlZ += (nz - wlZ) * 0.02f
                    val nLen = sqrt(wlX * wlX + wlY * wlY + wlZ * wlZ).coerceAtLeast(1e-4f)
                    wlX /= nLen; wlY /= nLen; wlZ /= nLen
                }
            }

            _spatialAnchor.value = cur.copy(
                lightIntensity = effectiveLighting,
                isLowLight = profile.isLowLight,
                ambientColorTemp = profile.colorTemp,
                ambientTintRed = profile.tintR,
                ambientTintGreen = profile.tintG,
                ambientTintBlue = profile.tintB,
                envTopRed = profile.envTopR,
                envTopGreen = profile.envTopG,
                envTopBlue = profile.envTopB,
                envBottomRed = profile.envBottomR,
                envBottomGreen = profile.envBottomG,
                envBottomBlue = profile.envBottomB,
                envLeftRed = profile.envLeftR,
                envLeftGreen = profile.envLeftG,
                envLeftBlue = profile.envLeftB,
                envRightRed = profile.envRightR,
                envRightGreen = profile.envRightG,
                envRightBlue = profile.envRightB,
                sensorGrainIntensity = profile.sensorGrainIntensity,
                bloomIntensity = profile.bloomBleedFactor,
                localSurfaceLuminance = profile.localSurfaceLuminance,
                localSurfaceTintRed = profile.localSurfaceTintR,
                localSurfaceTintGreen = profile.localSurfaceTintG,
                localSurfaceTintBlue = profile.localSurfaceTintB,
                lightDirectionX = profile.lightDirectionX,
                lightDirectionY = profile.lightDirectionY,
                lightDirectionalStrength = profile.lightDirectionalStrength,
                hasWorldLightDir = nextHasWorldLight,
                worldLightDirX = wlX,
                worldLightDirY = wlY,
                worldLightDirZ = wlZ,
                deskTextureConfidence = profile.deskTextureConfidence,
                lensVignetteFactor = profile.lensVignetteFactor
            )
        }
    }

    fun updateScale(scaleMultiplier: Float) {
        synchronized(stateLock) {
            val current = _spatialAnchor.value.scaleFactor
            val next = (current * scaleMultiplier).coerceIn(0.4f, 2.5f)
            _spatialAnchor.value = _spatialAnchor.value.copy(scaleFactor = next)
        }
    }

    fun updateRotation(yawDeltaDegree: Float) {
        synchronized(stateLock) {
            val current = _spatialAnchor.value.rotationYaw
            val next = (current + yawDeltaDegree) % 360f
            _spatialAnchor.value = _spatialAnchor.value.copy(rotationYaw = next)
        }
    }

    fun updateSkeletonStance(stance: SkeletonStance) {
        synchronized(stateLock) {
            _spatialAnchor.value = _spatialAnchor.value.copy(skeletonStance = stance)
        }
    }

    fun updateCameraFocus(isFocusing: Boolean, timestamp: Long? = null) {
        synchronized(stateLock) {
            val cur = _spatialAnchor.value
            _spatialAnchor.value = cur.copy(
                isCameraFocusing = isFocusing,
                cameraFocusTimestamp = timestamp ?: cur.cameraFocusTimestamp
            )
        }
    }

    fun resetAnchor() {
        synchronized(stateLock) {
            val preservedStance = _spatialAnchor.value.skeletonStance
            hasAnchorPose = false
            isDragging = false
            visualConfidence = 0f
            visualEstimatedDistance = 0.65f
            keyframeReferenceDistance = 0.65f
            activeVisualKeyframeId = -1
            hasAcceptedVisualBasis = false
            landmarkValid.fill(false)
            landmarkKeyframeId = -1
            landmarkCount = 0
            lastVisualSolveNanos = 0L
            camPos[0] = 0f; camPos[1] = 0f; camPos[2] = 0f
            targetCamPos[0] = 0f; targetCamPos[1] = 0f; targetCamPos[2] = 0f
            _spatialAnchor.value = ARSpatialAnchor(
                screenX = 0.5f,
                screenY = 0.65f,
                distanceMeters = 0.65f,
                scaleFactor = 1.0f,
                rotationYaw = 0f,
                skeletonStance = preservedStance,
                isAnchored = false,
                isWorldAnchored = false,
                isInView = true,
                azimuthDeltaDegrees = 0f,
                effectiveVerticalFovDegrees = verticalFovDegrees,
                planeTypeDescription = "未锚定"
            )
            _trackingStatus.value = ARTrackingStatus.PLANE_DETECTED
        }
    }

    override fun onAccuracyChanged(sensor: Sensor?, accuracy: Int) {}

    private fun shortestAngleDelta(current: Float, target: Float): Float {
        var delta = (target - current) % 360f
        if (delta > 180f) delta -= 360f
        if (delta < -180f) delta += 360f
        return delta
    }

    private fun isNearIdentity(m: FloatArray): Boolean {
        return abs(m[0] - 1f) < 0.03f && abs(m[4] - 1f) < 0.03f && abs(m[8] - 1f) < 0.03f &&
                abs(m[1]) < 0.03f && abs(m[2]) < 0.03f && abs(m[3]) < 0.03f &&
                abs(m[5]) < 0.03f && abs(m[6]) < 0.03f && abs(m[7]) < 0.03f
    }

    private fun orthonormalizeEnuMatrix(m: FloatArray) {
        var z0 = m[2]; var z1 = m[5]; var z2 = m[8]
        val zn = sqrt(z0 * z0 + z1 * z1 + z2 * z2).coerceAtLeast(1e-5f)
        z0 /= zn; z1 /= zn; z2 /= zn

        var y0 = m[1]; var y1 = m[4]; var y2 = m[7]
        val dotYZ = y0 * z0 + y1 * z1 + y2 * z2
        y0 -= dotYZ * z0; y1 -= dotYZ * z1; y2 -= dotYZ * z2
        val yn = sqrt(y0 * y0 + y1 * y1 + y2 * y2).coerceAtLeast(1e-5f)
        y0 /= yn; y1 /= yn; y2 /= yn

        val x0 = y1 * z2 - y2 * z1
        val x1 = y2 * z0 - y0 * z2
        val x2 = y0 * z1 - y1 * z0

        m[0] = x0; m[3] = x1; m[6] = x2
        m[1] = y0; m[4] = y1; m[7] = y2
        m[2] = z0; m[5] = z1; m[8] = z2
    }
}
