package com.persona.ar.character.loader

import java.security.MessageDigest

/**
 * 模型包下载校验的纯逻辑，便于 JVM 单测（不依赖 Android / 网络）。
 */
object ModelPackVerifier {

    fun sha256Hex(bytes: ByteArray): String =
        MessageDigest.getInstance("SHA-256").digest(bytes)
            .joinToString("") { "%02x".format(it) }

    fun sha256Hex(digest: MessageDigest): String =
        digest.digest().joinToString("") { "%02x".format(it) }

    /** 断点续传的 Range 请求头；无临时文件（tmpBytes<=0）时返回 null 表示整文件下载 */
    fun rangeHeaderFor(tmpBytes: Long): String? =
        if (tmpBytes > 0L) "bytes=$tmpBytes-" else null

    /** 大小校验；expected 为 0 时视为不校验 */
    fun sizeMatches(actual: Long, expected: Long): Boolean =
        expected <= 0L || actual == expected

    /** 哈希校验；expected 为空时视为不校验（忽略大小写） */
    fun hashMatches(actualHex: String, expectedHex: String?): Boolean =
        expectedHex.isNullOrBlank() || actualHex.equals(expectedHex.trim(), ignoreCase = true)

    fun describeSizeMismatch(actual: Long, expected: Long): String =
        "下载失败：文件大小不符（实际 $actual 字节，期望 $expected 字节）"

    fun describeHashMismatch(actual: String, expected: String): String =
        "下载失败：校验不通过（实际 ${actual.take(12)}…，期望 ${expected.take(12)}…）"
}
