package com.persona.ar.character.loader

import android.content.Context
import com.persona.ar.data.model.PersonaModelManifest
import com.persona.ar.data.model.PersonaCatalogMerger
import com.persona.ar.data.model.PersonaModelType
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.StateFlow
import kotlinx.coroutines.flow.asStateFlow
import kotlinx.coroutines.flow.update
import org.json.JSONObject

/**
 * 运行时模型下载状态（供伙伴/商城界面展示）。
 */
sealed interface ModelDownloadState {
    data object Idle : ModelDownloadState
    data class Downloading(val progress: Float) : ModelDownloadState
    data class Failed(val message: String) : ModelDownloadState
}

class PersonaModelManager(private val context: Context? = null) {

    private val repository: ModelPackRepository? = context?.let { ModelPackRepository(it) }

    private val _downloadStates = MutableStateFlow<Map<String, ModelDownloadState>>(emptyMap())
    val downloadStates: StateFlow<Map<String, ModelDownloadState>> = _downloadStates.asStateFlow()

    // 官方与工坊内置模型清单
    private val builtinModels = listOf(
        PersonaModelManifest(
            id = "hoshino",
            name = "星野 (Hoshino)",
            author = "Persona Studio",
            version = "1.2.0",
            modelType = PersonaModelType.GLTF_3D,
            modelAsset = "models/hoshino/figure.glb",
            description = "投射在现实中的二次元傲娇元气少女，心软口硬，对现实世界充满好奇。",
            previewColorHex = "#FF7B61FF",
            hairColorHex = "#6B4E71",
            eyeColorHex = "#5D54A8",
            skirtColorHex = "#3B4A6B",
            defaultVoice = "zh-CN-XiaoyiNeural",
            greetingText = "哼哼，现实世界的信号终于连上啦！我就站在你的书桌前哦~",
            tags = listOf("元气", "傲娇", "双马尾", "官方看板娘"),
            isInstalled = true,
            downloadsCount = 12890,
            rating = 4.9f
        ),
        PersonaModelManifest(
            id = "luna",
            name = "露娜 (Luna)",
            author = "SilverStar Works",
            version = "1.1.0",
            modelType = PersonaModelType.GLTF_3D,
            modelAsset = "models/hoshino/figure.glb",
            description = "银白长发、赤色眼瞳的高冷毒舌小魔女。嘴上嫌弃，其实很黏人。",
            previewColorHex = "#FF5277",
            hairColorHex = "#E0E2EB", // 银白发色
            eyeColorHex = "#FF2E63", // 赤瞳
            skirtColorHex = "#1E1A29", // 暗夜女仆裙
            defaultVoice = "zh-CN-XiaoxiaoNeural",
            greetingText = "居然把我召唤到了三维现实中…笨蛋使魔，可别指望我会夸你。",
            tags = listOf("白毛", "红瞳", "高冷", "工坊热门"),
            isInstalled = true,
            downloadsCount = 9840,
            rating = 4.8f
        ),
        PersonaModelManifest(
            id = "airi",
            name = "艾莉 (Airi)",
            author = "WarmHeart Lab",
            version = "1.2.0",
            modelType = PersonaModelType.GLTF_3D,
            modelAsset = "models/hoshino/figure.glb",
            description = "温柔体贴的邻家治愈学妹。在你累的时候会微笑着静静陪伴你。",
            previewColorHex = "#00E676",
            hairColorHex = "#8D6E63", // 暖栗发色
            eyeColorHex = "#43A047", // 翠绿眼眸
            skirtColorHex = "#FFF3E0", // 米白针织长裙
            defaultVoice = "zh-TW-HsiaoYuNeural",
            greetingText = "学长，今天也辛苦啦~ 我已经投射在你的身边了，随时跟我聊聊天吧！",
            tags = listOf("治愈", "学妹", "温柔", "陪伴"),
            isInstalled = false, // 商城待下载
            downloadsCount = 15300,
            rating = 5.0f
        ),
        PersonaModelManifest(
            id = "cyber_k",
            name = "K-07 (Cyber K)",
            author = "Neon Future 3D",
            version = "2.0.0",
            modelType = PersonaModelType.GLTF_3D,
            modelAsset = "models/hoshino/figure.glb",
            description = "从未来赛博空间穿越而来的全息机甲少女，具备 3D 空间立体投射网格。",
            previewColorHex = "#00E5FF",
            hairColorHex = "#00E5FF", // 青蓝荧光短发
            eyeColorHex = "#76FF03", // 荧光绿目镜
            skirtColorHex = "#212121", // 战术机甲装束
            defaultVoice = "zh-TW-HsiaoChenNeural",
            greetingText = "全息网络同步完毕。指挥官，现实环境侦测中，已准备就绪。",
            tags = listOf("3D模型", "赛博朋克", "机甲", "ARCore原生"),
            isInstalled = false, // 商城待下载
            downloadsCount = 8400,
            rating = 4.7f
        )
    )

    private val allModels: List<PersonaModelManifest> =
        loadModelsFromAssetsOrBuiltin().map { manifest ->
            // 需要运行时下载的角色：以本地文件是否真实存在为准，忽略清单里的历史标记
            if (manifest.remoteUrl != null) {
                manifest.copy(isInstalled = repository?.isInstalled(manifest.id) == true)
            } else {
                manifest
            }
        }

    private val _installedModels = MutableStateFlow<List<PersonaModelManifest>>(
        allModels.filter { it.isInstalled }
    )
    val installedModels: StateFlow<List<PersonaModelManifest>> = _installedModels.asStateFlow()

    private val _storeModels = MutableStateFlow<List<PersonaModelManifest>>(allModels)
    val storeModels: StateFlow<List<PersonaModelManifest>> = _storeModels.asStateFlow()

    // 默认激活官方看板娘星野 (hoshino)：assets 目录按字母序列出时 airi 会排在首位，不能直接取 first()
    private val _activeModel = MutableStateFlow<PersonaModelManifest>(
        allModels.firstOrNull { it.id == "hoshino" } ?: allModels.first()
    )
    val activeModel: StateFlow<PersonaModelManifest> = _activeModel.asStateFlow()

    private fun loadModelsFromAssetsOrBuiltin(): List<PersonaModelManifest> {
        val loaded = mutableListOf<PersonaModelManifest>()
        if (context != null) {
            try {
                val assetManager = context.assets
                val files = assetManager.list("models") ?: emptyArray()
                for (file in files) {
                    if (file.endsWith(".persona.json")) {
                        val jsonStr = assetManager.open("models/$file").bufferedReader().use { it.readText() }
                        val obj = JSONObject(jsonStr)
                        val tagsArray = obj.optJSONArray("tags")
                        val tags = mutableListOf<String>()
                        if (tagsArray != null) {
                            for (i in 0 until tagsArray.length()) {
                                tags.add(tagsArray.getString(i))
                            }
                        }
                        loaded.add(
                            PersonaModelManifest(
                                id = obj.getString("id"),
                                name = obj.getString("name"),
                                author = obj.optString("author", "Persona Studio"),
                                version = obj.optString("version", "1.0.0"),
                                modelType = PersonaModelType.GLTF_3D,
                                modelAsset = obj.optString("modelAsset").ifBlank { "models/hoshino/figure.glb" },
                                description = obj.optString("description", ""),
                                previewColorHex = obj.optString("previewColorHex", "#FF7B61FF"),
                                hairColorHex = obj.optString("hairColorHex", "#6B4E71"),
                                eyeColorHex = obj.optString("eyeColorHex", "#5D54A8"),
                                skirtColorHex = obj.optString("skirtColorHex", "#3B4A6B"),
                                defaultVoice = obj.optString("defaultVoice", "zh-CN-XiaoyiNeural"),
                                gender = obj.optString("gender", "female"),
                                greetingText = obj.optString("greetingText", "你好呀！我就在你的现实世界中。"),
                                tags = tags,
                                isInstalled = obj.optBoolean("isInstalled", false),
                                downloadsCount = obj.optInt("downloadsCount", 1000),
                                rating = obj.optDouble("rating", 4.8).toFloat(),
                                remoteUrl = obj.optString("remoteUrl").takeIf { it.isNotBlank() },
                                remoteSha256 = obj.optString("remoteSha256").takeIf { it.isNotBlank() },
                                remoteBytes = obj.optLong("remoteBytes", 0L)
                            )
                        )
                    }
                }
            } catch (e: Exception) {
                e.printStackTrace()
            }
        }
        return if (loaded.isNotEmpty()) loaded else builtinModels
    }

    /**
     * 从本地持久化快照恢复已解锁角色列表与当前激活伙伴
     */
    fun restorePersistedState(activeModelId: String, installedModelIds: Collection<String>) {
        val downloaded = allModels.filter { it.remoteUrl != null && repository?.isInstalled(it.id) == true }
            .map { it.id }
            .toSet()
        val installedSet = (installedModelIds + listOf("hoshino", "luna") + downloaded).toSet()
        val updatedStore = allModels.map { manifest ->
            val shouldInstall = if (manifest.remoteUrl != null) {
                manifest.id in downloaded
            } else {
                manifest.id in installedSet
            }
            manifest.copy(isInstalled = shouldInstall)
        }
        _storeModels.value = updatedStore
        _installedModels.value = updatedStore.filter { it.isInstalled }
        val target = _installedModels.value.find { it.id == activeModelId }
            ?: _installedModels.value.find { it.id == "hoshino" }
            ?: _installedModels.value.firstOrNull()
        if (target != null) {
            _activeModel.value = target
        }
    }

    /**
     * 切换当前激活的纸片人模型
     */
    fun switchModel(modelId: String): Boolean {
        val target = _installedModels.value.find { it.id == modelId }
            ?: _storeModels.value.find { it.id == modelId && it.isInstalled }
        return if (target != null) {
            _activeModel.value = target
            true
        } else {
            false
        }
    }

    /**
     * 从商城安装新模型
     */
    fun installModelFromStore(modelId: String): Boolean {
        val currentStore = _storeModels.value
        val target = currentStore.find { it.id == modelId } ?: return false
        val updated = target.copy(isInstalled = true)

        _storeModels.value = currentStore.map {
            if (it.id == modelId) updated else it
        }

        if (_installedModels.value.none { it.id == modelId }) {
            _installedModels.value = _installedModels.value + updated
        }
        return true
    }

    /**
     * 卸载自定义模型
     */
    fun uninstallModel(modelId: String): Boolean {
        if (modelId == "hoshino") return false // 默认看板娘不许卸载
        _installedModels.value = _installedModels.value.filter { it.id != modelId }
        _storeModels.value = _storeModels.value.map {
            if (it.id == modelId) it.copy(isInstalled = false) else it
        }
        if (_activeModel.value.id == modelId) {
            _activeModel.value = _installedModels.value.first()
        }
        return true
    }

    /** 该角色是否为「需要运行时下载」的模型 */
    fun isRemoteModel(modelId: String): Boolean =
        _storeModels.value.find { it.id == modelId }?.remoteUrl != null

    /**
     * 拉取远端角色目录并合并到商城列表。返回新增角色数量（失败返回 0）。
     */
    suspend fun refreshRemoteCatalog(): Int {
        val repo = repository ?: return 0
        val remote = repo.fetchCatalog() ?: return 0
        val before = _storeModels.value
        val merged = PersonaCatalogMerger.merge(before, remote).map { manifest ->
            if (manifest.remoteUrl != null) {
                manifest.copy(isInstalled = repo.isInstalled(manifest.id))
            } else {
                manifest
            }
        }
        _storeModels.value = merged
        _installedModels.value = merged.filter { it.isInstalled }
        return (merged.size - before.size).coerceAtLeast(0)
    }

    fun isDownloaded(modelId: String): Boolean = repository?.isInstalled(modelId) == true

    /**
     * 下载并安装模型文件。成功后把角色标记为已安装并刷新列表。
     */
    suspend fun downloadModel(modelId: String): Boolean {
        val repo = repository ?: return false
        val manifest = _storeModels.value.find { it.id == modelId } ?: return false
        if (manifest.remoteUrl.isNullOrBlank()) return false
        if (repo.isInstalled(modelId)) {
            markInstalled(modelId)
            _downloadStates.update { it + (modelId to ModelDownloadState.Idle) }
            return true
        }
        _downloadStates.update { it + (modelId to ModelDownloadState.Downloading(0f)) }
        val result = repo.download(manifest) { progress ->
            _downloadStates.update { it + (modelId to ModelDownloadState.Downloading(progress)) }
        }
        return result.fold(
            onSuccess = {
                _downloadStates.update { it + (modelId to ModelDownloadState.Idle) }
                markInstalled(modelId)
                true
            },
            onFailure = { error ->
                _downloadStates.update {
                    it + (modelId to ModelDownloadState.Failed(error.message ?: "下载失败"))
                }
                false
            }
        )
    }

    /** 删除已下载的模型文件并恢复为未安装 */
    fun removeDownloadedModel(modelId: String): Boolean {
        if (modelId == "hoshino") return false
        val removed = repository?.remove(modelId) ?: false
        if (!removed) return false
        _storeModels.value = _storeModels.value.map {
            if (it.id == modelId) it.copy(isInstalled = false) else it
        }
        _installedModels.value = _installedModels.value.filter { it.id != modelId }
        if (_activeModel.value.id == modelId) {
            _activeModel.value = _installedModels.value.firstOrNull { it.id == "hoshino" }
                ?: _installedModels.value.firstOrNull()
                ?: _activeModel.value
        }
        _downloadStates.update { it - modelId }
        return true
    }

    private fun markInstalled(modelId: String) {
        val updated = _storeModels.value.map {
            if (it.id == modelId) it.copy(isInstalled = true) else it
        }
        _storeModels.value = updated
        val target = updated.find { it.id == modelId } ?: return
        if (_installedModels.value.none { it.id == modelId }) {
            _installedModels.value = _installedModels.value + target
        }
    }
}
