package com.vidi.android.worker

import android.app.admin.DeviceAdminReceiver
import android.content.Context
import android.content.Intent

class VidiAdminReceiver : DeviceAdminReceiver() {
    override fun onDisableRequested(context: Context, intent: Intent): CharSequence {
        return "Contact your teacher before removing this app"
    }
}
