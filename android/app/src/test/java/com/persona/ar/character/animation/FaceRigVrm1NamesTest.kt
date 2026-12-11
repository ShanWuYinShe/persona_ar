package com.persona.ar.character.animation

import com.persona.ar.data.model.EmotionType
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * VRM 1.0 转换后 mesh 级 extras.targetNames 的 FaceRig 解析回归。
 * 名称逐字摘自本机转换产物（未入库）：Seed-san.glb 的 mesh[2]（43 个，prepare_model.py 按
 * VRMC_vrm.expressions.preset 绑定写成 Face.M_F00_000_00_Fcl_<App键>，双眼 eye_close 经显式同义表
 * 映射为 EYE_Close、blinkLeft/blinkRight 为 EYE_Close_L/R）与 VRM1_Constraint_Twist_Sample.glb 的
 * mesh[1]（57 个，源自带 Face_Blendshape.Fcl_* 分层名由转换原样保留）。
 * 局限同 FaceRigNamesTest：纯 JVM 测不到 gltfio 原生层读 mesh.extras 的行为。
 */
class FaceRigVrm1NamesTest {

    private val seedNames: Array<String> = arrayOf(
        "Face.M_F00_000_00_Fcl_EYE_Close",
        "Face.M_F00_000_00_Fcl_EYE_Close_L",
        "Face.M_F00_000_00_Fcl_EYE_Close_R",
        "Face.M_F00_000_00_Fcl_EXTRA_3",
        "Face.M_F00_000_00_Fcl_EXTRA_4",
        "Face.M_F00_000_00_Fcl_EXTRA_5",
        "Face.M_F00_000_00_Fcl_EXTRA_6",
        "Face.M_F00_000_00_Fcl_EXTRA_7",
        "Face.M_F00_000_00_Fcl_EXTRA_8",
        "Face.M_F00_000_00_Fcl_EXTRA_9",
        "Face.M_F00_000_00_Fcl_EXTRA_10",
        "Face.M_F00_000_00_Fcl_EXTRA_11",
        "Face.M_F00_000_00_Fcl_EXTRA_12",
        "Face.M_F00_000_00_Fcl_EXTRA_13",
        "Face.M_F00_000_00_Fcl_EXTRA_14",
        "Face.M_F00_000_00_Fcl_EXTRA_15",
        "Face.M_F00_000_00_Fcl_EXTRA_16",
        "Face.M_F00_000_00_Fcl_EXTRA_17",
        "Face.M_F00_000_00_Fcl_EXTRA_18",
        "Face.M_F00_000_00_Fcl_EXTRA_19",
        "Face.M_F00_000_00_Fcl_EXTRA_20",
        "Face.M_F00_000_00_Fcl_EXTRA_21",
        "Face.M_F00_000_00_Fcl_EXTRA_22",
        "Face.M_F00_000_00_Fcl_EXTRA_23",
        "Face.M_F00_000_00_Fcl_EXTRA_24",
        "Face.M_F00_000_00_Fcl_MTH_A",
        "Face.M_F00_000_00_Fcl_MTH_I",
        "Face.M_F00_000_00_Fcl_MTH_U",
        "Face.M_F00_000_00_Fcl_MTH_E",
        "Face.M_F00_000_00_Fcl_MTH_O",
        "Face.M_F00_000_00_Fcl_EXTRA_30",
        "Face.M_F00_000_00_Fcl_EXTRA_31",
        "Face.M_F00_000_00_Fcl_EXTRA_32",
        "Face.M_F00_000_00_Fcl_MTH_Joy",
        "Face.M_F00_000_00_Fcl_MTH_Angry",
        "Face.M_F00_000_00_Fcl_MTH_Sorrow",
        "Face.M_F00_000_00_Fcl_MTH_Fun",
        "Face.M_F00_000_00_Fcl_EXTRA_37",
        "Face.M_F00_000_00_Fcl_MTH_Surprised",
        "Face.M_F00_000_00_Fcl_EYE_LookUp",
        "Face.M_F00_000_00_Fcl_EYE_LookDown",
        "Face.M_F00_000_00_Fcl_EYE_LookLeft",
        "Face.M_F00_000_00_Fcl_EYE_LookRight",
    )

    private val constraintNames: Array<String> = arrayOf(
        "Face_Blendshape.Fcl_ALL_Neutral",
        "Face_Blendshape.Fcl_ALL_Angry",
        "Face_Blendshape.Fcl_ALL_Fun",
        "Face_Blendshape.Fcl_ALL_Joy",
        "Face_Blendshape.Fcl_ALL_Sorrow",
        "Face_Blendshape.Fcl_ALL_Surprised",
        "Face_Blendshape.Fcl_BRW_Angry",
        "Face_Blendshape.Fcl_BRW_Fun",
        "Face_Blendshape.Fcl_BRW_Joy",
        "Face_Blendshape.Fcl_BRW_Sorrow",
        "Face_Blendshape.Fcl_BRW_Surprised",
        "Face_Blendshape.Fcl_EYE_Natural",
        "Face_Blendshape.Fcl_EYE_Close",
        "Face_Blendshape.Fcl_EYE_Close_L",
        "Face_Blendshape.Fcl_EYE_Close_R",
        "Face_Blendshape.Fcl_EYE_Angry",
        "Face_Blendshape.Fcl_EYE_Fun",
        "Face_Blendshape.Fcl_EYE_Joy",
        "Face_Blendshape.Fcl_EYE_Joy_L",
        "Face_Blendshape.Fcl_EYE_Joy_R",
        "Face_Blendshape.Fcl_EYE_Sorrow",
        "Face_Blendshape.Fcl_EYE_Surprised",
        "Face_Blendshape.Fcl_EYE_HighlightHide",
        "Face_Blendshape.Fcl_EYE_IrisHide",
        "Face_Blendshape.Fcl_EYE_Spread",
        "Face_Blendshape.Fcl_MTH_Neutral",
        "Face_Blendshape.Fcl_MTH_Close",
        "Face_Blendshape.Fcl_MTH_Angry",
        "Face_Blendshape.Fcl_MTH_Fun",
        "Face_Blendshape.Fcl_MTH_Joy",
        "Face_Blendshape.Fcl_MTH_Sorrow",
        "Face_Blendshape.Fcl_MTH_Surprised",
        "Face_Blendshape.Fcl_MTH_Up",
        "Face_Blendshape.Fcl_MTH_Down",
        "Face_Blendshape.Fcl_MTH_Small",
        "Face_Blendshape.Fcl_MTH_Large",
        "Face_Blendshape.Fcl_MTH_A",
        "Face_Blendshape.Fcl_MTH_I",
        "Face_Blendshape.Fcl_MTH_U",
        "Face_Blendshape.Fcl_MTH_E",
        "Face_Blendshape.Fcl_MTH_O",
        "Face_Blendshape.Fcl_MTH_SkinFung",
        "Face_Blendshape.Fcl_MTH_SkinFung_L",
        "Face_Blendshape.Fcl_MTH_SkinFung_R",
        "Face_Blendshape.Fcl_HA_Fung1",
        "Face_Blendshape.Fcl_HA_Fung1_Low",
        "Face_Blendshape.Fcl_HA_Fung1_Up",
        "Face_Blendshape.Fcl_HA_Fung2",
        "Face_Blendshape.Fcl_HA_Fung2_Low",
        "Face_Blendshape.Fcl_HA_Fung2_Up",
        "Face_Blendshape.Fcl_HA_Fung3",
        "Face_Blendshape.Fcl_HA_Fung3_Low",
        "Face_Blendshape.Fcl_HA_Fung3_Up",
        "Face_Blendshape.Fcl_HA_Hide",
        "Face_Blendshape.Fcl_HA_Short",
        "Face_Blendshape.Fcl_HA_ShortLow",
        "Face_Blendshape.Fcl_HA_ShortUp",
    )

    private fun keyIndex(names: Array<String>, key: String): Int =
        names.indexOfFirst { it.substringAfterLast("Fcl_", it) == key }

    private fun intField(rig: FaceRig, name: String): Int {
        val f = FaceRig::class.java.getDeclaredField(name)
        f.isAccessible = true
        return f.getInt(rig)
    }

    @Test
    fun `seed-san mesh targetNames are 43 clean Fcl names at expected indexes`() {
        assertEquals(43, seedNames.size)
        assertTrue("全部名称非空", seedNames.all { it.isNotBlank() })
        assertTrue("全部含 Fcl_ 分隔", seedNames.all { it.contains("Fcl_") })
        assertEquals(0, keyIndex(seedNames, "EYE_Close"))
        assertEquals(1, keyIndex(seedNames, "EYE_Close_L"))
        assertEquals(2, keyIndex(seedNames, "EYE_Close_R"))
        assertEquals(25, keyIndex(seedNames, "MTH_A"))
        assertEquals(26, keyIndex(seedNames, "MTH_I"))
        assertEquals(27, keyIndex(seedNames, "MTH_U"))
        assertEquals(28, keyIndex(seedNames, "MTH_E"))
        assertEquals(29, keyIndex(seedNames, "MTH_O"))
        assertEquals(33, keyIndex(seedNames, "MTH_Joy"))
        assertEquals(36, keyIndex(seedNames, "MTH_Fun"))
        assertEquals(43, FaceRig(seedNames).morphCount)
    }

    @Test
    fun `seed-san mouth and blink indexes resolve`() {
        val rig = FaceRig(seedNames)
        val f = FaceRig::class.java.getDeclaredField("mouthIndices")
        f.isAccessible = true
        val mouthIndices = f.get(rig) as IntArray
        assertEquals(25, mouthIndices[0]) // MTH_A
        assertEquals(26, mouthIndices[1]) // MTH_I
        assertEquals(27, mouthIndices[2]) // MTH_U
        assertEquals(28, mouthIndices[3]) // MTH_E
        assertEquals(29, mouthIndices[4]) // MTH_O
        assertEquals(25, intField(rig, "mthA"))
        assertEquals(0, intField(rig, "eyeClose"))
    }

    @Test
    fun `seed-san blink and vowel mouth respond through fillWeights`() {
        val rig = FaceRig(seedNames)
        val out = FloatArray(rig.morphCount)
        rig.fillWeights(out, "SMILE", EmotionType.NEUTRAL, eyesClosed = 1f, mouthOpen = 0f)
        assertEquals("EYE_Close 应被眨眼权重驱动到 1", 1f, out[keyIndex(seedNames, "EYE_Close")], 1e-4f)
        rig.fillWeights(out, "SMILE", EmotionType.NEUTRAL, eyesClosed = 0f, mouthOpen = 0.8f)
        assertTrue("MTH_A 应随口型张开", out[keyIndex(seedNames, "MTH_A")] > 0.6f)
    }

    @Test
    fun `seed-san presets activate the morphs they can resolve`() {
        val rig = FaceRig(seedNames)
        val out = FloatArray(rig.morphCount)
        // Seed-san 的源 morph 是单层复合形变（无独立 BRW_/EYE_ 分层），预设只能激活已解析的 MTH_* 层；
        // 未解析键按 FaceRig 既有语义跳过，此处只断言能解析键被预设驱动。
        rig.fillWeights(out, "SMILE", EmotionType.NEUTRAL, 0f, 0f)
        assertEquals("SMILE 预设的 MTH_Fun 应被激活", 0.38f, out[keyIndex(seedNames, "MTH_Fun")], 1e-4f)
        rig.fillWeights(out, "WINK", EmotionType.JOY, 0f, 0f)
        assertEquals("WINK 预设应驱动单眼 EYE_Close_R", 1f, out[keyIndex(seedNames, "EYE_Close_R")], 1e-4f)
        rig.fillWeights(out, "POUT", EmotionType.ANGRY, 0f, 0f)
        assertTrue("POUT 预设应激活 MTH_U", out[keyIndex(seedNames, "MTH_U")] > 0.7f)
    }

    @Test
    fun `constraint sample names preserve layered presets`() {
        assertEquals(57, constraintNames.size)
        assertEquals(36, keyIndex(constraintNames, "MTH_A"))
        assertEquals(12, keyIndex(constraintNames, "EYE_Close"))
        val rig = FaceRig(constraintNames)
        assertEquals(36, intField(rig, "mthA"))
        assertEquals(12, intField(rig, "eyeClose"))
        val out = FloatArray(rig.morphCount)
        rig.fillWeights(out, "JOY", EmotionType.JOY, 0f, 0f)
        assertTrue("BRW_Joy 预设应激活", out[keyIndex(constraintNames, "BRW_Joy")] > 0.7f)
        assertTrue("EYE_Joy 预设应激活", out[keyIndex(constraintNames, "EYE_Joy")] > 0.8f)
        assertTrue("MTH_Joy 预设应激活", out[keyIndex(constraintNames, "MTH_Joy")] > 0.7f)
        assertEquals("不应叠加 ALL_Joy 复合形变", 0f, out[keyIndex(constraintNames, "ALL_Joy")], 1e-4f)
    }
}
