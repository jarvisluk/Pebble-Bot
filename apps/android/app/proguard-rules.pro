-keep class bothub.tunnel.BothubTunnelModule { *; }

-keepattributes *Annotation*,InnerClasses
-dontnote kotlinx.serialization.AnnotationsKt
-keepclassmembers class kotlinx.serialization.json.** { *** Companion; }
-keepclasseswithmembers class kotlinx.serialization.json.** { kotlinx.serialization.KSerializer serializer(...); }
-keep,includedescriptorclasses class ai.pebble.android.data.**$$serializer { *; }
-keepclassmembers class ai.pebble.android.data.** { *** Companion; }
-keepclasseswithmembers class ai.pebble.android.data.** { kotlinx.serialization.KSerializer serializer(...); }

-keep class * implements com.google.firebase.components.ComponentRegistrar {
    <init>();
    *** getComponents();
}
-keep class com.google.mlkit.** { *; }
-keep class com.google.android.gms.internal.mlkit_vision_barcode_bundled.** { *; }
-keep class com.google.android.libraries.barhopper.** { *; }

-dontwarn okhttp3.**
-dontwarn okio.**
-dontwarn javax.annotation.**
-dontwarn org.conscrypt.**
