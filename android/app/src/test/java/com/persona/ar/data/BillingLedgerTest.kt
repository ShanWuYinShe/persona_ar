package com.persona.ar.data

import com.google.gson.Gson
import com.persona.ar.data.model.AuthErrorKind
import com.persona.ar.data.model.AuthErrorMapper
import com.persona.ar.data.model.BillingLedgerPolicy
import com.persona.ar.data.model.LedgerEntry
import com.persona.ar.data.model.LedgerResponse
import com.persona.ar.data.model.RegisterRequest
import com.persona.ar.data.model.formatSignedAmountFen
import com.persona.ar.data.preferences.PersonaSettingsCodec
import com.persona.ar.data.preferences.PersonaSettingsSnapshot
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** 账单/签到/邀请码：金额格式化、类型映射、错误映射、分页合并（纯逻辑）。 */
class BillingLedgerTest {

    @Test
    fun signedAmountFormatsIncomeExpenseAndZero() {
        assertEquals("¥0.00", formatSignedAmountFen(0))
        assertEquals("+¥0.05", formatSignedAmountFen(5))
        assertEquals("+¥1.50", formatSignedAmountFen(150))
        assertEquals("-¥0.50", formatSignedAmountFen(-50))
        assertEquals("-¥12.34", formatSignedAmountFen(-1234))
    }

    @Test
    fun typeLabelsCoverServerTypesAndAliases() {
        assertEquals("消费", BillingLedgerPolicy.typeLabel("llm_charge"))
        assertEquals("充值", BillingLedgerPolicy.typeLabel("payment_recharge"))
        assertEquals("充值", BillingLedgerPolicy.typeLabel("topup"))
        assertEquals("兑换", BillingLedgerPolicy.typeLabel("redeem"))
        assertEquals("注册赠送", BillingLedgerPolicy.typeLabel("signup_bonus"))
        assertEquals("签到", BillingLedgerPolicy.typeLabel("checkin_bonus"))
        assertEquals("邀请", BillingLedgerPolicy.typeLabel("invite_bonus"))
        assertEquals("退款", BillingLedgerPolicy.typeLabel("payment_refund"))
        assertEquals("退款失败", BillingLedgerPolicy.typeLabel("refund_failed"))
        assertEquals("调整", BillingLedgerPolicy.typeLabel("admin_adjust"))
        assertEquals("其他", BillingLedgerPolicy.typeLabel("something_new"))
        assertEquals("其他", BillingLedgerPolicy.typeLabel(""))
        assertEquals("其他", BillingLedgerPolicy.typeLabel(null))
        assertEquals("签到", BillingLedgerPolicy.typeLabel(" Checkin_Bonus "))
    }

    @Test
    fun entryAmountUsesDeltaFenAndFallsBackToCostFen() {
        val income = LedgerEntry(type = "signup_bonus", deltaFen = 100, balanceAfter = 100)
        assertTrue(BillingLedgerPolicy.isIncome(income))
        assertEquals("+¥1.00", BillingLedgerPolicy.amountText(income))

        val expense = LedgerEntry(type = "llm_charge", deltaFen = -30, costFen = 30, balanceAfter = 70)
        assertFalse(BillingLedgerPolicy.isIncome(expense))
        assertEquals("-¥0.30", BillingLedgerPolicy.amountText(expense))

        val costOnly = LedgerEntry(type = "llm_charge", deltaFen = 0, costFen = 45)
        assertEquals(-45L, costOnly.effectiveDeltaFen())
        assertEquals("-¥0.45", BillingLedgerPolicy.amountText(costOnly))

        // 退款流水金额为负：显示「-¥x.xx」且非收入（UI 红色出口径）
        val refund = LedgerEntry(type = "payment_refund", deltaFen = -500, note = "微信 refund:RF202612140001")
        assertFalse(BillingLedgerPolicy.isIncome(refund))
        assertEquals("-¥5.00", BillingLedgerPolicy.amountText(refund))
        assertEquals("退款", BillingLedgerPolicy.typeLabel(refund.type))

        // 退款失败不产生金额变动：展示 ¥0.00
        val refundFailed = LedgerEntry(type = "refund_failed", deltaFen = 0, costFen = 0, note = "微信 refund:RF202612140001")
        assertFalse(BillingLedgerPolicy.isIncome(refundFailed))
        assertEquals("¥0.00", BillingLedgerPolicy.amountText(refundFailed))
        assertEquals("退款失败", BillingLedgerPolicy.typeLabel(refundFailed.type))
    }

    @Test
    fun formatTimeShortensIsoAndKeepsUnknownRaw() {
        assertEquals("12-14 09:30", BillingLedgerPolicy.formatTime("2026-12-14T09:30:00+08:00"))
        assertEquals("01-02 03:04", BillingLedgerPolicy.formatTime("2026-01-02 03:04:05"))
        assertEquals("not-a-time", BillingLedgerPolicy.formatTime("not-a-time"))
        assertEquals("", BillingLedgerPolicy.formatTime("  "))
        assertEquals("", BillingLedgerPolicy.formatTime(null))
    }

    @Test
    fun mergePageAppendsOlderPageAndDeduplicatesBoundary() {
        val e3 = entry("2026-12-14T10:00:00Z", deltaFen = 100, balanceAfter = 300)
        val e2 = entry("2026-12-14T09:00:00Z", deltaFen = -50, balanceAfter = 200)
        val e1 = entry("2026-12-14T08:00:00Z", deltaFen = 10, balanceAfter = 250)
        val merged = BillingLedgerPolicy.mergePage(listOf(e3, e2), listOf(e2, e1))
        assertEquals(listOf(e3, e2, e1), merged)
        assertEquals(listOf(e3, e2), BillingLedgerPolicy.mergePage(listOf(e3, e2), emptyList()))
        assertEquals(listOf(e1), BillingLedgerPolicy.mergePage(emptyList(), listOf(e1, e1)))
    }

    @Test
    fun nextBeforeUsesLastEntryTimestamp() {
        val entries = listOf(entry("t2"), entry("t1"))
        assertEquals("t1", BillingLedgerPolicy.nextBefore(entries))
        assertNull(BillingLedgerPolicy.nextBefore(emptyList()))
        assertNull(BillingLedgerPolicy.nextBefore(listOf(LedgerEntry(ts = " "))))
    }

    @Test
    fun bannedAndTokenRevokedMapToFixedMessages() {
        val banned = AuthErrorMapper.map(403, """{"code":"account_banned","detail":"banned: user-x"}""")
        assertEquals(AuthErrorKind.ACCOUNT_BANNED, banned.kind)
        assertEquals("账号已被封禁，请联系管理员", banned.message)
        assertEquals(403, banned.httpCode)

        val revoked = AuthErrorMapper.map(401, """{"code":"token_revoked"}""")
        assertEquals(AuthErrorKind.TOKEN_REVOKED, revoked.kind)
        assertEquals("登录已失效，请重新登录", revoked.message)
    }

    @Test
    fun alreadyCheckedInMapsBalanceAndStreak() {
        val conflict = AuthErrorMapper.map(409, """{"code":"already_checked_in","balance_fen":500,"streak":3}""")
        assertEquals(AuthErrorKind.ALREADY_CHECKED_IN, conflict.kind)
        assertEquals(500L, conflict.balanceFen)
        assertEquals(3, conflict.streak)
        // 同为 409 无 code 时仍回退旧口径（用户名冲突），不被签到分支误吞
        assertEquals(AuthErrorKind.USERNAME_TAKEN, AuthErrorMapper.map(409, "not json").kind)
    }

    @Test
    fun inviteAndOldPasswordErrorsMapToDedicatedKinds() {
        val invite = AuthErrorMapper.map(400, """{"code":"invalid_invite_code"}""")
        assertEquals(AuthErrorKind.INVALID_INVITE_CODE, invite.kind)
        assertEquals("邀请码无效，请检查后重试", invite.message)

        assertEquals(AuthErrorKind.WRONG_OLD_PASSWORD, AuthErrorMapper.map(400, """{"code":"wrong_password"}""").kind)
        assertEquals("旧密码不正确", AuthErrorMapper.map(401, """{"code":"invalid_old_password"}""").message)
    }

    @Test
    fun checkinTextsDescribeTodayStatus() {
        assertEquals("今日签到 +¥0.30", BillingLedgerPolicy.checkinButtonText(false, 30, 2))
        assertEquals("今日签到", BillingLedgerPolicy.checkinButtonText(false, 0, 0))
        assertEquals("今日已签（连续 3 天）", BillingLedgerPolicy.checkinButtonText(true, 30, 3))
        assertEquals("今日已签", BillingLedgerPolicy.checkinButtonText(true, 30, 0))
        assertEquals("签到成功 +¥0.30（连续 3 天）", BillingLedgerPolicy.checkinSuccessText(30, 3))
        assertEquals("签到成功", BillingLedgerPolicy.checkinSuccessText(0, 0))
        assertEquals("今日已签到（连续 3 天）", BillingLedgerPolicy.alreadyCheckedInText(3))
        assertEquals("今日已签到", BillingLedgerPolicy.alreadyCheckedInText(0))
    }

    @Test
    fun registerRequestOmitsEmptyInviteCodeAndIncludesProvidedCode() {
        val gson = Gson()
        val without = gson.toJson(RegisterRequest("alice", "pw123456", null))
        assertFalse(without.contains("invite_code"))
        val withCode = gson.toJson(RegisterRequest("alice", "pw123456", "ABCD2345"))
        assertTrue(withCode.contains("\"invite_code\":\"ABCD2345\""))
    }

    @Test
    fun ledgerResponseParsesContractShape() {
        val json = """{"entries":[{"ts":"2026-12-14T09:30:00+08:00","type":"checkin_bonus","delta_fen":30,"cost_fen":0,"model":"","note":"每日签到","balance_after":530}],"has_more":true}"""
        val resp = Gson().fromJson(json, LedgerResponse::class.java)
        assertTrue(resp.hasMore)
        assertEquals(1, resp.entries.size)
        assertEquals("签到", BillingLedgerPolicy.typeLabel(resp.entries[0].type))
        assertEquals("+¥0.30", BillingLedgerPolicy.amountText(resp.entries[0]))
        assertEquals("12-14 09:30", BillingLedgerPolicy.formatTime(resp.entries[0].ts))
    }

    @Test
    fun settingsSnapshotRoundTripsInviteAndCheckinFields() {
        val original = PersonaSettingsSnapshot(
            authToken = "tok", inviteCode = " ABCD2345 ",
            checkinCheckedInToday = true, checkinAmountFen = 30, checkinStreak = 3
        )
        val decoded = PersonaSettingsCodec.decode(PersonaSettingsCodec.encode(original))
        assertEquals("ABCD2345", decoded.inviteCode)
        assertTrue(decoded.checkinCheckedInToday)
        assertEquals(30L, decoded.checkinAmountFen)
        assertEquals(3, decoded.checkinStreak)

        val sanitized = PersonaSettingsCodec.decode(
            PersonaSettingsCodec.encode(PersonaSettingsSnapshot(checkinAmountFen = -5, checkinStreak = -1))
        )
        assertEquals(0L, sanitized.checkinAmountFen)
        assertEquals(0, sanitized.checkinStreak)
    }

    @Test
    fun membershipLedgerTypesAndAmounts() {
        assertEquals("会员开通", BillingLedgerPolicy.typeLabel("membership_purchase"))
        assertEquals("会员赠送", BillingLedgerPolicy.typeLabel("admin_membership"))

        val purchase = LedgerEntry(type = "membership_purchase", deltaFen = -1000, note = "vip30:30")
        assertFalse(BillingLedgerPolicy.isIncome(purchase))
        assertEquals("-¥10.00", BillingLedgerPolicy.amountText(purchase))

        val grant = LedgerEntry(type = "admin_membership", deltaFen = 0, note = "admin_grant:30d")
        assertFalse(BillingLedgerPolicy.isIncome(grant))
        assertEquals("¥0.00", BillingLedgerPolicy.amountText(grant))
    }

    @Test
    fun membershipModelsParseWithDefaults() {
        val gson = Gson()
        val resp = gson.fromJson(
            """{"membership":{"active":true,"plan":"vip30","expires_at":"2027-01-13T12:00:00+08:00","discount_percent":50},
               "plans":[{"id":"vip30","label":"会员月卡","days":30,"price_fen":1000,"benefits":["外部 LLM 调用按会员价计费"]}]}""",
            com.persona.ar.data.model.MembershipResponse::class.java
        )
        assertTrue(resp.membership?.active == true)
        assertEquals("vip30", resp.membership?.plan)
        assertEquals(50, resp.membership?.discountPercent)
        assertEquals(1, resp.plans.size)
        assertEquals(1000L, resp.plans[0].priceFen)

        // 旧服务端不返回 membership 时不崩溃、按未开通处理
        val legacy = gson.fromJson("""{"account":{"id":"a","username":"u","balance_fen":1}}""", com.persona.ar.data.model.AuthMeResponse::class.java)
        assertNull(legacy.membership)
        assertFalse(legacy.membership?.active ?: false)
    }

    private fun entry(ts: String, deltaFen: Long = 0L, balanceAfter: Long = 0L) = LedgerEntry(
        ts = ts, type = "llm_charge", deltaFen = deltaFen, balanceAfter = balanceAfter
    )
}
