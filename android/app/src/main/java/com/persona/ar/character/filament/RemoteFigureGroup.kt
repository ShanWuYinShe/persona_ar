package com.persona.ar.character.filament

import android.content.Context
import android.graphics.Bitmap
import android.graphics.BitmapFactory
import android.util.Log
import com.google.android.filament.Engine
import com.google.android.filament.MaterialInstance
import com.google.android.filament.RenderableManager
import com.google.android.filament.Scene
import com.google.android.filament.Texture
import com.google.android.filament.TextureSampler
import com.google.android.filament.TransformManager
import com.google.android.filament.gltfio.AssetLoader
import com.google.android.filament.gltfio.FilamentAsset
import com.google.android.filament.gltfio.FilamentInstance
import com.google.android.filament.gltfio.ResourceLoader
import com.google.gson.JsonObject
import com.persona.ar.character.animation.ActionTiming
import com.persona.ar.character.animation.AnimationInput
import com.persona.ar.character.animation.FigureAnimator
import com.persona.ar.character.animation.GltfRig
import com.persona.ar.character.animation.PoseSolver
import com.persona.ar.character.loader.PersonaGlbStyler
import com.persona.ar.character.loader.PersonaPaletteMath
import com.persona.ar.character.skeleton.SkeletonStance
import com.persona.ar.data.model.ActionType
import com.persona.ar.data.model.EmotionType
import com.persona.ar.data.model.PersonaModelManifest
import java.nio.ByteBuffer
import java.nio.ByteOrder

/**
 * 附近替身的单 GLB 共享资产：
 * - 只加载一份基础 GLB（几何/骨骼/基础材质），用 gltfio 的 instanced asset 生成最多 MAX_REMOTE_FIGURES 个实例；
 * - 每个实例独立根变换/骨骼姿态/MaterialInstance，按 persona 替换发色、瞳色、服装等关键贴图与 baseColorFactor；
 * - 不再为每个远端加载完整 GLB，显存从「每替身约 175MB」降到「共享资产 + 每 persona 少量覆盖贴图」。
 *
 * 所有方法除 [loadLook] 外都在渲染/主线程调用；[loadLook] 只做 IO/解码，返回 Bitmap，由主线程创建 Filament Texture。
 */
class RemoteFigureGroup(
    private val context: Context,
    private val engine: Engine,
    private val assetLoader: AssetLoader,
    private val scene: Scene
) {
    companion object {
        private const val TAG = "Remote3D"
        private const val REMOTE_IDLE_POSE_INTERVAL_NANOS = 100_000_000L
        private const val REMOTE_ACTION_POSE_INTERVAL_NANOS = 66_000_000L
        private const val LOOK_TEXTURE_MAX_SIZE = 256
        private val LOOK_IMAGES = listOf(
            "F00_000_EyeIris_00",
            "F00_000_Hair_00_03",
            "F00_002_Body_00",
            "F00_002_Onepiece_01",
            "F00_002_Shoes_01"
        )
        private val LOOK_MATERIALS = setOf(
            "F00_000_HairBack_00_HAIR",
            "F00_000_Hair_00_HAIR_01",
            "F00_000_Hair_00_HAIR_02",
            "F00_000_00_FaceBrow_00_FACE",
            "F00_000_00_FaceEyelash_00_FACE"
        )
    }

    /** 一个 persona 的覆盖贴图 + 发色/眉睫因子；Bitmap 在 [getLookRuntime] 创建纹理后回收。 */
    class RemoteLookData(
        val key: String,
        val images: Map<String, Bitmap>,
        val factors: Map<String, FloatArray>
    )

    private class LookRuntime(val data: RemoteLookData) {
        val textures = HashMap<String, Texture>()
    }

    private class SkinnedRenderable(
        val rci: Int,
        val mesh: GltfRig.MeshNode,
        val boneMatrices: FloatArray
    )

    private class Runtime(
        val id: String,
        var assetKey: String,
        val slot: Int,
        val instance: FilamentInstance,
        val rootInstance: Int,
        val solver: PoseSolver,
        val animator: FigureAnimator,
        val input: AnimationInput = AnimationInput(),
        val modelMatrix: FloatArray = FloatArray(16),
        val skinned: MutableList<SkinnedRenderable> = ArrayList(),
        val boundMeshes: MutableSet<Int> = HashSet(),
        var rigBindComplete: Boolean = false,
        var lookKey: String = "",
        var lastPoseNanos: Long = 0L,
        var lastAction: ActionType = ActionType.IDLE,
        var lastStance: SkeletonStance = SkeletonStance.STANDING,
        var visible: Boolean = false,
        var poseUpdates: Long = 0L,
        // 远端位姿平滑：网络帧率低于渲染帧率，直接用最新位姿会一跳一跳
        var smoothX: Float = 0f,
        var smoothY: Float = 0f,
        var smoothZ: Float = 0f,
        var smoothYaw: Float = 0f,
        var hasSmoothPose: Boolean = false,
        var lastSmoothNanos: Long = 0L
    )

    private val transformManager: TransformManager = engine.transformManager
    private val renderableManager: RenderableManager = engine.renderableManager
    private val sampler = TextureSampler(
        TextureSampler.MinFilter.LINEAR_MIPMAP_LINEAR,
        TextureSampler.MagFilter.LINEAR,
        TextureSampler.WrapMode.REPEAT
    )
    private var asset: FilamentAsset? = null
    private var loader: ResourceLoader? = null
    private var rig: GltfRig? = null
    private var pivot = FloatArray(3)
    private var scale = 1f
    private val instances = ArrayList<FilamentInstance>()
    private val slots = arrayOfNulls<Runtime>(MAX_REMOTE_FIGURES)
    private val byId = LinkedHashMap<String, Runtime>()
    private val renderableEntities = HashSet<Int>()
    /** 拾取命中实体 → 远端替身 id（entity→实例槽位、槽位→当前 id 两层映射） */
    private val pickIndex = RemotePickIndex(MAX_REMOTE_FIGURES)
    private val baseEntityIndex = HashMap<Int, Int>()
    private val baseMaterialImages = HashMap<String, String>()
    private val baseMaterialNames = ArrayList<String>()
    private val lookRuntimes = HashMap<String, LookRuntime>()
    private var added = false
    private var lastStatsNanos = 0L
    private var destroyed = false

    val visibleRenderableEntities: Set<Int> get() = renderableEntities

    /** 远端替身唯一的共享基础 GLB 请求；本机主手办仍使用自己的 FigureAsset，二者不混用。 */
    fun baseRequest(specs: List<RemoteFigureSpec>): RemoteAssetRequest? {
        if (destroyed || asset != null || specs.isEmpty()) return null
        val first = specs.first()
        return RemoteAssetRequest(
            id = "shared-base",
            assetKey = "base:${first.modelAssetPath}",
            modelAssetPath = first.modelAssetPath,
            manifest = null
        )
    }

    /** 只加载一份完整 GLB，用 instanced asset 创建最多 MAX_REMOTE_FIGURES 个实例。 */
    fun installBase(buffer: ByteBuffer, modelRig: GltfRig?) {
        if (destroyed || asset != null) return
        val baseBytes = copyBuffer(buffer)
        val chunks = PersonaPaletteMath.parseGlb(baseBytes)
        parseBaseMaterials(chunks?.root)

        val instArray = arrayOfNulls<FilamentInstance>(MAX_REMOTE_FIGURES)
        val newAsset = runCatching { assetLoader.createInstancedAsset(buffer, instArray) }.getOrNull()
        if (newAsset == null) {
            Log.e(TAG, "createInstancedAsset 返回 null")
            return
        }
        val newLoader = ResourceLoader(engine, true)
        runCatching { newLoader.asyncBeginLoad(newAsset) }
            .onFailure { Log.w(TAG, "远端资源异步加载启动失败", it) }
        newAsset.releaseSourceData()

        val box = newAsset.boundingBox
        val center = box.center
        val half = box.halfExtent
        pivot = floatArrayOf(center[0], center[1] - half[1], center[2])
        scale = FigureScene.DEFAULT_FIGURE_HEIGHT_METERS / (2f * half[1]).coerceAtLeast(1e-4f)

        instances.clear()
        for (inst in instArray) if (inst != null) instances.add(inst)
        instances.forEachIndexed { index, inst ->
            Log.d(TAG, "base instance $index skins=${inst.skinCount} entities=${inst.entities.size} materials=${inst.materialInstances.size}")
        }
        if (instances.size < MAX_REMOTE_FIGURES) {
            Log.w(TAG, "instanced asset 只返回 ${instances.size} 个实例（上限 $MAX_REMOTE_FIGURES）")
        }
        baseEntityIndex.clear()
        // 名字索引必须取「默认实例」的实体；asset.getEntities() 在多实例资产上可能返回全部实例
        val defaultEntities = runCatching { newAsset.getInstance()?.getEntities() }.getOrNull()
            ?: newAsset.getEntities()
        defaultEntities.forEachIndexed { index, entity -> baseEntityIndex[entity] = index }
        Log.d(TAG, "entity counts: asset=${newAsset.getEntities().size} default=${defaultEntities.size} instances=${instances.map { it.entities.size }}")

        asset = newAsset
        loader = newLoader
        rig = modelRig
        added = false
        Log.d(TAG, "共享 GLB 已装载: instances=${instances.size} scale=$scale pivot=(${pivot[0]},${pivot[2]})")
    }

    /** IO 线程：生成风格化 GLB，只提取关键贴图 + 发色/眉睫因子，不创建第二份几何。 */
    fun loadLook(manifest: PersonaModelManifest?, path: String): RemoteLookData? {
        val targetPath = manifest?.modelAsset?.ifBlank { path } ?: path
        val key = if (manifest == null) "base:$targetPath" else listOf(
            manifest.id,
            manifest.version,
            manifest.hairColorHex,
            manifest.eyeColorHex,
            manifest.skirtColorHex,
            manifest.previewColorHex,
            targetPath
        ).joinToString("|")
        val bytes = runCatching {
            PersonaGlbStyler.loadStyledGlbBytes(context, targetPath, manifest)
        }.onFailure { Log.w(TAG, "生成远端 look 失败: $key", it) }.getOrNull() ?: return null
        val chunks = PersonaPaletteMath.parseGlb(bytes) ?: return null
        val allImages = PersonaPaletteMath.extractImageBytesByName(chunks)
        val images = LinkedHashMap<String, Bitmap>()
        val options = BitmapFactory.Options().apply {
            // 先按 1/4 解码，2048 贴图落到 512；后续 createTexture 再降到 256，避免短暂占用大 Bitmap
            inSampleSize = 4
            inPreferredConfig = Bitmap.Config.ARGB_8888
        }
        for (name in LOOK_IMAGES) {
            val png = allImages[name] ?: continue
            val bitmap = runCatching { BitmapFactory.decodeByteArray(png, 0, png.size, options) }.getOrNull() ?: continue
            images[name] = bitmap
        }
        val factors = parseLookFactors(chunks.root)
        return RemoteLookData(key, images, factors)
    }

    fun assign(spec: RemoteFigureSpec, lookData: RemoteLookData?) {
        if (destroyed) return
        createRuntime(spec, lookData)
    }

    private fun createRuntime(spec: RemoteFigureSpec, lookData: RemoteLookData?) {
        if (asset == null || rig == null) return
        val existing = byId[spec.id]
        if (existing != null) {
            existing.assetKey = spec.assetKey
            applyLook(existing, lookData)
            return
        }
        val slot = slots.indexOfFirst { it == null }
        if (slot < 0) return
        val inst = instances.getOrNull(slot) ?: return
        val instanceRig = rig ?: return
        val root = runCatching { transformManager.getInstance(inst.root) }.getOrDefault(0)
        if (root == 0) {
            Log.w(TAG, "实例 ${inst} 的 root transform 无效")
            return
        }
        val runtime = Runtime(
            id = spec.id,
            assetKey = spec.assetKey,
            slot = slot,
            instance = inst,
            rootInstance = root,
            solver = PoseSolver(instanceRig),
            animator = FigureAnimator(instanceRig)
        )
        bindRuntime(runtime, instanceRig)
        applyLook(runtime, lookData)
        slots[slot] = runtime
        byId[spec.id] = runtime
        // 槽位复用：同一实例槽位可能先后属于不同替身，拾取解析始终取当前占用者
        pickIndex.bind(slot, spec.id)
    }

    fun releaseUnused(activeIds: Set<String>) {
        val stale = byId.keys.filter { it !in activeIds }
        stale.forEach { releaseRuntime(it) }
        if (byId.isEmpty() && activeIds.isEmpty()) releaseAll(destroyTextures = true)
    }

    /** 每帧推进共享资产资源加载，首次就绪时把全部远端实例实体加入同一个 Scene。 */
    fun renderTick() {
        if (destroyed || added) return
        val a = asset ?: return
        val l = loader ?: return
        runCatching { l.asyncUpdateLoad() }
        if (runCatching { l.asyncGetLoadProgress() }.getOrDefault(0f) < 1f) return
        instances.forEachIndexed { slot, inst ->
            val entities = inst.getEntities()
            for (entity in entities) {
                val rci = renderableManager.getInstance(entity)
                if (rci != 0) {
                    renderableManager.setCastShadows(rci, false)
                    renderableManager.setReceiveShadows(rci, false)
                    renderableManager.setScreenSpaceContactShadows(rci, false)
                    renderableEntities.add(entity)
                    // 只登记本实例自己的 renderable 实体，GPU 拾取返回的正是这些实例实体
                    pickIndex.registerEntity(entity, slot)
                }
            }
            scene.addEntities(entities)
        }
        added = true
        Log.d(TAG, "共享 GLB 实体已入场景: ${renderableEntities.size} renderables")
    }

    /**
     * 拾取命中实体后解析对应的远端替身 id：
     * 实例已释放 / 槽位空闲 / 视野外（scale=0，visible=false）时返回 null，避免误触发互动面板。
     */
    fun remoteIdForEntity(entity: Int): String? {
        if (destroyed || entity == 0) return null
        val id = pickIndex.remoteIdOf(entity) ?: return null
        val runtime = byId[id] ?: return null
        return if (runtime.visible) id else null
    }

    fun update(figures: List<RemoteFigureSpec>, nowNanos: Long, worldAnchored: Boolean) {
        if (byId.isEmpty()) return
        val specs = figures.take(MAX_REMOTE_FIGURES).associateBy { it.id }
        var visibleCount = 0
        for ((id, runtime) in byId) {
            val spec = specs[id] ?: continue
            val visible = worldAnchored && spec.inView
            runtime.visible = visible
            if (visible) visibleCount++
            val dtNanos = if (runtime.lastSmoothNanos == 0L) 0L else nowNanos - runtime.lastSmoothNanos
            runtime.lastSmoothNanos = nowNanos
            val distanceToTarget = kotlin.math.hypot(
                spec.worldX - runtime.smoothX,
                spec.worldZ - runtime.smoothZ
            )
            val yawDelta = normalizeDegrees(spec.yawDegrees - runtime.smoothYaw)
            if (shouldSnapRemotePose(runtime.hasSmoothPose, distanceToTarget, yawDelta)) {
                runtime.smoothX = spec.worldX
                runtime.smoothY = spec.worldY
                runtime.smoothZ = spec.worldZ
                runtime.smoothYaw = normalizeDegrees(spec.yawDegrees)
                runtime.hasSmoothPose = true
            } else {
                val alpha = smoothingAlpha(dtNanos)
                runtime.smoothX = lerpFloat(runtime.smoothX, spec.worldX, alpha)
                runtime.smoothY = lerpFloat(runtime.smoothY, spec.worldY, alpha)
                runtime.smoothZ = lerpFloat(runtime.smoothZ, spec.worldZ, alpha)
                runtime.smoothYaw = lerpAngleDegrees(runtime.smoothYaw, spec.yawDegrees, alpha)
            }
            FigureProjectionMath.buildModelMatrix(
                out = runtime.modelMatrix,
                footX = runtime.smoothX,
                footY = runtime.smoothY,
                footZ = runtime.smoothZ,
                yawDegrees = runtime.smoothYaw,
                uniformScale = if (visible) scale else 0f,
                pivotX = pivot[0],
                pivotY = pivot[1],
                pivotZ = pivot[2]
            )
            transformManager.setTransform(runtime.rootInstance, runtime.modelMatrix)
            if (visible) updatePose(runtime, spec, nowNanos)
        }
        if (nowNanos - lastStatsNanos > 1_000_000_000L) {
            lastStatsNanos = nowNanos
            val updates = byId.values.sumOf { it.poseUpdates }
            Log.d(TAG, "loaded=${byId.size} visible=$visibleCount poseUpdates=$updates")
        }
    }

    fun destroy() {
        destroyed = true
        releaseAll(destroyTextures = true)
    }

    private fun bindRuntime(runtime: Runtime, instanceRig: GltfRig) {
        val a = asset ?: return
        val instanceEntities = runtime.instance.getEntities()
        for (mesh in instanceRig.meshNodes) {
            var baseEntity = a.getFirstEntityByName(mesh.name)
            if (baseEntity == 0) {
                baseEntity = a.getEntitiesByPrefix(mesh.name).toList().firstOrNull { it != 0 } ?: 0
            }
            if (baseEntity == 0) continue
            val index = baseEntityIndex[baseEntity] ?: continue
            val entity = instanceEntities.getOrNull(index) ?: continue
            val rci = renderableManager.getInstance(entity)
            if (rci == 0) continue
            if (!runtime.boundMeshes.add(entity)) continue
            val joints = instanceRig.skins[mesh.skinIndex].joints.size
            runtime.skinned.add(SkinnedRenderable(rci, mesh, FloatArray(joints * 16)))
        }
        runtime.rigBindComplete = runtime.skinned.isNotEmpty()
        if (!runtime.rigBindComplete) {
            // 兜底：实例实体顺序与默认实例不一致时，按 renderable 顺序绑定
            val renderables = instanceEntities.filter { renderableManager.getInstance(it) != 0 }
            for ((i, mesh) in instanceRig.meshNodes.withIndex()) {
                val entity = renderables.getOrNull(i) ?: break
                val rci = renderableManager.getInstance(entity)
                if (rci == 0 || !runtime.boundMeshes.add(entity)) continue
                val joints = instanceRig.skins[mesh.skinIndex].joints.size
                runtime.skinned.add(SkinnedRenderable(rci, mesh, FloatArray(joints * 16)))
            }
            runtime.rigBindComplete = runtime.skinned.isNotEmpty()
        }
        if (!runtime.rigBindComplete) Log.w(TAG, "远端实例骨骼绑定失败: ${runtime.id}")
    }

    private fun applyLook(runtime: Runtime, lookData: RemoteLookData?) {
        val key = lookData?.key ?: "base"
        if (runtime.lookKey == key) {
            recycleLookBitmaps(lookData)
            return
        }
        runtime.lookKey = key
        val look = lookData?.let { getLookRuntime(it) }
        val materials = runtime.instance.getMaterialInstances()
        for ((index, mi) in materials.withIndex()) {
            val name = mi.name.ifBlank { baseMaterialNames.getOrNull(index) ?: "" }
            val factor = look?.data?.factors?.get(name)
            if (factor != null && factor.size >= 4) {
                runCatching { mi.setParameter("baseColorFactor", factor[0], factor[1], factor[2], factor[3]) }
            }
            val baseImage = baseMaterialImages[name]
            val texture = baseImage?.let { look?.textures?.get(it) }
            if (texture != null) {
                runCatching { mi.setParameter("baseColorMap", texture, sampler) }
                    .onFailure { Log.w(TAG, "替换贴图失败: material=$name image=$baseImage", it) }
            }
        }
    }

    private fun getLookRuntime(data: RemoteLookData): LookRuntime {
        lookRuntimes[data.key]?.let {
            recycleLookBitmaps(data)
            return it
        }
        val runtime = LookRuntime(data)
        for ((name, bitmap) in data.images) {
            val texture = runCatching { createTexture(bitmap) }.getOrNull() ?: continue
            runtime.textures[name] = texture
        }
        recycleLookBitmaps(data)
        lookRuntimes[data.key] = runtime
        return runtime
    }

    private fun recycleLookBitmaps(data: RemoteLookData?) {
        data?.images?.values?.forEach { runCatching { it.recycle() } }
    }

    private fun createTexture(source: Bitmap): Texture {
        // 远端替身只有 1~2m 视距，覆盖贴图 512 足够；避免把 2K/4K PNG 原图直接上传成显存。
        val maxDim = maxOf(source.width, source.height)
        val bitmap = if (maxDim > LOOK_TEXTURE_MAX_SIZE) {
            val scale = LOOK_TEXTURE_MAX_SIZE.toFloat() / maxDim.toFloat()
            Bitmap.createScaledBitmap(
                source,
                (source.width * scale).toInt().coerceAtLeast(1),
                (source.height * scale).toInt().coerceAtLeast(1),
                true
            )
        } else {
            source
        }
        val width = bitmap.width.coerceAtLeast(1)
        val height = bitmap.height.coerceAtLeast(1)
        val buffer = ByteBuffer.allocateDirect(width * height * 4).order(ByteOrder.nativeOrder())
        bitmap.copyPixelsToBuffer(buffer)
        buffer.flip()
        val texture = Texture.Builder()
            .width(width)
            .height(height)
            .levels(0xFF)
            .sampler(Texture.Sampler.SAMPLER_2D)
            .format(Texture.InternalFormat.SRGB8_A8)
            .build(engine)
        texture.setImage(
            engine,
            0,
            Texture.PixelBufferDescriptor(buffer, Texture.Format.RGBA, Texture.Type.UBYTE)
        )
        texture.generateMipmaps(engine)
        if (bitmap !== source) bitmap.recycle()
        return texture
    }

    private fun releaseRuntime(id: String) {
        val runtime = byId.remove(id) ?: return
        slots[runtime.slot] = null
        pickIndex.unbind(runtime.slot)
        runtime.visible = false
        runCatching {
            FigureProjectionMath.buildModelMatrix(
                out = runtime.modelMatrix,
                footX = 0f, footY = -0.12f, footZ = -1.5f,
                yawDegrees = 0f, uniformScale = 0f,
                pivotX = pivot[0], pivotY = pivot[1], pivotZ = pivot[2]
            )
            transformManager.setTransform(runtime.rootInstance, runtime.modelMatrix)
        }
        runtime.skinned.clear()
        Log.d(TAG, "释放远端实例: $id slot=${runtime.slot}")
    }

    private fun releaseAll(destroyTextures: Boolean) {
        byId.keys.toList().forEach { releaseRuntime(it) }
        slots.fill(null)
        val a = asset
        if (a != null) {
            for (inst in instances) {
                runCatching { scene.removeEntities(inst.getEntities()) }
            }
            loader?.let { runCatching { it.asyncCancelLoad() }; runCatching { it.destroy() } }
            runCatching { assetLoader.destroyAsset(a) }
        }
        instances.clear()
        renderableEntities.clear()
        pickIndex.clear()
        baseEntityIndex.clear()
        baseMaterialImages.clear()
        baseMaterialNames.clear()
        asset = null
        loader = null
        rig = null
        added = false
        if (destroyTextures) {
            for (look in lookRuntimes.values) {
                for (texture in look.textures.values) {
                    runCatching { engine.destroyTexture(texture) }
                }
            }
            lookRuntimes.clear()
        }
        Log.d(TAG, "共享 GLB 已释放（destroyTextures=$destroyTextures）")
    }

    private fun parseBaseMaterials(root: JsonObject?) {
        baseMaterialImages.clear()
        baseMaterialNames.clear()
        val materials = root?.getAsJsonArray("materials") ?: return
        val textures = root.getAsJsonArray("textures")
        val images = root.getAsJsonArray("images")
        for (element in materials) {
            val material = element.asJsonObject
            val name = material.get("name")?.asString ?: continue
            baseMaterialNames.add(name)
            val pbr = runCatching { material.getAsJsonObject("pbrMetallicRoughness") }.getOrNull() ?: continue
            val texIndex = runCatching { pbr.getAsJsonObject("baseColorTexture").get("index").asInt }.getOrNull() ?: continue
            val source = runCatching { textures[texIndex].asJsonObject.get("source").asInt }.getOrNull() ?: continue
            val imageName = runCatching { images[source].asJsonObject.get("name").asString }.getOrNull() ?: continue
            baseMaterialImages[name] = imageName
        }
    }

    private fun parseLookFactors(root: JsonObject?): Map<String, FloatArray> {
        val result = HashMap<String, FloatArray>()
        val materials = root?.getAsJsonArray("materials") ?: return result
        for (element in materials) {
            val material = element.asJsonObject
            val name = material.get("name")?.asString ?: continue
            if (name !in LOOK_MATERIALS) continue
            val pbr = runCatching { material.getAsJsonObject("pbrMetallicRoughness") }.getOrNull() ?: continue
            val array = runCatching { pbr.getAsJsonArray("baseColorFactor") }.getOrNull() ?: continue
            val factor = FloatArray(4) { 1f }
            for (i in 0 until minOf(4, array.size())) {
                factor[i] = runCatching { array[i].asFloat }.getOrDefault(1f)
            }
            result[name] = factor
        }
        return result
    }

    private fun updatePose(runtime: Runtime, spec: RemoteFigureSpec, nowNanos: Long) {
        val solver = runtime.solver
        val animator = runtime.animator
        val elapsed = elapsedSince(spec.actionStartedAtNanos, nowNanos)
        val actionActive = spec.action != ActionType.IDLE &&
            spec.action != ActionType.SIT &&
            elapsed <= ActionTiming.durationOf(spec.action) + 0.35f
        val interval = if (actionActive) REMOTE_ACTION_POSE_INTERVAL_NANOS else REMOTE_IDLE_POSE_INTERVAL_NANOS
        val stateChanged = spec.action != runtime.lastAction || spec.stance != runtime.lastStance
        if (!stateChanged && nowNanos - runtime.lastPoseNanos < interval) return

        val dt = if (runtime.lastPoseNanos == 0L) 0.1f
        else ((nowNanos - runtime.lastPoseNanos) / 1_000_000_000.0).toFloat().coerceIn(0.03f, 0.2f)
        runtime.lastPoseNanos = nowNanos
        runtime.lastAction = spec.action
        runtime.lastStance = spec.stance
        runtime.input.dtSeconds = dt
        runtime.input.timeSeconds = (nowNanos % 3_600_000_000_000L) / 1_000_000_000f
        runtime.input.action = spec.action
        runtime.input.actionElapsed = if (actionActive) elapsed else Float.MAX_VALUE
        runtime.input.emotion = EmotionType.NEUTRAL
        runtime.input.expression = "SMILE"
        runtime.input.lipSync = 0f
        runtime.input.speaking = false
        runtime.input.stance = spec.stance
        runtime.input.gazeX = 0f
        runtime.input.gazeY = 0f
        runtime.input.inertialSway = 0f
        runtime.input.touchReaction = null
        runtime.input.touchElapsed = Float.MAX_VALUE
        animator.update(runtime.input)
        solver.solve(animator.angles, animator.hipsOffsetX, animator.hipsOffsetY, animator.hipsOffsetZ)
        for (sr in runtime.skinned) {
            solver.computeSkinMatrices(sr.mesh, sr.boneMatrices)
            renderableManager.setBonesAsMatrices(sr.rci, sr.boneMatrices)
        }
        runtime.poseUpdates++
    }

    private fun elapsedSince(startNanos: Long, nowNanos: Long): Float {
        if (startNanos <= 0L || nowNanos < startNanos) return Float.MAX_VALUE
        return ((nowNanos - startNanos) / 1_000_000_000.0).toFloat()
    }

    private fun copyBuffer(buffer: ByteBuffer): ByteArray {
        val dup = buffer.duplicate()
        val bytes = ByteArray(dup.remaining())
        dup.get(bytes)
        return bytes
    }
}
