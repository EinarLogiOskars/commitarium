package com.einarlogi.commitarium

import android.app.NotificationChannel
import android.app.NotificationManager
import android.content.Context
import android.os.Build
import android.util.Log
import com.google.firebase.FirebaseApp
import com.google.firebase.FirebaseOptions

/**
 * Push notifications on Android (PUSH_PLAN.md, P4): Firebase is set up here
 * from the four values in firebase.properties, with no google-services.json.
 * A build without them has no push, and nothing here does anything.
 */
object Push {
    /** The channel a push is shown on, named in the manifest for Firebase. */
    const val CHANNEL = "push"

    /** Where a push leads, as the server names it in the message's data. */
    const val PROJECT = "project_id"
    const val FEATURE = "feature_id"
    const val CHAT_SCOPE = "chat_scope"
    const val CHAT = "chat_id"

    /** What a push says of where it leads, as the server names it. */
    val LEADS = listOf(PROJECT, FEATURE, CHAT_SCOPE, CHAT, "server")

    private val configured: Boolean
        get() = BuildConfig.FIREBASE_PROJECT_ID.isNotEmpty() &&
            BuildConfig.FIREBASE_APPLICATION_ID.isNotEmpty() &&
            BuildConfig.FIREBASE_API_KEY.isNotEmpty() &&
            BuildConfig.FIREBASE_SENDER_ID.isNotEmpty()

    /**
     * Makes Firebase ready, as the app's process starts: a push may be what
     * started it. Answers whether this build has push at all.
     */
    @Synchronized
    fun start(context: Context): Boolean {
        if (!configured) return false
        val app = context.applicationContext
        return try {
            if (FirebaseApp.getApps(app).isEmpty()) {
                FirebaseApp.initializeApp(
                    app,
                    FirebaseOptions.Builder()
                        .setProjectId(BuildConfig.FIREBASE_PROJECT_ID)
                        .setApplicationId(BuildConfig.FIREBASE_APPLICATION_ID)
                        .setApiKey(BuildConfig.FIREBASE_API_KEY)
                        .setGcmSenderId(BuildConfig.FIREBASE_SENDER_ID)
                        .build(),
                )
            }
            if (Build.VERSION.SDK_INT >= Build.VERSION_CODES.O) {
                // Made again at every start: it keeps what the user set.
                app.getSystemService(NotificationManager::class.java).createNotificationChannel(
                    NotificationChannel(
                        CHANNEL,
                        app.getString(R.string.push_channel_name),
                        NotificationManager.IMPORTANCE_HIGH,
                    ),
                )
            }
            true
        } catch (error: Exception) {
            // Values Firebase will not take: the app goes on without push.
            Log.w("Push", "Firebase could not be set up", error)
            false
        }
    }
}
