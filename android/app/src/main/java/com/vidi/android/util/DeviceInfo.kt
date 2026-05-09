package com.vidi.android.util

import android.annotation.SuppressLint
import android.content.Context
import android.os.Build
import android.provider.Settings

object DeviceInfo {
    @SuppressLint("HardwareIds")
    fun getUdid(context: Context): String {
        return Settings.Secure.getString(context.contentResolver, Settings.Secure.ANDROID_ID)
            ?: "unknown_android_id"
    }

    val model: String
        get() = "${Build.MANUFACTURER} ${Build.MODEL}"

    val osVersion: String
        get() = Build.VERSION.RELEASE
        
    val deviceName: String
        get() = "${Build.MANUFACTURER} Device"
}
