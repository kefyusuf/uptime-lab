-- +goose Up
CREATE TABLE monitoring.users (
    id uuid PRIMARY KEY,
    username text NOT NULL UNIQUE
        CHECK (username ~ '^[a-z0-9][a-z0-9._-]{2,63}$'),
    password_hash text NOT NULL,
    role text NOT NULL
        CHECK (role IN ('admin', 'operator', 'viewer')),
    disabled boolean NOT NULL DEFAULT false,
    created_at timestamptz NOT NULL
);

CREATE TABLE monitoring.sessions (
    token_hash text PRIMARY KEY
        CHECK (char_length(token_hash) = 64),
    user_id uuid NOT NULL
        REFERENCES monitoring.users(id) ON DELETE CASCADE,
    created_at timestamptz NOT NULL,
    expires_at timestamptz NOT NULL
);

CREATE INDEX sessions_user_idx
    ON monitoring.sessions (user_id);

CREATE INDEX sessions_expires_idx
    ON monitoring.sessions (expires_at);

-- +goose Down
DROP INDEX monitoring.sessions_expires_idx;
DROP INDEX monitoring.sessions_user_idx;
DROP TABLE monitoring.sessions;
DROP TABLE monitoring.users;
