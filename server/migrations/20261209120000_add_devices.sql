-- +goose Up
-- devices assigns each sensor unit to a room. Incoming measurements only carry
-- the device_id; the server looks up the room here when storing them.
CREATE TABLE devices (
    device_id   TEXT        PRIMARY KEY,
    room        TEXT        NOT NULL,
    created_at  TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- +goose Down
DROP TABLE IF EXISTS devices;
