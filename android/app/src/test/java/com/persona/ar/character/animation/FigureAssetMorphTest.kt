package com.persona.ar.character.animation

import com.google.gson.JsonObject
import com.persona.ar.character.loader.PersonaPaletteMath
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.File

/**
 * 表情/口型依赖的 morph 名与真实 GLB 的契约回归。
 *
 * `FaceRig` 对缺失的 morph 是静默跳过（权重少一层但画面不报错），换模型后很容易「表情变淡了」却无人察觉。
 * 这里直接读资产的 `Face` 网格 `extras.targetNames`，把预设与口型依赖的名称逐个断言。
 */
class FigureAssetMorphTest {

    private fun assetFile(): File {
        val candidates = listOf(
            File("src/main/assets/models/hoshino/figure.glb"),
            File("android/app/src/main/assets/models/hoshino/figure.glb"),
            File("../app/src/main/assets/models/hoshino/figure.glb")
        )
        return candidates.firstOrNull { it.isFile }
            ?: error("找不到 figure.glb，候选路径：" + candidates.joinToString { it.absolutePath })
    }

    private fun root(): JsonObject {
        val chunks = PersonaPaletteMath.parseGlb(assetFile().readBytes())
        assertNotNull("figure.glb 必须能被 PersonaPaletteMath 解析", chunks)
        return requireNotNull(chunks).root
    }

    /** 取 `Face` 节点的网格对象 */
    private fun faceMesh(root: JsonObject): JsonObject {
        val nodes = root.getAsJsonArray("nodes") ?: error("GLB 缺少 nodes")
        val meshes = root.getAsJsonArray("meshes") ?: error("GLB 缺少 meshes")
        for (i in 0 until nodes.size()) {
            val node = nodes[i].asJsonObject
            if (node.get("name")?.asString == "Face" && node.has("mesh")) {
                return meshes[node.get("mesh").asInt].asJsonObject
            }
        }
        error("找不到名为 Face 的网格节点（触摸部位拾取与表情绑定依赖该命名）")
    }

    private fun morphNames(mesh: JsonObject): List<String> {
        val extras = mesh.getAsJsonObject("extras")
        val array = extras?.getAsJsonArray("targetNames")
        assertNotNull("Face 网格缺少 extras.targetNames，gltfio 无法提供表情名，FaceRig 将无从绑定", array)
        return (0 until array!!.size()).map { array[it].asString }
    }

    @Test
    fun `face mesh exposes morph target names`() {
        val names = morphNames(faceMesh(root()))
        assertTrue("Face 网格没有 morph target", names.isNotEmpty())
        assertTrue(
            "morph 名应遵循 VRM Fcl_ 命名（FaceRig 用 substringAfterLast(\"Fcl_\") 取键）",
            names.all { it.contains("Fcl_") }
        )
    }

    @Test
    fun `every preset and lip sync morph exists in asset`() {
        val plain = morphNames(faceMesh(root()))
            .map { it.substringAfterLast("Fcl_") }
            .toSet()
        val missing = FaceRig.REQUIRED_MORPH_KEYS.filterNot { it in plain }.sorted()
        assertTrue(
            "表情预设/口型依赖的 morph 在资产中缺失：$missing（资产现有：${plain.sorted()}）",
            missing.isEmpty()
        )
    }

    @Test
    fun `every face primitive exposes the same target count`() {
        val mesh = faceMesh(root())
        val names = morphNames(mesh)
        val primitives = mesh.getAsJsonArray("primitives") ?: error("Face 网格缺少 primitives")
        assertTrue("Face 网格应拆成多个材质图元", primitives.size() >= 2)
        for (i in 0 until primitives.size()) {
            val targets = primitives[i].asJsonObject.getAsJsonArray("targets")
            val count = targets?.size() ?: 0
            assertTrue(
                "Face 图元 $i 的 morph 数 $count 与 targetNames(${names.size}) 不一致；" +
                    "gltfio 的 morph 权重数组按 targetNames 长度分配，数量不一致会导致表情错位",
                count == names.size
            )
        }
    }

    @Test
    fun `morph names stay unique after stripping vrm prefix`() {
        val plain = morphNames(faceMesh(root())).map { it.substringAfterLast("Fcl_") }
        val duplicated = plain.groupingBy { it }.eachCount().filterValues { it > 1 }.keys
        assertTrue("去掉 Fcl_ 前缀后存在重名 morph，FaceRig 索引会被覆盖：$duplicated", duplicated.isEmpty())
    }
}
