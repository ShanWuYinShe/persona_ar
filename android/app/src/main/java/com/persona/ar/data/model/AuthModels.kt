package com.persona.ar.data.model

import com.google.gson.JsonParser
import com.google.gson.annotations.SerializedName

/** 服务端账号（auth 接口返回的 account 对象）。 */
data class AuthAccount(
    val id: String = "",
    val username: String = "",
    @SerializedName("balance_fen") val balanceFen: Long = 0L,
    @SerializedName("created_at") val createdAt: String? = null
)

data class AuthCredentialsRequest(
    val username: String,
    val password: String
)

/** 注册 / 登录成功响应：{token, account}。 */
data class AuthTokenResponse(
    val token: String = "",
    val account: AuthAccount? = null
)

data class AuthUsage(
    @SerializedName("today_calls") val todayCalls: Long = 0L,
    @SerializedName("today_cost_fen") val todayCostFen: Long = 0L
)

/** GET /api/v1/auth/me 响应：{account, usage}。 */
data class AuthMeResponse(
    val account: AuthAccount? = null,
    val usage: AuthUsage? = null
)

data class RedeemRequest(val code: String)

/** 兑换响应：契约 {balance_fen}，实现上也兼容直接带 account 的返回。 */
data class RedeemResponse(
    @SerializedName("balance_fen") val balanceFen: Long? = null,
    val account: AuthAccount? = null
)

/** 余额（分）→「¥x.xx」展示文案：两位小数，负数带负号。 */
fun formatBalanceFen(balanceFen: Long): String {
    val negative = balanceFen < 0
    val abs = if (balanceFen == Long.MIN_VALUE) Long.MAX_VALUE else kotlin.math.abs(balanceFen)
    val yuan = abs / 100
    val fen = (abs % 100).toString().padStart(2, '0')
    return (if (negative) "-" else "") + "¥${yuan}.${fen}"
}

enum class AuthErrorKind {
    LOGIN_REQUIRED,
    INSUFFICIENT_BALANCE,
    USERNAME_TAKEN,
    INVALID_CODE,
    INVALID_CREDENTIALS,
    NETWORK,
    SERVER
}

class AuthException(
    val kind: AuthErrorKind,
    message: String,
    val httpCode: Int = 0,
    val balanceFen: Long? = null
) : Exception(message)

/** 把服务端 HTTP 状态 + 错误体统一映射为 [AuthException]（纯函数，可 JVM 单测）。
 * 优先看错误体里的 code 字段（login_required / insufficient_balance 等），
 * 缺失时回退到 HTTP 状态码。 */
object AuthErrorMapper {
    fun map(httpCode: Int, rawBody: String?): AuthException {
        var code: String? = null
        var balanceFen: Long? = null
        var serverMessage: String? = null
        if (!rawBody.isNullOrBlank()) {
            runCatching {
                val obj = JsonParser.parseString(rawBody).takeIf { it.isJsonObject }?.asJsonObject
                if (obj != null) {
                    code = obj.get("code")?.takeIf { it.isJsonPrimitive }?.asString
                    balanceFen = runCatching { obj.get("balance_fen")?.asLong }.getOrNull()
                    serverMessage = listOf("message", "detail", "error")
                        .firstNotNullOfOrNull { key ->
                            obj.get(key)?.takeIf { it.isJsonPrimitive }?.asString?.takeIf { it.isNotBlank() }
                        }
                }
            }
        }
        val kind = when (code?.trim()?.lowercase()) {
            "login_required", "unauthorized", "invalid_token" -> AuthErrorKind.LOGIN_REQUIRED
            "insufficient_balance" -> AuthErrorKind.INSUFFICIENT_BALANCE
            "username_taken", "user_exists", "conflict" -> AuthErrorKind.USERNAME_TAKEN
            "invalid_code", "code_used", "redeem_failed" -> AuthErrorKind.INVALID_CODE
            "invalid_credentials", "bad_credentials" -> AuthErrorKind.INVALID_CREDENTIALS
            else -> when (httpCode) {
                401 -> AuthErrorKind.INVALID_CREDENTIALS
                402 -> AuthErrorKind.INSUFFICIENT_BALANCE
                400 -> AuthErrorKind.INVALID_CODE
                409 -> AuthErrorKind.USERNAME_TAKEN
                else -> AuthErrorKind.SERVER
            }
        }
        val message = serverMessage?.takeIf { it.isNotBlank() } ?: defaultMessage(kind, httpCode)
        return AuthException(kind, message, httpCode, balanceFen)
    }

    fun networkFailure(error: Throwable): AuthException =
        AuthException(AuthErrorKind.NETWORK, defaultMessage(AuthErrorKind.NETWORK, 0))

    fun defaultMessage(kind: AuthErrorKind, httpCode: Int): String = when (kind) {
        AuthErrorKind.LOGIN_REQUIRED -> "请先登录后使用服务端大模型"
        AuthErrorKind.INSUFFICIENT_BALANCE -> "服务端大模型余额不足，请充值或在设置中配置本机大模型"
        AuthErrorKind.USERNAME_TAKEN -> "该用户名已被注册，请换个名字试试"
        AuthErrorKind.INVALID_CODE -> "兑换码无效或已被使用"
        AuthErrorKind.INVALID_CREDENTIALS -> "用户名或密码不正确"
        AuthErrorKind.NETWORK -> "网络异常，请检查连接后重试"
        AuthErrorKind.SERVER -> if (httpCode > 0) "服务暂时不可用（HTTP ${httpCode}）" else "服务暂时不可用，请稍后重试"
    }
}
