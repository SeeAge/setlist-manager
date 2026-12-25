plugins {
    id("com.android.application")
    id("org.jetbrains.kotlin.plugin.compose")
}

// "v1.2.3" of a release (.github/workflows/android.yml) becomes version 1.2.3 with the code 10203, so that every release is an update.
val tag = Regex("""v(\d+)\.(\d+)\.(\d+)(-.+)?""").matchEntire(System.getenv("SV_ANDROID_VERSION").orEmpty())?.groupValues

android {
    namespace = "io.github.seeage.setlistmanager"
    compileSdk { version = release(37) { minorApiLevel = 1 } }
    defaultConfig {
        applicationId = "io.github.seeage.setlistmanager"
        minSdk = 26
        targetSdk = 36
        versionCode = tag?.let { it[1].toInt() * 10_000 + it[2].toInt() * 100 + it[3].toInt() } ?: 2
        versionName = tag?.let { it[0].drop(1) } ?: "0.2"
    }
    // Updates need the same key every time, so it comes from outside (see docs/android.md).
    val keystore = System.getenv("SV_ANDROID_KEYSTORE")
    if (keystore != null) {
        signingConfigs.create("release") {
            storeFile = file(keystore)
            storePassword = System.getenv("SV_ANDROID_KEYSTORE_PASSWORD")
            keyAlias = "setlist-manager"
            keyPassword = System.getenv("SV_ANDROID_KEYSTORE_PASSWORD")
        }
    }
    buildTypes {
        release {
            if (keystore != null) signingConfig = signingConfigs.getByName("release")
        }
    }
    buildFeatures { compose = true }
    testOptions.unitTests {
        isIncludeAndroidResources = true
        all {
            it.maxParallelForks = 3
            // Robolectric loads the simulated Android itself, from the same mirror as in settings.gradle.kts.
            it.systemProperty("robolectric.dependency.repo.url", "https://maven-central.storage-download.googleapis.com/maven2")
        }
    }
}

dependencies {
    val media3 = "1.11.2"
    implementation("androidx.media3:media3-exoplayer:$media3")
    implementation("androidx.media3:media3-session:$media3")
    implementation(platform("androidx.compose:compose-bom:2026.12.00"))
    implementation("androidx.compose.ui:ui")
    implementation("androidx.compose.material3:material3")
    implementation("androidx.activity:activity-compose:1.13.1")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-android:1.11.0")
    implementation("org.jetbrains.kotlinx:kotlinx-coroutines-guava:1.11.0")

    testImplementation("junit:junit:4.13.2")
    testImplementation("org.robolectric:robolectric:4.18.1")
    testImplementation("androidx.media3:media3-test-utils-robolectric:$media3")
    testImplementation(platform("androidx.compose:compose-bom:2026.12.00"))
    testImplementation("androidx.compose.ui:ui-test-junit4")
    testImplementation("com.squareup.okhttp3:mockwebserver:4.12.0")
    debugImplementation("androidx.compose.ui:ui-test-manifest")
}
