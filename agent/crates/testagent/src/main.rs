//! Test-Agent für DaemonicaRMM.
//!
//! Phase 1 / M1: nur Gerüst. Enrollment, Zertifikate und Heartbeat folgen in
//! M7 (docs/product/PHASE1_PLAN.md). Der Test-Agent ist kein Produkt-Agent.

use std::process::ExitCode;

const USAGE: &str = "daemonica-testagent – Test-Agent (Gerüst)\n\n\
Aufruf:\n  daemonica-testagent --version\n  daemonica-testagent --help\n";

/// Ergebnis der Argumentauswertung.
#[derive(Debug, PartialEq, Eq)]
enum Command {
    Help,
    Version,
    Unknown(String),
}

fn parse<I: IntoIterator<Item = String>>(args: I) -> Command {
    let mut it = args.into_iter();
    match it.next().as_deref() {
        None | Some("--help" | "-h") => Command::Help,
        Some("--version" | "-V") => Command::Version,
        Some(other) => Command::Unknown(other.to_owned()),
    }
}

fn main() -> ExitCode {
    match parse(std::env::args().skip(1)) {
        Command::Help => {
            print!("{USAGE}");
            ExitCode::SUCCESS
        }
        Command::Version => {
            println!("daemonica-testagent {}", env!("CARGO_PKG_VERSION"));
            ExitCode::SUCCESS
        }
        Command::Unknown(arg) => {
            eprintln!("Unbekanntes Argument: {arg}\n\n{USAGE}");
            ExitCode::from(2)
        }
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn args(v: &[&str]) -> Vec<String> {
        v.iter().map(|s| (*s).to_owned()).collect()
    }

    #[test]
    fn ohne_argumente_hilfe() {
        assert_eq!(parse(args(&[])), Command::Help);
    }

    #[test]
    fn version() {
        assert_eq!(parse(args(&["--version"])), Command::Version);
        assert_eq!(parse(args(&["-V"])), Command::Version);
    }

    #[test]
    fn unbekanntes_argument_wird_abgelehnt() {
        assert_eq!(
            parse(args(&["--enroll-ohne-pruefung"])),
            Command::Unknown("--enroll-ohne-pruefung".to_owned())
        );
    }
}
