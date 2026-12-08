package com.persona.ar.character.filament

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test

/**
 * 远端替身拾取映射的纯逻辑回归：
 * 覆盖「按实例实体解析 id」「槽位复用」「替身离开解绑」「非法输入与清空」四条路径。
 */
class RemotePickIndexTest {

    @Test
    fun `按实例实体解析到当前占用槽位的替身`() {
        val index = buildIndex()
        // 实例 0 与实例 1 的实体互不混淆（对应共享 GLB 的两个实例）
        assertEquals("alice", index.remoteIdOf(100))
        assertEquals("alice", index.remoteIdOf(101))
        assertEquals("bob", index.remoteIdOf(200))
        assertEquals("bob", index.remoteIdOf(201))
    }

    @Test
    fun `实例槽位复用后拾取解析到新替身`() {
        val index = buildIndex()
        // 旧替身离开释放槽位 1，新替身复用同一实例实体
        index.unbind(1)
        index.bind(1, "carol")
        assertEquals("carol", index.remoteIdOf(201))
        assertNull(index.remoteIdOf(300))
    }

    @Test
    fun `替身离开解绑后不再命中`() {
        val index = buildIndex()
        index.unbind(0)
        assertNull(index.remoteIdOf(100))
        assertNull(index.remoteIdOf(101))
        // 另一个实例不受影响
        assertEquals("bob", index.remoteIdOf(200))
    }

    @Test
    fun `未登记实体与非法槽位不产生映射`() {
        val index = buildIndex()
        assertNull(index.remoteIdOf(999))
        assertNull(index.remoteIdOf(0))
        // 越界槽位与空 id 都应被忽略
        index.registerEntity(300, 5)
        index.bind(5, "dave")
        index.registerEntity(0, 0)
        index.bind(0, "")
        assertNull(index.remoteIdOf(300))
        assertNull(index.remoteIdOf(0))
        assertEquals("alice", index.remoteIdOf(100))
    }

    @Test
    fun `清空后全部映射失效`() {
        val index = buildIndex()
        index.clear()
        assertNull(index.remoteIdOf(100))
        assertNull(index.remoteIdOf(201))
    }

    private fun buildIndex(): RemotePickIndex {
        val index = RemotePickIndex(slotCapacity = 2)
        // 实例 0 的 renderable 实体 100/101，实例 1 的 renderable 实体 200/201
        index.registerEntity(100, 0)
        index.registerEntity(101, 0)
        index.registerEntity(200, 1)
        index.registerEntity(201, 1)
        index.bind(0, "alice")
        index.bind(1, "bob")
        return index
    }
}
