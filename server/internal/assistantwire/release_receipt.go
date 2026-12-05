package assistantwire

import (
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// MethodReleaseReceipt 是 extmgr -> assistant 的内部 RPC：
// 服务启动或 Bus 重连后巡检到终态发布作业时，通过本方法投递幂等 Owner 通知与会话回执。
const MethodReleaseReceipt = "assistant.release_receipt"

// ReleaseReceiptMethod 绑定发布作业回执请求与投递结果。
var ReleaseReceiptMethod = buswire.Method[ReleaseReceiptParams, ReleaseReceiptResult]{Name: MethodReleaseReceipt}

// 以下命名类型确保线协议字段满足 wirecount 强类型约束。
type (
	ReleaseJobID        string
	ReleaseAction       string
	ReleaseJobStatus    string
	ReleaseBackupID     string
	ReleaseFailure      string
	ReleaseNotifyTarget string
)

// ReleaseReceiptParams 携带一个终态发布/回滚作业的结构化回执数据。
type ReleaseReceiptParams struct {
	JobID           ReleaseJobID        `json:"job_id"`
	Action          ReleaseAction       `json:"action"`
	Status          ReleaseJobStatus    `json:"status"`
	Ref             string              `json:"ref,omitempty"`
	Commit          string              `json:"commit,omitempty"`
	PreviousVersion string              `json:"previous_version,omitempty"`
	TargetVersion   string              `json:"target_version,omitempty"`
	BackupID        ReleaseBackupID     `json:"backup_id,omitempty"`
	Failure         ReleaseFailure      `json:"failure,omitempty"`
	LogFile         string              `json:"log_file,omitempty"`
	OriginMachine   wireids.MachineID   `json:"origin_machine,omitempty"`
	OriginSession   wireids.SessionID   `json:"origin_session,omitempty"`
	NotifyTarget    ReleaseNotifyTarget `json:"notify_target,omitempty"`
	FinishedAt      string              `json:"finished_at,omitempty"`
}

// ReleaseReceiptResult 报告回执投递是否已完成或已被幂等去重。
type ReleaseReceiptResult struct {
	Delivered bool `json:"delivered,omitempty"`
	Duplicate bool `json:"duplicate,omitempty"`
}
