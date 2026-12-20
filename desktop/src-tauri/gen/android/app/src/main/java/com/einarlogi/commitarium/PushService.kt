package com.einarlogi.commitarium

import android.app.NotificationManager
import android.app.PendingIntent
import android.content.Intent
import androidx.core.app.NotificationCompat
import com.google.firebase.messaging.FirebaseMessagingService
import com.google.firebase.messaging.RemoteMessage

/**
 * Hears Firebase. The server's pushes are notification messages: with the
 * app in the background, or not running, Firebase shows them itself and
 * none of this runs. With the app in front Firebase shows nothing and hands
 * the message here, so it is shown here, looking the same.
 */
class PushService : FirebaseMessagingService() {
    @Deprecated("Firebase's newer way is by installation ID (PushPlugin.register)")
    override fun onNewToken(token: String) {
        PushPlugin.token(token)
    }

    override fun onMessageReceived(message: RemoteMessage) {
        val said = message.notification ?: return
        val title = said.title ?: return
        // Not what the user is looking at already.
        val shown = PushPlugin.onScreen
        val chat = message.data[Push.CHAT]
        if (message.data[Push.FEATURE] in shown ||
            (!chat.isNullOrEmpty() && "${message.data[Push.CHAT_SCOPE]}/$chat" in shown)
        ) return
        val event = (message.data["event_id"] ?: message.messageId ?: title).hashCode()
        val open = Intent(this, MainActivity::class.java)
            .addFlags(Intent.FLAG_ACTIVITY_NEW_TASK or Intent.FLAG_ACTIVITY_CLEAR_TOP)
        for (key in Push.LEADS) open.putExtra(key, message.data[key] ?: "")
        val tap = PendingIntent.getActivity(
            this,
            event,
            open,
            PendingIntent.FLAG_UPDATE_CURRENT or PendingIntent.FLAG_IMMUTABLE,
        )
        val notification = NotificationCompat.Builder(this, Push.CHANNEL)
            .setSmallIcon(R.drawable.ic_notification)
            .setContentTitle(title)
            .setContentText(said.body)
            .setStyle(NotificationCompat.BigTextStyle().bigText(said.body))
            .setPriority(NotificationCompat.PRIORITY_HIGH)
            .setAutoCancel(true)
            .setContentIntent(tap)
            .build()
        // Without the user's leave to notify, this shows nothing.
        getSystemService(NotificationManager::class.java).notify(event, notification)
    }
}
