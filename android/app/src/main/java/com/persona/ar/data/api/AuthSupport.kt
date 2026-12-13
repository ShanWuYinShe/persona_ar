package com.persona.ar.data.api

import okhttp3.Request
import java.net.URLEncoder

/** 鉴权头 / WebSocket token 查询参数的纯函数（可 JVM 单测）：
 * token 为空时不加任何头，避免未登录时发空 Authorization。 */
object AuthSupport {
    fun bearerValue(token: String?): String? =
        token?.trim()?.takeIf { it.isNotEmpty() }?.let { "Bearer $it" }

    /** 给请求加 Authorization 头；已有该头（例如业务层显式设置）时不覆盖。 */
    fun applyBearer(request: Request, token: String?): Request {
        val bearer = bearerValue(token) ?: return request
        if (request.header("Authorization") != null) return request
        return request.newBuilder().header("Authorization", bearer).build()
    }

    /** 给 WebSocket URL 追加 ?token=<jwt>（握手契约）；token 为空原样返回，
    * token 做 URL 编码避免 JWT 特殊字符破坏查询串。 */
    fun withTokenQuery(url: String, token: String?): String {
        val trimmed = token?.trim().orEmpty()
        if (trimmed.isEmpty()) return url
        val separator = if (url.contains("?")) "&" else "?"
        val encoded = runCatching { URLEncoder.encode(trimmed, "UTF-8") }.getOrDefault(trimmed)
        return "${url}${separator}token=${encoded}"
    }

    /** 解析聊天成功响应头 X-Balance-Fen（分），非法值返回 null。 */
    fun parseBalanceFenHeader(raw: String?): Long? = raw?.trim()?.toLongOrNull()
}
