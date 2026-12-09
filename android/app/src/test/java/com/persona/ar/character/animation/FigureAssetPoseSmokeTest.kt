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

    /**
     * 姿态方向回归：旧资产所有骨骼静置世界旋转=单位矩阵，动作层欧拉角即模型空间轴；
     * 换模型若坐标系约定不同（Blender 骨头 Y 轴沿骨、或在根节点加偏航），
     * 「垂臂 +rz」会变成「举臂」——这类错误只靠包围盒发现不了，必须断言方向。
     */
    @Test
    fun `idle lowers both arms below shoulders`() {
        val rig = parseRig()
        val animator = FigureAnimator(rig)
        val solver = PoseSolver(rig)
        animator.update(input())
        solver.solve(animator.angles, animator.hipsOffsetX, animator.hipsOffsetY, animator.hipsOffsetZ)

        fun y(bone: HumanoidBone): Float {
            val out = FloatArray(3)
            solver.worldPosition(rig.humanoid.getValue(bone), out)
            return out[1]
        }

        assertTrue(
            "待机应垂臂：左手 y=${y(HumanoidBone.HAND_L)} 肩 y=${y(HumanoidBone.SHOULDER_L)}（正负号反了会举臂）",
            y(HumanoidBone.HAND_L) < y(HumanoidBone.SHOULDER_L) - 0.3f
        )
        assertTrue(
            "待机应垂臂：右手 y=${y(HumanoidBone.HAND_R)} 肩 y=${y(HumanoidBone.SHOULDER_R)}",
            y(HumanoidBone.HAND_R) < y(HumanoidBone.SHOULDER_R) - 0.3f
        )
    }

    @Test
    fun `wave raises right hand above head`() {
        val rig = parseRig()
        val animator = FigureAnimator(rig)
        val solver = PoseSolver(rig)
        animator.update(input(action = ActionType.WAVE, elapsed = 1.1f))
        solver.solve(animator.angles, animator.hipsOffsetX, animator.hipsOffsetY, animator.hipsOffsetZ)
        val hand = FloatArray(3)
        solver.worldPosition(rig.humanoid.getValue(HumanoidBone.HAND_R), hand)
        val head = FloatArray(3)
        solver.worldPosition(rig.humanoid.getValue(HumanoidBone.HEAD), head)
        assertTrue("挥手应把手举过头部：hand.y=${hand[1]} head.y=${head[1]}", hand[1] > head[1])
    }

    @Test
    fun `sitting lowers hips and bends knees forward`() {
        val rig = parseRig()
        val animator = FigureAnimator(rig)
        val solver = PoseSolver(rig)
        // 坐姿系数按时间平滑（见 FigureAnimator 的 sitTarget 交叉淡化），单帧不会到位
        repeat(90) { animator.update(input()) }
        solver.solve(animator.angles, animator.hipsOffsetX, animator.hipsOffsetY, animator.hipsOffsetZ)
        val hipsStanding = FloatArray(3)
        solver.worldPosition(rig.humanoid.getValue(HumanoidBone.HIPS), hipsStanding)
        val kneeStanding = FloatArray(3)
        solver.worldPosition(rig.humanoid.getValue(HumanoidBone.LOWER_LEG_L), kneeStanding)
        val kneeZStanding = kneeStanding[2]

        repeat(90) { animator.update(input(stance = SkeletonStance.SITTING)) }
        solver.solve(animator.angles, animator.hipsOffsetX, animator.hipsOffsetY, animator.hipsOffsetZ)
        val hipsSitting = FloatArray(3)
        solver.worldPosition(rig.humanoid.getValue(HumanoidBone.HIPS), hipsSitting)
        val kneeSitting = FloatArray(3)
        solver.worldPosition(rig.humanoid.getValue(HumanoidBone.LOWER_LEG_L), kneeSitting)

        assertTrue("坐姿应降低骨盆：standing=${hipsStanding[1]} sitting=${hipsSitting[1]}",
            hipsSitting[1] < hipsStanding[1] - 0.25f)
        // 模型面朝 -Z：屈膝时膝盖应向 -Z 前伸
        assertTrue("坐姿膝盖应向前（-Z）伸出：standing=$kneeZStanding sitting=${kneeSitting[2]}",
            kneeSitting[2] < kneeZStanding - 0.1f)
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
