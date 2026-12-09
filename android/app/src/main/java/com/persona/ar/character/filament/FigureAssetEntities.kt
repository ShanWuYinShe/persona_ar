package com.persona.ar.character.filament

import com.google.android.filament.gltfio.FilamentAsset

/**
 * glTF 的一个 mesh 可以包含多个 primitive（每个材质一组），gltfio 会为每个 primitive 生成独立 renderable，
 * 而它们的实体名都来自同一个节点名。
 *
 * 骨骼矩阵是逐 renderable 上传的：只绑定同名的第一个实体，会让其余图元停在绑定姿态
 *（新模型单个面部网格就分 8 个材质图元、鞋子分 2 个），因此必须解析出同名节点的全部图元实体。
 */
internal object FigureAssetEntities {

    /** 返回该节点名下的全部 renderable 实体；找不到时回退到精确名查询。 */
    fun resolveAll(asset: FilamentAsset, nodeName: String): List<Int> {
        if (nodeName.isEmpty()) return emptyList()
        val prefixed = runCatching { asset.getEntitiesByPrefix(nodeName) }
            .getOrNull()
            ?.toList()
            ?.filter { it != 0 }
            ?: emptyList()
        if (prefixed.isNotEmpty()) return prefixed
        val single = runCatching { asset.getFirstEntityByName(nodeName) }.getOrDefault(0)
        return if (single != 0) listOf(single) else emptyList()
    }
}
