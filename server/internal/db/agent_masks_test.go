package db

import (
	"context"
	"errors"
	"slices"
	"testing"
	"time"
)

func TestAgentSkillsAndMasksCRUD(t *testing.T) {
	d := open(t)
	ctx := context.Background()

	// Empty lists return non-nil empty slices.
	if skills, err := d.ListAgentSkills(ctx); err != nil || len(skills) != 0 {
		t.Fatalf("ListAgentSkills empty: %v, %v", skills, err)
	}
	if masks, err := d.ListAgentMasks(ctx); err != nil || len(masks) != 0 {
		t.Fatalf("ListAgentMasks empty: %v, %v", masks, err)
	}

	// Skill CRUD.
	sk, err := d.CreateAgentSkill(ctx, AgentSkill{
		ID:          "go-testing",
		Name:        "Go Testing",
		Description: "Write table-driven Go tests",
		Content:     "Always run go test -race.",
		Tags:        []string{"go", "testing"},
	})
	if err != nil {
		t.Fatalf("CreateAgentSkill: %v", err)
	}
	if sk.ID != "go-testing" || sk.Source != "managed" || !slices.Equal(sk.Tags, []string{"go", "testing"}) {
		t.Fatalf("unexpected created skill: %+v", sk)
	}
	if _, err := d.CreateAgentSkill(ctx, AgentSkill{ID: "go-testing", Name: "Duplicate"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate skill err = %v, want ErrConflict", err)
	}

	gotSkill, err := d.GetAgentSkill(ctx, "go-testing")
	if err != nil || gotSkill.Content != "Always run go test -race." {
		t.Fatalf("GetAgentSkill: %+v, %v", gotSkill, err)
	}
	if _, err := d.GetAgentSkill(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing skill err = %v, want ErrNotFound", err)
	}

	updatedSkill, err := d.UpdateAgentSkill(ctx, AgentSkill{
		ID:          "go-testing",
		Name:        "Go Testing v2",
		Description: "Updated description",
		Content:     "Run go test -count=1.",
		Tags:        []string{"go"},
		Source:      "managed",
	})
	if err != nil || updatedSkill.Name != "Go Testing v2" || !slices.Equal(updatedSkill.Tags, []string{"go"}) {
		t.Fatalf("UpdateAgentSkill: %+v, %v", updatedSkill, err)
	}
	if _, err := d.UpdateAgentSkill(ctx, AgentSkill{ID: "missing", Name: "X"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing skill err = %v, want ErrNotFound", err)
	}

	// Mask CRUD.
	m, err := d.CreateAgentMask(ctx, AgentMask{
		ID:             "reviewer",
		Name:           "Code Reviewer",
		Description:    "Reviews PRs carefully",
		Icon:           "shield",
		Color:          "#3b82f6",
		Launcher:       "codex",
		Model:          "gpt-5",
		Effort:         "high",
		PermissionMode: "plan",
		Readonly:       true,
		Skills:         []string{"go-testing", "fs-lint"},
		Plugins:        []string{"git-diff"},
		SystemPrompt:   "Focus on correctness and edge cases.",
	})
	if err != nil {
		t.Fatalf("CreateAgentMask: %v", err)
	}
	if m.ID != "reviewer" || !m.Readonly || !slices.Equal(m.Skills, []string{"go-testing", "fs-lint"}) {
		t.Fatalf("unexpected created mask: %+v", m)
	}
	if _, err := d.CreateAgentMask(ctx, AgentMask{ID: "reviewer", Name: "Dup"}); !errors.Is(err, ErrConflict) {
		t.Fatalf("duplicate mask err = %v, want ErrConflict", err)
	}

	gotMask, err := d.GetAgentMask(ctx, "reviewer")
	if err != nil || gotMask.SystemPrompt != "Focus on correctness and edge cases." {
		t.Fatalf("GetAgentMask: %+v, %v", gotMask, err)
	}
	if _, err := d.GetAgentMask(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing mask err = %v, want ErrNotFound", err)
	}

	updatedMask, err := d.UpdateAgentMask(ctx, AgentMask{
		ID:             "reviewer",
		Name:           "Senior Reviewer",
		Launcher:       "claude",
		Model:          "claude-opus-4-6",
		Effort:         "max",
		PermissionMode: "bypassPermissions",
		Readonly:       false,
		Skills:         []string{"go-testing"},
		Plugins:        []string{},
		SystemPrompt:   "Check security and performance.",
	})
	if err != nil || updatedMask.Name != "Senior Reviewer" || updatedMask.Readonly || updatedMask.Launcher != "claude" {
		t.Fatalf("UpdateAgentMask: %+v, %v", updatedMask, err)
	}
	if _, err := d.UpdateAgentMask(ctx, AgentMask{ID: "missing", Name: "X"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("update missing mask err = %v, want ErrNotFound", err)
	}

	// Session masks persistence.
	now := time.Now().UTC().Truncate(time.Microsecond)
	if err := d.UpsertSessionMask(ctx, SessionMask{
		MachineID: "box",
		SessionID: "sess-1",
		MaskID:    "reviewer",
		MaskName:  "Senior Reviewer",
		UpdatedAt: now,
	}); err != nil {
		t.Fatalf("UpsertSessionMask: %v", err)
	}
	sm, err := d.GetSessionMask(ctx, "box", "sess-1")
	if err != nil || sm.MaskID != "reviewer" || sm.MaskName != "Senior Reviewer" {
		t.Fatalf("GetSessionMask: %+v, %v", sm, err)
	}
	if _, err := d.GetSessionMask(ctx, "box", "missing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing session mask err = %v, want ErrNotFound", err)
	}
	listSM, err := d.ListSessionMasks(ctx)
	if err != nil || len(listSM) != 1 || listSM[0].SessionID != "sess-1" {
		t.Fatalf("ListSessionMasks: %+v, %v", listSM, err)
	}

	// todo_agents mask_id and mask_name persistence.
	if err := d.CreateTodo(ctx, TodoRow{ID: "todo-mask-1", Title: "Review task", CreatedAt: now, UpdatedAt: now}); err != nil {
		t.Fatalf("CreateTodo: %v", err)
	}
	linkCtx := WithTodoAgentMask(ctx, "reviewer", "Senior Reviewer")
	if _, err := d.LinkTodoAgentWithSource(linkCtx, "todo-mask-1", "box", "sess-1", "Review task", "/code/app", "claude", "", "manual", "", now); err != nil {
		t.Fatalf("LinkTodoAgentWithSource: %v", err)
	}
	agents, err := d.ListAllTodoAgents(ctx)
	if err != nil || len(agents) != 1 || agents[0].MaskID != "reviewer" || agents[0].MaskName != "Senior Reviewer" {
		t.Fatalf("ListAllTodoAgents mask columns: %+v, %v", agents, err)
	}

	// Delete session mask (unbind main/session mask).
	if err := d.DeleteSessionMask(ctx, "box", "sess-1"); err != nil {
		t.Fatalf("DeleteSessionMask: %v", err)
	}
	if _, err := d.GetSessionMask(ctx, "box", "sess-1"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetSessionMask after delete = %v, want ErrNotFound", err)
	}

	// Delete mask & skill.
	if err := d.DeleteAgentMask(ctx, "reviewer"); err != nil {
		t.Fatalf("DeleteAgentMask: %v", err)
	}
	if err := d.DeleteAgentMask(ctx, "reviewer"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing mask err = %v, want ErrNotFound", err)
	}
	if err := d.DeleteAgentSkill(ctx, "go-testing"); err != nil {
		t.Fatalf("DeleteAgentSkill: %v", err)
	}
	if err := d.DeleteAgentSkill(ctx, "go-testing"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("delete missing skill err = %v, want ErrNotFound", err)
	}
}
