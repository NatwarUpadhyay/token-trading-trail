-- Optional: run on TimescaleDB to turn candles into a hypertable.
-- The collector itself only needs the table (it creates it on start).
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
);

SELECT create_hypertable('candles', 'open_time', if_not_exists => TRUE);
