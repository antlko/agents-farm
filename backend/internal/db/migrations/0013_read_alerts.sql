-- +goose Up
-- Alerts the user marked as read. The id is a hash of what the alert is about (worker, problem, since),
-- so it stays read while the same problem persists and is unread again when it goes away and comes back.
CREATE TABLE read_alerts (
    id      text PRIMARY KEY,
    read_at timestamptz NOT NULL
);

-- +goose Down
DROP TABLE read_alerts;
