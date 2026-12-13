package com.persona.ar.data.model

import com.google.gson.JsonParser
import com.google.gson.annotations.SerializedName

/** 支付渠道（GET /api/v1/pay/providers 返回项）。 */
data class PayProvider(
    val id: String = "",
    val label: String = "",
    val enabled: Boolean = false
)

/** GET /api/v1/pay/providers 响应。 */
data class PayProvidersResponse(
    val providers: List<PayProvider> = emptyList(),
    val presets: List<Long> = emptyList(),
    @SerializedName("min_fen") val minFen: Long = PayAmountDefaults.MIN_FEN,
    @SerializedName("max_fen") val maxFen: Long = PayAmountDefaults.MAX_FEN
)

data class CreatePayOrderRequest(
    val provider: String,
    @SerializedName("amount_fen") val amountFen: Long
)

/** POST /api/v1/pay/orders 响应。 */
data class CreatePayOrderResponse(
    @SerializedName("order_id") val orderId: String = "",
    val provider: String = "",
    @SerializedName("amount_fen") val amountFen: Long = 0L,
    val status: String? = null,
    @SerializedName("pay_url") val payUrl: String? = null
)

/** GET /api/v1/pay/orders/{order_id} 响应。 */
data class PayOrderResponse(
    @SerializedName("order_id") val orderId: String = "",
    val status: String? = null,
    @SerializedName("amount_fen") val amountFen: Long = 0L,
    @SerializedName("paid_at") val paidAt: String? = null,
    @SerializedName("balance_fen") val balanceFen: Long? = null
)

enum class PayOrderStatus {
    PENDING, PAID, CLOSED, FAILED, UNKNOWN;

    companion object {
        fun fromWire(value: String?): PayOrderStatus = when (value?.trim()?.lowercase()) {
            "pending" -> PENDING
            "paid" -> PAID
            "closed" -> CLOSED
            "failed" -> FAILED
            else -> UNKNOWN
        }
    }
}

/** 充值对话框阶段（状态机）：选择 → 下单中 → 等待支付 → 成功/失败终态。 */
enum class PayPhase { IDLE, LOADING, SELECTING, CREATING, WAITING, SUCCEEDED, FAILED }

object PayAmountDefaults {
    const val MIN_FEN: Long = 100L
    const val MAX_FEN: Long = 100_000L
    val DEFAULT_PRESETS_FEN: List<Long> = listOf(100L, 500L, 1000L, 5000L)
}

/** 分转元展示复用余额格式化（¥1.00 两位小数）。 */
fun formatPayAmountFen(amountFen: Long): String = formatBalanceFen(amountFen)

object PayAmountValidator {
    /** 返回可读错误文案，null 表示通过。金额必须在 [minFen, maxFen] 内（含端点）。 */
    fun validate(amountFen: Long, minFen: Long, maxFen: Long): String? {
        val min = if (minFen > 0) minFen else PayAmountDefaults.MIN_FEN
        val max = if (maxFen >= min) maxFen else PayAmountDefaults.MAX_FEN
        return when {
            amountFen < min -> "充值金额不能低于 " + formatPayAmountFen(min)
            amountFen > max -> "充值金额不能高于 " + formatPayAmountFen(max)
            else -> null
        }
    }

    fun isValid(amountFen: Long, minFen: Long, maxFen: Long): Boolean = validate(amountFen, minFen, maxFen) == null

    /** 后端预设清洗：去重、升序、只保留 [min, max] 内；清洗后为空时回退默认预设（再按区间过滤）。 */
    fun sanitizedPresets(presets: List<Long>, minFen: Long, maxFen: Long): List<Long> {
        val min = if (minFen > 0) minFen else PayAmountDefaults.MIN_FEN
        val max = if (maxFen >= min) maxFen else PayAmountDefaults.MAX_FEN
        val cleaned = presets.filter { it in min..max }.distinct().sorted()
        if (cleaned.isNotEmpty()) return cleaned
        return PayAmountDefaults.DEFAULT_PRESETS_FEN.filter { it in min..max }.distinct().sorted()
            .ifEmpty { listOf(min) }
    }
}

object PayProviderPolicy {
    const val MOCK_LABEL: String = "模拟支付（仅调试）"

    fun isMock(provider: PayProvider): Boolean = provider.id.trim().lowercase().contains("mock")

    /** 展示用文案：普通渠道用后端 label（为空回退 id）；mock 渠道仅调试可见且固定文案。 */
    fun displayLabel(provider: PayProvider, isDebug: Boolean): String {
        if (isDebug && isMock(provider)) return MOCK_LABEL
        return provider.label.trim().ifBlank { provider.id.trim() }
    }

    /** 渠道过滤：未启用不展示；mock 渠道仅 isDebug 时展示。保持后端返回顺序。 */
    fun visibleProviders(providers: List<PayProvider>, isDebug: Boolean): List<PayProvider> = providers.filter { provider ->
        provider.id.isNotBlank() && provider.enabled && (!isMock(provider) || isDebug)
    }
}

object PayPollPolicy {
    const val INTERVAL_MS: Long = 2_000L
    const val TIMEOUT_MS: Long = 180_000L

    fun isTerminal(status: PayOrderStatus): Boolean =
        status == PayOrderStatus.PAID || status == PayOrderStatus.CLOSED || status == PayOrderStatus.FAILED

    fun isTimedOut(elapsedMs: Long, timeoutMs: Long = TIMEOUT_MS): Boolean = elapsedMs >= timeoutMs

    /** 状态机：等待态收到终态即停止；pending/unknown 继续等，直到超时。unknown 按未终态处理，避免服务端新增状态误停。 */
    fun shouldStop(status: PayOrderStatus, elapsedMs: Long, timeoutMs: Long = TIMEOUT_MS): Boolean =
        isTerminal(status) || isTimedOut(elapsedMs, timeoutMs)

    fun shouldContinue(status: PayOrderStatus, elapsedMs: Long, timeoutMs: Long = TIMEOUT_MS): Boolean =
        !shouldStop(status, elapsedMs, timeoutMs)

    /** 订单状态 → 对话框阶段。pending/unknown 仍处于等待。 */
    fun phaseFor(status: PayOrderStatus): PayPhase = when (status) {
        PayOrderStatus.PAID -> PayPhase.SUCCEEDED
        PayOrderStatus.CLOSED, PayOrderStatus.FAILED -> PayPhase.FAILED
        else -> PayPhase.WAITING
    }
}

enum class PayErrorKind {
    PROVIDER_UNAVAILABLE,
    LOGIN_REQUIRED,
    INVALID_REQUEST,
    NETWORK,
    SERVER
}

class PayException(
    val kind: PayErrorKind,
    message: String,
    val httpCode: Int = 0
) : Exception(message)

/** 把支付接口 HTTP 状态 + 错误体映射为可读文案（纯函数，可 JVM 单测）。
 * 503/provider_unavailable 与 401 强制走固定提示，避免服务端原始文案不确定；其余优先服务端 message。 */
object PayErrorMapper {
    const val PROVIDER_UNAVAILABLE_MESSAGE: String = "支付渠道暂未开通，可先用兑换码"
    const val LOGIN_REQUIRED_MESSAGE: String = "请先登录后充值"

    fun map(httpCode: Int, rawBody: String?): PayException {
        var code: String? = null
        var serverMessage: String? = null
        if (!rawBody.isNullOrBlank()) {
            runCatching {
                val obj = JsonParser.parseString(rawBody).takeIf { it.isJsonObject }?.asJsonObject
                if (obj != null) {
                    code = obj.get("code")?.takeIf { it.isJsonPrimitive }?.asString
                    serverMessage = listOf("message", "detail", "error")
                        .firstNotNullOfOrNull { key ->
                            obj.get(key)?.takeIf { it.isJsonPrimitive }?.asString?.takeIf { it.isNotBlank() }
                        }
                }
            }
        }
        val kind = when (code?.trim()?.lowercase()) {
            "provider_unavailable" -> PayErrorKind.PROVIDER_UNAVAILABLE
            "login_required", "unauthorized", "invalid_token" -> PayErrorKind.LOGIN_REQUIRED
            "invalid_amount", "invalid_provider", "amount_out_of_range", "bad_request" -> PayErrorKind.INVALID_REQUEST
            else -> when (httpCode) {
                503 -> PayErrorKind.PROVIDER_UNAVAILABLE
                401 -> PayErrorKind.LOGIN_REQUIRED
                400, 404, 422 -> PayErrorKind.INVALID_REQUEST
                else -> PayErrorKind.SERVER
            }
        }
        val message = when (kind) {
            PayErrorKind.PROVIDER_UNAVAILABLE -> PROVIDER_UNAVAILABLE_MESSAGE
            PayErrorKind.LOGIN_REQUIRED -> LOGIN_REQUIRED_MESSAGE
            else -> serverMessage?.takeIf { it.isNotBlank() } ?: defaultMessage(kind, httpCode)
        }
        return PayException(kind, message, httpCode)
    }

    fun networkFailure(error: Throwable): PayException =
        PayException(PayErrorKind.NETWORK, defaultMessage(PayErrorKind.NETWORK, 0))

    fun defaultMessage(kind: PayErrorKind, httpCode: Int): String = when (kind) {
        PayErrorKind.PROVIDER_UNAVAILABLE -> PROVIDER_UNAVAILABLE_MESSAGE
        PayErrorKind.LOGIN_REQUIRED -> LOGIN_REQUIRED_MESSAGE
        PayErrorKind.INVALID_REQUEST -> "充值参数不正确，请重新选择金额与渠道"
        PayErrorKind.NETWORK -> "网络异常，请检查连接后重试"
        PayErrorKind.SERVER -> if (httpCode > 0) "服务暂时不可用（HTTP ${httpCode}），请稍后重试" else "服务暂时不可用，请稍后重试"
    }
}
