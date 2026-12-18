//! Every message key the app names is in a catalog. The desktop catalogs
//! (desktop/src/shared/i18n) are shared, and a redesign there renames keys
//! without the native app's build noticing: t() of a key that's gone shows
//! the key itself, as Settings → Phone and the project's page did. A
//! dotted literal in a namespace the catalogs use ("review.…", "share.…") is
//! taken for a key; the few that are something else (a preference's name, a
//! highlighter scope) are listed in NOT_KEYS.
use std::collections::HashSet;
use std::path::Path;

const NOT_KEYS: &[&str] = &[
    // Preference names (prefs.rs).
    "cockpit.hidden",
    "files.ignored",
    "native.json",
    "office.hintSeen",
    "panel.agentWidth",
    "panel.listWidth",
    "panel.width",
    "review.compare",
    "sessions.current",
    "v2.filters.projects",
    "v2.filters.st",
    "v2.hiddenOpen",
    "v2.pins",
    // A text box's example host name, shown as it is.
    "chat.example.com",
    // Syntax highlighting scopes (highlight.rs).
    "storage.modifier",
    "storage.type",
    "storage.type.go",
];

fn literals(src: &str) -> Vec<&str> {
    let b = src.as_bytes();
    let mut out = Vec::new();
    let mut i = 0;
    while i < b.len() {
        if b[i] == b'"' {
            let start = i + 1;
            let mut j = start;
            while j < b.len() && b[j] != b'"' && b[j] != b'\\' && b[j] != b'\n' {
                j += 1;
            }
            if j < b.len() && b[j] == b'"' {
                out.push(&src[start..j]);
                i = j + 1;
                continue;
            }
            i = j.max(start);
            continue;
        }
        i += 1;
    }
    out
}

fn looks_like_key(s: &str) -> bool {
    let mut parts = s.split('.');
    let first = parts.next().unwrap_or("");
    let rest: Vec<&str> = parts.collect();
    !rest.is_empty()
        && first.starts_with(|c: char| c.is_ascii_lowercase())
        && first.chars().all(|c| c.is_ascii_alphanumeric())
        && rest.iter().all(|p| {
            !p.is_empty()
                && p.chars()
                    .all(|c| c.is_ascii_alphanumeric() || c == '_' || c == '-')
        })
}

fn walk(dir: &Path, out: &mut Vec<std::path::PathBuf>) {
    for e in std::fs::read_dir(dir).unwrap().flatten() {
        let p = e.path();
        if p.is_dir() {
            walk(&p, out);
        } else if p.extension().is_some_and(|x| x == "rs") {
            out.push(p);
        }
    }
}

#[test]
fn every_key_the_app_names_is_in_a_catalog() {
    let keys: HashSet<&str> = agentbox_i18n::keys().collect();
    let spaces: HashSet<&str> = keys.iter().filter_map(|k| k.split('.').next()).collect();
    let src = Path::new(env!("CARGO_MANIFEST_DIR")).join("src");
    let mut files = Vec::new();
    walk(&src, &mut files);
    let mut missing = Vec::new();
    for f in files {
        if f.ends_with("catalog_keys.rs") {
            continue;
        }
        let text = std::fs::read_to_string(&f).unwrap();
        for lit in literals(&text) {
            if looks_like_key(lit)
                && spaces.contains(lit.split('.').next().unwrap())
                && !keys.contains(lit)
                && !NOT_KEYS.contains(&lit)
            {
                missing.push(format!(
                    "{}: {lit}",
                    f.strip_prefix(&src).unwrap().display()
                ));
            }
        }
    }
    missing.sort();
    missing.dedup();
    assert!(
        missing.is_empty(),
        "keys no catalog has (renamed in desktop/src/shared/i18n?), shown raw:\n{}",
        missing.join("\n")
    );
}

/// Settings' sections name their title and description by id
/// (settings.rs section_text): each has both, in the shared catalog or the
/// native one.
#[test]
fn every_settings_section_has_its_words() {
    let src = include_str!("app/settings.rs");
    let mut missing = Vec::new();
    for part in src.split("section(\"").skip(1) {
        let id = part.split('"').next().unwrap();
        for what in ["title", "description"] {
            let shared = format!("settings.section.{id}.{what}");
            if !agentbox_i18n::has(&shared) && !agentbox_i18n::has(&format!("native.{shared}")) {
                missing.push(shared);
            }
        }
    }
    assert!(
        missing.is_empty(),
        "sections shown with a raw key: {missing:?}"
    );
}
