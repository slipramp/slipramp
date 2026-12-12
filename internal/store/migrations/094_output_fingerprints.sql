-- +goose Up
ALTER TABLE artifacts ADD COLUMN output_fingerprints jsonb
    CHECK (output_fingerprints IS NULL OR
           (output_sensitivity IS NOT NULL AND jsonb_typeof(output_fingerprints) = 'object'));

-- +goose Down
ALTER TABLE artifacts DROP COLUMN output_fingerprints;
