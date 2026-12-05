package extmgr

import (
	"context"
	"path/filepath"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/buswire"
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

		// 2. 终态且尚未回写 notified_at：向 assistant 投递幂等回执。
		if job.NotifiedAt != "" {
			continue
		}
		if !h.assistantUp() {
			hasActive = true
			continue
		}
		params := assistantwire.ReleaseReceiptParams{
			JobID:           assistantwire.ReleaseJobID(job.JobID),
			Action:          assistantwire.ReleaseAction(job.Action),
			Status:          assistantwire.ReleaseJobStatus(job.Status),
			Ref:             job.Ref,
			Commit:          job.Commit,
			PreviousVersion: job.PreviousVersion,
			TargetVersion:   job.TargetVersion,
			BackupID:        assistantwire.ReleaseBackupID(job.BackupID),
			Failure:         assistantwire.ReleaseFailure(job.Error),
			LogFile:         job.LogFile,
			OriginMachine:   wireids.MachineID(job.OriginMachine),
			OriginSession:   wireids.SessionID(job.OriginSession),
			NotifyTarget:    assistantwire.ReleaseNotifyTarget(cfg.NotifyTarget),
			FinishedAt:      job.FinishedAt,
		}
		if params.LogFile == "" {
			params.LogFile = filepath.Join(releaseJobsDir(cfg.StateDir), job.JobID+".log")
		}
		cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		res, err := buswire.Call(cctx, assistantCaller(h.callAssistant), assistantwire.ReleaseReceiptMethod, params)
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
