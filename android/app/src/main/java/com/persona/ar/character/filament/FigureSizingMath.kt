package com.persona.ar.character.filament

/**
 * 手办观感尺寸补偿：模型锚在桌面后，人站远或切换角色时距离会变大（实测 0.44m → 2.24m），
 * 固定 22cm 的手办在 2 米外只剩几十像素。这里按超出基准距离的比例放大渲染尺寸，
 * 让伙伴在远处的可读性与近处一致；近距离（≤ 基准）不缩小，避免贴脸时反而变小。
 */
object FigureSizingMath {

    /** 基准观看距离：手办按真实 22cm 呈现时最舒服的距离。 */
    const val REFERENCE_DISTANCE_METERS = 0.65f

    /**
     * 补偿上限：通用跟踪器在切换角色/重新锚定时可能把距离重估到 3–5m，
     * 22cm 手办在那个距离只剩几十像素。上限取 8（≈5.2m 内都有可读尺寸），
     * 再远则不再放大，避免变成巨大立牌挡住实景。
     */
    const val MAX_BOOST = 8.0f

    fun distanceBoost(distanceMeters: Float): Float =
        (distanceMeters / REFERENCE_DISTANCE_METERS).coerceIn(1f, MAX_BOOST)
}
