package assistantwire

import (
	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// MethodExtensionNotice 是 extmgr -> assistant 的通用内部 RPC：
// 任意扩展在异步后台作业或重启后巡检收敛到终态时，通过本原语投递幂等去重的 Owner 推送与会话回执。
const MethodExtensionNotice = "assistant.extension_notice"

// ExtensionNoticeMethod 绑定通用扩展异步通知请求与投递结果。
var ExtensionNoticeMethod = buswire.Method[ExtensionNoticeParams, ExtensionNoticeResult]{Name: MethodExtensionNotice}

// 以下命名类型确保线协议字段满足 wirecount 强类型约束。
type (
	ExtensionNoticeID     string
	ExtensionDedupKey     string
	ExtensionNotifyTarget string
	ExtensionNoticeLevel  string
)

// 通用通知投递策略。
const (
	ExtensionNotifyOriginOrMain ExtensionNotifyTarget = "origin_or_main"
	ExtensionNotifyMainOnly     ExtensionNotifyTarget = "main_only"
	ExtensionNotifyPushOnly     ExtensionNotifyTarget = "push_only"
)

// ExtensionNoticeParams 携带一条与业务领域解耦的通用扩展异步通知/回执载荷。
type ExtensionNoticeParams struct {
	ExtensionID   ExtensionNoticeID     `json:"extension_id"`
	DedupKey      ExtensionDedupKey     `json:"dedup_key"`
	TargetMachine wireids.MachineID     `json:"target_machine,omitempty"`
	TargetSession wireids.SessionID     `json:"target_session,omitempty"`
	NotifyTarget  ExtensionNotifyTarget `json:"notify_target,omitempty"`
	Title         string                `json:"title"`
	Body          string                `json:"body"`
	PushLevel     ExtensionNoticeLevel  `json:"push_level,omitempty"`
	Summary       string                `json:"summary,omitempty"`
}

// ExtensionNoticeResult 报告扩展异步通知是否已完成投递或已被幂等去重。
type ExtensionNoticeResult struct {
	Delivered bool `json:"delivered,omitempty"`
	Duplicate bool `json:"duplicate,omitempty"`
}
