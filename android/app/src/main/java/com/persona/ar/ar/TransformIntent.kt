package com.persona.ar.ar

import kotlin.math.abs

/** 双指手势意图：一次手势从按下到抬起只锁定一种，避免旋转时误缩放、缩放时误旋转。 */
enum class TransformIntent { NONE, SCALE, ROTATE }

/** 意图判定阈值：累积缩放 10% 或累积旋转 4.5°（45° 的 0.10）。 */
internal const val TRANSFORM_INTENT_THRESHOLD = 0.10f

/** 旋转角归一化：45° 视为与「缩放 1 倍」同等的意图强度。 */
internal const val ROTATION_NORMALIZATION_DEGREES = 45f

/**
 * 根据手势开始以来的累积缩放倍率与累积旋转角判断用户意图。
 *
 * 纯旋转手势往往伴随 1%~3% 的手指间距变化，纯缩放手势也会带来一两度旋转；
 * 因此先看两侧强度是否越过阈值，再取相对强度更大的一侧，未越阈值时返回 NONE 继续观察。
 */
internal fun resolveTransformIntent(
    accumulatedZoom: Float,
    accumulatedRotationDegrees: Float
): TransformIntent {
    if (!accumulatedZoom.isFinite() || !accumulatedRotationDegrees.isFinite()) return TransformIntent.NONE
    val scaleStrength = abs(accumulatedZoom - 1f)
    val rotateStrength = abs(accumulatedRotationDegrees) / ROTATION_NORMALIZATION_DEGREES
    if (scaleStrength < TRANSFORM_INTENT_THRESHOLD && rotateStrength < TRANSFORM_INTENT_THRESHOLD) {
        return TransformIntent.NONE
    }
    return if (scaleStrength >= rotateStrength) TransformIntent.SCALE else TransformIntent.ROTATE
}