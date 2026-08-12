# Vidi release R8 keep rules.
#
# These are the only rules required by Vidi's runtime surface:
#  - kotlinx.serialization needs its generated serializers for annotated models
#  - retrofit keeps the VidiApi interface (Retrofit uses dynamic proxy)
#  - the Google Play Integrity SDK ships consumer rules; no additional keeps
#    are required from our side.

# kotlinx.serialization
-keepattributes *Annotation*, InnerClasses
-dontnote kotlinx.serialization.AnnotationsKt
-keepclassmembers class kotlinx.serialization.json.** {
    *** Companion;
}
-keepclasseswithmembers class kotlinx.serialization.json.** {
    kotlinx.serialization.KSerializer serializer(...);
}
-keep,includedescriptorclasses class com.vidi.android.**$$serializer { *; }
-keepclassmembers class com.vidi.android.** {
    *** Companion;
}
-keepclasseswithmembers class com.vidi.android.** {
    kotlinx.serialization.KSerializer serializer(...);
}

# Retrofit
-keep,allowobfuscation,allowshrinking interface com.vidi.android.data.api.VidiApi
-dontwarn retrofit2.**
-keep class retrofit2.** { *; }

# Play Integrity (com.google.android.play:integrity ships its own rules)
-keep class com.google.android.play.core.integrity.** { *; }

# DataStore preferences are serialized by AndroidX; keep generated names as-is
# (their generated impls reference abstract properties by name).
-keep class androidx.datastore.preferences.** { *; }

# Keep generic signatures and exceptions metadata used by okhttp/retrofit
-keepattributes Signature, Exceptions, SourceFile, LineNumberTable

# dnsjava references the JVM-only sun.net.spi.nameservice.NameServiceDescriptor
# through its optional service-loader integration, which is not used by the
# Android DNS packet path (Vidi builds and parses DNS messages directly).
# The reference is unreachable on Android; warn and drop it.
-dontwarn sun.net.spi.nameservice.NameServiceDescriptor

# dnsjava is published from a JVM build and carries optional references to
# Lombok's source annotation and SLF4J's desktop binding. Android uses neither:
# dnsjava's packet parser is used directly and Android has no SLF4J binding.
-dontwarn lombok.Generated
-dontwarn org.slf4j.impl.StaticLoggerBinder
