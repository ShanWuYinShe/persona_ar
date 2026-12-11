package com.persona.ar.character.loader

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import java.io.IOException
import java.net.SocketTimeoutException

/**
 * 下载重试策略纯逻辑测试：仅网络类失败重试、次数上限、指数退避与失败文案。
 */
class DownloadRetryPolicyTest {

    @Test
    fun shouldRetry_networkErrors_trueWithinLimit() {
        assertTrue(DownloadRetryPolicy.shouldRetry(IOException("connection reset"), attempt = 1))
        assertTrue(DownloadRetryPolicy.shouldRetry(SocketTimeoutException("read timed out"), attempt = 2))
        assertTrue(DownloadRetryPolicy.shouldRetry(IOException("timeout"), attempt = 3))
    }

    @Test
    fun shouldRetry_validationErrors_false() {
        assertFalse(DownloadRetryPolicy.shouldRetry(DownloadValidationException("校验不通过"), attempt = 1))
        assertFalse(DownloadRetryPolicy.shouldRetry(IllegalStateException("下载失败：HTTP 404"), attempt = 1))
    }

    @Test
    fun shouldRetry_beyondMaxRetries_false() {
        assertFalse(DownloadRetryPolicy.shouldRetry(IOException("timeout"), attempt = 4))
        assertFalse(DownloadRetryPolicy.shouldRetry(IOException("timeout"), attempt = 10))
        assertFalse(DownloadRetryPolicy.shouldRetry(IOException("timeout"), attempt = 0))
    }

    @Test
    fun backoffDelayMs_exponentialOneTwoFourSeconds() {
        assertEquals(1000L, DownloadRetryPolicy.backoffDelayMs(attempt = 1))
        assertEquals(2000L, DownloadRetryPolicy.backoffDelayMs(attempt = 2))
        assertEquals(4000L, DownloadRetryPolicy.backoffDelayMs(attempt = 3))
    }

    @Test
    fun describeFailure_appendsRetryCountOnlyWhenRetried() {
        val networkError = IOException("timeout")
        assertEquals("timeout", DownloadRetryPolicy.describeFailure(networkError, retriesDone = 0))
        assertTrue(DownloadRetryPolicy.describeFailure(networkError, retriesDone = 3).contains("已重试 3 次"))
        assertEquals(
            "下载失败：校验不通过",
            DownloadRetryPolicy.describeFailure(DownloadValidationException("下载失败：校验不通过"), retriesDone = 0)
        )
    }
}
