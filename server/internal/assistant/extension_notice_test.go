package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestExtensionNoticeIdempotentDeliveryAndRestartDedup(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	setSettings(t, s, func(v *Settings) {
		v.MachineID = "server"
		v.Main = "main-sess"
		v.MainMachineID = "server"
	})

	req := assistantwire.ExtensionNoticeParams{
		ExtensionID:   "release",
		DedupKey:      "rel-20261206-001",
		TargetMachine: wireids.MachineID("server"),
		TargetSession: wireids.SessionID("origin-sess"),
		NotifyTarget:  assistantwire.ExtensionNotifyOriginOrMain,
		Title:         "上线发布成功",
		Body:          "作业 rel-20261206-001（deploy）已完成",
		Summary:       "[上线发布回执] 作业 rel-20261206-001（deploy）已结束，最终状态：succeeded",
	}
	raw, _ := json.Marshal(req)

	// 1. 首次投递：推送通知 + 原会话回报（带幂等 client_msg_id）。
	out, ok, err := s.extensionNoticeRequest(ctx, assistantwire.MethodExtensionNotice, raw)
	if !ok || err != nil {
		t.Fatalf("first notice failed: ok=%v err=%v", ok, err)
	}
	res := out.(assistantwire.ExtensionNoticeResult)
	if !res.Delivered || res.Duplicate {
		t.Fatalf("first notice result = %+v, want Delivered=true Duplicate=false", res)
	}
	if len(f.pushes) != 1 || f.pushes[0].ID != "release:rel-20261206-001" {
		t.Fatalf("expected 1 push notification, got %+v", f.pushes)
	}
	if len(f.sentOnce) != 1 || f.sentOnce[0]["client_msg_id"] != "extension-notice:release:rel-20261206-001" || f.sentOnce[0]["session_id"] != "origin-sess" {
		t.Fatalf("unexpected handoff send_once payload: %+v", f.sentOnce)
	}

	// 2. 同进程二次投递：严格去重，零重复推送与零重复消息。
	out2, ok, err := s.extensionNoticeRequest(ctx, assistantwire.MethodExtensionNotice, raw)
	if !ok || err != nil {
		t.Fatalf("second notice failed: ok=%v err=%v", ok, err)
	}
	res2 := out2.(assistantwire.ExtensionNoticeResult)
	if !res2.Duplicate || res2.Delivered {
		t.Fatalf("second notice result = %+v, want Duplicate=true", res2)
	}
	if len(f.pushes) != 1 || len(f.sentOnce) != 1 {
		t.Fatalf("duplicate notice caused extra delivery: pushes=%d sentOnce=%d", len(f.pushes), len(f.sentOnce))
	}

	// 3. 模拟 manager 重启：新 Service 复用同一个持久化 Store，再次收到同一 extension_id+dedup_key 仍零重复。
	sharedStore := s.store()
	sRestarted := New(Options{Hub: f, Store: func() Store { return sharedStore }, Logf: func(string, ...any) {}})
	out3, ok, err := sRestarted.extensionNoticeRequest(ctx, assistantwire.MethodExtensionNotice, raw)
	if !ok || err != nil {
		t.Fatalf("post-restart notice failed: ok=%v err=%v", ok, err)
	}
	res3 := out3.(assistantwire.ExtensionNoticeResult)
	if !res3.Duplicate || res3.Delivered {
		t.Fatalf("post-restart notice = %+v, want Duplicate=true", res3)
	}
	if len(f.pushes) != 1 || len(f.sentOnce) != 1 {
		t.Fatalf("post-restart duplicate caused extra delivery: pushes=%d sentOnce=%d", len(f.pushes), len(f.sentOnce))
	}
}

func TestExtensionNoticeP0FallbackToMainAndPushOnly(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.failSendOnce = map[string]error{"server/gone-origin": context.DeadlineExceeded}
	s := newTestService(t, f)
	setSettings(t, s, func(v *Settings) {
		v.MachineID = "server"
		v.Main = "main-sess"
		v.MainMachineID = "server"
	})

	// 任意非 release 扩展发送 P0 通知，原会话不可达时自动回退至主会话。
	req := assistantwire.ExtensionNoticeParams{
		ExtensionID:   "custom-monitor",
		DedupKey:      "alert-20261206-002",
		TargetMachine: wireids.MachineID("server"),
		TargetSession: wireids.SessionID("gone-origin"),
		NotifyTarget:  assistantwire.ExtensionNotifyOriginOrMain,
		Title:         "Monitor alert",
		Body:          "Disk usage exceeded threshold (backup-01)",
		PushLevel:     assistantwire.ExtensionNoticeLevel(assistantwire.LevelP0),
	}
	raw, _ := json.Marshal(req)

	out, ok, err := s.extensionNoticeRequest(ctx, assistantwire.MethodExtensionNotice, raw)
	if !ok || err != nil {
		t.Fatalf("notice failed: ok=%v err=%v", ok, err)
	}
	if !out.(assistantwire.ExtensionNoticeResult).Delivered {
		t.Fatalf("expected Delivered=true")
	}
	if len(f.pushes) != 1 || f.pushes[0].Level != assistantwire.LevelP0 {
		t.Fatalf("expected P0 push notification, got %+v", f.pushes)
	}
	if !strings.Contains(f.pushes[0].Body, "backup-01") {
		t.Fatalf("push body mismatch: %q", f.pushes[0].Body)
	}
	if len(f.sentOnce) != 1 || f.sentOnce[0]["session_id"] != "main-sess" {
		t.Fatalf("expected fallback to main-sess, got %+v", f.sentOnce)
	}

	// push_only 模式只发推送，不发对话消息。
	pushOnlyReq := assistantwire.ExtensionNoticeParams{
		ExtensionID:  "custom-monitor",
		DedupKey:     "alert-20261206-003",
		NotifyTarget: assistantwire.ExtensionNotifyPushOnly,
		Title:        "Job failed",
		Body:         "orphaned",
		PushLevel:    assistantwire.ExtensionNoticeLevel(assistantwire.LevelP0),
	}
	raw2, _ := json.Marshal(pushOnlyReq)
	out2, ok, err := s.extensionNoticeRequest(ctx, assistantwire.MethodExtensionNotice, raw2)
	if !ok || err != nil || !out2.(assistantwire.ExtensionNoticeResult).Delivered {
		t.Fatalf("push_only notice failed: out=%+v err=%v", out2, err)
	}
	if len(f.pushes) != 2 || f.pushes[1].Level != assistantwire.LevelP0 {
		t.Fatalf("expected second P0 push notification, got %+v", f.pushes)
	}
	if len(f.sentOnce) != 1 {
		t.Fatalf("push_only should not send conversation message, got %+v", f.sentOnce)
	}
}
