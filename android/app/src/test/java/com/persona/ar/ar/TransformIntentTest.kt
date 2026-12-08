package com.persona.ar.ar

import org.junit.Assert.assertEquals
import org.junit.Test

/**
 * 双指手势意图判定单测：纯旋转不能被误判成缩放，纯缩放不能被误判成旋转。
 * 真实多点触控无法用 adb 合成，因此用纯函数固定判定口径。
 */
class TransformIntentTest {

    @Test
    fun `未越过阈值时保持未判定`() {
        assertEquals(TransformIntent.NONE, resolveTransformIntent(1.03f, 2f))
        assertEquals(TransformIntent.NONE, resolveTransformIntent(0.95f, -2f))
        assertEquals(TransformIntent.NONE, resolveTransformIntent(1f, 0f))
    }

    @Test
    fun `纯缩放不会触发旋转`() {
        // 缩放 15%，旋转只有 1.5° 的伴随抖动
        assertEquals(TransformIntent.SCALE, resolveTransformIntent(1.15f, 1.5f))
        assertEquals(TransformIntent.SCALE, resolveTransformIntent(0.85f, -1.5f))
    }

    @Test
    fun `纯旋转不会触发缩放`() {
        // 旋转 8°，手指间距只有 2% 的伴随抖动
        assertEquals(TransformIntent.ROTATE, resolveTransformIntent(1.02f, 8f))
        assertEquals(TransformIntent.ROTATE, resolveTransformIntent(0.98f, -8f))
    }

    @Test
    fun `同时越阈值时取相对强度更大的意图`() {
        // 缩放 40% vs 旋转 30°（归一化 0.67）→ 旋转
        assertEquals(TransformIntent.ROTATE, resolveTransformIntent(1.4f, 30f))
        // 缩放 60% vs 旋转 10°（归一化 0.22）→ 缩放
        assertEquals(TransformIntent.SCALE, resolveTransformIntent(1.6f, 10f))
    }

    @Test
    fun `非法输入安全返回未判定`() {
        assertEquals(TransformIntent.NONE, resolveTransformIntent(Float.NaN, 5f))
        assertEquals(TransformIntent.NONE, resolveTransformIntent(1.2f, Float.NaN))
    }
}