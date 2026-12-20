package com.einarlogi.commitarium

import android.app.Application

class CommitariumApp : Application() {
    override fun onCreate() {
        super.onCreate()
        // Before anything else: a push can start the process with no
        // activity, and Firebase must be there to show it.
        Push.start(this)
    }
}
