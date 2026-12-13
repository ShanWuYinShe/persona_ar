package com.persona.ar.data.api

import com.google.gson.Gson
import com.google.gson.JsonParser
import com.persona.ar.data.space.SpaceCalibrateRequest
import com.persona.ar.data.space.SpaceCalibrateResponse
import com.persona.ar.data.space.SpaceCreateRequest
import com.persona.ar.data.space.SpaceJoinRequest
import com.persona.ar.data.space.SpaceSessionResponse
import com.persona.ar.data.space.SpaceSnapshot
import okhttp3.OkHttpClient
import okhttp3.logging.HttpLoggingInterceptor
import retrofit2.Response
import retrofit2.Retrofit
import retrofit2.converter.gson.GsonConverterFactory
import retrofit2.http.Body
import retrofit2.http.GET
import retrofit2.http.POST
import retrofit2.http.Path
import retrofit2.http.Query
import java.util.concurrent.TimeUnit

/**
 * 共享空间 REST 接口（契约 1.2 / 2.3）。
 * 日期时间一律使用毫秒时间戳（Long）。
 */
interface SpaceApiService {

    @POST("api/v1/space/rooms")
    suspend fun createRoom(@Body req: SpaceCreateRequest): Response<SpaceSessionResponse>

    @POST("api/v1/space/rooms/join")
    suspend fun joinRoom(@Body req: SpaceJoinRequest): Response<SpaceSessionResponse>

    @POST("api/v1/space/rooms/{roomId}/leave")
    suspend fun leaveRoom(
        @Path("roomId") roomId: String,
        @Body req: Map<String, String>
    ): Response<Map<String, Any>>

    @GET("api/v1/space/rooms/{roomId}")
    suspend fun getRoom(
        @Path("roomId") roomId: String,
        @Query("self_id") selfId: String
    ): Response<SpaceSnapshot>

    @POST("api/v1/space/rooms/{roomId}/calibrate")
    suspend fun calibrate(
        @Path("roomId") roomId: String,
        @Body req: SpaceCalibrateRequest
    ): Response<SpaceCalibrateResponse>
}

/**
 * 共享空间 Retrofit 单例工厂。
 *
 * 与 [ApiClient] 解耦（避免改动 ApiClient.kt）：baseUrl 始终取 [ApiClient.baseUrl]，
 * 一旦服务器地址被修改（设置页），下次获取 service 时自动重建 Retrofit。
 */
object SpaceApi {

    private val gson = Gson()

    private val okHttpClient = OkHttpClient.Builder()
        .addInterceptor(ApiClient.authInterceptor)
        .addInterceptor(HttpLoggingInterceptor().apply { level = HttpLoggingInterceptor.Level.BASIC })
        .connectTimeout(5, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .writeTimeout(15, TimeUnit.SECONDS)
        .build()

    private var cachedBaseUrl: String = ""
    private var cachedService: SpaceApiService? = null

    /** 获取共享空间接口；[ApiClient.baseUrl] 变化时自动重建 */
    @Synchronized
    fun service(): SpaceApiService {
        val baseUrl = ApiClient.baseUrl
        val existing = cachedService
        if (existing != null && cachedBaseUrl == baseUrl) return existing
        val created = Retrofit.Builder()
            .baseUrl(baseUrl)
            .client(okHttpClient)
            .addConverterFactory(GsonConverterFactory.create(gson))
            .build()
            .create(SpaceApiService::class.java)
        cachedBaseUrl = baseUrl
        cachedService = created
        return created
    }
}

/** 共享空间接口异常：message 优先使用服务端返回的 {"detail":"..."} 文案 */
class SpaceApiException(message: String) : Exception(message)

/**
 * 取响应体；HTTP 非 2xx 或空 body 时抛出 [SpaceApiException]。
 * 用法：`SpaceApi.service().createRoom(req).spaceBodyOrThrow()`
 */
fun <T> Response<T>.spaceBodyOrThrow(): T {
    if (isSuccessful) {
        return body() ?: throw SpaceApiException("服务器返回了空数据")
    }
    throw SpaceApiException(parseSpaceErrorDetail(errorBody()?.string(), code()))
}

/** 从错误响应里尽量提取 detail 文案；解析失败时回退到原始文本 */
internal fun parseSpaceErrorDetail(raw: String?, httpCode: Int): String {
    if (raw.isNullOrBlank()) return "共享空间服务异常（HTTP ${httpCode}）"
    val detail = runCatching {
        val element = JsonParser.parseString(raw)
        if (element.isJsonObject) {
            val field = element.asJsonObject.get("detail")
            if (field != null && !field.isJsonNull) field.asString else null
        } else {
            null
        }
    }.getOrNull()
    return detail?.takeIf { it.isNotBlank() } ?: raw
}
