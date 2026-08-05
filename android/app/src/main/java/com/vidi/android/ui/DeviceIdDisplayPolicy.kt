package com.vidi.android.ui

internal object DeviceIdDisplayPolicy {
    private const val PREFIX_LENGTH = 12
    private const val SUFFIX_LENGTH = 8

    fun compact(deviceId: String): String {
        if (deviceId.length <= PREFIX_LENGTH + SUFFIX_LENGTH) {
            return deviceId
        }
        return "${deviceId.take(PREFIX_LENGTH)}...${deviceId.takeLast(SUFFIX_LENGTH)}"
    }
}
