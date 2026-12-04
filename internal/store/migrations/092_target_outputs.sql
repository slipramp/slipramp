-- +goose Up
CREATE TABLE target_outputs (
    target_id uuid NOT NULL REFERENCES targets (id),
    action_name text NOT NULL,
    output_name text NOT NULL,
    artifact_id uuid REFERENCES artifacts (id),
    PRIMARY KEY (target_id, action_name, output_name)
);

CREATE INDEX target_outputs_artifact ON target_outputs (artifact_id)
WHERE artifact_id IS NOT NULL;

-- +goose Down
DROP TABLE target_outputs;
