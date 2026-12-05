package assistant

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	releaseReceiptsNotifiedKey = "assistant.release_receipts_notified"
	releaseReceiptsKeepMax     = 200
)

// releaseReceiptBook 负责对重启后的发布终态回执进行内存 + Postgres 原子去重。
type releaseReceiptBook struct {
	mu       sync.Mutex
	loaded   bool
	notified map[string]time.Time
}

type releaseReceiptsRecord struct {
	Notified map[string]time.Time `json:"notified,omitempty"`
}

// releaseReceiptRequest 处理 extmgr 发来的 assistant.release_receipt 内部 RPC；非本方法返回 ok=false。
func (s *Service) releaseReceiptRequest(ctx context.Context, method string, params json.RawMessage) (any, bool, error) {
	if method != assistantwire.MethodReleaseReceipt {
		return nil, false, nil
	}
	decode := func(out any) error {
		return strictParams(method, params, out)
	}
	return handleAssistantRequest(ctx, assistantwire.ReleaseReceiptMethod, decode, s.handleReleaseReceipt)
}

func (s *Service) loadReleaseReceiptsLocked(ctx context.Context) error {
	b := &s.releaseReceipts
	if b.loaded {
		return nil
	}
	if b.notified == nil {
		b.notified = map[string]time.Time{}
	}
	st := s.store()
	if st == nil {
		b.loaded = true
		return nil
	}
	var rec releaseReceiptsRecord
	if _, err := st.Setting(ctx, releaseReceiptsNotifiedKey, &rec); err != nil {
		return err
	}
	for k, v := range rec.Notified {
		if k != "" {
			b.notified[k] = v
		}
	}
	b.loaded = true
	return nil
}

func (s *Service) saveReleaseReceiptsLocked(ctx context.Context) error {
	b := &s.releaseReceipts
	// 仅保留最近的 releaseReceiptsKeepMax 条去重记录，防止设置行无限增长。
	if len(b.notified) > releaseReceiptsKeepMax {
		type entry struct {
			id string
			at time.Time
		}
		list := make([]entry, 0, len(b.notified))
		for k, v := range b.notified {
			list = append(list, entry{id: k, at: v})
		}
		slices.SortFunc(list, func(a, b entry) int {
			if !a.at.Equal(b.at) {
				if a.at.After(b.at) {
					return -1
				}
				return 1
			}
			return strings.Compare(b.id, a.id)
		})
		trimmed := make(map[string]time.Time, releaseReceiptsKeepMax)
		for _, it := range list[:releaseReceiptsKeepMax] {
			trimmed[it.id] = it.at
		}
		b.notified = trimmed
	}
	st := s.store()
	if st == nil {
		return nil
	}
	return st.PutSetting(ctx, releaseReceiptsNotifiedKey, releaseReceiptsRecord{Notified: b.notified})
}

// handleReleaseReceipt 原子去重并向 Owner 推送通知 + 按 notify_target 幂等回报对话上下文。
func (s *Service) handleReleaseReceipt(ctx context.Context, p assistantwire.ReleaseReceiptParams) (assistantwire.ReleaseReceiptResult, error) {
	jobID := strings.TrimSpace(string(p.JobID))
	if jobID == "" {
		return assistantwire.ReleaseReceiptResult{}, errors.New("job_id is required")
	}

	b := &s.releaseReceipts
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := s.loadReleaseReceiptsLocked(ctx); err != nil {
		return assistantwire.ReleaseReceiptResult{}, err
	}
	if _, seen := b.notified[jobID]; seen {
		return assistantwire.ReleaseReceiptResult{Duplicate: true}, nil
	}

	lang := s.lang(ctx)
	title, body, level := formatReleasePush(lang, p)
	notif := Notification{
		ID:        "release:" + jobID,
		Title:     title,
		Body:      body,
		Level:     level,
		DeviceID:  string(p.OriginMachine),
		SessionID: string(p.OriginSession),
	}

	var pushErr error
	pushOK := false
	if s.hub != nil {
		var res NotifyResult
		res, pushErr = s.pushResult(ctx, notif)
		if pushErr == nil {
			pushOK = true
			s.recordNotification(ctx, notificationEntry{
				id:         notif.ID,
				kind:       assistantwire.NotificationKindNotifyUser,
				source:     "release_receipt",
				title:      title,
				body:       body,
				machineID:  string(p.OriginMachine),
				sessionID:  string(p.OriginSession),
				held:       res.Held,
				heldReason: res.Reason,
			})
		} else {
			s.logf("release receipt push %s failed: %v", jobID, pushErr)
		}
	}

	handoffOK := false
	var handoffErr error
	target := strings.TrimSpace(string(p.NotifyTarget))
	if target == "" {
		target = "origin_or_main"
	}
	if target != "push_only" {
		msgText := formatReleaseHandoff(lang, p)
		op := "release-receipt:" + jobID
		originRef := SessionRef{
			MachineID: s.canonical(strings.TrimSpace(string(p.OriginMachine))),
			SessionID: strings.TrimSpace(string(p.OriginSession)),
		}
		if target == "origin_or_main" && originRef.MachineID != "" && originRef.SessionID != "" {
			if err := s.sendHandoffTo(ctx, originRef, msgText, op); err == nil {
				handoffOK = true
			} else {
				s.logf("release receipt handoff to origin %s/%s failed, falling back to main: %v", originRef.MachineID, short(originRef.SessionID), err)
				if _, err2 := s.sendHandoff(ctx, msgText, op); err2 == nil {
					handoffOK = true
				} else {
					handoffErr = err2
				}
			}
		} else {
			if _, err := s.sendHandoff(ctx, msgText, op); err == nil {
				handoffOK = true
			} else {
				handoffErr = err
			}
		}
		if handoffErr != nil {
			s.logf("release receipt handoff %s failed: %v", jobID, handoffErr)
		}
	}

	// 若所有启用通道均投递失败（例如服务刚重启总线尚未就绪），不写入去重键，让 extmgr 短暂退避重试。
	if !pushOK && !handoffOK {
		if pushErr != nil {
			return assistantwire.ReleaseReceiptResult{}, pushErr
		}
		if handoffErr != nil {
			return assistantwire.ReleaseReceiptResult{}, handoffErr
		}
		return assistantwire.ReleaseReceiptResult{}, errors.New("release receipt could not be delivered to any channel")
	}

	b.notified[jobID] = time.Now().UTC()
	if err := s.saveReleaseReceiptsLocked(ctx); err != nil {
		s.logf("release receipt save dedupe %s: %v", jobID, err)
	}
	return assistantwire.ReleaseReceiptResult{Delivered: true}, nil
}

func formatReleasePush(lang i18n.Lang, p assistantwire.ReleaseReceiptParams) (title, body, level string) {
	shortCommit := p.Commit
	if len(shortCommit) > 12 {
		shortCommit = shortCommit[:12]
	}
	args := i18n.Args{
		"job":     string(p.JobID),
		"action":  cmp.Or(string(p.Action), "deploy"),
		"ref":     cmp.Or(p.Ref, "-"),
		"commit":  cmp.Or(shortCommit, "-"),
		"version": cmp.Or(p.TargetVersion, p.PreviousVersion, "-"),
		"backup":  cmp.Or(string(p.BackupID), "-"),
		"detail":  cmp.Or(string(p.Failure), "-"),
	}
	switch string(p.Status) {
	case "succeeded":
		return i18n.T(lang, "assistant-release_receipt.title_succeeded"),
			i18n.T(lang, "assistant-release_receipt.body_succeeded", args),
			""
	case "rolled_back":
		return i18n.T(lang, "assistant-release_receipt.title_rolled_back"),
			i18n.T(lang, "assistant-release_receipt.body_rolled_back", args),
			assistantwire.LevelP0
	default:
		return i18n.T(lang, "assistant-release_receipt.title_failed"),
			i18n.T(lang, "assistant-release_receipt.body_failed", args),
			assistantwire.LevelP0
	}
}

func formatReleaseHandoff(lang i18n.Lang, p assistantwire.ReleaseReceiptParams) string {
	shortCommit := p.Commit
	if len(shortCommit) > 12 {
		shortCommit = shortCommit[:12]
	}
	lines := []string{
		i18n.T(lang, "assistant-release_receipt.handoff_header", i18n.Args{
			"job":    string(p.JobID),
			"action": cmp.Or(string(p.Action), "deploy"),
			"status": string(p.Status),
		}),
	}
	if p.Ref != "" || shortCommit != "" {
		lines = append(lines, i18n.T(lang, "assistant-release_receipt.handoff_ref", i18n.Args{
			"ref":    cmp.Or(p.Ref, "-"),
			"commit": cmp.Or(shortCommit, "-"),
		}))
	}
	if p.PreviousVersion != "" || p.TargetVersion != "" {
		lines = append(lines, i18n.T(lang, "assistant-release_receipt.handoff_version", i18n.Args{
			"prev":   cmp.Or(p.PreviousVersion, "-"),
			"target": cmp.Or(p.TargetVersion, "-"),
		}))
	}
	if p.BackupID != "" {
		lines = append(lines, i18n.T(lang, "assistant-release_receipt.handoff_backup", i18n.Args{
			"backup": string(p.BackupID),
		}))
	}
	if p.Failure != "" {
		lines = append(lines, i18n.T(lang, "assistant-release_receipt.handoff_error", i18n.Args{
			"detail": string(p.Failure),
		}))
	}
	if p.LogFile != "" {
		lines = append(lines, i18n.T(lang, "assistant-release_receipt.handoff_log", i18n.Args{
			"log": p.LogFile,
		}))
	}
	return strings.Join(lines, "\n")
}
