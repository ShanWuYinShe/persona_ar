package com.persona.ar.character.loader

/**
 * 当前 `assets/models/hoshino/figure.glb` 与调色板体系之间的命名契约。
 *
 * 建模侧的材质/贴图命名不归 App 管，但换模型时这里必须同步：名字对不上不会崩，
 * 只会「静默不换色」——所以由 [FigureAssetPaletteTest] 用真实资产逐名断言。
 */
internal object FigureStyledAssetNames {

    // ---- 内嵌贴图（重着色对象）----
    const val EYE = "hd_src_eye_512"
    const val HAIR_BACK = "hd_src_hair_back_2k"
    const val HAIR_FRONT = "hd_src_hair_front_2k"
    const val HAIR_TOP = "hd_src_hair_top_1k"
    const val HAIR_INNER = "hd_tex_hair_inner"
    const val SHIRT = "hd_src_shirt_front_1k"
    const val COLLAR = "hd_tex_collar_2k"
    const val SKIRT = "hd_tex_skirt_1k"
    const val LEGS = "hd_tex_legs_1k"
    const val RIBBON = "hd_src_ribbon_1k"

    /** 远端替身按 256px 覆盖的关键贴图（视距 1~2m，只需辨识度最高的几张） */
    val REMOTE_LOOK_IMAGES = listOf(EYE, HAIR_FRONT, SHIRT, SKIRT, LEGS)

    // ---- 材质（无贴图，只改 baseColorFactor）----
    const val BROW = "Mat_Brow"
    const val EYELASH = "Mat_Eyelash"
    const val SHOES = "Mat_Shoes"
    const val SHORTS = "Mat_Shorts"
    const val BUCKLE = "Mat_Buckle"

    val REMOTE_LOOK_MATERIALS = listOf(BROW, EYELASH, SHOES, SHORTS, BUCKLE)

    /** 所有会被重着色的贴图名 */
    val STYLED_IMAGES = listOf(
        EYE, HAIR_BACK, HAIR_FRONT, HAIR_TOP, HAIR_INNER,
        SHIRT, COLLAR, SKIRT, LEGS, RIBBON
    )

    /** 所有只改 baseColorFactor 的材质名 */
    val FACTOR_MATERIALS = REMOTE_LOOK_MATERIALS
}
