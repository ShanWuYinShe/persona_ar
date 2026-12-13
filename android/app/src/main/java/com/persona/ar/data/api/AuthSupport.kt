package com.persona.ar.data.api

import okhttp3.Request

/** 鉴权头纯函数（可 JVM 单测）：
 * token 为空时不加任何头，避免未登录时发空 Authorization；
 * WebSocket 令牌只走握手请求头、绝不拼进 URL query（query 会进 nginx 访问日志）。 */
object AuthSupport {
    fun bearerValue(token: String?): String? =
        token?.trim()?.takeIf { it.isNotEmpty() }?.let { "Bearer $it" }

    /** 给请求加 Authorization 头；已有该头（例如业务层显式设置）时不覆盖。 */
    fun applyBearer(request: Request, token: String?): Request {
        val bearer = bearerValue(token) ?: return request
        if (request.header("Authorization") != null) return request
        return request.newBuilder().header("Authorization", bearer).build()
    }

    /** 构造 WebSocket 握手请求：URL 原样（不带 token），令牌放 Authorization 请求头。
     * token 为空时不加头（未登录连接由服务端以 4401 拒绝并在 UI 提示）。 */
    fun wsHandshakeRequest(url: String, token: String?): Request {
        val builder = Request.Builder().url(url)
        bearerValue(token)?.let { builder.header("Authorization", it) }
        return builder.build()
    }

    /** 解析聊天成功响应头 X-Balance-Fen（分），非法值返回 null。 */
    fun parseBalanceFenHeader(raw: String?): Long? = raw?.trim()?.toLongOrNull()
}
