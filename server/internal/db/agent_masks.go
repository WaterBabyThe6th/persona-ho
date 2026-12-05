package db

import (
	"context"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

var (
	// ErrNotFound reports a missing agent skill, agent mask, or session mask row.
	ErrNotFound = errors.New("not found")
	// ErrConflict reports a duplicate primary key on create.
	ErrConflict = errors.New("already exists")
)

// AgentSkill is one managed reusable skill stored in Postgres (agent_skills).
type AgentSkill struct {
	ID          string    `json:"id"`
	Name        string    `json:"name"`
	Description string    `json:"description"`
	Content     string    `json:"content"`
	Tags        []string  `json:"tags"`
	Source      string    `json:"source"`
	CreatedAt   time.Time `json:"created_at"`
	UpdatedAt   time.Time `json:"updated_at"`
}

// AgentMask is one reusable Agent preset/persona stored in Postgres (agent_masks).
type AgentMask struct {
	ID             string    `json:"id"`
	Name           string    `json:"name"`
	Description    string    `json:"description"`
	Icon           string    `json:"icon"`
	Color          string    `json:"color"`
	Launcher       string    `json:"launcher"`
	Model          string    `json:"model"`
	Effort         string    `json:"effort"`
	PermissionMode string    `json:"permission_mode"`
	Readonly       bool      `json:"readonly"`
	Skills         []string  `json:"skills"`
	Plugins        []string  `json:"plugins"`
	SystemPrompt   string    `json:"system_prompt"`
	CreatedAt      time.Time `json:"created_at"`
	UpdatedAt      time.Time `json:"updated_at"`
}

// SessionMask records which agent mask a live session was started with (session_masks).
type SessionMask struct {
	MachineID string    `json:"machine_id"`
	SessionID string    `json:"session_id"`
	MaskID    string    `json:"mask_id"`
	MaskName  string    `json:"mask_name"`
	UpdatedAt time.Time `json:"updated_at"`
}

func isUniqueViolation(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

func marshalStringArray(items []string) ([]byte, error) {
	if items == nil {
		items = []string{}
	}
	return json.Marshal(items)
}

func unmarshalStringArray(raw []byte) ([]string, error) {
	if len(raw) == 0 {
		return []string{}, nil
	}
	var out []string
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, err
	}
	if out == nil {
		out = []string{}
	}
	return out, nil
}

// ListAgentSkills returns all managed agent skills ordered by updated_at DESC, id ASC.
func (d *DB) ListAgentSkills(ctx context.Context) ([]AgentSkill, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, name, description, content, tags, source, created_at, updated_at
		FROM agent_skills ORDER BY updated_at DESC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentSkill{}
	for rows.Next() {
		var s AgentSkill
		var tagsRaw []byte
		if err := rows.Scan(&s.ID, &s.Name, &s.Description, &s.Content, &tagsRaw, &s.Source, &s.CreatedAt, &s.UpdatedAt); err != nil {
			return nil, err
		}
		tags, err := unmarshalStringArray(tagsRaw)
		if err != nil {
			return nil, err
		}
		s.Tags = tags
		out = append(out, s)
	}
	return out, rows.Err()
}

// GetAgentSkill returns one managed agent skill by id, or ErrNotFound.
func (d *DB) GetAgentSkill(ctx context.Context, id string) (AgentSkill, error) {
	var s AgentSkill
	var tagsRaw []byte
	err := d.pool.QueryRow(ctx, `SELECT id, name, description, content, tags, source, created_at, updated_at
		FROM agent_skills WHERE id = $1`, id).
		Scan(&s.ID, &s.Name, &s.Description, &s.Content, &tagsRaw, &s.Source, &s.CreatedAt, &s.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AgentSkill{}, ErrNotFound
	}
	if err != nil {
		return AgentSkill{}, err
	}
	tags, err := unmarshalStringArray(tagsRaw)
	if err != nil {
		return AgentSkill{}, err
	}
	s.Tags = tags
	return s, nil
}

// CreateAgentSkill inserts a new managed agent skill, returning ErrConflict on duplicate id.
func (d *DB) CreateAgentSkill(ctx context.Context, s AgentSkill) (AgentSkill, error) {
	tagsRaw, err := marshalStringArray(s.Tags)
	if err != nil {
		return AgentSkill{}, err
	}
	now := time.Now().UTC()
	if s.CreatedAt.IsZero() {
		s.CreatedAt = now
	}
	if s.UpdatedAt.IsZero() {
		s.UpdatedAt = s.CreatedAt
	}
	if s.Source == "" {
		s.Source = "managed"
	}
	var out AgentSkill
	var outTags []byte
	err = d.pool.QueryRow(ctx, `INSERT INTO agent_skills (id, name, description, content, tags, source, created_at, updated_at)
		VALUES ($1, $2, $3, $4, $5::jsonb, $6, $7, $8)
		RETURNING id, name, description, content, tags, source, created_at, updated_at`,
		s.ID, s.Name, s.Description, s.Content, string(tagsRaw), s.Source, s.CreatedAt.UTC(), s.UpdatedAt.UTC()).
		Scan(&out.ID, &out.Name, &out.Description, &out.Content, &outTags, &out.Source, &out.CreatedAt, &out.UpdatedAt)
	if isUniqueViolation(err) {
		return AgentSkill{}, ErrConflict
	}
	if err != nil {
		return AgentSkill{}, err
	}
	tags, err := unmarshalStringArray(outTags)
	if err != nil {
		return AgentSkill{}, err
	}
	out.Tags = tags
	return out, nil
}

// UpdateAgentSkill updates an existing managed agent skill, returning ErrNotFound when absent.
func (d *DB) UpdateAgentSkill(ctx context.Context, s AgentSkill) (AgentSkill, error) {
	tagsRaw, err := marshalStringArray(s.Tags)
	if err != nil {
		return AgentSkill{}, err
	}
	updatedAt := s.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	if s.Source == "" {
		s.Source = "managed"
	}
	var out AgentSkill
	var outTags []byte
	err = d.pool.QueryRow(ctx, `UPDATE agent_skills
		SET name = $2, description = $3, content = $4, tags = $5::jsonb, source = $6, updated_at = $7
		WHERE id = $1
		RETURNING id, name, description, content, tags, source, created_at, updated_at`,
		s.ID, s.Name, s.Description, s.Content, string(tagsRaw), s.Source, updatedAt.UTC()).
		Scan(&out.ID, &out.Name, &out.Description, &out.Content, &outTags, &out.Source, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AgentSkill{}, ErrNotFound
	}
	if err != nil {
		return AgentSkill{}, err
	}
	tags, err := unmarshalStringArray(outTags)
	if err != nil {
		return AgentSkill{}, err
	}
	out.Tags = tags
	return out, nil
}

// DeleteAgentSkill deletes a managed agent skill by id, returning ErrNotFound when absent.
func (d *DB) DeleteAgentSkill(ctx context.Context, id string) error {
	tag, err := d.pool.Exec(ctx, `DELETE FROM agent_skills WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// ListAgentMasks returns all agent masks ordered by updated_at DESC, id ASC.
func (d *DB) ListAgentMasks(ctx context.Context) ([]AgentMask, error) {
	rows, err := d.pool.Query(ctx, `SELECT id, name, description, icon, color, launcher, model, effort, permission_mode,
		readonly, skills, plugins, system_prompt, created_at, updated_at
		FROM agent_masks ORDER BY updated_at DESC, id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []AgentMask{}
	for rows.Next() {
		var m AgentMask
		var skillsRaw, pluginsRaw []byte
		if err := rows.Scan(&m.ID, &m.Name, &m.Description, &m.Icon, &m.Color, &m.Launcher, &m.Model, &m.Effort,
			&m.PermissionMode, &m.Readonly, &skillsRaw, &pluginsRaw, &m.SystemPrompt, &m.CreatedAt, &m.UpdatedAt); err != nil {
			return nil, err
		}
		skills, err := unmarshalStringArray(skillsRaw)
		if err != nil {
			return nil, err
		}
		plugins, err := unmarshalStringArray(pluginsRaw)
		if err != nil {
			return nil, err
		}
		m.Skills, m.Plugins = skills, plugins
		out = append(out, m)
	}
	return out, rows.Err()
}

// GetAgentMask returns one agent mask by id, or ErrNotFound.
func (d *DB) GetAgentMask(ctx context.Context, id string) (AgentMask, error) {
	var m AgentMask
	var skillsRaw, pluginsRaw []byte
	err := d.pool.QueryRow(ctx, `SELECT id, name, description, icon, color, launcher, model, effort, permission_mode,
		readonly, skills, plugins, system_prompt, created_at, updated_at
		FROM agent_masks WHERE id = $1`, id).
		Scan(&m.ID, &m.Name, &m.Description, &m.Icon, &m.Color, &m.Launcher, &m.Model, &m.Effort,
			&m.PermissionMode, &m.Readonly, &skillsRaw, &pluginsRaw, &m.SystemPrompt, &m.CreatedAt, &m.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AgentMask{}, ErrNotFound
	}
	if err != nil {
		return AgentMask{}, err
	}
	skills, err := unmarshalStringArray(skillsRaw)
	if err != nil {
		return AgentMask{}, err
	}
	plugins, err := unmarshalStringArray(pluginsRaw)
	if err != nil {
		return AgentMask{}, err
	}
	m.Skills, m.Plugins = skills, plugins
	return m, nil
}

// CreateAgentMask inserts a new agent mask, returning ErrConflict on duplicate id.
func (d *DB) CreateAgentMask(ctx context.Context, m AgentMask) (AgentMask, error) {
	skillsRaw, err := marshalStringArray(m.Skills)
	if err != nil {
		return AgentMask{}, err
	}
	pluginsRaw, err := marshalStringArray(m.Plugins)
	if err != nil {
		return AgentMask{}, err
	}
	now := time.Now().UTC()
	if m.CreatedAt.IsZero() {
		m.CreatedAt = now
	}
	if m.UpdatedAt.IsZero() {
		m.UpdatedAt = m.CreatedAt
	}
	var out AgentMask
	var outSkills, outPlugins []byte
	err = d.pool.QueryRow(ctx, `INSERT INTO agent_masks (
		id, name, description, icon, color, launcher, model, effort, permission_mode, readonly, skills, plugins, system_prompt, created_at, updated_at
	) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11::jsonb, $12::jsonb, $13, $14, $15)
	RETURNING id, name, description, icon, color, launcher, model, effort, permission_mode, readonly, skills, plugins, system_prompt, created_at, updated_at`,
		m.ID, m.Name, m.Description, m.Icon, m.Color, m.Launcher, m.Model, m.Effort, m.PermissionMode,
		m.Readonly, string(skillsRaw), string(pluginsRaw), m.SystemPrompt, m.CreatedAt.UTC(), m.UpdatedAt.UTC()).
		Scan(&out.ID, &out.Name, &out.Description, &out.Icon, &out.Color, &out.Launcher, &out.Model, &out.Effort,
			&out.PermissionMode, &out.Readonly, &outSkills, &outPlugins, &out.SystemPrompt, &out.CreatedAt, &out.UpdatedAt)
	if isUniqueViolation(err) {
		return AgentMask{}, ErrConflict
	}
	if err != nil {
		return AgentMask{}, err
	}
	skills, err := unmarshalStringArray(outSkills)
	if err != nil {
		return AgentMask{}, err
	}
	plugins, err := unmarshalStringArray(outPlugins)
	if err != nil {
		return AgentMask{}, err
	}
	out.Skills, out.Plugins = skills, plugins
	return out, nil
}

// UpdateAgentMask updates an existing agent mask, returning ErrNotFound when absent.
func (d *DB) UpdateAgentMask(ctx context.Context, m AgentMask) (AgentMask, error) {
	skillsRaw, err := marshalStringArray(m.Skills)
	if err != nil {
		return AgentMask{}, err
	}
	pluginsRaw, err := marshalStringArray(m.Plugins)
	if err != nil {
		return AgentMask{}, err
	}
	updatedAt := m.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	var out AgentMask
	var outSkills, outPlugins []byte
	err = d.pool.QueryRow(ctx, `UPDATE agent_masks
		SET name = $2, description = $3, icon = $4, color = $5, launcher = $6, model = $7, effort = $8,
			permission_mode = $9, readonly = $10, skills = $11::jsonb, plugins = $12::jsonb, system_prompt = $13, updated_at = $14
		WHERE id = $1
		RETURNING id, name, description, icon, color, launcher, model, effort, permission_mode, readonly, skills, plugins, system_prompt, created_at, updated_at`,
		m.ID, m.Name, m.Description, m.Icon, m.Color, m.Launcher, m.Model, m.Effort, m.PermissionMode,
		m.Readonly, string(skillsRaw), string(pluginsRaw), m.SystemPrompt, updatedAt.UTC()).
		Scan(&out.ID, &out.Name, &out.Description, &out.Icon, &out.Color, &out.Launcher, &out.Model, &out.Effort,
			&out.PermissionMode, &out.Readonly, &outSkills, &outPlugins, &out.SystemPrompt, &out.CreatedAt, &out.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return AgentMask{}, ErrNotFound
	}
	if err != nil {
		return AgentMask{}, err
	}
	skills, err := unmarshalStringArray(outSkills)
	if err != nil {
		return AgentMask{}, err
	}
	plugins, err := unmarshalStringArray(outPlugins)
	if err != nil {
		return AgentMask{}, err
	}
	out.Skills, out.Plugins = skills, plugins
	return out, nil
}

// DeleteAgentMask deletes an agent mask by id, returning ErrNotFound when absent.
func (d *DB) DeleteAgentMask(ctx context.Context, id string) error {
	tag, err := d.pool.Exec(ctx, `DELETE FROM agent_masks WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// UpsertSessionMask records or updates the mask used for a machine/session pair.
func (d *DB) UpsertSessionMask(ctx context.Context, m SessionMask) error {
	updatedAt := m.UpdatedAt
	if updatedAt.IsZero() {
		updatedAt = time.Now().UTC()
	}
	_, err := d.pool.Exec(ctx, `INSERT INTO session_masks (machine_id, session_id, mask_id, mask_name, updated_at)
		VALUES ($1, $2, $3, $4, $5)
		ON CONFLICT (machine_id, session_id) DO UPDATE SET
			mask_id = EXCLUDED.mask_id,
			mask_name = EXCLUDED.mask_name,
			updated_at = EXCLUDED.updated_at`,
		m.MachineID, m.SessionID, m.MaskID, m.MaskName, updatedAt.UTC())
	return err
}

// GetSessionMask returns the recorded mask for a machine/session pair, or ErrNotFound.
func (d *DB) GetSessionMask(ctx context.Context, machineID, sessionID string) (SessionMask, error) {
	var m SessionMask
	err := d.pool.QueryRow(ctx, `SELECT machine_id, session_id, mask_id, mask_name, updated_at
		FROM session_masks WHERE machine_id = $1 AND session_id = $2`, machineID, sessionID).
		Scan(&m.MachineID, &m.SessionID, &m.MaskID, &m.MaskName, &m.UpdatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return SessionMask{}, ErrNotFound
	}
	return m, err
}

// DeleteSessionMask removes the recorded mask for a machine/session pair.
func (d *DB) DeleteSessionMask(ctx context.Context, machineID, sessionID string) error {
	_, err := d.pool.Exec(ctx, `DELETE FROM session_masks WHERE machine_id = $1 AND session_id = $2`, machineID, sessionID)
	return err
}

// ListSessionMasks returns all recorded session masks ordered by updated_at DESC.
func (d *DB) ListSessionMasks(ctx context.Context) ([]SessionMask, error) {
	rows, err := d.pool.Query(ctx, `SELECT machine_id, session_id, mask_id, mask_name, updated_at
		FROM session_masks ORDER BY updated_at DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SessionMask{}
	for rows.Next() {
		var m SessionMask
		if err := rows.Scan(&m.MachineID, &m.SessionID, &m.MaskID, &m.MaskName, &m.UpdatedAt); err != nil {
			return nil, err
		}
		out = append(out, m)
	}
	return out, rows.Err()
}
