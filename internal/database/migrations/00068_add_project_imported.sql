-- +goose Up

-- Whether the project arrived with code already written: imported from a
-- folder or a link, or installed from the Marketplace. Its work graph then
-- starts from a "Before Commitarium" card.
ALTER TABLE projects ADD COLUMN imported INTEGER NOT NULL DEFAULT 0;

-- +goose Down

ALTER TABLE projects DROP COLUMN imported;
