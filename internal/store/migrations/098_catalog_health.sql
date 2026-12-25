-- +goose Up
CREATE TABLE catalog_health (
    catalog_snapshot_id text NOT NULL REFERENCES catalog_snapshots (id),
    name text NOT NULL CHECK (name <> ''),
    source_path text NOT NULL CHECK (source_path <> ''),
    source_document integer NOT NULL CHECK (source_document > 0),
    definition jsonb NOT NULL CHECK (jsonb_typeof(definition->'spec') IS NOT DISTINCT FROM 'object'),
    definition_digest text NOT NULL CHECK (definition_digest ~ '^[0-9a-f]{64}$'),
    PRIMARY KEY (catalog_snapshot_id, name)
);

-- NULL is absent. An empty name records a malformed annotation without storing its contents.
ALTER TABLE promotion_stages ADD COLUMN health_name text
    CHECK (health_name = '' OR health_name ~ '^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$');

-- +goose Down
ALTER TABLE promotion_stages DROP COLUMN health_name;
DROP TABLE catalog_health;
