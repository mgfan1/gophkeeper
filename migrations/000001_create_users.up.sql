BEGIN;

CREATE TABLE users (
    id         uuid        PRIMARY KEY,
    login      text        NOT NULL UNIQUE CHECK (login ~ '^[a-z0-9._-]{3,64}$'),
    auth_hash  bytea       NOT NULL,
    created_at timestamptz NOT NULL
);

COMMIT;
