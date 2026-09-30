import java.net.URI

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.jetbrains.kotlin.android)
    alias(libs.plugins.kotlin.serialization)
    alias(libs.plugins.google.services)
}

val vidiVersionName = providers.environmentVariable("VIDI_VERSION_NAME")
    .map { it.trim() }
    .filter { it.isNotEmpty() }
    .orElse("1.1.1")
val vidiVersionCode = providers.environmentVariable("VIDI_VERSION_CODE")
    .map { raw ->
        val normalized = raw.trim()
        val parsed = normalized.toIntOrNull()
        if (parsed == null || parsed <= 0) {
            throw GradleException(
                "VIDI_VERSION_CODE must be a positive decimal integer, got '$raw'",
            )
        }
        parsed
    }
    .orElse(1101)

val integrityProjectNumberRaw = providers.environmentVariable("PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER")
    .orNull
    ?.trim()
    .orEmpty()
val integrityProjectNumber = integrityProjectNumberRaw
    .takeIf { it.matches(Regex("[0-9]+")) }
    ?.toLongOrNull()
    ?.takeIf { it > 0 }
val playBundleRequested = gradle.startParameter.taskNames.any {
    it.substringAfterLast(':').let { taskName ->
        taskName.contains("bundle", ignoreCase = true) &&
            taskName.contains("release", ignoreCase = true)
    }
}

if (playBundleRequested && integrityProjectNumber == null) {
    throw GradleException(
        "Play AAB builds require PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER to contain " +
            "decimal digits for a positive Long",
    )
}

val productionApiBase = providers.environmentVariable("VIDI_API_BASE_URL")
    .map { it.trim().trimEnd('/') + "/" }
    .orElse("https://vidi.example.com/").get()
val passkeyOrigin = providers.environmentVariable("VIDI_PASSKEY_ORIGIN")
    .map { it.trim().trimEnd('/') }
    .filter { it.isNotEmpty() }
    .orElse("https://panel.example.com").get()
if (gradle.startParameter.taskNames.any { it.contains("release", ignoreCase = true) }) {
    val endpoint = try { URI(productionApiBase) } catch (_: Exception) { null }
    if (endpoint == null || endpoint.scheme != "https" || endpoint.host.isNullOrBlank() ||
        endpoint.host == "example.com" || endpoint.host.endsWith(".example.com") ||
        endpoint.rawUserInfo != null || endpoint.rawQuery != null || endpoint.rawFragment != null ||
        endpoint.path != "/") {
        throw GradleException("VIDI_API_BASE_URL must be an explicit HTTPS deployment origin for release builds")
    }
    val passkeyEndpoint = try { URI(passkeyOrigin) } catch (_: Exception) { null }
    if (passkeyEndpoint == null || passkeyEndpoint.scheme != "https" || passkeyEndpoint.host.isNullOrBlank() ||
        passkeyEndpoint.host == "example.com" || passkeyEndpoint.host.endsWith(".example.com") ||
        passkeyEndpoint.rawUserInfo != null || passkeyEndpoint.rawQuery != null || passkeyEndpoint.rawFragment != null ||
        passkeyEndpoint.path !in listOf("", "/")) {
        throw GradleException("VIDI_PASSKEY_ORIGIN must be an explicit HTTPS deployment origin for release builds")
    }
}

android {
    namespace = "com.vidi.android"
    compileSdk = 36

    defaultConfig {
        applicationId = "dev.ilgax.vidi"
        minSdk = 33
        targetSdk = 36
        versionCode = vidiVersionCode.get()
        versionName = vidiVersionName.get()
        val buildId = providers.environmentVariable("VIDI_BUILD_ID")
            .orElse(providers.environmentVariable("GITHUB_SHA")).orElse("local").get()
            .filter { it.isLetterOrDigit() || it in "._-" }.take(64)
        buildConfigField("String", "BUILD_ID", "\"$buildId\"")
        resValue(
            "string",
            "asset_statements",
            """[{"include":"$passkeyOrigin/.well-known/assetlinks.json"}]""",
        )

        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"
        vectorDrawables {
            useSupportLibrary = true
        }
        
        buildConfigField("String", "API_BASE_URL", "\"http://10.0.2.2:8000/\"")
        // Google Cloud project number for Play Integrity. Not a secret; it is
        // embedded in the public app. Absent when unset so local debug/CI
        // builds remain fully usable without Play Integrity configuration.
        buildConfigField(
            "String",
            "PLAY_INTEGRITY_CLOUD_PROJECT_NUMBER",
            "\"${integrityProjectNumber?.toString().orEmpty()}\"",
        )
    }

    val releaseKeystorePath = providers.environmentVariable("ANDROID_KEYSTORE_PATH").orNull
    val releaseKeystorePassword = providers.environmentVariable("ANDROID_KEYSTORE_PASSWORD").orNull
    val releaseKeyAlias = providers.environmentVariable("ANDROID_KEY_ALIAS").orNull
    val releaseKeyPassword = providers.environmentVariable("ANDROID_KEY_PASSWORD").orNull
    val releaseSigningValues = listOf(
        releaseKeystorePath,
        releaseKeystorePassword,
        releaseKeyAlias,
        releaseKeyPassword,
    )
    val releaseTaskRequested = gradle.startParameter.taskNames.any {
        it.contains("release", ignoreCase = true)
    }

    if (releaseTaskRequested && releaseSigningValues.any { it.isNullOrBlank() }) {
        throw GradleException(
            "Release signing requires ANDROID_KEYSTORE_PATH, ANDROID_KEYSTORE_PASSWORD, " +
                "ANDROID_KEY_ALIAS, and ANDROID_KEY_PASSWORD"
        )
    }

    signingConfigs {
        create("release") {
            if (releaseSigningValues.none { it.isNullOrBlank() }) {
                storeFile = file(releaseKeystorePath!!)
                storePassword = releaseKeystorePassword
                keyAlias = releaseKeyAlias
                keyPassword = releaseKeyPassword
            }
        }
    }

    buildTypes {
        release {
            signingConfig = signingConfigs.getByName("release")
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro"
            )
            buildConfigField("String", "API_BASE_URL", "\"$productionApiBase\"")
            
            // Disable PNG crunching which can fail in CI
            isCrunchPngs = false
        }
        debug {
            val isCi = System.getenv("CI") == "true"
            val baseUrl = if (isCi) "\"$productionApiBase\"" else "\"http://10.0.2.2:8000/\""
            buildConfigField("String", "API_BASE_URL", baseUrl)
        }
    }
    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_1_8
        targetCompatibility = JavaVersion.VERSION_1_8
    }
    kotlinOptions {
        jvmTarget = "1.8"
    }
    testOptions { unitTests.isIncludeAndroidResources = true }

    buildFeatures {
        compose = true
        buildConfig = true
    }
    composeOptions {
        kotlinCompilerExtensionVersion = "1.5.11"
    }
    packaging {
        resources {
            excludes += "/META-INF/{AL2.0,LGPL2.1}"
        }
    }
}

dependencies {
    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.lifecycle.runtime.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(platform(libs.androidx.compose.bom))
    implementation(libs.androidx.ui)
    implementation(libs.androidx.ui.graphics)
    implementation(libs.androidx.ui.tooling.preview)
    implementation(libs.androidx.material3)

    // Passkeys and roaming security keys (USB/NFC/BLE/hybrid) via Credential Manager.
    implementation("androidx.credentials:credentials:1.3.0")
    implementation("androidx.credentials:credentials-play-services-auth:1.3.0")

    // Networking
    implementation(libs.retrofit)
    implementation("com.squareup.retrofit2:converter-kotlinx-serialization:2.11.0")
    implementation(libs.okhttp.logging.interceptor)
    implementation(libs.kotlinx.serialization.json)

    // DataStore & WorkManager
    implementation(libs.androidx.datastore.preferences)
    implementation(libs.androidx.work.runtime.ktx)

    // Camera & Barcode
    implementation(libs.androidx.camera.camera2)
    implementation(libs.androidx.camera.lifecycle)
    implementation(libs.androidx.camera.view)
    implementation(libs.play.services.mlkit.barcode.scanning)

    // Navigation
    implementation(libs.androidx.navigation.compose)

    // Firebase
    implementation(platform(libs.firebase.bom))
    implementation(libs.firebase.messaging)

    // Play Integrity (Standard)
    implementation(libs.play.integrity)

    // Google Play in-app updates (partitioned libraries; no monolithic Play Core)
    implementation(libs.play.app.update)
    implementation(libs.play.app.update.ktx)
    
    // Image Loading
    implementation(libs.coil.compose)

    // DNS Parsing
    implementation(libs.dnsjava)
    // Public-suffix-aware registrable-domain normalization for conservative
    // browser-aware DNS classification.
    implementation(libs.guava.android)

    testImplementation(libs.junit)
    testImplementation("org.robolectric:robolectric:4.14.1")
    androidTestImplementation(libs.androidx.junit)
    androidTestImplementation(libs.androidx.espresso.core)
    androidTestImplementation(platform(libs.androidx.compose.bom))
    androidTestImplementation(libs.androidx.ui.test.junit4)
    debugImplementation(libs.androidx.ui.tooling)
    debugImplementation(libs.androidx.ui.test.manifest)
}
