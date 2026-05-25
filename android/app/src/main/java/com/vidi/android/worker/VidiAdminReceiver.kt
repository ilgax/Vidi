package com.vidi.android.worker

import android.app.admin.DeviceAdminReceiver
import android.content.Context
import android.content.Intent
import com.vidi.android.R

class VidiAdminReceiver : DeviceAdminReceiver() {
    override fun onDisableRequested(context: Context, intent: Intent): CharSequence {
        return context.getString(R.string.device_admin_disable_warning)
    }
}
