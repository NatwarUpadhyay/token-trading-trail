package main

import (
	"context"
	"database/sql"
	"log"

	_ "github.com/lib/pq"
)

// Store persists candles. A nil-safe noop is used when DATABASE_URL is absent.
type Store interface {
	SaveCandles(ctx context.Context, symbol, interval string, candles []Candle) error
}

type noopStore struct{}

func (noopStore) SaveCandles(context.Context, string, string, []Candle) error { return nil }

type PostgresStore struct {
	db *sql.DB
}

// Schema works on plain PostgreSQL and on TimescaleDB. The optional hypertable
// call is in migrations/001_candles.sql.
const createCandlesTable = `
CREATE TABLE IF NOT EXISTS candles (
  symbol     TEXT NOT NULL,
  interval   TEXT NOT NULL,
  open_time  BIGINT NOT NULL,
  open       DOUBLE PRECISION NOT NULL,
  high       DOUBLE PRECISION NOT NULL,
  low        DOUBLE PRECISION NOT NULL,
  close      DOUBLE PRECISION NOT NULL,
  volume     DOUBLE PRECISION NOT NULL,
  PRIMARY KEY (symbol, interval, open_time)
);`

func OpenPostgres(ctx context.Context, dsn string) (*PostgresStore, error) {
	db, err := sql.Open("postgres", dsn)
	if err != nil {
		return nil, err
	}
	if err := db.PingContext(ctx); err != nil {
		return nil, err
	}
	if _, err := db.ExecContext(ctx, createCandlesTable); err != nil {
		return nil, err
	}
	log.Println("postgres: candles table ready")
	return &PostgresStore{db: db}, nil
}

func (p *PostgresStore) SaveCandles(ctx context.Context, symbol, interval string, candles []Candle) error {
	if len(candles) == 0 {
		return nil
	}
	tx, err := p.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	stmt, err := tx.PrepareContext(ctx, `
INSERT INTO candles (symbol, interval, open_time, open, high, low, close, volume)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8)
ON CONFLICT (symbol, interval, open_time) DO UPDATE
SET open = EXCLUDED.open, high = EXCLUDED.high, low = EXCLUDED.low,
    close = EXCLUDED.close, volume = EXCLUDED.volume`)
	if err != nil {
		_ = tx.Rollback()
		return err
	}
	defer stmt.Close()
	for _, c := range candles {
		if _, err := stmt.ExecContext(ctx, symbol, interval, c.T, c.O, c.H, c.L, c.C, c.V); err != nil {
			_ = tx.Rollback()
			return err
		}
	}
	return tx.Commit()
}
