//! The pages of app windows, served from 127.0.0.1 (ADR-029). An app's
//! preview runs on 127.0.0.1 too, so the app its window frames is same-site
//! with the page around it: WebKit then keeps the app's cookies and storage,
//! and its sign-in works. Same-site is not same-origin: the port differs, so
//! the app still cannot read the page or call Commitarium's commands.
//!
//! The page is Commitarium's own frontend. In a release a small server on a
//! random 127.0.0.1 port serves the bundled files, and only those; in
//! development Vite serves them on 127.0.0.1. Either way the page is a
//! remote origin to Tauri, so it reaches only the commands its capability
//! grants (`app-page` in permissions/windows.toml), never Docker control,
//! backups, imports, or publishing.

use std::sync::atomic::{AtomicBool, Ordering};
use std::sync::{Arc, Mutex};
use std::thread::{self, JoinHandle};

use commitarium_host::bridge::Bridge;
use tauri::ipc::CapabilityBuilder;
use tauri::{AppHandle, Manager, Url};

/// The coordinator, which the page calls through the HTTP plugin.
const COORDINATOR: &str = "http://127.0.0.1:47080/*";

/// Where the app windows' pages are served from.
pub(crate) struct AppPages {
    base: Url,
    /// A secret the server sends in every reply, so a phone that comes back
    /// can tell its own server from another one on the port.
    #[cfg_attr(desktop, allow(dead_code))]
    token: String,
    /// The server, to close it before listening again (none under Vite).
    #[cfg_attr(desktop, allow(dead_code))]
    running: Mutex<Option<Running>>,
    /// Off once the page server is lost and could not come back: no window
    /// is sent to a port it no longer owns.
    up: AtomicBool,
}

#[cfg_attr(desktop, allow(dead_code))]
struct Running {
    server: Arc<tiny_http::Server>,
    thread: JoinHandle<()>,
}

/// The header that carries the token.
const TOKEN_HEADER: &str = "X-Commitarium-Page";

impl AppPages {
    /// The page an app window loads.
    pub(crate) fn page(&self) -> Result<Url, String> {
        if !self.up.load(Ordering::SeqCst) {
            return Err("apps are unavailable until Commitarium restarts".into());
        }
        Ok(self.base.join("index.html").expect("a valid base URL"))
    }

    /// Whether a URL is on the page's origin.
    #[cfg_attr(desktop, allow(dead_code))]
    pub(crate) fn shows_page(&self, url: &Url) -> bool {
        url.origin() == self.base.origin()
    }
}

/// Brings the page server back on its own port when iOS has taken its
/// socket while the app was in the background (MOBILE_APP_PLAN.md, M3): the
/// port is in every capability and bridge allowance, so it cannot change.
/// Like the bridges, the old server is closed first and the bind is retried
/// while its socket goes. A phone showing the page gets it again; if the
/// port cannot be had back, apps stay closed and the phone returns to
/// Commitarium, since another server on that port would get the page's
/// commands.
#[cfg(mobile)]
pub(crate) fn rearm(app: &AppHandle) {
    use std::time::Duration;
    if tauri::is_dev() {
        return;
    }
    let Some(pages) = app.try_state::<AppPages>() else {
        return;
    };
    let Some(port) = pages.base.port() else {
        return;
    };
    // One rearm at a time: Resumed and Focused can both come on one return.
    let Ok(mut running) = pages.running.lock() else {
        return;
    };
    if answers_as_ours(port, &pages.token) {
        return;
    }
    if let Some(old) = running.take() {
        old.server.unblock();
        let _ = old.thread.join();
    }
    let mut served = Err(String::new());
    for _ in 0..10 {
        served = serve(app.clone(), port, pages.token.clone());
        if served.is_ok() {
            break;
        }
        thread::sleep(Duration::from_millis(100));
    }
    let main = app.get_webview_window("main");
    let showing = main
        .as_ref()
        .and_then(|main| main.url().ok())
        .is_some_and(|url| pages.shows_page(&url));
    match served {
        Ok((_, server)) => {
            *running = Some(server);
            pages.up.store(true, Ordering::SeqCst);
            if let (true, Some(main)) = (showing, main) {
                let _ = main.reload();
            }
        }
        Err(error) => {
            eprintln!("[app-pages] could not serve app pages again on port {port}: {error}");
            pages.up.store(false, Ordering::SeqCst);
            drop(running);
            if showing {
                let _ = crate::apps::return_from_app(app);
            }
        }
    }
}

/// Whether the server on the port is this one: it sends the token.
#[cfg(mobile)]
fn answers_as_ours(port: u16, token: &str) -> bool {
    use std::io::{Read, Write};
    use std::net::{SocketAddr, TcpStream};
    use std::time::Duration;
    let address = SocketAddr::from(([127, 0, 0, 1], port));
    let Ok(mut stream) = TcpStream::connect_timeout(&address, Duration::from_millis(500)) else {
        return false;
    };
    let _ = stream.set_read_timeout(Some(Duration::from_millis(500)));
    let _ = stream.set_write_timeout(Some(Duration::from_millis(500)));
    let request = format!("HEAD / HTTP/1.1\r\nHost: 127.0.0.1:{port}\r\nConnection: close\r\n\r\n");
    if stream.write_all(request.as_bytes()).is_err() {
        return false;
    }
    let mut reply = Vec::new();
    let _ = stream.take(8192).read_to_end(&mut reply);
    carries_token(&String::from_utf8_lossy(&reply), token)
}

/// Whether a reply's headers carry the token.
#[cfg_attr(desktop, allow(dead_code))]
fn carries_token(reply: &str, token: &str) -> bool {
    let expected = format!("{TOKEN_HEADER}: {token}");
    reply
        .lines()
        .take_while(|line| !line.is_empty())
        .any(|line| line.trim().eq_ignore_ascii_case(&expected))
}

/// A fresh secret for the page server's replies.
fn new_token() -> Result<String, String> {
    let mut bytes = [0u8; 16];
    getrandom::fill(&mut bytes).map_err(|e| e.to_string())?;
    Ok(bytes.iter().map(|b| format!("{b:02x}")).collect())
}

/// Serves the pages (or finds Vite's) and grants their origin its commands.
/// App windows cannot open without it, so a failure is logged and the rest
/// of Commitarium runs on.
pub(crate) fn start(app: &AppHandle) {
    let token = match new_token() {
        Ok(token) => token,
        Err(error) => {
            eprintln!("[app-pages] app windows are unavailable: {error}");
            return;
        }
    };
    let served = if tauri::is_dev() {
        dev_base(app).map(|base| (base, None))
    } else {
        serve(app.clone(), 0, token.clone()).map(|(base, running)| (base, Some(running)))
    };
    let (base, running) = match served {
        Ok(served) => served,
        Err(error) => {
            eprintln!("[app-pages] app windows are unavailable: {error}");
            return;
        }
    };
    if let Err(error) = app.add_capability(capability("app-page", &base, COORDINATOR)) {
        eprintln!("[app-pages] could not grant the app windows' page its commands: {error}");
        return;
    }
    app.manage(AppPages {
        base,
        token,
        running: Mutex::new(running),
        up: AtomicBool::new(true),
    });
    for bridge in crate::host::open_bridges(app) {
        admit_server(app, &bridge);
    }
}

/// Lets app windows' pages reach a server's coordinator through its bridge:
/// the capability's scope, and the bridge's check of their origin, which is
/// only known once they are served.
pub(crate) fn admit_server(app: &AppHandle, bridge: &Bridge) {
    let Some(pages) = app.try_state::<AppPages>() else {
        // Not served yet: `start` admits it.
        return;
    };
    let base = pages.base.clone();
    bridge.allow_origin(base.as_str().trim_end_matches('/').to_string());
    let scope = format!("{}/*", bridge.coordinator_url());
    let id = format!(
        "app-page-{}",
        bridge.base_url().rsplit(':').next().unwrap_or_default()
    );
    if let Err(error) = app.add_capability(capability(&id, &base, &scope)) {
        eprintln!("[app-pages] could not let app windows reach a server: {error}");
    }
}

/// The capability of an app window's page: its exact origin, port included,
/// so the app on another port matches none of it. On a phone the main window
/// shows the page itself (M5), at that origin only.
fn capability(id: &str, base: &Url, scope: &str) -> CapabilityBuilder {
    let scopes = vec![serde_json::json!({ "url": scope })];
    let windows: &[&str] = if cfg!(mobile) {
        &["app-*", "main"]
    } else {
        &["app-*"]
    };
    CapabilityBuilder::new(id)
        .remote(origin_pattern(base))
        .local(false)
        .windows(windows.iter().copied())
        .permission("core:default")
        .permission("opener:default")
        .permission_scoped("http:default", scopes, Vec::<serde_json::Value>::new())
        .permission("app-page")
}

/// The page's origin as a URL pattern: scheme, host, and port exactly.
fn origin_pattern(base: &Url) -> String {
    format!("{}*", base.as_str())
}

/// Vite's address, on 127.0.0.1 (vite.config.ts listens there).
fn dev_base(app: &AppHandle) -> Result<Url, String> {
    let mut url = app
        .config()
        .build
        .dev_url
        .clone()
        .ok_or("no devUrl configured")?;
    url.set_host(Some("127.0.0.1"))
        .map_err(|e| format!("devUrl: {e}"))?;
    url.set_path("/");
    Ok(url)
}

/// Serves the bundled frontend on a 127.0.0.1 port: a random one at first
/// (`0`), the same one again after the phone's background took it.
fn serve(app: AppHandle, port: u16, token: String) -> Result<(Url, Running), String> {
    let server = tiny_http::Server::http(format!("127.0.0.1:{port}")).map_err(|e| e.to_string())?;
    let server = Arc::new(server);
    let port = server
        .server_addr()
        .to_ip()
        .ok_or("the server has no IP address")?
        .port();
    let host = format!("127.0.0.1:{port}");
    let base = Url::parse(&format!("http://{host}/")).map_err(|e| e.to_string())?;
    let resolver = app.asset_resolver();
    let serving = Arc::clone(&server);
    let thread = thread::Builder::new()
        .name("app-pages".into())
        .spawn(move || {
            let server = serving;
            for request in server.incoming_requests() {
                let host_header = request
                    .headers()
                    .iter()
                    .find(|h| h.field.equiv("Host"))
                    .map(|h| h.value.as_str().to_string());
                let reply = answer(
                    request.method(),
                    host_header.as_deref(),
                    request.url(),
                    &host,
                    |path| {
                        resolver
                            .get(path.to_string())
                            .map(|asset| (asset.bytes, asset.mime_type))
                    },
                );
                let mut response = reply.into_response();
                if let Ok(header) =
                    tiny_http::Header::from_bytes(TOKEN_HEADER.as_bytes(), token.as_bytes())
                {
                    response.add_header(header);
                }
                let _ = request.respond(response);
            }
        })
        .map_err(|e| e.to_string())?;
    Ok((base, Running { server, thread }))
}

/// What the server answers, kept apart from the socket to be tested.
#[derive(Debug)]
struct Reply {
    status: u16,
    content_type: String,
    body: Vec<u8>,
    head: bool,
}

impl Reply {
    fn error(status: u16) -> Self {
        Reply {
            status,
            content_type: "text/plain; charset=utf-8".into(),
            body: Vec::new(),
            head: false,
        }
    }

    fn into_response(self) -> tiny_http::Response<std::io::Cursor<Vec<u8>>> {
        let length = self.body.len();
        let body = if self.head { Vec::new() } else { self.body };
        let mut response = tiny_http::Response::from_data(body).with_status_code(self.status);
        for (field, value) in headers(&self.content_type) {
            if let Ok(header) = tiny_http::Header::from_bytes(field.as_bytes(), value.as_bytes()) {
                response.add_header(header);
            }
        }
        if self.head {
            if let Ok(header) =
                tiny_http::Header::from_bytes(&b"Content-Length"[..], length.to_string().as_bytes())
            {
                response.add_header(header);
            }
        }
        response
    }
}

/// Every response's headers. The page is never framed (an app must not
/// wrap it to borrow its commands), never sniffed, and never cached, so an
/// update's files replace the old ones.
fn headers(content_type: &str) -> Vec<(&'static str, String)> {
    vec![
        ("Content-Type", content_type.to_string()),
        ("Content-Security-Policy", "frame-ancestors 'none'".into()),
        ("X-Frame-Options", "DENY".into()),
        ("X-Content-Type-Options", "nosniff".into()),
        ("Cache-Control", "no-store".into()),
        ("Referrer-Policy", "no-referrer".into()),
    ]
}

/// Answers one request: only GET and HEAD, only for this server's own host
/// (no other name rebound to 127.0.0.1), and only the bundled files.
fn answer(
    method: &tiny_http::Method,
    host_header: Option<&str>,
    url: &str,
    host: &str,
    resolve: impl Fn(&str) -> Option<(Vec<u8>, String)>,
) -> Reply {
    let head = match method {
        tiny_http::Method::Get => false,
        tiny_http::Method::Head => true,
        _ => return Reply::error(405),
    };
    if host_header != Some(host) {
        return Reply::error(421);
    }
    let path = url.split(['?', '#']).next().unwrap_or("/");
    if !path.starts_with('/') || path.contains("..") || path.contains('\\') {
        return Reply::error(404);
    }
    let path = if path == "/" { "/index.html" } else { path };
    match resolve(path) {
        Some((body, content_type)) => Reply {
            status: 200,
            content_type,
            body,
            head,
        },
        None => Reply::error(404),
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    const HOST: &str = "127.0.0.1:4100";

    fn files(path: &str) -> Option<(Vec<u8>, String)> {
        (path == "/index.html" || path == "/assets/app.js")
            .then(|| (path.as_bytes().to_vec(), "text/html".to_string()))
    }

    fn get(host: Option<&str>, url: &str) -> Reply {
        answer(&tiny_http::Method::Get, host, url, HOST, files)
    }

    #[test]
    fn serves_the_bundled_files_and_the_page_at_the_root() {
        let page = get(Some(HOST), "/?app=1");
        assert_eq!(
            (page.status, page.body.as_slice()),
            (200, &b"/index.html"[..])
        );
        assert_eq!(get(Some(HOST), "/assets/app.js").status, 200);
        assert_eq!(get(Some(HOST), "/missing.js").status, 404);
    }

    #[test]
    fn answers_only_its_own_host() {
        assert_eq!(get(Some("localhost:4100"), "/").status, 421);
        assert_eq!(get(Some("evil.example:4100"), "/").status, 421);
        assert_eq!(get(None, "/").status, 421);
    }

    #[test]
    fn serves_nothing_outside_the_bundle_and_reads_only() {
        assert_eq!(get(Some(HOST), "/../secret").status, 404);
        assert_eq!(get(Some(HOST), "/assets/..%2f..\\x").status, 404);
        let post = answer(&tiny_http::Method::Post, Some(HOST), "/", HOST, files);
        assert_eq!(post.status, 405);
        let head = answer(&tiny_http::Method::Head, Some(HOST), "/", HOST, files);
        assert!(head.head && head.status == 200);
    }

    #[test]
    fn the_page_is_never_framed_sniffed_or_cached() {
        let headers = headers("text/html");
        for expected in [
            ("Content-Security-Policy", "frame-ancestors 'none'"),
            ("X-Frame-Options", "DENY"),
            ("X-Content-Type-Options", "nosniff"),
            ("Cache-Control", "no-store"),
        ] {
            assert!(
                headers.iter().any(|(f, v)| (*f, v.as_str()) == expected),
                "missing {expected:?}"
            );
        }
    }

    #[test]
    fn knows_its_own_server_by_the_token() {
        let reply = "HTTP/1.1 200 OK\r\nX-Commitarium-Page: abc123\r\nContent-Length: 0\r\n\r\n";
        assert!(carries_token(reply, "abc123"));
        assert!(!carries_token(reply, "abc12"));
        assert!(!carries_token(
            "HTTP/1.1 200 OK\r\n\r\nX-Commitarium-Page: abc123",
            "abc123"
        ));
        assert!(!carries_token("", "abc123"));
    }

    #[test]
    fn the_capability_is_bound_to_the_exact_origin() {
        let base = Url::parse("http://127.0.0.1:4100/").unwrap();
        assert_eq!(origin_pattern(&base), "http://127.0.0.1:4100/*");
    }

    /// The commands `lib.rs` registers, `build.rs` lists, and the main
    /// window's set grants stay the same; the app page's are among them.
    #[test]
    fn every_command_is_listed_and_granted_to_the_main_window() {
        let between = |text: &'static str, start: &str, end: &str| -> Vec<String> {
            let from = text.find(start).expect(start) + start.len();
            let to = from + text[from..].find(end).expect(end);
            text[from..to]
                .split(',')
                .map(|item| {
                    item.trim()
                        .trim_matches('"')
                        .rsplit("::")
                        .next()
                        .unwrap()
                        .trim()
                        .to_string()
                })
                .filter(|item| !item.is_empty())
                .collect()
        };
        let mut handled = between(include_str!("lib.rs"), "generate_handler![", "]");
        let mut listed = between(include_str!("../build.rs"), "COMMANDS: &[&str] = &[", "];");
        let windows = include_str!("../permissions/windows.toml");
        let set = |name: &str| -> Vec<String> {
            let start = windows
                .find(&format!("identifier = \"{name}\""))
                .expect(name);
            let rest = &windows[start..];
            let from = rest.find("permissions = [").unwrap() + "permissions = [".len();
            let to = from + rest[from..].find(']').unwrap();
            rest[from..to]
                .split(',')
                .map(|item| {
                    item.trim()
                        .trim_matches('"')
                        .trim_start_matches("allow-")
                        .replace('-', "_")
                })
                .filter(|item| !item.is_empty())
                .collect()
        };
        let mut main = set("main-window");
        handled.sort();
        listed.sort();
        main.sort();
        assert_eq!(handled, listed, "build.rs COMMANDS differs from lib.rs");
        assert_eq!(handled, main, "the main-window set differs from lib.rs");
        for command in set("app-page") {
            assert!(
                handled.contains(&command),
                "app-page grants unknown {command}"
            );
        }
    }
}
