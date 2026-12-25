import java.io.File
import java.io.StringReader
import java.util.Properties
import org.gradle.api.DefaultTask
import org.gradle.api.file.Directory
import org.gradle.api.file.DirectoryProperty
import org.gradle.api.provider.Property
import org.gradle.api.provider.Provider
import org.gradle.api.tasks.CacheableTask
import org.gradle.api.tasks.Input
import org.gradle.api.tasks.InputDirectory
import org.gradle.api.tasks.OutputDirectory
import org.gradle.api.tasks.PathSensitive
import org.gradle.api.tasks.PathSensitivity
import org.gradle.api.tasks.Sync
import org.gradle.api.tasks.TaskAction
import org.gradle.api.tasks.testing.Test
import org.gradle.process.CommandLineArgumentProvider

plugins {
    alias(libs.plugins.android.application)
    alias(libs.plugins.kotlin.compose)
    alias(libs.plugins.kotlin.serialization)
}

@CacheableTask
abstract class GenerateGitCommitAssetTask : DefaultTask() {
    @get:Input
    abstract val gitCommit: Property<String>

    @get:OutputDirectory
    abstract val outputDir: DirectoryProperty

    @TaskAction
    fun generate() {
        val commit = gitCommit.get()
            .trim()
            .filter { it.isLetterOrDigit() }
            .take(8)
        val outFile = File(outputDir.get().asFile, "pebble-git-commit.txt")
        outFile.parentFile.mkdirs()
        if (!outFile.exists() || outFile.readText() != commit) {
            outFile.writeText(commit)
        }
    }
}

val versionPropsText = providers.fileContents(
    rootProject.layout.projectDirectory.file("version.properties")
).asText.orNull ?: error("Missing apps/android/version.properties; run scripts/version.py sync")
val versionProps = Properties().apply { load(StringReader(versionPropsText)) }
val appVersionName = versionProps.getProperty("VERSION_NAME")?.trim()?.takeIf { it.isNotEmpty() }
    ?: error("Missing VERSION_NAME in apps/android/version.properties")
val appVersionCode = versionProps.getProperty("VERSION_CODE")?.trim()?.toIntOrNull()
    ?: error("Invalid VERSION_CODE in apps/android/version.properties")

android {
    namespace = "ai.pebble.android"
    compileSdk {
        version = release(37) {
            minorApiLevel = 2
        }
    }

    defaultConfig {
        applicationId = "ai.pebble.android"
        minSdk = 26
        targetSdk = 36
        versionCode = appVersionCode
        versionName = appVersionName
        testInstrumentationRunner = "androidx.test.runner.AndroidJUnitRunner"

        val abiProp = providers.gradleProperty("pebble.abis").orNull
        ndk {
            abiFilters += if (abiProp.isNullOrBlank()) {
                listOf("arm64-v8a", "x86_64")
            } else {
                abiProp.split(",").map { it.trim() }.filter { it.isNotEmpty() }
            }
        }
    }

    val releaseKeystorePath = providers.environmentVariable("PEBBLE_KEYSTORE_PATH").orNull?.trim()
    val releaseKeystorePassword = providers.environmentVariable("PEBBLE_KEYSTORE_PASSWORD").orNull
    val releaseKeyAlias = providers.environmentVariable("PEBBLE_KEY_ALIAS").orNull
    val releaseKeyPassword = providers.environmentVariable("PEBBLE_KEY_PASSWORD").orNull

    signingConfigs {
        if (!releaseKeystorePath.isNullOrBlank()) {
            create("release") {
                storeFile = file(releaseKeystorePath)
                storePassword = releaseKeystorePassword
                keyAlias = releaseKeyAlias
                keyPassword = releaseKeyPassword
            }
        }
    }

    buildTypes {
        debug {
            applicationIdSuffix = ".debug"
            versionNameSuffix = "-debug"
            isCrunchPngs = false
            vcsInfo {
                include = false
            }
        }
        release {
            isMinifyEnabled = true
            isShrinkResources = true
            proguardFiles(
                getDefaultProguardFile("proguard-android-optimize.txt"),
                "proguard-rules.pro"
            )
            signingConfig = if (!releaseKeystorePath.isNullOrBlank()) {
                signingConfigs.getByName("release")
            } else {
                signingConfigs.getByName("debug")
            }
        }
        create("fastRelease") {
            isMinifyEnabled = false
            isShrinkResources = false
            isDebuggable = false
            isCrunchPngs = false
            vcsInfo {
                include = false
            }
            matchingFallbacks += listOf("release")
            signingConfig = if (!releaseKeystorePath.isNullOrBlank()) {
                signingConfigs.getByName("release")
            } else {
                signingConfigs.getByName("debug")
            }
        }
    }

    compileOptions {
        sourceCompatibility = JavaVersion.VERSION_17
        targetCompatibility = JavaVersion.VERSION_17
    }

    buildFeatures {
        compose = true
        buildConfig = true
        aidl = false
        shaders = false
        resValues = false
    }

    lint {
        checkReleaseBuilds = false
    }

    packaging {
        jniLibs {
            useLegacyPackaging = false
        }
        resources {
            excludes += "/META-INF/{AL2.0,LGPL2.1}"
        }
    }

    testOptions {
        unitTests.isReturnDefaultValues = true
        unitTests.isIncludeAndroidResources = true
    }
}

composeCompiler {
    stabilityConfigurationFiles.add(layout.projectDirectory.file("compose-stability.conf"))
}

val repoRootDirPath = rootProject.projectDir.parentFile.parentFile.absolutePath
val resolvedGitCommit = providers.environmentVariable("PEBBLE_GIT_COMMIT")
    .map { it.trim() }
    .filter { it.isNotEmpty() && it != "unknown" }
    .orElse(
        providers.exec {
            commandLine("git", "-C", repoRootDirPath, "rev-parse", "--short=8", "HEAD")
            isIgnoreExitValue = true
        }.standardOutput.asText.map { it.trim() }
    )
    .map { it.filter { ch -> ch.isLetterOrDigit() }.take(8) }
    .orElse("")

androidComponents {
    onVariants { variant ->
        val capName = variant.name.replaceFirstChar { it.uppercase() }
        val genTask = tasks.register<GenerateGitCommitAssetTask>("generate${capName}GitCommitAsset") {
            gitCommit.set(resolvedGitCommit)
        }
        variant.sources.assets?.addGeneratedSourceDirectory(
            genTask,
            GenerateGitCommitAssetTask::outputDir,
        )
    }
}

class RobolectricOfflineArgsProvider(
    @get:InputDirectory
    @get:PathSensitive(PathSensitivity.NAME_ONLY)
    val sdkDir: Provider<Directory>,
) : CommandLineArgumentProvider {
    override fun asArguments(): Iterable<String> = listOf(
        "-Drobolectric.offline=true",
        "-Drobolectric.dependency.dir=${sdkDir.get().asFile.absolutePath}",
    )
}

val robolectricSdkConfigs = listOf(
    "robolectricSdk34" to libs.robolectric.android.all.sdk34,
    "robolectricSdk35" to libs.robolectric.android.all.sdk35,
).map { (name, dep) ->
    configurations.create(name) {
        isCanBeConsumed = false
        isCanBeResolved = true
        isTransitive = false
    }.also { cfg ->
        dependencies.add(cfg.name, dep)
    }
}

val robolectricSdkDir = layout.buildDirectory.dir("robolectric-sdks")

val syncRobolectricSdks = tasks.register<Sync>("syncRobolectricSdks") {
    robolectricSdkConfigs.forEach { from(it) }
    into(robolectricSdkDir)
}

tasks.withType<Test>().configureEach {
    dependsOn(syncRobolectricSdks)
    jvmArgumentProviders.add(RobolectricOfflineArgsProvider(robolectricSdkDir))
}

dependencies {
    implementation(libs.androidx.core.ktx)
    implementation(libs.androidx.activity.compose)
    implementation(libs.androidx.lifecycle.runtime.compose)
    implementation(libs.androidx.profileinstaller)

    implementation(platform(libs.androidx.compose.bom))
    implementation(libs.androidx.compose.ui)
    implementation(libs.androidx.compose.ui.graphics)
    implementation(libs.androidx.compose.ui.tooling.preview)
    implementation(libs.androidx.compose.foundation)
    implementation(libs.androidx.compose.material3)
    debugImplementation(libs.androidx.compose.ui.tooling)
    debugImplementation(libs.androidx.compose.ui.test.manifest)

    implementation(libs.okhttp)
    implementation(libs.kotlinx.serialization.json)
    implementation(libs.kotlinx.coroutines.android)

    implementation(libs.coil.compose)
    implementation(libs.coil.network.okhttp)

    implementation(libs.androidx.camera.core)
    implementation(libs.androidx.camera.camera2)
    implementation(libs.androidx.camera.lifecycle)
    implementation(libs.androidx.camera.view)
    implementation(libs.mlkit.barcode.scanning)

    testImplementation(libs.junit)
    testImplementation(libs.kotlinx.coroutines.test)
    testImplementation(platform(libs.androidx.compose.bom))
    testImplementation(libs.androidx.compose.ui.test.junit4)
    testImplementation(libs.robolectric)

    androidTestImplementation(platform(libs.androidx.compose.bom))
    androidTestImplementation(libs.androidx.compose.ui.test.junit4)
    androidTestImplementation(libs.androidx.test.ext.junit)
}
