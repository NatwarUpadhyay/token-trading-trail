//! Command-line backtest runner.
//!
//! Reads a JSON array of candles from stdin (or --file) and prints a JSON
//! backtest result to stdout.
//!
//! Example:
//!   cargo run --release -- backtest --strategy ma_cross < candles.json

use std::env;
use std::fs;
use std::io::{self, Read};
use std::process::ExitCode;

use engine::{backtest, BacktestOptions, Candle, Params, Strategy};

fn flag(args: &[String], name: &str) -> Option<String> {
    args.iter()
        .position(|a| a == name)
        .and_then(|i| args.get(i + 1))
        .cloned()
}

fn main() -> ExitCode {
    let args: Vec<String> = env::args().skip(1).collect();
    if args.is_empty() || args[0] == "--help" || args[0] == "-h" {
        eprintln!(
            "engine backtest [--strategy ma_cross|rsi_revert] [--fast 10] [--slow 30]\n\
             \x20               [--rsi-period 14] [--rsi-low 30] [--rsi-high 70]\n\
             \x20               [--capital 10000] [--stop-pct 0.02] [--fee 0.001] [--file PATH]\n\
             Candles are read as a JSON array from stdin or --file.\n\
             Also: engine info"
        );
        return ExitCode::SUCCESS;
    }
    if args[0] == "info" {
        println!("{{\"name\":\"engine\",\"version\":\"{}\"}}", env!("CARGO_PKG_VERSION"));
        return ExitCode::SUCCESS;
    }
    if args[0] != "backtest" {
        eprintln!("unknown command: {}", args[0]);
        return ExitCode::from(2);
    }

    let strategy_name = flag(&args, "--strategy").unwrap_or_else(|| "ma_cross".to_string());
    let Some(strategy) = Strategy::parse(&strategy_name) else {
        eprintln!("unknown strategy: {strategy_name} (use ma_cross or rsi_revert)");
        return ExitCode::from(2);
    };
    let defaults = Params::default();
    let opts_default = BacktestOptions::default();
    let params = Params {
        fast: flag(&args, "--fast").and_then(|v| v.parse().ok()).unwrap_or(defaults.fast),
        slow: flag(&args, "--slow").and_then(|v| v.parse().ok()).unwrap_or(defaults.slow),
        rsi_period: flag(&args, "--rsi-period").and_then(|v| v.parse().ok()).unwrap_or(defaults.rsi_period),
        rsi_low: flag(&args, "--rsi-low").and_then(|v| v.parse().ok()).unwrap_or(defaults.rsi_low),
        rsi_high: flag(&args, "--rsi-high").and_then(|v| v.parse().ok()).unwrap_or(defaults.rsi_high),
    };
    let opts = BacktestOptions {
        capital: flag(&args, "--capital").and_then(|v| v.parse().ok()).unwrap_or(opts_default.capital),
        stop_pct: flag(&args, "--stop-pct").and_then(|v| v.parse().ok()).unwrap_or(opts_default.stop_pct),
        fee: flag(&args, "--fee").and_then(|v| v.parse().ok()).unwrap_or(opts_default.fee),
    };

    let raw = match flag(&args, "--file") {
        Some(path) => match fs::read_to_string(&path) {
            Ok(text) => text,
            Err(err) => {
                eprintln!("cannot read {path}: {err}");
                return ExitCode::from(1);
            }
        },
        None => {
            let mut buffer = String::new();
            if let Err(err) = io::stdin().read_to_string(&mut buffer) {
                eprintln!("cannot read stdin: {err}");
                return ExitCode::from(1);
            }
            buffer
        }
    };

    let candles: Vec<Candle> = match serde_json::from_str(&raw) {
        Ok(c) => c,
        Err(err) => {
            eprintln!("invalid candle JSON: {err}");
            return ExitCode::from(1);
        }
    };

    let result = backtest(&candles, strategy, &params, &opts);
    match serde_json::to_string_pretty(&result) {
        Ok(json) => {
            println!("{json}");
            ExitCode::SUCCESS
        }
        Err(err) => {
            eprintln!("cannot encode result: {err}");
            ExitCode::from(1)
        }
    }
}
