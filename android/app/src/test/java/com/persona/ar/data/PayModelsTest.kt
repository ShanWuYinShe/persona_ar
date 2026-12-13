package com.persona.ar.data

import com.persona.ar.data.model.PayAmountValidator
import com.persona.ar.data.model.PayErrorKind
import com.persona.ar.data.model.PayErrorMapper
import com.persona.ar.data.model.PayOrderStatus
import com.persona.ar.data.model.PayPhase
import com.persona.ar.data.model.PayPollPolicy
import com.persona.ar.data.model.PayProvider
import com.persona.ar.data.model.PayProviderPolicy
import com.persona.ar.data.model.formatPayAmountFen
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class PayModelsTest {

    @Test
    fun formatPayAmountFenFormatsFenToYuan() {
        assertEquals("¥0.00", formatPayAmountFen(0))
        assertEquals("¥0.05", formatPayAmountFen(5))
        assertEquals("¥1.00", formatPayAmountFen(100))
        assertEquals("¥5.00", formatPayAmountFen(500))
        assertEquals("¥10.00", formatPayAmountFen(1000))
        assertEquals("¥50.00", formatPayAmountFen(5000))
        assertEquals("¥12.34", formatPayAmountFen(1234))
        assertEquals("-¥1.50", formatPayAmountFen(-150))
    }

    @Test
    fun amountValidatorEnforcesMinAndMaxInclusive() {
        assertNull(PayAmountValidator.validate(100, 100, 100_000))
        assertNull(PayAmountValidator.validate(100_000, 100, 100_000))
        assertNull(PayAmountValidator.validate(5000, 100, 100_000))
        assertTrue(PayAmountValidator.validate(99, 100, 100_000)!!.contains("¥1.00"))
        assertTrue(PayAmountValidator.validate(100_001, 100, 100_000)!!.contains("¥1000.00"))
        assertFalse(PayAmountValidator.isValid(0, 100, 100_000))
        assertFalse(PayAmountValidator.isValid(1_000_000, 100, 100_000))
    }

    @Test
    fun sanitizedPresetsDeduplicatesSortsAndFiltersRange() {
        assertEquals(
            listOf(100L, 500L, 1000L, 5000L),
            PayAmountValidator.sanitizedPresets(listOf(5000, 100, 500, 100, 1000, 50, 200_000), 100, 100_000)
        )
        // 全部越界时回退默认预设（仍按区间过滤）。
        assertEquals(
            listOf(100L, 500L, 1000L, 5000L),
            PayAmountValidator.sanitizedPresets(listOf(50, 200_000), 100, 100_000)
        )
        assertEquals(
            listOf(500L, 1000L),
            PayAmountValidator.sanitizedPresets(emptyList(), 500, 1000)
        )
    }

    @Test
    fun visibleProvidersFiltersDisabledAndMockByDebug() {
        val providers = listOf(
            PayProvider(id = "wechat", label = "微信支付", enabled = true),
            PayProvider(id = "alipay", label = "支付宝", enabled = true),
            PayProvider(id = "disabled", label = "已关闭", enabled = false),
            PayProvider(id = "mock", label = "Mock Pay", enabled = true),
            PayProvider(id = " ", label = "空 id", enabled = true)
        )
        assertEquals(
            listOf("wechat", "alipay"),
            PayProviderPolicy.visibleProviders(providers, isDebug = false).map { it.id }
        )
        assertEquals(
            listOf("wechat", "alipay", "mock"),
            PayProviderPolicy.visibleProviders(providers, isDebug = true).map { it.id }
        )
    }

    @Test
    fun providerDisplayLabelUsesBackendLabelAndMockDebugWording() {
        assertEquals("微信支付", PayProviderPolicy.displayLabel(PayProvider("wechat", "微信支付", true), isDebug = false))
        assertEquals("wechat", PayProviderPolicy.displayLabel(PayProvider("wechat", "  ", true), isDebug = false))
        assertEquals("模拟支付（仅调试）", PayProviderPolicy.displayLabel(PayProvider("mock", "Mock Pay", true), isDebug = true))
        assertEquals("Mock Pay", PayProviderPolicy.displayLabel(PayProvider("mock_add", "Mock Pay", true), isDebug = false))
        assertTrue(PayProviderPolicy.isMock(PayProvider("Mock_Pay", "", true)))
    }

    @Test
    fun orderStatusFromWireMapsContractValues() {
        assertEquals(PayOrderStatus.PENDING, PayOrderStatus.fromWire("pending"))
        assertEquals(PayOrderStatus.PAID, PayOrderStatus.fromWire(" PAID "))
        assertEquals(PayOrderStatus.CLOSED, PayOrderStatus.fromWire("closed"))
        assertEquals(PayOrderStatus.FAILED, PayOrderStatus.fromWire("failed"))
        assertEquals(PayOrderStatus.UNKNOWN, PayOrderStatus.fromWire("refunded"))
        assertEquals(PayOrderStatus.UNKNOWN, PayOrderStatus.fromWire(null))
    }

    @Test
    fun pollPolicyStopsOnTerminalOrTimeoutOnly() {
        assertFalse(PayPollPolicy.shouldStop(PayOrderStatus.PENDING, elapsedMs = 0))
        assertFalse(PayPollPolicy.shouldStop(PayOrderStatus.PENDING, elapsedMs = 179_999))
        assertTrue(PayPollPolicy.shouldStop(PayOrderStatus.PENDING, elapsedMs = 180_000))
        assertTrue(PayPollPolicy.shouldStop(PayOrderStatus.PAID, elapsedMs = 2_000))
        assertTrue(PayPollPolicy.shouldStop(PayOrderStatus.CLOSED, elapsedMs = 2_000))
        assertTrue(PayPollPolicy.shouldStop(PayOrderStatus.FAILED, elapsedMs = 2_000))
        // unknown 不误停：继续轮询直到超时。
        assertTrue(PayPollPolicy.shouldContinue(PayOrderStatus.UNKNOWN, elapsedMs = 10_000))
        assertFalse(PayPollPolicy.shouldContinue(PayOrderStatus.UNKNOWN, elapsedMs = PayPollPolicy.TIMEOUT_MS))
        assertEquals(2_000L, PayPollPolicy.INTERVAL_MS)
        assertEquals(180_000L, PayPollPolicy.TIMEOUT_MS)
    }

    @Test
    fun pollPolicyMapsOrderStatusToPhase() {
        assertEquals(PayPhase.WAITING, PayPollPolicy.phaseFor(PayOrderStatus.PENDING))
        assertEquals(PayPhase.WAITING, PayPollPolicy.phaseFor(PayOrderStatus.UNKNOWN))
        assertEquals(PayPhase.SUCCEEDED, PayPollPolicy.phaseFor(PayOrderStatus.PAID))
        assertEquals(PayPhase.FAILED, PayPollPolicy.phaseFor(PayOrderStatus.CLOSED))
        assertEquals(PayPhase.FAILED, PayPollPolicy.phaseFor(PayOrderStatus.FAILED))
    }

    @Test
    fun payErrorMapperMaps503And401ToFixedCopy() {
        val unavailable = PayErrorMapper.map(503, """{"code":"provider_unavailable","message":"no channel"}""")
        assertEquals(PayErrorKind.PROVIDER_UNAVAILABLE, unavailable.kind)
        assertEquals("支付渠道暂未开通，可先用兑换码", unavailable.message)

        assertEquals(PayErrorKind.PROVIDER_UNAVAILABLE, PayErrorMapper.map(503, null).kind)

        val loginRequired = PayErrorMapper.map(401, """{"code":"login_required"}""")
        assertEquals(PayErrorKind.LOGIN_REQUIRED, loginRequired.kind)
        assertEquals("请先登录后充值", loginRequired.message)
        assertEquals(PayErrorKind.LOGIN_REQUIRED, PayErrorMapper.map(401, null).kind)
    }

    @Test
    fun payErrorMapperKeepsServerMessageForOtherErrors() {
        val badRequest = PayErrorMapper.map(400, """{"code":"invalid_amount","message":"金额超出范围"}""")
        assertEquals(PayErrorKind.INVALID_REQUEST, badRequest.kind)
        assertEquals("金额超出范围", badRequest.message)

        assertEquals(PayErrorKind.SERVER, PayErrorMapper.map(500, null).kind)
        assertEquals(PayErrorKind.NETWORK, PayErrorMapper.networkFailure(java.io.IOException("boom")).kind)
    }
}
