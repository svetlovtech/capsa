//! A port of capsa's Go package `okf` — the consumer of Open Knowledge Format (OKF) v0.3 bundles — beside
//! it, to measure what a port costs.
//!
//! It is an experiment: nothing of the Go tree changes, and nothing here is built into the product. The Go
//! file a Rust file ports is named at the top of the Rust file, and a function keeps its Go name in snake
//! case, so a difference the fidelity job names is found in both trees at once.
//!
//! This file ports the part of `okf/okf.go` that reads no YAML: the frontmatter block as the file holds it,
//! the concept id and the file names, the path a link resolves to, the first line of prose and the links of
//! a body. The part that reads a frontmatter waits for the YAML tree (`yaml.rs`).

use std::collections::HashSet;
use std::sync::OnceLock;

use regex::Regex;

/// The instant the staleness rule compares against in the fidelity job: the job reads no clock, so both
/// sides compare against this one. It is the default of the two fidelity programs.
pub const FIXED_NOW: &str = "2026-12-26T00:00:00Z";

/// Status values of §5.4. An absent status is stable; any other value is kept raw and is not current knowledge.
pub const STATUS_DRAFT: &str = "draft";
pub const STATUS_STABLE: &str = "stable";
pub const STATUS_DEPRECATED: &str = "deprecated";

/// Trust tiers of §5.3, lowest to highest.
pub const TRUST_UNVERIFIED: &str = "unverified";
pub const TRUST_MACHINE_CONFIRMED: &str = "machine-confirmed";
pub const TRUST_HUMAN_REVIEWED: &str = "human-reviewed";

/// The reserved file names that are never concepts (§3.1): the index of the bundle root (§8.1) or of a
/// directory, and the log.
const INDEX_FILE: &str = "index.md";
const LOG_FILE: &str = "log.md";

/// The module of the fidelity job: the facts of the Rust side, in the form the Go program writes them.
pub mod fidelity;

fn is_reserved(file: &str) -> bool {
    file == INDEX_FILE || file == LOG_FILE
}

/// The frontmatter block of a concept file, cut the way a writer needs it: the two delimiter lines and the
/// lines between them, each with the line break it was written with.
#[derive(Debug, Clone, Default, PartialEq, Eq)]
pub struct Frontmatter {
    /// The opening line, `---` with its line break; a byte order mark before it stays in front of it, as the
    /// file was written.
    pub open: String,
    /// The lines between the delimiters, each ending with its own line break.
    pub lines: Vec<String>,
    /// The closing line, `---` with its line break when the file has one after it.
    pub close: String,
}

impl Frontmatter {
    /// The block as the file holds it, byte for byte.
    pub fn as_written(&self) -> String {
        let mut s = String::with_capacity(self.open.len() + self.close.len());
        s.push_str(&self.open);
        for line in &self.lines {
            s.push_str(line);
        }
        s.push_str(&self.close);
        s
    }

    /// The block as a YAML reader wants it: the lines between the delimiters, each ending with a line feed.
    pub fn text(&self) -> String {
        let mut b = String::new();
        for line in &self.lines {
            let l = line.strip_suffix('\n').unwrap_or(line);
            b.push_str(l.strip_suffix('\r').unwrap_or(l));
            b.push('\n');
        }
        b
    }
}

/// Where the frontmatter block of a file is, in bytes of the text: after the byte order mark, past the
/// opening line, at the closing line, and where the body starts.
#[derive(Debug, Clone, Copy, Default)]
pub struct FmSpan {
    pub bom: usize,
    pub open: usize,
    /// Read by the linter and the fixers (`okf/lint_file.go`, `okf/fix.go`), ported after this file.
    #[allow(dead_code)]
    pub close_at: usize,
    pub body: usize,
}

/// Divides a concept file into its frontmatter block and the body that follows it, both as the file holds
/// them: line feeds, CRLF line breaks and a byte order mark stay where they are, so a writer that changes one
/// line can put everything else back byte for byte. `None` is a file that is not a concept (§4): no first
/// line that is exactly `---`, or a block that never closes. This is the one definition of where the block
/// ends: the parser, the linter, the fixers and every writer of the service go through it.
pub fn split_frontmatter(content: &str) -> Option<(Frontmatter, &str)> {
    let sp = find_frontmatter(content)?;
    let lines = split_keep(&content[..sp.body]);
    let last = lines.len() - 1;
    let mut front = Frontmatter {
        open: lines[0].clone(),
        close: lines[last].clone(),
        lines: Vec::new(),
    };
    if lines.len() > 2 {
        front.lines = lines[1..last].to_vec();
    }
    Some((front, &content[sp.body..]))
}

/// Locates the frontmatter block of a file as written (§4): a byte order mark, a first line that is exactly
/// `---`, and the next line that is exactly `---` again. A carriage return before the line feed is not part
/// of a line. `None` when the block does not close; `open` is then past the opening line when the file has
/// one, and 0 when it has none.
fn find_frontmatter(s: &str) -> Option<FmSpan> {
    let mut sp = FmSpan::default();
    if s.starts_with('\u{feff}') {
        sp.bom = '\u{feff}'.len_utf8();
    }
    let rest = &s[sp.bom..];
    if rest.starts_with("---\n") {
        sp.open = sp.bom + "---\n".len();
    } else if rest.starts_with("---\r\n") {
        sp.open = sp.bom + "---\r\n".len();
    } else {
        return None;
    }
    let mut off = sp.open;
    loop {
        let tail = &s[off..];
        let nl = tail.find('\n');
        let line = match nl {
            Some(i) => &tail[..i],
            None => tail,
        };
        if line.strip_suffix('\r').unwrap_or(line) == "---" {
            sp.close_at = off;
            sp.body = s.len();
            if let Some(i) = nl {
                sp.body = off + i + 1;
            }
            return Some(sp);
        }
        let Some(i) = nl else {
            return None;
        };
        off += i + 1;
    }
}

/// Cuts `s` at its line feeds and keeps them: every piece but the last ends with a line feed.
fn split_keep(s: &str) -> Vec<String> {
    let mut out = Vec::new();
    let mut s = s;
    while !s.is_empty() {
        match s.find('\n') {
            None => {
                out.push(s.to_string());
                break;
            }
            Some(i) => {
                out.push(s[..i + 1].to_string());
                s = &s[i + 1..];
            }
        }
    }
    out
}

/// Turns a bundle-relative file path into a concept id: the path without its `.md` suffix. A path outside
/// the bundle yields `""`.
pub fn concept_id(rel: &str) -> String {
    if rel.starts_with("../") || rel == ".." || rel.starts_with('/') {
        return String::new();
    }
    let rel = filepath_slash(rel);
    rel.strip_suffix(".md").unwrap_or(&rel).to_string()
}

/// Reports whether the bundle-relative path may hold a concept: a Markdown file that is not reserved and not
/// under a dot-path (§3.2).
pub fn is_concept_file(rel: &str) -> bool {
    let rel = filepath_slash(rel);
    if rel.split('/').any(|part| part.starts_with('.')) {
        return false;
    }
    let base = path_base(&rel).to_lowercase();
    base.ends_with(".md") && !is_reserved(&base)
}

/// Resolves a link target or a path field value (§6): an absolute URL stays external, `/x` resolves from the
/// bundle root, anything else from the directory of the file. The result is a clean slash-separated bundle
/// path. The bool is false for a value that is empty or escapes the bundle root: a consumer must not read it
/// from the file system.
pub fn resolve_path(file_dir: &str, target: &str) -> (String, bool) {
    let t = target.split('#').next().unwrap_or("");
    let t = t.trim();
    if t.is_empty() || t.starts_with("//") {
        return (String::new(), false);
    }
    if url_scheme(t).is_some() {
        return (String::new(), false);
    }
    let Ok(u) = path_unescape(t) else {
        return (String::new(), false);
    };
    let t = u.replace('\\', "/");
    let p = if t.starts_with('/') {
        let c = path_clean(&format!("/{t}"));
        c.strip_prefix('/').unwrap_or(&c).to_string()
    } else {
        path_clean(&path_join(file_dir, &t))
    };
    if escapes_root(&p) {
        return (String::new(), false);
    }
    (p, true)
}

/// Go's `url.Parse`'s scheme, in lower case, where the text has one: `None` when it has none, and when it
/// cannot be a URL at all (a control byte in it, a colon before any letter).
fn url_scheme(raw: &str) -> Option<String> {
    if raw.bytes().any(|c| c < 0x20 || c == 0x7f) {
        return None;
    }
    let b = raw.as_bytes();
    for (i, &c) in b.iter().enumerate() {
        match c {
            b'a'..=b'z' | b'A'..=b'Z' => {}
            b'0'..=b'9' | b'+' | b'-' | b'.' => {
                if i == 0 {
                    return None;
                }
            }
            b':' => {
                return Some(raw[..i].to_ascii_lowercase());
            }
            _ => return None,
        }
    }
    None
}

/// Go's `url.PathUnescape`: every `%XX` is one byte. `Err` for a percent sign that two hex digits do not
/// follow, and for bytes that are not UTF-8 — the port holds a path as text.
fn path_unescape(s: &str) -> Result<String, ()> {
    let b = s.as_bytes();
    let mut out = Vec::with_capacity(b.len());
    let mut i = 0;
    while i < b.len() {
        if b[i] == b'%' {
            if i + 2 >= b.len() || !is_hex(b[i + 1]) || !is_hex(b[i + 2]) {
                return Err(());
            }
            out.push(unhex(b[i + 1]) << 4 | unhex(b[i + 2]));
            i += 3;
        } else {
            out.push(b[i]);
            i += 1;
        }
    }
    String::from_utf8(out).map_err(|_| ())
}

fn is_hex(c: u8) -> bool {
    c.is_ascii_hexdigit()
}

fn unhex(c: u8) -> u8 {
    match c {
        b'0'..=b'9' => c - b'0',
        b'a'..=b'f' => c - b'a' + 10,
        _ => c - b'A' + 10,
    }
}

/// Reports whether a cleaned bundle path is not a path inside the bundle: empty, the root itself, or a path
/// above it.
fn escapes_root(p: &str) -> bool {
    p.is_empty() || p == "." || p == ".." || p.starts_with("../")
}

/// Go's `path.Join`: the elements that are not empty, joined by `/`, then cleaned.
fn path_join(a: &str, b: &str) -> String {
    let mut s = String::with_capacity(a.len() + b.len() + 1);
    if !a.is_empty() {
        s.push_str(a);
    }
    if !b.is_empty() {
        if !s.is_empty() {
            s.push('/');
        }
        s.push_str(b);
    }
    path_clean(&s)
}

/// Go's `path.Clean`: a slash-separated path without an empty, a `.` or an inner `..` element, `.` for an
/// empty one, a leading `/` kept, and `..` elements kept only at the head of a path that is not rooted.
fn path_clean(p: &str) -> String {
    if p.is_empty() {
        return ".".to_string();
    }
    let rooted = p.starts_with('/');
    let b = p.as_bytes();
    let mut out: Vec<&str> = Vec::new();
    // How many leading segments are `..` and stay: a path above the root of a path that is not rooted.
    let mut dotdot = 0usize;
    let mut r = 0usize;
    while r < b.len() {
        if b[r] == b'/' {
            r += 1;
        } else if b[r] == b'.' && (r + 1 == b.len() || b[r + 1] == b'/') {
            r += 1;
        } else if b[r] == b'.'
            && r + 1 < b.len()
            && b[r + 1] == b'.'
            && (r + 2 == b.len() || b[r + 2] == b'/')
        {
            r += 2;
            if out.len() > dotdot {
                out.pop();
            } else if !rooted {
                out.push("..");
                dotdot = out.len();
            }
        } else {
            let start = r;
            while r < b.len() && b[r] != b'/' {
                r += 1;
            }
            out.push(&p[start..r]);
        }
    }
    if out.is_empty() {
        return if rooted {
            "/".to_string()
        } else {
            ".".to_string()
        };
    }
    let mut s = String::new();
    if rooted {
        s.push('/');
    }
    s.push_str(&out.join("/"));
    s
}

/// Go's `path.Base`: the last element of a slash-separated path, `.` for an empty one and `/` for one of
/// slashes alone.
fn path_base(p: &str) -> &str {
    if p.is_empty() {
        return ".";
    }
    let p = p.trim_end_matches('/');
    if p.is_empty() {
        return "/";
    }
    match p.rfind('/') {
        Some(i) => &p[i + 1..],
        None => p,
    }
}

/// Reads every line end of a text as a line feed: a CRLF, and a lone carriage return — the line break of a
/// body written on an old Mac or by a tool that writes bare returns. A text without a carriage return is
/// given back as it is.
pub fn normalise_line_ends(s: &str) -> String {
    if !s.contains('\r') {
        return s.to_string();
    }
    s.replace("\r\n", "\n").replace('\r', "\n")
}

/// The first line of the body that reads as text: not blank, not a heading, not a table row, not an image,
/// not inside a fence; the list's and the quote's markers are trimmed, and the line is cut to 200 runes.
/// A body with no line of prose answers `""`.
pub fn first_prose_line(text: &str) -> String {
    let mut in_fence = false;
    for line in normalise_line_ends(text).split('\n') {
        let mut t = line.trim();
        if is_fence_line(t) {
            in_fence = !in_fence;
            continue;
        }
        if in_fence || !is_prose_line(t) {
            continue;
        }
        t = t.trim_start_matches(|c: char| PROSE_MARKERS.contains(c));
        if t.is_empty() {
            continue;
        }
        return t.chars().take(200).collect();
    }
    String::new()
}

/// What `first_prose_line` trims from the head of a line: the markers of a list and of a quote.
const PROSE_MARKERS: &str = ">-*0123456789. ";

/// Reports whether a trimmed line is not blank and not a heading, a table row or an image: what is left may
/// be prose.
fn is_prose_line(t: &str) -> bool {
    !t.is_empty() && !t.starts_with('#') && !t.starts_with('|') && !t.starts_with("![")
}

fn is_fence_line(trimmed: &str) -> bool {
    trimmed.starts_with("```") || trimmed.starts_with("~~~")
}

/// The link targets of a body, as written, each once, in the order they are met. An image is left out: an
/// embedded asset is not a link to a concept. A footnote definition is not a reference definition.
pub fn links_of(body: &str) -> Vec<String> {
    let mut out: Vec<String> = Vec::new();
    let mut seen: HashSet<String> = HashSet::new();
    let mut add = |t: &str| {
        if !t.is_empty() && seen.insert(t.to_string()) {
            out.push(t.to_string());
        }
    };
    for caps in inline_link().captures_iter(body) {
        if caps[1].is_empty() {
            add(&caps[2]); // an image (the group is "!") embeds an asset: it is no link
        }
    }
    for caps in ref_def().captures_iter(body) {
        add(&caps[1]);
    }
    out
}

/// `[text](target)` and `[text](target "title")`; the first group is the `!` of an image. Go's `\s` is
/// the five ASCII white-space characters, so the classes are written out.
const INLINE_LINK: &str = r#"(!?)\[[^\]]*\]\([ \t\n\f\r]*([^) \t\n\f\r]+)(?:[ \t\n\f\r]+(?:"[^"]*"|'[^']*'))?[ \t\n\f\r]*\)"#;

fn inline_link() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(INLINE_LINK).expect("a constant pattern"))
}

/// A reference-style definition, `[id]: target`; a footnote definition (`[^id]: text`) is not one.
const REF_DEF: &str = r#"(?m)^ {0,3}\[[^\]^][^\]]*\]:[ \t\n\f\r]*([^ \t\n\f\r]+)"#;

fn ref_def() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(REF_DEF).expect("a constant pattern"))
}

/// Go's `filepath.ToSlash`: every backslash a slash.
fn filepath_slash(p: &str) -> String {
    p.replace('\\', "/")
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn frontmatter_as_the_file_holds_it() {
        let (open, text, close, body) = block("---\ntype: Note\r\n---\r\nBody\r\n");
        assert_eq!(open, "---\n");
        assert_eq!(text, "type: Note\n");
        assert_eq!(close, "---\r\n");
        assert_eq!(body, "Body\r\n");

        let (open, text, close, body) = block("\u{feff}---\ntype: Note\n---\n");
        assert_eq!(open, "\u{feff}---\n");
        assert_eq!(text, "type: Note\n");
        assert_eq!(close, "---\n");
        assert_eq!(body, "");

        let unclosed = "---\ntype: Note\nbody never closes\n";
        assert_eq!(split_frontmatter(unclosed), None);
        assert_eq!(split_frontmatter("# Title\n"), None);
    }

    #[test]
    fn a_concept_id_and_a_concept_file() {
        assert_eq!(concept_id("concepts/joy.md"), "concepts/joy");
        assert_eq!(concept_id("../joy.md"), "");
        assert_eq!(concept_id("a\\b.md"), "a/b");
        assert!(is_concept_file("concepts/JOY.MD"));
        assert!(!is_concept_file("index.md"));
        assert!(!is_concept_file(".capsa/a.md"));
        assert!(!is_concept_file("a/b/.hidden.md"));
    }

    #[test]
    fn a_link_resolves_inside_the_bundle_or_not_at_all() {
        let cases: [(&str, &str, &str, bool); 9] = [
            ("concepts", "/joy.md#links", "joy.md", true),
            ("concepts", "./joy.md", "concepts/joy.md", true),
            ("concepts", "../joy.md", "joy.md", true),
            ("concepts", "../../../etc/passwd", "", false),
            ("concepts", "https://example.com/x.md", "", false),
            ("concepts", "mailto:a@b.c", "", false),
            ("concepts", "//host/x.md", "", false),
            ("", "#fragment-only", "", false),
            ("concepts", "%20joy.md", "concepts/ joy.md", true),
        ];
        for (dir, target, want, want_in) in cases {
            assert_eq!(resolve_path(dir, target), (want.to_string(), want_in));
        }
    }

    #[test]
    fn the_first_line_of_prose() {
        assert_eq!(first_prose_line("# T\n\n> A quote.\n"), "A quote.");
        let body = "```\nnot prose\n```\n| a | b |\n![x](y.png)\n- 1. item\n";
        assert_eq!(first_prose_line(body), "item");
        assert_eq!(first_prose_line("```\nno prose\n"), "");
    }

    #[test]
    fn the_links_of_a_body() {
        let body = "![img](x.png) [a](b.md) [a](b.md) [a][ref]\n[ref]: /root.md \"t\"\n[^fn]: no";
        assert_eq!(links_of(body), ["b.md", "/root.md"]);
    }

    /// The block of a concept file as four strings: the opening line, the text between the delimiters,
    /// the closing line and the body.
    fn block(content: &str) -> (String, String, String, String) {
        let (front, body) = split_frontmatter(content).expect("a concept");
        (front.open, front.text(), front.close, body.to_string())
    }
}
