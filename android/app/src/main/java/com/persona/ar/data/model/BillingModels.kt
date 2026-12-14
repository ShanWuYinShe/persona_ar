package com.persona.ar.data.model

import com.google.gson.annotations.SerializedName

/** 签到状态：GET /auth/me 返回的 checkin 对象。 */
data class CheckinInfo(
    @SerializedName("checked_in_today") val checkedInToday: Boolean = false,
    @SerializedName("amount_fen") val amountFen: Long = 0L,
    val streak: Int = 0
)

/** POST /auth/checkin 成功响应：{amount_fen, streak, balance_fen}。 */
data class CheckinResponse(
    @SerializedName("amount_fen") val amountFen: Long = 0L,
    val streak: Int = 0,
    @SerializedName("balance_fen") val balanceFen: Long? = null
)

/** 一条余额流水（GET /billing/ledger 的 entries 项，服务端倒序）。 */
data class LedgerEntry(
    val ts: String = "",
    val type: String = "",
    @SerializedName("delta_fen") val deltaFen: Long = 0L,
    @SerializedName("cost_fen") val costFen: Long = 0L,
    val model: String = "",
    val note: String = "",
    @SerializedName("balance_after") val balanceAfter: Long = 0L
) {
    /** 实际变动额：优先带符号 delta_fen；为 0 时按消费 cost_fen 的负值兜底。 */
    fun effectiveDeltaFen(): Long = if (deltaFen != 0L) deltaFen else -costFen
}

/** GET /billing/ledger 响应：{entries, has_more}。 */
data class LedgerResponse(
    val entries: List<LedgerEntry> = emptyList(),
    @SerializedName("has_more") val hasMore: Boolean = false
)

/** 带符号金额展示：收入「+¥1.50」、支出「-¥0.50」、零变动「¥0.00」。 */
fun formatSignedAmountFen(amountFen: Long): String = when {
    amountFen > 0 -> "+" + formatBalanceFen(amountFen)
    amountFen < 0 -> formatBalanceFen(amountFen)
    else -> formatBalanceFen(0L)
}

/** 账单展示与分页合并策略（纯函数，可 JVM 单测）。
 * 类型映射覆盖服务端现有流水类型（llm_charge/signup_bonus/redeem/topup/
 * payment_recharge/payment_refund/refund_failed/membership_purchase/admin_membership/
 * admin_adjust/checkin_bonus/invite_bonus）及常见别名，
 * 未知类型按收支方向兜底显示，避免新流水先于客户端文案上线时露原始字符串。 */
object BillingLedgerPolicy {

    fun typeLabel(type: String?): String = when (type?.trim()?.lowercase()) {
        "llm_charge", "charge", "consume", "consumption", "usage" -> "消费"
        "payment_recharge", "topup", "recharge", "pay", "payment" -> "充值"
        "redeem", "redemption", "exchange" -> "兑换"
        "signup_bonus", "register_bonus", "register_gift", "welcome_bonus", "signup_gift" -> "注册赠送"
        "checkin_bonus", "checkin", "check_in", "daily_checkin", "sign_in" -> "签到"
        "invite_bonus", "invite_reward", "invite", "referral", "referral_bonus" -> "邀请"
        "payment_refund" -> "退款"
        "refund_failed" -> "退款失败"
        "membership_purchase", "vip_purchase", "membership" -> "会员开通"
        "admin_membership", "vip_grant" -> "会员赠送"
        "admin_adjust", "adjust", "adjustment" -> "调整"
        else -> "其他"
    }

    fun isIncome(entry: LedgerEntry): Boolean = entry.effectiveDeltaFen() > 0L

    fun amountText(entry: LedgerEntry): String = formatSignedAmountFen(entry.effectiveDeltaFen())

    /** ISO 时间串 →「MM-dd HH:mm」短展示；不可解析时原样返回。 */
    fun formatTime(ts: String?): String {
        val raw = ts?.trim().orEmpty()
        if (raw.isEmpty()) return ""
        val match = TIME_REGEX.find(raw) ?: return raw
        val (monthDay, time) = match.destructured
        return "$monthDay $time"
    }

    private val TIME_REGEX = Regex("""^\d{4}-(\d{2}-\d{2})[T ](\d{2}:\d{2})""")

    /** 合并下一页：保留已有顺序，新页无重复项追加在尾部（服务端倒序，尾部即更早）。
     * 流水无唯一 id，用 ts+type+金额+变动后余额作去重键，避免翻页边界重叠时重复展示。 */
    fun mergePage(existing: List<LedgerEntry>, page: List<LedgerEntry>): List<LedgerEntry> {
        if (page.isEmpty()) return existing
        val seen = existing.mapTo(HashSet()) { dedupeKey(it) }
        val merged = existing.toMutableList()
        for (entry in page) {
            if (seen.add(dedupeKey(entry))) merged.add(entry)
        }
        return merged
    }

    private fun dedupeKey(entry: LedgerEntry): String =
        listOf(entry.ts, entry.type, entry.deltaFen.toString(), entry.costFen.toString(), entry.balanceAfter.toString())
            .joinToString("|")

    /** 下一页游标：最后一条流水的 ts，空列表或空 ts 时返回 null。 */
    fun nextBefore(entries: List<LedgerEntry>): String? =
        entries.lastOrNull()?.ts?.trim()?.takeIf { it.isNotEmpty() }

    fun checkinButtonText(checkedInToday: Boolean, amountFen: Long, streak: Int): String = when {
        checkedInToday && streak > 0 -> "今日已签（连续 ${streak} 天）"
        checkedInToday -> "今日已签"
        amountFen > 0 -> "今日签到 +" + formatBalanceFen(amountFen)
        else -> "今日签到"
    }

    fun checkinSuccessText(amountFen: Long, streak: Int): String = buildString {
        append("签到成功")
        if (amountFen != 0L) append(" ").append(formatSignedAmountFen(amountFen))
        if (streak > 0) append("（连续 ").append(streak).append(" 天）")
    }

    fun alreadyCheckedInText(streak: Int): String =
        if (streak > 0) "今日已签到（连续 ${streak} 天）" else "今日已签到"
}
