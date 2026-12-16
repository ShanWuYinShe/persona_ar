package com.persona.ar.data.model

import com.google.gson.JsonParser
import com.google.gson.annotations.SerializedName

/** 服务端账号（auth 接口返回的 account 对象）。 */
data class AuthAccount(
    val id: String = "",
    val username: String = "",
    @SerializedName("balance_fen") val balanceFen: Long = 0L,
    @SerializedName("created_at") val createdAt: String? = null,
    /** 本人邀请码（GET /auth/me 的 account.invite_code）；旧服务端不返回时为空。 */
    @SerializedName("invite_code") val inviteCode: String = "",
    /** 签到状态若随 account 返回（兼容口径）；正式口径在 me 响应顶层 checkin。 */
    val checkin: CheckinInfo? = null,
    @SerializedName("membership_plan") val membershipPlan: String = "",
    @SerializedName("membership_expires_at") val membershipExpiresAt: String? = null
)

data class AuthCredentialsRequest(
    val username: String,
    val password: String
)

/** 注册请求：invite_code 可选，空/null 时 Gson 省略该字段，不影响旧服务端。 */
data class RegisterRequest(
    val username: String,
    val password: String,
    @SerializedName("invite_code") val inviteCode: String? = null
)

/** 修改密码请求。 */
data class ChangePasswordRequest(
    @SerializedName("old_password") val oldPassword: String,
    @SerializedName("new_password") val newPassword: String
)

/** 注册 / 登录成功响应：{token, account}。 */
data class AuthTokenResponse(
    val token: String = "",
    val account: AuthAccount? = null
)

/** 注销账号请求：需再次输入密码确认；confirmForfeit 表示已确认放弃剩余余额与会员权益。 */
data class DeleteAccountRequest(
    val password: String,
    @SerializedName("confirm_forfeit") val confirmForfeit: Boolean = false
)

/** 退出登录响应：{status:"ok"}。 */
data class LogoutResponse(
    val status: String = ""
)

data class AuthUsage(
    @SerializedName("today_calls") val todayCalls: Long = 0L,
    @SerializedName("today_cost_fen") val todayCostFen: Long = 0L
)

/** GET /api/v1/auth/me 响应：{account, usage}。 */
data class AuthMeResponse(
    val account: AuthAccount? = null,
    val usage: AuthUsage? = null,
    /** 邀请码顶层口径（与 account.invite_code 二选一，客户端取先到的非空值）。 */
    @SerializedName("invite_code") val inviteCode: String = "",
    /** 今日签到状态：{checked_in_today, amount_fen, streak}。 */
    val checkin: CheckinInfo? = null,
    /** 会员状态：{active, plan, expires_at, discount_percent}。 */
    val membership: MembershipInfo? = null
)

/** 会员状态。 */
data class MembershipInfo(
    val active: Boolean = false,
    val plan: String = "",
    @SerializedName("expires_at") val expiresAt: String? = null,
    @SerializedName("discount_percent") val discountPercent: Int = 100
)

/** 会员套餐定义（GET /membership 的 plans 项）。 */
data class MembershipPlan(
    val id: String = "",
    val label: String = "",
    val days: Int = 0,
    @SerializedName("price_fen") val priceFen: Long = 0L,
    val benefits: List<String> = emptyList()
)

/** GET /api/v1/membership 响应：{membership, plans}。 */
data class MembershipResponse(
    val membership: MembershipInfo? = null,
    val plans: List<MembershipPlan> = emptyList()
)

/** POST /api/v1/membership/purchase 请求。 */
data class MembershipPurchaseRequest(
    @SerializedName("plan_id") val planId: String
)

/** POST /api/v1/membership/purchase 响应：{membership, balance_fen}。 */
data class MembershipPurchaseResponse(
    val membership: MembershipInfo? = null,
    @SerializedName("balance_fen") val balanceFen: Long? = null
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
    TOKEN_REVOKED,
    ACCOUNT_BANNED,
    INSUFFICIENT_BALANCE,
    USERNAME_TAKEN,
    INVALID_CODE,
    INVALID_INVITE_CODE,
    INVALID_CREDENTIALS,
    WRONG_OLD_PASSWORD,
    ALREADY_CHECKED_IN,
    NETWORK,
    SERVER
}

class AuthException(
    val kind: AuthErrorKind,
    message: String,
    val httpCode: Int = 0,
    val balanceFen: Long? = null,
    /** 签到冲突（409 already_checked_in）携带的连签天数。 */
    val streak: Int? = null,
    /** 签到金额（分），服务端在 200/409 响应中携带时才有。 */
    val amountFen: Long? = null
) : Exception(message)

/** 把服务端 HTTP 状态 + 错误体统一映射为 [AuthException]（纯函数，可 JVM 单测）。
 * 优先看错误体里的 code 字段（login_required / insufficient_balance 等），
 * 缺失时回退到 HTTP 状态码。 */
object AuthErrorMapper {
    const val ACCOUNT_BANNED_MESSAGE: String = "账号已被封禁，请联系管理员"
    const val TOKEN_REVOKED_MESSAGE: String = "登录已失效，请重新登录"

    fun map(httpCode: Int, rawBody: String?): AuthException {
        var code: String? = null
        var balanceFen: Long? = null
        var streak: Int? = null
        var amountFen: Long? = null
        var serverMessage: String? = null
        if (!rawBody.isNullOrBlank()) {
            runCatching {
                val obj = JsonParser.parseString(rawBody).takeIf { it.isJsonObject }?.asJsonObject
                if (obj != null) {
                    code = obj.get("code")?.takeIf { it.isJsonPrimitive }?.asString
                    balanceFen = runCatching { obj.get("balance_fen")?.asLong }.getOrNull()
                    streak = runCatching { obj.get("streak")?.asInt }.getOrNull()
                        ?: runCatching { obj.get("checkin_streak")?.asInt }.getOrNull()
                    amountFen = runCatching { obj.get("amount_fen")?.asLong }.getOrNull()
                    serverMessage = listOf("message", "detail", "error")
                        .firstNotNullOfOrNull { key ->
                            obj.get(key)?.takeIf { it.isJsonPrimitive }?.asString?.takeIf { it.isNotBlank() }
                        }
                }
            }
        }
        val kind = when (code?.trim()?.lowercase()) {
            "account_banned" -> AuthErrorKind.ACCOUNT_BANNED
            "token_revoked", "token_invalidated" -> AuthErrorKind.TOKEN_REVOKED
            "already_checked_in" -> AuthErrorKind.ALREADY_CHECKED_IN
            "invalid_invite_code", "invite_code_invalid", "invite_invalid" -> AuthErrorKind.INVALID_INVITE_CODE
            "wrong_password", "invalid_old_password", "old_password_incorrect", "incorrect_old_password" -> AuthErrorKind.WRONG_OLD_PASSWORD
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
        // 封禁/令牌失效走固定提示，避免服务端原始文案不确定或缺失。
        val message = when (kind) {
            AuthErrorKind.ACCOUNT_BANNED -> ACCOUNT_BANNED_MESSAGE
            AuthErrorKind.TOKEN_REVOKED -> TOKEN_REVOKED_MESSAGE
            else -> serverMessage?.takeIf { it.isNotBlank() } ?: defaultMessage(kind, httpCode)
        }
        return AuthException(kind, message, httpCode, balanceFen, streak, amountFen)
    }

    fun networkFailure(error: Throwable): AuthException =
        AuthException(AuthErrorKind.NETWORK, defaultMessage(AuthErrorKind.NETWORK, 0))

    fun defaultMessage(kind: AuthErrorKind, httpCode: Int): String = when (kind) {
        AuthErrorKind.LOGIN_REQUIRED -> "请先登录后使用服务端大模型"
        AuthErrorKind.TOKEN_REVOKED -> TOKEN_REVOKED_MESSAGE
        AuthErrorKind.ACCOUNT_BANNED -> ACCOUNT_BANNED_MESSAGE
        AuthErrorKind.INSUFFICIENT_BALANCE -> "服务端大模型余额不足，请充值或在设置中配置本机大模型"
        AuthErrorKind.USERNAME_TAKEN -> "该用户名已被注册，请换个名字试试"
        AuthErrorKind.INVALID_CODE -> "兑换码无效或已被使用"
        AuthErrorKind.INVALID_INVITE_CODE -> "邀请码无效，请检查后重试"
        AuthErrorKind.INVALID_CREDENTIALS -> "用户名或密码不正确"
        AuthErrorKind.WRONG_OLD_PASSWORD -> "旧密码不正确"
        AuthErrorKind.ALREADY_CHECKED_IN -> "今日已签到"
        AuthErrorKind.NETWORK -> "网络异常，请检查连接后重试"
        AuthErrorKind.SERVER -> if (httpCode > 0) "服务暂时不可用（HTTP ${httpCode}）" else "服务暂时不可用，请稍后重试"
    }
}
