-- +goose Up
DROP INDEX monitoring.check_runs_latest_terminal_idx;

CREATE INDEX check_runs_latest_terminal_idx
    ON monitoring.check_runs (monitor_id, completed_at DESC, id DESC)
    WHERE completed_at IS NOT NULL;

CREATE INDEX check_runs_pending_deadline_idx
    ON monitoring.check_runs (deadline_at)
    WHERE completed_at IS NULL;

CREATE INDEX incidents_opened_by_check_idx
    ON monitoring.incidents (opened_by_check_id)
    WHERE opened_by_check_id IS NOT NULL;

CREATE INDEX incidents_resolved_by_check_idx
    ON monitoring.incidents (resolved_by_check_id)
    WHERE resolved_by_check_id IS NOT NULL;

-- +goose Down
DROP INDEX monitoring.check_runs_latest_terminal_idx;
DROP INDEX monitoring.check_runs_pending_deadline_idx;
DROP INDEX monitoring.incidents_opened_by_check_idx;
DROP INDEX monitoring.incidents_resolved_by_check_idx;

CREATE INDEX check_runs_latest_terminal_idx
    ON monitoring.check_runs (monitor_id, completed_at DESC)
    WHERE completed_at IS NOT NULL;
