pluginManagement {
    repositories {
        google {
            content {
                includeGroupByRegex("com\\.android.*")
                includeGroupByRegex("com\\.google.*")
                includeGroupByRegex("androidx.*")
            }
        }
        mavenCentral()
        gradlePluginPortal()
    }
}

dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories {
        google {
            content {
                includeGroupByRegex("com\\.android.*")
                includeGroupByRegex("com\\.google.*")
                includeGroupByRegex("androidx.*")
            }
        }
        mavenCentral()
    }
}

buildCache {
    local {
        directory = java.io.File(
            providers.environmentVariable("PEBBLE_GRADLE_BUILD_CACHE_DIR").orNull?.takeIf { it.isNotBlank() }
                ?: providers.environmentVariable("GRADLE_USER_HOME").orNull?.takeIf { it.isNotBlank() }?.let { "$it/pebble-build-cache" }
                ?: "${System.getProperty("user.home")}/.gradle/pebble-build-cache"
        )
    }
}

rootProject.name = "Pebble"
include(":app")
