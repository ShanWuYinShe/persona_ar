package com.persona.ar.data.api

import com.persona.ar.data.model.AnnouncementsResponse
import com.persona.ar.data.model.AuthCredentialsRequest
import com.persona.ar.data.model.AuthMeResponse
import com.persona.ar.data.model.AuthTokenResponse
import com.persona.ar.data.model.AsrConfigRequest
import com.persona.ar.data.model.AsrResponse
import com.persona.ar.data.model.ChatRequest
import com.persona.ar.data.model.ChatResponse
import com.persona.ar.data.model.CreateMemoryRequest
import com.persona.ar.data.model.EmotionType
import com.persona.ar.data.model.MemoryItem
import com.persona.ar.data.model.PersonaModelManifest
import com.persona.ar.data.model.PersonaStatus
import com.persona.ar.data.model.CreatePayOrderRequest
import com.persona.ar.data.model.CreatePayOrderResponse
import com.persona.ar.data.model.ChangePasswordRequest
import com.persona.ar.data.model.CheckinResponse
import com.google.gson.JsonElement
import com.persona.ar.data.model.DeleteAccountRequest
import com.persona.ar.data.model.LedgerResponse
import com.persona.ar.data.model.MembershipPurchaseRequest
import com.persona.ar.data.model.MembershipPurchaseResponse
import com.persona.ar.data.model.MembershipResponse
import com.persona.ar.data.model.LogoutResponse
import com.persona.ar.data.model.PayOrderResponse
import com.persona.ar.data.model.PayProvidersResponse
import com.persona.ar.data.model.RegisterRequest
import com.persona.ar.data.model.RedeemRequest
import com.persona.ar.data.model.RedeemResponse
import com.persona.ar.data.model.ServerHealthResponse
import com.persona.ar.data.model.ServiceTestResponse
import com.persona.ar.data.model.TouchRequest
import com.persona.ar.data.model.TouchResponse
import com.persona.ar.data.model.VisionInteractRequest
import com.persona.ar.data.model.VoiceInteractRequest
import okhttp3.MultipartBody
import retrofit2.Response
import retrofit2.http.Body
import retrofit2.http.DELETE
import retrofit2.http.GET
import retrofit2.http.Multipart
import retrofit2.http.POST
import retrofit2.http.Part
import retrofit2.http.Path
import retrofit2.http.HTTP
import retrofit2.http.Query

interface PersonaApiService {

    @POST("api/v1/auth/register")
    suspend fun register(
        @Body request: RegisterRequest
    ): Response<AuthTokenResponse>

    @POST("api/v1/auth/login")
    suspend fun login(
        @Body request: AuthCredentialsRequest
    ): Response<AuthTokenResponse>

    @GET("api/v1/auth/me")
    suspend fun authMe(): Response<AuthMeResponse>

    /** 当前生效的运营公告（公开接口）。 */
    @GET("api/v1/announcements")
    suspend fun announcements(): Response<AnnouncementsResponse>

    /** 修改密码：成功返回新 token，旧 token 同时失效，客户端须用返回 token 续期。 */
    @POST("api/v1/auth/password")
    suspend fun changePassword(
        @Body request: ChangePasswordRequest
    ): Response<AuthTokenResponse>

    /** 退出登录：通知服务端吊销令牌，客户端随后清本地 token。 */
    @POST("api/v1/auth/logout")
    suspend fun logout(): Response<LogoutResponse>

    /** 每日签到：成功返回奖励与新余额；今日已签返回 409 already_checked_in。 */
    @POST("api/v1/auth/checkin")
    suspend fun checkin(): Response<CheckinResponse>

    /** 导出本人账号数据 JSON（账号资料、会员、签到与账单流水）。 */
    @GET("api/v1/auth/export")
    suspend fun exportAccount(): Response<JsonElement>

    /** 注销账号（密码确认）；余额不为 0 或会员有效期内且未确认放弃时返回 409。 */
    @HTTP(method = "DELETE", path = "api/v1/auth/account", hasBody = true)
    suspend fun deleteAccount(
        @Body request: DeleteAccountRequest
    ): Response<LogoutResponse>

    /** 会员状态与可购套餐。 */
    @GET("api/v1/membership")
    suspend fun membership(): Response<MembershipResponse>

    /** 余额购买/续费会员；余额不足返回 402 insufficient_balance。 */
    @POST("api/v1/membership/purchase")
    suspend fun purchaseMembership(
        @Body request: MembershipPurchaseRequest
    ): Response<MembershipPurchaseResponse>

    /** 本人账单流水：倒序、before 游标翻页、type=all 表示全部类型。 */
    @GET("api/v1/billing/ledger")
    suspend fun ledger(
        @Query("limit") limit: Int = 50,
        @Query("before") before: String? = null,
        @Query("type") type: String = "all"
    ): Response<LedgerResponse>

    @POST("api/v1/auth/redeem")
    suspend fun redeem(
        @Body request: RedeemRequest
    ): Response<RedeemResponse>

    @GET("api/v1/pay/providers")
    suspend fun payProviders(): Response<PayProvidersResponse>

    @POST("api/v1/pay/orders")
    suspend fun createPayOrder(
        @Body request: CreatePayOrderRequest
    ): Response<CreatePayOrderResponse>

    @GET("api/v1/pay/orders/{orderId}")
    suspend fun payOrder(
        @Path("orderId") orderId: String
    ): Response<PayOrderResponse>


    @POST("api/v1/chat/interact")
    suspend fun chatInteract(
        @Body request: ChatRequest
    ): Response<ChatResponse>

    @POST("api/v1/voice/interact")
    suspend fun voiceInteract(
        @Body request: VoiceInteractRequest
    ): Response<ChatResponse>

    @POST("api/v1/vision/interact")
    suspend fun visionInteract(
        @Body request: VisionInteractRequest
    ): Response<ChatResponse>

    @POST("api/v1/persona/touch")
    suspend fun personaTouch(
        @Body request: TouchRequest
    ): Response<TouchResponse>

    @GET("healthz")
    suspend fun healthCheck(): Response<ServerHealthResponse>

    @GET("api/v1/persona/status")
    suspend fun getPersonaStatus(
        @Query("user_id") userId: String = "user_default",
        @Query("persona_id") personaId: String? = null
    ): Response<PersonaStatus>

    @GET("api/v1/store/models")
    suspend fun getStoreModels(): Response<List<PersonaModelManifest>>

    @GET("api/v1/persona/memories")
    suspend fun getMemories(
        @Query("user_id") userId: String = "user_default",
        @Query("persona_id") personaId: String? = null
    ): Response<List<MemoryItem>>

    @POST("api/v1/persona/memories")
    suspend fun createMemory(
        @Body request: CreateMemoryRequest
    ): Response<MemoryItem>

    @DELETE("api/v1/persona/memories/{id}")
    suspend fun deleteMemory(
        @Path("id") id: String,
        @Query("user_id") userId: String = "user_default"
    ): Response<Map<String, Any>>

    @POST("api/v1/persona/switch")
    suspend fun switchPersona(
        @Body request: Map<String, String>
    ): Response<Map<String, Any>>

    @POST("api/v1/persona/reset")
    suspend fun resetPersona(
        @Query("user_id") userId: String = "user_default"
    ): Response<Map<String, String>>

    @Multipart
    @POST("api/v1/asr/transcribe")
    suspend fun transcribeAudio(
        @Part file: MultipartBody.Part
    ): Response<AsrResponse>

    @POST("api/v1/asr/config")
    suspend fun updateAsrConfig(
        @Body request: AsrConfigRequest
    ): Response<Map<String, Any>>

    @POST("api/v1/asr/test")
    suspend fun testASRConnection(): Response<ServiceTestResponse>
}
