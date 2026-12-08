package com.persona.ar.ui.components

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test

/**
 * 方位箭头纯函数单测：8 扇区文案、±180 归一化、0 度、仰角阈值与距离/无障碍文案。
 * 只覆盖不依赖 Compose 运行时的纯逻辑（Canvas 绘制与布局由 lead 统一编译 + 真机走查）。
 */
class SpatialDirectionIndicatorTest {

    @Test
    fun `8 个方位中心角映射到对应文案`() {
        assertEquals("正前方", bearingSectorLabel(0f))
        assertEquals("右前方", bearingSectorLabel(45f))
        assertEquals("右侧", bearingSectorLabel(90f))
        assertEquals("右后方", bearingSectorLabel(135f))
        assertEquals("正后方", bearingSectorLabel(180f))
        assertEquals("左后方", bearingSectorLabel(-135f))
        assertEquals("左侧", bearingSectorLabel(-90f))
        assertEquals("左前方", bearingSectorLabel(-45f))
    }

    @Test
    fun `扇区边界为半开区间 下界归入本扇区`() {
        // 每个扇区取 [下界, 上界)：正向边界归更靠右的扇区，负向边界归更靠近正前方的扇区
        assertEquals("正前方", bearingSectorLabel(22.4f))
        assertEquals("右前方", bearingSectorLabel(22.5f))
        assertEquals("右前方", bearingSectorLabel(67.4f))
        assertEquals("右侧", bearingSectorLabel(67.5f))
        assertEquals("右侧", bearingSectorLabel(112.4f))
        assertEquals("右后方", bearingSectorLabel(112.5f))
        assertEquals("右后方", bearingSectorLabel(157.4f))
        assertEquals("正后方", bearingSectorLabel(157.5f))
        // 左侧镜像：-22.5° 属于正前方扇区，-67.5° 属于左前方扇区
        assertEquals("正前方", bearingSectorLabel(-22.5f))
        assertEquals("左前方", bearingSectorLabel(-22.6f))
        assertEquals("左前方", bearingSectorLabel(-67.4f))
        assertEquals("左前方", bearingSectorLabel(-67.5f))
        assertEquals("左侧", bearingSectorLabel(-112.4f))
        assertEquals("左侧", bearingSectorLabel(-112.5f))
        assertEquals("左后方", bearingSectorLabel(-157.4f))
        assertEquals("左后方", bearingSectorLabel(-157.5f))
    }

    @Test
    fun `正前方 10 度内收敛为同一文案`() {
        assertEquals("正前方", bearingSectorLabel(0f))
        assertEquals("正前方", bearingSectorLabel(9.9f))
        assertEquals("正前方", bearingSectorLabel(10f))
        assertEquals("正前方", bearingSectorLabel(-9.9f))
        assertEquals("正前方", bearingSectorLabel(-10f))
    }

    @Test
    fun `角度归一化到 -180 到 180 半开区间`() {
        assertEquals(0f, normalizeBearingDegrees(0f), 1e-4f)
        assertEquals(-180f, normalizeBearingDegrees(180f), 1e-4f)
        assertEquals(-180f, normalizeBearingDegrees(-180f), 1e-4f)
        assertEquals(-170f, normalizeBearingDegrees(190f), 1e-4f)
        assertEquals(170f, normalizeBearingDegrees(-190f), 1e-4f)
        assertEquals(0f, normalizeBearingDegrees(360f), 1e-4f)
        assertEquals(40f, normalizeBearingDegrees(400f), 1e-4f)
        assertEquals(-180f, normalizeBearingDegrees(540f), 1e-4f)
        assertEquals(-180f, normalizeBearingDegrees(-540f), 1e-4f)
    }

    @Test
    fun `±180 与 360 周边界文案`() {
        assertEquals("正后方", bearingSectorLabel(180f))
        assertEquals("正后方", bearingSectorLabel(-180f))
        assertEquals("正后方", bearingSectorLabel(179.9f))
        assertEquals("正后方", bearingSectorLabel(-179.9f))
        assertEquals("正前方", bearingSectorLabel(360f))
        assertEquals("正后方", bearingSectorLabel(540f))
        assertEquals("右前方", bearingSectorLabel(400f))
        assertEquals("左侧", bearingSectorLabel(270f))
    }

    @Test
    fun `仰角 4 度为平视阈值`() {
        assertEquals("基本平视", elevationHintLabel(0f))
        assertEquals("基本平视", elevationHintLabel(3.9f))
        assertEquals("基本平视", elevationHintLabel(-3.9f))
        assertEquals("基本平视", elevationHintLabel(3.99f))
        assertEquals("略高于视线 4.0°", elevationHintLabel(4f))
        assertEquals("略低于视线 4.0°", elevationHintLabel(-4f))
    }

    @Test
    fun `仰角文案保留方向与一位小数角度`() {
        assertEquals("略高于视线 12.4°", elevationHintLabel(12.4f))
        assertEquals("略低于视线 12.6°", elevationHintLabel(-12.6f))
        assertEquals("略高于视线 89.0°", elevationHintLabel(89f))
        assertEquals("略低于视线 30.0°", elevationHintLabel(-30f))
    }

    @Test
    fun `方位总结为扇区词加一位小数角度`() {
        assertEquals("右前方 37.4°", bearingSummary(37.4f))
        assertEquals("左前方 37.5°", bearingSummary(-37.5f))
        assertEquals("正前方 0.0°", bearingSummary(0f))
        assertEquals("正后方 180.0°", bearingSummary(180f))
        assertEquals("右前方 40.0°", bearingSummary(400f))
        assertEquals("左侧 89.6°", bearingSummary(-89.6f))
        assertEquals("右侧 90.0°", bearingSummary(90f))
    }

    @Test
    fun `距离文案保留一位小数并钳制负值`() {
        assertEquals("1.2 m", formatDistanceLabel(1.24f))
        assertEquals("2.0 m", formatDistanceLabel(2f))
        assertEquals("0.0 m", formatDistanceLabel(0f))
        assertEquals("0.0 m", formatDistanceLabel(-1.5f))
        assertEquals("12.4 m", formatDistanceLabel(12.36f))
    }

    @Test
    fun `无障碍文案包含伙伴名 方位 距离与仰角`() {
        assertEquals(
            "星野 在你右前方约 37.4 度，距离 1.2 米，略低于视线 12.0°",
            spatialDirectionDescription(
                partnerName = "星野",
                bearingDegrees = 37.4f,
                elevationDegrees = -12f,
                distanceMeters = 1.24f
            )
        )
        assertEquals(
            "小林 在你正前方约 0.0 度，距离 2.0 米，基本平视",
            spatialDirectionDescription(
                partnerName = "小林",
                bearingDegrees = 0f,
                elevationDegrees = 0f,
                distanceMeters = 2f
            )
        )
        assertEquals(
            "阿澈 在你正后方约 180.0 度，距离 0.0 米，略高于视线 45.0°",
            spatialDirectionDescription(
                partnerName = "阿澈",
                bearingDegrees = -180f,
                elevationDegrees = 45f,
                distanceMeters = 0f
            )
        )
    }

    @Test
    fun `方位箭头与胶囊固定在屏幕正中央`() {
        // 无论方位/仰角如何变化、屏幕比例如何，箭头的落点都必须严格是屏幕几何中心
        val screens = listOf(1080f to 2340f, 1440f to 3120f, 720f to 1280f)
        val directions = listOf(0f to 0f, 45f to 10f, -90f to -20f, 170f to 5f, -180f to 60f)
        for ((w, h) in screens) {
            for ((bearing, elevation) in directions) {
                val geometry = computeSpatialArrowGeometry(bearing, elevation, w, h)
                assertEquals(w / 2f, geometry.arrowX, 1e-3f)
                assertEquals(h / 2f, geometry.arrowY, 1e-3f)
                val length = kotlin.math.sqrt(
                    geometry.directionX * geometry.directionX + geometry.directionY * geometry.directionY
                )
                assertEquals(1f, length, 1e-3f)
            }
        }
    }

    @Test
    fun `方位箭头方向跟随视空间方位与仰角`() {
        val center = computeSpatialArrowGeometry(0f, 0f, 1080f, 2340f)
        // 正前方 + 平视：方向向量退化为向上（画面上方是 -y）
        assertEquals(0f, center.directionX, 1e-3f)
        assertEquals(-1f, center.directionY, 1e-3f)

        val rightAndUp = computeSpatialArrowGeometry(90f, 20f, 1080f, 2340f)
        assertTrue(rightAndUp.directionX > 0.5f)
        assertTrue(rightAndUp.directionY < 0f)

        val leftAndDown = computeSpatialArrowGeometry(-90f, -20f, 1080f, 2340f)
        assertTrue(leftAndDown.directionX < -0.5f)
        assertTrue(leftAndDown.directionY > 0f)
    }
}
