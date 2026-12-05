-- +goose Up

-- Workspaces (ONE_MAYKA_PLAN.md, Decision 3): a layer above projects with its
-- own chats, notes and say. In the code a workspace is a group (grp_…),
-- because "workspace" already names an agent's checkout. Its chats live in
-- its conversation scope; its say's level lives here.
CREATE TABLE groups (
    id TEXT NOT NULL PRIMARY KEY CHECK (id GLOB 'grp_*'),
    name TEXT NOT NULL CHECK (length(trim(name)) > 0),
    assistant_mode TEXT NOT NULL DEFAULT 'assists'
        CHECK (assistant_mode IN ('builds', 'assists')),
    created_at TEXT NOT NULL CHECK (length(created_at) > 0),
    updated_at TEXT NOT NULL CHECK (length(updated_at) > 0)
) STRICT;

-- A project belongs to at most one group. Deleting a group moves its
-- projects out.
ALTER TABLE projects ADD COLUMN group_id TEXT REFERENCES groups(id) ON DELETE SET NULL;

CREATE INDEX idx_projects_group ON projects(group_id) WHERE group_id IS NOT NULL;

-- A project's say level may be unset (NULL): it follows its workspace's,
-- and outside a workspace it is Ask first. SQLite cannot relax NOT NULL in
-- place, so the column is replaced by a nullable one that keeps every
-- project's level.
ALTER TABLE projects ADD COLUMN assistant_mode_set TEXT
    CHECK (assistant_mode_set IS NULL OR assistant_mode_set IN ('builds', 'assists'));
UPDATE projects SET assistant_mode_set = assistant_mode;
ALTER TABLE projects DROP COLUMN assistant_mode;
ALTER TABLE projects RENAME COLUMN assistant_mode_set TO assistant_mode;
