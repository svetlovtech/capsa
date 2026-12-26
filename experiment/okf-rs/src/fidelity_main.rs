//! The Rust side of the fidelity job: the same facts of the same directories as the Go program
//! (`experiment/okf-rs/fidelity/main.go`) prints, in the same form, for the job to set against each other.
//!
//! Usage: `fidelity [-now RFC3339] DIR...` — a directory is a bundle, or a directory of fuzz corpora by the
//! name `fuzz`.

use std::process::ExitCode;

fn main() -> ExitCode {
    let mut now = okf_rs::FIXED_NOW.to_string();
    let mut dirs: Vec<String> = Vec::new();
    let mut args = std::env::args().skip(1);
    while let Some(arg) = args.next() {
        if arg == "-now" {
            now = args.next().unwrap_or_default();
        } else {
            dirs.push(arg);
        }
    }
    if dirs.is_empty() {
        eprintln!("usage: fidelity [-now RFC3339] DIR...");
        return ExitCode::from(2);
    }
    let mut out = String::new();
    for dir in &dirs {
        if let Err(err) = okf_rs::fidelity::dump(&mut out, dir, &now) {
            eprintln!("fidelity: {err}");
            return ExitCode::FAILURE;
        }
    }
    print!("{out}");
    ExitCode::SUCCESS
}
