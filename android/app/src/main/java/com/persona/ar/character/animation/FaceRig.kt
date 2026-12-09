package com.persona.ar.character.animation

import com.persona.ar.data.model.EmotionType
import kotlin.math.exp
import kotlin.math.min

/**
 * VRM 表情（morph target）驱动器。
 *
 * 动作/表情预设集中定义在 [PRESET_DEFS]（morph 名 → 权重），由 `FigureAssetMorphTest` 用真实 GLB
 * 断言这些名称全部存在于 `Face` 网格的 `extras.targetNames`。
 * 缺失的 morph 只会被 `?: continue` 静默跳过（表情少一层但不会崩），所以必须靠资产契约测试守住。
 */
class FaceRig(morphTargetNames: Array<String>) {

    internal companion object {
        val MOUTH_KEYS = listOf(
            "MTH_A", "MTH_I", "MTH_U", "MTH_E", "MTH_O",
            "MTH_Neutral", "MTH_Joy", "MTH_Fun", "MTH_Angry", "MTH_Sorrow", "MTH_Surprised",
            "MTH_Up", "MTH_Down"
        )

        const val EXPR_SMOOTH_RATE = 11.5f

        /** 表情预设 → (morph 名 → 权重)；名称必须与当前资产的 `extras.targetNames` 一致。 */
        internal val PRESET_DEFS: Map<String, Map<String, Float>> = linkedMapOf(
            "JOY" to mapOf(
                "BRW_Joy" to 0.75f, "EYE_Joy" to 0.90f, "MTH_Joy" to 0.72f, "HA_Fung1" to 0.60f
            ),
            "SMILE" to mapOf(
                "BRW_Joy" to 0.42f, "EYE_Joy" to 0.35f, "MTH_Up" to 0.55f, "MTH_Fun" to 0.38f
            ),
            // 单眼眨眼：只依赖当前资产确实提供的 EYE_Close_R（旧模型的 EYE_Joy_L 已不存在）
            "WINK" to mapOf(
                "EYE_Close_R" to 1.0f, "BRW_Fun" to 0.60f, "MTH_Fun" to 0.65f, "HA_Fung1" to 0.75f
            ),
            "BLUSH_FACE" to mapOf(
                "BRW_Sorrow" to 0.72f, "EYE_Joy" to 0.55f, "EYE_Close" to 0.22f,
                "MTH_Fun" to 0.42f, "MTH_Up" to 0.24f
            ),
            "CRY" to mapOf(
                "BRW_Sorrow" to 0.90f, "EYE_Sorrow" to 0.82f, "MTH_Sorrow" to 0.68f, "MTH_Down" to 0.32f
            ),
            "CURIOUS" to mapOf(
                "BRW_Surprised" to 0.65f, "EYE_Surprised" to 0.36f, "MTH_O" to 0.22f
            ),
            "POUT" to mapOf(
                "BRW_Angry" to 0.90f, "EYE_Angry" to 0.68f, "MTH_U" to 0.78f, "MTH_Up" to 0.32f
            ),
            "SURPRISED" to mapOf(
                "BRW_Surprised" to 0.85f, "EYE_Surprised" to 0.82f, "MTH_O" to 0.48f
            ),
            "SLEEPY" to mapOf(
                "BRW_Sorrow" to 0.45f, "EYE_Close" to 0.72f, "MTH_Neutral" to 0.35f, "MTH_Down" to 0.18f
            ),
            "SMUG" to mapOf(
                "BRW_Fun" to 0.85f, "EYE_Joy" to 0.28f, "EYE_Angry" to 0.25f,
                "MTH_Fun" to 0.78f, "MTH_Up" to 0.28f, "HA_Fung1" to 0.95f
            ),
            // 中性：旧模型的 EYE_Natural 当前资产没有，只保留嘴部中性形变
            "NEUTRAL" to mapOf("MTH_Neutral" to 0.40f)
        )

        /** 情绪枚举名 → 复用的预设名 */
        internal val PRESET_ALIASES: Map<String, String> = mapOf(
            "ANGRY" to "POUT",
            "SAD" to "CRY",
            "SHY" to "BLUSH_FACE",
            "CONFIDENT" to "SMUG",
            "THINKING" to "CURIOUS"
        )

        /** 表情与口型/眨眼真正依赖的全部 morph 名（资产契约测试的断言集）。 */
        internal val REQUIRED_MORPH_KEYS: Set<String> =
            PRESET_DEFS.values.flatMap { it.keys }.toSet() + MOUTH_KEYS.toSet()
    }

    val morphCount: Int = morphTargetNames.size
    private val index = HashMap<String, Int>(morphCount * 2)
    private val mouthIndices = IntArray(MOUTH_KEYS.size) { -1 }
    private val presets = HashMap<String, FloatArray>()
    private val smoothedBaseWeights = FloatArray(morphCount)
    private var hasSmoothedInit = false
    private var mthA = -1
    private var eyeClose = -1
    private var eyeExtraOn = -1

    init {
        for ((i, name) in morphTargetNames.withIndex()) {
            val key = name.substringAfterLast("Fcl_", name)
            index.putIfAbsent(key, i)
            index.putIfAbsent(name, i)
        }
        for ((k, key) in MOUTH_KEYS.withIndex()) mouthIndices[k] = index[key] ?: -1
        mthA = index["MTH_A"] ?: -1
        eyeClose = index["EYE_Close"] ?: -1
        eyeExtraOn = index["EyeExtra_On"] ?: index["EyeExtra.M_F00_000_00_EyeExtra_On"] ?: -1
        buildPresets()
    }

    private fun buildPresets() {
        for ((name, weights) in PRESET_DEFS) {
            presets[name] = buildPreset(weights)
        }
        for ((alias, target) in PRESET_ALIASES) {
            presets[alias] = presets.getValue(target)
        }
    }

    private fun buildPreset(weights: Map<String, Float>): FloatArray {
        val arr = FloatArray(morphCount)
        for ((key, value) in weights) {
            val idx = index[key] ?: continue
            arr[idx] = value.coerceIn(0f, 1f)
        }
        return arr
    }

    /** 直接填充表情权重（无跨帧延迟，适用于单元测试或初始化帧） */
    fun fillWeights(
        out: FloatArray,
        expression: String,
        emotion: EmotionType,
        eyesClosed: Float,
        mouthOpen: Float
    ) {
        fillWeightsSmooth(out, expression, emotion, eyesClosed, mouthOpen, dtSeconds = 10f)
    }

    /**
     * 平滑填充一帧 morph 权重：基础表情按时间指数顺滑过渡，眨眼与口型即时同步响应。
     */
    fun fillWeightsSmooth(
        out: FloatArray,
        expression: String,
        emotion: EmotionType,
        eyesClosed: Float,
        mouthOpen: Float,
        dtSeconds: Float
    ) {
        val preset = presets[expression] ?: presets[emotion.name] ?: presets.getValue("SMILE")
        val count = min(preset.size, out.size)
        if (!hasSmoothedInit || dtSeconds >= 1.0f) {
            java.util.Arrays.fill(smoothedBaseWeights, 0f)
            System.arraycopy(preset, 0, smoothedBaseWeights, 0, min(preset.size, smoothedBaseWeights.size))
            hasSmoothedInit = true
        } else {
            val k = (1f - exp(-EXPR_SMOOTH_RATE * dtSeconds.coerceIn(0f, 0.2f))).coerceIn(0f, 1f)
            for (i in 0 until min(preset.size, smoothedBaseWeights.size)) {
                smoothedBaseWeights[i] += (preset[i] - smoothedBaseWeights[i]) * k
            }
        }

        java.util.Arrays.fill(out, 0f)
        System.arraycopy(smoothedBaseWeights, 0, out, 0, count)

        val mouth = mouthOpen.coerceIn(0f, 1f)
        if (mouth > 0.01f) {
            for (mi in mouthIndices) {
                if (mi in 0 until out.size) out[mi] *= (1f - mouth * 0.72f)
            }
        }
        if (mthA in 0 until out.size) out[mthA] = maxOf(out[mthA], mouth * 0.92f)

        val close = eyesClosed.coerceIn(0f, 1f)
        if (eyeClose in 0 until out.size) out[eyeClose] = maxOf(out[eyeClose], close)
        if (eyeExtraOn in 0 until out.size) out[eyeExtraOn] = 0f
        for (i in out.indices) out[i] = out[i].coerceIn(0f, 1f)
    }
}
