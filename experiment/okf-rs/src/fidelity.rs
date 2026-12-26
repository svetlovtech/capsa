//! The facts of the Rust side of the fidelity job, in the form the Go program writes them
//! (`experiment/okf-rs/fidelity/main.go`): a line a fact — the bundle, the path, the field and the value,
//! each cut by a tab. A percent sign, a tab, a line feed or a carriage return in one of the three names is
//! `%25`, `%09`, `%0A` or `%0D` (the Go program's `key`), so that no name cuts the line.
//!
//! A fact is printed as the file that answers it is ported: one the Go side prints and this side does not
//! yet is pending in the comparison, never a difference. The order of the port is the order a reader meets
//! the Go files in: `okf/okf.go`, `okf/bundle.go`, `okf/manifest.go`, `okf/chunk.go`, `okf/exclude.go`,
//! `okf/fix.go`, `okf/hygiene.go`, `okf/retarget.go`, `okf/tasks.go`, then the linter.

use std::path::Path;

use crate::yaml::{self, Time, Value};
use crate::{Concept, Event};

/// The fuzz corpora a directory of seeds is read through: the three functions of the Go package whose
/// inputs are text alone.
pub const SEED_FAMILIES: [&str; 3] = ["FuzzParseConcept", "FuzzChunkBody", "FuzzResolvePath"];

/// Prints every fact of the directory named into `out`: a bundle is scanned, chunked and linted; a
/// directory named `fuzz` is read seed by seed. `now` is the instant the staleness rule compares against.
pub fn dump(out: &mut String, dir: &str, now: &str) -> Result<(), String> {
    let now =
        yaml::parse_timestamp(now, true).ok_or_else(|| format!("-now: not RFC 3339: {now}"))?;
    if Path::new(dir).file_name().and_then(|s| s.to_str()) == Some("fuzz") {
        return of_seeds(out, dir, &now);
    }
    of_bundle(out, dir, &now)
}

/// The facts of a bundle, as the Go program's `ofBundle` prints them: the scan's lists, the edges, and
/// of every concept its fields and its chunks. The manifest of the root index and the linter's findings
/// wait for `okf/manifest.go` and `okf/lint.go`: their facts are pending.
fn of_bundle(out: &mut String, dir: &str, now: &Time) -> Result<(), String> {
    let b = crate::bundle::scan_bundle(dir)?;
    let mut d = Dumper {
        out,
        bundle: dir.to_string(),
        now: *now,
    };
    let s = |v: &str| s_quote(v);
    let quoted = |v: &[String]| v.iter().map(|x| s(x.as_str())).collect::<Vec<_>>();
    d.fact(".", "version", &s(&b.version));
    d.fact(".", "title", &s(&b.title));
    d.fact(".", "description", &s(&b.description));
    d.facts(".", "assets", &quoted(&b.assets));
    d.facts(".", "nonconcepts", &quoted(&b.non_concepts));
    d.facts(".", "skipped", &quoted(&b.skipped));
    d.fact(".", "excluded", &format!("i:{}", b.excluded));
    d.facts(".", "bom", &quoted(&b.byte_order_mark));
    let reserved: Vec<String> = b.reserved.iter().map(|r| r.path.clone()).collect();
    d.facts(".", "reserved", &quoted(&reserved));
    let mut lines: Vec<String> = b
        .edges()
        .iter()
        .map(|e| format!("{} {} {}", e.from, e.to, e.kind))
        .collect();
    lines.sort();
    d.facts(".", "edges", &quoted(&lines));
    for fe in &b.file_errors {
        // The text of the error is each implementation's own; its class is the fact.
        d.fact(&fe.path, "error", "s:frontmatter");
    }
    for c in &b.concepts {
        d.concept(&format!("{}.md", c.id), c);
    }
    // `manifest.*` and `lint.N` wait for `okf/manifest.go` and `okf/lint.go`.
    Ok(())
}

struct Dumper<'a> {
    out: &'a mut String,
    bundle: String,
    now: Time,
}

impl Dumper<'_> {
    /// One line: the bundle, the path, the field and the value.
    fn fact(&mut self, rel: &str, field: &str, value: &str) {
        self.out.push_str(&key(&self.bundle));
        self.out.push('\t');
        self.out.push_str(&key(rel));
        self.out.push('\t');
        self.out.push_str(&key(field));
        self.out.push('\t');
        self.out.push_str(value);
        self.out.push('\n');
    }

    fn facts(&mut self, rel: &str, field: &str, values: &[String]) {
        self.fact(rel, field, &list(values));
    }

    fn concept(&mut self, rel: &str, c: &Concept) {
        let s = |v: &str| s_quote(v);
        self.fact(rel, "type", &s(&c.typ));
        self.fact(rel, "dir", &s(&c.dir));
        self.fact(rel, "title", &s(&c.title));
        self.fact(rel, "description", &s(&c.description));
        self.facts(
            rel,
            "tags",
            &c.tags.iter().map(|t| s(t.as_str())).collect::<Vec<_>>(),
        );
        self.fact(rel, "status", &s(&c.status));
        self.fact(rel, "current", &bool_(c.is_current()));
        self.fact(rel, "stale", &bool_(c.is_stale(self.now)));
        self.fact(rel, "stale_malformed", &bool_(c.stale_malformed));
        self.fact(rel, "superseded_by", &s(&c.superseded_by));
        self.fact(rel, "trust_tier", &s(c.trust_tier()));
        self.facts(
            rel,
            "links",
            &c.links.iter().map(|t| s(t.as_str())).collect::<Vec<_>>(),
        );
        let stale_after = c.stale_after.as_ref().map_or("null".to_string(), t_rfc3339);
        self.fact(rel, "stale_after", &stale_after);
        let generated = c.generated.as_ref().map_or("null".to_string(), event);
        self.fact(rel, "generated", &generated);
        let verified: Vec<String> = c.verified.iter().map(event).collect();
        self.facts(rel, "verified", &verified);
        let sources: Vec<String> = c
            .sources
            .iter()
            .map(|x| map3(&x.id, &x.resource, &x.title))
            .collect();
        self.facts(rel, "sources", &sources);
        self.fact(rel, "body", &s(&c.body));
        let mut keys: Vec<&(String, Value)> = c.frontmatter.iter().collect();
        keys.sort_by(|a, b| a.0.cmp(&b.0));
        for (k, v) in keys {
            self.fact(rel, &format!("fm.{k}"), &show(v));
        }
        let chunks = crate::chunk::chunk_body(&c.body, crate::chunk::default_chunk_options());
        self.chunks(rel, &chunks);
    }

    /// The count, then each chunk's heading and text (`okf.ChunkBody` under the options given).
    fn chunks(&mut self, rel: &str, chunks: &[crate::chunk::Chunk]) {
        self.fact(rel, "chunks", &format!("i:{}", chunks.len()));
        for c in chunks {
            let h = s_quote(c.heading.as_bytes());
            self.fact(rel, &format!("chunk.{}.heading", c.ord), &h);
            let t = s_quote(c.text.as_bytes());
            self.fact(rel, &format!("chunk.{}.text", c.ord), &t);
        }
    }
}

/// The facts of a directory of Go fuzz corpora: every file of a family is one input, as the Go fuzz
/// function reads its arguments (`okf/fuzz_test.go`, `okf/chunk_fuzz_test.go`).
fn of_seeds(out: &mut String, dir: &str, now: &Time) -> Result<(), String> {
    let mut d = Dumper {
        out,
        bundle: dir.to_string(),
        now: *now,
    };
    for fam in SEED_FAMILIES {
        let fam_dir = Path::new(dir).join(fam);
        let Ok(entries) = std::fs::read_dir(&fam_dir) else {
            continue;
        };
        let mut files: Vec<String> = entries
            .filter_map(|e| e.ok())
            .filter(|e| !e.path().is_dir())
            .filter_map(|e| e.file_name().into_string().ok())
            .collect();
        files.sort();
        for name in files {
            let vals = corpus(&fam_dir.join(&name))?;
            d.of_seed(&format!("{fam}/{name}"), fam, &vals)?;
        }
    }
    Ok(())
}

impl Dumper<'_> {
    /// The facts of one seed: the inputs, then what the function answers.
    fn of_seed(&mut self, name: &str, fam: &str, vals: &[CorpusValue]) -> Result<(), String> {
        let inputs: Vec<String> = vals.iter().map(CorpusValue::shown).collect();
        self.facts(name, "input", &inputs);
        match fam {
            "FuzzParseConcept" => {
                if vals.len() != 2 || vals[0].kind != "[]byte" || vals[1].kind != "string" {
                    return Err(format!(
                        "{name}: the arguments are a byte slice and a string"
                    ));
                }
                // The fuzz function reads a directory that is a clean local path, and the root otherwise.
                let mut dir = String::from_utf8_lossy(&vals[1].bytes).to_string();
                let clean = crate::path_clean(&dir);
                if !dir.is_empty() && (clean != dir || !is_local(&clean)) {
                    dir.clear();
                }
                let c = crate::parse_concept("concepts/fuzz", &dir, &vals[0].bytes);
                match c {
                    Err(_) => {
                        let d = s_quote(&dir);
                        self.fact(name, "dir", &d);
                        self.fact(name, "parse", "s:error");
                    }
                    Ok(None) => {
                        let d = s_quote(&dir);
                        self.fact(name, "dir", &d);
                        self.fact(name, "parse", "s:notconcept");
                    }
                    Ok(Some(c)) => {
                        self.fact(name, "parse", "s:ok");
                        self.concept(name, &c);
                    }
                }
            }
            "FuzzResolvePath" => {
                if vals.len() != 2 || vals[0].kind != "string" || vals[1].kind != "string" {
                    return Err(format!("{name}: the arguments are two strings"));
                }
                let a = String::from_utf8_lossy(&vals[0].bytes).to_string();
                let b = String::from_utf8_lossy(&vals[1].bytes).to_string();
                let (p, inside) = crate::resolve_path(&a, &b);
                let (p, inside) = (s_quote(&p), bool_(inside));
                self.fact(name, "path", &p);
                self.fact(name, "in", &inside);
            }
            "FuzzChunkBody" => {
                if vals.len() != 3
                    || vals[0].kind != "string"
                    || vals[1].kind != "int"
                    || vals[2].kind != "int"
                {
                    return Err(format!(
                        "{name}: the arguments are a string and two integers"
                    ));
                }
                let body = String::from_utf8_lossy(&vals[0].bytes).to_string();
                // A bound that is not a count is none, and the measured bounds answer for it.
                let bound = |v: &CorpusValue| {
                    String::from_utf8_lossy(&v.bytes)
                        .parse::<usize>()
                        .unwrap_or(0)
                };
                let opt = crate::chunk::ChunkOptions {
                    min: bound(&vals[1]),
                    max: bound(&vals[2]),
                };
                let chunks = crate::chunk::chunk_body(&body, opt);
                self.fact(name, "chunks", &format!("i:{}", chunks.len()));
                for c in &chunks {
                    let h = s_quote(c.heading.as_bytes());
                    self.fact(name, &format!("chunk.{}.heading", c.ord), &h);
                    let t = s_quote(c.text.as_bytes());
                    self.fact(name, &format!("chunk.{}.text", c.ord), &t);
                }
            }
            _ => {}
        }
        Ok(())
    }
}

/// Go's `filepath.IsLocal` of a cleaned path on a Unix system: an empty path, an absolute one, `..`
/// and `../…` are not local.
fn is_local(clean: &str) -> bool {
    !(clean.is_empty() || clean.starts_with('/') || clean == ".." || clean.starts_with("../"))
}

/// One value of a Go fuzz corpus file: its type as the corpus names it, and its bytes.
struct CorpusValue {
    kind: &'static str,
    bytes: Vec<u8>,
}

impl CorpusValue {
    /// The value as the Go program shows an input: an integer as `i:`, text as `s:`.
    fn shown(&self) -> String {
        if self.kind == "int" {
            let n = String::from_utf8_lossy(&self.bytes)
                .parse::<i64>()
                .unwrap_or(0);
            format!("i:{n}")
        } else {
            s_quote(&self.bytes)
        }
    }
}

/// Reads a Go fuzz corpus file: its first line names the version, every next line is one value as the
/// corpus writes it — `string("…")`, `[]byte("…")` or `int(…)`.
fn corpus(file: &Path) -> Result<Vec<CorpusValue>, String> {
    let base = file
        .file_name()
        .unwrap_or_default()
        .to_string_lossy()
        .to_string();
    let data = std::fs::read_to_string(file).map_err(|e| format!("{base}: {e}"))?;
    let mut vals = Vec::new();
    for l in data.split('\n').skip(1) {
        let l = l.trim();
        if l.is_empty() {
            continue;
        }
        let (kind, rest) = l.split_once('(').ok_or_else(|| bad_line(&base))?;
        if !rest.ends_with(')') {
            return Err(bad_line(&base));
        }
        let text = &rest[..rest.len() - 1];
        let kind = match kind {
            "string" => "string",
            "[]byte" => "[]byte",
            "int" => "int",
            _ => return Err(bad_line(&base)),
        };
        let bytes = if kind == "int" {
            text.parse::<i64>()
                .map_err(|e| format!("{base}: {e}"))?
                .to_string()
                .into_bytes()
        } else {
            go_unquote(text).map_err(|e| format!("{base}: {e}"))?
        };
        vals.push(CorpusValue { kind, bytes });
    }
    Ok(vals)
}

fn bad_line(base: &str) -> String {
    format!("{base}: a corpus line that is not a string, a byte slice or an integer")
}

/// Go's `strconv.Unquote` of a double-quoted literal: the escapes, a byte as `\xNN`, a rune as `\uNNNN`
/// or `\UNNNNNNNN`, an octal as `\NNN`. A byte the corpus holds is kept, UTF-8 or not.
fn go_unquote(s: &str) -> Result<Vec<u8>, String> {
    let b = s.as_bytes();
    if b.len() < 2 || b[0] != b'"' || b[b.len() - 1] != b'"' {
        return Err("a literal that is not double-quoted".to_string());
    }
    let body = &b[1..b.len() - 1];
    let mut out = Vec::with_capacity(body.len());
    let mut i = 0;
    while i < body.len() {
        let c = body[i];
        if c == b'\n' || c == b'"' {
            return Err("a quote or a line feed in a literal".to_string());
        }
        if c != b'\\' {
            out.push(c);
            i += 1;
            continue;
        }
        i += 1;
        let Some(&e) = body.get(i) else {
            return Err("a lone backslash".to_string());
        };
        i += 1;
        let simple = match e {
            b'a' => Some(0x07),
            b'b' => Some(0x08),
            b'f' => Some(0x0c),
            b'n' => Some(0x0a),
            b'r' => Some(0x0d),
            b't' => Some(0x09),
            b'v' => Some(0x0b),
            b'\\' | b'"' | b'\'' => Some(e),
            _ => None,
        };
        if let Some(c) = simple {
            out.push(c);
            continue;
        }
        let digits = match e {
            b'x' => 2,
            b'u' => 4,
            b'U' => 8,
            b'0'..=b'7' => {
                i -= 1;
                3
            }
            _ => return Err("an unknown escape".to_string()),
        };
        let radix = if e.is_ascii_digit() { 8 } else { 16 };
        let Some(part) = body.get(i..i + digits) else {
            return Err("an escape cut short".to_string());
        };
        let part = std::str::from_utf8(part).map_err(|_| "an escape cut short".to_string())?;
        let not_a_number = |_| "an escape that is not a number".to_string();
        let v = u32::from_str_radix(part, radix).map_err(not_a_number)?;
        i += digits;
        if e == b'x' || e.is_ascii_digit() {
            out.push(u8::try_from(v).map_err(|_| "a byte out of range".to_string())?);
        } else {
            let ch = char::from_u32(v).ok_or_else(|| "a rune out of range".to_string())?;
            let mut buf = [0u8; 4];
            out.extend_from_slice(ch.encode_utf8(&mut buf).as_bytes());
        }
    }
    Ok(out)
}

/// One of a fact's three names: a tab, a line feed, a carriage return or a percent sign in it is `%XX`
/// in upper case, and no other byte changes (the Go program's `key`).
fn key(s: &str) -> String {
    if !s.contains(['%', '\t', '\n', '\r']) {
        return s.to_string();
    }
    let mut b = String::with_capacity(s.len());
    for c in s.bytes() {
        match c {
            b'%' => b.push_str("%25"),
            b'\t' => b.push_str("%09"),
            b'\n' => b.push_str("%0A"),
            b'\r' => b.push_str("%0D"),
            _ => b.push(c as char),
        }
    }
    b
}

/// A string between double quotes: the five escapes, any other byte under 0x20 as `\u00xx`, a byte that
/// is not UTF-8 as `\xNN`, and every other character as it is (the Go program's `quote`).
pub fn quote(s: &[u8]) -> String {
    let mut b = String::with_capacity(s.len() + 2);
    b.push('"');
    let mut i = 0;
    while i < s.len() {
        let c = s[i];
        let esc = match c {
            b'"' => "\\\"",
            b'\\' => "\\\\",
            b'\n' => "\\n",
            b'\r' => "\\r",
            b'\t' => "\\t",
            _ => "",
        };
        if !esc.is_empty() {
            b.push_str(esc);
            i += 1;
        } else if c < 0x20 {
            b.push_str(&format!("\\u{c:04x}"));
            i += 1;
        } else if c < 0x80 {
            b.push(c as char);
            i += 1;
        } else {
            let size = utf8_size(&s[i..]);
            if size == 1 {
                b.push_str(&format!("\\x{c:02x}"));
            } else {
                let text = String::from_utf8_lossy(&s[i..i + size]).to_string();
                b.push_str(&text);
            }
            i += size;
        }
    }
    b.push('"');
    b
}

/// The bytes of the character at the head of `s`, as Go's `DecodeRune` counts them; one when the bytes
/// are not a character.
fn utf8_size(s: &[u8]) -> usize {
    (2..=4)
        .find(|&n| s.len() >= n && std::str::from_utf8(&s[..n]).is_ok())
        .unwrap_or(1)
}

fn s_quote(s: impl AsRef<[u8]>) -> String {
    let mut r = "s:".to_string();
    r.push_str(&quote(s.as_ref()));
    r
}

fn bool_(b: bool) -> String {
    format!("b:{b}")
}

fn list(parts: &[String]) -> String {
    let mut r = "[".to_string();
    r.push_str(&parts.join(","));
    r.push(']');
    r
}

/// A `generated` or `verified` entry as a mapping: `by`, `has_at`, and `at` when it has one — the keys
/// in byte order.
fn event(e: &Event) -> String {
    let mut parts = Vec::new();
    if e.has_at {
        parts.push(format!("\"at\"={}", t_rfc3339(&e.at)));
    }
    parts.push(format!("\"by\"={}", s_quote(e.by.as_bytes())));
    parts.push(format!("\"has_at\"={}", bool_(e.has_at)));
    map_of(&parts)
}

/// A source as a mapping of `id`, `resource` and `title`, the keys in byte order.
fn map3(id: &str, resource: &str, title: &str) -> String {
    let parts = [
        format!("\"id\"={}", s_quote(id.as_bytes())),
        format!("\"resource\"={}", s_quote(resource.as_bytes())),
        format!("\"title\"={}", s_quote(title.as_bytes())),
    ];
    map_of(&parts)
}

fn map_of(parts: &[String]) -> String {
    let mut r = "{".to_string();
    r.push_str(&parts.join(","));
    r.push('}');
    r
}

/// A time as Go's `RFC3339Nano` writes it: a fraction without its zeros, `Z` or `±hh:mm`.
fn t_rfc3339(t: &Time) -> String {
    let mut r = format!(
        "{:04}-{:02}-{:02}T{:02}:{:02}:{:02}",
        t.year, t.month, t.day, t.hour, t.minute, t.second
    );
    if t.nano > 0 {
        r.push('.');
        r.push_str(format!("{:09}", t.nano).trim_end_matches('0'));
    }
    if t.offset_min == 0 {
        r.push('Z');
    } else {
        let sign = if t.offset_min < 0 { '-' } else { '+' };
        let off = t.offset_min.unsigned_abs();
        r.push_str(&format!("{sign}{:02}:{:02}", off / 60, off % 60));
    }
    r
}

/// A value of a parsed frontmatter as the Go program's `show` writes it: a type letter and a colon; a
/// sequence in square brackets and a mapping in braces, its keys in byte order.
pub fn show(v: &Value) -> String {
    match v {
        Value::Null => "null".to_string(),
        Value::Bool(b) => bool_(*b),
        Value::Int(n) => format!("i:{n}"),
        Value::Uint(n) => format!("u:{n}"),
        Value::Float(f) => format!("f:{}", yaml::go_float_string(*f)),
        Value::Str(s) => s_quote(s.as_bytes()),
        Value::Time(t) => format!("t:{}", t_rfc3339(t)),
        Value::Seq(items) => list(&items.iter().map(show).collect::<Vec<_>>()),
        Value::Map(pairs) => {
            let mut shown: Vec<(String, &Value)> =
                pairs.iter().map(|(k, v)| (show(k), v)).collect();
            shown.sort_by(|a, b| a.0.cmp(&b.0));
            let parts: Vec<String> = shown
                .iter()
                .map(|(k, v)| format!("{k}={}", show(v)))
                .collect();
            map_of(&parts)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    #[test]
    fn a_name_with_a_tab_and_a_percent() {
        assert_eq!(key("a\tb%c"), "a%09b%25c");
        assert_eq!(key("plain"), "plain");
    }

    #[test]
    fn a_corpus_line_and_its_bytes() {
        let file = Path::new("../../okf/testdata/fuzz/FuzzResolvePath/69f11b65b065570c");
        let v = corpus(file).unwrap();
        assert_eq!(v.len(), 2);
        let (first, second) = ("s:\"\\\\\"", "s:\"0\"");
        assert_eq!(v[0].shown(), first);
        assert_eq!(v[1].shown(), second);
    }

    #[test]
    fn an_absolute_directory_is_not_local() {
        assert!(is_local("concepts"));
        assert!(is_local("."));
        assert!(!is_local("/0"));
        assert!(!is_local("../x"));
        assert!(!is_local(""));
    }

    #[test]
    fn an_escape_is_a_byte_or_a_rune() {
        // Go's `\xff` is the one byte 0xFF in a Go string; `\101` is `A`.
        let want: &[u8] = b"a\xff\xc3\xa9\xf0\x9f\x98\x80A";
        let got = go_unquote("\"a\\xff\\u00e9\\U0001F600\\101\"").unwrap();
        assert_eq!(got, want);
        assert!(go_unquote("\"\\x1\"").is_err());
        assert!(go_unquote("\"\\xzz\"").is_err());
        assert!(go_unquote("`raw`").is_err());
    }
}
