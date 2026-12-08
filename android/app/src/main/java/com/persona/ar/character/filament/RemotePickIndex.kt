package com.persona.ar.character.filament

/**
 * 远端替身拾取索引（纯 Kotlin，不依赖 Filament/Android，便于 JVM 单测）。
 *
 * GPU 拾取返回的是「实例实体」entity，而远端替身离开房间后其实例槽位会被复用，
 * 因此映射必须拆成两层：
 * - entity → slot：共享 GLB 装载入场景时按实例固化，槽位与实体的对应关系不再变化；
 * - slot → remoteId：替身进出房间时随 Runtime 绑定/解绑，槽位复用时指向新的替身。
 *
 * 不能直接用共享资产 [com.google.android.filament.gltfio.FilamentAsset.getEntities] 的实体做映射：
 * instanced asset 上它可能返回全部实例的实体（例如 2×162），无法区分命中属于哪个实例；
 * 这里按每个 FilamentInstance 自己的实体表登记，等价于默认实例索引映射，避免骨骼/拾取串实例。
 */
class RemotePickIndex(slotCapacity: Int = MAX_REMOTE_FIGURES) {
    private val slotByEntity = HashMap<Int, Int>()
    private val idBySlot = arrayOfNulls<String>(slotCapacity.coerceAtLeast(1))

    /** 登记某个实例槽位内可被 GPU 拾取到的实体；槽位越界或实体无效时忽略。 */
    fun registerEntity(entity: Int, slot: Int) {
        if (entity == 0) return
        if (slot !in idBySlot.indices) return
        slotByEntity[entity] = slot
    }

    /** 槽位绑定当前占用的远端替身 id。 */
    fun bind(slot: Int, remoteId: String) {
        if (slot !in idBySlot.indices) return
        if (remoteId.isEmpty()) return
        idBySlot[slot] = remoteId
    }

    /** 替身离开：只解绑 id，entity→slot 映射保留（实例槽位之后可能被复用）。 */
    fun unbind(slot: Int) {
        if (slot !in idBySlot.indices) return
        idBySlot[slot] = null
    }

    /** 解析拾取命中的实体对应的远端替身 id；未登记或槽位空闲时返回 null。 */
    fun remoteIdOf(entity: Int): String? {
        val slot = slotByEntity[entity] ?: return null
        return idBySlot.getOrNull(slot)
    }

    /** 共享资产整体销毁时清空映射。 */
    fun clear() {
        slotByEntity.clear()
        idBySlot.fill(null)
    }
}
