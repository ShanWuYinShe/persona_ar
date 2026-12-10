package com.persona.ar.ar

import org.junit.Assert.*
import org.junit.Test
import kotlin.math.abs
import kotlin.math.cos
import kotlin.math.sin
import kotlin.math.sqrt

/**
 * 平面地标位姿解算纯数学回归：
 * 1. 已知相机位姿 + 桌面地标投影，解算必须还原相机位置；
 * 2. 加入像素噪声/单个离群点仍稳定；
 * 3. 沿同一轨迹走一圈回到起点，解算结果必须与起点一致（往返可复现）。
 */
class PlanarPoseSolverTest {

    private val fov = 62f
    private val aspect = 1080f / 2340f

    private class Basis(val right: FloatArray, val up: FloatArray, val forward: FloatArray)

    private fun lookAtBasis(cam: FloatArray, target: FloatArray): Basis {
        var fx = target[0] - cam[0]
        var fy = target[1] - cam[1]
        var fz = target[2] - cam[2]
        val fl = sqrt(fx * fx + fy * fy + fz * fz)
        fx /= fl; fy /= fl; fz /= fl
        // right = normalize(forward × worldUp)
        var rx = fy * 0f - fz * 1f
        var ry = fz * 0f - fx * 0f
        var rz = fx * 1f - fy * 0f
        val rl = sqrt(rx * rx + ry * ry + rz * rz)
        rx /= rl; ry /= rl; rz /= rl
        // up = right × forward
        val ux = ry * fz - rz * fy
        val uy = rz * fx - rx * fz
        val uz = rx * fy - ry * fx
        return Basis(floatArrayOf(rx, ry, rz), floatArrayOf(ux, uy, uz), floatArrayOf(fx, fy, fz))
    }

    private fun makeLandmarks(): FloatArray {
        val pts = ArrayList<Float>()
        // 桌面平面 y=0，模型脚底附近 3x3 网格
        for (gx in -1..1) {
            for (gz in -1..1) {
                pts.add(gx * 0.14f)
                pts.add(0f)
                pts.add(gz * 0.14f)
            }
        }
        return pts.toFloatArray()
    }

    private fun projectAll(
        landmarks: FloatArray,
        count: Int,
        cam: FloatArray,
        basis: Basis,
        outX: FloatArray,
        outY: FloatArray
    ): Int {
        var n = 0
        val screen = FloatArray(3)
        for (i in 0 until count) {
            val visible = SpatialMath3D.projectWorldToScreen(
                landmarks[i * 3], landmarks[i * 3 + 1], landmarks[i * 3 + 2],
                cam[0], cam[1], cam[2], basis.right, basis.up, basis.forward, fov, aspect, screen
            )
            if (visible) {
                outX[n] = screen[0]
                outY[n] = screen[1]
                n++
            }
        }
        return n
    }

    @Test
    fun `recovers known camera position from planar landmarks`() {
        val landmarks = makeLandmarks()
        val count = landmarks.size / 3
        val cam = floatArrayOf(0.10f, 0.36f, 0.62f)
        val basis = lookAtBasis(cam, floatArrayOf(0f, 0.02f, 0f))
        val obsX = FloatArray(count)
        val obsY = FloatArray(count)
        val n = projectAll(landmarks, count, cam, basis, obsX, obsY)
        assertEquals("全部地标应可见", count, n)

        val result = PlanarPoseSolver.solveCameraPosition(
            fov, aspect, basis.right, basis.up, basis.forward,
            landmarks, count, obsX, obsY,
            cam[0] + 0.08f, cam[1] - 0.05f, cam[2] + 0.06f
        )
        assertTrue("应成功解算", result.valid)
        assertEquals(cam[0], result.cameraX, 0.012f)
        assertEquals(cam[1], result.cameraY, 0.012f)
        assertEquals(cam[2], result.cameraZ, 0.012f)
    }

    @Test
    fun `ignores one outlier observation`() {
        val landmarks = makeLandmarks()
        val count = landmarks.size / 3
        val cam = floatArrayOf(-0.08f, 0.33f, 0.58f)
        val basis = lookAtBasis(cam, floatArrayOf(0.02f, 0.0f, 0f))
        val obsX = FloatArray(count)
        val obsY = FloatArray(count)
        projectAll(landmarks, count, cam, basis, obsX, obsY)
        // 第 4 个点被前景手掌污染，偏移 15% 屏幕
        obsX[4] += 0.15f
        obsY[4] += 0.10f

        val result = PlanarPoseSolver.solveCameraPosition(
            fov, aspect, basis.right, basis.up, basis.forward,
            landmarks, count, obsX, obsY,
            cam[0], cam[1], cam[2]
        )
        assertTrue("离群点不应使解算失败", result.valid)
        assertEquals("应剔除 1 个离群点", count - 1, result.inlierCount)
        assertEquals(cam[0], result.cameraX, 0.02f)
        assertEquals(cam[1], result.cameraY, 0.02f)
        assertEquals(cam[2], result.cameraZ, 0.02f)
    }

    @Test
    fun `same trajectory returns to identical camera position`() {
        val landmarks = makeLandmarks()
        val count = landmarks.size / 3
        val center = floatArrayOf(0f, 0.02f, 0f)
        val radius = 0.55f
        val height = 0.36f
        val steps = 30

        fun poseAt(step: Int): Pair<FloatArray, Basis> {
            val t = step.toFloat() / steps
            val angle = Math.toRadians((-55.0 + 110.0 * t)).toFloat()
            val cam = floatArrayOf(
                center[0] + radius * sin(angle),
                height,
                center[2] + radius * cos(angle)
            )
            return cam to lookAtBasis(cam, center)
        }

        fun solveAt(step: Int, prior: FloatArray): FloatArray {
            val (cam, basis) = poseAt(step)
            val visibleLandmarks = ArrayList<Float>(count * 3)
            val visibleObsX = ArrayList<Float>(count)
            val visibleObsY = ArrayList<Float>(count)
            val screen = FloatArray(3)
            for (i in 0 until count) {
                val ok = SpatialMath3D.projectWorldToScreen(
                    landmarks[i * 3], landmarks[i * 3 + 1], landmarks[i * 3 + 2],
                    cam[0], cam[1], cam[2], basis.right, basis.up, basis.forward, fov, aspect, screen
                )
                if (!ok) continue
                visibleLandmarks.add(landmarks[i * 3])
                visibleLandmarks.add(landmarks[i * 3 + 1])
                visibleLandmarks.add(landmarks[i * 3 + 2])
                visibleObsX.add(screen[0])
                visibleObsY.add(screen[1])
            }
            val n = visibleObsX.size
            assertTrue(n >= 6)
            val result = PlanarPoseSolver.solveCameraPosition(
                fov, aspect, basis.right, basis.up, basis.forward,
                visibleLandmarks.toFloatArray(), n,
                visibleObsX.toFloatArray(), visibleObsY.toFloatArray(),
                prior[0], prior[1], prior[2]
            )
            assertTrue(result.valid)
            val pos = floatArrayOf(result.cameraX, result.cameraY, result.cameraZ)
            val err = sqrt(
                (pos[0] - cam[0]) * (pos[0] - cam[0]) +
                    (pos[1] - cam[1]) * (pos[1] - cam[1]) +
                    (pos[2] - cam[2]) * (pos[2] - cam[2])
            )
            assertTrue("step=$step 解算误差应小于 2cm，实际 $err", err < 0.02f)
            return pos
        }

        var prior = poseAt(0).first
        val start = solveAt(0, prior)
        for (step in 1..steps) {
            prior = solveAt(step, prior)
        }
        for (step in steps downTo 1) {
            prior = solveAt(step, prior)
        }
        val returned = solveAt(0, prior)
        assertEquals(start[0], returned[0], 1e-4f)
        assertEquals(start[1], returned[1], 1e-4f)
        assertEquals(start[2], returned[2], 1e-4f)
    }

    /**
     * 整条轨迹的噪声基线：沿 30 步圆弧走一圈，每步观测叠加 2px 高斯噪声，
     * 先验用上一步解算结果（模拟真实管线），要求单步误差不超标、走到终点不累积漂移。
     */
    @Test
    fun `noisy trajectory keeps per-step error bounded without drift`() {
        val landmarks = makeLandmarks()
        val count = landmarks.size / 3
        val center = floatArrayOf(0f, 0.02f, 0f)
        val radius = 0.55f
        val height = 0.36f
        val steps = 30
        val sigma = 2f / 1080f

        fun poseAt(step: Int): Pair<FloatArray, Basis> {
            val t = step.toFloat() / steps
            val angle = Math.toRadians((-55.0 + 110.0 * t)).toFloat()
            val cam = floatArrayOf(
                center[0] + radius * sin(angle),
                height,
                center[2] + radius * cos(angle)
            )
            return cam to lookAtBasis(cam, center)
        }

        val rnd = java.util.Random(20261210L)
        fun solveAt(step: Int, prior: FloatArray): Pair<FloatArray, Float> {
            val (cam, basis) = poseAt(step)
            val visibleLandmarks = ArrayList<Float>(count * 3)
            val visibleObsX = ArrayList<Float>(count)
            val visibleObsY = ArrayList<Float>(count)
            val screen = FloatArray(3)
            for (i in 0 until count) {
                val ok = SpatialMath3D.projectWorldToScreen(
                    landmarks[i * 3], landmarks[i * 3 + 1], landmarks[i * 3 + 2],
                    cam[0], cam[1], cam[2], basis.right, basis.up, basis.forward, fov, aspect, screen
                )
                if (!ok) continue
                visibleLandmarks.add(landmarks[i * 3])
                visibleLandmarks.add(landmarks[i * 3 + 1])
                visibleLandmarks.add(landmarks[i * 3 + 2])
                visibleObsX.add(screen[0] + (rnd.nextGaussian() * sigma).toFloat())
                visibleObsY.add(screen[1] + (rnd.nextGaussian() * sigma).toFloat())
            }
            val n = visibleObsX.size
            assertTrue(n >= 6)
            val result = PlanarPoseSolver.solveCameraPosition(
                fov, aspect, basis.right, basis.up, basis.forward,
                visibleLandmarks.toFloatArray(), n,
                visibleObsX.toFloatArray(), visibleObsY.toFloatArray(),
                prior[0], prior[1], prior[2]
            )
            assertTrue("step=$step 噪声下解算不应失败", result.valid)
            val pos = floatArrayOf(result.cameraX, result.cameraY, result.cameraZ)
            val err = sqrt(
                (pos[0] - cam[0]) * (pos[0] - cam[0]) +
                    (pos[1] - cam[1]) * (pos[1] - cam[1]) +
                    (pos[2] - cam[2]) * (pos[2] - cam[2])
            )
            return pos to err
        }

        var prior = poseAt(0).first
        var worst = 0f
        for (step in 0..steps) {
            val (pos, err) = solveAt(step, prior)
            prior = pos
            worst = maxOf(worst, err)
        }
        val (endPos, endErr) = solveAt(0, prior)
        val endCam = poseAt(0).first
        val drift = sqrt(
            (endPos[0] - endCam[0]) * (endPos[0] - endCam[0]) +
                (endPos[1] - endCam[1]) * (endPos[1] - endCam[1]) +
                (endPos[2] - endCam[2]) * (endPos[2] - endCam[2])
        )
        // 对照：用真值当先验重解起点，区分「噪声本身」与「先验漂移带偏」
        val (truthPriorPos) = solveAt(0, endCam)
        val truthDrift = sqrt(
            (truthPriorPos[0] - endCam[0]) * (truthPriorPos[0] - endCam[0]) +
                (truthPriorPos[1] - endCam[1]) * (truthPriorPos[1] - endCam[1]) +
                (truthPriorPos[2] - endCam[2]) * (truthPriorPos[2] - endCam[2])
        )
        println("[trajectory-baseline] 单步最坏误差 = ${String.format("%.1f", worst * 100)} cm；漂移先验回解误差 = ${String.format("%.1f", drift * 100)} cm；真值先验回解误差 = ${String.format("%.1f", truthDrift * 100)} cm")
        // 实测（2px 噪声，先验链式传递）：单步 0.4cm、绕回起点 0.1cm、真值先验 0.2cm。
        // 阈值留 ~3 倍余量；先验自适应权重之前绕回起点是 4.4cm，这条断言用于防止回退。
        assertTrue("单步最坏误差 ${String.format("%.1f", worst * 100)}cm 应 ≤ 1.5cm", worst <= 0.015f)
        assertTrue("绕一圈回到起点误差 ${String.format("%.1f", drift * 100)}cm 应 ≤ 0.5cm（无累积漂移）", drift <= 0.005f)
        assertTrue("真值先验回解误差 ${String.format("%.1f", truthDrift * 100)}cm 应 ≤ 0.5cm", truthDrift <= 0.005f)
        assertTrue("终点单步误差 ${String.format("%.1f", endErr * 100)}cm 应 ≤ 1.5cm", endErr <= 0.015f)
    }

    @Test
    fun `rejects insufficient landmarks`() {
        val result = PlanarPoseSolver.solveCameraPosition(
            fov, aspect,
            floatArrayOf(1f, 0f, 0f), floatArrayOf(0f, 1f, 0f), floatArrayOf(0f, 0f, -1f),
            FloatArray(6), 2, FloatArray(2), FloatArray(2),
            0f, 0.3f, 0f
        )
        assertFalse(result.valid)
    }

    /**
     * 噪声基线：给所有地标观测叠加高斯像素噪声（sigma 以 1080 宽屏幕的像素计），
     * 解算出的相机位置相对真值的绝对误差必须保持在 cm 级，作为后续调参与真机对比的量化基线。
     */
    @Test
    fun `pixel noise keeps camera error within cm baseline`() {
        val landmarks = makeLandmarks()
        val count = landmarks.size / 3
        val cam = floatArrayOf(0.12f, 0.37f, 0.60f)
        val basis = lookAtBasis(cam, floatArrayOf(0f, 0.02f, 0f))

        fun worstErrorMeters(pixels: Float): Float {
            val sigma = pixels / 1080f
            var worst = 0f
            repeat(20) { seed ->
                val rnd = java.util.Random(seed.toLong() * 7919 + 17)
                val obsX = FloatArray(count)
                val obsY = FloatArray(count)
                projectAll(landmarks, count, cam, basis, obsX, obsY)
                for (i in 0 until count) {
                    obsX[i] += (rnd.nextGaussian() * sigma).toFloat()
                    obsY[i] += (rnd.nextGaussian() * sigma).toFloat()
                }
                val r = PlanarPoseSolver.solveCameraPosition(
                    fov, aspect, basis.right, basis.up, basis.forward,
                    landmarks, count, obsX, obsY,
                    cam[0], cam[1], cam[2]
                )
                assertTrue("噪声下解算不应失败", r.valid)
                val dx = r.cameraX - cam[0]
                val dy = r.cameraY - cam[1]
                val dz = r.cameraZ - cam[2]
                worst = maxOf(worst, sqrt(dx * dx + dy * dy + dz * dz))
            }
            return worst
        }

        // 实测（20 个固定种子）：2px → 0.4cm、4px → 0.8cm。阈值取 ~2.5 倍余量，
        // 既不被随机种子抖动误伤，又能在解算精度退化时报警；真机对比时同步复核这两个数字。
        for ((pixels, limitMeters) in listOf(2f to 0.010f, 4f to 0.020f)) {
            val worst = worstErrorMeters(pixels)
            println("[noise-baseline] ${pixels}px 最坏位置误差 = ${String.format("%.1f", worst * 100)} cm")
            assertTrue(
                "${pixels}px 像素噪声下最坏位置误差 ${String.format("%.1f", worst * 100)}cm 应不超过 ${String.format("%.0f", limitMeters * 100)}cm",
                worst <= limitMeters
            )
        }
    }
}