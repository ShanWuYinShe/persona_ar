package com.persona.ar.character.loader

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.util.Log
import com.persona.ar.data.model.PersonaModelManifest
import java.io.ByteArrayOutputStream
import java.io.File

/**
 * 基于角色 Manifest 的色板实时生成并磁盘缓存差异化 GLB 3D 资产。
 * - `hoshino` 保持原生资源零改动开销；
 * - `luna` / `airi` / `cyber_k` 等伙伴动态覆写发色、眉睫、眼瞳、服装与鞋履 PBR 材质和内嵌纹理，
 *   并按版本与色板哈希持久化至 `cacheDir`，二次加载零重复解码。
 *
 * 资产命名约定跟随当前 figure.glb（Blender 导出的高精度模型）：贴图 `hd_src_*` / `hd_tex_*`，
 * 材质 `Mat_*`。有贴图的部位一律重着色贴图，无贴图的部位才改 `baseColorFactor`，避免叠乘二次染色。
 */
object PersonaGlbStyler {
    private const val TAG = "PersonaGlbStyler"

    /** 缓存目录版本号：模型资产换代或重着色算法变更时必须递增，否则会命中旧资产生成的旧缓存。 */
    private const val CACHE_DIR_NAME = "persona_styled_glb_v3"

    fun loadStyledGlbBytes(
        context: Context,
        assetPath: String,
        manifest: PersonaModelManifest?
    ): ByteArray {
        if (manifest == null || manifest.id == "hoshino") {
            return context.assets.open(assetPath).use { it.readBytes() }
        }

        val cacheDir = File(context.cacheDir, CACHE_DIR_NAME).apply { mkdirs() }
        val paletteKey = listOf(
            manifest.id,
            manifest.version,
            manifest.hairColorHex,
            manifest.eyeColorHex,
            manifest.skirtColorHex,
            manifest.previewColorHex
        ).joinToString("_").replace(Regex("[^a-zA-Z0-9_-]"), "")
        val cacheFile = File(cacheDir, "$paletteKey.glb")

        if (cacheFile.exists() && cacheFile.length() > 100_000L) {
            runCatching { return cacheFile.readBytes() }
                .onFailure { Log.w(TAG, "读取缓存 GLB 失败，将重新生成: ${cacheFile.name}", it) }
        }

        val baseBytes = context.assets.open(assetPath).use { it.readBytes() }
        val styledBytes = buildStyledGlbBytes(baseBytes, manifest)
        if (styledBytes != null) {
            runCatching {
                val tmp = File(cacheDir, "$paletteKey.tmp")
                tmp.writeBytes(styledBytes)
                if (cacheFile.exists()) cacheFile.delete()
                tmp.renameTo(cacheFile)
            }.onFailure {
                Log.w(TAG, "写入风格化 GLB 缓存失败: ${cacheFile.name}", it)
            }
            return styledBytes
        }
        return baseBytes
    }

    private fun buildStyledGlbBytes(baseBytes: ByteArray, manifest: PersonaModelManifest): ByteArray? {
        val chunks = PersonaPaletteMath.parseGlb(baseBytes) ?: return null
        val sourceImages = PersonaPaletteMath.extractImageBytesByName(chunks)

        val hairHex = manifest.hairColorHex.ifBlank { "#E0E2EB" }
        val eyeHex = manifest.eyeColorHex.ifBlank { "#FF2E63" }
        val outfitHex = manifest.skirtColorHex.ifBlank { "#1E1A29" }
        val accentHex = manifest.previewColorHex.ifBlank { eyeHex }

        // 无贴图的部位直接改 baseColorFactor（眉、睫、鞋、安全裤、金属扣）
        val matOverrides = mapOf(
            "Mat_Brow" to PersonaPaletteMath.toLinearBaseColorFactor(
                PersonaPaletteMath.scaleHex(hairHex, 0.65f),
                1.0f
            ),
            "Mat_Eyelash" to PersonaPaletteMath.toLinearBaseColorFactor(
                PersonaPaletteMath.scaleHex(hairHex, 0.40f),
                1.0f
            ),
            "Mat_Shoes" to PersonaPaletteMath.toLinearBaseColorFactor(
                PersonaPaletteMath.scaleHex(outfitHex, 0.85f),
                1.0f
            ),
            "Mat_Shorts" to PersonaPaletteMath.toLinearBaseColorFactor(
                PersonaPaletteMath.scaleHex(outfitHex, 0.75f),
                1.0f
            ),
            "Mat_Buckle" to PersonaPaletteMath.toLinearBaseColorFactor(accentHex, 1.0f)
        )

        val imgOverrides = LinkedHashMap<String, ByteArray>()

        // 眼睛：只换虹膜色相，保留中性高光
        recolorPngAsset(
            sourceImages["hd_src_eye_512"],
            primaryHex = eyeHex,
            accentHex = null,
            preserveNeutralHighlights = true,
            neutralSaturationMax = 0.16f,
            neutralLuminanceMin = 0.84f,
            minPrimaryBoost = 0.16f
        )?.let { imgOverrides["hd_src_eye_512"] = it }

        // 头发：后发 / 前发 / 顶发三张主贴图统一换色
        for (name in listOf("hd_src_hair_back_2k", "hd_src_hair_front_2k", "hd_src_hair_top_1k")) {
            recolorPngAsset(
                sourceImages[name],
                primaryHex = hairHex,
                accentHex = null,
                preserveNeutralHighlights = false,
                minPrimaryBoost = 0.20f
            )?.let { imgOverrides[name] = it }
        }

        // 发丝内层阴影：同色相的更深一档，避免换色后内层仍是原发色
        recolorPngAsset(
            sourceImages["hd_tex_hair_inner"],
            primaryHex = PersonaPaletteMath.scaleHex(hairHex, 0.72f),
            accentHex = null,
            preserveNeutralHighlights = false,
            minPrimaryBoost = 0.20f
        )?.let { imgOverrides["hd_tex_hair_inner"] = it }

        // 服装：衬衫 / 水手领 / 百褶裙（保留白衬衫的白色褶皱与中性亮部，条纹滚边走强调色）
        for (name in listOf("hd_src_shirt_front_1k", "hd_tex_collar_2k", "hd_tex_skirt_1k")) {
            recolorPngAsset(
                sourceImages[name],
                primaryHex = outfitHex,
                accentHex = accentHex,
                preserveNeutralHighlights = true,
                neutralSaturationMax = 0.15f,
                neutralLuminanceMin = 0.78f,
                minPrimaryBoost = 0.24f
            )?.let { imgOverrides[name] = it }
        }

        // 袜套只重着色冷色调区域，完整保留大腿肤色
        recolorPngAsset(
            sourceImages["hd_tex_legs_1k"],
            primaryHex = outfitHex,
            accentHex = accentHex,
            preserveNeutralHighlights = true,
            neutralSaturationMax = 0.15f,
            neutralLuminanceMin = 0.78f,
            minPrimaryBoost = 0.24f,
            coolTonesOnly = true
        )?.let { imgOverrides["hd_tex_legs_1k"] = it }

        // 领结：强调色
        recolorPngAsset(
            sourceImages["hd_src_ribbon_1k"],
            primaryHex = accentHex,
            accentHex = null,
            preserveNeutralHighlights = true,
            neutralSaturationMax = 0.16f,
            neutralLuminanceMin = 0.82f,
            minPrimaryBoost = 0.22f
        )?.let { imgOverrides["hd_src_ribbon_1k"] = it }

        return PersonaPaletteMath.patchGlb(baseBytes, matOverrides, imgOverrides)
    }

    private fun recolorPngAsset(
        pngBytes: ByteArray?,
        primaryHex: String,
        accentHex: String?,
        preserveNeutralHighlights: Boolean,
        neutralSaturationMax: Float = 0.14f,
        neutralLuminanceMin: Float = 0.78f,
        minPrimaryBoost: Float = 0.22f,
        coolTonesOnly: Boolean = false
    ): ByteArray? {
        if (pngBytes == null || pngBytes.isEmpty()) return null
        val decoded = BitmapFactory.decodeByteArray(pngBytes, 0, pngBytes.size) ?: return null
        val mutable = if (decoded.isMutable && decoded.config == Bitmap.Config.ARGB_8888) {
            decoded
        } else {
            decoded.copy(Bitmap.Config.ARGB_8888, true).also { decoded.recycle() }
        }
        val width = mutable.width
        val height = mutable.height
        val pixels = IntArray(width * height)
        mutable.getPixels(pixels, 0, width, 0, 0, width, height)
        PersonaPaletteMath.recolorArgbPixels(
            pixels = pixels,
            primaryHex = primaryHex,
            accentHex = accentHex,
            preserveNeutralHighlights = preserveNeutralHighlights,
            neutralSaturationMax = neutralSaturationMax,
            neutralLuminanceMin = neutralLuminanceMin,
            minPrimaryBoost = minPrimaryBoost,
            coolTonesOnly = coolTonesOnly
        )
        mutable.setPixels(pixels, 0, width, 0, 0, width, height)
        val out = ByteArrayOutputStream(pngBytes.size)
        mutable.compress(Bitmap.CompressFormat.PNG, 100, out)
        mutable.recycle()
        return out.toByteArray()
    }
}
