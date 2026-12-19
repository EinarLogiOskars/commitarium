package com.einarlogi.commitarium

import android.app.Activity
import android.graphics.Bitmap
import android.graphics.Canvas
import java.io.File
import android.net.Uri
import android.view.View
import android.webkit.ValueCallback
import android.webkit.WebChromeClient
import android.webkit.WebView
import android.webkit.WebViewClient
import androidx.activity.ComponentActivity
import androidx.activity.OnBackPressedCallback
import androidx.activity.result.ActivityResultLauncher
import androidx.activity.result.contract.ActivityResultContracts
import android.content.Context
import android.content.Intent
import android.view.inputmethod.InputMethodManager
import android.webkit.GeolocationPermissions
import android.webkit.MimeTypeMap
import android.webkit.WebResourceRequest
import androidx.lifecycle.Lifecycle
import androidx.lifecycle.LifecycleEventObserver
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

@InvokeArg
class OpenArgs {
    lateinit var url: String
    lateinit var taps: Channel
}

/**
 * The bar over a page that is not Commitarium's own (an app at its own
 * address): a pill back to Commitarium and, over one of the user's apps, one
 * for Mayka's chat about it. They are native views laid over the web view, so
 * no page can hide, restyle or stop them: a tap goes straight to the Rust
 * side (`app_bar_android.rs`), past the page.
 *
 * It also holds the layer an app at its own address runs in: a web view of
 * its own laid over Commitarium's, with the bar above it. Commitarium never
 * leaves, so the way back has nothing to load; for Mayka's chat about the
 * app, Commitarium's own view slides in over the layer and away again, and
 * the app under it is never touched.
 */
@TauriPlugin
class AppBarPlugin(private val activity: Activity) : Plugin(activity) {
    private var bar: FrameLayout? = null
    private var shown: ShowArgs? = null

    /** Commitarium's own view, as the window's content holds it. */
    private var main: View? = null
    private var layer: FrameLayout? = null
    private var page: WebView? = null
    private var chatOver = false
    private var keyboard = 0
    private var files: ValueCallback<Array<Uri>>? = null
    private var chooser: ActivityResultLauncher<Intent>? = null

    /** The phone's back closes Mayka's chat over the app; otherwise it goes
     * back inside the app, and from its first page back to Commitarium. */
    private val back = object : OnBackPressedCallback(false) {
        override fun handleOnBackPressed() {
            val page = page ?: return
            when {
                chatOver -> shown?.taps?.send(JSObject().put("pill", "chat-back"))
                page.canGoBack() -> page.goBack()
                else -> shown?.taps?.send(JSObject().put("pill", "back"))
            }
        }
    }

    /** The app's page rests with Commitarium, as Commitarium's own does. */
    override fun onPause() {
        super.onPause()
        page?.onPause()
    }

    override fun onResume() {
        super.onResume()
        page?.onResume()
    }

    override fun load(webView: WebView) {
        super.load(webView)
        val root = activity.findViewById<ViewGroup>(android.R.id.content)
        var view: View = webView
        while (view.parent != null && view.parent !== root) view = view.parent as? View ?: break
        main = view
        // The window runs edge to edge, so the keyboard comes up over it
        // and nothing is resized. Commitarium's page is told the keyboard's
        // height and makes room itself (usePhone.ts); an app in the layer
        // is given less room, as a browser would give it.
        ViewCompat.setOnApplyWindowInsetsListener(root) { _, insets ->
            val bars = insets.getInsets(WindowInsetsCompat.Type.systemBars()).bottom
            val keyboard = insets.getInsets(WindowInsetsCompat.Type.ime()).bottom
            this.keyboard = if (keyboard > bars) keyboard else 0
            padLayer()
            // Kept on the page too, for a part of it drawn with the
            // keyboard already up.
            val height = (this.keyboard / activity.resources.displayMetrics.density).toInt()
            webView.evaluateJavascript(
                "window.__commitariumKeyboard=$height;" +
                    "window.dispatchEvent(new CustomEvent('commitarium-keyboard',{detail:$height}))",
                null,
            )
            insets
        }
        (activity as? ComponentActivity)?.let { owner ->
            owner.onBackPressedDispatcher.addCallback(back)
            // The last one added is asked first, and Tauri adds its own
            // again each time the app comes forward: so does this one,
            // after it.
            owner.lifecycle.addObserver(
                LifecycleEventObserver { _, event ->
                    if (event == Lifecycle.Event.ON_START) {
                        owner.window.decorView.post {
                            back.remove()
                            owner.onBackPressedDispatcher.addCallback(back)
                        }
                    }
                },
            )
            chooser = owner.activityResultRegistry.register(
                "app-layer-files",
                ActivityResultContracts.StartActivityForResult(),
            ) { result ->
                // Several files chosen come as clip data.
                val clip = result.data?.clipData
                val chosen = if (result.resultCode == Activity.RESULT_OK && clip != null) {
                    Array(clip.itemCount) { clip.getItemAt(it).uri }
                } else {
                    WebChromeClient.FileChooserParams.parseResult(result.resultCode, result.data)
                }
                files?.onReceiveValue(chosen)
                files = null
            }
        }
    }

    @Command
    fun openLayer(invoke: Invoke) {
        val args = invoke.parseArgs(OpenArgs::class.java)
        activity.runOnUiThread {
            takeLayerAway()
            val root = activity.findViewById<ViewGroup>(android.R.id.content)
            val web = WebView(activity)
            // As Commitarium's own web view is set up, so an app behaves the
            // same in the layer. Cookies and storage are the app's one set,
            // so a sign-in at the server's front door holds in both.
            web.settings.javaScriptEnabled = true
            web.settings.domStorageEnabled = true
            web.settings.mediaPlaybackRequiresUserGesture = false
            web.webViewClient = object : WebViewClient() {
                // A link to mail, the phone or a map opens where the phone
                // opens those; pages stay in the layer.
                override fun shouldOverrideUrlLoading(view: WebView, request: WebResourceRequest): Boolean {
                    val scheme = request.url.scheme ?: return false
                    if (scheme == "http" || scheme == "https") return false
                    try {
                        activity.startActivity(Intent(Intent.ACTION_VIEW, request.url))
                    } catch (_: Exception) {
                    }
                    return true
                }
            }
            web.webChromeClient = object : WebChromeClient() {
                // Commitarium may not ask the phone where it is, so no app
                // in it may: the answer is no, at once.
                override fun onGeolocationPermissionsShowPrompt(
                    origin: String,
                    callback: GeolocationPermissions.Callback,
                ) = callback.invoke(origin, false, false)

                override fun onShowFileChooser(
                    view: WebView,
                    callback: ValueCallback<Array<Uri>>,
                    params: FileChooserParams,
                ): Boolean {
                    val chooser = chooser ?: return false
                    files?.onReceiveValue(null)
                    files = callback
                    return try {
                        chooser.launch(picker(params))
                        true
                    } catch (_: Exception) {
                        files = null
                        false
                    }
                }
            }
            val layer = FrameLayout(activity)
            layer.setBackgroundColor(if (night()) 0xFF000000.toInt() else 0xFFFFFFFF.toInt())
            layer.addView(web, ViewGroup.LayoutParams.MATCH_PARENT, ViewGroup.LayoutParams.MATCH_PARENT)
            root.addView(
                layer,
                FrameLayout.LayoutParams(
                    ViewGroup.LayoutParams.MATCH_PARENT,
                    ViewGroup.LayoutParams.MATCH_PARENT,
                ),
            )
            this.layer = layer
            page = web
            padLayer()
            val bar = ShowArgs()
            bar.mayka = true
            bar.taps = args.taps
            shown = bar
            build(bar)
            back.isEnabled = true
            web.loadUrl(args.url)
        }
        invoke.resolve()
    }

    @Command
    fun closeLayer(invoke: Invoke) {
        activity.runOnUiThread { takeLayerAway() }
        invoke.resolve()
    }

    /** The app's page as it is drawn, as a PNG file of the app's own. */
    @Command
    fun snapshot(invoke: Invoke) {
        activity.runOnUiThread {
            val page = page
            if (page == null || page.width == 0 || page.height == 0) {
                invoke.reject("no app is open to take a screenshot of")
                return@runOnUiThread
            }
            var file: File? = null
            try {
                val bitmap = Bitmap.createBitmap(page.width, page.height, Bitmap.Config.ARGB_8888)
                try {
                    page.draw(Canvas(bitmap))
                    val shot = File.createTempFile("app-shot", ".png", activity.cacheDir)
                    file = shot
                    shot.outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
                } finally {
                    bitmap.recycle()
                }
                invoke.resolve(JSObject().put("path", file?.absolutePath))
            } catch (error: Exception) {
                file?.delete()
                invoke.reject(error.message ?: "the app could not be captured")
            }
        }
    }

    /** Commitarium's own view slides in over the app: it shows Mayka's chat. */
    @Command
    fun slideIn(invoke: Invoke) {
        activity.runOnUiThread {
            val main = main
            if (layer != null && main != null && !chatOver) {
                chatOver = true
                // A keyboard up for the app goes down: the chat's own comes
                // up when its box is tapped.
                page?.clearFocus()
                (activity.getSystemService(Context.INPUT_METHOD_SERVICE) as? InputMethodManager)
                    ?.hideSoftInputFromWindow(main.windowToken, 0)
                padLayer()
                main.animate().cancel()
                main.translationX = main.width.toFloat()
                main.bringToFront()
                main.animate().translationX(0f).setDuration(SLIDE).start()
            }
        }
        invoke.resolve()
    }

    /** And away again: the app is under it as the user left it. */
    @Command
    fun slideOut(invoke: Invoke) {
        activity.runOnUiThread {
            val main = main
            if (layer != null && main != null && chatOver) {
                chatOver = false
                main.animate().translationX(main.width.toFloat()).setDuration(SLIDE)
                    .withEndAction { if (!chatOver) settle() }.start()
            }
        }
        invoke.resolve()
    }

    /** The app in front, with its bar, and Commitarium in its place under it. */
    private fun settle() {
        val main = main ?: return
        main.animate().cancel()
        main.translationX = 0f
        chatOver = false
        padLayer()
        back.isEnabled = layer != null
        layer?.bringToFront()
        bar?.bringToFront()
    }

    /** The app makes room for a keyboard it is typed into with, not for one
     * under Mayka's chat over it: there it stays as the user left it. */
    private fun padLayer() {
        layer?.setPadding(0, 0, 0, if (chatOver) 0 else keyboard)
    }

    private fun takeLayerAway() {
        main?.let {
            it.animate().cancel()
            it.translationX = 0f
        }
        chatOver = false
        back.isEnabled = false
        files?.onReceiveValue(null)
        files = null
        val layer = layer ?: return
        (layer.parent as? ViewGroup)?.removeView(layer)
        layer.removeAllViews()
        page?.destroy()
        page = null
        this.layer = null
        remove()
        shown = null
    }

    @Command
    fun show(invoke: Invoke) {
        val args = invoke.parseArgs(ShowArgs::class.java)
        activity.runOnUiThread {
            // The layer's own bar stays as it is.
            if (layer != null) return@runOnUiThread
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
        activity.runOnUiThread {
            if (bar != null) build(args)
            layer?.setBackgroundColor(if (night()) 0xFF000000.toInt() else 0xFFFFFFFF.toInt())
            // Mayka's chat stays over the app and its bar.
            if (chatOver) main?.bringToFront()
        }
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
            // Commitarium's own page loaded again under an app's layer: the
            // app is in front again, and its bar stays.
            if (layer != null) {
                settle()
                return@runOnUiThread
            }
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
        val night = night()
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

    /** The picker for a page's file input: the kinds it accepts, a file
     * ending given as its kind, and several files where it takes them. */
    private fun picker(params: WebChromeClient.FileChooserParams): Intent {
        val kinds = params.acceptTypes.mapNotNull { kind ->
            val kind = kind.trim()
            when {
                kind.isEmpty() -> null
                kind.startsWith(".") -> MimeTypeMap.getSingleton().getMimeTypeFromExtension(kind.substring(1))
                else -> kind
            }
        }.distinct()
        val intent = Intent(Intent.ACTION_GET_CONTENT)
        intent.addCategory(Intent.CATEGORY_OPENABLE)
        intent.type = if (kinds.size == 1) kinds[0] else "*/*"
        if (kinds.size > 1) intent.putExtra(Intent.EXTRA_MIME_TYPES, kinds.toTypedArray())
        if (params.mode == WebChromeClient.FileChooserParams.MODE_OPEN_MULTIPLE) {
            intent.putExtra(Intent.EXTRA_ALLOW_MULTIPLE, true)
        }
        return intent
    }

    private fun night() = activity.resources.configuration.uiMode and
        Configuration.UI_MODE_NIGHT_MASK == Configuration.UI_MODE_NIGHT_YES

    private fun dp(value: Int) = (value * activity.resources.displayMetrics.density + 0.5f).toInt()

    private companion object {
        const val PILL = 40
        const val EDGE = 12
        const val TOP = 6
        const val SLIDE = 320L
    }
}
