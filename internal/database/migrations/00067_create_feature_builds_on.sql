-- +goose Up

-- What a work order builds on (TECH_TREE_PLAN.md, T1): Mayka's entries,
-- work order IDs or titles of her other actions, resolved against the
-- project's work orders when read. The Work graph draws a work order under
-- what it builds on.
CREATE TABLE feature_builds_on (
    feature_id TEXT NOT NULL PRIMARY KEY REFERENCES features(id) ON DELETE CASCADE,
    entries_json TEXT NOT NULL CHECK (json_valid(entries_json)),
    updated_at TEXT NOT NULL CHECK (length(updated_at) > 0)
) STRICT;

-- +goose Down
DROP TABLE feature_builds_on;
