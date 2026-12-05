package assistant

import (
	"cmp"
	"context"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	agentTreeRootID      assistantwire.AgentTreeNodeID = "root"
	agentTreeActivityMax                               = 140
	agentTreePreviewMax                                = 220
)

var (
	agentTreeInjectedBlockRes = []*lazyre.Regexp{
		lazyre.New(`(?is)<agent_mask\b[^>]*>[\s\S]*?</agent_mask>`),
		lazyre.New(`(?is)<persona-context\b[^>]*>[\s\S]*?</persona-context>`),
		lazyre.New(`(?is)<system-reminder\b[^>]*>[\s\S]*?</system-reminder>`),
		lazyre.New(`(?is)<workspace_repositories\b[^>]*>[\s\S]*?</workspace_repositories>`),
		lazyre.New(`(?is)<task_instructions\b[^>]*>[\s\S]*?</task_instructions>`),
		lazyre.New(`(?is)<skill\b[^>]*>[\s\S]*?</skill>`),
	}
	agentTreeUnclosedBlockRes = []*lazyre.Regexp{
		lazyre.New(`(?is)<agent_mask\b[^>]*>[\s\S]*$`),
		lazyre.New(`(?is)<persona-context\b[^>]*>[\s\S]*$`),
		lazyre.New(`(?is)<system-reminder\b[^>]*>[\s\S]*$`),
		lazyre.New(`(?is)<workspace_repositories\b[^>]*>[\s\S]*$`),
		lazyre.New(`(?is)<task_instructions\b[^>]*>[\s\S]*$`),
		lazyre.New(`(?is)<skill\b[^>]*>[\s\S]*$`),
	}
	agentTreeHTMLTagRe       = lazyre.New(`</?[a-zA-Z][a-zA-Z0-9_:-]*(?:\s[^<>]*)?/?>`)
	agentTreeFenceLineRe     = lazyre.New("(?m)^[ \t]*```[^\\n]*$")
	agentTreeHeadingPrefixRe = lazyre.New(`(?m)^[ \t]*#{1,6}[ \t]+`)
	agentTreeQuotePrefixRe   = lazyre.New(`(?m)^[ \t]*>[ \t]*`)
	agentTreeMDLinkRe        = lazyre.New(`\[([^\]]+)\]\([^)]+\)`)
)

func (s *Service) agentTreeRoutes() {
	s.handle("GET /api/v1/agents/tree", func(w http.ResponseWriter, r *http.Request) {
		includeDone := parseAgentTreeBoolParam(r.URL.Query().Get("include_done"))
		if err := s.ensureTodosLoaded(r.Context()); err != nil {
			s.logf("agent tree: load todos: %v", err)
		}
		resp := s.buildAgentTree(r.Context(), includeDone, time.Now().UTC())
		apierr.WriteJSON(w, resp)
	})
}

func parseAgentTreeBoolParam(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "yes":
		return true
	default:
		return false
	}
}

func agentTreeNodeID(machine, session string) assistantwire.AgentTreeNodeID {
	if machine == "" {
		return assistantwire.AgentTreeNodeID(session)
	}
	return assistantwire.AgentTreeNodeID(machine + "/" + session)
}

type agentTreeTodoSnap struct {
	id             wireids.TodoID
	title          string
	origin         string
	conversation   string
	phase          assistantwire.TaskPhase
	stage          string
	waitReason     string
	waitOn         assistantwire.WaitKind
	hasWait        bool
	supervisor     string
	supState       string
	supHasWaits    bool
	progressLine   string
	progressText   string
	progressDetail string
	doneReason     string
	startErr       string
	done           bool
	cancelled      bool
	updatedAt      time.Time
	doneAt         time.Time
	cancelledAt    time.Time
	agentActive    bool
	agentTitle     string
	agentCwd       string
	agentSource    string
	agentVia       string
	agentMask      proto.AgentMaskID
	agentMaskName  string
	agentStartErr  string
	agentLinkedAt  time.Time
}

type agentTreeEntry struct {
	node     assistantwire.AgentTreeNode
	sess     proto.Session
	hasSess  bool
	todo     *agentTreeTodoSnap
	lineage  agentLineage
	archived bool
	isMain   bool
	machine  wireids.MachineID
	session  wireids.SessionID
}

func (s *Service) buildAgentTree(ctx context.Context, includeDone bool, now time.Time) assistantwire.AgentTreeResponse {
	s.ensureSessionMasksLoaded(ctx)

	masksByID := make(map[string]db.AgentMask)
	if list, err := s.listAgentMasks(ctx); err == nil {
		for _, m := range list {
			if m.ID != "" {
				masksByID[m.ID] = m
			}
		}
	}

	mainSession, mainMachine := s.agentTreeMainConversation(ctx)
	mainMaskID := strings.TrimSpace(s.settings(ctx).MainMask)
	convTitles, _ := s.conversationTitles()

	sessions := s.collectAgentTreeSessions(ctx)
	subagents := s.snapshotSubagentLinks()

	// Snapshot todo associations, synthetic offline/historical todo agents, and authoritative lineage under one lock.
	sessionTodos, syntheticTodos, lineages := s.snapshotAgentTreeTodosAndLineage(sessions, subagents)

	entries := make(map[assistantwire.AgentTreeNodeID]*agentTreeEntry, len(sessions)+len(syntheticTodos))
	convBySession := make(map[string]assistantwire.AgentTreeNodeID)

	// 1. Build entries for collected sessions.
	for _, sess := range sessions {
		machine := s.canonical(sess.MachineID)
		sid := sess.SessionID
		if sid == "" {
			continue
		}
		key := [2]string{machine, sid}
		id := agentTreeNodeID(machine, sid)
		if _, exists := entries[id]; exists {
			continue
		}
		td := sessionTodos[key]
		lin := lineages[key]
		entry := s.buildSessionTreeEntry(id, machine, sess, td, lin, masksByID, convTitles, mainSession, mainMachine, mainMaskID)
		entries[id] = entry
		if entry.node.Kind == assistantwire.AgentTreeKindConversation {
			if existing, ok := convBySession[sid]; !ok || entry.isMain || id < existing {
				convBySession[sid] = id
			}
		}
	}

	// 2. Build entries for todo agents whose sessions are absent from the live session inventory.
	for key, td := range syntheticTodos {
		machine, sid := key[0], key[1]
		if sid == "" {
			continue
		}
		id := agentTreeNodeID(machine, sid)
		if _, exists := entries[id]; exists {
			continue
		}
		lin := lineages[key]
		entries[id] = s.buildSyntheticTodoTreeEntry(id, machine, sid, td, lin, masksByID)
	}

	// 3. Resolve parent IDs for every non-root entry.
	parentOf := make(map[assistantwire.AgentTreeNodeID]assistantwire.AgentTreeNodeID, len(entries))
	for id, entry := range entries {
		parentOf[id] = s.resolveAgentTreeParent(id, entry, entries, convBySession, subagents)
	}

	// 4. Validate parent links: detect and break cycles cleanly, and attach orphans to root.
	allIDs := make([]assistantwire.AgentTreeNodeID, 0, len(entries))
	for id := range entries {
		allIDs = append(allIDs, id)
	}
	slices.Sort(allIDs)

	verified := make(map[assistantwire.AgentTreeNodeID]bool, len(entries))
	for _, start := range allIDs {
		if verified[start] {
			continue
		}
		inPath := make(map[assistantwire.AgentTreeNodeID]bool)
		pathOrder := make([]assistantwire.AgentTreeNodeID, 0, 8)
		curr := start
		for curr != agentTreeRootID {
			if verified[curr] {
				break
			}
			inPath[curr] = true
			pathOrder = append(pathOrder, curr)
			p := parentOf[curr]
			if p == "" || p == agentTreeRootID || p == curr {
				parentOf[curr] = agentTreeRootID
				break
			}
			if _, ok := entries[p]; !ok {
				// Orphan fallback: parent does not exist in node map.
				parentOf[curr] = agentTreeRootID
				break
			}
			if inPath[p] {
				// Cycle detected: break cleanly by attaching the cycle entry point to root.
				parentOf[p] = agentTreeRootID
				break
			}
			curr = p
		}
		for _, n := range pathOrder {
			verified[n] = true
		}
	}

	// 5. Build adjacency lists from validated parent links.
	childrenByParent := make(map[assistantwire.AgentTreeNodeID][]assistantwire.AgentTreeNodeID, len(entries)+1)
	for _, id := range allIDs {
		p := parentOf[id]
		if p == "" {
			p = agentTreeRootID
		}
		childrenByParent[p] = append(childrenByParent[p], id)
	}

	// 6. Recursively assemble, prune, sort, and aggregate counts bottom-up.
	hiddenDone := 0
	var assemble func(id assistantwire.AgentTreeNodeID, parentID assistantwire.AgentTreeNodeID, depth int) (assistantwire.AgentTreeNode, bool)
	assemble = func(id assistantwire.AgentTreeNodeID, parentID assistantwire.AgentTreeNodeID, depth int) (assistantwire.AgentTreeNode, bool) {
		entry := entries[id]
		node := entry.node
		node.ParentID = parentID
		node.Depth = depth

		rawKids := childrenByParent[id]
		kids := make([]assistantwire.AgentTreeNode, 0, len(rawKids))
		for _, kidID := range rawKids {
			kidNode, keep := assemble(kidID, id, depth+1)
			if keep {
				kids = append(kids, kidNode)
			}
		}

		if !includeDone && len(kids) == 0 && (node.Status == assistantwire.AgentTreeStatusDone || entry.archived) {
			if node.Status == assistantwire.AgentTreeStatusDone {
				hiddenDone++
			}
			return assistantwire.AgentTreeNode{}, false
		}

		sortAgentTreeChildren(kids, false, entries)
		node.Children = kids
		populateAgentTreeCounts(&node)
		return node, true
	}

	rootKidsRaw := childrenByParent[agentTreeRootID]
	rootKids := make([]assistantwire.AgentTreeNode, 0, len(rootKidsRaw))
	for _, kidID := range rootKidsRaw {
		kidNode, keep := assemble(kidID, agentTreeRootID, 1)
		if keep {
			rootKids = append(rootKids, kidNode)
		}
	}
	sortAgentTreeChildren(rootKids, true, entries)

	root := assistantwire.AgentTreeNode{
		ID:       agentTreeRootID,
		Kind:     assistantwire.AgentTreeKindRoot,
		Depth:    0,
		Title:    "Root",
		Children: rootKids,
	}
	populateAgentTreeCounts(&root)

	summary := summarizeAgentTree(root.Children)
	if !includeDone && hiddenDone > 0 {
		summary.HiddenDone = hiddenDone
	}
	root.Status = deriveAgentTreeRootStatus(summary)

	return assistantwire.AgentTreeResponse{
		Root:        root,
		Summary:     summary,
		GeneratedAt: now.UTC(),
	}
}

func (s *Service) agentTreeMainConversation(ctx context.Context) (sessionID, machineID string) {
	r := &s.fleet.rep
	r.mu.RLock()
	profile := r.profile
	r.mu.RUnlock()
	if profile != nil && profile.Main != "" {
		return profile.Main, s.canonical(profile.MainMachineID)
	}
	cfg := s.settings(ctx)
	return cfg.Main, s.canonical(cfg.MainMachineID)
}

func (s *Service) collectAgentTreeSessions(ctx context.Context) []proto.Session {
	seen := make(map[[2]string]bool)
	var out []proto.Session

	add := func(machine string, sess proto.Session, forceArchived bool) {
		if sess.SessionID == "" || sess.IsDeleted() {
			return
		}
		mid := s.canonical(cmp.Or(sess.MachineID, machine))
		sess.MachineID = mid
		if forceArchived {
			sess.Archived = true
		}
		key := [2]string{mid, sess.SessionID}
		if seen[key] {
			return
		}
		seen[key] = true
		out = append(out, sess)
	}

	if s.fleetOn() {
		mark := s.archiveMark()
		for _, m := range s.fleetMachines() {
			mid := s.canonical(m.ID)
			shown, archived := s.decoratedApart(m.ID, mark)
			for _, sess := range shown {
				add(mid, sess, false)
			}
			// Include node-listed archived rows and archive-only records so archived ancestors
			// of live children survive before pruning and hidden_done counts stay exact.
			for _, sess := range archived.rows {
				add(mid, sess, true)
			}
			for _, key := range archived.keys {
				add(mid, archiveRow(archived.records[key]), true)
			}
		}
		return out
	}

	// Non-fleet mode (e.g. unit tests with fakeHub).
	byMachine := make(map[string][]proto.Session)
	var machineOrder []string
	recordRaw := func(fallbackMachine string, list []proto.Session) {
		for _, sess := range list {
			if sess.SessionID == "" || sess.IsDeleted() {
				continue
			}
			mid := s.canonical(cmp.Or(sess.MachineID, fallbackMachine))
			sess.MachineID = mid
			key := [2]string{mid, sess.SessionID}
			if seen[key] {
				continue
			}
			seen[key] = true
			if _, ok := byMachine[mid]; !ok {
				machineOrder = append(machineOrder, mid)
			}
			byMachine[mid] = append(byMachine[mid], sess)
		}
	}

	if list, err := s.sessions(ctx, DeviceAll); err == nil && len(list) > 0 {
		recordRaw("", list)
	}
	for _, d := range s.devices(ctx) {
		if d.ID == "" {
			continue
		}
		if list, err := s.sessions(ctx, d.ID); err == nil && len(list) > 0 {
			recordRaw(d.ID, list)
		}
	}

	for _, mid := range machineOrder {
		list := byMachine[mid]
		s.decorateSessionMasks(mid, list)
		s.decorateAgentHierarchy(mid, list)
		out = append(out, list...)
	}
	return out
}

func (s *Service) snapshotAgentTreeTodosAndLineage(
	sessions []proto.Session,
	subagents map[[2]string]subagentLink,
) (
	sessionTodos map[[2]string]*agentTreeTodoSnap,
	syntheticTodos map[[2]string]*agentTreeTodoSnap,
	lineages map[[2]string]agentLineage,
) {
	sessionTodos = make(map[[2]string]*agentTreeTodoSnap)
	syntheticTodos = make(map[[2]string]*agentTreeTodoSnap)
	lineages = make(map[[2]string]agentLineage)

	liveSet := make(map[[2]string]bool, len(sessions))
	rowParents := make(map[[2]string][2]string)
	assistantRefs := make(map[[2]string]bool)
	for i := range sessions {
		sess := &sessions[i]
		if sess.SessionID == "" {
			continue
		}
		mid := s.canonical(sess.MachineID)
		key := [2]string{mid, sess.SessionID}
		liveSet[key] = true
		if sess.Assistant {
			assistantRefs[key] = true
		} else if sess.ParentSessionID != "" {
			pm := s.canonical(cmp.Or(sess.ParentMachineID(), mid))
			rowParents[key] = [2]string{pm, sess.ParentSessionID}
		}
	}

	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()

	makeSnap := func(t *Todo, a TodoAgent) *agentTreeTodoSnap {
		if t == nil {
			return nil
		}
		snap := &agentTreeTodoSnap{
			id:            wireids.TodoID(t.ID),
			title:         strings.TrimSpace(t.Title),
			origin:        strings.TrimSpace(t.Origin),
			conversation:  strings.TrimSpace(t.ConversationID),
			phase:         t.Phase,
			stage:         strings.TrimSpace(t.Stage),
			doneReason:    strings.TrimSpace(t.DoneReason),
			startErr:      strings.TrimSpace(t.StartError),
			done:          t.DoneAt != nil,
			cancelled:     t.Cancelled(),
			updatedAt:     t.UpdatedAt,
			agentActive:   a.active(),
			agentTitle:    strings.TrimSpace(a.Title),
			agentCwd:      a.Cwd,
			agentSource:   a.Source,
			agentVia:      strings.TrimSpace(a.Via),
			agentMask:     proto.AgentMaskID(strings.TrimSpace(a.MaskID)),
			agentMaskName: strings.TrimSpace(a.MaskName),
			agentStartErr: strings.TrimSpace(a.StartError),
			agentLinkedAt: a.LinkedAt,
		}
		if t.DoneAt != nil {
			snap.doneAt = *t.DoneAt
		}
		if t.CancelledAt != nil {
			snap.cancelledAt = *t.CancelledAt
		}
		if t.WaitState != nil {
			snap.hasWait = true
			snap.waitReason = strings.TrimSpace(t.WaitState.Reason)
			snap.waitOn = t.WaitState.WaitingOn
		}
		if t.Supervision != nil {
			snap.supervisor = strings.TrimSpace(t.Supervision.Supervisor)
			snap.supState = strings.TrimSpace(t.Supervision.State)
			snap.supHasWaits = t.Supervision.Waits != nil
			if t.Supervision.Progress != nil {
				snap.progressLine = strings.TrimSpace(t.Supervision.Progress.Line)
				snap.progressText = strings.TrimSpace(t.Supervision.Progress.Text)
				snap.progressDetail = strings.TrimSpace(t.Supervision.Progress.Detail)
			}
		}
		return snap
	}

	// Lookup todo for every live session.
	for i := range sessions {
		sess := &sessions[i]
		if sess.SessionID == "" {
			continue
		}
		mid := s.canonical(sess.MachineID)
		key := [2]string{mid, sess.SessionID}
		if td, ag, ok := s.todoOfSessionLocked(mid, sess.SessionID); ok {
			sessionTodos[key] = makeSnap(td, ag)
		} else if sess.Todo != nil && sess.Todo.ID != "" {
			if td := s.todos.todos[sess.Todo.ID]; td != nil {
				sessionTodos[key] = makeSnap(td, TodoAgent{})
			}
		}
		if !sess.Assistant {
			lineages[key] = s.lineageForSessionLocked(mid, sess.SessionID, subagents, rowParents, assistantRefs, map[[2]string]bool{}, map[string]bool{})
		}
	}

	// Discover offline / historical todo agents missing from live session list.
	missingKeys := make(map[[2]string]bool)
	for _, t := range s.todos.todos {
		if t == nil {
			continue
		}
		for _, a := range t.Agents {
			if a.SessionID == "" || a.DismissedAt != nil {
				continue
			}
			mid := s.canonical(a.MachineID)
			key := [2]string{mid, a.SessionID}
			if liveSet[key] || missingKeys[key] {
				continue
			}
			missingKeys[key] = true
		}
	}
	for key := range missingKeys {
		td, ag, ok := s.todoOfSessionLocked(key[0], key[1])
		if !ok || td == nil || ag.DismissedAt != nil {
			continue
		}
		syntheticTodos[key] = makeSnap(td, ag)
		lineages[key] = s.lineageForSessionLocked(key[0], key[1], subagents, rowParents, assistantRefs, map[[2]string]bool{}, map[string]bool{})
	}

	return sessionTodos, syntheticTodos, lineages
}

func (s *Service) buildSessionTreeEntry(
	id assistantwire.AgentTreeNodeID,
	machine string,
	sess proto.Session,
	td *agentTreeTodoSnap,
	lin agentLineage,
	masksByID map[string]db.AgentMask,
	convTitles map[string]shownTitle,
	mainSession string,
	mainMachine string,
	mainMaskID string,
) *agentTreeEntry {
	kind := assistantwire.AgentTreeKindAgent
	if sess.Assistant {
		kind = assistantwire.AgentTreeKindConversation
	}

	isMain := false
	if kind == assistantwire.AgentTreeKindConversation && mainSession != "" && sess.SessionID == mainSession {
		if mainMachine == "" || machine == mainMachine {
			isMain = true
		}
	}

	// Mask enrichment: session hierarchy -> cached session mask -> TodoAgent -> mask catalog.
	maskID := strings.TrimSpace(sess.MaskID())
	maskName := strings.TrimSpace(sess.MaskName())
	if cachedID, cachedName := s.sessionMask(machine, sess.SessionID); cachedID != "" {
		if maskID == "" {
			maskID = cachedID
		}
		if maskName == "" {
			maskName = cachedName
		}
	}
	if td != nil {
		if maskID == "" && td.agentMask != "" {
			maskID = string(td.agentMask)
		}
		if maskName == "" && td.agentMaskName != "" {
			maskName = td.agentMaskName
		}
	}
	if isMain {
		// 主会话以 Settings.MainMask 为权威事实源（与 effectiveSessionMask 对齐），避免解绑/切换后残留旧记录。
		if mainMaskID == "" {
			maskID, maskName = "", ""
		} else if m, ok := masksByID[mainMaskID]; ok {
			maskID, maskName = m.ID, m.Name
		} else {
			maskID, maskName = "", ""
		}
	}
	var maskIcon, maskColor string
	if maskID != "" {
		if m, ok := masksByID[maskID]; ok {
			maskIcon = m.Icon
			maskColor = m.Color
			if maskName == "" {
				maskName = m.Name
			}
		}
	}

	// Todo metadata.
	var todoID wireids.TodoID
	var todoTitle string
	if td != nil {
		todoID = td.id
		todoTitle = td.title
	} else if sess.Todo != nil {
		todoID = wireids.TodoID(sess.Todo.ID)
		todoTitle = strings.TrimSpace(sess.Todo.Title)
	}

	// Launcher / model / effort with ModelPick fallback.
	launcher := sess.Launcher
	model := sess.Model
	effort := sess.Effort
	if sess.ModelPick != nil {
		launcher = cmp.Or(launcher, sess.ModelPick.Launcher)
		model = cmp.Or(model, sess.ModelPick.Model)
		effort = cmp.Or(effort, sess.ModelPick.Effort)
	}

	// Title resolution.
	convTitle := ""
	if sess.Assistant && convTitles != nil {
		convTitle = strings.TrimSpace(convTitles[sess.SessionID].title)
	}
	agentFallbackTitle := ""
	if td != nil {
		agentFallbackTitle = td.agentTitle
	}
	title := cmp.Or(strings.TrimSpace(sess.Title), convTitle, todoTitle, agentFallbackTitle, sess.SessionID)

	// Cwd resolution.
	cwd := cmp.Or(sess.Cwd, sess.WorkspaceCwd)
	if cwd == "" && td != nil {
		cwd = td.agentCwd
	}

	// UpdatedAt resolution.
	updatedAt := sess.UpdatedAt
	if updatedAt.IsZero() && td != nil {
		updatedAt = agentTreeMaxTime(td.updatedAt, td.agentLinkedAt)
	}
	if !updatedAt.IsZero() {
		updatedAt = updatedAt.UTC()
	}

	status := classifySessionTreeStatus(sess, td)
	activity := extractSessionActivity(sess, td, status)
	preview := extractSessionOutputPreview(sess, td)

	node := assistantwire.AgentTreeNode{
		ID:              id,
		Kind:            kind,
		MachineID:       wireids.MachineID(machine),
		SessionID:       wireids.SessionID(sess.SessionID),
		Title:           title,
		Cwd:             cwd,
		MaskID:          proto.AgentMaskID(maskID),
		MaskName:        maskName,
		MaskIcon:        maskIcon,
		MaskColor:       maskColor,
		Launcher:        launcher,
		Model:           model,
		Effort:          effort,
		Status:          status,
		CurrentActivity: activity,
		OutputPreview:   preview,
		TodoID:          todoID,
		TodoTitle:       todoTitle,
		UpdatedAt:       updatedAt,
		Children:        []assistantwire.AgentTreeNode{},
	}

	return &agentTreeEntry{
		node:     node,
		sess:     sess,
		hasSess:  true,
		todo:     td,
		lineage:  lin,
		archived: sess.Archived,
		isMain:   isMain,
		machine:  wireids.MachineID(machine),
		session:  wireids.SessionID(sess.SessionID),
	}
}

func (s *Service) buildSyntheticTodoTreeEntry(
	id assistantwire.AgentTreeNodeID,
	machine string,
	sid string,
	td *agentTreeTodoSnap,
	lin agentLineage,
	masksByID map[string]db.AgentMask,
) *agentTreeEntry {
	maskID := string(td.agentMask)
	maskName := td.agentMaskName
	if cachedID, cachedName := s.sessionMask(machine, sid); cachedID != "" {
		if maskID == "" {
			maskID = cachedID
		}
		if maskName == "" {
			maskName = cachedName
		}
	}
	var maskIcon, maskColor string
	if maskID != "" {
		if m, ok := masksByID[maskID]; ok {
			maskIcon = m.Icon
			maskColor = m.Color
			if maskName == "" {
				maskName = m.Name
			}
		}
	}

	status := assistantwire.AgentTreeStatusOffline
	if td.done || td.cancelled || !td.agentActive {
		status = assistantwire.AgentTreeStatusDone
	}

	updatedAt := agentTreeMaxTime(td.updatedAt, td.agentLinkedAt, td.doneAt, td.cancelledAt)
	if !updatedAt.IsZero() {
		updatedAt = updatedAt.UTC()
	}

	activity := extractTodoActivity(td, status)
	preview := extractTodoOutputPreview(td)
	title := cmp.Or(td.agentTitle, td.title, sid)

	node := assistantwire.AgentTreeNode{
		ID:              id,
		Kind:            assistantwire.AgentTreeKindAgent,
		MachineID:       wireids.MachineID(machine),
		SessionID:       wireids.SessionID(sid),
		Title:           title,
		Cwd:             td.agentCwd,
		MaskID:          proto.AgentMaskID(maskID),
		MaskName:        maskName,
		MaskIcon:        maskIcon,
		MaskColor:       maskColor,
		Status:          status,
		CurrentActivity: activity,
		OutputPreview:   preview,
		TodoID:          td.id,
		TodoTitle:       td.title,
		UpdatedAt:       updatedAt,
		Children:        []assistantwire.AgentTreeNode{},
	}

	return &agentTreeEntry{
		node:    node,
		todo:    td,
		lineage: lin,
		machine: wireids.MachineID(machine),
		session: wireids.SessionID(sid),
	}
}

func (s *Service) resolveAgentTreeParent(
	id assistantwire.AgentTreeNodeID,
	entry *agentTreeEntry,
	entries map[assistantwire.AgentTreeNodeID]*agentTreeEntry,
	convBySession map[string]assistantwire.AgentTreeNodeID,
	subagents map[[2]string]subagentLink,
) assistantwire.AgentTreeNodeID {
	// Conversations always sit directly under Root as top-level conversations.
	if entry.node.Kind == assistantwire.AgentTreeKindConversation {
		return agentTreeRootID
	}

	machine := string(entry.machine)
	sid := string(entry.session)

	resolveRef := func(ref string) (assistantwire.AgentTreeNodeID, bool) {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			return "", false
		}
		if pm, ps, ok := parseLeaderRef(ref); ok {
			pm = s.canonical(pm)
			cand := agentTreeNodeID(pm, ps)
			if cand == id {
				return "", false
			}
			if _, exists := entries[cand]; exists {
				return cand, true
			}
			if cid, exists := convBySession[ps]; exists && cid != id {
				return cid, true
			}
			return cand, false
		}
		if cid, exists := convBySession[ref]; exists && cid != id {
			return cid, true
		}
		cand := agentTreeNodeID(machine, ref)
		if cand != id {
			if _, exists := entries[cand]; exists {
				return cand, true
			}
		}
		return "", false
	}

	// 1. Explicit ParentSessionID on the session row.
	if entry.hasSess && entry.sess.ParentSessionID != "" {
		pm := s.canonical(cmp.Or(entry.sess.ParentMachineID(), machine))
		cand := agentTreeNodeID(pm, entry.sess.ParentSessionID)
		if cand != id {
			return cand
		}
	}

	// 2. Live subagent index link.
	if link, ok := subagents[[2]string{machine, sid}]; ok && link.ParentSession != "" {
		pm := s.canonical(cmp.Or(link.ParentMachine, machine))
		cand := agentTreeNodeID(pm, link.ParentSession)
		if cand != id {
			return cand
		}
	}

	// 3. Todo / agent lineage relationships.
	if td := entry.todo; td != nil {
		// 3a. Same-task spawned helper (sourceSpawned Via).
		if td.agentSource == sourceSpawned && td.agentVia != "" {
			if cand, ok := resolveRef(td.agentVia); ok || cand != "" {
				return cand
			}
		}
		// 3b. Task supervisor (coding agent leaderRef or assistant conversation).
		if td.supervisor != "" {
			if cand, ok := resolveRef(td.supervisor); ok {
				return cand
			} else if cand != "" {
				// Explicit leaderRef supervisor that is missing: return it so orphan fallback attaches to root.
				return cand
			}
		}
	}

	// 3c. Authoritative computed lineage from agentLineageForSession.
	if entry.lineage.ParentSessionID != "" {
		pm := s.canonical(cmp.Or(entry.lineage.ParentMachineID, machine))
		cand := agentTreeNodeID(pm, entry.lineage.ParentSessionID)
		if cand != id {
			return cand
		}
	}

	// 3d. Todo origin / conversation link (when pointing to a conversation or agent in the tree).
	if td := entry.todo; td != nil {
		if td.origin != "" {
			if cand, ok := resolveRef(td.origin); ok {
				return cand
			}
		}
		if td.conversation != "" {
			if cand, ok := resolveRef(td.conversation); ok {
				return cand
			}
		}
	}

	// 4. FoldedUnder on session hierarchy.
	if entry.hasSess && entry.sess.FoldedUnder() != "" {
		fm := s.canonical(cmp.Or(entry.sess.FoldedUnderMachineID(), machine))
		cand := agentTreeNodeID(fm, entry.sess.FoldedUnder())
		if cand != id {
			return cand
		}
	}

	return agentTreeRootID
}

func classifySessionTreeStatus(sess proto.Session, td *agentTreeTodoSnap) assistantwire.AgentTreeNodeStatus {
	todoOpen := td != nil && !td.done && !td.cancelled
	todoNeedsUser := todoOpen && (td.supState == reviewNeedsUser || td.supState == reviewUserCheck || td.supHasWaits || (td.hasWait && td.waitOn == assistantwire.WaitUser))

	if sess.State == proto.StateNeedsYou || sess.PendingInteractions > 0 || sess.Status == proto.StatusBlocked || sess.AwaitsReply || todoNeedsUser {
		return assistantwire.AgentTreeStatusNeedsUser
	}
	if (!sess.BackgroundWaiting && (sess.State == proto.StateWorking || sess.Status == proto.StatusWorking)) || sess.Starting {
		return assistantwire.AgentTreeStatusWorking
	}
	if sess.BackgroundWaiting || (todoOpen && (td.phase == assistantwire.TaskPhaseWaiting || td.hasWait)) {
		return assistantwire.AgentTreeStatusWaiting
	}
	if sess.TurnError != "" || sess.StartError != "" || sess.Status == proto.StatusInterrupted || (td != nil && td.startErr != "") {
		return assistantwire.AgentTreeStatusError
	}
	if !sess.Assistant && (sess.Archived || (td != nil && (td.done || td.cancelled)) || (sess.Status == proto.StatusDone && sess.Work != nil && sess.Work.Phase == proto.WorkDone)) {
		return assistantwire.AgentTreeStatusDone
	}
	if sess.Status == proto.StatusOffline || sess.State == proto.StateOffline {
		return assistantwire.AgentTreeStatusOffline
	}
	return assistantwire.AgentTreeStatusIdle
}

func extractSessionActivity(sess proto.Session, td *agentTreeTodoSnap, status assistantwire.AgentTreeNodeStatus) string {
	candidates := make([]string, 0, 10)
	if sess.Activity != "" {
		candidates = append(candidates, sess.Activity)
	}
	if status == assistantwire.AgentTreeStatusError {
		candidates = append(candidates, sess.TurnError, sess.StartError)
		if td != nil {
			candidates = append(candidates, td.startErr, td.agentStartErr)
		}
	}
	if sess.AwaitsReply || status == assistantwire.AgentTreeStatusNeedsUser {
		candidates = append(candidates, sess.Asks)
	}
	if td != nil && td.hasWait && td.waitReason != "" {
		candidates = append(candidates, td.waitReason)
	}
	if sess.Work != nil {
		candidates = append(candidates, sess.Work.Line, sess.Work.Wait)
	}
	if td != nil {
		candidates = append(candidates, td.progressLine, td.progressText, string(td.phase), td.stage)
	}
	if sess.Plan != nil {
		candidates = append(candidates, sess.Plan.Current)
	}
	if sess.Goal != nil {
		candidates = append(candidates, sess.Goal.Objective, sess.Goal.Reason)
	}
	for _, raw := range candidates {
		if cleaned := cleanAgentTreeText(raw, agentTreeActivityMax); cleaned != "" {
			return cleaned
		}
	}
	return ""
}

func extractTodoActivity(td *agentTreeTodoSnap, status assistantwire.AgentTreeNodeStatus) string {
	if td == nil {
		return ""
	}
	candidates := make([]string, 0, 6)
	if status == assistantwire.AgentTreeStatusError {
		candidates = append(candidates, td.startErr, td.agentStartErr)
	}
	if td.hasWait && td.waitReason != "" {
		candidates = append(candidates, td.waitReason)
	}
	candidates = append(candidates, td.progressLine, td.progressText, string(td.phase), td.stage)
	for _, raw := range candidates {
		if cleaned := cleanAgentTreeText(raw, agentTreeActivityMax); cleaned != "" {
			return cleaned
		}
	}
	return ""
}

func extractSessionOutputPreview(sess proto.Session, td *agentTreeTodoSnap) string {
	candidates := make([]string, 0, 6)
	candidates = append(candidates, sess.LastText)
	if td != nil {
		candidates = append(candidates, td.progressText, td.progressLine, td.progressDetail, td.doneReason)
	}
	if sess.Work != nil {
		candidates = append(candidates, sess.Work.Line)
	}
	for _, raw := range candidates {
		if cleaned := cleanAgentTreeText(raw, agentTreePreviewMax); cleaned != "" {
			return cleaned
		}
	}
	return ""
}

func extractTodoOutputPreview(td *agentTreeTodoSnap) string {
	if td == nil {
		return ""
	}
	for _, raw := range []string{td.progressText, td.progressLine, td.progressDetail, td.doneReason} {
		if cleaned := cleanAgentTreeText(raw, agentTreePreviewMax); cleaned != "" {
			return cleaned
		}
	}
	return ""
}

// cleanAgentTreeText strips injected XML/HTML markup and markdown formatting noise, collapses whitespace
// into a single clean line, and truncates safely on a rune boundary with an ellipsis.
func cleanAgentTreeText(raw string, maxRunes int) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	for _, re := range agentTreeInjectedBlockRes {
		s = re.ReplaceAllString(s, " ")
	}
	for _, re := range agentTreeUnclosedBlockRes {
		s = re.ReplaceAllString(s, " ")
	}
	s = agentTreeHTMLTagRe.ReplaceAllString(s, " ")
	s = agentTreeFenceLineRe.ReplaceAllString(s, " ")
	s = agentTreeHeadingPrefixRe.ReplaceAllString(s, "")
	s = agentTreeQuotePrefixRe.ReplaceAllString(s, "")
	s = agentTreeMDLinkRe.ReplaceAllString(s, "$1")
	s = strings.NewReplacer("```", " ", "**", "", "__", "", "`", "").Replace(s)

	fields := strings.Fields(s)
	if len(fields) == 0 {
		return ""
	}
	s = strings.Join(fields, " ")
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	if maxRunes == 1 {
		return "…"
	}
	cut := strings.TrimRightFunc(string(runes[:maxRunes-1]), unicode.IsSpace)
	if cut == "" {
		return "…"
	}
	return cut + "…"
}

func isAgentTreeActiveStatus(st assistantwire.AgentTreeNodeStatus) bool {
	switch st {
	case assistantwire.AgentTreeStatusWorking,
		assistantwire.AgentTreeStatusWaiting,
		assistantwire.AgentTreeStatusNeedsUser:
		return true
	default:
		return false
	}
}

func agentTreeStatusPriority(st assistantwire.AgentTreeNodeStatus) int {
	switch st {
	case assistantwire.AgentTreeStatusNeedsUser:
		return 0
	case assistantwire.AgentTreeStatusWorking:
		return 1
	case assistantwire.AgentTreeStatusWaiting:
		return 2
	case assistantwire.AgentTreeStatusError:
		return 3
	case assistantwire.AgentTreeStatusIdle:
		return 4
	case assistantwire.AgentTreeStatusOffline:
		return 5
	case assistantwire.AgentTreeStatusDone:
		return 6
	default:
		return 7
	}
}

func sortAgentTreeChildren(kids []assistantwire.AgentTreeNode, isRootLevel bool, entries map[assistantwire.AgentTreeNodeID]*agentTreeEntry) {
	slices.SortFunc(kids, func(a, b assistantwire.AgentTreeNode) int {
		if isRootLevel {
			aMain := entries[a.ID] != nil && entries[a.ID].isMain
			bMain := entries[b.ID] != nil && entries[b.ID].isMain
			if aMain != bMain {
				if aMain {
					return -1
				}
				return 1
			}
			aHasActive := a.ActiveDescendantCount > 0
			bHasActive := b.ActiveDescendantCount > 0
			if aHasActive != bHasActive {
				if aHasActive {
					return -1
				}
				return 1
			}
		}
		if pa, pb := agentTreeStatusPriority(a.Status), agentTreeStatusPriority(b.Status); pa != pb {
			return cmp.Compare(pa, pb)
		}
		if !a.UpdatedAt.Equal(b.UpdatedAt) {
			if a.UpdatedAt.After(b.UpdatedAt) {
				return -1
			}
			return 1
		}
		return cmp.Compare(a.ID, b.ID)
	})
}

func populateAgentTreeCounts(node *assistantwire.AgentTreeNode) {
	if node.Children == nil {
		node.Children = []assistantwire.AgentTreeNode{}
	}
	node.ChildCount = len(node.Children)
	activeChildren := 0
	descendants := 0
	activeDescendants := 0
	for i := range node.Children {
		c := &node.Children[i]
		descendants += 1 + c.DescendantCount
		if isAgentTreeActiveStatus(c.Status) {
			activeChildren++
			activeDescendants++
		}
		activeDescendants += c.ActiveDescendantCount
	}
	node.ActiveChildCount = activeChildren
	node.DescendantCount = descendants
	node.ActiveDescendantCount = activeDescendants
}

func summarizeAgentTree(children []assistantwire.AgentTreeNode) assistantwire.AgentTreeSummary {
	var sum assistantwire.AgentTreeSummary
	var walk func(nodes []assistantwire.AgentTreeNode)
	walk = func(nodes []assistantwire.AgentTreeNode) {
		for i := range nodes {
			n := &nodes[i]
			sum.Total++
			switch n.Status {
			case assistantwire.AgentTreeStatusWorking:
				sum.Working++
			case assistantwire.AgentTreeStatusWaiting:
				sum.Waiting++
			case assistantwire.AgentTreeStatusNeedsUser:
				sum.NeedsUser++
			case assistantwire.AgentTreeStatusIdle:
				sum.Idle++
			case assistantwire.AgentTreeStatusDone:
				sum.Done++
			case assistantwire.AgentTreeStatusError:
				sum.Error++
			case assistantwire.AgentTreeStatusOffline:
				sum.Offline++
			}
			walk(n.Children)
		}
	}
	walk(children)
	return sum
}

func deriveAgentTreeRootStatus(sum assistantwire.AgentTreeSummary) assistantwire.AgentTreeNodeStatus {
	switch {
	case sum.NeedsUser > 0:
		return assistantwire.AgentTreeStatusNeedsUser
	case sum.Working > 0:
		return assistantwire.AgentTreeStatusWorking
	case sum.Waiting > 0:
		return assistantwire.AgentTreeStatusWaiting
	default:
		return assistantwire.AgentTreeStatusIdle
	}
}

func agentTreeMaxTime(times ...time.Time) time.Time {
	var best time.Time
	for _, t := range times {
		if t.After(best) {
			best = t
		}
	}
	return best
}
