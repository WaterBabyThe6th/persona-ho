package assistant

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	maxAgentMaskNameLen         = 120
	maxAgentMaskDescriptionLen  = 1000
	maxAgentSkillContentBytes   = 262144
	maxAgentMaskSystemPromptLen = 65536
)

var agentMaskSlugRe = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,63}$`)

var errAgentMaskValidation = errors.New("invalid agent mask or skill")

type agentMaskStore interface {
	ListAgentSkills(ctx context.Context) ([]db.AgentSkill, error)
	GetAgentSkill(ctx context.Context, id string) (db.AgentSkill, error)
	CreateAgentSkill(ctx context.Context, s db.AgentSkill) (db.AgentSkill, error)
	UpdateAgentSkill(ctx context.Context, s db.AgentSkill) (db.AgentSkill, error)
	DeleteAgentSkill(ctx context.Context, id string) error

	ListAgentMasks(ctx context.Context) ([]db.AgentMask, error)
	GetAgentMask(ctx context.Context, id string) (db.AgentMask, error)
	CreateAgentMask(ctx context.Context, m db.AgentMask) (db.AgentMask, error)
	UpdateAgentMask(ctx context.Context, m db.AgentMask) (db.AgentMask, error)
	DeleteAgentMask(ctx context.Context, id string) error

	UpsertSessionMask(ctx context.Context, m db.SessionMask) error
	GetSessionMask(ctx context.Context, machineID, sessionID string) (db.SessionMask, error)
	DeleteSessionMask(ctx context.Context, machineID, sessionID string) error
	ListSessionMasks(ctx context.Context) ([]db.SessionMask, error)
}

var _ agentMaskStore = (*db.DB)(nil)

func (s *Service) agentMaskDB() agentMaskStore {
	st, _ := s.store().(agentMaskStore)
	return st
}

// agentMaskBook holds the in-memory fallback store (when no database is attached, e.g. unit tests)
// and the hot-path session mask cache used to decorate live session inventories.
type agentMaskBook struct {
	mu                 sync.RWMutex
	skills             map[string]db.AgentSkill
	masks              map[string]db.AgentMask
	sessionMasks       map[[2]string]db.SessionMask
	sessionMasksLoaded bool
	// workingMaskCtx 记录各助手会话在工作轮次中已下发的 <agent_mask> 块，
	// 防止切换主会话面具时中途改变策略触发 409，待会话空闲后在下一轮平滑切换。
	workingMaskCtx map[[2]string]string
}

func validationError(format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{errAgentMaskValidation}, args...)...)
}

func normalizeStringList(items []string) []string {
	out := make([]string, 0, len(items))
	seen := make(map[string]bool, len(items))
	for _, raw := range items {
		v := strings.TrimSpace(raw)
		if v == "" || seen[v] {
			continue
		}
		seen[v] = true
		out = append(out, v)
	}
	return out
}

func validAgentMaskEffort(effort string) bool {
	if effort == "" || effort == "auto" {
		return true
	}
	return slices.Contains(proto.EffortLevels, effort) || slices.Contains(proto.CodexEffortLevels, effort)
}

func slugBaseFromName(name string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		switch {
		case r >= 'a' && r <= 'z' || r >= '0' && r <= '9':
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			dash = false
			b.WriteRune(r)
		case r == '_' || r == '-' || r == ' ' || r == '/' || r == '.':
			dash = true
		}
		if b.Len() >= 54 {
			break
		}
	}
	slug := strings.Trim(b.String(), "-_")
	if slug == "" || !agentMaskSlugRe.MatchString(slug) {
		return "item-" + randomHex(4)
	}
	return slug
}

func generateUniqueSlug(name string, exists func(string) bool) string {
	base := slugBaseFromName(name)
	if !exists(base) {
		return base
	}
	for i := 2; i < 1000; i++ {
		cand := fmt.Sprintf("%s-%d", base, i)
		if len(cand) > 64 {
			cand = fmt.Sprintf("%s-%d", base[:64-len(fmt.Sprintf("-%d", i))], i)
		}
		if !exists(cand) {
			return cand
		}
	}
	prefix := base
	if len(prefix) > 55 {
		prefix = prefix[:55]
	}
	return prefix + "-" + randomHex(4)
}

func validateAgentSkill(in db.AgentSkill, requireID bool) (db.AgentSkill, error) {
	in.ID = strings.TrimSpace(in.ID)
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	in.Source = strings.TrimSpace(in.Source)
	if in.Source == "" {
		in.Source = "managed"
	}
	in.Tags = normalizeStringList(in.Tags)
	if requireID && in.ID == "" {
		return db.AgentSkill{}, validationError("id is required")
	}
	if in.ID != "" && !agentMaskSlugRe.MatchString(in.ID) {
		return db.AgentSkill{}, validationError("id must match ^[a-z0-9][a-z0-9_-]{0,63}$")
	}
	if in.Name == "" {
		return db.AgentSkill{}, validationError("name is required")
	}
	if utf8.RuneCountInString(in.Name) > maxAgentMaskNameLen {
		return db.AgentSkill{}, validationError("name must be at most %d characters", maxAgentMaskNameLen)
	}
	if utf8.RuneCountInString(in.Description) > maxAgentMaskDescriptionLen {
		return db.AgentSkill{}, validationError("description must be at most %d characters", maxAgentMaskDescriptionLen)
	}
	if len(in.Content) > maxAgentSkillContentBytes {
		return db.AgentSkill{}, validationError("content must be at most %d bytes", maxAgentSkillContentBytes)
	}
	return in, nil
}

func validateAgentMask(in db.AgentMask, requireID bool) (db.AgentMask, error) {
	in.ID = strings.TrimSpace(in.ID)
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	in.Icon = strings.TrimSpace(in.Icon)
	in.Color = strings.TrimSpace(in.Color)
	in.Launcher = strings.TrimSpace(in.Launcher)
	in.Model = strings.TrimSpace(in.Model)
	in.Effort = strings.TrimSpace(in.Effort)
	in.PermissionMode = strings.TrimSpace(in.PermissionMode)
	in.Skills = normalizeStringList(in.Skills)
	in.Plugins = normalizeStringList(in.Plugins)
	if requireID && in.ID == "" {
		return db.AgentMask{}, validationError("id is required")
	}
	if in.ID != "" && !agentMaskSlugRe.MatchString(in.ID) {
		return db.AgentMask{}, validationError("id must match ^[a-z0-9][a-z0-9_-]{0,63}$")
	}
	if in.Name == "" {
		return db.AgentMask{}, validationError("name is required")
	}
	if utf8.RuneCountInString(in.Name) > maxAgentMaskNameLen {
		return db.AgentMask{}, validationError("name must be at most %d characters", maxAgentMaskNameLen)
	}
	if utf8.RuneCountInString(in.Description) > maxAgentMaskDescriptionLen {
		return db.AgentMask{}, validationError("description must be at most %d characters", maxAgentMaskDescriptionLen)
	}
	if len(in.SystemPrompt) > maxAgentMaskSystemPromptLen {
		return db.AgentMask{}, validationError("system_prompt must be at most %d bytes", maxAgentMaskSystemPromptLen)
	}
	if in.PermissionMode != "" && !slices.Contains(proto.PermissionModes, in.PermissionMode) {
		return db.AgentMask{}, validationError("invalid permission_mode %q", in.PermissionMode)
	}
	if !validAgentMaskEffort(in.Effort) {
		return db.AgentMask{}, validationError("invalid effort %q", in.Effort)
	}
	return in, nil
}

func cloneAgentSkill(s db.AgentSkill) db.AgentSkill {
	s.Tags = slices.Clone(s.Tags)
	if s.Tags == nil {
		s.Tags = []string{}
	}
	return s
}

func cloneAgentMask(m db.AgentMask) db.AgentMask {
	m.Skills = slices.Clone(m.Skills)
	if m.Skills == nil {
		m.Skills = []string{}
	}
	m.Plugins = slices.Clone(m.Plugins)
	if m.Plugins == nil {
		m.Plugins = []string{}
	}
	return m
}

func (s *Service) listAgentSkills(ctx context.Context) ([]db.AgentSkill, error) {
	if st := s.agentMaskDB(); st != nil {
		list, err := st.ListAgentSkills(ctx)
		if err != nil {
			return nil, err
		}
		if list == nil {
			return []db.AgentSkill{}, nil
		}
		return list, nil
	}
	b := &s.masks
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]db.AgentSkill, 0, len(b.skills))
	for _, item := range b.skills {
		out = append(out, cloneAgentSkill(item))
	}
	slices.SortFunc(out, func(a, c db.AgentSkill) int {
		if !a.UpdatedAt.Equal(c.UpdatedAt) {
			if a.UpdatedAt.After(c.UpdatedAt) {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.ID, c.ID)
	})
	return out, nil
}

func (s *Service) getAgentSkill(ctx context.Context, id string) (db.AgentSkill, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return db.AgentSkill{}, db.ErrNotFound
	}
	if st := s.agentMaskDB(); st != nil {
		return st.GetAgentSkill(ctx, id)
	}
	b := &s.masks
	b.mu.RLock()
	defer b.mu.RUnlock()
	item, ok := b.skills[id]
	if !ok {
		return db.AgentSkill{}, db.ErrNotFound
	}
	return cloneAgentSkill(item), nil
}

func (s *Service) createAgentSkill(ctx context.Context, in db.AgentSkill) (db.AgentSkill, error) {
	explicitID := strings.TrimSpace(in.ID) != ""
	clean, err := validateAgentSkill(in, false)
	if err != nil {
		return db.AgentSkill{}, err
	}
	now := time.Now().UTC()
	clean.CreatedAt = now
	clean.UpdatedAt = now
	if st := s.agentMaskDB(); st != nil {
		if !explicitID {
			existing, err := st.ListAgentSkills(ctx)
			if err != nil {
				return db.AgentSkill{}, err
			}
			taken := make(map[string]bool, len(existing))
			for _, item := range existing {
				taken[item.ID] = true
			}
			clean.ID = generateUniqueSlug(clean.Name, func(id string) bool { return taken[id] })
		}
		return st.CreateAgentSkill(ctx, clean)
	}
	b := &s.masks
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.skills == nil {
		b.skills = map[string]db.AgentSkill{}
	}
	if explicitID {
		if _, exists := b.skills[clean.ID]; exists {
			return db.AgentSkill{}, db.ErrConflict
		}
	} else {
		clean.ID = generateUniqueSlug(clean.Name, func(id string) bool {
			_, ok := b.skills[id]
			return ok
		})
	}
	b.skills[clean.ID] = cloneAgentSkill(clean)
	return cloneAgentSkill(clean), nil
}

func (s *Service) updateAgentSkill(ctx context.Context, id string, in db.AgentSkill) (db.AgentSkill, error) {
	in.ID = strings.TrimSpace(id)
	clean, err := validateAgentSkill(in, true)
	if err != nil {
		return db.AgentSkill{}, err
	}
	clean.UpdatedAt = time.Now().UTC()
	if st := s.agentMaskDB(); st != nil {
		return st.UpdateAgentSkill(ctx, clean)
	}
	b := &s.masks
	b.mu.Lock()
	defer b.mu.Unlock()
	prev, ok := b.skills[clean.ID]
	if !ok {
		return db.AgentSkill{}, db.ErrNotFound
	}
	clean.CreatedAt = prev.CreatedAt
	b.skills[clean.ID] = cloneAgentSkill(clean)
	return cloneAgentSkill(clean), nil
}

func (s *Service) deleteAgentSkill(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return db.ErrNotFound
	}
	if st := s.agentMaskDB(); st != nil {
		return st.DeleteAgentSkill(ctx, id)
	}
	b := &s.masks
	b.mu.Lock()
	defer b.mu.Unlock()
	if _, ok := b.skills[id]; !ok {
		return db.ErrNotFound
	}
	delete(b.skills, id)
	return nil
}

func (s *Service) listAgentMasks(ctx context.Context) ([]db.AgentMask, error) {
	if st := s.agentMaskDB(); st != nil {
		list, err := st.ListAgentMasks(ctx)
		if err != nil {
			return nil, err
		}
		if list == nil {
			return []db.AgentMask{}, nil
		}
		return list, nil
	}
	b := &s.masks
	b.mu.RLock()
	defer b.mu.RUnlock()
	out := make([]db.AgentMask, 0, len(b.masks))
	for _, item := range b.masks {
		out = append(out, cloneAgentMask(item))
	}
	slices.SortFunc(out, func(a, c db.AgentMask) int {
		if !a.UpdatedAt.Equal(c.UpdatedAt) {
			if a.UpdatedAt.After(c.UpdatedAt) {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.ID, c.ID)
	})
	return out, nil
}

func (s *Service) getAgentMask(ctx context.Context, id string) (db.AgentMask, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return db.AgentMask{}, db.ErrNotFound
	}
	if st := s.agentMaskDB(); st != nil {
		return st.GetAgentMask(ctx, id)
	}
	b := &s.masks
	b.mu.RLock()
	defer b.mu.RUnlock()
	item, ok := b.masks[id]
	if !ok {
		return db.AgentMask{}, db.ErrNotFound
	}
	return cloneAgentMask(item), nil
}

func (s *Service) createAgentMask(ctx context.Context, in db.AgentMask) (db.AgentMask, error) {
	explicitID := strings.TrimSpace(in.ID) != ""
	clean, err := validateAgentMask(in, false)
	if err != nil {
		return db.AgentMask{}, err
	}
	now := time.Now().UTC()
	clean.CreatedAt = now
	clean.UpdatedAt = now
	if st := s.agentMaskDB(); st != nil {
		if !explicitID {
			existing, err := st.ListAgentMasks(ctx)
			if err != nil {
				return db.AgentMask{}, err
			}
			taken := make(map[string]bool, len(existing))
			for _, item := range existing {
				taken[item.ID] = true
			}
			clean.ID = generateUniqueSlug(clean.Name, func(id string) bool { return taken[id] })
		}
		return st.CreateAgentMask(ctx, clean)
	}
	b := &s.masks
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.masks == nil {
		b.masks = map[string]db.AgentMask{}
	}
	if explicitID {
		if _, exists := b.masks[clean.ID]; exists {
			return db.AgentMask{}, db.ErrConflict
		}
	} else {
		clean.ID = generateUniqueSlug(clean.Name, func(id string) bool {
			_, ok := b.masks[id]
			return ok
		})
	}
	b.masks[clean.ID] = cloneAgentMask(clean)
	return cloneAgentMask(clean), nil
}

func (s *Service) updateAgentMask(ctx context.Context, id string, in db.AgentMask) (db.AgentMask, error) {
	in.ID = strings.TrimSpace(id)
	clean, err := validateAgentMask(in, true)
	if err != nil {
		return db.AgentMask{}, err
	}
	clean.UpdatedAt = time.Now().UTC()
	var updated db.AgentMask
	if st := s.agentMaskDB(); st != nil {
		updated, err = st.UpdateAgentMask(ctx, clean)
		if err != nil {
			return db.AgentMask{}, err
		}
	} else {
		b := &s.masks
		b.mu.Lock()
		prev, ok := b.masks[clean.ID]
		if !ok {
			b.mu.Unlock()
			return db.AgentMask{}, db.ErrNotFound
		}
		clean.CreatedAt = prev.CreatedAt
		b.masks[clean.ID] = cloneAgentMask(clean)
		b.mu.Unlock()
		updated = cloneAgentMask(clean)
	}
	// 若更新的正是主会话绑定的面具，同步刷新活跃主会话的 session_masks 名称展示。
	if cfg := s.settings(ctx); cfg.MainMask == updated.ID && cfg.Main != "" {
		s.recordSessionMask(context.WithoutCancel(ctx), cfg.mainRouteMachine(), cfg.Main, updated.ID, updated.Name)
	}
	// 面具插件白名单（Plugins）可能已变更，通知 MCP 工具发现游标刷新。
	s.mcpChanges.notify()
	return updated, nil
}

func (s *Service) deleteAgentMask(ctx context.Context, id string) error {
	id = strings.TrimSpace(id)
	if id == "" {
		return db.ErrNotFound
	}
	if st := s.agentMaskDB(); st != nil {
		if err := st.DeleteAgentMask(ctx, id); err != nil {
			return err
		}
	} else {
		b := &s.masks
		b.mu.Lock()
		if _, ok := b.masks[id]; !ok {
			b.mu.Unlock()
			return db.ErrNotFound
		}
		delete(b.masks, id)
		b.mu.Unlock()
	}
	// 若删除的面具正绑定为主会话面具，自动解绑并清理主会话 session_masks，确保平滑降级。
	var clearedMain bool
	var mainMachine, mainSession string
	if _, err := s.updateSettings(ctx, func(v *Settings) error {
		if strings.TrimSpace(v.MainMask) != id {
			return nil
		}
		v.MainMask = ""
		clearedMain = true
		mainMachine, mainSession = v.mainRouteMachine(), v.Main
		return nil
	}); err != nil {
		s.logf("agent masks: clear main_mask after deleting %q: %v", id, err)
	}
	if clearedMain {
		if mainSession != "" && mainMachine != "" {
			if curID, _ := s.sessionMask(s.canonical(mainMachine), mainSession); curID == id {
				s.clearSessionMask(context.WithoutCancel(ctx), mainMachine, mainSession)
			}
		}
		s.settingsChanged(ctx)
		s.broadcastEvent(context.WithoutCancel(ctx), assistantwire.SettingsChangedEvent{
			Type: assistantwire.SettingsChangedEventType, Manager: assistantwire.ManagerID(s.managerIdentity()),
		})
	}
	// 面具删除后立即失效 MCP 工具发现缓存，防止残留已授权的受控插件工具。
	s.mcpChanges.notify()
	return nil
}

// ensureSessionMasksLoaded populates the hot-path session mask cache from Postgres once.
func (s *Service) ensureSessionMasksLoaded(ctx context.Context) {
	_ = s.ensureSessionMasksLoadedChecked(ctx)
}

// ensureSessionMasksLoadedChecked 加载 session_masks 缓存并返回 DB 读错，供权限双闸门执行 fail-closed。
func (s *Service) ensureSessionMasksLoadedChecked(ctx context.Context) error {
	b := &s.masks
	b.mu.RLock()
	loaded := b.sessionMasksLoaded
	b.mu.RUnlock()
	if loaded {
		return nil
	}
	st := s.agentMaskDB()
	if st == nil {
		b.mu.Lock()
		b.sessionMasksLoaded = true
		b.mu.Unlock()
		return nil
	}
	rows, err := st.ListSessionMasks(ctx)
	if err != nil {
		s.logf("agent masks: load session_masks: %v", err)
		return err
	}
	b.mu.Lock()
	if !b.sessionMasksLoaded {
		if b.sessionMasks == nil {
			b.sessionMasks = make(map[[2]string]db.SessionMask, len(rows))
		}
		for _, row := range rows {
			key := [2]string{row.MachineID, row.SessionID}
			if _, exists := b.sessionMasks[key]; !exists {
				b.sessionMasks[key] = row
			}
		}
		b.sessionMasksLoaded = true
	}
	b.mu.Unlock()
	return nil
}

// recordSessionMask persists the mask metadata for a session and updates the in-memory hot-path cache.
func (s *Service) recordSessionMask(ctx context.Context, machineID, sessionID, maskID, maskName string) {
	machineID = s.canonical(strings.TrimSpace(machineID))
	sessionID = strings.TrimSpace(sessionID)
	maskID = strings.TrimSpace(maskID)
	maskName = strings.TrimSpace(maskName)
	if machineID == "" || sessionID == "" || maskID == "" {
		return
	}
	row := db.SessionMask{
		MachineID: machineID,
		SessionID: sessionID,
		MaskID:    maskID,
		MaskName:  maskName,
		UpdatedAt: time.Now().UTC(),
	}
	b := &s.masks
	b.mu.Lock()
	if b.sessionMasks == nil {
		b.sessionMasks = map[[2]string]db.SessionMask{}
	}
	b.sessionMasks[[2]string{machineID, sessionID}] = row
	b.mu.Unlock()
	if st := s.agentMaskDB(); st != nil {
		if err := st.UpsertSessionMask(ctx, row); err != nil {
			s.logf("agent masks: upsert session_masks %s/%s: %v", machineID, short(sessionID), err)
		}
	}
	if s.fleetOn() {
		go s.publishSessions(machineID)
	}
	s.mcpChanges.notify()
}

// clearSessionMask 移除指定会话的 session_masks 记录与热路径缓存，用于主会话解绑或所绑面具被删除时同步状态。
func (s *Service) clearSessionMask(ctx context.Context, machineID, sessionID string) {
	machineID = s.canonical(strings.TrimSpace(machineID))
	sessionID = strings.TrimSpace(sessionID)
	if machineID == "" || sessionID == "" {
		return
	}
	key := [2]string{machineID, sessionID}
	b := &s.masks
	b.mu.Lock()
	delete(b.sessionMasks, key)
	b.mu.Unlock()
	if st := s.agentMaskDB(); st != nil {
		if err := st.DeleteSessionMask(ctx, machineID, sessionID); err != nil {
			s.logf("agent masks: delete session_masks %s/%s: %v", machineID, short(sessionID), err)
		}
	}
	if s.fleetOn() {
		go s.publishSessions(machineID)
	}
	s.mcpChanges.notify()
}

// syncMainSessionMask 在绑定、切换或解绑主会话面具时同步当前活跃主会话的 session_masks 记录。
func (s *Service) syncMainSessionMask(ctx context.Context, cfg Settings, mask db.AgentMask) {
	if cfg.Main == "" {
		s.mcpChanges.notify()
		return
	}
	machine := cfg.mainRouteMachine()
	if machine == "" {
		s.mcpChanges.notify()
		return
	}
	if mask.ID == "" {
		s.clearSessionMask(ctx, machine, cfg.Main)
		return
	}
	s.recordSessionMask(ctx, machine, cfg.Main, mask.ID, mask.Name)
}

// resolveMainMask 解析当前 Settings.MainMask 对应的面具与渲染后的 <agent_mask> 上下文。
// 未配置、零面具实例或面具已被删除时均平滑降级返回零值，绝不阻塞主会话启动与对话。
func (s *Service) resolveMainMask(ctx context.Context) (db.AgentMask, string, bool) {
	maskID := strings.TrimSpace(s.settings(ctx).MainMask)
	if maskID == "" {
		return db.AgentMask{}, "", false
	}
	mask, rendered, err := s.resolveMaskForStart(ctx, maskID)
	if err != nil {
		s.logf("agent masks: main_mask %q unavailable, falling back to default: %v", maskID, err)
		return db.AgentMask{}, "", false
	}
	return mask, rendered, mask.ID != ""
}

// resolveAssistantStartMask 统一解析助手/主会话启动时生效的人格面具：
// 1. 严守安全边界：Guest 会话禁止佩戴面具（显式传参直接拒绝）；Inbox AI twin 绝不继承或覆盖面具。
// 2. 显式传入 p.Mask 优先且严格校验（未知面具返回自愈错误）。
// 3. 主会话（main && Space=="" && !TaskExecution）未显式传 mask 时自动采用 Settings.MainMask（缺失时平滑降级）。
func (s *Service) resolveAssistantStartMask(ctx context.Context, p StartParams, main bool) (db.AgentMask, string, error) {
	explicitMask := strings.TrimSpace(p.Mask)
	if p.GuestTools != nil {
		if explicitMask != "" {
			return db.AgentMask{}, "", refusePick(http.StatusBadRequest, errors.New("guest conversations cannot use an agent mask"))
		}
		return db.AgentMask{}, "", nil
	}
	if p.Origin == OriginInbox {
		// Inbox AI twin 严禁佩戴主会话面具或通过面具提权，始终沿用收件箱安全策略。
		return db.AgentMask{}, "", nil
	}
	if explicitMask != "" {
		mask, rendered, err := s.resolveMaskForStart(ctx, explicitMask)
		if err != nil {
			if errors.Is(err, errUnknownAgentMask) {
				return db.AgentMask{}, "", refusePick(http.StatusBadRequest, err)
			}
			return db.AgentMask{}, "", err
		}
		return mask, rendered, nil
	}
	if main && p.Space == "" && !p.TaskExecution {
		mask, rendered, ok := s.resolveMainMask(ctx)
		if ok {
			return mask, rendered, nil
		}
	}
	return db.AgentMask{}, "", nil
}

// effectiveSessionMask 统一解析任意会话（主会话、助手对话或普通 Agent）当前生效的人格面具，
// 为会话可观测性与后续基于 mask.Plugins 的发布/工具权限隔离提供同构事实源。
// Guest 与 Inbox 会话始终返回 false，确保安全边界不被绕过。
func (s *Service) effectiveSessionMask(ctx context.Context, machineID, sessionID string) (db.AgentMask, bool) {
	mask, ok, err := s.effectiveSessionMaskChecked(ctx, machineID, sessionID)
	if err != nil || !ok {
		return db.AgentMask{}, false
	}
	return mask, true
}

// effectiveSessionMaskChecked 解析会话生效面具并显式返回存储层错误（用于只读展示路径，默认允许主会话配置）。
func (s *Service) effectiveSessionMaskChecked(ctx context.Context, machineID, sessionID string) (db.AgentMask, bool, error) {
	return s.effectiveSessionMaskCheckedFor(ctx, machineID, sessionID, true)
}

// effectiveSessionMaskCheckedFor 解析会话生效的人格面具，并交叉校验调用方 assistant 标志：
// 若目标 sessionID 是主会话（cfg.Main）或任意已登记的助手会话，但调用方 assistant != true，一律拒绝，
// 防止普通 Coding Agent 借用主会话或助手会话 ID 越权获取其他会话的插件装配。
func (s *Service) effectiveSessionMaskCheckedFor(ctx context.Context, machineID, sessionID string, assistant bool) (db.AgentMask, bool, error) {
	mask, hasMask, _, err := s.effectiveSessionMaskResolvedFor(ctx, machineID, sessionID, assistant)
	return mask, hasMask, err
}

func (s *Service) effectiveSessionMaskResolvedFor(ctx context.Context, machineID, sessionID string, assistant bool) (mask db.AgentMask, hasMask bool, spoofed bool, err error) {
	machineID = s.canonical(strings.TrimSpace(machineID))
	sessionID = strings.TrimSpace(sessionID)
	if machineID == "" || sessionID == "" {
		return db.AgentMask{}, false, false, nil
	}
	if _, guest, err := s.guestOf(ctx, machineID, sessionID); err != nil {
		return db.AgentMask{}, false, false, err
	} else if guest {
		return db.AgentMask{}, false, false, nil
	}
	if origin, ok := s.managerOriginDecision(ctx, machineID, sessionID, "", false); ok && origin == OriginInbox {
		return db.AgentMask{}, false, false, nil
	}
	if err := s.ensureSessionMasksLoadedChecked(ctx); err != nil {
		return db.AgentMask{}, false, false, err
	}
	cfg := s.settings(ctx)
	isMain := cfg.Main != "" && cfg.Main == sessionID && s.sameMachine(machineID, cfg.mainRouteMachine())
	if !assistant {
		if isMain {
			s.logf("agent masks: denied non-assistant caller claiming main session %s/%s", machineID, short(sessionID))
			return db.AgentMask{}, false, true, nil
		}
		if sess, ok := s.nodeSession(machineID, sessionID); ok {
			if m, mok := s.fleetMachine(machineID); mok && m.isAssistant(sess) {
				s.logf("agent masks: denied non-assistant caller claiming assistant session %s/%s", machineID, short(sessionID))
				return db.AgentMask{}, false, true, nil
			}
		}
	}
	var maskID string
	if isMain {
		// 主会话始终以 Settings.MainMask 为权威配置（解绑即失效，切换即生效）。
		maskID = strings.TrimSpace(cfg.MainMask)
	} else {
		maskID, _ = s.sessionMask(machineID, sessionID)
	}
	if maskID == "" {
		return db.AgentMask{}, false, false, nil
	}
	found, err := s.getAgentMask(ctx, maskID)
	if errors.Is(err, db.ErrNotFound) {
		return db.AgentMask{}, false, false, nil
	}
	if err != nil {
		return db.AgentMask{}, false, false, err
	}
	return found, true, false, nil
}

// sessionExtensionAssemblyFor 裁决指定会话的统一平等插件装配策略：
//   - 佩戴有效面具的会话（主会话与普通 Agent 彻底同构）：仅装配 mask.Plugins 中显式声明的插件（allowAll=false）；
//   - 冒充主会话或助手会话的非助手调用方：一律零插件（allowAll=false, plugins=nil）；
//   - 未佩戴面具的会话：若实例已配置面具（len(masks) > 0），默认不装配任何插件（与 skills 100% 对称）；
//     仅零面具实例（len(masks) == 0）平滑降级（allowAll=true）；
//   - 任何存储读取故障均返回 ok=false（fail-closed）。
func (s *Service) sessionExtensionAssemblyFor(ctx context.Context, machineID, sessionID string, assistant bool) (maskID string, allowAll bool, plugins []string, ok bool) {
	mask, hasMask, spoofed, err := s.effectiveSessionMaskResolvedFor(ctx, machineID, sessionID, assistant)
	if err != nil {
		s.logf("agent masks: fail-closed extension assembly for %s/%s: %v", machineID, short(sessionID), err)
		return "", false, nil, false
	}
	if spoofed {
		return "", false, nil, true
	}
	if hasMask {
		if len(mask.Plugins) == 0 {
			return mask.ID, false, nil, true
		}
		out := make([]string, 0, len(mask.Plugins))
		for _, id := range mask.Plugins {
			id = strings.TrimSpace(id)
			if id != "" {
				out = append(out, id)
			}
		}
		slices.Sort(out)
		out = slices.Compact(out)
		return mask.ID, false, out, true
	}
	masks, err := s.listAgentMasks(ctx)
	if err != nil {
		s.logf("agent masks: fail-closed mask inventory check for %s/%s: %v", machineID, short(sessionID), err)
		return "", false, nil, false
	}
	if len(masks) == 0 {
		// 零面具实例平滑降级兼容：未配置任何人面具时已启用扩展照常可用。
		return "", true, nil, true
	}
	return "", false, nil, true
}

// assistantSessionMaskContext 为已存在的助手会话解析并缓存当前应下发的 <agent_mask> 上下文块：
// - 会话处于空闲态时按最新面具定义刷新并缓存；
// - 会话正在执行轮次时沿用已下发快照，防止中途切换面具导致节点 409 拒绝消息。
func (s *Service) assistantSessionMaskContext(ctx context.Context, machineID, sessionID string, isMain, idle bool) string {
	machineID = s.canonical(strings.TrimSpace(machineID))
	sessionID = strings.TrimSpace(sessionID)
	if machineID == "" || sessionID == "" {
		return ""
	}
	key := [2]string{machineID, sessionID}
	if !idle {
		b := &s.masks
		b.mu.RLock()
		held, ok := b.workingMaskCtx[key]
		b.mu.RUnlock()
		if ok {
			return held
		}
	}
	s.ensureSessionMasksLoaded(ctx)
	var maskID string
	if isMain {
		maskID = strings.TrimSpace(s.settings(ctx).MainMask)
	} else {
		maskID, _ = s.sessionMask(machineID, sessionID)
	}
	var rendered string
	if maskID != "" {
		if _, block, err := s.resolveMaskForStart(ctx, maskID); err == nil {
			rendered = strings.TrimSpace(block)
		}
	}
	// 无论是否绑定面具都显式写入快照（含空字符串 ""），确保「无面具 → working 期间绑定面具」
	// 与「有面具 → working 期间切换/解绑」双向均保持当轮快照不漂移，待空闲后再切换。
	b := &s.masks
	b.mu.Lock()
	if b.workingMaskCtx == nil {
		b.workingMaskCtx = map[[2]string]string{}
	}
	b.workingMaskCtx[key] = rendered
	b.mu.Unlock()
	return rendered
}

// rememberWorkingMaskContext 在新会话启动后记录其初始下发的 <agent_mask> 块（含空快照 ""），供工作态保底复用。
func (s *Service) rememberWorkingMaskContext(machineID, sessionID, block string) {
	machineID = s.canonical(strings.TrimSpace(machineID))
	sessionID = strings.TrimSpace(sessionID)
	block = strings.TrimSpace(block)
	if machineID == "" || sessionID == "" {
		return
	}
	key := [2]string{machineID, sessionID}
	b := &s.masks
	b.mu.Lock()
	if b.workingMaskCtx == nil {
		b.workingMaskCtx = map[[2]string]string{}
	}
	b.workingMaskCtx[key] = block
	b.mu.Unlock()
}

// sessionMask returns the cached mask identity for machineID/sessionID without touching the database.
func (s *Service) sessionMask(machineID, sessionID string) (maskID, maskName string) {
	if machineID == "" || sessionID == "" {
		return "", ""
	}
	b := &s.masks
	b.mu.RLock()
	row, ok := b.sessionMasks[[2]string{machineID, sessionID}]
	b.mu.RUnlock()
	if !ok {
		return "", ""
	}
	return row.MaskID, row.MaskName
}

// decorateSessionMasks stamps cached mask metadata onto each listed session row without blocking on DB.
func (s *Service) decorateSessionMasks(machine string, list []proto.Session) {
	b := &s.masks
	b.mu.RLock()
	if len(b.sessionMasks) == 0 {
		b.mu.RUnlock()
		return
	}
	for i := range list {
		if row, ok := b.sessionMasks[[2]string{machine, list[i].SessionID}]; ok && row.MaskID != "" {
			list[i].SetMask(row.MaskID, row.MaskName)
		}
	}
	b.mu.RUnlock()
}

const (
	// 自愈错误提示中最多展示的可用面具条数，避免超长列表淹没上下文
	maxAvailableMaskHintItems = 20
	// 单条面具 description 在自愈提示中的最大展示字符数
	maxAvailableMaskDescRunes = 120
)

// formatAvailableMasksHint 将可用人格面具格式化为简洁、按 description 挑选的自愈清单。
func formatAvailableMasksHint(masks []db.AgentMask) string {
	var b strings.Builder
	limit := min(len(masks), maxAvailableMaskHintItems)
	for i := 0; i < limit; i++ {
		m := masks[i]
		b.WriteString("\n- ")
		b.WriteString(m.ID)
		if name := oneLine(m.Name); name != "" && name != m.ID {
			b.WriteString(" (")
			b.WriteString(name)
			b.WriteByte(')')
		}
		if desc := clip(oneLine(m.Description), maxAvailableMaskDescRunes); desc != "" {
			b.WriteString(": ")
			b.WriteString(desc)
		}
	}
	if len(masks) > limit {
		fmt.Fprintf(&b, "\n... and %d more (call agent_masks to list all)", len(masks)-limit)
	}
	return b.String()
}

// errUnknownAgentMask 标识调用方显式指定了不存在的人格面具，用于 HTTP 入口映射为 400 Bad Request。
var errUnknownAgentMask = errors.New("unknown agent mask")

// unknownAgentMaskError 生成未知面具的自愈错误提示，附上当前可用面具的 id、name 与 description。
func (s *Service) unknownAgentMaskError(ctx context.Context, maskID string) error {
	masks, err := s.listAgentMasks(ctx)
	if err != nil || len(masks) == 0 {
		return fmt.Errorf("%w %q (no agent masks are configured in this instance; omit mask to use the default configuration)", errUnknownAgentMask, maskID)
	}
	return fmt.Errorf("%w %q. Pick one of the configured masks based on its description (call agent_masks for full details):%s", errUnknownAgentMask, maskID, formatAvailableMasksHint(masks))
}

// resolveRequiredMaskForDispatch 用于模型派发/启动 Agent 入口（task_plan、agent_start、task_spawn）：
// 当实例存在可用人格面具时强制要求指定 mask，漏传或传错均返回带可用面具列表的自愈错误；
// 当实例尚未配置任何面具（0 masks）时平滑降级放行，不阻塞启动。
func (s *Service) resolveRequiredMaskForDispatch(ctx context.Context, maskID string) (db.AgentMask, string, error) {
	maskID = strings.TrimSpace(maskID)
	if maskID == "" {
		masks, err := s.listAgentMasks(ctx)
		if err != nil {
			return db.AgentMask{}, "", err
		}
		if len(masks) == 0 {
			// 零面具实例平滑降级：不阻塞启动，照常走默认配置
			return db.AgentMask{}, "", nil
		}
		return db.AgentMask{}, "", fmt.Errorf("mask is required because agent masks are configured in this instance. Choose the most suitable mask id based on its description (call agent_masks for full details):%s", formatAvailableMasksHint(masks))
	}
	return s.resolveMaskForStart(ctx, maskID)
}

// resolveMaskForStart 按 maskID 解析人格面具并渲染结构化 <agent_mask> 上下文块。
// maskID 为空时返回零值与 nil（用于人类 GUI 入口或历史计划回放）；传错未知 mask 时返回自愈提示。
func (s *Service) resolveMaskForStart(ctx context.Context, maskID string) (db.AgentMask, string, error) {
	maskID = strings.TrimSpace(maskID)
	if maskID == "" {
		return db.AgentMask{}, "", nil
	}
	mask, err := s.getAgentMask(ctx, maskID)
	if errors.Is(err, db.ErrNotFound) {
		return db.AgentMask{}, "", s.unknownAgentMaskError(ctx, maskID)
	}
	if err != nil {
		return db.AgentMask{}, "", err
	}
	skills := make([]prompts.AgentMaskSkill, 0, len(mask.Skills))
	for _, slug := range mask.Skills {
		slug = strings.TrimSpace(slug)
		if slug == "" {
			continue
		}
		sk, err := s.getAgentSkill(ctx, slug)
		if err == nil {
			skills = append(skills, prompts.AgentMaskSkill{
				ID:          sk.ID,
				Name:        sk.Name,
				Description: sk.Description,
				Content:     sk.Content,
				Source:      "managed",
			})
			continue
		}
		if errors.Is(err, db.ErrNotFound) {
			skills = append(skills, prompts.AgentMaskSkill{
				ID:     slug,
				Source: "filesystem",
			})
			continue
		}
		return db.AgentMask{}, "", err
	}
	rendered := prompts.RenderAgentMaskContext(prompts.AgentMaskContext{
		ID:           mask.ID,
		Name:         mask.Name,
		SystemPrompt: mask.SystemPrompt,
		Skills:       skills,
		Plugins:      mask.Plugins,
	})
	return mask, rendered, nil
}

// applyMaskToStart applies mask defaults using strict precedence: explicit > mask > tier / profile / system default.
// explicitLauncher is the caller's original launcher before mask defaults are applied.
func applyMaskToStart(mask db.AgentMask, explicitLauncher string, launcher, model, effort, permissionMode *string) {
	if mask.ID == "" {
		return
	}
	explicitLauncher = strings.TrimSpace(explicitLauncher)
	if launcher != nil && strings.TrimSpace(*launcher) == "" && mask.Launcher != "" {
		*launcher = mask.Launcher
	}
	if model != nil && strings.TrimSpace(*model) == "" && mask.Model != "" {
		if explicitLauncher == "" || explicitLauncher == mask.Launcher || mask.Launcher == "" {
			*model = mask.Model
		}
	}
	if effort != nil && strings.TrimSpace(*effort) == "" && mask.Effort != "" {
		*effort = mask.Effort
	}
	if permissionMode != nil && strings.TrimSpace(*permissionMode) == "" {
		if mask.PermissionMode != "" {
			*permissionMode = mask.PermissionMode
		} else if mask.Readonly {
			*permissionMode = "plan"
		}
	}
}

// injectMaskContext injects rendered mask context cleanly into params["task_instructions"] (prepending if already set).
// When supportsTaskInstructions is false (older node), falls back to appending to params["prompt"].
func injectMaskContext(params map[string]any, block string, supportsTaskInstructions bool) {
	block = strings.TrimSpace(block)
	if block == "" || params == nil {
		return
	}
	if supportsTaskInstructions {
		existing, _ := params["task_instructions"].(string)
		existing = strings.TrimSpace(existing)
		if existing != "" {
			params["task_instructions"] = block + "\n\n" + existing
		} else {
			params["task_instructions"] = block
		}
		return
	}
	prompt, _ := params["prompt"].(string)
	if strings.TrimSpace(prompt) != "" {
		params["prompt"] = prompt + "\n\n" + block
	} else {
		params["prompt"] = block
	}
}

func (s *Service) toolAgentMasks(ctx context.Context, args json.RawMessage) (string, error) {
	var a struct {
		Op string `json:"op"`
		ID string `json:"id"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return "", fmt.Errorf("invalid agent_masks arguments: %w", err)
		}
	}
	op := strings.TrimSpace(a.Op)
	if op == "" {
		op = "list"
	}
	switch op {
	case "list":
		masks, err := s.listAgentMasks(ctx)
		if err != nil {
			return "", err
		}
		if masks == nil {
			masks = []db.AgentMask{}
		}
		raw, err := json.Marshal(map[string]any{"masks": masks})
		return string(raw), err
	case "get":
		id := strings.TrimSpace(a.ID)
		if id == "" {
			return "", errors.New("agent_masks get requires id")
		}
		mask, err := s.getAgentMask(ctx, id)
		if errors.Is(err, db.ErrNotFound) {
			return "", s.unknownAgentMaskError(ctx, id)
		}
		if err != nil {
			return "", err
		}
		raw, err := json.Marshal(map[string]any{"mask": mask})
		return string(raw), err
	default:
		return "", fmt.Errorf("unsupported agent_masks op %q (use list or get)", op)
	}
}

const (
	// 动态快照中最多展示的人格面具摘要数，避免挤压其他状态区块预算
	snapshotAgentMaskLimit     = 12
	snapshotAgentMaskDescRunes = 60
)

// snapshotAgentMasks 返回动态快照所需的轻量人格面具摘要；零面具或读取失败时返回 nil，保证零开销与向后兼容。
func (s *Service) snapshotAgentMasks(ctx context.Context) ([]prompts.SnapshotAgentMask, int) {
	masks, err := s.listAgentMasks(ctx)
	if err != nil || len(masks) == 0 {
		return nil, 0
	}
	limit := min(len(masks), snapshotAgentMaskLimit)
	out := make([]prompts.SnapshotAgentMask, 0, limit)
	for i := 0; i < limit; i++ {
		m := masks[i]
		name := oneLine(m.Name)
		if name == m.ID {
			name = ""
		}
		out = append(out, prompts.SnapshotAgentMask{
			ID:          m.ID,
			Name:        name,
			Description: clip(oneLine(m.Description), snapshotAgentMaskDescRunes),
		})
	}
	return out, len(masks)
}

func (s *Service) toolAgentMasksResult(ctx context.Context, args json.RawMessage) proto.ToolResult {
	text, err := s.toolAgentMasks(ctx, args)
	if err != nil {
		return proto.TextResult(err.Error(), true)
	}
	return proto.TextResult(text, false)
}
