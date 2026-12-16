//! The app's side of remote mode. A loopback server the webview talks to as it
//! talks to a local host: this holds the device's key, which the webview never
//! sees, and carries each request to the gateway on the server. So the UI only
//! learns a different address, and its HTTP permission stays on loopback.
//!
//! Like the host's loopback API, it is open to every local process, and it
//! holds what a device can do, so it has the same one check.

use futures_util::{StreamExt, TryStreamExt};
use http_body_util::{combinators::BoxBody, BodyExt, BodyStream, Empty, StreamBody};
use hyper::body::{Bytes, Frame, Incoming};
use hyper::header::{
    HeaderMap, AUTHORIZATION, CONNECTION, HOST, ORIGIN, TRANSFER_ENCODING, UPGRADE,
};
use hyper::service::service_fn;
use hyper::{Request, Response, StatusCode};
use hyper_util::rt::TokioIo;
use serde_json::Value;
use std::collections::HashMap;
use std::sync::{Arc, Mutex};
use std::time::Duration;
use tokio::io::copy_bidirectional;
use tokio::net::{TcpListener, TcpSocket, TcpStream};
use tokio::task::JoinHandle;

use crate::device_keys::{TUNNEL_PREFIX, TUNNEL_PROTOCOL};

const LOCAL_PREVIEW: &str = "http://127.0.0.1:";

struct Shared {
    client: reqwest::Client,
    server: String,
    token: String,
    /// What an app window holds: the coordinator and nothing else (ADR-029).
    coordinator_token: String,
    host: String,
    origins: Mutex<Vec<String>>,
    /// A preview's port on the server, and the local port standing for it.
    tunnels: Mutex<HashMap<u16, u16>>,
    /// The local port that stands for the server's Forgejo, once asked for.
    forgejo: tokio::sync::Mutex<Option<u16>>,
    /// Every loopback port this bridge listens on, with what it carries and
    /// its accept loop, so `rearm` can listen on it again. `None` is a port
    /// the last rearm could not listen on; the next one tries again.
    listeners: Mutex<Listeners>,
    /// One rearm at a time, or one could abort the other's new listener.
    rearming: tokio::sync::Mutex<()>,
}

/// Each port, what it carries and its accept loop.
type Listeners = HashMap<u16, (Role, Option<JoinHandle<()>>)>;

/// What a bridge port carries.
#[derive(Clone, Copy)]
enum Role {
    Api,
    Tunnel(u16),
    Forgejo,
}

#[derive(Clone)]
pub struct Bridge {
    shared: Arc<Shared>,
    port: u16,
}

impl Bridge {
    /// Listens on a new loopback port. `client` comes from `host_client`, and
    /// `address` is the server's, with its port.
    pub async fn start(
        client: reqwest::Client,
        address: &str,
        token: String,
        coordinator_token: String,
        origins: Vec<String>,
    ) -> Result<Self, String> {
        let listener = TcpListener::bind("127.0.0.1:0")
            .await
            .map_err(|e| format!("listen: {e}"))?;
        let port = listener
            .local_addr()
            .map_err(|e| format!("listen: {e}"))?
            .port();
        let shared = Arc::new(Shared {
            client,
            server: format!("https://{address}"),
            token,
            coordinator_token,
            host: format!("127.0.0.1:{port}"),
            origins: Mutex::new(origins),
            tunnels: Mutex::default(),
            forgejo: tokio::sync::Mutex::default(),
            listeners: Mutex::default(),
            rearming: tokio::sync::Mutex::default(),
        });
        serve(&shared, listener, port, Role::Api);
        Ok(Self { shared, port })
    }

    /// Lets another of the app's own pages in, once its address is known.
    pub fn allow_origin(&self, origin: String) {
        self.shared
            .origins
            .lock()
            .expect("the origins stay usable")
            .push(origin);
    }

    pub fn base_url(&self) -> String {
        format!("http://127.0.0.1:{}", self.port)
    }

    pub fn host_url(&self) -> String {
        format!("http://127.0.0.1:{}/host", self.port)
    }

    pub fn coordinator_url(&self) -> String {
        format!("http://127.0.0.1:{}/coordinator", self.port)
    }

    /// A local address for the server's Forgejo, the audit viewer's pages
    /// (SERVER_COMPLETE_PLAN.md, S4), for the browser. Like Forgejo on this
    /// computer, it is open to local processes and asks for its own login:
    /// no token is added, so the browser only gets the viewer's read access.
    pub async fn forgejo_url(&self) -> Result<String, String> {
        let mut forgejo = self.shared.forgejo.lock().await;
        if let Some(port) = *forgejo {
            return Ok(format!("{LOCAL_PREVIEW}{port}"));
        }
        let listener = TcpListener::bind("127.0.0.1:0")
            .await
            .map_err(|e| format!("listen: {e}"))?;
        let port = listener
            .local_addr()
            .map_err(|e| format!("listen: {e}"))?
            .port();
        *forgejo = Some(port);
        serve(&self.shared, listener, port, Role::Forgejo);
        Ok(format!("{LOCAL_PREVIEW}{port}"))
    }

    /// Points each preview address in a status at a local port that reaches it.
    pub async fn localize_previews(&self, status: &mut Value) {
        let Some(urls) = status.get_mut("urls").and_then(Value::as_array_mut) else {
            return;
        };
        for open in urls {
            let port = open["url"]
                .as_str()
                .and_then(|url| url.strip_prefix(LOCAL_PREVIEW))
                .and_then(|port| port.parse().ok());
            if let Some(port) = port {
                if let Ok(local) = self.tunnel(port).await {
                    open["url"] = Value::String(format!("{LOCAL_PREVIEW}{local}"));
                }
            }
        }
    }

    async fn tunnel(&self, remote: u16) -> Result<u16, String> {
        if let Some(local) = self.tunnels().get(&remote) {
            return Ok(*local);
        }
        let listener = TcpListener::bind("127.0.0.1:0")
            .await
            .map_err(|e| format!("listen: {e}"))?;
        let local = listener
            .local_addr()
            .map_err(|e| format!("listen: {e}"))?
            .port();
        self.tunnels().insert(remote, local);
        serve(&self.shared, listener, local, Role::Tunnel(remote));
        Ok(local)
    }

    /// Listens again wherever a port stopped answering. iOS can take a
    /// suspended app's listening sockets back; the webview keeps the same
    /// addresses and tokens, so each comes back on its own port
    /// (MOBILE_APP_PLAN.md, M3). Returns the ports that could not.
    pub async fn rearm(&self) -> Vec<u16> {
        let _one_at_a_time = self.shared.rearming.lock().await;
        let known: Vec<(u16, Role, bool)> = self
            .listeners()
            .iter()
            .map(|(port, (role, task))| {
                let stopped = task.as_ref().is_none_or(JoinHandle::is_finished);
                (*port, *role, stopped)
            })
            .collect();
        let mut lost = Vec::new();
        for (port, role, stopped) in known {
            // A probe of a preview's port opens one tunnel that closes at
            // once; that is the price of knowing.
            if !stopped && answers(port).await {
                continue;
            }
            let old = self
                .listeners()
                .get_mut(&port)
                .and_then(|(_, task)| task.take());
            if let Some(old) = old {
                // The old listener closes only once its task is gone.
                old.abort();
                let _ = old.await;
            }
            match listen_again(port).await {
                Ok(listener) => serve(&self.shared, listener, port, role),
                Err(_) => {
                    lost.push(port);
                    self.forget(port, role).await;
                }
            }
        }
        lost
    }

    /// After a port could not be listened on again. The API keeps its port,
    /// which the webview knows, and waits for the next rearm; a preview or
    /// Forgejo gets a fresh port the next time it is asked for.
    async fn forget(&self, port: u16, role: Role) {
        match role {
            Role::Api => {}
            Role::Tunnel(remote) => {
                self.listeners().remove(&port);
                self.tunnels().remove(&remote);
            }
            Role::Forgejo => {
                self.listeners().remove(&port);
                let mut forgejo = self.shared.forgejo.lock().await;
                if *forgejo == Some(port) {
                    *forgejo = None;
                }
            }
        }
    }

    #[allow(clippy::type_complexity)]
    fn listeners(&self) -> std::sync::MutexGuard<'_, Listeners> {
        self.shared
            .listeners
            .lock()
            .expect("the listeners stay usable")
    }

    fn tunnels(&self) -> std::sync::MutexGuard<'_, HashMap<u16, u16>> {
        self.shared.tunnels.lock().expect("the tunnels stay usable")
    }
}

/// Runs a port's accept loop and keeps hold of it.
fn serve(shared: &Arc<Shared>, listener: TcpListener, port: u16, role: Role) {
    let task = match role {
        Role::Api => tokio::spawn(accept(listener, shared.clone())),
        Role::Tunnel(remote) => tokio::spawn(carry_tunnel(listener, shared.clone(), remote)),
        Role::Forgejo => tokio::spawn(carry_forgejo(listener, shared.clone(), port)),
    };
    shared
        .listeners
        .lock()
        .expect("the listeners stay usable")
        .insert(port, (role, Some(task)));
}

/// Whether something still accepts on a loopback port.
async fn answers(port: u16) -> bool {
    matches!(
        tokio::time::timeout(
            Duration::from_millis(500),
            TcpStream::connect(("127.0.0.1", port))
        )
        .await,
        Ok(Ok(_))
    )
}

/// Listens on a given loopback port again, giving a just-closed socket a
/// moment to let go of it.
async fn listen_again(port: u16) -> std::io::Result<TcpListener> {
    for _ in 0..10 {
        if let Ok(listener) = listen_on(port) {
            return Ok(listener);
        }
        tokio::time::sleep(Duration::from_millis(100)).await;
    }
    listen_on(port)
}

fn listen_on(port: u16) -> std::io::Result<TcpListener> {
    let socket = TcpSocket::new_v4()?;
    socket.set_reuseaddr(true)?;
    socket.bind(([127, 0, 0, 1], port).into())?;
    socket.listen(1024)
}

async fn carry_tunnel(listener: TcpListener, shared: Arc<Shared>, remote: u16) {
    while let Ok((mut local, _)) = listener.accept().await {
        let shared = shared.clone();
        tokio::spawn(async move {
            let answer = shared
                .client
                .post(format!("{}{TUNNEL_PREFIX}{remote}", shared.server))
                .header(CONNECTION, "upgrade")
                .header(UPGRADE, TUNNEL_PROTOCOL)
                .send()
                .await;
            let Ok(answer) = answer else { return };
            if answer.status() != StatusCode::SWITCHING_PROTOCOLS {
                return;
            }
            if let Ok(mut upgraded) = answer.upgrade().await {
                let _ = copy_bidirectional(&mut local, &mut upgraded).await;
            }
        });
    }
}

async fn accept(listener: TcpListener, shared: Arc<Shared>) {
    while let Ok((stream, _)) = listener.accept().await {
        let shared = shared.clone();
        tokio::spawn(async move {
            let service = service_fn(move |request| {
                let shared = shared.clone();
                async move { Ok::<_, std::convert::Infallible>(answer(&shared, request).await) }
            });
            let _ = hyper::server::conn::http1::Builder::new()
                .serve_connection(TokioIo::new(stream), service)
                .await;
        });
    }
}

type Reply = Response<BoxBody<Bytes, reqwest::Error>>;

fn plain(status: StatusCode) -> Reply {
    let mut response = Response::new(Empty::new().map_err(|never| match never {}).boxed());
    *response.status_mut() = status;
    response
}

fn same(a: &str, b: &str) -> bool {
    a.len() == b.len()
        && a.bytes()
            .zip(b.bytes())
            .fold(0, |diff, (x, y)| diff | (x ^ y))
            == 0
}

fn allowed(shared: &Shared, headers: &HeaderMap, path: &str) -> bool {
    let text = |name| headers.get(name).and_then(|value| value.to_str().ok());
    let known_origin = text(ORIGIN).is_none_or(|origin| {
        shared
            .origins
            .lock()
            .expect("the origins stay usable")
            .iter()
            .any(|known| known == origin)
    });
    let token = text(AUTHORIZATION)
        .and_then(|value| value.strip_prefix("Bearer "))
        .unwrap_or("");
    let holds_access = same(token, &shared.token)
        || (path.starts_with("/coordinator/") && same(token, &shared.coordinator_token));
    text(HOST) == Some(shared.host.as_str()) && known_origin && holds_access
}

async fn carry_forgejo(listener: TcpListener, shared: Arc<Shared>, port: u16) {
    while let Ok((stream, _)) = listener.accept().await {
        let shared = shared.clone();
        tokio::spawn(async move {
            let service = service_fn(move |request| {
                let shared = shared.clone();
                async move {
                    Ok::<_, std::convert::Infallible>(forward_forgejo(&shared, request, port).await)
                }
            });
            let _ = hyper::server::conn::http1::Builder::new()
                .serve_connection(TokioIo::new(stream), service)
                .await;
        });
    }
}

/// Forgejo names itself by its address on the server; the browser knows it
/// by this port.
const FORGEJO_SELF: &[&str] = &["http://localhost:3001", "http://127.0.0.1:3001"];

async fn forward_forgejo(shared: &Shared, request: Request<Incoming>, port: u16) -> Reply {
    let (parts, body) = request.into_parts();
    let path = parts
        .uri
        .path_and_query()
        .map_or("/", |path| path.as_str())
        .to_string();
    let mut headers = parts.headers;
    for name in [AUTHORIZATION, HOST, CONNECTION, TRANSFER_ENCODING] {
        headers.remove(name);
    }
    let body = BodyStream::new(body).filter_map(|frame| async {
        match frame {
            Ok(frame) => frame.into_data().ok().map(Ok),
            Err(error) => Some(Err(error)),
        }
    });
    let sent = shared
        .client
        .request(parts.method, format!("{}/forgejo{path}", shared.server))
        .headers(headers)
        .body(reqwest::Body::wrap_stream(body))
        .send()
        .await;
    let Ok(response) = sent else {
        return plain(StatusCode::BAD_GATEWAY);
    };
    let status = response.status();
    let mut headers = response.headers().clone();
    for name in [CONNECTION, TRANSFER_ENCODING] {
        headers.remove(name);
    }
    if let Some(location) = headers
        .get(hyper::header::LOCATION)
        .and_then(|value| value.to_str().ok())
    {
        let here = format!("{LOCAL_PREVIEW}{port}");
        let moved = FORGEJO_SELF
            .iter()
            .fold(location.to_string(), |at, own| at.replace(own, &here));
        if let Ok(value) = moved.parse() {
            headers.insert(hyper::header::LOCATION, value);
        }
    }
    let mut reply = Response::new(BodyExt::boxed(StreamBody::new(
        response.bytes_stream().map_ok(Frame::data),
    )));
    *reply.status_mut() = status;
    *reply.headers_mut() = headers;
    reply
}

async fn answer(shared: &Shared, request: Request<Incoming>) -> Reply {
    if !allowed(shared, request.headers(), request.uri().path()) {
        return plain(StatusCode::UNAUTHORIZED);
    }
    let (parts, body) = request.into_parts();
    let path = parts.uri.path();
    if !(path.starts_with("/host/") || path.starts_with("/coordinator/")) {
        return plain(StatusCode::NOT_FOUND);
    }
    let query = parts
        .uri
        .query()
        .map(|query| format!("?{query}"))
        .unwrap_or_default();
    let mut headers = parts.headers;
    for name in [AUTHORIZATION, ORIGIN, HOST, CONNECTION, TRANSFER_ENCODING] {
        headers.remove(name);
    }
    let body = BodyStream::new(body).filter_map(|frame| async {
        match frame {
            Ok(frame) => frame.into_data().ok().map(Ok),
            Err(error) => Some(Err(error)),
        }
    });
    let sent = shared
        .client
        .request(parts.method, format!("{}{path}{query}", shared.server))
        .headers(headers)
        .body(reqwest::Body::wrap_stream(body))
        .send()
        .await;
    let Ok(response) = sent else {
        return plain(StatusCode::BAD_GATEWAY);
    };
    let status = response.status();
    let mut headers = response.headers().clone();
    for name in [CONNECTION, TRANSFER_ENCODING] {
        headers.remove(name);
    }
    let mut reply = Response::new(BodyExt::boxed(StreamBody::new(
        response.bytes_stream().map_ok(Frame::data),
    )));
    *reply.status_mut() = status;
    *reply.headers_mut() = headers;
    reply
}

#[cfg(test)]
mod rearm_tests {
    use super::*;

    #[tokio::test]
    async fn a_port_that_stopped_listens_again_on_the_same_port() {
        let bridge = Bridge::start(
            reqwest::Client::new(),
            "127.0.0.1:9",
            "token".into(),
            "coordinator".into(),
            Vec::new(),
        )
        .await
        .expect("the bridge starts");
        assert!(answers(bridge.port).await);

        // What iOS does to a suspended app: the listening socket goes away.
        let task = bridge
            .listeners()
            .get(&bridge.port)
            .and_then(|(_, task)| task.as_ref().map(JoinHandle::abort_handle))
            .expect("known");
        task.abort();
        while answers(bridge.port).await {
            tokio::task::yield_now().await;
        }

        assert!(bridge.rearm().await.is_empty());
        assert!(answers(bridge.port).await);
        assert_eq!(
            bridge.base_url(),
            format!("http://127.0.0.1:{}", bridge.port)
        );
    }

    #[tokio::test]
    async fn a_live_port_is_left_alone() {
        let bridge = Bridge::start(
            reqwest::Client::new(),
            "127.0.0.1:9",
            "token".into(),
            "coordinator".into(),
            Vec::new(),
        )
        .await
        .expect("the bridge starts");
        let before = bridge
            .listeners()
            .get(&bridge.port)
            .and_then(|(_, t)| t.as_ref().map(JoinHandle::id));
        assert!(bridge.rearm().await.is_empty());
        let after = bridge
            .listeners()
            .get(&bridge.port)
            .and_then(|(_, t)| t.as_ref().map(JoinHandle::id));
        assert_eq!(before, after);
    }
}
