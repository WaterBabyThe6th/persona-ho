CREATE TABLE IF NOT EXISTS agent_skills (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    content TEXT NOT NULL DEFAULT '',
    tags JSONB NOT NULL DEFAULT '[]'::jsonb,
    source TEXT NOT NULL DEFAULT 'managed',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (jsonb_typeof(tags) = 'array')
);

CREATE TABLE IF NOT EXISTS agent_masks (
    id TEXT PRIMARY KEY,
    name TEXT NOT NULL,
    description TEXT NOT NULL DEFAULT '',
    icon TEXT NOT NULL DEFAULT '',
    color TEXT NOT NULL DEFAULT '',
    launcher TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL DEFAULT '',
    effort TEXT NOT NULL DEFAULT '',
    permission_mode TEXT NOT NULL DEFAULT '',
    readonly BOOLEAN NOT NULL DEFAULT FALSE,
    skills JSONB NOT NULL DEFAULT '[]'::jsonb,
    plugins JSONB NOT NULL DEFAULT '[]'::jsonb,
    system_prompt TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (jsonb_typeof(skills) = 'array'),
    CHECK (jsonb_typeof(plugins) = 'array')
);

ALTER TABLE todo_agents
    ADD COLUMN IF NOT EXISTS mask_id TEXT NOT NULL DEFAULT '',
    ADD COLUMN IF NOT EXISTS mask_name TEXT NOT NULL DEFAULT '';

CREATE TABLE IF NOT EXISTS session_masks (
    machine_id TEXT NOT NULL,
    session_id TEXT NOT NULL,
    mask_id TEXT NOT NULL DEFAULT '',
    mask_name TEXT NOT NULL DEFAULT '',
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (machine_id, session_id)
);

CREATE INDEX IF NOT EXISTS session_masks_updated_idx ON session_masks (updated_at DESC);
