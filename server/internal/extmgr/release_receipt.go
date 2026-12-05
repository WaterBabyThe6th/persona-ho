package extmgr

import (
	"cmp"
	"context"
	"path/filepath"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/wireids"
)

// releaseReceiptLoop 在服务启动与 BusUp 恢复后巡检最近 24 小时的发布作业状态：
// - 无活跃作业且无未投递终态时完全休眠等待 wake 信号（零常态轮询开销）；
// - 存在非终态作业或待重试回执时按短周期（默认 3s）轮询；
// - 非终态作业超过孤儿阈值且对应 systemd unit 非活跃、active.lock 未持有时，自动收敛为 failed 并触发告警回执。
func (h *Manager) releaseReceiptLoop(ctx context.Context) {
	wake := h.release.wake()
	// 启动后立即执行一次扫描，接管重启前派发的发布作业。
	h.release.signalWake()
	for {
		active := h.scanReleaseReceipts(ctx)
		if !active {
			select {
			case <-ctx.Done():
				return
			case <-wake:
			}
			continue
		}
		timer := time.NewTimer(h.release.pollEvery())
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-wake:
			timer.Stop()
		case <-timer.C:
		}
	}
}

// scanReleaseReceipts 扫描一次状态目录，返回 true 表示仍有活跃作业或待重试回执需要继续短轮询。
func (h *Manager) scanReleaseReceipts(ctx context.Context) bool {
	cfg := h.releaseConfigNow()
	if !cfg.On || cfg.StateDir == "" {
		return false
	}
	jobs, err := listReleaseJobs(cfg.StateDir, 0)
	if err != nil {
		h.logf("release receipt scan: %v", err)
		return false
	}
	if len(jobs) == 0 {
		return false
	}
	now := h.release.clock()
	orphanAfter := h.release.orphanAfter()
	hasActive := false

	for _, job := range jobs {
		created := parseReleaseTime(job.CreatedAt, job.UpdatedAt)
		if !created.IsZero() && now.Sub(created) > releaseScanWindow {
			continue
		}
		statePath := releaseStateFilePath(cfg.StateDir, job.JobID)

		// 1. 非终态作业：检查是否已孤儿超时，否则继续保持短轮询。
		if !isReleaseTerminalStatus(job.Status) {
			updatedAt := parseReleaseTime(job.UpdatedAt, job.CreatedAt)
			if updatedAt.IsZero() || now.Sub(updatedAt) <= orphanAfter {
				hasActive = true
				continue
			}
			// 检查瞬态 unit 与 active.lock 是否仍活跃，防止误杀正常慢构建。
			unitAlive := false
			if job.UnitName != "" {
				if active, err := h.checkSystemdUnitActive(ctx, job.UnitName); err == nil && active {
					unitAlive = true
				}
			}
			lockHeld, lockErr := probeReleaseLock(releaseLockFilePath(cfg.StateDir))
			if lockErr != nil {
				// 探测锁文件失败时保守视为仍在运行，避免异常 I/O 误将活跃发布判为孤儿。
				h.logf("release lock probe failed for %s: %v", job.JobID, lockErr)
				lockHeld = true
			}
			if unitAlive || lockHeld {
				hasActive = true
				continue
			}
			// 孤儿收敛：标记 failed 并继续进入下方回执投递流程。
			failAt := now.Format(time.RFC3339Nano)
			job.Status = releaseStatusFailed
			if job.Error == "" {
				job.Error = "release job orphaned: runner exited unexpectedly without writing a terminal status"
			}
			job.UpdatedAt = failAt
			job.FinishedAt = failAt
			job.PhaseHistory = append(job.PhaseHistory, releasePhaseEvent{
				Phase:   releaseStatusFailed,
				At:      failAt,
				Message: job.Error,
			})
			if err := writeReleaseJobStateAtomic(statePath, job); err != nil {
				h.logf("release orphan reconcile %s: %v", job.JobID, err)
				hasActive = true
				continue
			}
			h.logf("release job %s reconciled as failed (orphaned)", job.JobID)
		}

		// 2. 终态且尚未回写 notified_at：在发布扩展自身渲染领域文案，经通用 assistant.extension_notice 原语投递。
		if job.NotifiedAt != "" {
			continue
		}
		if !h.assistantUp() {
			hasActive = true
			continue
		}
		logFile := job.LogFile
		if logFile == "" {
			logFile = filepath.Join(releaseJobsDir(cfg.StateDir), job.JobID+".log")
		}
		lang := h.userLang()
		title, body, level := formatReleaseNoticePush(lang, job)
		summary := formatReleaseNoticeSummary(lang, job, logFile)
		params := assistantwire.ExtensionNoticeParams{
			ExtensionID:   assistantwire.ExtensionNoticeID(releaseExtensionID),
			DedupKey:      assistantwire.ExtensionDedupKey(job.JobID),
			TargetMachine: wireids.MachineID(job.OriginMachine),
			TargetSession: wireids.SessionID(job.OriginSession),
			NotifyTarget:  assistantwire.ExtensionNotifyTarget(cfg.NotifyTarget),
			Title:         title,
			Body:          body,
			PushLevel:     assistantwire.ExtensionNoticeLevel(level),
			Summary:       summary,
		}
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		res, err := buswire.Call(cctx, assistantCaller(h.callAssistant), assistantwire.ExtensionNoticeMethod, params)
		cancel()
		if err != nil {
			h.logf("release receipt deliver %s: %v", job.JobID, err)
			hasActive = true
			continue
		}
		if res.Delivered || res.Duplicate {
			job.NotifiedAt = now.Format(time.RFC3339Nano)
			job.UpdatedAt = job.NotifiedAt
			if err := writeReleaseJobStateAtomic(statePath, job); err != nil {
				h.logf("release receipt mark notified %s: %v", job.JobID, err)
			}
		} else {
			hasActive = true
		}
	}
	return hasActive
}

func formatReleaseNoticePush(lang i18n.Lang, job releaseJobState) (title, body, level string) {
	shortCommit := job.Commit
	if len(shortCommit) > 12 {
		shortCommit = shortCommit[:12]
	}
	args := i18n.Args{
		"job":     job.JobID,
		"action":  cmp.Or(job.Action, "deploy"),
		"ref":     cmp.Or(job.Ref, "-"),
		"commit":  cmp.Or(shortCommit, "-"),
		"version": cmp.Or(job.TargetVersion, job.PreviousVersion, "-"),
		"backup":  cmp.Or(job.BackupID, "-"),
		"detail":  cmp.Or(job.Error, "-"),
	}
	switch job.Status {
	case releaseStatusSucceeded:
		return i18n.T(lang, "hub-release_extension.receipt_title_succeeded"),
			i18n.T(lang, "hub-release_extension.receipt_body_succeeded", args),
			""
	case releaseStatusRolledBack:
		return i18n.T(lang, "hub-release_extension.receipt_title_rolled_back"),
			i18n.T(lang, "hub-release_extension.receipt_body_rolled_back", args),
			assistantwire.LevelP0
	default:
		return i18n.T(lang, "hub-release_extension.receipt_title_failed"),
			i18n.T(lang, "hub-release_extension.receipt_body_failed", args),
			assistantwire.LevelP0
	}
}

func formatReleaseNoticeSummary(lang i18n.Lang, job releaseJobState, logFile string) string {
	shortCommit := job.Commit
	if len(shortCommit) > 12 {
		shortCommit = shortCommit[:12]
	}
	lines := []string{
		i18n.T(lang, "hub-release_extension.receipt_handoff_header", i18n.Args{
			"job":    job.JobID,
			"action": cmp.Or(job.Action, "deploy"),
			"status": job.Status,
		}),
	}
	if job.Ref != "" || shortCommit != "" {
		lines = append(lines, i18n.T(lang, "hub-release_extension.receipt_handoff_ref", i18n.Args{
			"ref":    cmp.Or(job.Ref, "-"),
			"commit": cmp.Or(shortCommit, "-"),
		}))
	}
	if job.PreviousVersion != "" || job.TargetVersion != "" {
		lines = append(lines, i18n.T(lang, "hub-release_extension.receipt_handoff_version", i18n.Args{
			"prev":   cmp.Or(job.PreviousVersion, "-"),
			"target": cmp.Or(job.TargetVersion, "-"),
		}))
	}
	if job.BackupID != "" {
		lines = append(lines, i18n.T(lang, "hub-release_extension.receipt_handoff_backup", i18n.Args{
			"backup": job.BackupID,
		}))
	}
	if job.Error != "" {
		lines = append(lines, i18n.T(lang, "hub-release_extension.receipt_handoff_error", i18n.Args{
			"detail": job.Error,
		}))
	}
	if logFile != "" {
		lines = append(lines, i18n.T(lang, "hub-release_extension.receipt_handoff_log", i18n.Args{
			"log": logFile,
		}))
	}
	return strings.Join(lines, "\n")
}
