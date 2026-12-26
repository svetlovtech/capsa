//! The YAML of a frontmatter: the node tree go-yaml gives (`Kind`, `Tag`, `Value`, `Line`, `Content`,
//! `Anchor`, `Alias`) composed from the events of yaml-rust2, the resolver of plain scalars as
//! `go.yaml.in/yaml/v3`'s `resolve.go` writes it, and the decoder into the values a `map[string]any`
//! holds. It ports the `yaml.Unmarshal` of `ParseConcept` (`okf/okf.go`); the linter reads the tree.
//!
//! What is each implementation's own: the text of an error. What is held: a key met twice is an error, a
//! key that is not a string is an error, a merge key (`<<`) fills what the mapping does not have.

use std::collections::HashMap;
use std::fmt;
use std::sync::OnceLock;

use regex::Regex;
use yaml_rust2::parser::{Event, Parser, Tag};
use yaml_rust2::scanner::TScalarStyle;

/// The short tags of the YAML core schema.
pub const NULL_TAG: &str = "!!null";
pub const BOOL_TAG: &str = "!!bool";
pub const STR_TAG: &str = "!!str";
pub const INT_TAG: &str = "!!int";
pub const FLOAT_TAG: &str = "!!float";
pub const TIMESTAMP_TAG: &str = "!!timestamp";
pub const SEQ_TAG: &str = "!!seq";
pub const MAP_TAG: &str = "!!map";
pub const MERGE_TAG: &str = "!!merge";

/// The error of a frontmatter: the line and the cause, never a scan's position.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct YamlError(pub String);

impl fmt::Display for YamlError {
    fn fmt(&self, f: &mut fmt::Formatter<'_>) -> fmt::Result {
        write!(f, "yaml: {}", self.0)
    }
}

/// The kind of a node of the tree.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Kind {
    Scalar,
    Seq,
    Map,
    Alias,
}

/// A node of the frontmatter as go-yaml's `yaml.Node` holds it: the kind, the tag (`!!str` for a quoted
/// scalar, empty for a plain one, the collection's tag), the scalar's text, the line (from one), the
/// children — a mapping's key and value one after the other — and the anchor.
#[derive(Debug, Clone, PartialEq)]
pub struct Node {
    pub kind: Kind,
    pub tag: String,
    pub value: String,
    pub line: usize,
    pub content: Vec<Node>,
    pub anchor: usize,
}

/// A value as a `map[string]any` of go-yaml holds it: a mapping keeps its order and may have any key.
#[derive(Debug, Clone, PartialEq)]
pub enum Value {
    Null,
    Bool(bool),
    Int(i64),
    Uint(u64),
    Float(f64),
    Str(String),
    Time(Time),
    Seq(Vec<Value>),
    Map(Vec<(Value, Value)>),
}

impl Value {
    /// The value of a mapping's key.
    pub fn get(&self, key: &str) -> Option<&Value> {
        match self {
            Value::Map(pairs) => pairs
                .iter()
                .find(|(k, _)| matches!(k, Value::Str(s) if s == key))
                .map(|(_, v)| v),
            _ => None,
        }
    }
}

/// An instant as a `time.Time` of Go: the calendar fields as written, the zone as minutes east.
#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub struct Time {
    pub year: i32,
    pub month: u32,
    pub day: u32,
    pub hour: u32,
    pub minute: u32,
    pub second: u32,
    pub nano: u32,
    pub offset_min: i32,
}

impl Time {
    /// The seconds of the Unix epoch: the two instants are compared through it.
    pub fn unix(&self) -> i64 {
        days_from_civil(self.year, self.month, self.day) * 86_400
            + i64::from(self.hour) * 3_600
            + i64::from(self.minute) * 60
            + i64::from(self.second)
            - i64::from(self.offset_min) * 60
    }

    /// `time.Time.String()`: `2006-01-02 15:04:05.999999999 -0700 MST`, a fraction without its zeros.
    pub fn go_string(&self) -> String {
        let mut s = format!(
            "{:04}-{:02}-{:02} {:02}:{:02}:{:02}",
            self.year, self.month, self.day, self.hour, self.minute, self.second
        );
        if self.nano > 0 {
            let frac = format!("{:09}", self.nano);
            s.push('.');
            s.push_str(frac.trim_end_matches('0'));
        }
        let sign = if self.offset_min < 0 { '-' } else { '+' };
        let off = self.offset_min.unsigned_abs();
        s.push_str(&format!(" {}{:02}{:02}", sign, off / 60, off % 60));
        if self.offset_min == 0 {
            s.push_str(" UTC");
        } else {
            s.push_str(&format!(" {}{:02}{:02}", sign, off / 60, off % 60));
        }
        s
    }
}

/// Days from 1970-01-01 of a calendar date (Howard Hinnant's algorithm).
fn days_from_civil(y: i32, m: u32, d: u32) -> i64 {
    let y = i64::from(if m <= 2 { y - 1 } else { y });
    let era = (if y >= 0 { y } else { y - 399 }) / 400;
    let yoe = y - era * 400;
    let mp = (i64::from(m) + 9) % 12;
    let doy = (153 * mp + 2) / 5 + i64::from(d) - 1;
    let doe = yoe * 365 + yoe / 4 - yoe / 100 + doy;
    era * 146_097 + doe - 719_468
}

fn is_leap(y: i32) -> bool {
    (y % 4 == 0 && y % 100 != 0) || y % 400 == 0
}

fn days_in_month(y: i32, m: u32) -> u32 {
    match m {
        1 | 3 | 5 | 7 | 8 | 10 | 12 => 31,
        4 | 6 | 9 | 11 => 30,
        2 if is_leap(y) => 29,
        2 => 28,
        _ => 0,
    }
}

/// The next event of the parser and its line, from one as go-yaml counts it.
type Next<'a> = dyn FnMut() -> Result<(Event, usize), YamlError> + 'a;

/// Parses the one document of a text into the node tree.
pub fn parse(text: &str) -> Result<Node, YamlError> {
    let mut p = Parser::new_from_str(text);
    let mut next = || -> Result<(Event, usize), YamlError> {
        let (ev, mark) = p.next_token().map_err(|e| YamlError(format!("{e}")))?;
        Ok((ev, mark.line() + 1))
    };
    let (ev, line) = next()?;
    let (ev, line) = match ev {
        Event::StreamStart => next()?,
        other => (other, line),
    };
    let (ev, line) = match ev {
        Event::DocumentStart => next()?,
        other => (other, line),
    };
    let mut anchors = HashMap::new();
    node_from(&mut next, ev, line, &mut anchors)
}

fn tag_of(tag: Option<&Tag>) -> String {
    let Some(t) = tag else {
        return String::new();
    };
    let full = format!("{}{}", t.handle, t.suffix);
    match full.strip_prefix("tag:yaml.org,2002:") {
        Some(short) => format!("!!{short}"),
        None => full,
    }
}

/// Composes a node from the event that opened it; its children follow it in the parser.
fn node_from(
    next: &mut Next,
    ev: Event,
    line: usize,
    anchors: &mut HashMap<usize, Node>,
) -> Result<Node, YamlError> {
    let mut n = Node {
        kind: Kind::Scalar,
        tag: String::new(),
        value: String::new(),
        line,
        content: Vec::new(),
        anchor: 0,
    };
    match ev {
        Event::Alias(id) => match anchors.get(&id) {
            Some(target) => {
                n.kind = Kind::Alias;
                n.content.push(target.clone());
            }
            None => return Err(YamlError(format!("line {line}: unknown anchor {id}"))),
        },
        Event::Scalar(v, style, anchor, tag) => {
            n.value = v;
            n.anchor = anchor;
            n.tag = tag_of(tag.as_ref());
            if n.tag.is_empty() && style != TScalarStyle::Plain {
                n.tag = STR_TAG.to_string();
            }
        }
        Event::SequenceStart(anchor, tag) => {
            n.kind = Kind::Seq;
            n.anchor = anchor;
            n.tag = match tag_of(tag.as_ref()) {
                t if t.is_empty() || t == "!" => SEQ_TAG.to_string(),
                t => t,
            };
            loop {
                let (ev, l) = next()?;
                if matches!(ev, Event::SequenceEnd) {
                    break;
                }
                n.content.push(node_from(next, ev, l, anchors)?);
            }
        }
        Event::MappingStart(anchor, tag) => {
            n.kind = Kind::Map;
            n.anchor = anchor;
            n.tag = match tag_of(tag.as_ref()) {
                t if t.is_empty() || t == "!" => MAP_TAG.to_string(),
                t => t,
            };
            loop {
                let (ev, l) = next()?;
                if matches!(ev, Event::MappingEnd) {
                    break;
                }
                n.content.push(node_from(next, ev, l, anchors)?);
                let (ev, l) = next()?;
                n.content.push(node_from(next, ev, l, anchors)?);
            }
        }
        other => return Err(YamlError(format!("line {line}: unexpected {other:?}"))),
    }
    // go-yaml dates a block collection from its first key or item: the crate's marker is later.
    if let Some(first) = n.content.first() {
        n.line = first.line;
    }
    if n.anchor != 0 {
        anchors.insert(n.anchor, n.clone());
    }
    Ok(n)
}

/// go-yaml's `resolve`: the tag and the value of a scalar read into an `any`. The tag is the short one;
/// empty for a plain scalar without one.
pub fn resolve(tag: &str, text: &str) -> Result<(String, Value), YamlError> {
    if tag == STR_TAG {
        return Ok((STR_TAG.to_string(), Value::Str(text.to_string())));
    }
    if !matches!(
        tag,
        "" | BOOL_TAG | INT_TAG | FLOAT_TAG | NULL_TAG | TIMESTAMP_TAG
    ) {
        return Ok((tag.to_string(), Value::Str(text.to_string())));
    }
    let (rtag, out) = resolve_untagged(text)?;
    match tag {
        "" | STR_TAG => Ok((rtag, out)),
        t if t == rtag => Ok((rtag, out)),
        FLOAT_TAG if rtag == INT_TAG => match out {
            Value::Int(i) => Ok((FLOAT_TAG.to_string(), Value::Float(i as f64))),
            Value::Uint(u) => Ok((FLOAT_TAG.to_string(), Value::Float(u as f64))),
            other => Ok((FLOAT_TAG.to_string(), other)),
        },
        t => Err(YamlError(format!(
            "cannot decode {} `{text}` as a {}",
            short_tag(&rtag),
            short_tag(t)
        ))),
    }
}

fn short_tag(tag: &str) -> String {
    match tag.strip_prefix("tag:yaml.org,2002:") {
        Some(short) => format!("!!{short}"),
        None => tag.to_string(),
    }
}

/// go.yaml.in/yaml/v3's `resolve.go` (v3.0.6), read on 2026-12-26: the table of the exact words, then
/// the hint of the first byte.
fn resolve_untagged(text: &str) -> Result<(String, Value), YamlError> {
    match text {
        "true" | "True" | "TRUE" => return Ok((BOOL_TAG.to_string(), Value::Bool(true))),
        "false" | "False" | "FALSE" => return Ok((BOOL_TAG.to_string(), Value::Bool(false))),
        "" | "~" | "null" | "Null" | "NULL" => return Ok((NULL_TAG.to_string(), Value::Null)),
        ".nan" | ".NaN" | ".NAN" => {
            return Ok((FLOAT_TAG.to_string(), Value::Float(f64::NAN)));
        }
        ".inf" | ".Inf" | ".INF" | "+.inf" | "+.Inf" | "+.INF" => {
            return Ok((FLOAT_TAG.to_string(), Value::Float(f64::INFINITY)));
        }
        "-.inf" | "-.Inf" | "-.INF" => {
            return Ok((FLOAT_TAG.to_string(), Value::Float(f64::NEG_INFINITY)));
        }
        "<<" => return Ok((MERGE_TAG.to_string(), Value::Str("<<".to_string()))),
        _ => {}
    }
    let Some(first) = text.as_bytes().first() else {
        return Ok((NULL_TAG.to_string(), Value::Null));
    };
    let hint = match first {
        b'+' | b'-' => b'S',
        b'0'..=b'9' => b'D',
        b'y' | b'Y' | b'n' | b'N' | b't' | b'T' | b'f' | b'F' | b'o' | b'O' | b'~' | b'<' => b'M',
        b'.' => b'.',
        _ => 0,
    };
    let int_float = |plain: &str| -> Option<(String, Value)> {
        if let Some(v) = parse_go_int(plain) {
            return Some((INT_TAG.to_string(), v));
        }
        if yaml_style_float().is_match(plain) {
            if let Ok(f) = plain.parse::<f64>() {
                return Some((FLOAT_TAG.to_string(), Value::Float(f)));
            }
        }
        None
    };
    match hint {
        b'M' => Ok((STR_TAG.to_string(), Value::Str(text.to_string()))),
        b'.' => match text.parse::<f64>() {
            Ok(f) => Ok((FLOAT_TAG.to_string(), Value::Float(f))),
            Err(_) => Ok((STR_TAG.to_string(), Value::Str(text.to_string()))),
        },
        b'D' | b'S' => {
            if let Some(t) = parse_timestamp(text, false) {
                return Ok((TIMESTAMP_TAG.to_string(), Value::Time(t)));
            }
            let plain = text.replace('_', "");
            match int_float(&plain) {
                Some(found) => Ok(found),
                None => Ok((STR_TAG.to_string(), Value::Str(text.to_string()))),
            }
        }
        _ => Ok((STR_TAG.to_string(), Value::Str(text.to_string()))),
    }
}

fn yaml_style_float() -> &'static Regex {
    static RE: OnceLock<Regex> = OnceLock::new();
    RE.get_or_init(|| Regex::new(r"^[-+]?(\.[0-9]+|[0-9]+(\.[0-9]*)?)([eE][-+]?[0-9]+)?$").unwrap())
}

/// Go's `strconv.ParseInt` and `ParseUint` at base 0: a `0x`, `0o`, `0b` prefix or a leading zero.
fn parse_go_int(s: &str) -> Option<Value> {
    let (neg, body) = match s.strip_prefix('-') {
        Some(rest) => (true, rest),
        None => (false, s.strip_prefix('+').unwrap_or(s)),
    };
    let (base, digits) = if let Some(h) = body.strip_prefix("0x").or(body.strip_prefix("0X")) {
        (16u32, h)
    } else if let Some(o) = body.strip_prefix("0o").or(body.strip_prefix("0O")) {
        (8, o)
    } else if let Some(b) = body.strip_prefix("0b").or(body.strip_prefix("0B")) {
        (2, b)
    } else if body.len() > 1 && body.starts_with('0') {
        (8, &body[1..])
    } else {
        (10, body)
    };
    if digits.is_empty() {
        return None;
    }
    let mut mag: u128 = 0;
    for c in digits.chars() {
        let d = c.to_digit(base)?;
        mag = mag
            .checked_mul(u128::from(base))?
            .checked_add(u128::from(d))?;
        if mag > u128::from(u64::MAX) + 1 {
            return None;
        }
    }
    if neg {
        if mag <= u128::from(i64::MAX as u64) + 1 {
            let m = mag as i128;
            Some(Value::Int((-m) as i64))
        } else {
            None
        }
    } else if mag <= u128::from(i64::MAX as u64) {
        Some(Value::Int(mag as i64))
    } else if mag <= u128::from(u64::MAX) {
        Some(Value::Uint(mag as u64))
    } else {
        None
    }
}

/// go-yaml's `parseTimestamp`: four digits and a dash, then one of its four layouts — `T` or a space, a
/// fraction, a zone or none. With `strict`, Go's layouts of two digits (`RFC3339`, the full date).
pub fn parse_timestamp(s: &str, strict: bool) -> Option<Time> {
    let two = |r: &mut &str| take_num(r, true);
    let one_or_two = |r: &mut &str| take_num(r, strict);
    let b = s.as_bytes();
    let digits = |x: &[u8]| x.iter().all(|c| c.is_ascii_digit());
    if b.len() < 5 || !digits(&b[..4]) || b[4] != b'-' {
        return None;
    }
    let year: i32 = s[..4].parse().ok()?;
    let mut rest = &s[5..];
    let month = one_or_two(&mut rest)?;
    if !rest.starts_with('-') {
        return None;
    }
    rest = &rest[1..];
    let day = one_or_two(&mut rest)?;
    if !(1..=12).contains(&month) || day < 1 || day > days_in_month(year, month) {
        return None;
    }
    let mut t = Time {
        year,
        month,
        day,
        hour: 0,
        minute: 0,
        second: 0,
        nano: 0,
        offset_min: 0,
    };
    if rest.is_empty() {
        return Some(t);
    }
    if strict && !rest.starts_with('T') {
        return None;
    }
    if !rest.starts_with('T') && !rest.starts_with('t') && !rest.starts_with(' ') {
        return None;
    }
    rest = &rest[1..];
    t.hour = two(&mut rest)?;
    if !rest.starts_with(':') {
        return None;
    }
    rest = &rest[1..];
    t.minute = one_or_two(&mut rest)?;
    if !rest.starts_with(':') {
        return None;
    }
    rest = &rest[1..];
    t.second = one_or_two(&mut rest)?;
    if t.hour > 23 || t.minute > 59 || t.second > 59 {
        return None;
    }
    if let Some(frac) = rest.strip_prefix('.') {
        let n = frac.bytes().take_while(|c| c.is_ascii_digit()).count();
        if n == 0 {
            return None;
        }
        let mut nano: u32 = 0;
        for (i, c) in frac[..n].chars().take(9).enumerate() {
            nano += c.to_digit(10)? * 10u32.pow(8 - i as u32);
        }
        t.nano = nano;
        rest = &rest[n + 1..];
    }
    if strict && rest.is_empty() {
        return None;
    }
    if rest.is_empty() {
        return Some(t);
    }
    if rest == "Z" {
        return Some(t);
    }
    if rest.len() == 6 {
        let sign = match rest.as_bytes()[0] {
            b'+' => 1,
            b'-' => -1,
            _ => return None,
        };
        let hh: i32 = rest[1..3].parse().ok()?;
        let mm: i32 = rest[4..6].parse().ok()?;
        if rest.as_bytes()[3] == b':' {
            t.offset_min = sign * (hh * 60 + mm);
            return Some(t);
        }
    }
    None
}

/// Takes one or two digits off the head of a text; exactly two when `exact`.
fn take_num(rest: &mut &str, exact: bool) -> Option<u32> {
    let n = rest.bytes().take_while(|c| c.is_ascii_digit()).count();
    if n == 0 || n > 2 || (exact && n != 2) {
        return None;
    }
    let v = rest[..n].parse().ok()?;
    *rest = &rest[n..];
    Some(v)
}

/// Decodes a node as go-yaml decodes into an `any`: a mapping with keys that are not all strings keeps
/// them; a merge key fills what the mapping does not have.
pub fn decode(node: &Node) -> Result<Value, YamlError> {
    decode_node(node)
}

fn decode_node(node: &Node) -> Result<Value, YamlError> {
    match node.kind {
        Kind::Alias => match node.content.first() {
            Some(target) => decode_node(target),
            None => Err(YamlError(format!("line {}: unknown anchor", node.line))),
        },
        Kind::Scalar => {
            let (tag, v) = resolve(&node.tag, &node.value)?;
            if tag == NULL_TAG {
                return Ok(Value::Null);
            }
            Ok(v)
        }
        Kind::Seq => {
            let mut out = Vec::with_capacity(node.content.len());
            for child in &node.content {
                out.push(decode_node(child)?);
            }
            Ok(Value::Seq(out))
        }
        Kind::Map => {
            let mut pairs: Vec<(Value, Value)> = Vec::new();
            let mut merges: Vec<&Node> = Vec::new();
            for pair in node.content.chunks(2) {
                let (k, v) = (&pair[0], &pair[1]);
                if is_merge(k) {
                    merges.push(v);
                    continue;
                }
                let key = key_string(decode_node(k)?)?;
                if pairs.iter().any(|(a, _)| *a == key) {
                    return Err(YamlError(format!(
                        "line {}: mapping key {:?} already defined",
                        k.line, k.value
                    )));
                }
                pairs.push((key, decode_node(v)?));
            }
            for m in merges {
                merge_into(m, &mut pairs)?;
            }
            Ok(Value::Map(pairs))
        }
    }
}

/// go-yaml's `isMerge`: a `<<` scalar with no tag or the merge tag.
fn is_merge(k: &Node) -> bool {
    k.kind == Kind::Scalar
        && k.value == "<<"
        && (k.tag.is_empty() || k.tag == "!" || k.tag == MERGE_TAG)
}

fn key_string(v: Value) -> Result<Value, YamlError> {
    match v {
        Value::Str(_) | Value::Null => Ok(v),
        other => Err(YamlError(format!("cannot unmarshal {other:?} into string"))),
    }
}

/// go-yaml's `merge`: the value is a mapping, or a sequence of mappings; a key the mapping has stays.
fn merge_into(v: &Node, pairs: &mut Vec<(Value, Value)>) -> Result<(), YamlError> {
    if v.kind == Kind::Alias || v.kind == Kind::Map {
        let Value::Map(src) = decode_node(v)? else {
            return Err(YamlError(format!(
                "line {}: map merge requires map",
                v.line
            )));
        };
        for (k, val) in src {
            if !pairs.iter().any(|(a, _)| *a == k) {
                pairs.push((k, val));
            }
        }
        return Ok(());
    }
    if v.kind == Kind::Seq {
        for item in &v.content {
            merge_into(item, pairs)?;
        }
        return Ok(());
    }
    Err(YamlError(format!(
        "line {}: map merge requires map or sequence of maps as the value",
        v.line
    )))
}

/// `fmt.Sprint` of a value: a string as it is, a number, a list as `[a b]`, a map as `map[k:v]` by its
/// keys in order.
pub fn go_sprint(v: &Value) -> String {
    match v {
        Value::Null => "<nil>".to_string(),
        Value::Bool(b) => b.to_string(),
        Value::Int(i) => i.to_string(),
        Value::Uint(u) => u.to_string(),
        Value::Float(f) => go_float_string(*f),
        Value::Str(s) => s.clone(),
        Value::Time(t) => t.go_string(),
        Value::Seq(items) => {
            let parts: Vec<String> = items.iter().map(go_sprint).collect();
            format!("[{}]", parts.join(" "))
        }
        Value::Map(pairs) => {
            let mut parts: Vec<String> = pairs
                .iter()
                .map(|(k, v)| format!("{}:{}", go_sprint(k), go_sprint(v)))
                .collect();
            parts.sort();
            format!("map[{}]", parts.join(" "))
        }
    }
}

/// Go's `fmt.Sprint` of a float: the shortest digits, an exponent below 1e-4 and from 1e21 on.
pub fn go_float_string(f: f64) -> String {
    if f.is_nan() {
        return "NaN".to_string();
    }
    if f.is_infinite() {
        return if f > 0.0 {
            "+Inf".to_string()
        } else {
            "-Inf".to_string()
        };
    }
    let (neg, a) = if f.is_sign_negative() {
        (true, -f)
    } else {
        (false, f)
    };
    if a == 0.0 {
        return if neg {
            "-0".to_string()
        } else {
            "0".to_string()
        };
    }
    let sci = format!("{a:e}");
    let (mantissa, exp) = sci.split_once('e').unwrap_or((&sci, "0"));
    let exp: i32 = exp.parse().unwrap_or(0);
    let digits: String = mantissa.chars().filter(|c| *c != '.').collect();
    let sign = if neg { "-" } else { "" };
    if !(-4..21).contains(&exp) {
        let esign = if exp < 0 { "-" } else { "+" };
        let rest = &digits[1..];
        let dot = if rest.is_empty() { "" } else { "." };
        return format!("{sign}{}{dot}{rest}e{esign}{:02}", &digits[..1], exp.abs());
    }
    let e = exp + 1;
    let s = if e <= 0 {
        format!("0.{}{}", "0".repeat((-e) as usize), digits)
    } else if (e as usize) >= digits.len() {
        format!("{}{}", digits, "0".repeat(e as usize - digits.len()))
    } else {
        format!("{}.{}", &digits[..e as usize], &digits[e as usize..])
    };
    format!("{sign}{s}")
}

#[cfg(test)]
mod tests {
    use super::*;

    fn values(text: &str) -> Vec<(Value, Value)> {
        let node = parse(text).expect("a document");
        match decode(&node).expect("a value") {
            Value::Map(pairs) => pairs,
            other => panic!("a mapping, got {other:?}"),
        }
    }

    #[test]
    fn plain_scalars_resolve_as_go_yaml_does() {
        let v =
            values("a: true\nb: yes\nc: 42\nd: 0x1F\ne: 1.5\nf: ~\ng:\nh: 2026-12-26\ni: 1e3\n");
        assert_eq!(v[0].1, Value::Bool(true));
        assert_eq!(v[1].1, Value::Str("yes".to_string()));
        assert_eq!(v[2].1, Value::Int(42));
        assert_eq!(v[3].1, Value::Int(31));
        assert_eq!(v[4].1, Value::Float(1.5));
        assert_eq!(v[5].1, Value::Null);
        assert_eq!(v[6].1, Value::Null);
        assert_eq!(v[7].1, Value::Time(day(2026, 12, 26)));
        assert_eq!(v[8].1, Value::Float(1000.0));
    }

    #[test]
    fn quoted_and_tagged_scalars() {
        let v = values("a: 'true'\nb: \"42\"\nc: !!str 7\nd: !!float 3\n");
        assert_eq!(v[0].1, Value::Str("true".to_string()));
        assert_eq!(v[1].1, Value::Str("42".to_string()));
        assert_eq!(v[2].1, Value::Str("7".to_string()));
        assert_eq!(v[3].1, Value::Float(3.0));
    }

    #[test]
    fn a_key_twice_is_an_error_and_a_merge_fills() {
        let err = parse("a: 1\na: 2\n").and_then(|n| decode(&n)).unwrap_err();
        assert!(err.0.contains("already defined"), "{err}");
        let v = values("<<: {x: 1, y: 2}\ny: 3\nz: ~\n");
        assert_eq!(v.len(), 3);
        assert_eq!(v[0].1, Value::Int(3));
        assert_eq!(v[2], (Value::Str("x".to_string()), Value::Int(1)));
    }

    #[test]
    fn an_alias_and_the_lines_of_the_tree() {
        let n = parse("a: &A [1, 2]\nb: *A\nc:\n  - x\n").unwrap();
        assert_eq!(n.line, 1);
        assert_eq!(n.content[2].line, 2);
        let v = decode(&n).unwrap();
        assert_eq!(
            v.get("b"),
            Some(&Value::Seq(vec![Value::Int(1), Value::Int(2),]))
        );
        assert_eq!(n.content[4].content[0].line, 4);
    }

    fn day(y: i32, m: u32, d: u32) -> Time {
        Time {
            year: y,
            month: m,
            day: d,
            hour: 0,
            minute: 0,
            second: 0,
            nano: 0,
            offset_min: 0,
        }
    }

    #[test]
    fn go_formats_its_numbers_and_times() {
        assert_eq!(go_float_string(100.0), "100");
        assert_eq!(go_float_string(1.5), "1.5");
        assert_eq!(go_float_string(1e21), "1e+21");
        assert_eq!(go_float_string(1e-7), "1e-07");
        let t = parse_timestamp("2026-12-26T01:02:03.5+05:30", true).unwrap();
        assert_eq!(t.go_string(), "2026-12-26 01:02:03.5 +0530 +0530");
        assert_eq!(parse_timestamp("2026-1-2", false).unwrap().day, 2);
        assert_eq!(parse_timestamp("2026-13-2", false), None);
        assert_eq!(parse_timestamp("2026-12-26", true).map(|t| t.day), Some(26));
    }
}
