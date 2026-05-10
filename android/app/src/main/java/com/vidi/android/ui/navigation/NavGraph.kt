package com.vidi.android.ui.navigation

import androidx.compose.runtime.Composable
import androidx.navigation.compose.NavHost
import androidx.navigation.compose.composable
import androidx.navigation.compose.rememberNavController
import com.vidi.android.ui.screens.EnrollScreen
import com.vidi.android.ui.screens.StatusScreen

@Composable
fun NavGraph() {
    val navController = rememberNavController()

    // Always start at status screen to allow access to Easter Egg
    NavHost(navController = navController, startDestination = "status") {
        composable("status") {
            StatusScreen(
                onNavigateToEnroll = {
                    navController.navigate("enroll")
                }
            )
        }
        composable("enroll") {
            EnrollScreen(
                onEnrollSuccess = {
                    navController.navigate("status") {
                        popUpTo("enroll") { inclusive = true }
                    }
                }
            )
        }
    }
}
