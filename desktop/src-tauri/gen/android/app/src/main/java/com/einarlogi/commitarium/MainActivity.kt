package com.einarlogi.commitarium

import android.content.Intent
import android.os.Bundle
import androidx.activity.enableEdgeToEdge

class MainActivity : TauriActivity() {
  override fun onCreate(savedInstanceState: Bundle?) {
    enableEdgeToEdge()
    super.onCreate(savedInstanceState)
    // A tapped push that opened the app says where to go (PushPlugin); an
    // activity Android brings back holds an intent already followed.
    if (savedInstanceState == null) PushPlugin.opened(intent)
  }

  // A tap with the app's window already there. Heard here and not in the
  // plugin: after Android has ended the process, the tap arrives before the
  // plugin is registered, and it would be lost.
  override fun onNewIntent(intent: Intent) {
    super.onNewIntent(intent)
    PushPlugin.opened(intent)
  }
}
