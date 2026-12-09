package com.persona.ar.character.loader

import com.persona.ar.character.animation.GltfRigParser
import com.persona.ar.character.animation.HumanoidBone
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

/**
 * 调色板体系与入库 GLB 的命名契约回归。
 *
 * 换模型时材质/贴图改名不会崩，只会「静默不换色」：luna / airi / cyber_k 全部变成星野本色。
 * 这里用真实资产逐名核对，把这种失效挡在 CI。
 */
class FigureAssetPaletteTest {

    private fun assetFile(): File {
        val candidates = listOf(
            File("src/main/assets/models/hoshino/figure.glb"),
            File("android/app/src/main/assets/models/hoshino/figure.glb"),
            File("../app/src/main/assets/models/hoshino/figure.glb")
        )
        return candidates.firstOrNull { it.isFile }
            ?: error("找不到 figure.glb，候选路径：" + candidates.joinToString { it.absolutePath })
    }

    private fun chunks(): PersonaPaletteMath.GlbChunks {
        val chunks = PersonaPaletteMath.parseGlb(assetFile().readBytes())
        assertNotNull("figure.glb 必须能被 PersonaPaletteMath 解析", chunks)
        return requireNotNull(chunks)
    }

    private fun materialNames(chunks: PersonaPaletteMath.GlbChunks): Map<String, Boolean> {
        val materials = chunks.root.getAsJsonArray("materials") ?: return emptyMap()
        val result = LinkedHashMap<String, Boolean>()
        for (i in 0 until materials.size()) {
            val material = materials[i].asJsonObject
            val name = material.get("name")?.asString ?: continue
            val pbr = material.getAsJsonObject("pbrMetallicRoughness")
            val hasBaseTexture = pbr?.get("baseColorTexture") != null
            result[name] = hasBaseTexture
        }
        return result
    }

    private fun imageNames(chunks: PersonaPaletteMath.GlbChunks): Set<String> {
        val images = chunks.root.getAsJsonArray("images") ?: return emptySet()
        val names = LinkedHashSet<String>()
        for (i in 0 until images.size()) {
            images[i].asJsonObject.get("name")?.asString?.let { names.add(it) }
        }
        return names
    }

    /** 材质 → baseColorTexture 的图像名 */
    private fun textureImagesByMaterial(chunks: PersonaPaletteMath.GlbChunks): Map<String, String> {
        val root = chunks.root
        val materials = root.getAsJsonArray("materials") ?: return emptyMap()
        val textures = root.getAsJsonArray("textures") ?: return emptyMap()
        val images = root.getAsJsonArray("images") ?: return emptyMap()
        val result = LinkedHashMap<String, String>()
        for (i in 0 until materials.size()) {
            val material = materials[i].asJsonObject
            val name = material.get("name")?.asString ?: continue
            val pbr = material.getAsJsonObject("pbrMetallicRoughness") ?: continue
            val texIndex = pbr.getAsJsonObject("baseColorTexture")?.get("index")?.asInt ?: continue
            val source = textures[texIndex].asJsonObject.get("source")?.asInt ?: continue
            images[source].asJsonObject.get("name")?.asString?.let { result[name] = it }
        }
        return result
    }

    @Test
    fun `every styled image name exists in figure asset`() {
        val images = imageNames(chunks())
        val missing = FigureStyledAssetNames.STYLED_IMAGES.filterNot { it in images }
        assertTrue("样式器引用了资产里不存在的贴图：$missing（资产现有：${images.sorted()}）", missing.isEmpty())
    }

    @Test
    fun `factor materials exist and carry no base color texture`() {
        val materials = materialNames(chunks())
        for (name in FigureStyledAssetNames.FACTOR_MATERIALS) {
            assertTrue("样式器引用了资产里不存在的材质：$name", name in materials)
            assertEquals("$name 走 baseColorFactor 覆盖，不能自带 baseColorTexture（否则会叠乘二次染色）", false, materials[name])
        }
    }

    @Test
    fun `every styled image is actually used by a material`() {
        val chunks = chunks()
        val used = textureImagesByMaterial(chunks).values.toSet()
        val unused = FigureStyledAssetNames.STYLED_IMAGES.filterNot { it in used }
        assertTrue("这些贴图没有被任何材质用作 baseColorTexture，重着色不会生效：$unused", unused.isEmpty())
    }

    @Test
    fun `remote look subset comes from the same contract`() {
        val chunks = chunks()
        val images = imageNames(chunks)
        val materials = materialNames(chunks)
        val missingImages = FigureStyledAssetNames.REMOTE_LOOK_IMAGES.filterNot { it in images }
        val missingMaterials = FigureStyledAssetNames.REMOTE_LOOK_MATERIALS.filterNot { it in materials }
        assertTrue("远端替身覆盖贴图缺失：$missingImages", missingImages.isEmpty())
        assertTrue("远端替身因子材质缺失：$missingMaterials", missingMaterials.isEmpty())
        assertTrue("远端贴图应取自样式器贴图集合", FigureStyledAssetNames.REMOTE_LOOK_IMAGES.all { it in FigureStyledAssetNames.STYLED_IMAGES })
    }

    @Test
    fun `styled glb rebuild keeps real asset parseable and rigged`() {
        val bytes = assetFile().readBytes()
        val chunks = chunks()
        val images = PersonaPaletteMath.extractImageBytesByName(chunks)
        val hair = images[FigureStyledAssetNames.HAIR_FRONT]
        assertNotNull("资产缺少前发贴图，重着色链路失效", hair)

        val patched = PersonaPaletteMath.patchGlb(
            originalGlb = bytes,
            materialBaseColorOverrides = mapOf(
                FigureStyledAssetNames.BROW to floatArrayOf(1f, 0f, 0f, 1f)
            ),
            imageByteOverrides = mapOf(FigureStyledAssetNames.HAIR_FRONT to hair!!)
        )
        assertNotNull("patchGlb 在真实资产上返回 null", patched)

        val reparsed = PersonaPaletteMath.parseGlb(patched!!)
        assertNotNull("重建后的 GLB 无法再次解析", reparsed)
        val rig = GltfRigParser.parse(patched)
        assertNotNull("重建后的 GLB 无法被骨骼解析器读取", rig)
        assertEquals("重建过程不应改变骨骼映射", HumanoidBone.values().size, rig!!.humanoid.size)

        val materials = reparsed!!.root.getAsJsonArray("materials")
        var browFound = false
        for (i in 0 until materials.size()) {
            val material = materials[i].asJsonObject
            if (material.get("name")?.asString != FigureStyledAssetNames.BROW) continue
            browFound = true
            val color = material.getAsJsonObject("pbrMetallicRoughness").getAsJsonArray("baseColorFactor")
            assertEquals(1f, color[0].asFloat, 1e-5f)
            assertEquals(0f, color[1].asFloat, 1e-5f)
        }
        assertTrue("材质覆盖未写入重建后的 GLB", browFound)
    }
}
