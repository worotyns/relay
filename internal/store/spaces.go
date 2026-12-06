package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
)

// Member is a Space membership row with its public user.
type Member struct {
	User      PublicUser `json:"user"`
	Role      string     `json:"role"`
	CreatedAt string     `json:"created_at"`
}

func scanSpace(row chainScanner, withRole bool) (*Space, error) {
	var sp Space
	var archived sql.NullString
	var role sql.NullString
	var reactions string
	dest := []any{&sp.ID, &sp.Slug, &sp.Name, &sp.Description, &sp.CreatedBy,
		&sp.CreatedAt, &archived, &reactions, &sp.MemberCount}
	if withRole {
		dest = append(dest, &role)
	}
	if err := row.Scan(dest...); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if archived.Valid {
		sp.ArchivedAt = &archived.String
	}
	_ = json.Unmarshal([]byte(reactions), &sp.ReactionEmojis)
	if sp.ReactionEmojis == nil {
		sp.ReactionEmojis = []string{}
	}
	if role.Valid {
		sp.Role = role.String
	}
	return &sp, nil
}

const spaceCols = `s.id,s.slug,s.name,s.description,s.created_by,s.created_at,s.archived_at,
	s.reaction_emojis_json,
	(SELECT COUNT(*) FROM space_members m2 WHERE m2.space_id = s.id)`

// ListSpaces returns all Spaces with the viewer's role.
func (s *Store) ListSpaces(ctx context.Context, viewerID string) ([]Space, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+spaceCols+`, m.role
		FROM spaces s LEFT JOIN space_members m ON m.space_id = s.id AND m.user_id = ?
		ORDER BY s.archived_at IS NOT NULL, s.created_at ASC`, viewerID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Space{}
	for rows.Next() {
		sp, err := scanSpace(rows, true)
		if err != nil {
			return nil, err
		}
		out = append(out, *sp)
	}
	return out, rows.Err()
}

// SpaceBySlug returns a Space and the viewer's role (empty when not a member).
func (s *Store) SpaceBySlug(ctx context.Context, slug, viewerID string) (*Space, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+spaceCols+`, m.role
		FROM spaces s LEFT JOIN space_members m ON m.space_id = s.id AND m.user_id = ?
		WHERE s.slug = ?`, viewerID, strings.ToLower(strings.TrimSpace(slug)))
	return scanSpace(row, true)
}

// SpaceByID returns a Space without role resolution.
func (s *Store) SpaceByID(ctx context.Context, id string) (*Space, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+spaceCols+`, NULL
		FROM spaces s WHERE s.id = ?`, id)
	return scanSpace(row, true)
}

// CreateSpace inserts a Space and makes the creator its admin.
func (s *Store) CreateSpace(ctx context.Context, creatorID, slug, name, description string) (*Space, error) {
	slug = strings.ToLower(strings.TrimSpace(slug))
	name = strings.TrimSpace(name)
	if slug == "" || name == "" {
		return nil, invalid("slug and name are required")
	}
	id := NewID()
	now := Now()
	err := s.Tx(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `INSERT INTO spaces
			(id,slug,name,description,created_by,created_at) VALUES (?,?,?,?,?,?)`,
			id, slug, name, description, creatorID, now); err != nil {
			if isUnique(err) {
				return ErrConflict
			}
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO space_members
			(space_id,user_id,role,created_at) VALUES (?,?, 'admin', ?)`,
			id, creatorID, now)
		return err
	})
	if err != nil {
		return nil, err
	}
	return s.SpaceByID(ctx, id)
}

// UpdateSpace changes name/description/archive status/reaction palette.
func (s *Store) UpdateSpace(ctx context.Context, id, name, description string, archived *bool, reactions []string) (*Space, error) {
	if name != "" {
		if _, err := s.db.ExecContext(ctx, `UPDATE spaces SET name = ? WHERE id = ?`, name, id); err != nil {
			return nil, err
		}
	}
	if description != "" {
		if _, err := s.db.ExecContext(ctx, `UPDATE spaces SET description = ? WHERE id = ?`, description, id); err != nil {
			return nil, err
		}
	}
	if archived != nil {
		var val any
		if *archived {
			val = Now()
		}
		if _, err := s.db.ExecContext(ctx, `UPDATE spaces SET archived_at = ? WHERE id = ?`, val, id); err != nil {
			return nil, err
		}
	}
	if reactions != nil {
		raw, _ := json.Marshal(reactions)
		if _, err := s.db.ExecContext(ctx, `UPDATE spaces SET reaction_emojis_json = ? WHERE id = ?`,
			string(raw), id); err != nil {
			return nil, err
		}
	}
	return s.SpaceByID(ctx, id)
}

// MemberRole returns the stored role, or "" when the user is not a member.
func (s *Store) MemberRole(ctx context.Context, spaceID, userID string) (string, error) {
	var role string
	err := s.db.QueryRowContext(ctx, `SELECT role FROM space_members
		WHERE space_id = ? AND user_id = ?`, spaceID, userID).Scan(&role)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return role, err
}

// ListMembers returns members with public profiles.
func (s *Store) ListMembers(ctx context.Context, spaceID string) ([]Member, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT u.id,u.username,u.display_name,CASE WHEN u.is_email_guest = 1 THEN 'guest' ELSE u.user_type END,
		u.avatar_path,u.created_at,m.role,m.created_at
		FROM space_members m JOIN users u ON u.id = m.user_id
		WHERE m.space_id = ? ORDER BY m.role, u.username`, spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Member{}
	for rows.Next() {
		var m Member
		var avatar sql.NullString
		if err := rows.Scan(&m.User.ID, &m.User.Username, &m.User.DisplayName, &m.User.UserType,
			&avatar, &m.User.CreatedAt, &m.Role, &m.CreatedAt); err != nil {
			return nil, err
		}
		if avatar.Valid && avatar.String != "" {
			url := "/api/v1/users/" + m.User.Username + "/avatar"
			m.User.AvatarURL = &url
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

// AddMember adds or updates a member by username.
func (s *Store) AddMember(ctx context.Context, spaceID, username, role string) (*Member, error) {
	if !validRole(role) {
		return nil, invalid("role must be admin, member or readonly")
	}
	u, err := s.UserByUsername(ctx, username)
	if err != nil {
		return nil, err
	}
	now := Now()
	_, err = s.db.ExecContext(ctx, `INSERT INTO space_members (space_id,user_id,role,created_at)
		VALUES (?,?,?,?)
		ON CONFLICT(space_id,user_id) DO UPDATE SET role = excluded.role`,
		spaceID, u.ID, role, now)
	if err != nil {
		return nil, err
	}
	members, err := s.ListMembers(ctx, spaceID)
	if err != nil {
		return nil, err
	}
	for i := range members {
		if members[i].User.ID == u.ID {
			return &members[i], nil
		}
	}
	return nil, ErrNotFound
}

// UpdateMemberRole changes a member's role.
func (s *Store) UpdateMemberRole(ctx context.Context, spaceID, userID, role string) error {
	if !validRole(role) {
		return invalid("role must be admin, member or readonly")
	}
	res, err := s.db.ExecContext(ctx, `UPDATE space_members SET role = ? WHERE space_id = ? AND user_id = ?`,
		role, spaceID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// RemoveMember deletes a membership row.
func (s *Store) RemoveMember(ctx context.Context, spaceID, userID string) error {
	res, err := s.db.ExecContext(ctx, `DELETE FROM space_members WHERE space_id = ? AND user_id = ?`,
		spaceID, userID)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	return nil
}

// SpaceAgent is an agent assigned to a Space.
type SpaceAgent struct {
	Agent           Agent  `json:"agent"`
	Enabled         bool   `json:"enabled"`
	ToolPermissions string `json:"tool_permissions"`
}

const agentCols = `a.id,a.user_id,u.username,u.display_name,u.avatar_path,a.provider,
	a.model,a.system_prompt,a.config_json,a.mcp_servers_json,a.tool_permissions_json,
	a.enabled,a.created_at`

func scanAgent(row chainScanner) (*Agent, error) {
	var a Agent
	var avatar sql.NullString
	var enabled int
	var config, mcp, toolPerms string
	if err := row.Scan(&a.ID, &a.UserID, &a.Username, &a.DisplayName, &avatar,
		&a.Provider, &a.Model, &a.SystemPrompt, &config, &mcp, &toolPerms,
		&enabled, &a.CreatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	if avatar.Valid && avatar.String != "" {
		url := "/api/v1/users/" + a.Username + "/avatar"
		a.AvatarURL = &url
	}
	a.Enabled = enabled == 1
	a.Config = []byte(config)
	a.ToolPermissions = []byte(toolPerms)
	_ = json.Unmarshal([]byte(mcp), &a.MCPServers)
	if a.MCPServers == nil {
		a.MCPServers = []string{}
	}
	return &a, nil
}

// ListAgents returns all agent definitions.
func (s *Store) ListAgents(ctx context.Context) ([]Agent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+agentCols+`
		FROM agents a JOIN users u ON u.id = a.user_id ORDER BY u.username`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Agent{}
	for rows.Next() {
		a, err := scanAgent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *a)
	}
	return out, rows.Err()
}

// AgentByID returns one agent definition.
func (s *Store) AgentByID(ctx context.Context, id string) (*Agent, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+agentCols+`
		FROM agents a JOIN users u ON u.id = a.user_id WHERE a.id = ?`, id)
	return scanAgent(row)
}

// AgentByUsername returns an agent by its user username.
func (s *Store) AgentByUsername(ctx context.Context, username string) (*Agent, error) {
	row := s.db.QueryRowContext(ctx, `SELECT `+agentCols+`
		FROM agents a JOIN users u ON u.id = a.user_id WHERE u.username = ?`,
		strings.ToLower(strings.TrimSpace(username)))
	return scanAgent(row)
}

// ListSpaceAgents returns agents assigned to a Space.
func (s *Store) ListSpaceAgents(ctx context.Context, spaceID string) ([]SpaceAgent, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+agentCols+`, sa.enabled, sa.tool_permissions_json
		FROM space_agents sa JOIN agents a ON a.id = sa.agent_id
		JOIN users u ON u.id = a.user_id
		WHERE sa.space_id = ? ORDER BY u.username`, spaceID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []SpaceAgent{}
	for rows.Next() {
		var sa SpaceAgent
		var avatar sql.NullString
		var enabled, saEnabled int
		var config, mcp, toolPerms string
		if err := rows.Scan(&sa.Agent.ID, &sa.Agent.UserID, &sa.Agent.Username, &sa.Agent.DisplayName,
			&avatar, &sa.Agent.Provider, &sa.Agent.Model, &sa.Agent.SystemPrompt, &config,
			&mcp, &toolPerms, &enabled, &sa.Agent.CreatedAt, &saEnabled, &sa.ToolPermissions); err != nil {
			return nil, err
		}
		if avatar.Valid && avatar.String != "" {
			url := "/api/v1/users/" + sa.Agent.Username + "/avatar"
			sa.Agent.AvatarURL = &url
		}
		sa.Agent.Enabled = enabled == 1
		sa.Agent.Config = []byte(config)
		sa.Agent.ToolPermissions = []byte(toolPerms)
		_ = json.Unmarshal([]byte(mcp), &sa.Agent.MCPServers)
		if sa.Agent.MCPServers == nil {
			sa.Agent.MCPServers = []string{}
		}
		sa.Enabled = saEnabled == 1
		out = append(out, sa)
	}
	return out, rows.Err()
}

// SetSpaceAgent assigns an agent to a Space with a tool allowlist.
func (s *Store) SetSpaceAgent(ctx context.Context, spaceID, agentID string, enabled bool, toolPermissions string) error {
	if toolPermissions == "" {
		toolPermissions = "{}"
	}
	en := 0
	if enabled {
		en = 1
	}
	_, err := s.db.ExecContext(ctx, `INSERT INTO space_agents
		(space_id,agent_id,enabled,tool_permissions_json,created_at) VALUES (?,?,?,?,?)
		ON CONFLICT(space_id,agent_id) DO UPDATE SET enabled = excluded.enabled,
		tool_permissions_json = excluded.tool_permissions_json`,
		spaceID, agentID, en, toolPermissions, Now())
	return err
}

// SpaceAgentEnabled reports whether the agent may act in the Space and returns its
// tool permission JSON.
func (s *Store) SpaceAgentEnabled(ctx context.Context, spaceID, agentID string) (bool, string, error) {
	var enabled int
	var perms string
	err := s.db.QueryRowContext(ctx, `SELECT enabled,tool_permissions_json FROM space_agents
		WHERE space_id = ? AND agent_id = ?`, spaceID, agentID).Scan(&enabled, &perms)
	if errors.Is(err, sql.ErrNoRows) {
		return false, "", nil
	}
	if err != nil {
		return false, "", err
	}
	return enabled == 1, perms, nil
}
