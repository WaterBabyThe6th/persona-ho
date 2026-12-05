package assistant

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestReleaseReceiptIdempotentDeliveryAndRestartDedup(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	s := newTestService(t, f)
	setSettings(t, s, func(v *Settings) {
		v.MachineID = "server"
		v.Main = "main-sess"
		v.MainMachineID = "server"
	})

	req := assistantwire.ReleaseReceiptParams{
		JobID:           "rel-20261205-001",
		Action:          "deploy",
		Status:          "succeeded",
		Ref:             "dev",
		Commit:          "abcdef1234567890",
		PreviousVersion: "1.0.0",
		TargetVersion:   "1.0.1",
		LogFile:         "/tmp/rel-20261205-001.log",
		OriginMachine:   wireids.MachineID("server"),
		OriginSession:   wireids.SessionID("origin-sess"),
		NotifyTarget:    "origin_or_main",
	}
	raw, _ := json.Marshal(req)

	// 1. 首次投递：推送通知 + 原会话回报（带幂等 client_msg_id）。
	out, ok, err := s.releaseReceiptRequest(ctx, assistantwire.MethodReleaseReceipt, raw)
	if !ok || err != nil {
		t.Fatalf("first receipt failed: ok=%v err=%v", ok, err)
	}
	res := out.(assistantwire.ReleaseReceiptResult)
	if !res.Delivered || res.Duplicate {
		t.Fatalf("first receipt result = %+v, want Delivered=true Duplicate=false", res)
	}
	if len(f.pushes) != 1 || f.pushes[0].ID != "release:rel-20261205-001" {
		t.Fatalf("expected 1 push notification, got %+v", f.pushes)
	}
	if len(f.sentOnce) != 1 || f.sentOnce[0]["client_msg_id"] != "release-receipt:rel-20261205-001" || f.sentOnce[0]["session_id"] != "origin-sess" {
		t.Fatalf("unexpected handoff send_once payload: %+v", f.sentOnce)
	}

	// 2. 同进程二次投递：严格去重，零重复推送与零重复消息。
	out2, ok, err := s.releaseReceiptRequest(ctx, assistantwire.MethodReleaseReceipt, raw)
	if !ok || err != nil {
		t.Fatalf("second receipt failed: ok=%v err=%v", ok, err)
	}
	res2 := out2.(assistantwire.ReleaseReceiptResult)
	if !res2.Duplicate || res2.Delivered {
		t.Fatalf("second receipt result = %+v, want Duplicate=true", res2)
	}
	if len(f.pushes) != 1 || len(f.sentOnce) != 1 {
		t.Fatalf("duplicate receipt caused extra delivery: pushes=%d sentOnce=%d", len(f.pushes), len(f.sentOnce))
	}

	// 3. 模拟 manager 重启：新 Service 复用同一个持久化 Store，再次收到同一 job_id 仍零重复。
	sharedStore := s.store()
	sRestarted := New(Options{Hub: f, Store: func() Store { return sharedStore }, Logf: func(string, ...any) {}})
	out3, ok, err := sRestarted.releaseReceiptRequest(ctx, assistantwire.MethodReleaseReceipt, raw)
	if !ok || err != nil {
		t.Fatalf("post-restart receipt failed: ok=%v err=%v", ok, err)
	}
	res3 := out3.(assistantwire.ReleaseReceiptResult)
	if !res3.Duplicate || res3.Delivered {
		t.Fatalf("post-restart receipt = %+v, want Duplicate=true", res3)
	}
	if len(f.pushes) != 1 || len(f.sentOnce) != 1 {
		t.Fatalf("post-restart duplicate caused extra delivery: pushes=%d sentOnce=%d", len(f.pushes), len(f.sentOnce))
	}
}

func TestReleaseReceiptRollbackP0AndFallbackToMain(t *testing.T) {
	ctx := context.Background()
	f := newFakeHub().withMachine()
	f.failSendOnce = map[string]error{"server/gone-origin": context.DeadlineExceeded}
	s := newTestService(t, f)
	setSettings(t, s, func(v *Settings) {
		v.MachineID = "server"
		v.Main = "main-sess"
		v.MainMachineID = "server"
	})

	req := assistantwire.ReleaseReceiptParams{
		JobID:         "rel-20261205-002",
		Action:        "deploy",
		Status:        "rolled_back",
		Ref:           "dev",
		Commit:        "1234567890abcdef",
		BackupID:      "backup-20261205-01",
		Failure:       "health check failed after restart",
		OriginMachine: wireids.MachineID("server"),
		OriginSession: wireids.SessionID("gone-origin"),
		NotifyTarget:  "origin_or_main",
	}
	raw, _ := json.Marshal(req)

	out, ok, err := s.releaseReceiptRequest(ctx, assistantwire.MethodReleaseReceipt, raw)
	if !ok || err != nil {
		t.Fatalf("rollback receipt failed: ok=%v err=%v", ok, err)
	}
	if !out.(assistantwire.ReleaseReceiptResult).Delivered {
		t.Fatalf("expected Delivered=true")
	}
	if len(f.pushes) != 1 || f.pushes[0].Level != assistantwire.LevelP0 {
		t.Fatalf("expected P0 push notification for rollback, got %+v", f.pushes)
	}
	if !strings.Contains(f.pushes[0].Body, "backup-20261205-01") {
		t.Fatalf("push body missing backup id: %q", f.pushes[0].Body)
	}
	if len(f.sentOnce) != 1 || f.sentOnce[0]["session_id"] != "main-sess" {
		t.Fatalf("expected fallback to main-sess, got %+v", f.sentOnce)
	}

	// push_only 模式只发推送，不发对话消息。
	pushOnlyReq := assistantwire.ReleaseReceiptParams{
		JobID:        "rel-20261205-003",
		Action:       "deploy",
		Status:       "failed",
		Failure:      "orphaned",
		NotifyTarget: "push_only",
	}
	raw2, _ := json.Marshal(pushOnlyReq)
	out2, ok, err := s.releaseReceiptRequest(ctx, assistantwire.MethodReleaseReceipt, raw2)
	if !ok || err != nil || !out2.(assistantwire.ReleaseReceiptResult).Delivered {
		t.Fatalf("push_only receipt failed: out=%+v err=%v", out2, err)
	}
	if len(f.pushes) != 2 || f.pushes[1].Level != assistantwire.LevelP0 {
		t.Fatalf("expected second P0 push notification, got %+v", f.pushes)
	}
	if len(f.sentOnce) != 1 {
		t.Fatalf("push_only should not send conversation message, got %+v", f.sentOnce)
	}
}
