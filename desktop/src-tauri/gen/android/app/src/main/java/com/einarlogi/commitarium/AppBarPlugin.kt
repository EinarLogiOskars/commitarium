package com.einarlogi.commitarium

import android.app.Activity
import android.content.res.ColorStateList
import android.content.res.Configuration
import android.graphics.drawable.GradientDrawable
import android.view.Gravity
import android.view.ViewGroup
import android.webkit.WebView
import android.widget.FrameLayout
import android.widget.ImageButton
import android.widget.ImageView
import androidx.core.view.ViewCompat
import androidx.core.view.WindowInsetsCompat
import app.tauri.annotation.Command
import app.tauri.annotation.InvokeArg
import app.tauri.annotation.TauriPlugin
import app.tauri.plugin.Invoke
import app.tauri.plugin.Plugin

@InvokeArg
class ShowArgs {
    var mayka: Boolean = false
    lateinit var back: String
    lateinit var chat: String
}

/**
 * The bar over a page that is not Commitarium's own (an app at its own
 * address): a pill back to Commitarium and, over one of the user's apps, one
 * for Mayka's chat about it. They are native views laid over the web view, so
 * no page can hide or restyle them. A pill asks the page to go to an address
 * that never loads; the Rust side takes it from there (`apps::navigating`).
 */
@TauriPlugin
class AppBarPlugin(private val activity: Activity) : Plugin(activity) {
    private var webView: WebView? = null
    private var bar: FrameLayout? = null

    override fun load(webView: WebView) {
        this.webView = webView
    }

    @Command
    fun show(invoke: Invoke) {
        val args = invoke.parseArgs(ShowArgs::class.java)
        activity.runOnUiThread {
            remove()
            val root = activity.findViewById<ViewGroup>(android.R.id.content)
            val bar = FrameLayout(activity)
            bar.addView(pill(R.drawable.ic_app_bar_back, "Back to Commitarium", args.back), place(Gravity.START))
            if (args.mayka) {
                bar.addView(pill(R.drawable.ic_app_bar_mayka, "Ask Mayka", args.chat), place(Gravity.END))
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
        invoke.resolve()
    }

    @Command
    fun hide(invoke: Invoke) {
        activity.runOnUiThread { remove() }
        invoke.resolve()
    }

    private fun remove() {
        bar?.let { (it.parent as? ViewGroup)?.removeView(it) }
        bar = null
    }

    private fun place(side: Int) = FrameLayout.LayoutParams(dp(PILL), dp(PILL), side or Gravity.TOP)

    private fun pill(icon: Int, label: String, address: String): ImageButton {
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
        button.setOnClickListener {
            webView?.evaluateJavascript("window.location.href = ${quoted(address)};", null)
        }
        return button
    }

    private fun quoted(text: String) = org.json.JSONObject.quote(text)

    private fun dp(value: Int) = (value * activity.resources.displayMetrics.density + 0.5f).toInt()

    private companion object {
        const val PILL = 40
        const val EDGE = 12
        const val TOP = 6
    }
}
