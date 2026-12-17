BEGIN;

CREATE TABLE file_chunks (
    item_id uuid    NOT NULL REFERENCES items (id) ON DELETE CASCADE,
    seq     integer NOT NULL CHECK (seq >= 0),
    data    bytea   NOT NULL CHECK (octet_length(data) BETWEEN 16 AND 65552),
    PRIMARY KEY (item_id, seq)
);

COMMIT;
