pluginManagement {
    repositories {
        google()
        mavenCentral()
        gradlePluginPortal()
    }
}
dependencyResolutionManagement {
    repositoriesMode.set(RepositoriesMode.FAIL_ON_PROJECT_REPOS)
    repositories {
        google()
        mavenCentral()
        maven { url = java.net.URI("https://jitpack.io") }
        // Huawei AR Engine SDK；仅在华为 AR Engine 可用设备上启用
        maven { url = java.net.URI("https://developer.huawei.com/repo/") }
    }
}

rootProject.name = "PersonaAR"
include(":app")
