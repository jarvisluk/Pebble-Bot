package ai.pebble.android.data

import android.content.Context
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyPermanentlyInvalidatedException
import android.security.keystore.KeyProperties
import android.util.Base64
import android.util.Log
import java.security.KeyStore
import javax.crypto.AEADBadTagException
import javax.crypto.BadPaddingException
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

class SecureStore(context: Context) {
    private val prefs = context.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    @Volatile
    var lastError: Throwable? = null
        private set

    fun read(key: String): String? {
        val raw = prefs.getString(key, null) ?: return null
        val parts = raw.split(":", limit = 2)
        if (parts.size != 2) {
            prefs.edit().remove(key).apply()
            return null
        }
        val iv = try {
            Base64.decode(parts[0], Base64.NO_WRAP)
        } catch (e: IllegalArgumentException) {
            lastError = e
            prefs.edit().remove(key).apply()
            return null
        }
        val cipherBytes = try {
            Base64.decode(parts[1], Base64.NO_WRAP)
        } catch (e: IllegalArgumentException) {
            lastError = e
            prefs.edit().remove(key).apply()
            return null
        }

        val secretKey = try {
            getExistingKey()
        } catch (e: Throwable) {
            lastError = e
            runCatching { Log.w(TAG, "Keystore read failed transiently for $key; preserving entry", e) }
            return null
        }
        if (secretKey == null) {
            return null
        }

        return try {
            val cipher = Cipher.getInstance(TRANSFORMATION)
            cipher.init(Cipher.DECRYPT_MODE, secretKey, GCMParameterSpec(GCM_TAG_BITS, iv))
            val plain = String(cipher.doFinal(cipherBytes), Charsets.UTF_8)
            lastError = null
            plain
        } catch (e: Throwable) {
            lastError = e
            if (isIrrecoverableCorruption(e)) {
                runCatching { Log.w(TAG, "Removing irrecoverably corrupted secure entry $key", e) }
                prefs.edit().remove(key).apply()
            } else {
                runCatching { Log.w(TAG, "Transient decrypt failure for $key; preserving entry", e) }
            }
            null
        }
    }

    fun write(key: String, value: String?): Boolean {
        if (value == null) {
            prefs.edit().remove(key).apply()
            lastError = null
            return true
        }
        return try {
            val cipher = Cipher.getInstance(TRANSFORMATION)
            cipher.init(Cipher.ENCRYPT_MODE, getOrCreateKey())
            val iv = Base64.encodeToString(cipher.iv, Base64.NO_WRAP)
            val encrypted = Base64.encodeToString(cipher.doFinal(value.toByteArray(Charsets.UTF_8)), Base64.NO_WRAP)
            prefs.edit().putString(key, "$iv:$encrypted").apply()
            lastError = null
            true
        } catch (e: Throwable) {
            lastError = e
            runCatching { Log.e(TAG, "Failed to encrypt secure entry $key", e) }
            false
        }
    }

    private fun getExistingKey(): SecretKey? {
        val ks = KeyStore.getInstance(KEYSTORE_PROVIDER).apply { load(null) }
        return ks.getKey(KEY_ALIAS, null) as? SecretKey
    }

    private fun getOrCreateKey(): SecretKey {
        getExistingKey()?.let { return it }

        val kg = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, KEYSTORE_PROVIDER)
        val spec = KeyGenParameterSpec.Builder(
            KEY_ALIAS,
            KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT,
        )
            .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
            .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
            .setKeySize(256)
            .build()
        kg.init(spec)
        return kg.generateKey()
    }

    companion object {
        private const val TAG = "SecureStore"
        private const val PREFS_NAME = "pebble_secure_prefs"
        private const val KEYSTORE_PROVIDER = "AndroidKeyStore"
        private const val KEY_ALIAS = "pebble_secure_store_key"
        private const val TRANSFORMATION = "AES/GCM/NoPadding"
        private const val GCM_TAG_BITS = 128

        internal fun isIrrecoverableCorruption(error: Throwable): Boolean =
            error is IllegalArgumentException ||
                error is KeyPermanentlyInvalidatedException ||
                error is AEADBadTagException ||
                error is BadPaddingException
    }
}
