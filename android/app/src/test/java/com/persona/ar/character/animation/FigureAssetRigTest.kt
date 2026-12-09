package com.persona.ar.character.animation

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import kotlin.math.abs

/**
 * 入库的 `assets/models/hoshino/figure.glb` 是渲染层的硬契约：
 *  - 骨骼按标准 humanoid 命名（GltfRigParser 的别名表要能全部映射）；
 *  - 每个网格都是蒙皮网格，且带裙摆链与手指链（坐姿裙摆补偿、手指动画依赖它们）；
 *  - 静置姿态是 T-pose（动作层的所有角度都按这个基准调过）。
 *
 * 模型换代（例如换成外部生成的 GLB）时先跑本用例，把不兼容的资产挡在主干之外。
 */
class FigureAssetRigTest {

    private fun assetFile(): File {
        val candidates = listOf(
            File("src/main/assets/models/hoshino/figure.glb"),
            File("android/app/src/main/assets/models/hoshino/figure.glb"),
            File("../app/src/main/assets/models/hoshino/figure.glb")
        )
        return candidates.firstOrNull { it.isFile }
            ?: error("找不到 figure.glb，候选路径：" + candidates.joinToString { it.absolutePath })
    }

    private fun parseRig(): GltfRig {
        val rig = GltfRigParser.parse(assetFile().readBytes())
        assertNotNull("figure.glb 必须能被 GltfRigParser 解析（节点/蒙皮/inverseBind 契约）", rig)
        return requireNotNull(rig)
    }

    @Test
    fun `figure asset maps every humanoid bone and skins every mesh`() {
        val rig = parseRig()
        assertEquals(
            "humanoid 骨骼需全部映射到别名表",
            HumanoidBone.values().size,
            rig.humanoid.size
        )
        assertTrue("蒙皮网格数量异常：${rig.meshNodes.size}", rig.meshNodes.size >= 10)
        assertTrue("没有任何 skin", rig.skins.isNotEmpty())
        assertTrue("手指关节缺失，手指无法动画", rig.fingerJoints.size >= 30)
    }

    @Test
    fun `figure asset keeps left and right skirt chains`() {
        val rig = parseRig()
        assertEquals("前裙摆应有左右两条链", 2, rig.skirtFrontChains.size)
        assertEquals("后裙摆应有左右两条链", 2, rig.skirtBackChains.size)
        assertEquals("侧裙摆应有左右两条链", 2, rig.skirtSideChains.size)
    }

    @Test
    fun `figure asset rest pose is t pose`() {
        val rig = parseRig()
        val solver = PoseSolver(rig)
        solver.solve(FloatArray(rig.nodeCount * 3), 0f, 0f, 0f)

        fun bonePosition(bone: HumanoidBone): FloatArray {
            val node = rig.humanoid[bone] ?: error("缺少骨骼 $bone")
            val out = FloatArray(3)
            solver.worldPosition(node, out)
            return out
        }

        val shoulderLeft = bonePosition(HumanoidBone.SHOULDER_L)
        val shoulderRight = bonePosition(HumanoidBone.SHOULDER_R)
        val handLeft = bonePosition(HumanoidBone.HAND_L)
        val handRight = bonePosition(HumanoidBone.HAND_R)

        assertTrue(
            "左手未与肩同高（疑似 A-pose）：hand.y=${handLeft[1]} shoulder.y=${shoulderLeft[1]}",
            abs(handLeft[1] - shoulderLeft[1]) < 0.12f
        )
        assertTrue(
            "右手未与肩同高（疑似 A-pose）：hand.y=${handRight[1]} shoulder.y=${shoulderRight[1]}",
            abs(handRight[1] - shoulderRight[1]) < 0.12f
        )
        assertTrue(
            "左手横向伸展不足：dx=${handLeft[0] - shoulderLeft[0]}",
            handLeft[0] - shoulderLeft[0] < -0.3f
        )
        assertTrue(
            "右手横向伸展不足：dx=${handRight[0] - shoulderRight[0]}",
            handRight[0] - shoulderRight[0] > 0.3f
        )
    }
}
