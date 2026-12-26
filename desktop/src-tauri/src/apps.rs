//! Apps (APPS_PLAN.md): a project the user uses as an app runs in its own
//! window. The window loads Commitarium's own page, told which app it shows;
//! that page frames the running app, so the app's code never reaches
//! Commitarium. The page is served from 127.0.0.1, same-site with the app,
//! so the app's sign-in works (app_pages.rs, ADR-029).
//!
//! A window shows either the real app, the one the user uses, or a preview:
//! a test copy with test data, which the page marks with a bar the app
//! cannot hide, and two ways to the real app (HELPERS_PLAN.md H5). The real
//! app is the project's deployment, a stack apart from the preview with data
//! of its own and no test accounts. On this computer it follows the default
//! branch and opens in a window or the browser (H7); on a server it is
//! deployed explicitly and opens in a browser at its address (ADR-040), so
//! every window there shows the preview.

use std::collections::BTreeMap;
use std::fs;
use std::sync::Mutex;

use serde::Serialize;
use serde_json::{json, Value};
#[cfg(desktop)]
use tauri::webview::NewWindowResponse;
use tauri::{AppHandle, Manager, Url};
#[cfg(desktop)]
use tauri::{WebviewUrl, WebviewWindowBuilder};
use tauri_plugin_opener::OpenerExt;

use crate::app_pages::AppPages;
use crate::host;

/// Checks a project ID, which is limited to letters, digits, and
/// underscores, so it is safe in a window label and a script.
fn valid_project_id(project_id: &str) -> Result<(), String> {
    let valid = project_id.starts_with("prj_")
        && project_id.len() <= 68
        && project_id
            .chars()
            .all(|c| c.is_ascii_alphanumeric() || c == '_');
    if valid {
        Ok(())
    } else {
        Err("not a project ID".into())
    }
}

/// A window label for an app: `app-` and the project ID, or `app-preview-`
/// for its preview, so both can be open at once. Both match the app page's
/// capability (`app-*`).
fn app_window_label(project_id: &str, preview: bool) -> Result<String, String> {
    valid_project_id(project_id)?;
    Ok(if preview {
        format!("app-preview-{project_id}")
    } else {
        format!("app-{project_id}")
    })
}

/// Runs in the app's frame: a click on a link to another site asks for a new
/// window instead, which open_link sends to the user's browser. Followed in
/// the frame, the site would mostly refuse to be framed (GitHub does) and
/// the click would seem to do nothing. A click the app handles itself is
/// left to it.
#[cfg(desktop)]
const LINKS_OUT: &str = r#"
if (window.top !== window) {
  document.addEventListener("click", (event) => {
    if (event.defaultPrevented || event.button !== 0) return;
    const link = event.target instanceof Element ? event.target.closest("a[href]") : null;
    if (!link || link.hasAttribute("download")) return;
    const url = new URL(link.href, location.href);
    const local = ["127.0.0.1", "localhost", "[::1]"].includes(url.hostname);
    if (!/^https?:$/.test(url.protocol) || local) return;
    event.preventDefault();
    window.open(url.href, "_blank", "noopener");
  });
}
"#;

/// A new window the app asks for opens in the user's browser: an app window
/// shows only its app.
#[cfg(desktop)]
fn open_link(app: &AppHandle, url: &Url) {
    if !matches!(url.scheme(), "http" | "https") {
        return;
    }
    if let Err(error) = app.opener().open_url(url.as_str(), None::<&str>) {
        eprintln!("[apps] could not open {url} in the browser: {error}");
    }
}

/// An app's own address with Commitarium's theme as a hint, as the test
/// copy's address carries it (AppWindow.tsx): an app built here starts from
/// it, then keeps a setting of its own. A theme that follows the system is
/// no hint: the app's page sees the system's itself.
fn with_theme(mut address: Url, theme: Option<&str>) -> Url {
    let said = address.query_pairs().any(|(name, _)| name == "theme");
    if let (Some(theme @ ("light" | "dark")), false) = (theme, said) {
        address.query_pairs_mut().append_pair("theme", theme);
    }
    address
}

/// Opens an app's window, or brings it to the front when it is open: the
/// real app's, or with `preview` its preview's. On a server it is always the
/// preview, since the real app there is the deployment.
///
/// It must be async: a synchronous command runs on the main thread, and on
/// Windows creating a window there deadlocks the event loop (Tauri's
/// documented WebView2 limitation), leaving a blank window that cannot be
/// closed and a main window that stops answering.
#[tauri::command]
pub async fn open_app_window(
    app: AppHandle,
    project_id: String,
    title: String,
    preview: Option<bool>,
    theme: Option<String>,
) -> Result<(), String> {
    // An app's page at its own address has no way to read Commitarium's
    // theme itself, and says nothing: the theme held from before stands.
    hold_theme(&app, theme.clone());
    let theme = theme.or_else(|| held_theme(&app));
    let mut preview = preview.unwrap_or(false);
    // Waiting: the window shows how far along the app is and opens the real
    // app once it is live, never the preview's test copy in its place.
    let mut waiting = false;
    // On a server the real app is the deployment, served at its published
    // address behind the server's front door (its sign-in, password and
    // TLS). It opens there as a page of its own, never framed and never
    // through the bridge, so all of that holds as in a browser. An app not
    // deployed yet (just made, or just installed) has no real app: the
    // window waits for it instead, without running the preview, so nobody
    // takes the test copy for the real app.
    if !preview && host::on_server(&app) {
        let real = find_real_app(&app, &project_id).await?;
        if !real.page {
            return Err(NO_PAGE.into());
        }
        match real.address.filter(|_| real.deployed) {
            Some(address) => {
                let address = Url::parse(&address).map_err(|e| e.to_string())?;
                let address = with_theme(address, theme.as_deref());
                let label = app_window_label(&project_id, false)?;
                #[cfg(mobile)]
                let opened = {
                    let _ = label;
                    open_live_in_main(&app, address, &project_id)
                };
                #[cfg(desktop)]
                let opened = open_live_window(&app, &label, &title, address);
                if opened.is_ok() {
                    remember_opened(&app, &project_id, Opened::Window);
                }
                return opened;
            }
            None => {
                preview = true;
                waiting = true;
            }
        }
    }
    let mut label = app_window_label(&project_id, preview)?;
    if waiting {
        // Apart from the test copy's window, which Developer mode opens.
        label = format!("app-wait-{project_id}");
    }
    if !preview {
        remember_opened(&app, &project_id, Opened::Window);
    }
    #[cfg(mobile)]
    let opened = {
        let _ = (label, title);
        let shows = match (waiting, preview) {
            (true, _) => "wait",
            (false, true) => "1",
            (false, false) => "0",
        };
        open_in_main(&app, &project_id, shows)
    };
    #[cfg(desktop)]
    let opened = open_desktop_window(&app, &project_id, &label, &title, preview, waiting);
    opened
}

/// A phone has one window, and the app page refuses to be framed, so the
/// main webview itself goes to the page, told which app by its query
/// (MOBILE_APP_PLAN.md, M5) and what of it to show: the app ("0"), its test
/// copy ("1"), the wait for it to go live ("wait"), or Mayka's chat about
/// it ("chat"). Its "← Apps" bar comes back with `leave_app_page`.
#[cfg(mobile)]
fn open_in_main(app: &AppHandle, project_id: &str, shows: &str) -> Result<(), String> {
    let main = app
        .get_webview_window("main")
        .ok_or("the main window is gone")?;
    let mut page = app
        .try_state::<AppPages>()
        .ok_or("apps are unavailable; restart Commitarium")?
        .page()?;
    // The ID is validated by the caller, so it goes in the query as it is.
    page.query_pairs_mut()
        .append_pair("app", project_id)
        .append_pair("preview", shows);
    if let Some(theme) = held_theme(app) {
        page.query_pairs_mut().append_pair("theme", &theme);
    }
    // Where "← Apps" returns: Commitarium's own page, kept the first time,
    // since the app page opening another app must not overwrite it.
    hold_way_back(app, &main);
    main.navigate(page).map_err(|e| e.to_string())
}

/// A deployed app at its own address, in the phone's main window, with the
/// way back to Commitarium that any other page gets (`page_loaded`). Which
/// app it is stays known while the window is away, for
/// Mayka's button.
#[cfg(mobile)]
fn open_live_in_main(app: &AppHandle, address: Url, project_id: &str) -> Result<(), String> {
    // A phone keeps Commitarium where it is and lays the app over it.
    #[cfg(mobile)]
    {
        app_layer::open(app, &address, project_id)?;
        // Opened from one of the app's other pages (the wait for it to go
        // live): Commitarium itself goes under the layer, since it is what
        // draws Mayka's chat and what the way back shows.
        let main = app
            .get_webview_window("main")
            .ok_or("the main window is gone")?;
        if main.url().is_ok_and(|url| !is_commitarium(&url)) {
            main.navigate(way_back(app)?).map_err(|e| e.to_string())?;
        }
        Ok(())
    }
}

#[cfg(target_os = "android")]
pub(crate) use crate::app_bar_android as app_layer;
#[cfg(target_os = "ios")]
pub(crate) use crate::app_layer_ios as app_layer;

/// Tells Commitarium's own page, under an app's layer, to show Mayka's chat
/// about that app; it answers with `app_chat_shown` once it does.
#[cfg(mobile)]
const APP_CHAT: &str = "app-chat";

/// Asks Commitarium's page to close the chat it shows over an app, as its
/// own way back to the app does (the phone's back, on Android).
#[cfg(target_os = "android")]
pub(crate) fn close_app_chat(app: &AppHandle) -> Result<(), String> {
    use tauri::Emitter;
    app.emit("app-chat-back", ()).map_err(|e| e.to_string())
}

/// Commitarium shows Mayka's chat about the app in the layer over it: its
/// web view slides in over the app.
#[tauri::command]
pub fn app_chat_shown(app: AppHandle) {
    #[cfg(mobile)]
    app_layer::slide_in(&app);
    let _ = app;
}

/// The chat is closed: Commitarium's web view slides away, and the answer
/// comes once it has, so the page under the chat is not seen leaving.
#[tauri::command]
pub async fn app_chat_hidden(app: AppHandle) {
    #[cfg(mobile)]
    {
        app_layer::slide_out(&app);
        let slide = std::time::Duration::from_secs_f64(app_layer::SLIDE);
        tokio::time::sleep(slide).await;
    }
    let _ = app;
}

/// What a phone's main window keeps while it is away from Commitarium: the
/// page it returns to, and the app it shows, when it is one of the user's.
#[cfg(mobile)]
#[derive(Default)]
pub(crate) struct BackFromApp(Mutex<Away>);

#[cfg(mobile)]
#[derive(Default)]
struct Away {
    back: Option<Url>,
    app: Option<ShownApp>,
}

/// Commitarium's theme as the user set it, for its pages at the app page's
/// own address, which cannot read it.
#[derive(Default)]
pub(crate) struct HeldTheme(Mutex<Option<String>>);

/// Keeps the theme the last app was opened with; one that says nothing, or
/// nothing known, leaves it as it was.
fn hold_theme(app: &AppHandle, theme: Option<String>) {
    let Some(theme) = theme.filter(|theme| matches!(theme.as_str(), "light" | "dark" | "system"))
    else {
        return;
    };
    if let Some(held) = app.try_state::<HeldTheme>() {
        if let Ok(mut held) = held.0.lock() {
            *held = Some(theme);
        }
    }
}

fn held_theme(app: &AppHandle) -> Option<String> {
    app.try_state::<HeldTheme>()
        .and_then(|held| held.0.lock().ok().and_then(|held| held.clone()))
}

#[cfg(mobile)]
#[derive(Clone)]
struct ShownApp {
    project_id: String,
    /// The app's own origin: a page anywhere else is not the app.
    origin: String,
}

#[cfg(mobile)]
fn show_app(app: &AppHandle, shown: Option<ShownApp>) {
    if let Some(away) = app.try_state::<BackFromApp>() {
        if let Ok(mut away) = away.0.lock() {
            away.app = shown;
        }
    }
}

/// The app the main window shows at its own address, if any.
#[cfg(mobile)]
fn shown_app(app: &AppHandle) -> Option<ShownApp> {
    app.try_state::<BackFromApp>()
        .and_then(|away| away.0.lock().ok().and_then(|away| away.app.clone()))
}

/// Mayka's button in the bar over a deployed app: the main window goes to
/// Commitarium's page for that app, showing her chat about it. Closing the
/// chat opens the app again.
#[cfg(mobile)]
pub(crate) fn open_mayka_from_app(app: &AppHandle) -> Result<(), String> {
    #[cfg(mobile)]
    if let Some(project_id) = app_layer::shows() {
        use tauri::Emitter;
        return app.emit(APP_CHAT, project_id).map_err(|e| e.to_string());
    }
    let shown = shown_app(app).ok_or("no app is open")?;
    open_in_main(app, &shown.project_id, "chat")
}

#[cfg(mobile)]
fn is_app_page(app: &AppHandle, url: &Url) -> bool {
    app.try_state::<AppPages>()
        .is_some_and(|pages| pages.shows_page(url))
}

/// Brings the main window back from an app's page to Commitarium, where it
/// was before the first app opened.
#[cfg(mobile)]
pub(crate) fn return_from_app(app: &AppHandle) -> Result<(), String> {
    // An app in a layer of its own: Commitarium is under it, as it was.
    #[cfg(mobile)]
    if app_layer::shows().is_some() {
        use tauri::Emitter;
        app_layer::close(app);
        // A chat about the app still drawn under it goes with it.
        let _ = app.emit(APP_CHAT, "");
        return Ok(());
    }
    let main = app
        .get_webview_window("main")
        .ok_or("the main window is gone")?;
    show_app(app, None);
    main.navigate(way_back(app)?).map_err(|e| e.to_string())
}

/// Opens one of the server's pages inside the phone app: Forgejo, reached
/// through the bridge, which stops while another app is in front, so the
/// browser cannot have it (MOBILE_APP_PLAN.md, M4b). Only the bridge's own
/// Forgejo address is opened; the page gets a way back (`page_loaded`).
#[tauri::command]
pub async fn open_in_app(app: AppHandle, url: String) -> Result<(), String> {
    #[cfg(mobile)]
    {
        let url = Url::parse(&url).map_err(|e| e.to_string())?;
        let forgejo = crate::host::forgejo_address(app.clone())
            .await?
            .ok_or("this page opens only from a server")?;
        let forgejo = Url::parse(&forgejo).map_err(|e| e.to_string())?;
        if url.origin() != forgejo.origin() {
            return Err("only the server's own pages open here".into());
        }
        let main = app
            .get_webview_window("main")
            .ok_or("the main window is gone")?;
        hold_way_back(&app, &main);
        show_app(&app, None);
        main.navigate(url).map_err(|e| e.to_string())
    }
    #[cfg(desktop)]
    {
        let _ = (app, url);
        Err("a computer opens these in the browser".into())
    }
}

/// Keeps where the main window is, to come back to, unless it is already
/// away from Commitarium's own page.
#[cfg(mobile)]
fn hold_way_back(app: &AppHandle, main: &tauri::WebviewWindow) {
    let Ok(current) = main.url() else {
        return;
    };
    if !is_commitarium(&current) {
        return;
    }
    if let Some(away) = app.try_state::<BackFromApp>() {
        if let Ok(mut away) = away.0.lock() {
            away.back = Some(current);
        }
    }
}

/// Commitarium's own page in the main window.
#[cfg(mobile)]
fn is_commitarium(url: &Url) -> bool {
    matches!(url.scheme(), "tauri") || url.host_str() == Some("tauri.localhost")
}

/// Where the main window comes back to from another page.
#[cfg(mobile)]
fn way_back(app: &AppHandle) -> Result<Url, String> {
    let held = app
        .try_state::<BackFromApp>()
        .and_then(|away| away.0.lock().ok().and_then(|mut away| away.back.take()));
    match held {
        Some(url) => Ok(url),
        None => Url::parse(if cfg!(target_os = "android") {
            "http://tauri.localhost/"
        } else {
            "tauri://localhost/"
        })
        .map_err(|e| e.to_string()),
    }
}

/// A page other than Commitarium's own, and other than an app's (which has
/// its own bar), in the phone's main window: it gets a way back, since a
/// phone app has no address bar or back button of its own.
///
/// On an iPhone that is Commitarium's own bar above the page, with Mayka's
/// button when the page is an app of the user's (app_bar_ios.rs). It is
/// decided as the page starts to show, so the bar comes and goes with the
/// page, and the page gets nothing. Android lays the same two pills over
/// the page, without the bar behind them (app_bar_android.rs).
#[cfg(mobile)]
pub(crate) fn page_loaded(webview: &tauri::Webview, url: &Url) {
    if webview.label() != "main" {
        return;
    }
    let app = webview.app_handle();
    let away = !is_commitarium(url) && !is_app_page(app, url);
    // Mayka's button only over the app itself: a page it led to elsewhere
    // gets the plain bar.
    let mayka = away
        && shown_app(app).is_some_and(|shown| shown.origin == url.origin().ascii_serialization());
    #[cfg(target_os = "ios")]
    if away {
        crate::app_bar_ios::show(webview, mayka);
    } else {
        crate::app_bar_ios::hide(webview);
        // Commitarium's own page, loaded again under an app's layer.
        if is_commitarium(url) && crate::app_layer_ios::shows().is_some() {
            crate::app_layer_ios::settle(app);
        }
    }
    #[cfg(target_os = "android")]
    if away {
        crate::app_bar_android::show(mayka);
    } else {
        crate::app_bar_android::hide();
    }
}

/// Leaves an app's page: on a phone the main window goes back to
/// Commitarium, which reloads with the user's drafts kept; on a computer the
/// app's own window closes.
#[tauri::command]
pub fn leave_app_page(app: AppHandle, window: tauri::WebviewWindow) -> Result<(), String> {
    #[cfg(mobile)]
    {
        let _ = window;
        return_from_app(&app)
    }
    #[cfg(desktop)]
    {
        let _ = app;
        if window.label().starts_with("app-") {
            window.close().map_err(|e| e.to_string())
        } else {
            Err("only an app's window leaves its app".into())
        }
    }
}

#[cfg(desktop)]
fn open_desktop_window(
    app: &AppHandle,
    project_id: &str,
    label: &str,
    title: &str,
    preview: bool,
    waiting: bool,
) -> Result<(), String> {
    let app = app.clone();
    if let Some(window) = app.get_webview_window(label) {
        let _ = window.unminimize();
        return window.set_focus().map_err(|e| e.to_string());
    }
    let title = title.trim();
    let title = if title.is_empty() { "App" } else { title };
    let title = if preview && !waiting {
        format!("{title} · Test copy")
    } else {
        title.to_string()
    };
    // The ID is validated above, so it is safe inside the script. The page
    // reads which window it is from here, set before any of its code runs;
    // the framed app is another origin and cannot change it.
    let script = format!(
        "window.__COMMITARIUM_APP__ = \"{project_id}\"; window.__COMMITARIUM_PREVIEW__ = {preview}; \
         window.__COMMITARIUM_WAITING__ = {waiting};"
    );
    let mut page = app
        .try_state::<AppPages>()
        .ok_or("app windows are unavailable; see the desktop's log")?
        .page()?;
    // The window's own page follows Commitarium's theme (main.tsx).
    if let Some(theme) = held_theme(&app) {
        page.query_pairs_mut().append_pair("theme", &theme);
    }
    WebviewWindowBuilder::new(&app, label, WebviewUrl::External(page))
        .title(title)
        .inner_size(1100.0, 780.0)
        .min_inner_size(480.0, 360.0)
        .initialization_script(&script)
        .initialization_script_for_all_frames(LINKS_OUT)
        .on_new_window({
            let app = app.clone();
            move |url, _| {
                open_link(&app, &url);
                NewWindowResponse::Deny
            }
        })
        // Files dropped on a composer reach the page, to attach them.
        .disable_drag_drop_handler()
        .build()
        .map(|_| ())
        .map_err(|e| e.to_string())
}

/// A deployed app at its own address, in a window of its own on a computer:
/// the page is the app's, with no access to Commitarium.
#[cfg(desktop)]
fn open_live_window(app: &AppHandle, label: &str, title: &str, address: Url) -> Result<(), String> {
    if let Some(window) = app.get_webview_window(label) {
        // One left open from before may show another address.
        if window.url().ok().map(|url| url.origin()) != Some(address.origin()) {
            let _ = window.navigate(address);
        }
        let _ = window.unminimize();
        return window.set_focus().map_err(|e| e.to_string());
    }
    let title = title.trim();
    WebviewWindowBuilder::new(app, label, WebviewUrl::External(address))
        .title(if title.is_empty() { "App" } else { title })
        .inner_size(1100.0, 780.0)
        .min_inner_size(480.0, 360.0)
        // The app may go anywhere it signs in through, but never to
        // Commitarium's own app pages, which would act for it.
        .on_navigation({
            let app = app.clone();
            move |url| {
                !app.try_state::<AppPages>()
                    .is_some_and(|pages| pages.shows_page(url))
            }
        })
        .on_new_window({
            let app = app.clone();
            move |url, _| {
                open_link(&app, &url);
                NewWindowResponse::Deny
            }
        })
        // Files dropped on the app reach it, as in a browser.
        .disable_drag_drop_handler()
        .build()
        .map(|_| ())
        .map_err(|e| e.to_string())
}

/// How the user last opened an app's real app: the preview bar and the Apps
/// page put that button first.
#[derive(Clone, Copy, Debug, PartialEq, Serialize)]
#[serde(rename_all = "snake_case")]
enum Opened {
    Window,
    Browser,
}

impl Opened {
    fn name(self) -> &'static str {
        match self {
            Opened::Window => "window",
            Opened::Browser => "browser",
        }
    }

    fn read(name: &str) -> Option<Self> {
        match name {
            "window" => Some(Opened::Window),
            "browser" => Some(Opened::Browser),
            _ => None,
        }
    }
}

/// Where the choices are kept: a file of their own, since the main window
/// and app windows are different origins and share no browser storage.
const OPENED_FILE: &str = "real-app-opened.json";
/// Orders changes to the file.
static OPENED: Mutex<()> = Mutex::new(());

fn read_opened(app: &AppHandle) -> BTreeMap<String, String> {
    crate::desktop_services::app_data_dir(app)
        .ok()
        .and_then(|dir| fs::read(dir.join(OPENED_FILE)).ok())
        .and_then(|body| serde_json::from_slice(&body).ok())
        .unwrap_or_default()
}

fn last_opened(app: &AppHandle, project_id: &str) -> Option<Opened> {
    Opened::read(read_opened(app).get(project_id)?)
}

/// Remembers the choice. A choice that cannot be saved is only a lost
/// ordering, so it is logged, never in the way of opening.
fn remember_opened(app: &AppHandle, project_id: &str, how: Opened) {
    let Ok(_held) = OPENED.lock() else {
        return;
    };
    let mut choices = read_opened(app);
    if choices.get(project_id).map(String::as_str) == Some(how.name()) {
        return;
    }
    choices.insert(project_id.to_string(), how.name().to_string());
    let saved = crate::desktop_services::app_data_dir(app).and_then(|dir| {
        let body = serde_json::to_vec(&choices).map_err(|e| e.to_string())?;
        fs::write(dir.join(OPENED_FILE), body).map_err(|e| e.to_string())
    });
    if let Err(error) = saved {
        eprintln!("[apps] could not remember how an app was opened: {error}");
    }
}

/// What the preview bar and the Apps page need to offer the real app.
#[derive(Debug, PartialEq, Serialize)]
pub struct RealApp {
    /// Whether the window shows a server, where the real app is the
    /// deployment, opened at its published address.
    on_server: bool,
    /// On a server: whether the app is deployed.
    deployed: bool,
    /// Its address for the browser, when known: on this computer while it
    /// runs, on a server once it has an address.
    address: Option<String>,
    /// The button the user used last for it.
    last: Option<Opened>,
    /// False for an API, which has nothing to open: its Compose file
    /// declares `page: false` (WORKSPACE_NETWORK_PLAN.md, step 2).
    page: bool,
}

/// What opening an API answers, since it has no page.
const NO_PAGE: &str = "Nothing to open: this project is an API.";

/// Whether a deployment has a page, from its state while it runs or else
/// from its last deploy. Unknown is yes: every app had one before.
fn has_page(status: &Value, current: &Value) -> bool {
    status["page"] != false && current["page"] != false
}

/// The address of a running preview's open port, as the windows pick it.
fn primary_url(status: &Value) -> Option<&str> {
    if status["state"] != "running" {
        return None;
    }
    let urls = status["urls"].as_array()?;
    urls.iter()
        .find(|u| u["open"] == true)
        .or_else(|| urls.first())
        .and_then(|u| u["url"].as_str())
}

/// The real app's address on this computer: its running deployment, on
/// loopback over http only.
fn local_address(status: &Value) -> Option<String> {
    let url = Url::parse(primary_url(status)?).ok()?;
    (url.scheme() == "http" && url.host_str() == Some("127.0.0.1")).then(|| url.to_string())
}

/// The state of the project's deployment, from the host's list: `null`
/// when it is not running.
fn deployment_status(deployments: &Value, project_id: &str) -> Value {
    deployments
        .as_array()
        .and_then(|all| all.iter().find(|d| d["project_id"] == project_id))
        .map(|d| d["status"].clone())
        .unwrap_or(Value::Null)
}

/// Whether a server's deploy page has the project deployed.
fn is_deployed(page: &Value) -> bool {
    !page["deployment"]["current"].is_null()
}

/// The project's main published address on its deploy page, http(s) only.
fn published_address(page: &Value) -> Option<String> {
    let url = Url::parse(page["published"]["url"].as_str()?).ok()?;
    matches!(url.scheme(), "http" | "https").then(|| url.to_string())
}

/// Finds the real app's address from the host, never from a page.
async fn find_real_app(app: &AppHandle, project_id: &str) -> Result<RealApp, String> {
    valid_project_id(project_id)?;
    let on_server = host::on_server(app);
    let (deployed, address, page) = if on_server {
        // The ID is checked above, so it goes in the query as it is. Only
        // the versions already kept: opening an app never waits on the
        // coordinator.
        let page = host::get(
            app,
            &format!("/v1/publishing/app?project_id={project_id}&versions=kept"),
        )
        .await?;
        let deployed = is_deployed(&page);
        (
            deployed,
            deployed.then(|| published_address(&page)).flatten(),
            has_page(
                &page["deployment"]["status"],
                &page["deployment"]["current"],
            ),
        )
    } else {
        let deployments = host::get(app, "/v1/deployments").await?;
        let own = deployments
            .as_array()
            .and_then(|all| all.iter().find(|d| d["project_id"] == project_id))
            .cloned()
            .unwrap_or(Value::Null);
        (
            false,
            local_address(&own["status"]),
            has_page(&own["status"], &own["current"]),
        )
    };
    Ok(RealApp {
        on_server,
        deployed,
        address,
        last: last_opened(app, project_id),
        page,
    })
}

/// The real app of a project, for the preview bar and the Apps page.
#[tauri::command]
pub async fn real_app(app: AppHandle, project_id: String) -> Result<RealApp, String> {
    find_real_app(&app, &project_id).await
}

/// The real app's state on this computer: its deployment's, or `null` when
/// it is not running. The real app's window follows it.
#[tauri::command]
pub async fn real_app_status(app: AppHandle, project_id: String) -> Result<Value, String> {
    valid_project_id(&project_id)?;
    let deployments = host::get(&app, "/v1/deployments").await?;
    Ok(deployment_status(&deployments, &project_id))
}

/// Starts the real app on this computer, or moves it to the default
/// branch's head, keeping its data; one already up at the head is left as
/// it is. On a server the real app is deployed from the Deploy card, never
/// from a window.
#[tauri::command]
pub async fn start_real_app(app: AppHandle, project_id: String) -> Result<Value, String> {
    valid_project_id(&project_id)?;
    if host::on_server(&app) {
        return Err("On a server the app is deployed from its Deploy card.".into());
    }
    let body = json!({ "project_id": project_id });
    host::post(&app, "/v1/deployments/follow", body).await
}

/// Opens the real app in the user's browser. The address is looked up here,
/// so a page (an app window's is a remote origin) can only open an app's own
/// known address, never one it names.
#[tauri::command]
pub async fn open_real_app_in_browser(app: AppHandle, project_id: String) -> Result<(), String> {
    let real = find_real_app(&app, &project_id).await?;
    if !real.page {
        return Err(NO_PAGE.into());
    }
    let Some(address) = real.address else {
        return Err(if real.on_server {
            "The app has no address on the server yet.".into()
        } else {
            "The app isn't running yet.".into()
        });
    };
    app.opener()
        .open_url(address.as_str(), None::<&str>)
        .map_err(|e| format!("could not open the browser: {e}"))?;
    remember_opened(&app, &project_id, Opened::Browser);
    Ok(())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn an_api_is_told_from_its_state_or_its_last_deploy() {
        use serde_json::json;
        // Unknown is a page: an older host says nothing.
        assert!(has_page(&Value::Null, &Value::Null));
        assert!(has_page(
            &json!({"state": "running"}),
            &json!({"commit_id": "a"})
        ));
        assert!(!has_page(
            &json!({"state": "running", "page": false}),
            &Value::Null
        ));
        // Stopped, the last deploy still says so.
        assert!(!has_page(
            &Value::Null,
            &json!({"commit_id": "a", "page": false})
        ));
    }

    #[test]
    fn an_app_at_its_own_address_is_told_a_chosen_theme_only() {
        let address = || Url::parse("https://plants.example/start?x=1").unwrap();
        assert_eq!(
            with_theme(address(), Some("dark")).as_str(),
            "https://plants.example/start?x=1&theme=dark"
        );
        assert_eq!(with_theme(address(), Some("system")), address());
        assert_eq!(with_theme(address(), None), address());
        let said = Url::parse("https://plants.example/?theme=light").unwrap();
        assert_eq!(with_theme(said.clone(), Some("dark")), said);
    }

    #[test]
    fn app_windows_are_named_by_a_valid_project_id_only() {
        assert_eq!(
            app_window_label("prj_abc123", false).unwrap(),
            "app-prj_abc123"
        );
        assert_eq!(
            app_window_label("prj_abc123", true).unwrap(),
            "app-preview-prj_abc123"
        );
        assert!(app_window_label("prj_x\";alert(1)", false).is_err());
        assert!(app_window_label("other", true).is_err());
    }

    #[test]
    fn the_local_address_is_the_running_open_port_on_loopback() {
        let status = json!({
            "state": "running",
            "urls": [
                { "url": "http://127.0.0.1:5000", "open": false },
                { "url": "http://127.0.0.1:5001", "open": true },
            ],
        });
        assert_eq!(
            local_address(&status).as_deref(),
            Some("http://127.0.0.1:5001/")
        );
        let first = json!({ "state": "running", "urls": [{ "url": "http://127.0.0.1:5000", "open": false }] });
        assert_eq!(
            local_address(&first).as_deref(),
            Some("http://127.0.0.1:5000/")
        );
        let starting = json!({ "state": "starting", "urls": [{ "url": "http://127.0.0.1:5000", "open": true }] });
        assert_eq!(local_address(&starting), None);
        assert_eq!(local_address(&Value::Null), None);
        let elsewhere = json!({ "state": "running", "urls": [{ "url": "http://evil.example:80", "open": true }] });
        assert_eq!(local_address(&elsewhere), None);
        let other_scheme =
            json!({ "state": "running", "urls": [{ "url": "file:///etc/passwd", "open": true }] });
        assert_eq!(local_address(&other_scheme), None);
    }

    #[test]
    fn the_real_app_is_the_projects_deployment() {
        let deployments = json!([
            { "project_id": "prj_a", "status": { "state": "running", "urls": [{ "url": "http://127.0.0.1:5005", "open": true }] } },
            { "project_id": "prj_b", "status": null },
        ]);
        assert_eq!(
            local_address(&deployment_status(&deployments, "prj_a")).as_deref(),
            Some("http://127.0.0.1:5005/")
        );
        assert_eq!(deployment_status(&deployments, "prj_b"), Value::Null);
        assert_eq!(deployment_status(&deployments, "prj_c"), Value::Null);
        assert_eq!(deployment_status(&Value::Null, "prj_a"), Value::Null);
    }

    #[test]
    fn a_server_app_is_deployed_while_it_has_a_current_version() {
        let deployed = json!({ "deployment": {
            "current": { "commit_id": "c1", "deployed_at": 1 }, "state": "running"
        }});
        let stopped = json!({ "deployment": { "current": null, "state": "stopped" } });
        assert!(is_deployed(&deployed));
        assert!(!is_deployed(&stopped));
        assert!(!is_deployed(&Value::Null));
    }

    #[test]
    fn a_server_app_opens_at_its_main_published_address_only() {
        let at = |url: &str| json!({ "published": { "project_id": "prj_a", "url": url } });
        assert_eq!(
            published_address(&at("https://todo.example.com")).as_deref(),
            Some("https://todo.example.com/")
        );
        assert_eq!(published_address(&at("")), None);
        assert_eq!(published_address(&at("javascript:alert(1)")), None);
        assert_eq!(published_address(&json!({ "published": null })), None);
    }

    #[test]
    fn choices_are_read_back_by_name() {
        for how in [Opened::Window, Opened::Browser] {
            assert_eq!(Opened::read(how.name()), Some(how));
        }
        assert_eq!(Opened::read("other"), None);
    }
}
