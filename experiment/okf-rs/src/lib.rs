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

/// The scan of a bundle directory and the edges of its link graph (`okf/bundle.go`).
pub mod bundle;
/// The chunker and the `Outline` (`okf/chunk.go`).
pub mod chunk;
/// The YAML of a frontmatter: the node tree, go-yaml's resolver and the decoder (`okf/okf.go`'s YAML).
pub mod yaml;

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
        off += nl? + 1;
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

/// How Go's `net/url` reads one component of a URL when it unescapes it: the bytes it takes as written.
#[derive(Clone, Copy, PartialEq, Eq)]
enum Encoding {
    Host,
    Zone,
    UserPassword,
    Path,
}

/// Go's `url.Parse`'s scheme, in lower case, where the text has one and `Parse` stands without an error:
/// `None` when it has none, and where Go refuses the text — the target is a local path there. The text
/// carries no fragment (`resolve_path` has cut it). A control byte is an error; what stands after the
/// scheme is cut at the first `?` and, when it does not start with `/`, is opaque and not read; otherwise
/// the authority (`parse_authority`) and the path's escapes are read as go1.27.5 reads them.
fn url_scheme(raw: &str) -> Option<String> {
    if raw.bytes().any(|c| c < 0x20 || c == 0x7f) {
        return None;
    }
    let b = raw.as_bytes();
    let mut colon = None;
    for (i, &c) in b.iter().enumerate() {
        match c {
            b'a'..=b'z' | b'A'..=b'Z' => {}
            b'0'..=b'9' | b'+' | b'-' | b'.' => {
                if i == 0 {
                    return None;
                }
            }
            b':' => {
                if i == 0 {
                    return None;
                }
                colon = Some(i);
                break;
            }
            _ => return None,
        }
    }
    let colon = colon?;
    let scheme = raw[..colon].to_ascii_lowercase();
    let rest = raw[colon + 1..].split('?').next().unwrap_or("");
    if !rest.starts_with('/') {
        return Some(scheme);
    }
    let mut path = rest;
    if let Some(after) = rest.strip_prefix("//") {
        let (authority, tail) = match after.find('/') {
            Some(i) => (&after[..i], &after[i..]),
            None => (after, ""),
        };
        parse_authority(&scheme, authority)?;
        path = tail;
    }
    unescape(path, Encoding::Path)?;
    Some(scheme)
}

/// Go's `parseAuthority`: the host after the last `@`, then the user information's characters and escapes.
fn parse_authority(scheme: &str, authority: &str) -> Option<()> {
    let (userinfo, host) = match authority.rfind('@') {
        None => (None, authority),
        Some(i) => (Some(&authority[..i]), &authority[i + 1..]),
    };
    parse_host(scheme, host)?;
    let Some(userinfo) = userinfo else {
        return Some(());
    };
    if !valid_userinfo(userinfo) {
        return None;
    }
    match userinfo.find(':') {
        None => unescape(userinfo, Encoding::UserPassword)?,
        Some(i) => {
            unescape(&userinfo[..i], Encoding::UserPassword)?;
            unescape(&userinfo[i + 1..], Encoding::UserPassword)?
        }
    };
    Some(())
}

/// Go's `parseHost`: a `[` not at the start is an error; at the start the host is bracketed — it needs
/// `]`, a port of digits after it and, inside, an IPv6 address (`parse_addr`), never an IPv4 one.
/// Otherwise the port follows a colon: the last one, but for `http` and `https` the first, which makes a
/// second colon in their host an error. Then the host's own characters and escapes.
fn parse_host(scheme: &str, host: &str) -> Option<()> {
    match host.rfind('[') {
        Some(0) => {
            let close = host.rfind(']')?;
            let colon_port = &host[close + 1..];
            if !valid_optional_port(colon_port) {
                return None;
            }
            unescape(colon_port, Encoding::Host)?;
            let hostname = &host[1..close];
            let bytes = match hostname.find("%25") {
                Some(zone) => {
                    let mut bytes = unescape(&hostname[..zone], Encoding::Host)?;
                    bytes.extend(unescape(&hostname[zone..], Encoding::Zone)?);
                    bytes
                }
                None => unescape(hostname, Encoding::Host)?,
            };
            if parse_addr(&bytes)? {
                return None;
            }
            Some(())
        }
        Some(_) => None,
        None => {
            if let Some(mut i) = host.find(':') {
                let last = host.rfind(':')?;
                if last != i && scheme != "http" && scheme != "https" {
                    i = last;
                }
                if !valid_optional_port(&host[i..]) {
                    return None;
                }
            }
            unescape(host, Encoding::Host)?;
            Some(())
        }
    }
}

/// Go's `netip.ParseAddr`: `None` where it fails, else whether the address is an IPv4 one (`Addr.Is4`).
fn parse_addr(s: &[u8]) -> Option<bool> {
    for &c in s {
        match c {
            b'.' => return parse_ipv4_fields(s).then_some(true),
            b':' => return parse_ipv6(s).then_some(false),
            b'%' => return None,
            _ => {}
        }
    }
    None
}

/// Go's `parseIPv4Fields`: four fields of at most three digits, none with a leading zero.
fn parse_ipv4_fields(s: &[u8]) -> bool {
    let (mut val, mut pos, mut digits) = (0u32, 0usize, 0usize);
    for (i, &c) in s.iter().enumerate() {
        if c.is_ascii_digit() {
            if digits == 1 && val == 0 {
                return false;
            }
            val = val * 10 + u32::from(c - b'0');
            digits += 1;
            if val > 255 {
                return false;
            }
        } else if c == b'.' {
            if i == 0 || i + 1 == s.len() || s[i - 1] == b'.' {
                return false;
            }
            if pos == 3 {
                return false;
            }
            pos += 1;
            val = 0;
            digits = 0;
        } else {
            return false;
        }
    }
    pos == 3
}

/// Go's `parseIPv6`: groups of at most four hex digits around one `::`, an IPv4 address in the last two
/// fields, and a zone after a `%` — never an empty one.
fn parse_ipv6(input: &[u8]) -> bool {
    let mut s = input;
    if let Some(i) = s.iter().position(|&c| c == b'%') {
        if i + 1 == s.len() {
            return false;
        }
        s = &s[..i];
    }
    let mut ellipsis: Option<usize> = None;
    if s.starts_with(b"::") {
        ellipsis = Some(0);
        s = &s[2..];
        if s.is_empty() {
            return true;
        }
    }
    let mut i = 0usize;
    while i < 16 {
        let mut off = 0usize;
        let mut acc = 0u32;
        while off < s.len() {
            let c = s[off];
            if !c.is_ascii_hexdigit() {
                break;
            }
            acc = acc << 4 | u32::from(unhex(c));
            if off > 3 || acc > 0xffff {
                return false;
            }
            off += 1;
        }
        if off == 0 {
            return false;
        }
        if off < s.len() && s[off] == b'.' {
            if ellipsis.is_none() && i != 12 {
                return false;
            }
            if i + 4 > 16 || !parse_ipv4_fields(s) {
                return false;
            }
            i += 4;
            s = &[];
            break;
        }
        i += 2;
        s = &s[off..];
        if s.is_empty() {
            break;
        }
        if s[0] != b':' || s.len() == 1 {
            return false;
        }
        s = &s[1..];
        if s[0] == b':' {
            if ellipsis.is_some() {
                return false;
            }
            ellipsis = Some(i);
            s = &s[1..];
            if s.is_empty() {
                break;
            }
        }
    }
    if !s.is_empty() {
        return false;
    }
    if i < 16 {
        return ellipsis.is_some();
    }
    ellipsis.is_none()
}

/// Go's `validOptionalPort`: nothing, or a colon and digits.
fn valid_optional_port(port: &str) -> bool {
    let b = port.as_bytes();
    b.is_empty() || (b[0] == b':' && b[1..].iter().all(u8::is_ascii_digit))
}

/// Go's `validUserinfo`: ASCII letters and digits, and the characters RFC 3986 lets stand there.
fn valid_userinfo(s: &str) -> bool {
    s.chars()
        .all(|r| r.is_ascii_alphanumeric() || "-._:~!$&'()*+,;=%@".contains(r))
}

/// A byte below 0x80 that a host or a zone does not hold.
fn bad_host_byte(c: u8, mode: Encoding) -> bool {
    matches!(mode, Encoding::Host | Encoding::Zone) && c < 0x80 && should_escape(c, mode)
}

/// Go's `shouldEscape` for the host and the zone: a letter, a digit, `-_.~` and the characters a host
/// takes as written are not escaped. The other modes are read by `unescape` for their escapes alone.
fn should_escape(c: u8, mode: Encoding) -> bool {
    if c.is_ascii_alphanumeric() {
        return false;
    }
    if matches!(mode, Encoding::Host | Encoding::Zone) && b"!$&'()*+,;=:[]<>\"".contains(&c) {
        return false;
    }
    !matches!(c, b'-' | b'_' | b'.' | b'~')
}

/// Go's `unescape` as far as it can fail: every `%` two hex digits follow — in a host only a byte from
/// 0x80 or `%25`, in a zone also a byte a host takes as written or a space — and a byte below 0x80 that
/// a host or a zone does not hold is an error. `None` for an error, else the bytes.
fn unescape(s: &str, mode: Encoding) -> Option<Vec<u8>> {
    let b = s.as_bytes();
    let mut out = Vec::with_capacity(b.len());
    let mut i = 0;
    while i < b.len() {
        if b[i] == b'%' {
            if i + 2 >= b.len() || !is_hex(b[i + 1]) || !is_hex(b[i + 2]) {
                return None;
            }
            let pct = b[i + 1] == b'2' && b[i + 2] == b'5';
            let v = unhex(b[i + 1]) << 4 | unhex(b[i + 2]);
            if mode == Encoding::Host && v < 0x80 && !pct {
                return None;
            }
            if mode == Encoding::Zone && !pct && v != b' ' && should_escape(v, Encoding::Host) {
                return None;
            }
            out.push(v);
            i += 3;
        } else {
            if bad_host_byte(b[i], mode) {
                return None;
            }
            out.push(b[i]);
            i += 1;
        }
    }
    Some(out)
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
pub(crate) fn path_clean(p: &str) -> String {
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
        // An empty path element, or a `.` element.
        if b[r] == b'/' || (b[r] == b'.' && (r + 1 == b.len() || b[r + 1] == b'/')) {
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
        let cases: [(&str, &str, &str, bool); 10] = [
            ("concepts", "/joy.md#links", "joy.md", true),
            ("concepts", "./joy.md", "concepts/joy.md", true),
            ("concepts", "../joy.md", "joy.md", true),
            ("concepts", "../../../etc/passwd", "", false),
            ("concepts", "https://example.com/x.md", "", false),
            ("concepts", "mailto:a@b.c", "", false),
            ("concepts", "//host/x.md", "", false),
            ("", "#fragment-only", "", false),
            ("concepts", "%20joy.md", "concepts/ joy.md", true),
            ("concepts", ":joy.md", "concepts/:joy.md", true),
        ];
        for (dir, target, want, want_in) in cases {
            assert_eq!(resolve_path(dir, target), (want.to_string(), want_in));
        }
    }

    /// Go's answers (go1.27.5) for 78 targets: what `url.Parse` refuses is a local path, and what it
    /// takes with a scheme is not in the bundle.
    #[test]
    fn a_target_is_a_url_as_go_parses_it() {
        let d = "concepts";
        let cases: [(&str, &str, &str, bool); 78] = [
            (d, ":joy.md", "concepts/:joy.md", true),
            (d, "http://[", "concepts/http:/[", true),
            (d, "http://a:8x/", "concepts/http:/a:8x", true),
            (d, "http://a b/", "concepts/http:/a b", true),
            (d, "http://u se@h/", "concepts/http:/u se@h", true),
            (d, "http://[::1]x/", "concepts/http:/[::1]x", true),
            (
                d,
                "http://[fe80::1%25%2F]/",
                "concepts/http:/[fe80::1%/]",
                true,
            ),
            (d, "http://[%25/", "concepts/http:/[%", true),
            (d, "http://a%41/", "concepts/http:/aA", true),
            (d, "http://a\"b/", "", false),
            (d, "http://a{b}/", "concepts/http:/a{b}", true),
            (d, "mailto:a%zz@b.c", "", false),
            (d, "https://example.com/x", "", false),
            (d, "http://[::1]/", "", false),
            (d, "http://[::1]:8080/", "", false),
            (d, "http://[1.2.3.4]/", "concepts/http:/[1.2.3.4]", true),
            (d, "http://[fe80::1%25eth0]/", "", false),
            (d, "http://[::ffff:1.2.3.4]/", "", false),
            (d, "http://a[::1]/", "concepts/http:/a[::1]", true),
            (d, "http://[[::1]]/", "concepts/http:/[[::1]]", true),
            (d, "http://a:80:80/", "concepts/http:/a:80:80", true),
            (d, "ftp://a:80:80/", "", false),
            (d, "ftp://a:80:2/", "", false),
            (d, "http://a:80/", "", false),
            (d, "http://a:/", "", false),
            (d, "http://u%zz@h/", "", false),
            (d, "http://a%2Fb/", "concepts/http:/a/b", true),
            (d, "http://a%C3%A9/", "", false),
            (d, "http://a%25b/", "", false),
            (
                d,
                "http://[fe80::1%25a%2Fb]/",
                "concepts/http:/[fe80::1%a/b]",
                true,
            ),
            (d, "http://[fe80::1%25a%20b]/", "", false),
            (
                d,
                "http://[fe80::1%25et h0]/",
                "concepts/http:/[fe80::1%et h0]",
                true,
            ),
            (d, "http://x/%zz", "", false),
            (d, "http://x/%2f", "", false),
            (d, "http://a?%zz", "", false),
            (d, "HTTP://A/", "", false),
            (d, "a1+b-c.:/x", "", false),
            (d, "1a:/x", "concepts/1a:/x", true),
            (d, "a_b://x", "concepts/a_b:/x", true),
            (d, "http://[::1]:8x/", "concepts/http:/[::1]:8x", true),
            (d, "http://[fe80::1%25]/", "concepts/http:/[fe80::1%]", true),
            (d, "http://[::]/", "", false),
            (d, "http://[1:2:3:4:5:6:7:8]/", "", false),
            (
                d,
                "http://[1:2:3:4:5:6:7:8:9]/",
                "concepts/http:/[1:2:3:4:5:6:7:8:9]",
                true,
            ),
            (
                d,
                "http://[1:2:3:4:5:6:7:1.2.3.4]/",
                "concepts/http:/[1:2:3:4:5:6:7:1.2.3.4]",
                true,
            ),
            (
                d,
                "http://[::01.2.3.4]/",
                "concepts/http:/[::01.2.3.4]",
                true,
            ),
            (d, "http://[1::2::3]/", "concepts/http:/[1::2::3]", true),
            (d, "http://[:]/", "concepts/http:/[:]", true),
            (d, "http://[1:]/", "concepts/http:/[1:]", true),
            (d, "http://[::0001]/", "", false),
            (d, "http://[::00001]/", "concepts/http:/[::00001]", true),
            (
                d,
                "http://[v1.fe80::1]/",
                "concepts/http:/[v1.fe80::1]",
                true,
            ),
            (d, "http://a\\", "concepts/http:/a", true),
            (d, "http://a%b/", "", false),
            (d, "http://a%2/", "", false),
            (d, "https://a:b:c/", "concepts/https:/a:b:c", true),
            (d, "foo://a:80:x/", "concepts/foo:/a:80:x", true),
            (d, "http://u:se%zz@h/", "", false),
            (d, "mailto:", "", false),
            (d, "x:y", "", false),
            (d, "http:/x", "", false),
            (d, "http:///x", "", false),
            (d, "http://", "", false),
            (d, "http:/a b", "", false),
            (d, "http:/[", "", false),
            (d, "http://a:80", "", false),
            (d, "http://[fe80::1%25eth0]:80/", "", false),
            (d, "http://[fe80::1%25eth%20]/", "", false),
            (
                d,
                "http://[fe80::1%25%C3%A9]/",
                "concepts/http:/[fe80::1%é]",
                true,
            ),
            (d, "http://@/", "", false),
            (d, "http://jane:p@ssword@google.com", "", false),
            (d, "http://u@[::1]/", "", false),
            (d, "http://[1.2.3]/", "concepts/http:/[1.2.3]", true),
            (d, "http://[%25", "concepts/http:/[%", true),
            (d, "http://]", "", false),
            (d, "http://a]", "", false),
            (d, "x:/[", "", false),
            (d, "http:/[::1]", "", false),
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
        let text = front.text();
        (front.open, text, front.close, body.to_string())
    }
}

/// A `generated` or `verified` entry (`okf/okf.go`).
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Event {
    pub by: String,
    pub at: yaml::Time,
    pub has_at: bool,
}

/// A `sources` entry (`okf/okf.go`).
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Source {
    pub resource: String,
    pub id: String,
    pub title: String,
}

/// One OKF concept document (`okf/okf.go`): the fields `ParseConcept` reads and the frontmatter as parsed.
#[derive(Debug, Clone, PartialEq)]
pub struct Concept {
    pub id: String,
    pub dir: String,
    pub typ: String,
    pub title: String,
    pub description: String,
    pub tags: Vec<String>,
    /// Never empty: `stable` when absent; an unknown value is kept raw.
    pub status: String,
    pub stale_after: Option<yaml::Time>,
    pub stale_malformed: bool,
    pub superseded_by: String,
    pub frontmatter: Vec<(String, yaml::Value)>,
    pub generated: Option<Event>,
    pub verified: Vec<Event>,
    pub sources: Vec<Source>,
    pub links: Vec<String>,
    pub body: String,
    pub content: String,
}

/// `ErrNotConcept`: a Markdown file that is not a concept — no frontmatter or no `type`. Not a bundle
/// error: the file is skipped.
pub const ERR_NOT_CONCEPT: &str = "okf: not a concept";

impl Concept {
    /// The trust tier of the CURRENT verification events alone (§5.3).
    pub fn trust_tier(&self) -> &'static str {
        let has_generated = self.generated.as_ref().is_some_and(|g| g.has_at);
        let generated = self.generated.as_ref().map(|g| g.at.unix()).unwrap_or(0);
        let (mut human, mut machine) = (false, false);
        for e in &self.verified {
            if !e.has_at || (has_generated && e.at.unix() < generated) {
                continue;
            }
            if e.by.starts_with("human:") {
                human = true;
            } else {
                machine = true;
            }
        }
        if human {
            TRUST_HUMAN_REVIEWED
        } else if machine {
            TRUST_MACHINE_CONFIRMED
        } else {
            TRUST_UNVERIFIED
        }
    }

    /// The staleness decision of §5.5: `now >= stale_after`, and a `stale_after` that did not parse is
    /// never fresh.
    pub fn is_stale(&self, now: yaml::Time) -> bool {
        if self.stale_malformed {
            return true;
        }
        self.stale_after.is_some_and(|t| now.unix() >= t.unix())
    }

    /// Draft and stable are current knowledge; deprecated and unknown statuses are not (§5.4).
    pub fn is_current(&self) -> bool {
        self.status == STATUS_STABLE || self.status == STATUS_DRAFT
    }
}

/// Parses one concept document: `id` the concept id, `dir` the bundle-relative directory of the file.
/// `Ok(None)` is a file that is not a concept; `Err` is malformed frontmatter of a file that claims to
/// be one.
pub fn parse_concept(id: &str, dir: &str, content: &[u8]) -> Result<Option<Concept>, String> {
    let raw = String::from_utf8_lossy(content)
        .trim_start_matches('\u{feff}')
        .to_string();
    let text = normalise_line_ends(&raw);
    let Some((front, body)) = split_frontmatter(&text) else {
        return Ok(None);
    };
    let node = yaml::parse(&front.text()).map_err(|e| format!("okf: {id}: frontmatter: {e}"))?;
    let pairs = match yaml::decode(&node).map_err(|e| format!("okf: {id}: frontmatter: {e}"))? {
        yaml::Value::Map(pairs) => pairs,
        _ => return Ok(None),
    };
    let fm: Vec<(String, yaml::Value)> = pairs
        .into_iter()
        .map(|(k, v)| (as_str(&k).unwrap_or_default().to_string(), v))
        .collect();
    let lookup = |key: &str| fm_get(&fm, key);
    let typ = str(lookup("type"));
    if typ.is_empty() {
        return Ok(None);
    }
    let mut status = str(lookup("status"));
    if status.is_empty() {
        status = STATUS_STABLE.to_string();
    }
    let mut stale_after = None;
    let mut stale_malformed = false;
    if let Some(v) = lookup("stale_after").filter(|v| !is_null(v)) {
        match parse_time(v) {
            Some(t) => stale_after = Some(t),
            None => stale_malformed = true,
        }
    }
    let c = Concept {
        id: id.to_string(),
        dir: dir.to_string(),
        typ,
        title: str(lookup("title")),
        description: str(lookup("description")),
        tags: str_list(lookup("tags")),
        status,
        stale_after,
        stale_malformed,
        superseded_by: str(lookup("superseded_by")),
        frontmatter: Vec::new(),
        generated: event_of(lookup("generated")),
        verified: events_of(lookup("verified")),
        sources: sources_of(lookup("sources")),
        links: Vec::new(),
        body: body.to_string(),
        content: raw,
    };
    let mut c = c;
    c.links = links_of(&c.body);
    c.frontmatter = fm;
    Ok(Some(c))
}

/// The value under a key of the frontmatter.
fn fm_get<'a>(fm: &'a [(String, yaml::Value)], key: &str) -> Option<&'a yaml::Value> {
    fm.iter().find(|(k, _)| k == key).map(|(_, v)| v)
}

fn as_str(v: &yaml::Value) -> Option<&str> {
    match v {
        yaml::Value::Str(s) => Some(s.as_str()),
        yaml::Value::Null => Some(""),
        _ => None,
    }
}

/// `str`: a string trimmed; anything else as Go prints it; an absent or null key is empty.
pub(crate) fn str(v: Option<&yaml::Value>) -> String {
    match v {
        None | Some(yaml::Value::Null) => String::new(),
        Some(yaml::Value::Str(s)) => s.trim().to_string(),
        Some(other) => yaml::go_sprint(other).trim().to_string(),
    }
}

/// `strList` (§11.2 rule 2): a list field takes one item as a list of one; a scalar is never split.
fn str_list(v: Option<&yaml::Value>) -> Vec<String> {
    match v {
        Some(yaml::Value::Seq(items)) => items
            .iter()
            .map(|it| str(Some(it)))
            .filter(|s| !s.is_empty())
            .collect(),
        Some(yaml::Value::Str(s)) if !s.is_empty() => vec![s.clone()],
        _ => Vec::new(),
    }
}

/// `isNull` (§11.2 rule 1): a null and an empty string are an absent key.
fn is_null(v: &yaml::Value) -> bool {
    matches!(v, yaml::Value::Null) || as_str(v) == Some("")
}

/// `parseTime`: a YAML-native timestamp and the two RFC 3339 forms of §5.
fn parse_time(v: &yaml::Value) -> Option<yaml::Time> {
    match v {
        yaml::Value::Time(t) => Some(*t),
        yaml::Value::Str(s) => yaml::parse_timestamp(s.trim(), true),
        _ => None,
    }
}

/// The value under a string key of a mapping value.
fn m_get<'a>(pairs: &'a [(yaml::Value, yaml::Value)], key: &str) -> Option<&'a yaml::Value> {
    pairs
        .iter()
        .find(|(k, _)| matches!(k, yaml::Value::Str(s) if s == key))
        .map(|(_, v)| v)
}

fn event_of(v: Option<&yaml::Value>) -> Option<Event> {
    let yaml::Value::Map(pairs) = v? else {
        return None;
    };
    let by = str(m_get(pairs, "by"));
    if by.is_empty() {
        return None;
    }
    let at = m_get(pairs, "at").and_then(parse_time);
    Some(Event {
        by,
        at: at.unwrap_or_else(day_zero),
        has_at: at.is_some(),
    })
}

/// Go's zero `time.Time`, the `at` of an event that has none: never compared, `has_at` is false.
fn day_zero() -> yaml::Time {
    yaml::Time {
        year: 1,
        month: 1,
        day: 1,
        hour: 0,
        minute: 0,
        second: 0,
        nano: 0,
        offset_min: 0,
    }
}

/// `listOf` (§11.2 rule 2): a list is itself, a bare mapping is a list of one item, anything else none.
fn list_of(v: Option<&yaml::Value>) -> Vec<&yaml::Value> {
    match v {
        Some(yaml::Value::Seq(items)) => items.iter().collect(),
        Some(m @ yaml::Value::Map(_)) => vec![m],
        _ => Vec::new(),
    }
}

/// `eventsOf` (§5.2): an entry without both `by` and `at` is ignored (§11.2 rule 3).
fn events_of(v: Option<&yaml::Value>) -> Vec<Event> {
    list_of(v)
        .iter()
        .filter_map(|it| event_of(Some(it)))
        .filter(|e| e.has_at)
        .collect()
}

/// `sourcesOf` (§5.1): the entries that carry a `resource`.
fn sources_of(v: Option<&yaml::Value>) -> Vec<Source> {
    list_of(v)
        .iter()
        .filter_map(|it| match it {
            yaml::Value::Map(pairs) => {
                let resource = str(m_get(pairs, "resource"));
                if resource.is_empty() {
                    return None;
                }
                Some(Source {
                    resource,
                    id: str(m_get(pairs, "id")),
                    title: str(m_get(pairs, "title")),
                })
            }
            _ => None,
        })
        .collect()
}

#[cfg(test)]
mod concept_tests {
    use super::*;

    fn doc() -> String {
        let mut s = String::from("---\ntype: Note\ntitle: Joy\ntags: [a, b]\nstatus: draft\n");
        s.push_str("stale_after: 2026-12-31\nverified:\n  - by: human:x\n");
        s.push_str("    at: 2026-12-01T00:00:00Z\nsources:\n  - resource: r1\n    id: i1\n");
        s.push_str("---\nBody [l](x.md)\n");
        s
    }

    #[test]
    fn a_concept_and_its_fields() {
        let c = parse_concept("concepts/joy", "concepts", doc().as_bytes())
            .unwrap()
            .unwrap();
        assert_eq!(c.typ, "Note");
        assert_eq!(c.title, "Joy");
        assert_eq!(c.tags, ["a", "b"]);
        assert_eq!(c.status, "draft");
        assert_eq!(c.stale_after.map(|t| t.day), Some(31));
        assert!(!c.stale_malformed);
        assert_eq!(c.trust_tier(), TRUST_HUMAN_REVIEWED);
        assert_eq!(c.links, ["x.md"]);
        assert_eq!(c.sources[0].resource, "r1");
        assert_eq!(c.body, "Body [l](x.md)\n");
    }

    #[test]
    fn not_a_concept_and_a_malformed_stale() {
        assert_eq!(parse_concept("a", "", b"# Title\n").unwrap(), None);
        assert_eq!(
            parse_concept("a", "", b"---\ntitle: x\n---\n").unwrap(),
            None
        );
        let doc = "---\ntype: Note\nstale_after: soon\n---\n";
        let c = parse_concept("a", "", doc.as_bytes()).unwrap().unwrap();
        assert!(c.stale_malformed && c.is_stale(day_zero()));
        assert!(c.is_current());
        let bad = "---\ntype: [x\n---\n";
        assert!(parse_concept("a", "", bad.as_bytes()).is_err());
    }
}
