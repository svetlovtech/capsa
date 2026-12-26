//! The chunker (`okf/chunk.go`): a concept body cut along its ATX headings into pieces small enough to
//! embed, and the `Outline` — the one definition of a section that the chunker and every editor of a body
//! share. A length is a count of bytes, as in Go. A body is UTF-8, so a cut never falls inside a rune:
//! what Go reads as a byte that is not one (`utf8.RuneStart`) cannot stand in a `str`.

use std::sync::OnceLock;

use regex::Regex;

use crate::{is_fence_line, normalise_line_ends};

/// Bounds a chunk's size, in bytes of markdown.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct ChunkOptions {
    pub min: usize,
    pub max: usize,
}

/// The bounds the retrieval benchmark ran with.
pub fn default_chunk_options() -> ChunkOptions {
    ChunkOptions {
        min: 700,
        max: 1400,
    }
}

/// A piece of a concept body, small enough to embed.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct Chunk {
    /// The position of the chunk in the body, from 0.
    pub ord: usize,
    /// The breadcrumb of the chunk's first section ("Parent > Child"); "" before the first heading.
    pub heading: String,
    /// The chunk's markdown. The heading lines of the sections it holds after the first are kept.
    pub text: String,
}

impl Chunk {
    /// What gets embedded: the breadcrumb gives the chunk the context of its place in the document.
    pub fn input(&self) -> String {
        if self.heading.is_empty() {
            return self.text.clone();
        }
        format!("{}\n{}", self.heading, self.text)
    }
}

/// Splits a markdown body into chunks of Min..Max bytes along its ATX headings (a `#` inside a code
/// fence is not one). Small sections are packed in document order until they reach Min; a long one is
/// cut at paragraph boundaries outside code fences, an oversized paragraph at line boundaries. A rune
/// is never cut: one wider than Max is a piece of its own, so a chunk may be wider than Max by less
/// than one rune. Every line end is read as a line feed before anything is cut, so no chunk carries a
/// carriage return.
pub fn chunk_body(body: &str, opt: ChunkOptions) -> Vec<Chunk> {
    let opt = if opt.min == 0 || opt.max <= opt.min {
        default_chunk_options()
    } else {
        opt
    };
    let sections = split_sections(&normalise_line_ends(body));
    let mut pieces: Vec<Section> = Vec::new();
    for s in &sections.secs {
        pieces.extend(split_long(s, opt.max));
    }
    let mut out: Vec<Chunk> = Vec::new();
    let mut text = String::new();
    let mut heading = String::new();
    for p in &pieces {
        if !text.is_empty() && chunk_is_full(&text, &p.text, opt) {
            out.push(Chunk {
                ord: out.len(),
                heading: heading.clone(),
                text: text.trim().to_string(),
            });
            text.clear();
        }
        if text.is_empty() {
            heading = p.breadcrumb.join(" > ");
            text = p.text.clone();
            continue;
        }
        text.push_str("\n\n");
        text.push_str(&joined_piece(p));
    }
    if !text.is_empty() {
        out.push(Chunk {
            ord: out.len(),
            heading,
            text: text.trim().to_string(),
        });
    }
    out
}

/// Says a chunk being packed takes no more pieces: it has reached Min, or the next piece would push
/// it past Max by more than half of Min — a cut fence tail is worth attaching, a paragraph is not.
fn chunk_is_full(text: &str, next: &str, opt: ChunkOptions) -> bool {
    if text.len() >= opt.min {
        return true;
    }
    text.len() + 2 + next.len() > opt.max + opt.min / 2
}

/// A piece as it is appended to a chunk: a continuation of a cut section follows directly, and a
/// section follows its heading line.
fn joined_piece(p: &Section) -> String {
    if p.continuation {
        return p.text.clone();
    }
    format!("{}\n{}", p.heading_line(), p.text)
}

/// One heading-delimited part of the body. `continuation` marks the pieces of a section cut because
/// it exceeded Max. `start` and `heading_len` are the offset and the length of its heading line with
/// its line break, 0 for the text before the first heading.
#[derive(Debug, Clone)]
struct Section {
    level: usize,
    title: String,
    breadcrumb: Vec<String>,
    text: String,
    continuation: bool,
    start: usize,
    heading_len: usize,
}

impl Section {
    /// The section with another text, as a continuation or not.
    fn with(&self, text: &str, continuation: bool) -> Section {
        Section {
            text: text.to_string(),
            continuation,
            ..self.clone()
        }
    }

    fn heading_line(&self) -> String {
        format!("{} {}", "#".repeat(self.level), self.title)
    }
}

fn atx_heading_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^(#{1,6})([ \t].*)$").expect("a literal pattern"))
}

fn closing_hashes_re() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"[ \t]+#+$").expect("a literal pattern"))
}

/// Reads a heading line the way the chunker does: its level (1 to 6) and its text, without the hashes
/// and without a closing sequence. A line that is not a heading answers `None`.
pub fn atx_heading(line: &str) -> Option<(usize, String)> {
    let caps = atx_heading_re().captures(line)?;
    // The closing sequence may be followed by spaces or a tab.
    let title = caps.get(2)?.as_str().trim_end_matches([' ', '\t']);
    let title = closing_hashes_re().replace_all(title, "");
    let level = caps.get(1)?.as_str().len();
    Some((level, title.trim().to_string()))
}

/// One line of a text as written; `br` is its line break's length, a carriage return included, 0 for a
/// last line without one.
struct LineSpan {
    start: usize,
    text: usize,
    br: usize,
}

fn line_spans(s: &str) -> Vec<LineSpan> {
    let b = s.as_bytes();
    let mut out = Vec::new();
    let mut off = 0;
    while off < b.len() {
        let Some(nl) = b[off..].iter().position(|&c| c == b'\n') else {
            out.push(LineSpan {
                start: off,
                text: b.len() - off,
                br: 0,
            });
            return out;
        };
        let text = if nl > 0 && b[off + nl - 1] == b'\r' {
            nl - 1
        } else {
            nl
        };
        out.push(LineSpan {
            start: off,
            text,
            br: nl + 1 - text,
        });
        off += nl + 1;
    }
    out
}

/// Cuts a markdown body, line feeds or CRLF whatever it holds, at its ATX headings; a code fence
/// keeps its `#` lines, and offsets are in bytes of the body given. The text before the first heading
/// is a section with no breadcrumb.
pub fn split_sections(body: &str) -> Outline {
    let mut s = Splitter {
        o: Outline {
            secs: Vec::new(),
            length: body.len(),
        },
        stack: Vec::new(),
        cur: -1,
        buf: Vec::new(),
        fence: false,
        marker: "",
    };
    for span in line_spans(body) {
        let line = &body[span.start..span.start + span.text];
        let trimmed = line.trim_start_matches(' ');
        if is_fence_line(trimmed) {
            s.fence_step(trimmed);
        } else if !s.fence {
            if let Some((level, title)) = atx_heading(line) {
                s.flush();
                // The stack is cut to the parent's depth, then this heading is pushed.
                let keep = (level - 1).min(s.stack.len());
                s.stack.truncate(keep);
                s.stack.push(title.clone());
                s.o.secs.push(Section {
                    level,
                    title,
                    breadcrumb: s.stack.clone(),
                    text: String::new(),
                    continuation: false,
                    start: span.start,
                    heading_len: span.text + span.br,
                });
                s.cur = s.o.secs.len() as isize - 1;
                continue;
            }
        }
        s.buf.push(line);
    }
    s.flush();
    s.o
}

/// The state of one pass of `split_sections`.
struct Splitter<'a> {
    o: Outline,
    stack: Vec<String>,
    /// The index of the section being filled, -1 before the first heading.
    cur: isize,
    buf: Vec<&'a str>,
    fence: bool,
    marker: &'a str,
}

impl<'a> Splitter<'a> {
    fn flush(&mut self) {
        if self.cur < 0 && self.buf.is_empty() {
            return;
        }
        let text = self.buf.join("\n").trim().to_string();
        if self.cur < 0 {
            self.o.secs.push(Section {
                level: 0,
                title: String::new(),
                breadcrumb: Vec::new(),
                text,
                continuation: false,
                start: 0,
                heading_len: 0,
            });
        } else {
            self.o.secs[self.cur as usize].text = text;
        }
        self.cur = -1;
        self.buf.clear();
    }

    /// The fence's own marker closes it; a `#` line inside a fence is code, not a heading.
    fn fence_step(&mut self, trimmed: &'a str) {
        if !self.fence {
            self.fence = true;
            self.marker = &trimmed[..3];
        } else if trimmed.starts_with(self.marker) {
            self.fence = false;
        }
    }
}

/// A body cut at its headings by `split_sections`. The text before the first heading is a section of
/// level 0.
#[derive(Debug, Clone)]
pub struct Outline {
    secs: Vec<Section>,
    length: usize,
}

/// One section of an `Outline` as a caller reads it.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct SectionView {
    /// 1 to 6, and 0 for the text before the first heading.
    pub level: usize,
    /// The heading's text, without hashes.
    pub title: String,
    /// The chain of headings from the document's top down to this one.
    pub breadcrumb: Vec<String>,
    /// The byte offset of the heading line in the body, 0 for the text before the first heading.
    pub start: usize,
    /// The length of the heading line with its line break; 0 for the text before the first heading.
    pub heading_len: usize,
}

impl Outline {
    /// The number of sections, the text before the first heading included.
    pub fn len(&self) -> usize {
        self.secs.len()
    }

    pub fn is_empty(&self) -> bool {
        self.secs.is_empty()
    }

    /// Section `i`.
    pub fn at(&self, i: usize) -> SectionView {
        let s = &self.secs[i];
        SectionView {
            level: s.level,
            title: s.title.clone(),
            breadcrumb: s.breadcrumb.clone(),
            start: s.start,
            heading_len: s.heading_len,
        }
    }

    /// Where the section's own text ends: at the next heading of any level, or at the end of the body.
    pub fn end(&self, i: usize) -> usize {
        match self.secs.get(i + 1) {
            Some(next) => next.start,
            None => self.length,
        }
    }

    /// Where the section ends with everything under it: at the next heading of the same or a higher
    /// level, or at the end of the body.
    pub fn subtree_end(&self, i: usize) -> usize {
        let own = self.secs[i].level;
        for s in &self.secs[i + 1..] {
            if s.level > 0 && s.level <= own {
                return s.start;
            }
        }
        self.length
    }

    /// The headings of the body top to bottom, as a caller names them: "Parent > Child".
    pub fn breadcrumbs(&self) -> Vec<String> {
        self.secs
            .iter()
            .filter(|s| s.level > 0)
            .map(|s| s.breadcrumb.join(" > "))
            .collect()
    }

    /// The section a name addresses: a heading text, or a breadcrumb ("Parent > Child", or any end of
    /// it) when the same text appears more than once. Case and surrounding space do not count. A name
    /// that addresses several sections answers the first: an editor that must not guess asks `find_all`.
    pub fn find(&self, name: &str) -> Option<usize> {
        self.find_all(name).first().copied()
    }

    /// Every section a name addresses, in document order. A bare heading text addresses every section
    /// of that text; a breadcrumb addresses the sections whose breadcrumb ends with it. More than one
    /// is an ambiguous name: an editor refuses it and asks for "Parent > Child". None is an empty list.
    pub fn find_all(&self, name: &str) -> Vec<usize> {
        let want = name.trim();
        if want.is_empty() {
            return Vec::new();
        }
        for pass in 0..2 {
            let mut out = Vec::new();
            for (i, s) in self.secs.iter().enumerate() {
                if s.level == 0 {
                    continue;
                }
                let by_title = pass == 1 && equal_fold(&s.title, want);
                let by_breadcrumb = pass == 0 && breadcrumb_has_suffix(&s.breadcrumb, want);
                if by_title || by_breadcrumb {
                    out.push(i);
                }
            }
            if !out.is_empty() {
                return out;
            }
        }
        Vec::new()
    }

    /// The level a new section takes in a document: that of its top-level headings, except that one
    /// lone top-level heading is the title and a section goes under it. A body without headings takes a
    /// level-1 heading.
    pub fn document_level(&self) -> usize {
        let (mut lowest, mut count, mut first) = (0usize, 0usize, 0isize);
        for (i, s) in self.secs.iter().enumerate() {
            if s.level == 0 {
                continue;
            }
            if lowest == 0 || s.level < lowest {
                lowest = s.level;
                count = 1;
                first = i as isize;
            } else if s.level == lowest {
                count += 1;
            }
        }
        if lowest == 0 {
            return 1;
        }
        if count == 1 && first <= 1 {
            return (lowest + 1).min(6);
        }
        lowest
    }
}

/// Go's `strings.EqualFold`: two texts equal under Unicode simple case folding. The regex engine folds
/// a case-insensitive pattern by the same rule, so `a` folds to `b` when the one, escaped, matches the
/// other whole.
fn equal_fold(a: &str, b: &str) -> bool {
    if a.is_ascii() && b.is_ascii() {
        return a.eq_ignore_ascii_case(b);
    }
    let re = Regex::new(&format!("(?i)\\A{}\\z", regex::escape(a))).expect("a literal pattern");
    re.is_match(b)
}

/// Whether `want` is the breadcrumb's chain of headings, or an end of it.
fn breadcrumb_has_suffix(bc: &[String], want: &str) -> bool {
    (0..bc.len()).any(|start| equal_fold(&bc[start..].join(" > "), want))
}

/// Cuts a section that exceeds `max_size` at paragraph boundaries outside code fences; an oversized
/// paragraph at line boundaries.
fn split_long(s: &Section, max_size: usize) -> Vec<Section> {
    if s.text.len() <= max_size {
        return vec![s.clone()];
    }
    let mut out: Vec<Section> = Vec::new();
    let mut text = String::new();
    for para in paragraphs(&s.text) {
        for part in cut_paragraph(&para, max_size) {
            if !text.is_empty() && text.len() + 2 + part.len() > max_size {
                out.push(s.with(&text, true));
                text.clear();
            }
            if !text.is_empty() {
                text.push_str("\n\n");
            }
            text.push_str(&part);
        }
    }
    if !text.is_empty() {
        out.push(s.with(&text, true));
    }
    if let Some(first) = out.first_mut() {
        first.continuation = false;
    }
    out
}

/// Splits text at blank lines outside code fences; a fenced block stays with the paragraph it follows.
fn paragraphs(text: &str) -> Vec<String> {
    let mut out: Vec<String> = Vec::new();
    let mut cur: Vec<&str> = Vec::new();
    let mut fence = false;
    let mut marker = "";
    for line in text.split('\n') {
        let trimmed = line.trim_start_matches(' ');
        if trimmed.starts_with("```") || trimmed.starts_with("~~~") {
            if !fence {
                fence = true;
                marker = &trimmed[..3];
            } else if trimmed.starts_with(marker) {
                fence = false;
            }
        } else if !fence && line.trim().is_empty() {
            let p = cur.join("\n").trim().to_string();
            if !p.is_empty() {
                out.push(p);
            }
            cur.clear();
            continue;
        }
        cur.push(line);
    }
    let p = cur.join("\n").trim().to_string();
    if !p.is_empty() {
        out.push(p);
    }
    out
}

/// Cuts a paragraph longer than `max_size` at line boundaries, and a single line at its last space
/// before a rune boundary.
fn cut_paragraph(p: &str, max_size: usize) -> Vec<String> {
    if p.len() <= max_size {
        return vec![p.to_string()];
    }
    let mut parts: Vec<String> = Vec::new();
    for line in p.split('\n') {
        let mut rest = line;
        while rest.len() > max_size {
            let cut = last_space_before(rest, max_size);
            parts.push(rest[..cut].trim().to_string());
            rest = rest[cut..].trim();
        }
        if !rest.is_empty() {
            parts.push(rest.to_string());
        }
    }
    parts
}

/// Where a line longer than `max_size` is cut: before its last space under `max_size`, else at
/// `max_size` stepped back to the start of the rune that holds it. When the step reaches the line's
/// first byte, the bound leaves no start to cut at: the first rune is a piece of its own, cut at its
/// width, so a cut always consumes something and never splits a rune.
fn last_space_before(s: &str, max_size: usize) -> usize {
    let mut cut = s.as_bytes()[..max_size]
        .iter()
        .rposition(|&c| c == b' ')
        .unwrap_or(0) as isize;
    if cut <= 0 {
        let mut at = max_size;
        while at > 0 && !s.is_char_boundary(at) {
            at -= 1;
        }
        if at == 0 {
            at = s.chars().next().map_or(0, char::len_utf8);
        }
        cut = at as isize;
    }
    cut as usize
}

#[cfg(test)]
mod tests {
    use super::*;

    /// `headingTitle` of `okf/fixtures_test.go`.
    const HEADING_TITLE: &str = "Title";

    fn chunk(ord: usize, heading: &str, text: &str) -> Chunk {
        Chunk {
            ord,
            heading: heading.to_string(),
            text: text.to_string(),
        }
    }

    fn squash(s: &str) -> String {
        s.split_whitespace().collect::<Vec<_>>().join(" ")
    }

    fn texts_of(chunks: &[Chunk]) -> Vec<String> {
        chunks.iter().map(|c| c.text.clone()).collect()
    }

    #[test]
    fn chunk_body_packs_small_sections() {
        let small = format!(
            "# Service\n\nShort intro.\n\n## Deploy\n\n{}\n\n## Rollback\n\n{}\n",
            "a".repeat(600),
            "b".repeat(600)
        );
        let chunks = chunk_body(&small, default_chunk_options());
        assert_eq!(
            1,
            chunks.len(),
            "sections under Min are packed in document order while the chunk fits Max"
        );
        assert_eq!("Service", chunks[0].heading);
        assert!(chunks[0].text.contains("Short intro."));
        assert!(
            chunks[0].text.contains("## Deploy"),
            "a packed section keeps its heading line"
        );
        assert!(chunks[0].text.contains("## Rollback"));

        let large = format!(
            "# Service\n\n{}\n\n## Rollback\n\n{}\n",
            "a".repeat(1000),
            "b".repeat(1000)
        );
        let chunks = chunk_body(&large, default_chunk_options());
        assert_eq!(2, chunks.len());
        assert_eq!("Service", chunks[0].heading);
        assert_eq!("Service > Rollback", chunks[1].heading);
        assert_eq!(format!("Service\n{}", chunks[0].text), chunks[0].input());
    }

    #[test]
    fn chunk_body_splits_long_sections() {
        let para = format!("{}\n", "word ".repeat(120)); // ~600 bytes
        let six = para.repeat(6);
        let body = format!("# Run\n\n## Steps\n\n{}", six.clone());
        let want = six;
        let chunks = chunk_body(&body, default_chunk_options());
        assert!(chunks.len() > 2);
        for c in &chunks {
            assert!(
                c.text.len() <= 1400,
                "no chunk exceeds Max: {}",
                c.text.len()
            );
            assert_eq!(
                "Run > Steps", c.heading,
                "every piece keeps the breadcrumb of its section"
            );
        }
        assert_eq!(
            squash(&want),
            squash(&texts_of(&chunks).join("\n\n")),
            "no text is lost between pieces"
        );
    }

    #[test]
    fn chunk_body_fences_and_oversized_lines() {
        let body = format!(
            "# Title\n\n```bash\n# not a heading\n{}\n```\n\n{}\n",
            "x".repeat(2000),
            "ы".repeat(1500)
        );
        let chunks = chunk_body(&body, default_chunk_options());
        assert!(chunks.len() > 1);
        // Go checks each text is valid UTF-8: a `String` is, and a cut inside a rune would not slice.
        for c in &chunks {
            assert_eq!(
                HEADING_TITLE, c.heading,
                "a # inside a fence is not a heading"
            );
            assert!(
                c.text.len() <= 1400 + 350,
                "a tiny cut tail may be attached to its neighbour"
            );
        }
        assert!(
            chunk_body("", default_chunk_options()).is_empty(),
            "an empty body has no chunks"
        );
    }

    /// A `#` without a space after it is not a heading (CommonMark): the text stays text, and the body
    /// is one section.
    #[test]
    fn chunk_body_heading_without_space() {
        let chunks = chunk_body("#Title\n\nSome text.\n", default_chunk_options());
        assert_eq!(1, chunks.len());
        assert!(chunks[0].heading.is_empty());
        assert_eq!("#Title\n\nSome text.", chunks[0].text);
        assert_eq!(
            chunks[0].text,
            chunks[0].input(),
            "no breadcrumb: the input is the text"
        );
    }

    #[test]
    fn chunk_body_crlf() {
        let chunks = chunk_body(
            "# H\r\n\r\nFirst.\r\n\r\n## Sub\r\n\r\nSecond.\r\n",
            default_chunk_options(),
        );
        assert_eq!(1, chunks.len(), "packed while under Min");
        assert_eq!("H", chunks[0].heading);
        assert_eq!(
            "First.\n\n## Sub\nSecond.", chunks[0].text,
            "line endings are normalised, no carriage return is left"
        );
    }

    /// Every line end is read as a line feed before anything is cut: a CRLF, a return doubled or
    /// tripled before its line feed — one pair at a time left the first of three on its line — and a
    /// lone carriage return, the break of a body written on an old Mac or by a tool that writes bare
    /// returns. No chunk carries a carriage return, and a body gives the chunks its own shape gives
    /// with a line feed in place of every line end.
    #[test]
    fn chunk_body_lone_carriage_return() {
        let tests: [(&str, &str, Vec<Chunk>); 7] = [
            (
                "a return tripled before its line feed",
                "0\r\r\r\n0",
                vec![chunk(0, "", "0\n\n\n0")],
            ),
            (
                "the line breaks of an old Mac",
                "# H\r\rFirst.\r\r## Sub\r\rSecond.\r",
                vec![chunk(0, "H", "First.\n\n## Sub\nSecond.")],
            ),
            (
                "a return doubled before its line feed",
                "# H\r\r\n\r\r\nFirst.\r\r\n",
                vec![chunk(0, "H", "First.")],
            ),
            (
                "returns before the first heading",
                "\r\r# H\r\rFirst.\r",
                vec![chunk(0, "H", "First.")],
            ),
            (
                "line feeds and returns together",
                "First.\r\n\r# H\r\nSecond.\r\n",
                vec![chunk(0, "", "First.\n\n# H\nSecond.")],
            ),
            (
                "a return before the spaces at the end of a heading's line",
                "First.\n\n# H\r \n\nSecond.\n",
                vec![chunk(0, "", "First.\n\n# H\nSecond.")],
            ),
            (
                "a return before the closing hashes of a heading",
                "First.\n\n# H\r #\n\nSecond.\n",
                vec![chunk(0, "", "First.\n\n# H\n#\n\nSecond.")],
            ),
        ];
        for (name, body, want) in tests {
            let chunks = chunk_body(body, default_chunk_options());
            assert_eq!(want, chunks, "{name}");
            for (i, c) in chunks.iter().enumerate() {
                assert!(!c.heading.contains('\r'), "chunk {i}'s heading");
                assert!(!c.text.contains('\r'), "chunk {i}'s text");
            }
            let feeds = body.replace("\r\n", "\n").replace('\r', "\n");
            assert_eq!(
                chunks,
                chunk_body(&feeds, default_chunk_options()),
                "{name}: every line end reads as a line feed"
            );
        }
    }

    #[test]
    fn chunk_body_tilde_fence() {
        let body = "# T\n\n~~~\n# not a heading\n~~~\n\n## Real\n\ntext\n";
        let chunks = chunk_body(body, default_chunk_options());
        assert_eq!(1, chunks.len());
        assert_eq!("T", chunks[0].heading, "the tilde fence keeps its `#` line");
        assert!(
            chunks[0].text.contains("## Real"),
            "and the section after it is packed with the first"
        );

        // An indented fence opens and closes on the same marker.
        let indented = "# T\n\n   ```\n## inside\n```\n\n## Outside\n\ntext\n";
        let chunks = chunk_body(indented, default_chunk_options());
        assert_eq!(1, chunks.len());
        assert_eq!("T", chunks[0].heading);
    }

    /// A paragraph longer than Max is cut at its last space before the limit, or at the limit itself
    /// on a rune boundary.
    #[test]
    fn chunk_body_oversized_paragraph() {
        let words = "word ".repeat(700); // one line of about 3500 bytes
        let chunks = chunk_body(&format!("# T\n\n{words}\n"), default_chunk_options());
        assert!(chunks.len() > 2);
        for c in &chunks {
            assert!(c.text.len() <= 1400);
            assert_eq!(
                "T", c.heading,
                "every piece keeps the breadcrumb of its section"
            );
        }
        assert_eq!(
            squash(&words),
            squash(&texts_of(&chunks).join(" ")),
            "no word is lost between pieces"
        );

        let runes = "ы".repeat(1000); // 2000 bytes, no space at all
        let chunks = chunk_body(&format!("# T\n\n{runes}\n"), default_chunk_options());
        assert_eq!(2, chunks.len());
        assert!(chunks.iter().all(|c| c.text.len() <= 1400));
        assert_eq!(
            runes,
            chunks[0].text.clone() + &chunks[1].text,
            "and nowhere else"
        );

        // Three-byte runes: 1400 bytes fall inside one, and the cut steps back to its start.
        let wide = "日".repeat(1000); // 3000 bytes
        let chunks = chunk_body(&format!("# T\n\n{wide}\n"), default_chunk_options());
        assert_eq!(3, chunks.len());
        assert_eq!(
            wide,
            chunks[0].text.clone() + &chunks[1].text + &chunks[2].text
        );
        assert_eq!(
            466,
            chunks[0].text.chars().count(),
            "1398 bytes: the last whole rune before the limit"
        );
    }

    /// A first rune wider than Max is a piece of its own, never cut: the call returns, every chunk
    /// ends with a whole rune, and only a single rune stands wider than Max. A line with a space still
    /// cuts at the space. Go's row of an invalid byte (`"\x80\x80\x80"`, a chunk of one byte and one of
    /// two) is not here: a Rust `str` is UTF-8, and the chunker reads a body as one — the difference is
    /// by design and is named in the report.
    #[test]
    fn chunk_body_rune_wider_than_max() {
        let tests: [(&str, &str, usize, usize, Vec<&str>); 4] = [
            ("a three-byte rune under Max 2", "あ", 1, 2, vec!["あ"]),
            (
                "a four-byte rune under Max 3",
                "\u{1F600}",
                1,
                3,
                vec!["\u{1F600}"],
            ),
            ("a wide rune, then ASCII", "あx", 1, 2, vec!["あ", "x"]),
            (
                "a line with a space cuts at the space",
                "ab cd",
                1,
                4,
                vec!["ab", "cd"],
            ),
        ];
        for (name, body, min, max, want) in tests {
            let chunks = chunk_body(body, ChunkOptions { min, max });
            for (i, c) in chunks.iter().enumerate() {
                assert_eq!(i, c.ord, "{name}");
                if c.text.len() > max {
                    assert_eq!(
                        1,
                        c.text.chars().count(),
                        "chunk {i} is wider than Max by more than one rune"
                    );
                }
            }
            assert_eq!(
                want,
                texts_of(&chunks),
                "{name}: the line is cut one whole rune at a time"
            );
        }
    }

    /// Options that make no sense fall back to the measured ones.
    #[test]
    fn chunk_options() {
        let body = format!("# H\n\n{}", "a b c\n\n".repeat(400));
        let want = chunk_body(&body, default_chunk_options());
        let cases: [(&str, ChunkOptions); 2] = [
            ("none", ChunkOptions { min: 0, max: 0 }),
            (
                "max below min",
                ChunkOptions {
                    min: 1400,
                    max: 700,
                },
            ),
        ];
        for (name, opt) in cases {
            assert_eq!(want, chunk_body(&body, opt), "{name}");
        }
        assert_eq!(
            ChunkOptions {
                min: 700,
                max: 1400
            },
            default_chunk_options()
        );
    }

    /// The Outline is the chunker's cut of a body with byte offsets, the one definition of a section
    /// that an editor shares with `chunk_body`: on a body as written, CRLF included, every offset lands
    /// where it says.
    #[test]
    fn split_sections_offsets() {
        let bodies: [(&str, &str); 2] = [
            (
                "LF",
                "# Title\n\nintro\n\n## Steps\n\ndo it\n\n### Step 1\n\nfirst\n\n## Notes\n\nkeep\n",
            ),
            (
                "CRLF",
                "# Title\r\n\r\nintro\r\n\r\n## Steps\r\n\r\ndo it\r\n\r\n### Step 1\r\n\r\nfirst\r\n\r\n## Notes\r\n\r\nkeep\r\n",
            ),
        ];
        for (name, body) in bodies {
            let o = split_sections(body);
            assert_eq!(
                4,
                o.len(),
                "{name}: four headings, and no text before the first"
            );
            let mut titles = Vec::new();
            for i in 0..o.len() {
                let s = o.at(i);
                assert_eq!(
                    format!("#{} {}", "#".repeat(s.level - 1), s.title),
                    body[s.start..s.start + s.heading_len].trim_end_matches(['\r', '\n']),
                    "{name}: the heading line, as written"
                );
                titles.push(s.title);
            }
            assert_eq!(
                vec![HEADING_TITLE, "Steps", "Step 1", "Notes"],
                titles,
                "{name}: in document order"
            );
        }
    }

    /// An Outline names its sections the way a writer does, and tells where a section's own text ends
    /// and where the subtree under it ends.
    #[test]
    fn outline_finds_and_ends() {
        let body = "# Guide\n\nintro\n\n## Setup\n\na\n\n## Steps\n\nb\n\n### Step 1\n\nfirst\n\n### Step 2\n\nsecond\n\n## Notes\n\nkeep\n";
        let o = split_sections(body);
        assert_eq!(
            vec![
                "Guide",
                "Guide > Setup",
                "Guide > Steps",
                "Guide > Steps > Step 1",
                "Guide > Steps > Step 2",
                "Guide > Notes"
            ],
            o.breadcrumbs()
        );

        let finds: [(&str, usize); 7] = [
            ("Guide", 0),
            ("guide", 0),
            ("Setup", 1),
            ("steps", 2),
            ("Steps > Step 1", 3),
            ("Guide > Steps > Step 1", 3),
            ("Step 1", 3),
        ];
        for (name, want) in finds {
            assert_eq!(Some(want), o.find(name), "{name}");
        }
        for name in ["", "Nothing", "Steps > Notes"] {
            assert_eq!(None, o.find(name), "{name}");
        }
        let at = |name: &str| o.find(name).unwrap_or_else(|| panic!("{name}"));
        // A replace touches the section's own text, up to its first subsection or the next heading; a
        // delete takes the subsections with it.
        let (end, sub) = (o.end(at("Steps")), o.subtree_end(at("Steps")));
        assert_eq!("### Step 1", &body[end..end + 10]);
        assert_eq!("## Notes", &body[sub..sub + 8]);
        assert_eq!(
            body.len(),
            o.subtree_end(at("Notes")),
            "the last section runs to the end"
        );
        assert!(
            body[..o.end(at("Guide"))].ends_with("intro\n\n"),
            "the title's own text ends at the next heading"
        );
        let steps_end = o.end(at("Steps"));
        assert_eq!(
            "b",
            body[steps_end - 3..steps_end].trim(),
            "Steps' own text is the line before its subsection"
        );

        // A heading in a code fence is text, and a name that is only in a fence is not found.
        let fenced = split_sections("# A\n\n```\n## not a heading\n```\n\n## B\n");
        assert_eq!(vec!["A", "A > B"], fenced.breadcrumbs());
        assert_eq!(None, fenced.find("not a heading"));
    }

    /// `find_all` lists every section a name addresses, so that an editor refuses an ambiguous name
    /// instead of taking the first match; `find` answers the first of them.
    #[test]
    fn outline_find_all() {
        let o = split_sections(
            "# Guide\n\n## Setup\n\n### Notes\n\na\n\n## Steps\n\n### Notes\n\nb\n\n## Notes\n\nc\n",
        );
        assert_eq!(
            o.find_all("Notes").as_slice(),
            [2, 4, 5],
            "the bare text addresses three sections, at two levels"
        );
        assert_eq!(
            o.find_all("  notes ").as_slice(),
            [2, 4, 5],
            "case and space do not count"
        );
        assert_eq!(o.find_all("Setup > Notes").as_slice(), [2]);
        assert_eq!(
            o.find_all("Guide > Setup > Notes").as_slice(),
            [2],
            "any end of a breadcrumb"
        );
        assert_eq!(o.find_all("Steps > Notes").as_slice(), [4]);
        assert!(o.find_all("Nothing").is_empty());
        assert!(o.find_all("").is_empty());
        assert_eq!(
            Some(2),
            o.find("Notes"),
            "Find is the first, in document order"
        );
    }

    /// The chunks of the smoke bundle's three concepts as the chunker cut them when they were pinned:
    /// none of the three carries a carriage return, so a change in how a line end is read must leave
    /// their chunks the same bytes. A digest is over every chunk's heading, a line feed and its text,
    /// in order — Go's digests, as `okf/chunk_test.go` keeps them.
    #[test]
    fn chunk_body_smoke_bundle_unchanged() {
        let pins: [(&str, usize, &str); 3] = [
            (
                "deploys.md",
                1,
                "d88d58c1e1f7bf787c9a9dfd63b9e46e4efbc29f9eb440168faf73913b2826fc",
            ),
            (
                "harbor-lighthouse.md",
                1,
                "e48635057ff8cca759d6d54689f4865767e8817cb36c9ec6bda01e178af62f00",
            ),
            (
                "telemetry-pipeline.md",
                1,
                "79f735e90d47df1c67eac0693e78ea2b38bd9ac3eb0f6717e0980dd9f3f88214",
            ),
        ];
        for (name, count, digest) in pins {
            let raw =
                std::fs::read(format!("../../testdata/smoke/concepts/{name}")).expect("the file");
            let concept = crate::parse_concept(name.trim_end_matches(".md"), "", &raw)
                .expect("a frontmatter that parses")
                .expect("a concept");
            let chunks = chunk_body(&concept.body, default_chunk_options());
            assert_eq!(count, chunks.len(), "{name}");
            assert_eq!(digest, chunk_digest(&chunks), "{name}");
        }
    }

    /// Sums what the chunker answers: each chunk's heading, a line feed and its text, one after
    /// another.
    fn chunk_digest(chunks: &[Chunk]) -> String {
        let mut sum = Vec::new();
        for c in chunks {
            sum.extend_from_slice(c.heading.as_bytes());
            sum.push(b'\n');
            sum.extend_from_slice(c.text.as_bytes());
        }
        sha256(&sum).iter().map(|b| format!("{b:02x}")).collect()
    }

    /// SHA-256 (FIPS 180-4) by hand: the pins are digests, and a crate of hashing would be a third
    /// dependency of an experiment that asks for the fewest.
    fn sha256(data: &[u8]) -> [u8; 32] {
        const K: [u32; 64] = [
            0x428a2f98, 0x71374491, 0xb5c0fbcf, 0xe9b5dba5, 0x3956c25b, 0x59f111f1, 0x923f82a4,
            0xab1c5ed5, 0xd807aa98, 0x12835b01, 0x243185be, 0x550c7dc3, 0x72be5d74, 0x80deb1fe,
            0x9bdc06a7, 0xc19bf174, 0xe49b69c1, 0xefbe4786, 0x0fc19dc6, 0x240ca1cc, 0x2de92c6f,
            0x4a7484aa, 0x5cb0a9dc, 0x76f988da, 0x983e5152, 0xa831c66d, 0xb00327c8, 0xbf597fc7,
            0xc6e00bf3, 0xd5a79147, 0x06ca6351, 0x14292967, 0x27b70a85, 0x2e1b2138, 0x4d2c6dfc,
            0x53380d13, 0x650a7354, 0x766a0abb, 0x81c2c92e, 0x92722c85, 0xa2bfe8a1, 0xa81a664b,
            0xc24b8b70, 0xc76c51a3, 0xd192e819, 0xd6990624, 0xf40e3585, 0x106aa070, 0x19a4c116,
            0x1e376c08, 0x2748774c, 0x34b0bcb5, 0x391c0cb3, 0x4ed8aa4a, 0x5b9cca4f, 0x682e6ff3,
            0x748f82ee, 0x78a5636f, 0x84c87814, 0x8cc70208, 0x90befffa, 0xa4506ceb, 0xbef9a3f7,
            0xc67178f2,
        ];
        let mut h: [u32; 8] = [
            0x6a09e667, 0xbb67ae85, 0x3c6ef372, 0xa54ff53a, 0x510e527f, 0x9b05688c, 0x1f83d9ab,
            0x5be0cd19,
        ];
        let mut msg = data.to_vec();
        let bits = (data.len() as u64) * 8;
        msg.push(0x80);
        while msg.len() % 64 != 56 {
            msg.push(0);
        }
        msg.extend_from_slice(&bits.to_be_bytes());
        for block in msg.chunks(64) {
            let mut w = [0u32; 64];
            for (i, word) in w.iter_mut().take(16).enumerate() {
                *word = u32::from_be_bytes([
                    block[4 * i],
                    block[4 * i + 1],
                    block[4 * i + 2],
                    block[4 * i + 3],
                ]);
            }
            for i in 16..64 {
                let (a, b) = (w[i - 15], w[i - 2]);
                let s0 = a.rotate_right(7) ^ a.rotate_right(18) ^ (a >> 3);
                let s1 = b.rotate_right(17) ^ b.rotate_right(19) ^ (b >> 10);
                w[i] = w[i - 16]
                    .wrapping_add(s0)
                    .wrapping_add(w[i - 7])
                    .wrapping_add(s1);
            }
            let mut v = h;
            for i in 0..64 {
                // The two functions of every round: Ch over e, f, g and Maj over a, b, c.
                let (a, b, c) = (v[0], v[1], v[2]);
                let (e, f, g) = (v[4], v[5], v[6]);
                let ch = (e & f) ^ (!e & g);
                let s1 = e.rotate_right(6) ^ e.rotate_right(11) ^ e.rotate_right(25);
                let t1 = v[7]
                    .wrapping_add(s1)
                    .wrapping_add(ch)
                    .wrapping_add(K[i])
                    .wrapping_add(w[i]);
                let s0 = a.rotate_right(2) ^ a.rotate_right(13) ^ a.rotate_right(22);
                let maj = (a & b) ^ (a & c) ^ (b & c);
                let t2 = s0.wrapping_add(maj);
                v = [
                    t1.wrapping_add(t2),
                    v[0],
                    v[1],
                    v[2],
                    v[3].wrapping_add(t1),
                    v[4],
                    v[5],
                    v[6],
                ];
            }
            for (a, b) in h.iter_mut().zip(v) {
                *a = a.wrapping_add(b);
            }
        }
        let mut out = [0u8; 32];
        for (i, word) in h.iter().enumerate() {
            out[4 * i..4 * i + 4].copy_from_slice(&word.to_be_bytes());
        }
        out
    }

    /// The bound of a search's query (`okf/chunk_bound_test.go`: `service.MaxQueryRunes`, which this
    /// package cannot import — the two change together), in characters.
    const QUERY_RUNES: usize = 8192;

    /// The bodies the chunker's tests chunk, built as its tests build them.
    fn chunk_test_bodies() -> Vec<(&'static str, String)> {
        let para = format!("{}\n", "word ".repeat(120));
        vec![
            (
                "packed small",
                format!(
                    "# Service\n\nShort intro.\n\n## Deploy\n\n{}\n\n## Rollback\n\n{}\n",
                    "a".repeat(600),
                    "b".repeat(600)
                ),
            ),
            (
                "packed large",
                format!(
                    "# Service\n\n{}\n\n## Rollback\n\n{}\n",
                    "a".repeat(1000),
                    "b".repeat(1000)
                ),
            ),
            (
                "long sections",
                format!("# Run\n\n## Steps\n\n{}", para.repeat(6)),
            ),
            (
                "fences",
                format!(
                    "# Title\n\n```bash\n# not a heading\n{}\n```\n\n{}\n",
                    "x".repeat(2000),
                    "ы".repeat(1500)
                ),
            ),
            (
                "tilde fence",
                "# T\n\n~~~\n# not a heading\n~~~\n\n## Real\n\ntext\n".to_string(),
            ),
            (
                "indented fence",
                "# T\n\n   ```\n## inside\n```\n\n## Outside\n\ntext\n".to_string(),
            ),
            (
                "oversized line",
                format!("# T\n\n{}\n", "word ".repeat(700)),
            ),
            ("no space in it", format!("# T\n\n{}\n", "ы".repeat(1000))),
            (
                "three-byte runes",
                format!("# T\n\n{}\n", "日".repeat(1000)),
            ),
            (
                "many paragraphs",
                format!("# H\n\n{}", "a b c\n\n".repeat(400)),
            ),
            (
                "CRLF",
                "# H\r\n\r\nFirst.\r\n\r\n## Sub\r\n\r\nSecond.\r\n".to_string(),
            ),
            ("no heading", "#Title\n\nSome text.\n".to_string()),
            (
                "many sections",
                format!(
                    "# S\n\n{}\n\n## T\n\n{}\n\n",
                    "c".repeat(300),
                    "d".repeat(100)
                )
                .repeat(30),
            ),
        ]
    }

    /// The longest chunk of the bodies the chunker's tests chunk is under the bound of a search's
    /// query, counted as the search counts it: characters, of the text a chunk stores and of what is
    /// embedded, its breadcrumb first.
    #[test]
    fn chunk_longest_chunk_under_a_query_bound() {
        let mut longest = 0;
        for (label, body) in chunk_test_bodies() {
            for c in chunk_body(&body, default_chunk_options()) {
                let n = c.input().chars().count();
                assert!(
                    n <= QUERY_RUNES,
                    "{label}: a chunk is asked about again by its text"
                );
                longest = longest.max(n);
            }
        }

        // A heading line is kept whole and never cut: a chunk over the bound has a heading of its own
        // length to blame, and no other way to grow.
        let long = format!("# A\n\nabc\n\n## {}\n\nx\n", "t".repeat(QUERY_RUNES));
        let chunks = chunk_body(&long, default_chunk_options());
        assert_eq!(1, chunks.len());
        assert!(chunks[0].text.chars().count() > QUERY_RUNES);
    }
}
