package com.persona.ar.character.animation

import com.persona.ar.data.model.EmotionType
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 用重转后 vivi/figure.glb 的 mesh 级 extras.targetNames（41 个，gltfio 1.81 的读取位置）
 * 验证 FaceRig 能解析出口型/眨眼/表情预设所需的全部 morph 索引。
 * 局限：纯 JVM 测不到 gltfio 原生层读 mesh.extras 的行为，那部分由真机 FaceBind 日志覆盖（待补测）。
 */
class FaceRigNamesTest {

    // 与 vivi/figure.glb meshes[0].extras.targetNames 逐字一致（2026-12 重转后二进制核对）
    private val viviNames: Array<String> = arrayOf(
        "Face.M_F00_000_00_Fcl_ALL_Angry",
        "Face.M_F00_000_00_Fcl_ALL_Fun",
        "Face.M_F00_000_00_Fcl_ALL_Joy",
        "Face.M_F00_000_00_Fcl_ALL_Sorrow",
        "Face.M_F00_000_00_Fcl_ALL_Surprised",
        "Face.M_F00_000_00_Fcl_BRW_Angry",
        "Face.M_F00_000_00_Fcl_BRW_Fun",
        "Face.M_F00_000_00_Fcl_BRW_Joy",
        "Face.M_F00_000_00_Fcl_BRW_Sorrow",
        "Face.M_F00_000_00_Fcl_BRW_Surprised",
        "Face.M_F00_000_00_Fcl_EYE_Natural",
        "Face.M_F00_000_00_Fcl_EYE_Angry",
        "Face.M_F00_000_00_Fcl_EYE_Close",
        "Face.M_F00_000_00_Fcl_EYE_Close_R",
        "Face.M_F00_000_00_Fcl_EYE_Close_L",
        "Face.M_F00_000_00_Fcl_EYE_Joy",
        "Face.M_F00_000_00_Fcl_EYE_Joy_R",
        "Face.M_F00_000_00_Fcl_EYE_Joy_L",
        "Face.M_F00_000_00_Fcl_EYE_Sorrow",
        "Face.M_F00_000_00_Fcl_EYE_Surprised",
        "Face.M_F00_000_00_Fcl_EYE_Extra",
        "Face.M_F00_000_00_Fcl_MTH_Up",
        "Face.M_F00_000_00_Fcl_MTH_Down",
        "Face.M_F00_000_00_Fcl_MTH_Angry",
        "Face.M_F00_000_00_Fcl_MTH_Neutral",
        "Face.M_F00_000_00_Fcl_MTH_Fun",
        "Face.M_F00_000_00_Fcl_MTH_Joy",
        "Face.M_F00_000_00_Fcl_MTH_Sorrow",
        "Face.M_F00_000_00_Fcl_MTH_Surprised",
        "Face.M_F00_000_00_Fcl_MTH_A",
        "Face.M_F00_000_00_Fcl_MTH_I",
        "Face.M_F00_000_00_Fcl_MTH_U",
        "Face.M_F00_000_00_Fcl_MTH_E",
        "Face.M_F00_000_00_Fcl_MTH_O",
        "Face.M_F00_000_00_Fcl_HA_Fung1",
        "Face.M_F00_000_00_Fcl_HA_Fung1_Low",
        "Face.M_F00_000_00_Fcl_HA_Fung1_Up",
        "Face.M_F00_000_00_Fcl_HA_Fung2",
        "Face.M_F00_000_00_Fcl_HA_Fung2_Low",
        "Face.M_F00_000_00_Fcl_HA_Fung2_Up",
        "EyeExtra_01.M_F00_000_00_EyeExtra_On",
    )

    private fun keyIndex(key: String): Int =
        viviNames.indexOfFirst { it.substringAfterLast("Fcl_", it) == key }

    private fun intField(rig: FaceRig, name: String): Int {
        val f = FaceRig::class.java.getDeclaredField(name)
        f.isAccessible = true
        return f.getInt(rig)
    }

    @Test
    fun `vivi mesh targetNames are 41 clean Fcl names at expected indexes`() {
        assertEquals(41, viviNames.size)
        assertTrue("全部名称非空", viviNames.all { it.isNotBlank() })
        assertTrue("含 Fcl_ 前缀名称", viviNames.any { it.contains("Fcl_") })
        assertEquals(29, keyIndex("MTH_A"))
        assertEquals(30, keyIndex("MTH_I"))
        assertEquals(31, keyIndex("MTH_U"))
        assertEquals(32, keyIndex("MTH_E"))
        assertEquals(33, keyIndex("MTH_O"))
        assertEquals(12, keyIndex("EYE_Close"))
        val rig = FaceRig(viviNames)
        assertEquals(41, rig.morphCount)
    }

    @Test
    fun `mouth and blink indexes resolve for vowel morphs and eye close`() {
        val rig = FaceRig(viviNames)
        // 私有索引经反射核对：MTH_A/I/U/E/O 在 mouthIndices 前五槽，mthA/eyeClose 单独缓存
        val f = FaceRig::class.java.getDeclaredField("mouthIndices")
        f.isAccessible = true
        val mouthIndices = f.get(rig) as IntArray
        assertEquals(29, mouthIndices[0]) // MTH_A
        assertEquals(30, mouthIndices[1]) // MTH_I
        assertEquals(31, mouthIndices[2]) // MTH_U
        assertEquals(32, mouthIndices[3]) // MTH_E
        assertEquals(33, mouthIndices[4]) // MTH_O
        assertEquals(29, intField(rig, "mthA"))
        assertEquals(12, intField(rig, "eyeClose"))
    }

    @Test
    fun `blink and vowel mouth respond through public fillWeights`() {
        val rig = FaceRig(viviNames)
        val out = FloatArray(rig.morphCount)
        rig.fillWeights(out, "SMILE", EmotionType.NEUTRAL, eyesClosed = 1f, mouthOpen = 0f)
        assertEquals("EYE_Close 应被眨眼权重驱动到 1", 1f, out[keyIndex("EYE_Close")], 1e-4f)
        rig.fillWeights(out, "SMILE", EmotionType.NEUTRAL, eyesClosed = 0f, mouthOpen = 0.8f)
        assertTrue("MTH_A 应随口型张开", out[keyIndex("MTH_A")] > 0.6f)
    }

    @Test
    fun `expression presets drive resolved morphs without ALL stacking`() {
        val rig = FaceRig(viviNames)
        val out = FloatArray(rig.morphCount)
        rig.fillWeights(out, "JOY", EmotionType.JOY, 0f, 0f)
        assertTrue("BRW_Joy 预设应激活", out[keyIndex("BRW_Joy")] > 0.7f)
        assertTrue("EYE_Joy 预设应激活", out[keyIndex("EYE_Joy")] > 0.8f)
        assertTrue("HA_Fung1 预设应激活小虎牙", out[keyIndex("HA_Fung1")] > 0.5f)
        assertEquals("不应叠加 ALL_Joy 复合形变", 0f, out[keyIndex("ALL_Joy")], 1e-4f)
        rig.fillWeights(out, "POUT", EmotionType.ANGRY, 0f, 0f)
        assertTrue("MTH_U 应被 POUT 预设激活", out[keyIndex("MTH_U")] > 0.7f)
        rig.fillWeights(out, "SURPRISED", EmotionType.SURPRISED, 0f, 0f)
        assertTrue("MTH_O 应被 SURPRISED 预设适度激活", out[keyIndex("MTH_O")] in 0.2f..0.6f)
        rig.fillWeights(out, "WINK", EmotionType.JOY, 0f, 0f)
        assertEquals("EYE_Close_R 应被单眼眨眼预设驱动", 1f, out[keyIndex("EYE_Close_R")], 1e-4f)
    }
}
