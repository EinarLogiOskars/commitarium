package com.einarlogi.commitarium

import android.app.Activity
import android.security.keystore.KeyGenParameterSpec
import android.security.keystore.KeyProperties
import android.util.Base64
import app.tauri.annotation.Command
import app.tauri.annotation.InvokeArg
import app.tauri.annotation.TauriPlugin
import app.tauri.plugin.Invoke
import app.tauri.plugin.JSObject
import app.tauri.plugin.Plugin
import java.io.File
import java.security.KeyStore
import javax.crypto.Cipher
import javax.crypto.KeyGenerator
import javax.crypto.SecretKey
import javax.crypto.spec.GCMParameterSpec

@InvokeArg
class SaveArgs {
    lateinit var value: String
}

/**
 * The device key for the user's server (MOBILE_APP_PLAN.md, M7). The key file
 * in app data is encrypted with an AES key that the Android Keystore holds and
 * never hands out, so a copy of the file alone is no use.
 */
@TauriPlugin
class DeviceKeyPlugin(private val activity: Activity) : Plugin(activity) {
    private val alias = "commitarium-device-key"
    private val file get() = File(activity.filesDir, "device-key.enc")

    private fun secretKey(): SecretKey {
        val store = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        (store.getKey(alias, null) as? SecretKey)?.let { return it }
        val generator = KeyGenerator.getInstance(KeyProperties.KEY_ALGORITHM_AES, "AndroidKeyStore")
        generator.init(
            KeyGenParameterSpec.Builder(
                alias,
                KeyProperties.PURPOSE_ENCRYPT or KeyProperties.PURPOSE_DECRYPT,
            )
                .setBlockModes(KeyProperties.BLOCK_MODE_GCM)
                .setEncryptionPaddings(KeyProperties.ENCRYPTION_PADDING_NONE)
                .setKeySize(256)
                .build(),
        )
        return generator.generateKey()
    }

    @Command
    fun load(invoke: Invoke) {
        val result = JSObject()
        val value = try {
            read()
        } catch (error: Exception) {
            // A key this phone cannot open (moved from another phone, where the
            // Keystore key stayed behind, or cut short) is no key: forgetting
            // it lets the app make a new one and pair again.
            forget()
            null
        }
        result.put("value", value)
        invoke.resolve(result)
    }

    private fun read(): String? {
        if (!file.exists()) return null
        // The file holds the 12-byte IV, then the ciphertext and its 16-byte tag.
        val sealed = Base64.decode(file.readText(), Base64.NO_WRAP)
        if (sealed.size < 28) throw IllegalStateException("the device key file is cut short")
        val store = KeyStore.getInstance("AndroidKeyStore").apply { load(null) }
        val key = store.getKey(alias, null) as? SecretKey
            ?: throw IllegalStateException("the Keystore key is gone")
        val cipher = Cipher.getInstance("AES/GCM/NoPadding")
        cipher.init(Cipher.DECRYPT_MODE, key, GCMParameterSpec(128, sealed, 0, 12))
        return String(cipher.doFinal(sealed, 12, sealed.size - 12), Charsets.UTF_8)
    }

    private fun forget() {
        file.delete()
        try {
            KeyStore.getInstance("AndroidKeyStore").apply { load(null) }.deleteEntry(alias)
        } catch (_: Exception) {
        }
    }

    @Command
    fun save(invoke: Invoke) {
        try {
            val args = invoke.parseArgs(SaveArgs::class.java)
            val cipher = Cipher.getInstance("AES/GCM/NoPadding")
            cipher.init(Cipher.ENCRYPT_MODE, secretKey())
            val sealed = cipher.iv + cipher.doFinal(args.value.toByteArray(Charsets.UTF_8))
            // Written beside, then moved over, so a crash never leaves half a key.
            val next = File(activity.filesDir, "device-key.enc.next")
            java.io.FileOutputStream(next).use { out ->
                out.write(Base64.encodeToString(sealed, Base64.NO_WRAP).toByteArray())
                out.fd.sync()
            }
            if (!next.renameTo(file)) throw IllegalStateException("the device key could not be stored")
            invoke.resolve()
        } catch (error: Exception) {
            invoke.reject(error.message ?: "the device key could not be saved")
        }
    }
}
