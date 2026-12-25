//! Deterministic trading engine for Token Trading Trail.
//!
//! This crate mirrors the TypeScript rules in `src/lib/trading/`:
//! moving averages, RSI, two strategies, and a long-only backtest with fees
//! and a stop loss. It uses no I/O except JSON parsing, so a server or a CLI
//! can call it directly.

use serde::{Deserialize, Serialize};

#[derive(Debug, Clone, Deserialize, Serialize, PartialEq)]
pub struct Candle {
    pub t: i64,
    pub o: f64,
    pub h: f64,
    pub l: f64,
    pub c: f64,
    pub v: f64,
}

#[derive(Debug, Clone, Copy, PartialEq, Eq)]
pub enum Strategy {
    MaCross,
    RsiRevert,
}

impl Strategy {
    pub fn parse(name: &str) -> Option<Strategy> {
        match name {
            "ma_cross" => Some(Strategy::MaCross),
            "rsi_revert" => Some(Strategy::RsiRevert),
            _ => None,
        }
    }
}

#[derive(Debug, Clone, Copy)]
pub struct Params {
    pub fast: usize,
    pub slow: usize,
    pub rsi_period: usize,
    pub rsi_low: f64,
    pub rsi_high: f64,
}

impl Default for Params {
    fn default() -> Self {
        Params {
            fast: 10,
            slow: 30,
            rsi_period: 14,
            rsi_low: 30.0,
            rsi_high: 70.0,
        }
    }
}

#[derive(Debug, Clone, Copy)]
pub struct BacktestOptions {
    pub capital: f64,
    pub stop_pct: f64,
    pub fee: f64,
}

impl Default for BacktestOptions {
    fn default() -> Self {
        BacktestOptions {
            capital: 10_000.0,
            stop_pct: 0.02,
            fee: 0.001,
        }
    }
}

#[derive(Debug, Clone, Serialize, PartialEq)]
pub struct Trade {
    #[serde(rename = "entryT")]
    pub entry_t: i64,
    #[serde(rename = "exitT")]
    pub exit_t: i64,
    pub entry: f64,
    pub exit: f64,
    pub pnl: f64,
    pub r: f64,
}

#[derive(Debug, Clone, Serialize, PartialEq)]
pub struct Kpis {
    pub trades: usize,
    #[serde(rename = "winRate")]
    pub win_rate: f64,
    #[serde(rename = "profitFactor")]
    pub profit_factor: f64,
    #[serde(rename = "maxDrawdown")]
    pub max_drawdown: f64,
    #[serde(rename = "expectancyR")]
    pub expectancy_r: f64,
    #[serde(rename = "totalReturn")]
    pub total_return: f64,
    #[serde(rename = "finalEquity")]
    pub final_equity: f64,
}

#[derive(Debug, Clone, Serialize, PartialEq)]
pub struct BacktestResult {
    pub trades: Vec<Trade>,
    pub kpis: Kpis,
}

/// Simple moving average. The first `n - 1` values are `None`.
pub fn sma(values: &[f64], n: usize) -> Vec<Option<f64>> {
    let mut out = Vec::with_capacity(values.len());
    let mut sum = 0.0;
    for (i, x) in values.iter().enumerate() {
        sum += x;
        if i >= n {
            sum -= values[i - n];
        }
        out.push(if n > 0 && i + 1 >= n {
            Some(sum / n as f64)
        } else {
            None
        });
    }
    out
}

/// Wilder's RSI. Values before index `n` are `None`.
pub fn rsi(values: &[f64], n: usize) -> Vec<Option<f64>> {
    let mut out = vec![None; values.len()];
    if n == 0 {
        return out;
    }
    let mut gain = 0.0;
    let mut loss = 0.0;
    for i in 1..values.len() {
        let delta = values[i] - values[i - 1];
        let up = delta.max(0.0);
        let down = (-delta).max(0.0);
        if i <= n {
            gain += up / n as f64;
            loss += down / n as f64;
        } else {
            gain = (gain * (n as f64 - 1.0) + up) / n as f64;
            loss = (loss * (n as f64 - 1.0) + down) / n as f64;
        }
        if i >= n {
            out[i] = Some(if loss == 0.0 {
                100.0
            } else {
                100.0 - 100.0 / (1.0 + gain / loss)
            });
        }
    }
    out
}

/// Signal per candle: 1 = enter long, -1 = exit, 0 = hold.
pub fn signals(candles: &[Candle], strategy: Strategy, p: &Params) -> Vec<i8> {
    let close: Vec<f64> = candles.iter().map(|c| c.c).collect();
    match strategy {
        Strategy::MaCross => {
            let fast = sma(&close, p.fast);
            let slow = sma(&close, p.slow);
            (0..close.len())
                .map(|i| {
                    if i == 0 {
                        return 0;
                    }
                    match (fast[i], slow[i], fast[i - 1], slow[i - 1]) {
                        (Some(a), Some(b), Some(pa), Some(pb)) => {
                            if pa <= pb && a > b {
                                1
                            } else if pa >= pb && a < b {
                                -1
                            } else {
                                0
                            }
                        }
                        _ => 0,
                    }
                })
                .collect()
        }
        Strategy::RsiRevert => rsi(&close, p.rsi_period)
            .iter()
            .map(|r| match r {
                Some(x) if *x < p.rsi_low => 1,
                Some(x) if *x > p.rsi_high => -1,
                _ => 0,
            })
            .collect(),
    }
}

/// Long-only backtest. `stop_pct` sets 1R; `fee` is charged on each side.
pub fn backtest(candles: &[Candle], strategy: Strategy, p: &Params, opts: &BacktestOptions) -> BacktestResult {
    let sig = signals(candles, strategy, p);
    let mut cash = opts.capital;
    let mut qty = 0.0;
    let mut entry = 0.0;
    let mut entry_t = 0;
    let mut peak = opts.capital;
    let mut max_dd: f64 = 0.0;
    let mut trades: Vec<Trade> = Vec::new();

    let close_position = |i: usize, px: f64, entry: f64, entry_t: i64,
                          trades: &mut Vec<Trade>, cash: &mut f64, qty: &mut f64| {
        let gross = *qty * px * (1.0 - opts.fee);
        let cost = *qty * entry * (1.0 + opts.fee);
        trades.push(Trade {
            entry_t,
            exit_t: candles[i].t,
            entry,
            exit: px,
            pnl: gross - cost,
            r: (px - entry) / (entry * opts.stop_pct),
        });
        *cash += gross;
        *qty = 0.0;
    };

    for i in 0..candles.len() {
        let px = candles[i].c;
        if qty > 0.0 {
            let stop = entry * (1.0 - opts.stop_pct);
            if candles[i].l <= stop {
                close_position(i, stop, entry, entry_t, &mut trades, &mut cash, &mut qty);
            } else if sig[i] == -1 {
                close_position(i, px, entry, entry_t, &mut trades, &mut cash, &mut qty);
            }
        } else if sig[i] == 1 {
            qty = cash / (px * (1.0 + opts.fee));
            entry = px;
            entry_t = candles[i].t;
            cash = 0.0;
        }
        let equity = cash + qty * px;
        peak = peak.max(equity);
        if peak > 0.0 {
            max_dd = max_dd.max((peak - equity) / peak);
        }
    }
    if qty > 0.0 && !candles.is_empty() {
        let last = candles.len() - 1;
        let px = candles[last].c;
        close_position(last, px, entry, entry_t, &mut trades, &mut cash, &mut qty);
    }
    let final_equity = cash + qty * candles.last().map(|c| c.c).unwrap_or(0.0);
    BacktestResult {
        kpis: compute_kpis(&trades, max_dd, opts.capital, final_equity),
        trades,
    }
}

pub fn compute_kpis(trades: &[Trade], max_drawdown: f64, start: f64, end: f64) -> Kpis {
    let wins: Vec<&Trade> = trades.iter().filter(|t| t.pnl > 0.0).collect();
    let gross_win: f64 = wins.iter().map(|t| t.pnl).sum();
    let gross_loss: f64 = -trades.iter().filter(|t| t.pnl <= 0.0).map(|t| t.pnl).sum::<f64>();
    let profit_factor = if gross_loss == 0.0 {
        if gross_win > 0.0 { f64::INFINITY } else { 0.0 }
    } else {
        gross_win / gross_loss
    };
    Kpis {
        trades: trades.len(),
        win_rate: if trades.is_empty() { 0.0 } else { wins.len() as f64 / trades.len() as f64 },
        profit_factor,
        max_drawdown,
        expectancy_r: if trades.is_empty() {
            0.0
        } else {
            trades.iter().map(|t| t.r).sum::<f64>() / trades.len() as f64
        },
        total_return: if start == 0.0 { 0.0 } else { (end - start) / start },
        final_equity: end,
    }
}

#[cfg(test)]
mod tests {
    use super::*;

    fn candles_from_closes(closes: &[f64]) -> Vec<Candle> {
        closes
            .iter()
            .enumerate()
            .map(|(i, c)| Candle { t: i as i64 * 60_000, o: *c, h: *c, l: *c, c: *c, v: 1.0 })
            .collect()
    }

    #[test]
    fn sma_basic() {
        let out = sma(&[1.0, 2.0, 3.0, 4.0], 2);
        assert_eq!(out, vec![None, Some(1.5), Some(2.5), Some(3.5)]);
    }

    #[test]
    fn rsi_all_gains_is_100() {
        let prices: Vec<f64> = (1..=20).map(|x| x as f64).collect();
        let out = rsi(&prices, 14);
        assert_eq!(out[14], Some(100.0));
    }

    #[test]
    fn rsi_all_losses_is_zero() {
        let prices: Vec<f64> = (1..=20).rev().map(|x| x as f64).collect();
        let out = rsi(&prices, 14);
        assert_eq!(out[14], Some(0.0));
    }

    /// Enough candles for the slow SMA, then down, up, down trends that
    /// each force a fast/slow crossover.
    fn wave_candles() -> Vec<Candle> {
        let mut closes: Vec<f64> = (0..40).map(|i| 100.0 + i as f64).collect();
        closes.extend((0..30).map(|i| 140.0 - i as f64 * 2.0));
        closes.extend((0..30).map(|i| 80.0 + i as f64 * 2.0));
        closes.extend((0..30).map(|i| 140.0 - i as f64 * 2.0));
        candles_from_closes(&closes)
    }

    #[test]
    fn ma_cross_generates_entry_and_exit() {
        let candles = wave_candles();
        let sig = signals(&candles, Strategy::MaCross, &Params::default());
        assert!(sig.contains(&1));
        assert!(sig.contains(&-1));
    }

    #[test]
    fn backtest_produces_trades_with_kpis() {
        let candles = wave_candles();
        let result = backtest(&candles, Strategy::MaCross, &Params::default(), &BacktestOptions::default());
        assert!(!result.trades.is_empty());
        assert_eq!(result.kpis.trades, result.trades.len());
        assert!(result.kpis.max_drawdown >= 0.0);
        assert!(result.kpis.final_equity > 0.0);
        for trade in &result.trades {
            assert!(trade.exit_t >= trade.entry_t);
        }
    }

    #[test]
    fn backtest_is_deterministic() {
        let candles = candles_from_closes(&[10.0, 11.0, 9.0, 12.0, 13.0, 8.0, 14.0, 15.0]);
        let a = backtest(&candles, Strategy::RsiRevert, &Params::default(), &BacktestOptions::default());
        let b = backtest(&candles, Strategy::RsiRevert, &Params::default(), &BacktestOptions::default());
        assert_eq!(a, b);
    }

    #[test]
    fn empty_input_is_safe() {
        let result = backtest(&[], Strategy::MaCross, &Params::default(), &BacktestOptions::default());
        assert_eq!(result.kpis.trades, 0);
        assert_eq!(result.kpis.total_return, 0.0);
    }

    #[test]
    fn parses_strategy_name() {
        assert_eq!(Strategy::parse("ma_cross"), Some(Strategy::MaCross));
        assert_eq!(Strategy::parse("rsi_revert"), Some(Strategy::RsiRevert));
        assert_eq!(Strategy::parse("nope"), None);
    }
}
