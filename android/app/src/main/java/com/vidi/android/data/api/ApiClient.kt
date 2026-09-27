package com.vidi.android.data.api

import com.vidi.android.BuildConfig
import com.vidi.android.data.local.DeviceStore
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.launch
import kotlinx.coroutines.flow.first
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.Json
import okhttp3.Interceptor
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.logging.HttpLoggingInterceptor
import retrofit2.Retrofit
import retrofit2.converter.kotlinx.serialization.asConverterFactory

object ApiClient {
    private lateinit var deviceStore: DeviceStore
    private val scope = CoroutineScope(Dispatchers.IO + SupervisorJob())

    @Volatile
    private var cachedDeviceId: String? = null

    fun init(store: DeviceStore) {
        deviceStore = store
        scope.launch {
            deviceStore.deviceIdFlow.collect { id ->
                cachedDeviceId = id
            }
        }
    }

    fun updateDeviceId(deviceId: String?) {
        cachedDeviceId = deviceId
    }

    private fun syncCachedDeviceId(): String? {
        val cached = cachedDeviceId
        if (!cached.isNullOrEmpty()) return cached
        return try {
            if (!::deviceStore.isInitialized) return null
            val stored = runBlocking {
                deviceStore.deviceIdFlow.first()
            }
            if (!stored.isNullOrEmpty()) {
                cachedDeviceId = stored
            }
            stored
        } catch (e: Exception) {
            null
        }
    }

    internal fun applyDeviceAuthentication(request: Request): Request {
        val requestBuilder = request.newBuilder()
        // Request-scoped identity always wins: telemetry batches bind to the
        // exact enrollment that produced them and must never be silently
        // re-authenticated as a later enrollment from the mutable global cache.
        if (request.header("X-Device-ID") != null) {
            return request
        }
        val deviceId = syncCachedDeviceId()
        if (!deviceId.isNullOrEmpty()) {
            requestBuilder.header("X-Device-ID", deviceId)
        }
        return requestBuilder.build()
    }

    private val json = Json {
        ignoreUnknownKeys = true
        encodeDefaults = true
    }

    private val authInterceptor = Interceptor { chain ->
        chain.proceed(applyDeviceAuthentication(chain.request()))
    }

    private val loggingInterceptor = HttpLoggingInterceptor().apply {
        level = if (BuildConfig.DEBUG) HttpLoggingInterceptor.Level.HEADERS else HttpLoggingInterceptor.Level.NONE
        redactHeader("X-Device-ID")
        redactHeader("X-Dev-Portal-Session")
    }

    val okHttpClient = OkHttpClient.Builder()
        .addInterceptor(authInterceptor)
        .addInterceptor(loggingInterceptor)
        .build()

    // Dedicated client for the DNS-over-HTTPS tunnel path. Tight timeouts keep
    // DNS resolution fast while the shared client keeps permissive defaults for
    // checkins/uploads. A new connection is reused by OkHttp's pool.
    val dnsDoHClient = OkHttpClient.Builder()
        .connectTimeout(3, java.util.concurrent.TimeUnit.SECONDS)
        .readTimeout(4, java.util.concurrent.TimeUnit.SECONDS)
        .callTimeout(5, java.util.concurrent.TimeUnit.SECONDS)
        .retryOnConnectionFailure(true)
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
