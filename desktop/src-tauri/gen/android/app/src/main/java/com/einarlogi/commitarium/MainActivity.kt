package com.einarlogi.commitarium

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
}
