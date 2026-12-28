-- One row per server instance, keyed by hostname, so any replica can report the
-- repository cache of all of them and ask each one to purge its own. A replica counts
-- as running while last_seen_at is recent; the usage columns are NULL when it could
-- not read its cache volume.
CREATE TABLE IF NOT EXISTS replicas (
    name               TEXT PRIMARY KEY,
    last_seen_at       TIMESTAMPTZ NOT NULL,
    total_bytes        BIGINT,
    used_bytes         BIGINT,
    available_bytes    BIGINT,
    repos              INT,
    purge_requested_at TIMESTAMPTZ,
    purge_finished_at  TIMESTAMPTZ,
    purge_removed      INT NOT NULL DEFAULT 0,
    purge_failed       BOOLEAN NOT NULL DEFAULT false
);
