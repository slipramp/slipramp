-- +goose Up
CREATE TABLE health_observations (
    repository_id uuid NOT NULL REFERENCES repositories (id),
    health_name text NOT NULL CHECK (health_name <> ''),
    metric_name text NOT NULL CHECK (metric_name <> ''),
    catalog_revision_id uuid NOT NULL REFERENCES catalog_revisions (id),
    definition_digest text NOT NULL CHECK (definition_digest ~ '^[0-9a-f]{64}$'),
    evaluated_at timestamptz NOT NULL,
    valid_until timestamptz NOT NULL CHECK (valid_until > evaluated_at),
    value double precision CHECK (value > '-Infinity'::float8 AND value < 'Infinity'::float8),
    diagnostic text CHECK (length(diagnostic) BETWEEN 1 AND 256),
    CHECK ((value IS NULL) <> (diagnostic IS NULL)),
    PRIMARY KEY (repository_id, health_name, metric_name)
);

-- +goose Down
DROP TABLE health_observations;
