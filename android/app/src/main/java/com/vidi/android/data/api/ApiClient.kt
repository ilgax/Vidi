package com.vidi.android.data.api

import retrofit2.converter.kotlinx.serialization.asConverterFactory
import com.vidi.android.BuildConfig
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import okhttp3.Interceptor
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.logging.HttpLoggingInterceptor
import retrofit2.Retrofit

object ApiClient {
    private lateinit var deviceStore: DeviceStore

    fun init(store: DeviceStore) {
        deviceStore = store
    }

    private val json = Json { 
        ignoreUnknownKeys = true
        encodeDefaults = true
    }

    private val authInterceptor = Interceptor { chain ->
        val requestBuilder = chain.request().newBuilder()
        if (this::deviceStore.isInitialized) {
            val deviceId = runBlocking { deviceStore.deviceIdFlow.first() }
            if (!deviceId.isNullOrEmpty()) {
                requestBuilder.addHeader("X-Device-ID", deviceId)
            }
        }
        chain.proceed(requestBuilder.build())
    }

    private val loggingInterceptor = HttpLoggingInterceptor().apply {
        level = if (BuildConfig.DEBUG) HttpLoggingInterceptor.Level.BODY else HttpLoggingInterceptor.Level.NONE
    }

    val okHttpClient = OkHttpClient.Builder()
        .addInterceptor(authInterceptor)
        .addInterceptor(loggingInterceptor)
        .build()

    val api: VidiApi by lazy {
        Retrofit.Builder()
            .baseUrl(BuildConfig.API_BASE_URL)
            .client(okHttpClient)
            .addConverterFactory(json.asConverterFactory("application/json".toMediaType()))
            .build()
            .create(VidiApi::class.java)
    }
}
