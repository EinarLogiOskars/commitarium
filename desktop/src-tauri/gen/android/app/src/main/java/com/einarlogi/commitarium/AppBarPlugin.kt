package com.einarlogi.commitarium

import android.app.Activity
import android.content.res.ColorStateList
import android.content.res.Configuration
import android.graphics.drawable.GradientDrawable
import android.view.Gravity
import android.view.ViewGroup
import android.widget.FrameLayout
import android.widget.ImageButton
import android.widget.ImageView
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import app.tauri.annotation.Command
import app.tauri.annotation.InvokeArg
import app.tauri.annotation.TauriPlugin
import app.tauri.plugin.Channel
import app.tauri.plugin.Invoke
import app.tauri.plugin.JSObject
import app.tauri.plugin.Plugin

@InvokeArg
class ShowArgs {
    var mayka: Boolean = false
    lateinit var taps: Channel
}

/**
 * The bar over a page that is not Commitarium's own (an app at its own
 * address): a pill back to Commitarium and, over one of the user's apps, one
 * for Mayka's chat about it. They are native views laid over the web view, so
 * no page can hide, restyle or stop them: a tap goes straight to the Rust
 * side (`app_bar_android.rs`), past the page.
 */
@TauriPlugin
class AppBarPlugin(private val activity: Activity) : Plugin(activity) {
    private var bar: FrameLayout? = null
    private var shown: ShowArgs? = null

    @Command
    fun show(invoke: Invoke) {
        val args = invoke.parseArgs(ShowArgs::class.java)
        activity.runOnUiThread {
            // Every step of a page's load asks again: a bar that is already
            // right stays, so a finger on a pill keeps its tap.
            if (bar == null || shown?.mayka != args.mayka) build(args)
            shown = args
        }
        invoke.resolve()
    }

    /** The pills are drawn for light or dark as they are built. */
    override fun onConfigurationChanged(newConfig: Configuration) {
        super.onConfigurationChanged(newConfig)
        val args = shown ?: return
        activity.runOnUiThread { if (bar != null) build(args) }
    }

    private fun build(args: ShowArgs) {
        remove()
        val root = activity.findViewById<ViewGroup>(android.R.id.content)
        val bar = FrameLayout(activity)
        bar.addView(pill(R.drawable.ic_app_bar_back, "Back to Commitarium", "back"), place(Gravity.START))
        if (args.mayka) {
            bar.addView(pill(R.drawable.ic_app_bar_mayka, "Ask Mayka", "mayka"), place(Gravity.END))
        }
        // Below the status bar and clear of a camera cutout.
        ViewCompat.setOnApplyWindowInsetsListener(bar) { view, insets ->
            val safe = insets.getInsets(
                WindowInsetsCompat.Type.systemBars() or WindowInsetsCompat.Type.displayCutout(),
            )
            view.setPadding(safe.left + dp(EDGE), safe.top + dp(TOP), safe.right + dp(EDGE), 0)
            insets
        }
        // Only as tall as its pills: the page below takes every other touch.
        root.addView(
            bar,
            FrameLayout.LayoutParams(
                ViewGroup.LayoutParams.MATCH_PARENT,
                ViewGroup.LayoutParams.WRAP_CONTENT,
                Gravity.TOP,
            ),
        )
        ViewCompat.requestApplyInsets(bar)
        this.bar = bar
    }

    @Command
    fun hide(invoke: Invoke) {
        activity.runOnUiThread {
            remove()
            shown = null
        }
        invoke.resolve()
    }

    private fun remove() {
        bar?.let { (it.parent as? ViewGroup)?.removeView(it) }
        bar = null
    }

    private fun place(side: Int) = FrameLayout.LayoutParams(dp(PILL), dp(PILL), side or Gravity.TOP)

    private fun pill(icon: Int, label: String, tap: String): ImageButton {
        val night = activity.resources.configuration.uiMode and
            Configuration.UI_MODE_NIGHT_MASK == Configuration.UI_MODE_NIGHT_YES
        val button = ImageButton(activity)
        button.background = GradientDrawable().apply {
            shape = GradientDrawable.OVAL
            setColor(if (night) 0xEB26262A.toInt() else 0xF2FFFFFF.toInt())
            setStroke(dp(1), if (night) 0x29FFFFFF else 0x1F000000)
        }
        button.setImageResource(icon)
        button.imageTintList = ColorStateList.valueOf(if (night) 0xFFFFFFFF.toInt() else 0xFF111111.toInt())
        button.scaleType = ImageView.ScaleType.CENTER
        button.elevation = dp(3).toFloat()
        button.contentDescription = label
        button.setOnClickListener { shown?.taps?.send(JSObject().put("pill", tap)) }
        return button
    }

    private fun dp(value: Int) = (value * activity.resources.displayMetrics.density + 0.5f).toInt()

    private companion object {
        const val PILL = 40
        const val EDGE = 12
        const val TOP = 6
    }
}
