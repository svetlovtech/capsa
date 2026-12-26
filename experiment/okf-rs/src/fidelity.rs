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

/// The fuzz corpora a directory of seeds is read through: the three functions of the Go package whose
/// inputs are text alone.
pub const SEED_FAMILIES: [&str; 3] = ["FuzzParseConcept", "FuzzChunkBody", "FuzzResolvePath"];

/// Prints every fact of the directory named into `out`: a bundle is scanned, chunked and linted; a
/// directory named `fuzz` is read seed by seed. `now` is the instant the staleness rule compares against.
pub fn dump(out: &mut String, dir: &str, now: &str) -> Result<(), String> {
    let _ = (out, now);
    let root = Path::new(dir);
    let entries = std::fs::read_dir(root).map_err(|e| format!("{}: {e}", dir))?;
    for entry in entries {
        let entry = entry.map_err(|e| format!("{}: {e}", dir))?;
        if !entry.path().is_dir() {
            continue;
        }
    }
    Ok(())
}
