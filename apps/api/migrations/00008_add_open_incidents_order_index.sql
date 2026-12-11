-- +goose Up
CREATE INDEX incidents_open_order_idx
    ON monitoring.incidents (opened_at DESC, id DESC)
    WHERE resolved_at IS NULL;

-- +goose Down
DROP INDEX monitoring.incidents_open_order_idx;
