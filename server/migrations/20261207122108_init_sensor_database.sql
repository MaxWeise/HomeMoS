-- +goose Up
CREATE EXTENSION IF NOT EXISTS timescaledb;

CREATE TABLE measurements (
    device_id    TEXT             NOT NULL,
    room         TEXT             NOT NULL,                -- Raum zum Messzeitpunkt (Historie)
    measured_at  TIMESTAMPTZ      NOT NULL,                -- Zeitstempel vom Gerät
    received_at  TIMESTAMPTZ      NOT NULL DEFAULT now(),  -- Zeitstempel vom Server
    temperature  DOUBLE PRECISION,                         -- °C
    humidity     DOUBLE PRECISION,                         -- % rF
    co2          INTEGER,                                  -- ppm

    CONSTRAINT measurements_pkey PRIMARY KEY (device_id, measured_at),
    CONSTRAINT measurements_measured_at_plausible CHECK (measured_at > '2025-01-01T00:00:00Z')
);

SELECT create_hypertable(
    'measurements',
    by_range('measured_at', INTERVAL '1 month')
);

CREATE INDEX idx_measurements_room_time
    ON measurements (room, measured_at DESC);

-- +goose Down
DROP TABLE IF EXISTS measurements;
