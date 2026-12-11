-- +goose Up
ALTER TABLE monitoring.monitors
    ADD CONSTRAINT monitors_target_url_max_length
    CHECK (octet_length(target_url) <= 8192);

-- +goose Down
ALTER TABLE monitoring.monitors
    DROP CONSTRAINT monitors_target_url_max_length;
