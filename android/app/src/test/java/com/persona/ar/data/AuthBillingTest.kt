package com.persona.ar.data

import com.persona.ar.data.api.AuthSupport
import com.persona.ar.data.model.AuthErrorKind
import com.persona.ar.data.model.AuthErrorMapper
import com.persona.ar.data.model.formatBalanceFen
import com.persona.ar.data.preferences.PersonaSettingsCodec
import com.persona.ar.data.preferences.PersonaSettingsSnapshot
import okhttp3.Request
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

class AuthBillingTest {

    @Test
    fun formatBalanceFenFormatsFenToYuanWithTwoDecimals() {
        assertEquals("¥0.00", formatBalanceFen(0))
        assertEquals("¥0.05", formatBalanceFen(5))
        assertEquals("¥0.50", formatBalanceFen(50))
        assertEquals("¥1.00", formatBalanceFen(100))
        assertEquals("¥12.34", formatBalanceFen(1234))
        assertEquals("¥1000.00", formatBalanceFen(100_000))
        assertEquals("-¥1.50", formatBalanceFen(-150))
    }

    @Test
    fun authErrorMapperMapsContractCodes() {
        val loginRequired = AuthErrorMapper.map(401, """{"code":"login_required"}""")
        assertEquals(AuthErrorKind.LOGIN_REQUIRED, loginRequired.kind)
        assertEquals(401, loginRequired.httpCode)

        val insufficient = AuthErrorMapper.map(402, """{"code":"insufficient_balance","balance_fen":37}""")
        assertEquals(AuthErrorKind.INSUFFICIENT_BALANCE, insufficient.kind)
        assertEquals(37L, insufficient.balanceFen)

        val taken = AuthErrorMapper.map(409, """{"code":"username_taken"}""")
        assertEquals(AuthErrorKind.USERNAME_TAKEN, taken.kind)

        val invalidCode = AuthErrorMapper.map(400, """{"code":"invalid_code"}""")
        assertEquals(AuthErrorKind.INVALID_CODE, invalidCode.kind)
    }

    @Test
    fun authErrorMapperFallsBackToHttpCodeAndKeepsServerMessage() {
        assertEquals(AuthErrorKind.INVALID_CREDENTIALS, AuthErrorMapper.map(401, null).kind)
        assertEquals(AuthErrorKind.INSUFFICIENT_BALANCE, AuthErrorMapper.map(402, "").kind)
        assertEquals(AuthErrorKind.USERNAME_TAKEN, AuthErrorMapper.map(409, "not json").kind)
        assertEquals(AuthErrorKind.INVALID_CODE, AuthErrorMapper.map(400, null).kind)
        assertEquals(AuthErrorKind.SERVER, AuthErrorMapper.map(500, null).kind)
        val withMessage = AuthErrorMapper.map(401, """{"message":"令牌已过期"}""")
        assertEquals("令牌已过期", withMessage.message)
        assertEquals(AuthErrorKind.NETWORK, AuthErrorMapper.networkFailure(java.io.IOException("boom")).kind)
    }

    @Test
    fun bearerHeaderOnlyAddedWhenTokenPresentAndNotOverriding() {
        assertNull(AuthSupport.bearerValue(""))
        assertNull(AuthSupport.bearerValue("   "))
        assertNull(AuthSupport.bearerValue(null))
        assertEquals("Bearer abc.def", AuthSupport.bearerValue(" abc.def "))

        val plain = Request.Builder().url("http://127.0.0.1:8000/api/v1/auth/me").build()
        assertNull(AuthSupport.applyBearer(plain, "").header("Authorization"))
        assertEquals(
            "Bearer tok-1",
            AuthSupport.applyBearer(plain, "tok-1").header("Authorization")
        )
        val preset = plain.newBuilder().header("Authorization", "Bearer keep-me").build()
        assertEquals("Bearer keep-me", AuthSupport.applyBearer(preset, "tok-1").header("Authorization"))
    }

    @Test
    fun wsHandshakeRequestCarriesTokenInHeaderNotUrl() {
        val authed = AuthSupport.wsHandshakeRequest(
            "ws://h/api/v1/ws/continuous?user_id=u1", "jwt123"
        )
        assertEquals("Bearer jwt123", authed.header("Authorization"))
        assertNull(authed.url.queryParameter("token"))
        assertEquals("u1", authed.url.queryParameter("user_id"))

        val anon = AuthSupport.wsHandshakeRequest("ws://h/api/v1/space/ws?room_id=r1", "")
        assertNull(anon.header("Authorization"))
        assertNull(anon.url.queryParameter("token"))
        assertEquals("r1", anon.url.queryParameter("room_id"))
    }

    @Test
    fun parseBalanceFenHeaderParsesPlainLong() {
        assertEquals(1234L, AuthSupport.parseBalanceFenHeader("1234"))
        assertEquals(0L, AuthSupport.parseBalanceFenHeader(" 0 "))
        assertNull(AuthSupport.parseBalanceFenHeader(null))
        assertNull(AuthSupport.parseBalanceFenHeader(""))
        assertNull(AuthSupport.parseBalanceFenHeader("12.5"))
    }

    @Test
    fun settingsSnapshotRoundTripsAuthFieldsAndSanitizesNegativeBalance() {
        val original = PersonaSettingsSnapshot(
            authToken = " jwt-token ",
            authUsername = " alice ",
            balanceFen = 250
        )
        val decoded = PersonaSettingsCodec.decode(PersonaSettingsCodec.encode(original))
        assertEquals("jwt-token", decoded.authToken)
        assertEquals("alice", decoded.authUsername)
        assertEquals(250L, decoded.balanceFen)

        val negative = PersonaSettingsCodec.decode(
            PersonaSettingsCodec.encode(PersonaSettingsSnapshot(balanceFen = -99))
        )
        assertEquals(0L, negative.balanceFen)

        val legacy = PersonaSettingsCodec.decode("""{"server_base_url":"http://x:8000/"}""")
        assertTrue(legacy.authToken.isEmpty())
        assertEquals(0L, legacy.balanceFen)
    }
}
