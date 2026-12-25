# Token Trading Trail

[![CI](https://github.com/NatwarUpadhyay/token-trading-trail/actions/workflows/ci.yml/badge.svg)](https://github.com/NatwarUpadhyay/token-trading-trail/actions/workflows/ci.yml)
[![License: MIT](https://img.shields.io/badge/License-MIT-yellow.svg)](LICENSE)
[![TypeScript](https://img.shields.io/badge/TypeScript-5-3178C6?logo=typescript&logoColor=white)](src/lib/trading)
[![Rust](https://img.shields.io/badge/Rust-engine-000000?logo=rust&logoColor=white)](crates/engine)
[![Go](https://img.shields.io/badge/Go-collector-00ADD8?logo=go&logoColor=white)](services/collector)

**A paper-trading terminal for crypto strategies.** Live Binance prices, two
strategies, a backtester, a paper account with hard risk limits, and a locked
two-gate path toward live trading.

> **Paper only.** No real orders are placed anywhere. The paper account lives in
> your browser storage and starts with $10,000 of fake cash. This is not
> financial advice.

## Screens

| Page | What it does |
| --- | --- |
| **Markets** | Prices for BTC, ETH, SOL, BNB, a chart with moving averages, an RSI panel, and the current signal per strategy. |
| **Backtest** | Runs a strategy on real candles and reports return, win rate, profit factor, max drawdown and expectancy, with an equity curve. |
| **Paper Trading** | Order ticket, positions with live P&L and stop losses, fill ledger. |
| **Risk & Live** | The limits every order must pass, a kill switch, and the two-gate "go live" panel. |
| **Roadmap** | Phase 1 demo, phase 2 exchange testnet, phase 3 live at small size. |

## Architecture

```mermaid
flowchart LR
  subgraph Browser
    UI[React pages] --> TS[src/lib/trading:\nrisk, indicators, strategies, backtest, paper]
  end
  subgraph Services
    COL[Go collector\nservices/collector] -->|cache| R[(Redis)]
    COL -->|store| PG[(PostgreSQL /\nTimescaleDB)]
    COL -->|public klines| BIN[(Binance data API)]
  end
  TS -. optional candles .-> COL
  subgraph Engine
    RS[Rust engine\ncrates/engine] --> |CLI: backtest from JSON| REPORT[KPIs + trades JSON]
  end
```

Two copies of the trading rules exist on purpose:

- `src/lib/trading/*.ts` runs in the browser for instant feedback.
- `crates/engine` is the same indicators, signals and backtest in Rust. It is
  deterministic and runs from the command line on server data.

Default parameters are the same in both (fast 10, slow 30, RSI 14, 30/70,
0.1% fee per side, 2% stop). The TypeScript code is the source of truth.

## Run the web app

```bash
git clone https://github.com/NatwarUpadhyay/token-trading-trail.git
cd token-trading-trail
bun install      # or: npm i
bun run dev      # or: npm run dev
```

Open the URL the dev server prints. No API keys are needed. Market data comes
from Binance's public endpoint.

Tests and build:

```bash
bun run test     # 7 tests: risk layer + routing
bun run build
```

## Rust backtest engine

```bash
cd crates/engine
cargo test
# candles.json is a JSON array: [{"t":1700000000000,"o":1,"h":1,"l":1,"c":1,"v":1}, ...]
cargo run --release -- backtest --strategy rsi_revert < candles.json
```

Options: `--fast`, `--slow`, `--rsi-period`, `--rsi-low`, `--rsi-high`,
`--capital`, `--stop-pct`, `--fee`, `--file PATH`. The output is JSON with
`kpis` and `trades`. It reads stdin when `--file` is absent.

## Go collector

The collector fetches Binance candles, caches them in Redis for 30 seconds,
stores them in PostgreSQL, and serves them for other clients.

```bash
cd services/collector
go test ./...
REDIS_URL=redis://localhost:6379/0 \
DATABASE_URL=postgres://ttt:ttt@localhost:5432/ttt?sslmode=disable \
go run .
curl "http://localhost:8080/candles?symbol=BTCUSDT&interval=1h&limit=200"
```

| Variable | Default | Purpose |
| --- | --- | --- |
| `PORT` | `8080` | HTTP port |
| `REDIS_URL` | none | Cache; falls back to in-memory when missing or down |
| `DATABASE_URL` | none | PostgreSQL store; off when missing |
| `SYMBOLS` | `BTCUSDT,ETHUSDT,SOLUSDT,BNBUSDT` | Allowed symbols |
| `BINANCE_BASE` | `https://data-api.binance.vision/api/v3` | Upstream klines endpoint |

Endpoints: `GET /healthz`, `GET /candles?symbol=&interval=&limit=` (intervals
`15m`, `1h`, `4h`, `1d`; limit 1-1000).

With TimescaleDB, run `services/collector/migrations/001_candles.sql` once to
turn the table into a hypertable.

## Full stack with Docker Compose

```bash
docker compose up --build
```

This starts web (port 3000), collector (8080), Redis and TimescaleDB. The
collector does not need Redis or Postgres to run; it falls back and reports
that on `/healthz`.

## Deploy the collector on Azure

```bash
az group create -n rg-ttt -l westeurope
az deployment group create -g rg-ttt -f infra/bicep/main.bicep \
  -p collectorImage=ghcr.io/<you>/ttt-collector:latest \
     postgresAdminPassword='<strong-password>'
```

The Bicep template creates a Container Apps environment, the collector app,
Azure Cache for Redis, PostgreSQL Flexible Server, and Log Analytics. The web
front end is static and can be hosted on any static host.

## Rules this project follows

- **Every order passes the risk layer.** `checkOrder()` checks size, daily
  loss, drawdown, position count, cooldown and the kill switch.
- **No AI call may place an order.** AI is advisory only.
- **Exchange keys stay in server secrets.** They never go in this repository.
- **Live trading needs two gates:** the server dry-run flag is off, and the
  user types `I UNDERSTAND THIS USES REAL FUNDS`.

## Roadmap

See [`roadmap.md`](roadmap.md). Highlights:

- Phase 1 (done here): live prices, strategies, backtester, paper account, risk
  layer, Go collector with Redis/Postgres, Rust backtest engine.
- Phase 2: exchange testnet keys, order sync, alerts, AI review queue.
- Phase 3: two-gate live switch at small size, daily reports, auto kill switch.
- Next: wire the web Backtest page to the Rust engine via WASM or the
  collector, and save paper accounts server-side.

## License

MIT. See [LICENSE](LICENSE).
