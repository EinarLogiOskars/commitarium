//! The server's own name, as the apps paired with it show it. The server
//! holds it, so a name given once is the same on every computer and phone;
//! until one is given, each app keeps whatever it called the server.

use std::fs;
use std::path::Path;

use serde::{Deserialize, Serialize};

const FILE: &str = "server-name";
const LONGEST: usize = 60;

#[derive(Debug, Deserialize, PartialEq, Serialize)]
pub struct Name {
    /// The name given, or the machine's own until one is.
    pub name: String,
    /// Whether someone gave it: an app replaces its own name for the server
    /// only with one that was given.
    pub given: bool,
}

pub fn read(data_dir: &Path) -> Name {
    match fs::read_to_string(data_dir.join(FILE)).map(|name| tidy(&name)) {
        Ok(name) if !name.is_empty() => Name { name, given: true },
        _ => Name {
            name: machine_name(),
            given: false,
        },
    }
}

/// Gives the server a name; an empty one takes it back.
pub fn write(data_dir: &Path, name: &str) -> Result<Name, String> {
    let name = tidy(name);
    let file = data_dir.join(FILE);
    if name.is_empty() {
        match fs::remove_file(&file) {
            Err(error) if error.kind() != std::io::ErrorKind::NotFound => {
                return Err(format!("forget the server's name: {error}"));
            }
            _ => {}
        }
    } else {
        fs::write(&file, &name).map_err(|e| format!("save the server's name: {e}"))?;
    }
    Ok(read(data_dir))
}

fn tidy(name: &str) -> String {
    let plain: String = name
        .chars()
        .map(|c| if c.is_control() { ' ' } else { c })
        .collect();
    plain
        .split_whitespace()
        .collect::<Vec<_>>()
        .join(" ")
        .chars()
        .take(LONGEST)
        .collect()
}

fn machine_name() -> String {
    crate::process::command("hostname")
        .output()
        .ok()
        .and_then(|output| String::from_utf8(output.stdout).ok())
        .map(|name| tidy(&name))
        .filter(|name| !name.is_empty())
        .unwrap_or_else(|| "Server".to_string())
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_given_name_is_kept_and_an_empty_one_takes_it_back() {
        let dir = tempfile::tempdir().unwrap();
        assert!(!read(dir.path()).given);
        let named = write(dir.path(), "  My\n Homelab  ").unwrap();
        assert_eq!(
            named,
            Name {
                name: "My Homelab".into(),
                given: true
            }
        );
        assert_eq!(read(dir.path()), named);
        assert!(!write(dir.path(), " ").unwrap().given);
        let long = write(dir.path(), &"þ".repeat(200)).unwrap().name;
        assert_eq!(long.chars().count(), LONGEST);
        assert_eq!(write(dir.path(), "a \u{1} b").unwrap().name, "a b");
    }
}
