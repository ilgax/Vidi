package com.vidi.android.ui.navigation

import androidx.compose.runtime.Composable
import androidx.compose.runtime.collectAsState
import androidx.compose.runtime.getValue
import androidx.compose.ui.platform.LocalContext
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.rememberNavController
import com.vidi.android.data.local.DeviceStore
import com.vidi.android.ui.screens.EnrollScreen
import com.vidi.android.ui.screens.StatusScreen

@Composable
fun NavGraph() {
    val navController = rememberNavController()
    val context = LocalContext.current
    val deviceStore = DeviceStore(context)
    val deviceId by deviceStore.deviceIdFlow.collectAsState(initial = null)

    // Wait until deviceId is loaded (it might be null initially before reading from disk)
    // Actually, initial=null is fine, it will compose. If empty, go to enroll.
    val startDestination = if (deviceId.isNullOrEmpty()) "enroll" else "status"

    NavHost(navController = navController, startDestination = startDestination) {
        composable("enroll") {
            EnrollScreen(
                onEnrollSuccess = {
                    navController.navigate("status") {
                        popUpTo("enroll") { inclusive = true }
                    }
                }
            )
        }
        composable("status") {
            StatusScreen(
                onUnenroll = {
                    navController.navigate("enroll") {
                        popUpTo("status") { inclusive = true }
                    }
                }
            )
        }
    }
}
