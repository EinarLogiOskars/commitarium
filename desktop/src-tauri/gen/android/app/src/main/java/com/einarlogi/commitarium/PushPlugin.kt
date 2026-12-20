package com.einarlogi.commitarium

import android.app.Activity
import android.content.Intent
import android.util.Log
import app.tauri.annotation.Command
import app.tauri.annotation.InvokeArg
import app.tauri.annotation.TauriPlugin
import app.tauri.plugin.Channel
import app.tauri.plugin.Invoke
import app.tauri.plugin.JSObject
import app.tauri.plugin.Plugin
import com.google.firebase.messaging.FirebaseMessaging

@InvokeArg
class PushScreenArgs {
    var shown: Array<String> = emptyArray()
}

@InvokeArg
class PushStartArgs {
    lateinit var events: Channel
}

/**
 * Push notifications on Android (PUSH_PLAN.md, P4), the part the app's Rust
 * side talks to (push_android.rs): it asks Firebase for this phone's token,
 * and tells of a new token and of a tapped notification over one channel.
 */
@TauriPlugin
class PushPlugin(private val activity: Activity) : Plugin(activity) {
    companion object {
        private var events: Channel? = null

        /** The tap that opened the app, until the Rust side listens. */
        private var waiting: JSObject? = null

        /** Firebase gave this phone a token, or a new one. */
        @Synchronized
        fun token(token: String) {
            events?.send(JSObject().put("token", token))
        }

        /**
         * An intent reached the app. One that a tapped push made carries
         * where it leads: the server's data, as Firebase passes it on from a
         * notification it showed, or as PushService set it on its own.
         */
        @Synchronized
        fun opened(intent: Intent?) {
            if (intent == null) return
            // Opened again from the recent apps, the old intent comes back.
            if (intent.flags and Intent.FLAG_ACTIVITY_LAUNCHED_FROM_HISTORY != 0) return
            val project = intent.getStringExtra(Push.PROJECT)
            if (project.isNullOrEmpty()) return
            val tap = JSObject()
            for (key in Push.LEADS) tap.put(key, intent.getStringExtra(key) ?: "")
            // Followed once.
            intent.removeExtra(Push.PROJECT)
            val events = events
            if (events == null) waiting = tap else events.send(JSObject().put("tap", tap))
        }

        /** What the page says is on screen: work orders by id, chats as
         *  scope/chat. PushService shows no push about one of them. */
        @Volatile
        var onScreen: Set<String> = emptySet()

        @Synchronized
        private fun listen(channel: Channel) {
            events = channel
            waiting?.let { channel.send(JSObject().put("tap", it)) }
            waiting = null
        }
    }

    /** The page says what is on screen. */
    @Command
    fun screen(invoke: Invoke) {
        onScreen = invoke.parseArgs(PushScreenArgs::class.java).shown.toSet()
        invoke.resolve()
    }

    /** The Rust side listens from here on. */
    @Command
    fun start(invoke: Invoke) {
        listen(invoke.parseArgs(PushStartArgs::class.java).events)
        invoke.resolve()
    }

    /**
     * Asks Firebase for this phone's token; it comes over the channel.
     * Asking again gives the same token, so every start asks.
     */
    @Command
    fun register(invoke: Invoke) {
        if (!Push.start(activity)) {
            invoke.reject("push notifications are not set up in this build")
            return
        }
        try {
            // The registration token, which is what the relay sends to.
            // Firebase's newer way (register, by installation ID) is another
            // address and would need the relay to change with it.
            @Suppress("DEPRECATION")
            FirebaseMessaging.getInstance().token.addOnCompleteListener { asked ->
                // A phone without Google's services gets none.
                if (asked.isSuccessful) {
                    asked.result?.let { token(it) }
                } else {
                    Log.w("Push", "Firebase gave no token", asked.exception)
                }
            }
            invoke.resolve()
        } catch (error: Exception) {
            invoke.reject(error.message ?: "Firebase gave no token")
        }
    }
}
