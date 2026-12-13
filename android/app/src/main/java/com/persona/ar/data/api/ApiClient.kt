package com.persona.ar.data.api

import com.persona.ar.data.preferences.PersonaSettingsCodec
import okhttp3.Interceptor
import okhttp3.OkHttpClient
import okhttp3.logging.HttpLoggingInterceptor
import retrofit2.Retrofit
import retrofit2.converter.gson.GsonConverterFactory
import java.util.concurrent.TimeUnit

object ApiClient {
    // 默认针对模拟器使用 10.0.2.2，真机可切换为局域网 IP 例如 http://192.168.1.100:8000/
    var baseUrl: String = "http://10.0.2.2:8000/"
        set(value) {
            val formatted = PersonaSettingsCodec.normalizeServerUrl(value)
            if (field == formatted) return
            field = formatted
            rebuildRetrofit(formatted)
        }

    // 登录令牌（JWT）：设置快照恢复/登录成功时写入，退出时清空；拦截器每次请求实时读取，变化无需重建 Retrofit。本机 LLM 直连不走此客户端。
    @Volatile
    var authToken: String = ""

    internal val authInterceptor = Interceptor { chain ->
        chain.proceed(AuthSupport.applyBearer(chain.request(), authToken))
    }

    private val loggingInterceptor = HttpLoggingInterceptor().apply {
        level = HttpLoggingInterceptor.Level.BASIC
    }

    private val okHttpClient = OkHttpClient.Builder()
        .addInterceptor(authInterceptor)
        .addInterceptor(loggingInterceptor)
        .connectTimeout(5, TimeUnit.SECONDS)
        .readTimeout(30, TimeUnit.SECONDS)
        .writeTimeout(15, TimeUnit.SECONDS)
        .build()

    private var retrofit: Retrofit = Retrofit.Builder()
        .baseUrl(baseUrl)
        .client(okHttpClient)
        .addConverterFactory(GsonConverterFactory.create())
        .build()

    @Volatile
    var service: PersonaApiService = retrofit.create(PersonaApiService::class.java)
        private set

    fun createTransientService(targetUrl: String): PersonaApiService {
        val normalized = PersonaSettingsCodec.normalizeServerUrl(targetUrl)
        val probeClient = okHttpClient.newBuilder()
            .connectTimeout(4, TimeUnit.SECONDS)
            .readTimeout(10, TimeUnit.SECONDS)
            .build()
        return Retrofit.Builder()
            .baseUrl(normalized)
            .client(probeClient)
            .addConverterFactory(GsonConverterFactory.create())
            .build()
            .create(PersonaApiService::class.java)
    }

    private fun rebuildRetrofit(newUrl: String) {
        retrofit = Retrofit.Builder()
            .baseUrl(newUrl)
            .client(okHttpClient)
            .addConverterFactory(GsonConverterFactory.create())
            .build()
        service = retrofit.create(PersonaApiService::class.java)
    }
}
