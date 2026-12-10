package com.persona.ar.character.animation

/**
 * 出场动效曲线：召唤成功或切换人格后，模型在 [DURATION_NANOS] 内从 [START_SCALE] 缓动放大到 1.0，
 * 避免「凭空弹出」，让落地更有分量。纯函数，便于 JVM 单测与多处复用。
 */
object FigureAppear {

    const val DURATION_NANOS = 320_000_000L
    const val START_SCALE = 0.88f

    /** 传入自出场开始经过的纳秒数，返回当前缩放系数（[START_SCALE] → 1.0，easeOutCubic）。 */
    fun scaleAt(elapsedNanos: Long): Float {
        if (elapsedNanos >= DURATION_NANOS) return 1f
        val p = (elapsedNanos.coerceAtLeast(0L).toFloat() / DURATION_NANOS.toFloat()).coerceIn(0f, 1f)
        val inv = 1f - p
        val eased = 1f - inv * inv * inv
        return START_SCALE + (1f - START_SCALE) * eased
    }
}
