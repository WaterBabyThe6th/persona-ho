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
)

const (
	extensionNoticesNotifiedKey = "assistant.extension_notices_notified"
	extensionNoticesKeepMax     = 200
)

// extensionNoticeBook 负责对任意扩展的异步回执/通知进行内存 + Postgres 原子去重。
type extensionNoticeBook struct {
	mu       sync.Mutex
	loaded   bool
	notified map[string]time.Time
}

type extensionNoticesRecord struct {
	Notified map[string]time.Time `json:"notified,omitempty"`
}

// extensionNoticeRequest 处理 extmgr 发来的 assistant.extension_notice 内部 RPC；非本方法返回 ok=false。
func (s *Service) extensionNoticeRequest(ctx context.Context, method string, params json.RawMessage) (any, bool, error) {
	if method != assistantwire.MethodExtensionNotice {
		return nil, false, nil
	}
	decode := func(out any) error {
		return strictParams(method, params, out)
	}
	return handleAssistantRequest(ctx, assistantwire.ExtensionNoticeMethod, decode, s.handleExtensionNotice)
}

func (s *Service) loadExtensionNoticesLocked(ctx context.Context) error {
	b := &s.extensionNotices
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
	var rec extensionNoticesRecord
	if _, err := st.Setting(ctx, extensionNoticesNotifiedKey, &rec); err != nil {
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

func (s *Service) saveExtensionNoticesLocked(ctx context.Context) error {
	b := &s.extensionNotices
	// 仅保留最近的 extensionNoticesKeepMax 条去重记录，防止设置行无限增长。
	if len(b.notified) > extensionNoticesKeepMax {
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
		trimmed := make(map[string]time.Time, extensionNoticesKeepMax)
		for _, it := range list[:extensionNoticesKeepMax] {
			trimmed[it.id] = it.at
		}
		b.notified = trimmed
	}
	st := s.store()
	if st == nil {
		return nil
	}
	return st.PutSetting(ctx, extensionNoticesNotifiedKey, extensionNoticesRecord{Notified: b.notified})
}

// handleExtensionNotice 原子去重并向 Owner 推送通知 + 按 notify_target 幂等回报对话上下文。
func (s *Service) handleExtensionNotice(ctx context.Context, p assistantwire.ExtensionNoticeParams) (assistantwire.ExtensionNoticeResult, error) {
	extID := strings.TrimSpace(string(p.ExtensionID))
	dedupKey := strings.TrimSpace(string(p.DedupKey))
	if extID == "" {
		return assistantwire.ExtensionNoticeResult{}, errors.New("extension_id is required")
	}
	if dedupKey == "" {
		return assistantwire.ExtensionNoticeResult{}, errors.New("dedup_key is required")
	}
	title := strings.TrimSpace(p.Title)
	body := strings.TrimSpace(p.Body)
	summary := strings.TrimSpace(p.Summary)
	if title == "" && body == "" && summary == "" {
		return assistantwire.ExtensionNoticeResult{}, errors.New("title, body, or summary is required")
	}
	compositeKey := extID + ":" + dedupKey

	b := &s.extensionNotices
	b.mu.Lock()
	defer b.mu.Unlock()
	if err := s.loadExtensionNoticesLocked(ctx); err != nil {
		return assistantwire.ExtensionNoticeResult{}, err
	}
	if _, seen := b.notified[compositeKey]; seen {
		return assistantwire.ExtensionNoticeResult{Duplicate: true}, nil
	}

	notif := Notification{
		ID:        compositeKey,
		Title:     title,
		Body:      body,
		Level:     strings.TrimSpace(string(p.PushLevel)),
		DeviceID:  string(p.TargetMachine),
		SessionID: string(p.TargetSession),
	}

	var pushErr error
	pushOK := false
	if s.hub != nil && (title != "" || body != "") {
		var res NotifyResult
		res, pushErr = s.pushResult(ctx, notif)
		if pushErr == nil {
			pushOK = true
			s.recordNotification(ctx, notificationEntry{
				id:         notif.ID,
				kind:       assistantwire.NotificationKindNotifyUser,
				source:     "extension_notice:" + extID,
				title:      title,
				body:       body,
				machineID:  string(p.TargetMachine),
				sessionID:  string(p.TargetSession),
				held:       res.Held,
				heldReason: res.Reason,
			})
		} else {
			s.logf("extension notice push %s failed: %v", compositeKey, pushErr)
		}
	}

	handoffOK := false
	var handoffErr error
	target := assistantwire.ExtensionNotifyTarget(strings.TrimSpace(string(p.NotifyTarget)))
	if target == "" {
		target = assistantwire.ExtensionNotifyOriginOrMain
	}
	if target != assistantwire.ExtensionNotifyPushOnly {
		msgText := cmp.Or(summary, strings.TrimSpace(strings.Join([]string{title, body}, "\n")))
		op := "extension-notice:" + compositeKey
		originRef := SessionRef{
			MachineID: s.canonical(strings.TrimSpace(string(p.TargetMachine))),
			SessionID: strings.TrimSpace(string(p.TargetSession)),
		}
		if target == assistantwire.ExtensionNotifyOriginOrMain && originRef.MachineID != "" && originRef.SessionID != "" {
			if err := s.sendHandoffTo(ctx, originRef, msgText, op); err == nil {
				handoffOK = true
			} else {
				s.logf("extension notice handoff to %s/%s failed, falling back to main: %v", originRef.MachineID, short(originRef.SessionID), err)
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
			s.logf("extension notice handoff %s failed: %v", compositeKey, handoffErr)
		}
	}

	// 若所有启用通道均投递失败（例如服务刚重启总线尚未就绪），不写入去重键，让调用方短暂退避重试。
	if !pushOK && !handoffOK {
		if pushErr != nil {
			return assistantwire.ExtensionNoticeResult{}, pushErr
		}
		if handoffErr != nil {
			return assistantwire.ExtensionNoticeResult{}, handoffErr
		}
		return assistantwire.ExtensionNoticeResult{}, errors.New("extension notice could not be delivered to any channel")
	}

	b.notified[compositeKey] = time.Now().UTC()
	if err := s.saveExtensionNoticesLocked(ctx); err != nil {
		s.logf("extension notice save dedupe %s: %v", compositeKey, err)
	}
	return assistantwire.ExtensionNoticeResult{Delivered: true}, nil
}
