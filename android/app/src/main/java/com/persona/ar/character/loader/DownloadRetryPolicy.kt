package com.persona.ar.character.loader

import java.io.IOException

/**
 * 下载校验失败（文件大小 / SHA-256 不符等内容类错误）。
 * 不是 [IOException]，因此自动重试策略不会重试它：内容已损坏（例如续传拼接错误）时
 * 重试只会重复消耗流量；抛错时临时文件已被删除，用户再次点下载将从头开始。
 */
class DownloadValidationException(message: String) : Exception(message)

/**
 * 运行时模型下载自动重试的纯策略（不依赖 Android / 网络，便于 JVM 单测）。
 *
 * 规则：仅网络类失败（[IOException]，含连接失败、读写超时、断连）允许重试；
 * 校验失败、HTTP 状态错误等非 IOException 一律不重试；超过 [MAX_RETRIES] 次不再重试。
 */
object DownloadRetryPolicy {

    /** 初次失败后最多再重试的次数（总尝试次数 = 1 + MAX_RETRIES = 4）。 */
    const val MAX_RETRIES = 3

    private const val BASE_DELAY_MS = 1000L

    /**
     * 是否应为本次失败安排一次重试。
     * @param attempt 第几次失败（初次失败为 1，其后依次递增），与退避档位一一对应。
     */
    fun shouldRetry(error: Throwable, attempt: Int): Boolean =
        error is IOException && attempt in 1..MAX_RETRIES

    /** 指数退避：第 attempt 次重试前的等待时长 = 1s × 2^(attempt-1)（1s / 2s / 4s …）。 */
    fun backoffDelayMs(attempt: Int): Long =
        BASE_DELAY_MS shl (attempt - 1).coerceAtLeast(0)

    /** 最终失败文案：实际执行过重试时追加「已重试 N 次」；从未重试则原样返回错误信息。 */
    fun describeFailure(error: Throwable, retriesDone: Int): String {
        val base = error.message ?: "下载失败"
        return if (retriesDone > 0) "$base（已重试 $retriesDone 次）" else base
    }
}
