BEGIN;

CREATE TABLE items (
    id         uuid        PRIMARY KEY,
    user_id    uuid        NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    type       smallint    NOT NULL CHECK (type BETWEEN 1 AND 5),
    data       bytea       NOT NULL CHECK (octet_length(data) BETWEEN 1 AND 65536),
    version    bigint      NOT NULL CHECK (version > 0),
    file_size  bigint      NOT NULL DEFAULT 0 CHECK (file_size >= 0),
    updated_at timestamptz NOT NULL
);

CREATE INDEX items_user_id_updated_at ON items (user_id, updated_at DESC, id);

COMMIT;
