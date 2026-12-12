package com.persona.ar.data.model

import com.google.gson.Gson

/**
 * 远端角色目录：允许不发版 App 也能新增角色（模型文件仍按需下载）。
 */
data class PersonaCatalog(val version: Int, val models: List<PersonaModelManifest>)

private data class CatalogDto(val version: Int = 1, val models: List<ModelDto> = emptyList())

private data class ModelDto(
    val id: String = "",
    val name: String = "",
    val author: String = "Official",
    val version: String = "1.0.0",
    val description: String = "",
    val previewColorHex: String = "#FF7B61FF",
    val hairColorHex: String = "#6B4E71",
    val eyeColorHex: String = "#5D54A8",
    val skirtColorHex: String = "#3B4A6B",
    val defaultVoice: String = "zh-CN-XiaoyiNeural",
    val gender: String = "female",
    val greetingText: String = "你好呀！",
    val tags: List<String> = emptyList(),
    val modelAsset: String = "",
    val remoteUrl: String? = null,
    val remoteSha256: String? = null,
    val remoteBytes: Long = 0L,
    val downloadsCount: Int = 0,
    val rating: Float = 4.5f
)

object PersonaCatalogParser {

    private val gson = Gson()

    fun parse(json: String): PersonaCatalog? = runCatching {
        val dto = gson.fromJson(json, CatalogDto::class.java) ?: return@runCatching null
        val models = dto.models
            .filter { it.id.isNotBlank() }
            .map { item ->
                PersonaModelManifest(
                    id = item.id,
                    name = item.name.ifBlank { item.id },
                    author = item.author,
                    version = item.version,
                    modelType = PersonaModelType.GLTF_3D,
                    modelAsset = item.modelAsset.ifBlank { "models/${item.id}/figure.glb" },
                    description = item.description,
                    previewColorHex = item.previewColorHex,
                    hairColorHex = item.hairColorHex,
                    eyeColorHex = item.eyeColorHex,
                    skirtColorHex = item.skirtColorHex,
                    defaultVoice = item.defaultVoice,
                    gender = item.gender,
                    greetingText = item.greetingText,
                    tags = item.tags,
                    isInstalled = false,
                    downloadsCount = item.downloadsCount,
                    rating = item.rating,
                    remoteUrl = item.remoteUrl?.takeIf { it.isNotBlank() },
                    remoteSha256 = item.remoteSha256?.takeIf { it.isNotBlank() },
                    remoteBytes = item.remoteBytes
                )
            }
        if (models.isEmpty()) return@runCatching null
        PersonaCatalog(dto.version, models)
    }.getOrNull()
}

object PersonaCatalogMerger {

    /**
     * 合并本地清单与远端目录：本地优先（同 id 不覆盖），远端只补充本地没有、且可下载的角色。
     */
    fun merge(
        local: List<PersonaModelManifest>,
        remote: List<PersonaModelManifest>
    ): List<PersonaModelManifest> {
        val localIds = local.map { it.id }.toSet()
        val extra = remote.filter { it.id !in localIds && it.remoteUrl != null }
        return local + extra
    }
}
