package com.persona.ar.character.animation

import com.persona.ar.character.skeleton.SkeletonStance
import com.persona.ar.data.model.ActionType
import com.persona.ar.data.model.EmotionType
import com.persona.ar.data.model.TouchPart
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File
import kotlin.math.abs
import kotlin.math.sqrt

/**
 * 真实资产的姿态冒烟测试：把每一类动作/触摸/坐姿都跑一遍 FK，
 * 断言关节坐标有限且落在「身高 1.6m 手办」的合理包围盒内。
 *
 * 合成骨架（TestRigs）测的是数学与曲线；这里测的是**当前入库资产**的骨骼轴向与尺度，
 * 换模型后若静置姿态/绑定轴与动作层假设不符，关节会被甩到远处或出现 NaN——本轮之前只能靠真机肉眼发现。
 */
class FigureAssetPoseSmokeTest {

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
        assertNotNull("figure.glb 必须能被 GltfRigParser 解析", rig)
        return requireNotNull(rig)
    }

    private fun input(
        action: ActionType = ActionType.IDLE,
        elapsed: Float = Float.MAX_VALUE,
        stance: SkeletonStance = SkeletonStance.STANDING,
        touch: TouchPart? = null,
        touchElapsed: Float = Float.MAX_VALUE
    ): AnimationInput {
        val i = AnimationInput()
        i.dtSeconds = 1f / 60f
        i.timeSeconds = 1.0f
        i.action = action
        i.actionElapsed = elapsed
        i.emotion = EmotionType.NEUTRAL
        i.expression = "SMILE"
        i.stance = stance
        i.touchReaction = touch
        i.touchElapsed = touchElapsed
        return i
    }

    private fun assertSanePose(rig: GltfRig, solver: PoseSolver, label: String) {
        val pos = FloatArray(3)
        for (node in 0 until rig.nodeCount) {
            solver.worldPosition(node, pos)
            val name = rig.names.getOrNull(node) ?: node.toString()
            assertTrue(
                "$label：关节 $name 出现非有限坐标 (${pos[0]}, ${pos[1]}, ${pos[2]})",
                pos.all { it.isFinite() }
            )
            // 身高 1.64m 的手办：站立 y≈0..1.7，坐姿骨盆下沉 0.4m，跳跃上抬 ~0.3m；
            // 横向/纵深留足挥手与鞠躬余量。超出说明骨骼轴向或尺度与动作层假设不符。
            assertTrue(
                "$label：关节 $name 跑出合理包围盒 (${pos[0]}, ${pos[1]}, ${pos[2]})",
                abs(pos[0]) < 1.6f && pos[1] > -1.2f && pos[1] < 2.6f && abs(pos[2]) < 1.6f
            )
        }
        val hips = FloatArray(3).also { solver.worldPosition(rig.humanoid.getValue(HumanoidBone.HIPS), it) }
        for (bone in listOf(HumanoidBone.HAND_L, HumanoidBone.HAND_R, HumanoidBone.HEAD)) {
            val p = FloatArray(3).also { solver.worldPosition(rig.humanoid.getValue(bone), it) }
            val d = sqrt(
                (p[0] - hips[0]) * (p[0] - hips[0]) +
                    (p[1] - hips[1]) * (p[1] - hips[1]) +
                    (p[2] - hips[2]) * (p[2] - hips[2])
            )
            assertTrue("$label：$bone 离骨盆 ${d}m，超出肢体长度合理范围", d < 1.3f)
        }
    }

    @Test
    fun `every action phase keeps joints finite and near the body`() {
        val rig = parseRig()
        val animator = FigureAnimator(rig)
        val solver = PoseSolver(rig)
        val cases = ArrayList<Pair<ActionType, Float>>()
        for (action in ActionType.values()) {
            val duration = ActionTiming.durationOf(action)
            if (duration > 0f) {
                for (fraction in floatArrayOf(0.3f, 0.55f, 0.8f)) cases.add(action to duration * fraction)
            }
        }
        // 保持型动作：打盹（持续时间 0）与待机各取一帧
        cases.add(ActionType.SLEEP to 1.5f)
        cases.add(ActionType.IDLE to 1.0f)

        for ((action, elapsed) in cases) {
            animator.update(input(action = action, elapsed = elapsed))
            solver.solve(animator.angles, animator.hipsOffsetX, animator.hipsOffsetY, animator.hipsOffsetZ)
            assertSanePose(rig, solver, "$action@${elapsed}s")
        }
    }

    @Test
    fun `sitting stance keeps joints finite and near the body`() {
        val rig = parseRig()
        val animator = FigureAnimator(rig)
        val solver = PoseSolver(rig)
        for (elapsed in floatArrayOf(0.4f, 1.2f, 3.0f)) {
            animator.update(
                input(action = ActionType.SIT, elapsed = elapsed, stance = SkeletonStance.SITTING)
            )
            solver.solve(animator.angles, animator.hipsOffsetX, animator.hipsOffsetY, animator.hipsOffsetZ)
            assertSanePose(rig, solver, "SIT@${elapsed}s")
        }
    }

    @Test
    fun `touch reactions keep joints finite and near the body`() {
        val rig = parseRig()
        val animator = FigureAnimator(rig)
        val solver = PoseSolver(rig)
        for (part in TouchPart.values()) {
            for (elapsed in floatArrayOf(0.5f, 1.3f, 2.2f)) {
                animator.update(input(touch = part, touchElapsed = elapsed))
                solver.solve(animator.angles, animator.hipsOffsetX, animator.hipsOffsetY, animator.hipsOffsetZ)
                assertSanePose(rig, solver, "TOUCH-$part@${elapsed}s")
            }
        }
    }
}
