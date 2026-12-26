//! A scanned bundle directory (`okf/bundle.go`): the walk, the reserved files, the metadata of the
//! root `index.md` and the edges of the link graph. The scan's `Exclude` patterns wait for
//! `okf/exclude.go`, the manifest of the root index for `okf/manifest.go` and a task's dependencies
//! for `okf/tasks.go`: none of them is read here yet.
//!
//! The reads go by path under the root, not through a root handle as Go's `os.Root` does: a link
//! swapped in under the walk is not closed out here.

use std::collections::HashSet;
use std::path::{Path, PathBuf};

use crate::Concept;
use crate::yaml::Value;
use crate::{concept_id, parse_concept, resolve_path, split_frontmatter, str};

/// The names of the reserved files of the tree (§3.1), at any directory.
pub const INDEX_FILE: &str = "index.md";
pub const LOG_FILE: &str = "log.md";

/// Edge kinds of the bundle's link graph.
pub const EDGE_LINK: &str = "link";
pub const EDGE_SOURCE: &str = "source";
pub const EDGE_RESOURCE: &str = "resource";
pub const EDGE_SUPERSEDED_BY: &str = "superseded_by";
/// From a task to the task it waits for (the `depends_on` key, §6.4).
pub const EDGE_DEPENDS_ON: &str = "depends_on";
/// Its reverse, from the dependency to the task it holds up; computed, never written to a file.
pub const EDGE_BLOCKS: &str = "blocks";

/// A scanned OKF bundle directory.
#[derive(Debug, Clone, Default, PartialEq)]
pub struct Bundle {
    /// The bundle root directory as scanned.
    pub root: String,
    /// From the frontmatter of the bundle-root `index.md`, when it has one (§8.1); empty when the
    /// bundle declares none.
    pub version: String,
    pub title: String,
    pub description: String,
    /// The concepts of the bundle, in path order.
    pub concepts: Vec<Concept>,
    /// The non-Markdown files, bundle-relative (§3.2 rule 3).
    pub assets: Vec<String>,
    /// The `.md` files that are not concepts: no frontmatter or no `type` (§3.2 rule 2).
    pub non_concepts: Vec<String>,
    /// The symbolic links met under the root; they are not followed. The root itself may be a link.
    pub skipped: Vec<String>,
    /// The files the scan's `Exclude` patterns left out: none until `okf/exclude.go` is ported.
    pub excluded: usize,
    /// The `index.md` and `log.md` files of the tree (§3.1) with their content.
    pub reserved: Vec<ReservedFile>,
    /// The Markdown files that start with a byte order mark.
    pub byte_order_mark: Vec<String>,
    /// The files a lenient scan could not read as OKF; a strict scan fails on the first.
    pub file_errors: Vec<FileError>,
}

/// An `index.md` or `log.md` of a bundle, with its content.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct ReservedFile {
    pub path: String,
    pub content: Vec<u8>,
}

/// A Markdown file whose frontmatter does not parse.
#[derive(Debug, Clone, PartialEq, Eq)]
pub struct FileError {
    pub path: String,
    pub err: String,
    pub content: Vec<u8>,
}

/// What tunes `scan_bundle_with`.
#[derive(Debug, Clone, Copy, Default, PartialEq, Eq)]
pub struct ScanBundleOptions {
    /// Keeps scanning past a file whose frontmatter does not parse: the error is collected in
    /// `Bundle::file_errors`.
    pub lenient: bool,
}

/// A directed edge of the bundle's link graph (§6.4).
#[derive(Debug, Clone, PartialEq, Eq, Hash, PartialOrd, Ord)]
pub struct Edge {
    pub from: String,
    pub to: String,
    pub kind: String,
}

/// Reads the bundle under `root`: dot-paths are not part of it, `index.md` and `log.md` are
/// reserved, a `.md` file without a `type` is skipped, every other `.md` file is a concept and
/// every other file an asset. Symbolic links are skipped and listed.
pub fn scan_bundle(root: &str) -> Result<Bundle, String> {
    scan_bundle_with(root, ScanBundleOptions::default())
}

/// `scan_bundle` with options.
pub fn scan_bundle_with(root: &str, opts: ScanBundleOptions) -> Result<Bundle, String> {
    let mut root = crate::path_clean(root);
    // The root may itself be a link: it is the bundle the caller named.
    if let Ok(canonical) = std::fs::canonicalize(&root) {
        if let Some(text) = canonical.to_str() {
            root = text.to_string();
        }
    }
    std::fs::read_dir(&root)
        .map_err(|e| format!("okf: open bundle root: open {root}: {}", io_kind(&e)))?;
    let mut s = Scanner {
        root: PathBuf::from(&root),
        opts,
        b: Bundle {
            root,
            ..Bundle::default()
        },
    };
    let top = s.root.clone();
    s.walk(&top, ".", true)?;
    Ok(s.b)
}

/// One walk through a bundle.
struct Scanner {
    root: PathBuf,
    opts: ScanBundleOptions,
    b: Bundle,
}

impl Scanner {
    /// One step of the walk. A dot-path is not part of the bundle (§3.1), but the root itself is
    /// the bundle however it was named.
    fn walk(&mut self, p: &Path, rel: &str, is_root: bool) -> Result<(), String> {
        let md = std::fs::symlink_metadata(p)
            .map_err(|e| format!("okf: scan bundle: {e}"))?;
        let name = p
            .file_name()
            .map_or_else(String::new, |n| n.to_string_lossy().into_owned());
        if !is_root && name.starts_with('.') {
            return Ok(());
        }
        let kind = md.file_type();
        if kind.is_dir() {
            let entries =
                std::fs::read_dir(p).map_err(|e| format!("okf: scan bundle: open {rel}: {e}"))?;
            let mut children: Vec<(String, PathBuf)> = Vec::new();
            for entry in entries {
                let entry = entry
                    .map_err(|e| format!("okf: scan bundle: read {rel}: {e}"))?;
                children.push((
                    entry.file_name().to_string_lossy().into_owned(),
                    entry.path(),
                ));
            }
            children.sort_by(|a, b| a.0.as_bytes().cmp(b.0.as_bytes()));
            for (child, path) in children {
                let child_rel = if is_root {
                    child
                } else {
                    format!("{rel}/{child}")
                };
                self.walk(&path, &child_rel, false)?;
            }
            return Ok(());
        }
        if kind.is_symlink() {
            self.b.skipped.push(rel.to_string());
            return Ok(());
        }
        if !has_md_suffix(&name) {
            self.b.assets.push(rel.to_string());
            return Ok(());
        }
        self.markdown(rel, name.as_str())
    }

    /// One Markdown file, `rel` its bundle-relative path: a reserved one is kept with its content,
    /// any other is a concept or is skipped as a file without a `type`. A file that does not read
    /// as OKF ends the scan, or is collected as a file error when the scan is lenient.
    fn markdown(&mut self, rel: &str, name: &str) -> Result<(), String> {
        let raw = std::fs::read(self.root.join(rel))
            .map_err(|e| format!("okf: read {rel}: {e}"))?;
        if raw.starts_with(BOM) {
            self.b.byte_order_mark.push(rel.to_string());
        }
        if name.eq_ignore_ascii_case(INDEX_FILE) || name.eq_ignore_ascii_case(LOG_FILE) {
            self.b.reserved.push(ReservedFile {
                path: rel.to_string(),
                content: raw.clone(),
            });
            if rel == INDEX_FILE {
                self.read_root_index(&raw);
            }
            return Ok(());
        }
        match parse_concept(&concept_id(rel), &path_dir(rel), &raw) {
            Ok(None) => self.b.non_concepts.push(rel.to_string()),
            Ok(Some(c)) => self.b.concepts.push(c),
            Err(e) => {
                let err = format!("okf: bundle file {rel}: {e}");
                if self.opts.lenient {
                    self.b.file_errors.push(FileError {
                        path: rel.to_string(),
                        err,
                        content: raw,
                    });
                    Ok(())
                } else {
                    Err(err)
                }
            }
        }
    }

    /// The bundle's metadata from the frontmatter of the root `index.md`; an index that does not
    /// read gives none, and it is not an error. The manifest waits for `okf/manifest.go`.
    fn read_root_index(&mut self, raw: &[u8]) {
        let Ok(fm) = index_frontmatter(raw) else {
            return;
        };
        self.b.version = str(field(&fm, "okf_version"));
        self.b.title = str(field(&fm, "title"));
        self.b.description = str(field(&fm, "description"));
    }
}

/// The three bytes of a byte order mark.
const BOM: &[u8] = b"\xEF\xBB\xBF";

/// The frontmatter of a bundle root's `index.md`, every key as parsed: a mapping whose keys are
/// strings. A file without frontmatter has none; the error is a block that does not parse as a
/// mapping.
fn index_frontmatter(raw: &[u8]) -> Result<Vec<(String, Value)>, String> {
    let stripped = raw.strip_prefix(BOM).unwrap_or(raw);
    let text = String::from_utf8_lossy(stripped).into_owned();
    let Some((front, _)) = split_frontmatter(&text) else {
        return Ok(Vec::new());
    };
    let block = front.text();
    if block.trim().is_empty() {
        return Ok(Vec::new());
    }
    let malformed = |what: String| format!("okf: index.md: frontmatter: {what}");
    let node = crate::yaml::parse(&block).map_err(|e| malformed(e.0))?;
    match crate::yaml::decode(&node).map_err(|e| malformed(e.0))? {
        Value::Map(pairs) => {
            let mut fm: Vec<(String, Value)> = Vec::with_capacity(pairs.len());
            for (k, v) in pairs {
                match k {
                    Value::Str(k) => fm.push((k, v)),
                    _ => return Err(malformed("a key of the mapping is not a string".into())),
                }
            }
            Ok(fm)
        }
        other => {
            let what = if matches!(other, Value::Seq(_)) {
                "a sequence"
            } else {
                "a scalar"
            };
            Err(malformed(format!("cannot unmarshal {what} into a mapping")))
        }
    }
}

/// The value of a mapping's key.
fn field<'a>(fm: &'a [(String, Value)], key: &str) -> Option<&'a Value> {
    fm.iter().find(|(k, _)| k == key).map(|(_, v)| v)
}

impl Bundle {
    /// The bundle's link graph. A broken link is not an edge: its target is not a concept of the
    /// bundle (§6.1), and neither is a link to an asset, and neither is an external URL. The edges
    /// of a field the manifest maps wait for `okf/manifest.go`, and a task's dependencies for
    /// `okf/tasks.go`.
    pub fn edges(&self) -> Vec<Edge> {
        let ids: HashSet<&str> = self.concepts.iter().map(|c| c.id.as_str()).collect();
        let mut seen: HashSet<Edge> = HashSet::new();
        let mut out: Vec<Edge> = Vec::new();
        let mut add = |from: &str, to: &str, kind: &str| {
            let e = Edge {
                from: from.to_string(),
                to: to.to_string(),
                kind: kind.to_string(),
            };
            if ids.contains(to) && seen.insert(e.clone()) {
                out.push(e);
            }
        };
        let mut resolved = |c: &Concept, target: &str, kind: &str| {
            let (p, ok) = resolve_path(&c.dir, target);
            if ok {
                // One suffix goes, as `strings.TrimSuffix` takes it.
                let to = p.strip_suffix(".md").unwrap_or(p.as_str());
                add(&c.id, to, kind);
            }
        };
        for c in &self.concepts {
            for t in &c.links {
                resolved(c, t, EDGE_LINK);
            }
            if !c.superseded_by.is_empty() {
                resolved(c, &c.superseded_by, EDGE_SUPERSEDED_BY);
            }
            let resource = str(field(&c.frontmatter, "resource"));
            if !resource.is_empty() {
                resolved(c, &resource, EDGE_RESOURCE);
            }
            for s in &c.sources {
                resolved(c, &s.resource, EDGE_SOURCE);
            }
        }
        out
    }
}

/// Whether a file's name ends in `.md`, in any case, as Go's `strings.ToLower` reads it for ASCII.
fn has_md_suffix(name: &str) -> bool {
    let b = name.as_bytes();
    b.len() >= 3 && b[b.len() - 3..].eq_ignore_ascii_case(b".md")
}

/// Go's `path.Dir`: everything before the last slash, cleaned; `.` when there is none.
fn path_dir(p: &str) -> String {
    let i = p.rfind('/').map_or(0, |i| i + 1);
    crate::path_clean(&p[..i])
}

/// The text Go's `os` gives an error of the file system, as far as the comparison reads it.
fn io_kind(e: &std::io::Error) -> String {
    use std::io::ErrorKind::*;
    match e.kind() {
        NotFound => "no such file or directory".into(),
        PermissionDenied => "permission denied".into(),
        NotADirectory => "not a directory".into(),
        IsADirectory => "is a directory".into(),
        _ => e.to_string(),
    }
}

#[cfg(test)]
mod tests {
    use std::path::PathBuf;
    use std::sync::Mutex;
    use std::sync::atomic::{AtomicUsize, Ordering};

    use super::*;

    const FM_TYPE_X_DOC: &str = "---\ntype: x\n---\n";
    const FM_BAD_TYPE: &str = "---\ntype: [oops\n---\n";
    const CHAT: &str = "---\ntype: Service\ntitle: chat\n---\nSee [joy](/services/joy.md) and [assets](/images/pic.png).\n";
    const JOY: &str =
        "---\ntype: Service\ntitle: joy\nstatus: deprecated\nsuperseded_by: /services/chat.md\n---\n";
    const LAYOUT: &str = "---\ntype: Convention\nresource: /services/chat.md\nsources:\n  - resource: ./layout.md\n  - resource: https://example.com\n---\n";
    const OPS_INDEX: &str = "---\nokf_version: \"0.3\"\ntitle: Ops\n---\n# Ops\n- [chat](./services/chat.md)\n";

    static SEQ: AtomicUsize = AtomicUsize::new(0);

    /// writeBundle: a bundle laid out on disk from path → content ("" = a directory), under a
    /// directory of the temporary folder that goes when the guard drops.
    struct Guard(PathBuf);

    impl Drop for Guard {
        fn drop(&mut self) {
            let _ = std::fs::remove_dir_all(&self.0);
        }
    }

    fn write_bundle(files: &[(&str, &str)]) -> (String, Guard) {
        let root = std::env::temp_dir().join(format!(
            "okf-rs-{}-{}",
            std::process::id(),
            SEQ.fetch_add(1, Ordering::SeqCst)
        ));
        for (rel, content) in files {
            let p = root.join(rel);
            std::fs::create_dir_all(p.parent().expect("a parent")).unwrap();
            if !content.is_empty() {
                std::fs::write(&p, content).unwrap();
            }
        }
        (root.to_string_lossy().into_owned(), Guard(root))
    }

    fn concept_ids(b: &Bundle) -> Vec<String> {
        b.concepts.iter().map(|c| c.id.clone()).collect()
    }

    #[test]
    fn the_scan_of_a_bundle() {
        let (root, _guard) = write_bundle(&[
            ("index.md", OPS_INDEX),
            ("log.md", "# Update Log\n"),
            ("README.md", "not a concept: no frontmatter\n"),
            ("NOTES.md", "---\ntitle: no type either\n---\n"),
            (".hidden/skip.md", FM_TYPE_X_DOC),
            ("services/chat.md", CHAT),
            ("services/joy.md", JOY),
            ("services/index.md", "# Services\n"),
            ("images/pic.png", "png"),
            ("references/run.sh", "#!/bin/sh\n"),
            ("conventions/layout.md", LAYOUT),
        ]);
        let b = scan_bundle(&root).unwrap();
        assert_eq!(b.version, "0.3");
        assert_eq!(b.title, "Ops");
        assert_eq!(b.assets, ["images/pic.png", "references/run.sh"]);
        assert_eq!(
            concept_ids(&b),
            ["conventions/layout", "services/chat", "services/joy"],
            "reserved files, dot-paths and .md files without a type are not concepts"
        );
        assert_eq!(b.concepts[1].dir, "services");
        assert_eq!(b.non_concepts, ["NOTES.md", "README.md"]);

        // A malformed concept is a bundle error, not a skip.
        let (broken, _guard2) = write_bundle(&[("bad.md", FM_BAD_TYPE)]);
        let err = scan_bundle(&broken).unwrap_err();
        assert!(err.contains("bad.md"), "{err}");
    }

    #[test]
    fn the_edges_of_the_link_graph() {
        const CHAT_LINKS: &str = "---\ntype: Service\n---\n[joy](/services/joy.md), [missing](/nope.md), [asset](/pic.png), [ext](https://x.y)\n[ref]: ./joy.md\n";
        const DEPLOY: &str = "---\ntype: Playbook\nresource: /services/joy.md\nsources:\n  - resource: /services/chat.md\n  - resource: all queries in project X\n---\n";
        let (root, _guard) = write_bundle(&[
            ("services/chat.md", CHAT_LINKS),
            ("services/joy.md", JOY),
            ("ops/deploy.md", DEPLOY),
            ("pic.png", "png"),
        ]);
        let b = scan_bundle(&root).unwrap();
        let mut want = vec![
            edge("services/chat", "services/joy", EDGE_LINK),
            edge("services/joy", "services/chat", EDGE_SUPERSEDED_BY),
            edge("ops/deploy", "services/joy", EDGE_RESOURCE),
            edge("ops/deploy", "services/chat", EDGE_SOURCE),
        ];
        let mut got = b.edges();
        want.sort();
        got.sort();
        assert_eq!(
            got,
            want,
            "broken links, assets, URLs and scope descriptors are no edges"
        );
    }

    fn edge(from: &str, to: &str, kind: &str) -> Edge {
        Edge {
            from: from.into(),
            to: to.into(),
            kind: kind.into(),
        }
    }

    // A symbolic link under the root is a way out of the bundle: it is skipped and listed, never
    // followed, while the root itself may be a link.
    #[test]
    fn a_symbolic_link_is_skipped_and_listed() {
        let (base, _guard) = write_bundle(&[]);
        let canonical = PathBuf::from(&base).join("real");
        let outside = PathBuf::from(&base).join("outside");
        std::fs::create_dir_all(canonical.join("ops")).unwrap();
        std::fs::create_dir_all(&outside).unwrap();
        std::fs::write(
            canonical.join("ops/deploy.md"),
            "---\ntype: Playbook\n---\nЧерез ansible\n",
        )
        .unwrap();
        std::fs::write(outside.join("secret.md"), "---\ntype: Fact\n---\n").unwrap();
        std::os::unix::fs::symlink(outside.join("secret.md"), canonical.join("link.md"))
            .unwrap();
        std::os::unix::fs::symlink(&outside, canonical.join("ext"))
            .unwrap();
        let link = PathBuf::from(&base).join("link-root");
        std::os::unix::fs::symlink(&canonical, &link).unwrap();

        let b = scan_bundle(link.to_str().unwrap()).unwrap(); // through a link at the root
        assert_eq!(concept_ids(&b), ["ops/deploy"]);
        let mut skipped = b.skipped;
        skipped.sort();
        assert_eq!(skipped, ["ext", "link.md"]);
        assert!(
            b.assets.is_empty(),
            "nothing from outside the bundle was even listed"
        );
    }

    // The bundle's metadata comes from the frontmatter of the root index.md; an index without
    // frontmatter, or with frontmatter that does not parse, gives none: it is not an error.
    #[test]
    fn the_metadata_of_the_root_index() {
        for index in ["# Ops\n", "---\ntitle: Ops\n", "---\ntitle: [Ops\n---\n"] {
            let (root, _guard) = write_bundle(&[("index.md", index), ("a.md", FM_TYPE_X_DOC)]);
            let b = scan_bundle(&root).unwrap();
            assert!(b.title.is_empty(), "{index:?}");
            assert!(b.version.is_empty(), "{index:?}");
            assert_eq!(concept_ids(&b), ["a"]);
        }
        // No index at all.
        let (root, _guard) = write_bundle(&[("a.md", FM_TYPE_X_DOC)]);
        assert!(scan_bundle(&root).unwrap().title.is_empty());
    }

    // An index.md in a subdirectory is reserved too: it is not a concept, and it is not the
    // bundle's index either.
    #[test]
    fn a_nested_index_is_not_the_root_index() {
        let (root, _guard) = write_bundle(&[
            ("index.md", "---\ntitle: Root\n---\n"),
            ("sub/index.md", "---\ntitle: Nested\n---\n"),
            ("sub/a.md", FM_TYPE_X_DOC),
        ]);
        let b = scan_bundle(&root).unwrap();
        assert_eq!(b.title, "Root");
        assert!(
            b.non_concepts.is_empty(),
            "reserved files are neither concepts nor non-concepts"
        );
        assert_eq!(concept_ids(&b), ["sub/a"]);
    }

    // A file or a directory the process may not read is an error of the scan, not a silently
    // thinner bundle.
    #[test]
    fn the_scan_refuses_what_it_cannot_read() {
        use std::os::unix::fs::PermissionsExt;
        let (root, _guard) = write_bundle(&[
            ("a.md", FM_TYPE_X_DOC),
            ("secret.md", "---\ntype: y\n---\n"),
        ]);
        let secret = PathBuf::from(&root).join("secret.md");
        std::fs::set_permissions(&secret, std::fs::Permissions::from_mode(0))
            .unwrap();
        if std::fs::read(&secret).is_err() {
            let err = scan_bundle(&root).unwrap_err();
            assert!(err.contains("okf: read secret.md"), "{err}");
        }
        std::fs::set_permissions(&secret, std::fs::Permissions::from_mode(0o600))
            .unwrap();
        let sub = PathBuf::from(&root).join("sub");
        std::fs::create_dir(&sub).unwrap();
        std::fs::set_permissions(&sub, std::fs::Permissions::from_mode(0))
            .unwrap();
        if std::fs::read_dir(&sub).is_err() {
            let err = scan_bundle(&root).unwrap_err();
            assert!(err.contains("okf: scan bundle"), "{err}");
        }
        std::fs::set_permissions(&sub, std::fs::Permissions::from_mode(0o755))
            .unwrap();
        let err = scan_bundle(&format!("{root}/missing")).unwrap_err();
        assert!(err.contains("okf: open bundle root"), "{err}");
    }

    // The bundle root is the bundle however it was named: "." from inside it, or a directory whose
    // own name starts with a dot. Only dot-paths under the root are left out. The walk reads the
    // working directory, so the test holds the one lock of the module and puts it back.
    static CWD: Mutex<()> = Mutex::new(());

    #[test]
    fn the_root_itself() {
        let _held = CWD.lock().unwrap_or_else(|e| e.into_inner());
        let (inner, _guard) = write_bundle(&[
            ("a.md", FM_TYPE_X_DOC),
            (".obsidian/x.md", FM_TYPE_X_DOC),
        ]);
        let saved = std::env::current_dir().unwrap();
        std::env::set_current_dir(&inner).unwrap();
        let got = scan_bundle(".");
        std::env::set_current_dir(saved).unwrap();
        assert_eq!(
            concept_ids(&got.unwrap()),
            ["a"],
            "the files under the working directory"
        );

        let dotted = PathBuf::from(&inner).with_file_name(".bundle");
        std::fs::create_dir_all(&dotted).unwrap();
        std::fs::write(dotted.join("b.md"), FM_TYPE_X_DOC).unwrap();
        let b = scan_bundle(dotted.to_str().unwrap()).unwrap();
        assert_eq!(
            concept_ids(&b),
            ["b"],
            "a dot-name of the root itself is not a dot-path inside it"
        );
    }

    #[test]
    fn a_lenient_scan_collects_what_it_cannot_read() {
        let (root, _guard) = write_bundle(&[
            ("a.md", FM_TYPE_X_DOC),
            ("bad.md", FM_BAD_TYPE),
        ]);
        assert!(scan_bundle(&root).is_err(), "a strict scan fails on the first");
        let b = scan_bundle_with(&root, ScanBundleOptions { lenient: true }).unwrap();
        assert_eq!(concept_ids(&b), ["a"]);
        assert_eq!(b.file_errors.len(), 1);
        assert_eq!(b.file_errors[0].path, "bad.md");
        assert!(b.file_errors[0].err.contains("bad.md"));
    }

    #[test]
    fn go_s_path_dir() {
        assert_eq!(path_dir("a.md"), ".");
        assert_eq!(path_dir("services/chat.md"), "services");
        assert_eq!(path_dir("services/deep/run.md"), "services/deep");
    }
}
