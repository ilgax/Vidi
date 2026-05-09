package com.vidi.android

import android.app.Application
import com.vidi.android.data.api.ApiClient
import com.vidi.android.data.local.DeviceStore

class VidiApp : Application() {
    override fun onCreate() {
        super.onCreate()
        
        val deviceStore = DeviceStore(this)
        ApiClient.init(deviceStore)
    }
}
