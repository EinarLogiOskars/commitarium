//! Whether a client can work with this host (THIN_CLIENT_PLAN.md, T3 slice 1).
//!
//! A client names itself in one header on `GET /v1/version`, and the host
//! answers whether it is fine, or which side needs an update, in plain words.
//! The decision lives here so the app and the phone say the same thing.
//!
//! `GET /v1/version` and the host's update route (`/v1/host/update`) keep
//! their shape for good: they are how a client that no longer matches finds
//! out, and how it gets the server updated. Add fields; never rename, move or
//! remove one.

use serde::Serialize;

/// Raised when the host's API changes in a way a client notices.
pub const API_VERSION: u32 = 4;
/// The lowest client API this host still works with. Raise it when an older
/// client can no longer work here; until then a host bump keeps older clients.
pub const MIN_CLIENT_API: u32 = 4;
/// `<semver>; api=<n>; kind=desktop|phone`, as `header_value` writes it.
pub const CLIENT_HEADER: &str = "X-Commitarium-Client";

#[derive(Clone, Copy, Debug, PartialEq, Eq)]
pub enum Kind {
    Desktop,
    Phone,
}

impl Kind {
    fn name(self) -> &'static str {
        match self {
            Kind::Desktop => "desktop",
            Kind::Phone => "phone",
        }
    }
}

/// A client, as its header names it.
#[derive(Debug, PartialEq, Eq)]
pub struct Client {
    pub version: String,
    pub api: u32,
    pub kind: Kind,
}

/// What a client writes in `CLIENT_HEADER`.
pub fn header_value(version: &str, api: u32, kind: Kind) -> String {
    format!("{version}; api={api}; kind={}", kind.name())
}

/// Reads the header. One that cannot be read is treated as missing: the
/// answer is then the same as for a client that sends none.
pub fn parse(header: &str) -> Option<Client> {
    let mut parts = header.split(';').map(str::trim);
    let version = parts.next().filter(|v| !v.is_empty())?.to_string();
    let mut api = None;
    let mut kind = Kind::Desktop;
    for part in parts {
        match part.split_once('=').map(|(k, v)| (k.trim(), v.trim())) {
            Some(("api", value)) => api = value.parse().ok(),
            Some(("kind", "desktop")) => kind = Kind::Desktop,
            Some(("kind", "phone")) => kind = Kind::Phone,
            _ => {}
        }
    }
    Some(Client {
        version,
        api: api?,
        kind,
    })
}

#[derive(Clone, Copy, Debug, PartialEq, Eq, Serialize)]
#[serde(rename_all = "snake_case")]
pub enum Verdict {
    Ok,
    UpdateApp,
    UpdateServer,
}

/// The answer to `GET /v1/version`.
#[derive(Debug, PartialEq, Serialize)]
pub struct VersionAnswer {
    pub version: String,
    pub api_version: u32,
    pub client: Verdict,
    /// Plain words for the user; empty when `client` is `ok`.
    pub message: String,
}

/// Whether `client` can work with this host. A client that sends no header
/// is not judged.
pub fn decide(client: Option<&Client>) -> (Verdict, String) {
    let Some(client) = client else {
        return (Verdict::Ok, String::new());
    };
    let app = match client.kind {
        Kind::Desktop => "this app",
        Kind::Phone => "the app on this phone",
    };
    if client.api < MIN_CLIENT_API {
        (
            Verdict::UpdateApp,
            format!("Your server is newer than {app}. Update the app to keep working with it."),
        )
    } else if client.api > API_VERSION {
        (
            Verdict::UpdateServer,
            format!("Your server is older than {app}. Update the server to keep working with it."),
        )
    } else {
        (Verdict::Ok, String::new())
    }
}

/// The answer for a request carrying `header`, if any.
pub fn answer(header: Option<&str>) -> VersionAnswer {
    let client = header.and_then(parse);
    let (verdict, message) = decide(client.as_ref());
    VersionAnswer {
        version: env!("CARGO_PKG_VERSION").to_string(),
        api_version: API_VERSION,
        client: verdict,
        message,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn desktop(api: u32) -> String {
        header_value("1.2.3", api, Kind::Desktop)
    }

    #[test]
    fn a_client_on_this_api_is_fine() {
        let answer = answer(Some(&desktop(API_VERSION)));
        assert_eq!(answer.client, Verdict::Ok);
        assert_eq!(answer.message, "");
        assert_eq!(answer.api_version, API_VERSION);
    }

    #[test]
    fn an_older_client_is_told_to_update_the_app() {
        let answer = answer(Some(&desktop(MIN_CLIENT_API - 1)));
        assert_eq!(answer.client, Verdict::UpdateApp);
        assert!(answer.message.contains("Update the app"));
    }

    #[test]
    fn a_newer_client_is_told_to_update_the_server() {
        let answer = answer(Some(&desktop(API_VERSION + 1)));
        assert_eq!(answer.client, Verdict::UpdateServer);
        assert!(answer.message.contains("Update the server"));
    }

    #[test]
    fn a_missing_or_unreadable_header_is_not_judged() {
        for header in [None, Some(""), Some("1.2.3"), Some("1.2.3; api=x")] {
            let answer = answer(header);
            assert_eq!(answer.client, Verdict::Ok, "{header:?}");
            assert_eq!(answer.message, "");
        }
    }

    #[test]
    fn the_header_is_read_as_written() {
        assert_eq!(
            parse(&header_value("0.18.0", 4, Kind::Phone)),
            Some(Client {
                version: "0.18.0".into(),
                api: 4,
                kind: Kind::Phone
            })
        );
        // Unknown parts are left alone, and the kind defaults to the desktop.
        assert_eq!(
            parse(" 0.18.0 ;api= 4; os=ios").map(|c| (c.api, c.kind)),
            Some((4, Kind::Desktop))
        );
        let phone = answer(Some(&header_value("0.1.0", 1, Kind::Phone)));
        assert!(phone.message.contains("the app on this phone"));
    }

    #[test]
    fn the_answer_keeps_its_shape() {
        let value = serde_json::to_value(answer(None)).unwrap();
        assert_eq!(value["client"], "ok");
        assert_eq!(value["api_version"], API_VERSION);
        assert!(value["version"].is_string());
        assert_eq!(value["message"], "");
    }
}
