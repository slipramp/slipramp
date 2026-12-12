-- +goose Up
-- Only keys and flags are needed to validate and freeze inputs at Run creation.
ALTER TABLE artifacts ADD COLUMN output_sensitivity jsonb
    CHECK (output_sensitivity IS NULL OR
           (kind = 'output' AND sensitive AND jsonb_typeof(output_sensitivity) = 'object'));

CREATE TABLE target_output_sets (
    target_id uuid PRIMARY KEY REFERENCES targets (id),
    publishers text[] NOT NULL,
    artifact_id uuid REFERENCES artifacts (id)
);
CREATE UNIQUE INDEX target_output_sets_artifact ON target_output_sets (artifact_id)
    WHERE artifact_id IS NOT NULL;

-- +goose Down
DROP TABLE target_output_sets;
ALTER TABLE artifacts DROP COLUMN output_sensitivity;
