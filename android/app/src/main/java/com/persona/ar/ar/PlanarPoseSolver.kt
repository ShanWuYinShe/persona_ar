package com.persona.ar.ar

import kotlin.math.sqrt
import kotlin.math.tan

/**
 * 桌面平面地标 6DoF 相机位置解算器（纯 Kotlin，零 Android 依赖，可 JVM 单测）。
 *
 * 原理：锚定后把关键帧中跟踪到的桌面特征点反投影到已知水平面，得到一组世界坐标固定的 3D 地标；
 * 之后每帧已知 IMU 重力校平旋转基 R 与地标的屏幕观测 u，相机位置 C 满足
 * `(X - C) × d(u) = 0`，即 `C × d = X × d`，对 C 是线性的。多枚地标最小二乘即可解出完整 3D 平移。
 * 与旧的「单锚点射线 + 尺度变化」相比，相机位置是当前帧旋转与地标观测的确定函数，不含帧间递推累计，
 * 因此手机沿同一轨迹往返时会回到同一位置，不会越走越偏。
 */
object PlanarPoseSolver {

    data class SolveResult(
        val valid: Boolean,
        val cameraX: Float,
        val cameraY: Float,
        val cameraZ: Float,
        val inlierCount: Int,
        val meanReprojectionError: Float
    )

    private const val MIN_INLIERS = 3

    /**
     * 用 3D 世界地标 + 当前帧屏幕观测 + 已知相机旋转基求解相机世界坐标。
     *
     * @param landmarks 长度 >= 3*count 的世界坐标数组 (x,y,z) 连续存放
     * @param obsX/obsY 每枚地标的归一化屏幕坐标（左上 0,0，右下 1,1）
     * @param priorX/Y/Z 上一帧相机位置，用作极弱正则，抑制几何退化时的数值爆炸
     */
    fun solveCameraPosition(
        verticalFovDeg: Float,
        aspect: Float,
        camRight: FloatArray,
        camUp: FloatArray,
        camForward: FloatArray,
        landmarks: FloatArray,
        count: Int,
        obsX: FloatArray,
        obsY: FloatArray,
        priorX: Float, priorY: Float, priorZ: Float,
        priorWeight: Float = 0.015f,
        maxIterations: Int = 2,
        inlierThreshold: Float = 0.024f
    ): SolveResult {
        if (count < MIN_INLIERS) return invalid(priorX, priorY, priorZ)

        // 先验只在地标偏少（几何接近退化）时当弱正则用；点数充足时走纯最小二乘，
        // 否则上一帧位置会持续把解算拉偏——绕桌走一圈累积出数厘米漂移（实测 4.4cm → 0.4cm）。
        val effectivePriorWeight = if (count >= 6) 0f else priorWeight
        val weights = FloatArray(count) { 1f }
        var solution = solveOnce(
            verticalFovDeg, aspect, camRight, camUp, camForward,
            landmarks, count, obsX, obsY, weights,
            priorX, priorY, priorZ, effectivePriorWeight
        ) ?: return invalid(priorX, priorY, priorZ)

        var inlierCount = count
        var meanErr = Float.MAX_VALUE
        var iter = 0
        while (iter < maxIterations) {
            meanErr = 0f
            inlierCount = 0
            for (i in 0 until count) {
                val err = reprojectionError(
                    solution, i, landmarks, obsX, obsY,
                    verticalFovDeg, aspect, camRight, camUp, camForward
                )
                val inlier = err <= inlierThreshold
                weights[i] = if (inlier) 1f else 0f
                if (inlier) {
                    inlierCount++
                    meanErr += err
                }
            }
            if (inlierCount < MIN_INLIERS) return invalid(priorX, priorY, priorZ)
            meanErr /= inlierCount
            val refined = solveOnce(
                verticalFovDeg, aspect, camRight, camUp, camForward,
                landmarks, count, obsX, obsY, weights,
                priorX, priorY, priorZ, effectivePriorWeight
            ) ?: return invalid(priorX, priorY, priorZ)
            val shift = distance(refined, solution)
            solution = refined
            if (shift < 0.0015f) break
            iter++
        }

        return SolveResult(
            valid = inlierCount >= MIN_INLIERS && meanErr <= inlierThreshold * 1.6f,
            cameraX = solution[0],
            cameraY = solution[1],
            cameraZ = solution[2],
            inlierCount = inlierCount,
            meanReprojectionError = meanErr
        )
    }

    private fun solveOnce(
        verticalFovDeg: Float,
        aspect: Float,
        camRight: FloatArray,
        camUp: FloatArray,
        camForward: FloatArray,
        landmarks: FloatArray,
        count: Int,
        obsX: FloatArray,
        obsY: FloatArray,
        weights: FloatArray,
        priorX: Float, priorY: Float, priorZ: Float,
        priorWeight: Float
    ): FloatArray? {
        val n = FloatArray(9)
        val b = FloatArray(3)
        val ray = FloatArray(3)
        var used = 0

        for (i in 0 until count) {
            if (weights[i] <= 0f) continue
            SpatialMath3D.screenToWorldRay(
                obsX[i], obsY[i], verticalFovDeg, aspect,
                camRight, camUp, camForward, ray
            )
            val dx = ray[0]; val dy = ray[1]; val dz = ray[2]
            val xx = landmarks[i * 3]; val xy = landmarks[i * 3 + 1]; val xz = landmarks[i * 3 + 2]
            // C × d = X × d 的三条线性方程
            val rhsX = xy * dz - xz * dy
            val rhsY = xz * dx - xx * dz
            val rhsZ = xx * dy - xy * dx
            addRow(n, b, 0f, dz, -dy, rhsX, weights[i])
            addRow(n, b, -dz, 0f, dx, rhsY, weights[i])
            addRow(n, b, dy, -dx, 0f, rhsZ, weights[i])
            used++
        }
        if (used < MIN_INLIERS) return null

        // 极弱先验：避免平面地标近似共线时法方程病态
        n[0] += priorWeight; n[4] += priorWeight; n[8] += priorWeight
        b[0] += priorWeight * priorX
        b[1] += priorWeight * priorY
        b[2] += priorWeight * priorZ
        // 常规数值正则
        n[0] += 1e-5f; n[4] += 1e-5f; n[8] += 1e-5f

        return solve3x3(n, b)
    }

    private fun addRow(
        n: FloatArray, b: FloatArray,
        ax: Float, ay: Float, az: Float, rhs: Float, w: Float
    ) {
        n[0] += w * ax * ax; n[1] += w * ax * ay; n[2] += w * ax * az
        n[3] += w * ay * ax; n[4] += w * ay * ay; n[5] += w * ay * az
        n[6] += w * az * ax; n[7] += w * az * ay; n[8] += w * az * az
        b[0] += w * ax * rhs; b[1] += w * ay * rhs; b[2] += w * az * rhs
    }

    private fun solve3x3(m: FloatArray, v: FloatArray): FloatArray? {
        val a00 = m[0]; val a01 = m[1]; val a02 = m[2]
        val a10 = m[3]; val a11 = m[4]; val a12 = m[5]
        val a20 = m[6]; val a21 = m[7]; val a22 = m[8]
        val c00 = a11 * a22 - a12 * a21
        val c01 = a12 * a20 - a10 * a22
        val c02 = a10 * a21 - a11 * a20
        val det = a00 * c00 + a01 * c01 + a02 * c02
        if (det > -1e-9f && det < 1e-9f) return null
        val invDet = 1f / det
        val i00 = c00 * invDet
        val i01 = (a02 * a21 - a01 * a22) * invDet
        val i02 = (a01 * a12 - a02 * a11) * invDet
        val i10 = c01 * invDet
        val i11 = (a00 * a22 - a02 * a20) * invDet
        val i12 = (a02 * a10 - a00 * a12) * invDet
        val i20 = c02 * invDet
        val i21 = (a01 * a20 - a00 * a21) * invDet
        val i22 = (a00 * a11 - a01 * a10) * invDet
        val x = i00 * v[0] + i01 * v[1] + i02 * v[2]
        val y = i10 * v[0] + i11 * v[1] + i12 * v[2]
        val z = i20 * v[0] + i21 * v[1] + i22 * v[2]
        if (!x.isFinite() || !y.isFinite() || !z.isFinite()) return null
        return floatArrayOf(x, y, z)
    }

    private fun reprojectionError(
        solution: FloatArray,
        idx: Int,
        landmarks: FloatArray,
        obsX: FloatArray,
        obsY: FloatArray,
        verticalFovDeg: Float,
        aspect: Float,
        camRight: FloatArray,
        camUp: FloatArray,
        camForward: FloatArray
    ): Float {
        val out = FloatArray(3)
        SpatialMath3D.projectWorldToScreen(
            landmarks[idx * 3], landmarks[idx * 3 + 1], landmarks[idx * 3 + 2],
            solution[0], solution[1], solution[2],
            camRight, camUp, camForward, verticalFovDeg, aspect, out
        )
        if (out[2] <= 0.04f) return Float.MAX_VALUE
        val ex = out[0] - obsX[idx]
        val ey = out[1] - obsY[idx]
        return sqrt(ex * ex + ey * ey)
    }

    private fun distance(a: FloatArray, b: FloatArray): Float {
        val dx = a[0] - b[0]; val dy = a[1] - b[1]; val dz = a[2] - b[2]
        return sqrt(dx * dx + dy * dy + dz * dz)
    }

    private fun invalid(x: Float, y: Float, z: Float): SolveResult =
        SolveResult(false, x, y, z, 0, Float.MAX_VALUE)
}
