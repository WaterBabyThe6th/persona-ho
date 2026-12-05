package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestInSystemdServiceCgroupDetection(t *testing.T) {
	if !inSystemdServiceCgroup([]byte("1:name=systemd:/user.slice/user-2006.slice/user@2006.service/persona-manager-assistant.service\n")) {
		t.Fatal("expected persona-manager-assistant.service to be detected as service cgroup")
	}
	if !inSystemdServiceCgroup([]byte("0::/system.slice/personad.service\n")) {
		t.Fatal("expected cgroup v2 personad.service to be detected as service cgroup")
	}
	if inSystemdServiceCgroup([]byte("1:name=systemd:/user.slice/user-2006.slice/user@2006.service\n")) {
		t.Fatal("bare user@2006.service session root must not be treated as a daemon *.service cgroup")
	}
	if inSystemdServiceCgroup([]byte("0::/\n")) {
		t.Fatal("root cgroup must not be detected as service cgroup")
	}
}

func TestReleaseRunnerFailClosedInServiceCgroup(t *testing.T) {
	repoDir, scriptPath, backupsDir, stateDir := setupReleaseGitFixture(t)
	h := newReleaseTestManager(t, repoDir, scriptPath, backupsDir, stateDir, true)

	// 模拟运行在 persona-manager-assistant.service cgroup 内，但 systemd-run --user 失败。
	h.release.readCgroup = func() ([]byte, error) {
		return []byte("1:name=systemd:/user.slice/user-2006.slice/user@2006.service/persona-manager-assistant.service\n"), nil
	}
	var capturedArgs []string
	h.release.runSystemdRun = func(_ context.Context, args []string) ([]byte, error) {
		capturedArgs = slices.Clone(args)
		return []byte("Failed to connect to bus"), errors.New("exit status 1")
	}

	cfg := h.releaseConfigNow()
	cfg.RunnerMode = releaseRunnerModeAuto

	job, err := h.dispatchReleaseJob(context.Background(), cfg, releaseJobState{
		JobID:  "rel-failclosed-1",
		Action: releaseActionDeploy,
		Ref:    "dev",
		Commit: "abcdef1234567",
	}, []string{"deploy", "dev"})
	if err == nil || !strings.Contains(err.Error(), "fail-closed") {
		t.Fatalf("expected fail-closed error when systemd-run fails inside service cgroup, got err=%v", err)
	}
	if job.Status != releaseStatusFailed {
		t.Fatalf("job status = %q, want failed", job.Status)
	}
	if !slices.Contains(capturedArgs, "--user") || !slices.Contains(capturedArgs, "--collect") || !slices.Contains(capturedArgs, "--no-block") {
		t.Fatalf("systemd-run args missing required flags: %v", capturedArgs)
	}
	// 状态文件应已原子落盘为 failed，绝不静默降级运行。
	saved, rerr := readReleaseJobState(releaseStateFilePath(stateDir, "rel-failclosed-1"))
	if rerr != nil || saved.Status != releaseStatusFailed {
		t.Fatalf("saved state = %+v err=%v, want failed", saved, rerr)
	}
}

func TestReleaseRunnerSystemdArgsAndSetsidDetachedExecution(t *testing.T) {
	repoDir, _, backupsDir, stateDir := setupReleaseGitFixture(t)
	// 写一个真正落盘终态 JSON 与日志的脚本，用于测试 setsid-detached 全链路。
	realScript := filepath.Join(t.TempDir(), "run-detached.sh")
	scriptBody := `#!/usr/bin/env bash
set -euo pipefail
echo "detached script started job=${PERSONA_RELEASE_JOB_ID} action=$1 arg=$2"
cat > "${PERSONA_RELEASE_STATE_FILE}.tmp" <<EOF
{
  "schema_version": 1,
  "job_id": "${PERSONA_RELEASE_JOB_ID}",
  "action": "$1",
  "status": "succeeded",
  "ref": "$2",
  "target_version": "9.9.9",
  "created_at": "2026-12-05T10:00:00Z",
  "updated_at": "2026-12-05T10:00:01Z",
  "finished_at": "2026-12-05T10:00:01Z"
}
EOF
mv "${PERSONA_RELEASE_STATE_FILE}.tmp" "${PERSONA_RELEASE_STATE_FILE}"
`
	if err := os.WriteFile(realScript, []byte(scriptBody), 0o755); err != nil {
		t.Fatal(err)
	}

	h := newReleaseTestManager(t, repoDir, realScript, backupsDir, stateDir, true)
	cfg := h.releaseConfigNow()
	cfg.RunnerMode = releaseRunnerModeSetsidDetached

	job, err := h.dispatchReleaseJob(context.Background(), cfg, releaseJobState{
		JobID:  "rel-setsid-1",
		Action: releaseActionDeploy,
		Ref:    "dev",
	}, []string{"deploy", "dev"})
	if err != nil {
		t.Fatalf("setsid-detached dispatch failed: %v", err)
	}
	if job.RunnerMode != releaseRunnerModeSetsidDetached {
		t.Fatalf("runner_mode = %q, want setsid-detached", job.RunnerMode)
	}

	// 等待异步脱离脚本落盘终态。
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st, err := readReleaseJobState(releaseStateFilePath(stateDir, "rel-setsid-1"))
		if err == nil && st.Status == releaseStatusSucceeded {
			logTail, _ := tailFileLines(releaseLogFilePath(stateDir, "rel-setsid-1"), 20)
			if !strings.Contains(logTail, "detached script started job=rel-setsid-1") {
				t.Fatalf("unexpected log content: %q", logTail)
			}
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatal("timed out waiting for setsid-detached script to write succeeded state")
}

func TestReleaseReceiptLoopScanAndOrphanReconcile(t *testing.T) {
	repoDir, scriptPath, backupsDir, stateDir := setupReleaseGitFixture(t)
	h := newReleaseTestManager(t, repoDir, scriptPath, backupsDir, stateDir, true)

	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.UTC)
	h.release.now = func() time.Time { return now }
	h.release.orphanTimeout = 10 * time.Minute
	h.release.isUnitActive = func(_ context.Context, _ string) (bool, error) { return false, nil }

	var received []assistantwire.ExtensionNoticeParams
	h.opts.Assistant = func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		if method != assistantwire.MethodExtensionNotice {
			return nil, errors.New("unexpected method " + method)
		}
		var p assistantwire.ExtensionNoticeParams
		if err := json.Unmarshal(params, &p); err != nil {
			return nil, err
		}
		received = append(received, p)
		return json.Marshal(assistantwire.ExtensionNoticeResult{Delivered: true})
	}

	// 写入两个作业：1 个已完成待通知；1 个超时 20 分钟卡在 restarting 的孤儿作业。
	doneJob := releaseJobState{
		JobID:      "rel-done-1",
		Action:     releaseActionDeploy,
		Status:     releaseStatusSucceeded,
		Ref:        "dev",
		Commit:     "abcdef123456",
		CreatedAt:  now.Add(-5 * time.Minute).Format(time.RFC3339),
		UpdatedAt:  now.Add(-4 * time.Minute).Format(time.RFC3339),
		FinishedAt: now.Add(-4 * time.Minute).Format(time.RFC3339),
	}
	orphanJob := releaseJobState{
		JobID:     "rel-orphan-1",
		Action:    releaseActionDeploy,
		Status:    releaseStatusRestarting,
		UnitName:  "persona-release-rel-orphan-1.service",
		Ref:       "dev",
		CreatedAt: now.Add(-25 * time.Minute).Format(time.RFC3339),
		UpdatedAt: now.Add(-20 * time.Minute).Format(time.RFC3339),
	}
	if err := writeReleaseJobStateAtomic(releaseStateFilePath(stateDir, doneJob.JobID), doneJob); err != nil {
		t.Fatal(err)
	}
	if err := writeReleaseJobStateAtomic(releaseStateFilePath(stateDir, orphanJob.JobID), orphanJob); err != nil {
		t.Fatal(err)
	}

	// 首次巡检：投递 rel-done-1，并将 rel-orphan-1 孤儿收敛为 failed 并投递告警回执。
	active := h.scanReleaseReceipts(context.Background())
	if active {
		t.Fatal("expected scanReleaseReceipts to return active=false after all jobs settled and notified")
	}
	if len(received) != 2 {
		t.Fatalf("expected 2 delivered receipts, got %d: %+v", len(received), received)
	}

	// 校验状态文件均已回写 notified_at，且孤儿作业收敛为 failed。
	savedDone, err := readReleaseJobState(releaseStateFilePath(stateDir, doneJob.JobID))
	if err != nil || savedDone.NotifiedAt == "" {
		t.Fatalf("done job missing notified_at: %+v err=%v", savedDone, err)
	}
	savedOrphan, err := readReleaseJobState(releaseStateFilePath(stateDir, orphanJob.JobID))
	if err != nil || savedOrphan.Status != releaseStatusFailed || savedOrphan.NotifiedAt == "" {
		t.Fatalf("orphan job not reconciled properly: %+v err=%v", savedOrphan, err)
	}

	// 二次巡检：均已有 notified_at，零重复投递且返回 active=false（零轮询休眠）。
	if active2 := h.scanReleaseReceipts(context.Background()); active2 {
		t.Fatal("second scan should be idle (active=false)")
	}
	if len(received) != 2 {
		t.Fatalf("second scan produced duplicate deliveries: %d", len(received))
	}
}
