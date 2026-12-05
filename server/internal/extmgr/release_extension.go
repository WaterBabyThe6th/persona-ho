package extmgr

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
)

// 内置受控上线发布扩展（release）：
// - 默认关闭（enabled=false），开源中立，零私密路径/主机名硬编码；
// - 声明 MaskGated=true，仅对绑定了包含 "release" 插件人格面具的会话可见且可调用；
// - 禁止通过 persona_settings 启停或篡改配置，仅由 Owner 在设置页维护并经 SettingsCheck 强校验。

const (
	releaseExtensionID = "release"

	toolReleaseStatus    = "release_status"
	toolReleasePreflight = "release_preflight"
	toolReleaseMergeDev  = "release_merge_dev"
	toolReleaseDeploy    = "release_deploy"
	toolReleaseRollback  = "release_rollback"

	releaseRunnerModeAuto           = "auto"
	releaseRunnerModeSystemdUser    = "systemd-user"
	releaseRunnerModeSetsidDetached = "setsid-detached"

	releaseNotifyOriginOrMain = "origin_or_main"
	releaseNotifyMainOnly     = "main_only"
	releaseNotifyPushOnly     = "push_only"

	defaultReleaseIntegrationBranch = "dev"
	defaultReleaseBranchPrefix      = "feat/"
	defaultReleaseHealthURL         = "http://127.0.0.1:18660/api/v1/health"
)

var (
	releaseToolNames = []string{
		toolReleaseStatus,
		toolReleasePreflight,
		toolReleaseMergeDev,
		toolReleaseDeploy,
		toolReleaseRollback,
	}
	releaseRefPattern      = lazyre.New(`^[A-Za-z0-9._/-]{1,200}$`)
	releaseCommitPattern   = lazyre.New(`^[0-9a-fA-F]{7,40}$`)
	releaseBackupIDPattern = lazyre.New(`^backup-[A-Za-z0-9._-]{1,120}$`)
	releaseJobIDPattern    = lazyre.New(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)
)

// isReleaseTool 判断工具名是否属于内置 release 扩展。
func isReleaseTool(name string) bool {
	switch name {
	case toolReleaseStatus, toolReleasePreflight, toolReleaseMergeDev, toolReleaseDeploy, toolReleaseRollback:
		return true
	default:
		return false
	}
}

// isReleaseReadOnlyTool 判断发布工具是否为只读工具。
func isReleaseReadOnlyTool(name string) bool {
	return name == toolReleaseStatus || name == toolReleasePreflight
}

// releaseConfig 生成 release 扩展的配置表单 JSON Schema（按固定字段顺序拼接）。
func releaseConfig(l i18n.Lang) json.RawMessage {
	t := func(key string) string { return i18n.T(l, "hub-release_extension.manifest_"+key) }
	type field = map[string]any
	repoDir, _ := json.Marshal(field{
		"type":        "string",
		"title":       t("repo_dir_title"),
		"description": t("repo_dir_description"),
		"maxLength":   512,
	})
	integrationBranch, _ := json.Marshal(field{
		"type":        "string",
		"title":       t("integration_branch_title"),
		"description": t("integration_branch_description"),
		"default":     defaultReleaseIntegrationBranch,
		"maxLength":   128,
	})
	allowedPrefix, _ := json.Marshal(field{
		"type":        "string",
		"title":       t("allowed_branch_prefix_title"),
		"description": t("allowed_branch_prefix_description"),
		"default":     defaultReleaseBranchPrefix,
		"maxLength":   64,
	})
	deployScript, _ := json.Marshal(field{
		"type":        "string",
		"title":       t("deploy_script_title"),
		"description": t("deploy_script_description"),
		"maxLength":   512,
	})
	backupsDir, _ := json.Marshal(field{
		"type":        "string",
		"title":       t("backups_dir_title"),
		"description": t("backups_dir_description"),
		"maxLength":   512,
	})
	stateDir, _ := json.Marshal(field{
		"type":        "string",
		"title":       t("state_dir_title"),
		"description": t("state_dir_description"),
		"maxLength":   512,
	})
	healthURL, _ := json.Marshal(field{
		"type":        "string",
		"title":       t("health_url_title"),
		"description": t("health_url_description"),
		"default":     defaultReleaseHealthURL,
		"maxLength":   256,
	})
	runnerMode, _ := json.Marshal(field{
		"type":        "string",
		"title":       t("runner_mode_title"),
		"description": t("runner_mode_description"),
		"default":     releaseRunnerModeAuto,
		"oneOf": []field{
			{"const": releaseRunnerModeAuto, "title": t("runner_mode_auto")},
			{"const": releaseRunnerModeSystemdUser, "title": t("runner_mode_systemd_user")},
			{"const": releaseRunnerModeSetsidDetached, "title": t("runner_mode_setsid_detached")},
		},
	})
	notifyTarget, _ := json.Marshal(field{
		"type":        "string",
		"title":       t("notify_target_title"),
		"description": t("notify_target_description"),
		"default":     releaseNotifyOriginOrMain,
		"oneOf": []field{
			{"const": releaseNotifyOriginOrMain, "title": t("notify_target_origin_or_main")},
			{"const": releaseNotifyMainOnly, "title": t("notify_target_main_only")},
			{"const": releaseNotifyPushOnly, "title": t("notify_target_push_only")},
		},
	})
	return json.RawMessage(`{"type":"object","properties":{"repo_dir":` + string(repoDir) +
		`,"integration_branch":` + string(integrationBranch) +
		`,"allowed_branch_prefix":` + string(allowedPrefix) +
		`,"deploy_script":` + string(deployScript) +
		`,"backups_dir":` + string(backupsDir) +
		`,"state_dir":` + string(stateDir) +
		`,"health_url":` + string(healthURL) +
		`,"runner_mode":` + string(runnerMode) +
		`,"notify_target":` + string(notifyTarget) + `}}`)
}

// releaseManifest 返回内置 release 扩展清单（英文原文，其他语言由 releaseTranslations 提供）。
func releaseManifest(h *Manager) *extension.Manifest {
	items, _ := json.Marshal([]extension.ComputerItem{{ID: releaseExtensionID, Name: "Release"}})
	return &extension.Manifest{
		ManifestVersion: extension.ManifestVersion,
		ID:              releaseExtensionID,
		Name:            i18n.T(i18n.En, "hub-release_extension.manifest_name"),
		Version:         h.version,
		Description:     i18n.T(i18n.En, "hub-release_extension.manifest_description"),
		Contributes:     map[string]json.RawMessage{"release": items},
		Configuration:   releaseConfig(i18n.En),
		SettingsCheck:   true,
		MaskGated:       true,
	}
}

// releaseTranslations 提供 release 扩展在简体中文与日文下的清单及配置表单文案。
func releaseTranslations() extension.Translations {
	out := extension.Translations{}
	for _, l := range []i18n.Lang{i18n.ZhHans, i18n.Ja} {
		t := func(key string) string { return i18n.T(l, "hub-release_extension.manifest_"+key) }
		out[l] = &extension.Translation{
			Name:        t("name"),
			Description: t("description"),
			Configuration: map[string]*extension.FieldText{
				"repo_dir":              {Title: t("repo_dir_title"), Description: t("repo_dir_description")},
				"integration_branch":    {Title: t("integration_branch_title"), Description: t("integration_branch_description")},
				"allowed_branch_prefix": {Title: t("allowed_branch_prefix_title"), Description: t("allowed_branch_prefix_description")},
				"deploy_script":         {Title: t("deploy_script_title"), Description: t("deploy_script_description")},
				"backups_dir":           {Title: t("backups_dir_title"), Description: t("backups_dir_description")},
				"state_dir":             {Title: t("state_dir_title"), Description: t("state_dir_description")},
				"health_url":            {Title: t("health_url_title"), Description: t("health_url_description")},
				"runner_mode": {
					Title:       t("runner_mode_title"),
					Description: t("runner_mode_description"),
					Choices: map[string]string{
						releaseRunnerModeAuto:           t("runner_mode_auto"),
						releaseRunnerModeSystemdUser:    t("runner_mode_systemd_user"),
						releaseRunnerModeSetsidDetached: t("runner_mode_setsid_detached"),
					},
				},
				"notify_target": {
					Title:       t("notify_target_title"),
					Description: t("notify_target_description"),
					Choices: map[string]string{
						releaseNotifyOriginOrMain: t("notify_target_origin_or_main"),
						releaseNotifyMainOnly:     t("notify_target_main_only"),
						releaseNotifyPushOnly:     t("notify_target_push_only"),
					},
				},
			},
		}
	}
	return out
}

// releaseSettings 保存 release 扩展的运行时生效配置。
type releaseSettings struct {
	On                  bool   `json:"-"`
	RepoDir             string `json:"repo_dir"`
	IntegrationBranch   string `json:"integration_branch"`
	AllowedBranchPrefix string `json:"allowed_branch_prefix"`
	DeployScript        string `json:"deploy_script"`
	BackupsDir          string `json:"backups_dir"`
	StateDir            string `json:"state_dir"`
	HealthURL           string `json:"health_url"`
	RunnerMode          string `json:"runner_mode"`
	NotifyTarget        string `json:"notify_target"`
}

// normalizeReleaseSettings 规范化空白并填充默认值。
func (h *Manager) normalizeReleaseSettings(in releaseSettings) releaseSettings {
	in.RepoDir = strings.TrimSpace(in.RepoDir)
	in.IntegrationBranch = strings.TrimSpace(in.IntegrationBranch)
	if in.IntegrationBranch == "" {
		in.IntegrationBranch = defaultReleaseIntegrationBranch
	}
	in.AllowedBranchPrefix = strings.TrimSpace(in.AllowedBranchPrefix)
	if in.AllowedBranchPrefix == "" {
		in.AllowedBranchPrefix = defaultReleaseBranchPrefix
	}
	in.DeployScript = strings.TrimSpace(in.DeployScript)
	in.BackupsDir = strings.TrimSpace(in.BackupsDir)
	in.StateDir = strings.TrimSpace(in.StateDir)
	if in.StateDir == "" {
		in.StateDir = filepath.Join(h.dataDirOrTemp(), "extensions", "data", releaseExtensionID, "jobs")
	}
	in.HealthURL = strings.TrimSpace(in.HealthURL)
	if in.HealthURL == "" {
		in.HealthURL = defaultReleaseHealthURL
	}
	in.RunnerMode = strings.TrimSpace(in.RunnerMode)
	if in.RunnerMode == "" {
		in.RunnerMode = releaseRunnerModeAuto
	}
	in.NotifyTarget = strings.TrimSpace(in.NotifyTarget)
	if in.NotifyTarget == "" {
		in.NotifyTarget = releaseNotifyOriginOrMain
	}
	return in
}

// releaseConfigNow 读取当前 release 扩展是否开启及其生效配置。
func (h *Manager) releaseConfigNow() releaseSettings {
	if h == nil || h.extensions == nil || h.extensions.reg == nil {
		return releaseSettings{}
	}
	p := h.extensions.reg.Snapshot(releaseExtensionID)
	if p == nil || !p.Record.Enabled {
		return releaseSettings{}
	}
	var cfg releaseSettings
	_ = json.Unmarshal(h.extensions.reg.Config(p), &cfg)
	cfg = h.normalizeReleaseSettings(cfg)
	cfg.On = true
	return cfg
}

// releaseTools 在 release 扩展启用时返回 5 个受控发布工具（最终由 assistant 双闸门按面具白名单过滤）。
func (h *Manager) releaseTools() []proto.Tool {
	if !h.releaseConfigNow().On {
		return nil
	}
	out := make([]proto.Tool, 0, len(releaseToolNames))
	for _, name := range releaseToolNames {
		out = append(out, mcpTool(name))
	}
	return out
}

// checkReleaseSettings 在保存 release 扩展配置前执行安全与合法性强校验。
func (h *Manager) checkReleaseSettings(raw json.RawMessage) error {
	var cfg releaseSettings
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return settingsCheckFailed{msg: fmt.Sprintf("invalid release configuration JSON: %v", err)}
		}
	}
	cfg = h.normalizeReleaseSettings(cfg)
	if err := validateReleaseSettings(cfg); err != nil {
		return settingsCheckFailed{msg: err.Error()}
	}
	return nil
}

// validateReleaseSettings 校验规范化后的 releaseSettings（供 SettingsCheck 与工具执行前共同调用）。
func validateReleaseSettings(cfg releaseSettings) error {
	if cfg.RepoDir == "" || !filepath.IsAbs(cfg.RepoDir) {
		return errors.New("repo_dir must be a non-empty absolute path")
	}
	if _, err := os.Stat(filepath.Join(cfg.RepoDir, ".git")); err != nil {
		return fmt.Errorf("repo_dir is not a valid Git repository (.git missing): %v", err)
	}
	if !validGitRefName(cfg.IntegrationBranch) {
		return fmt.Errorf("integration_branch %q is not a safe Git branch name", cfg.IntegrationBranch)
	}
	if !validBranchPrefix(cfg.AllowedBranchPrefix) {
		return fmt.Errorf("allowed_branch_prefix %q is not a safe branch prefix", cfg.AllowedBranchPrefix)
	}
	if err := validateDeployScriptPath(cfg.DeployScript); err != nil {
		return err
	}
	if cfg.BackupsDir != "" {
		if !filepath.IsAbs(cfg.BackupsDir) {
			return errors.New("backups_dir must be an absolute path")
		}
		if fi, err := os.Stat(cfg.BackupsDir); err == nil && !fi.IsDir() {
			return errors.New("backups_dir exists but is not a directory")
		}
	}
	if !filepath.IsAbs(cfg.StateDir) {
		return errors.New("state_dir must be an absolute path")
	}
	if err := validateLoopbackHealthURL(cfg.HealthURL); err != nil {
		return err
	}
	switch cfg.RunnerMode {
	case releaseRunnerModeAuto, releaseRunnerModeSystemdUser, releaseRunnerModeSetsidDetached:
	default:
		return fmt.Errorf("runner_mode %q must be auto, systemd-user, or setsid-detached", cfg.RunnerMode)
	}
	switch cfg.NotifyTarget {
	case releaseNotifyOriginOrMain, releaseNotifyMainOnly, releaseNotifyPushOnly:
	default:
		return fmt.Errorf("notify_target %q must be origin_or_main, main_only, or push_only", cfg.NotifyTarget)
	}
	return nil
}

// validateDeployScriptPath 校验发布脚本路径：绝对路径、解析符号链接后为普通可执行文件且不可 world-writable。
func validateDeployScriptPath(scriptPath string) error {
	if scriptPath == "" || !filepath.IsAbs(scriptPath) {
		return errors.New("deploy_script must be a non-empty absolute path")
	}
	resolved, err := filepath.EvalSymlinks(scriptPath)
	if err != nil {
		return fmt.Errorf("deploy_script cannot be resolved: %v", err)
	}
	fi, err := os.Stat(resolved)
	if err != nil {
		return fmt.Errorf("deploy_script cannot be inspected: %v", err)
	}
	if !fi.Mode().IsRegular() {
		return errors.New("deploy_script must be a regular file")
	}
	if fi.Mode().Perm()&0o111 == 0 {
		return errors.New("deploy_script must be executable")
	}
	if fi.Mode().Perm()&0o002 != 0 {
		return errors.New("deploy_script must not be world-writable")
	}
	return nil
}

// validateLoopbackHealthURL 限制 health_url 仅允许指向本机回环地址，防止 SSRF。
func validateLoopbackHealthURL(raw string) error {
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("health_url is invalid: %v", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return errors.New("health_url must use http or https")
	}
	host := strings.ToLower(strings.TrimSpace(u.Hostname()))
	if host == "" {
		return errors.New("health_url must specify a loopback host")
	}
	if host == "localhost" {
		return nil
	}
	if addr, err := netip.ParseAddr(host); err == nil && addr.IsLoopback() {
		return nil
	}
	return fmt.Errorf("health_url host %q must be loopback (127.0.0.1, ::1, or localhost)", host)
}

// validGitRefName 校验 Git 分支/引用名，拒绝选项注入（前导 -）、路径穿越（..）与非法字符。
func validGitRefName(ref string) bool {
	if !releaseRefPattern.MatchString(ref) {
		return false
	}
	if strings.HasPrefix(ref, "-") || strings.HasPrefix(ref, "/") || strings.HasSuffix(ref, "/") ||
		strings.HasPrefix(ref, ".") || strings.HasSuffix(ref, ".") || strings.HasSuffix(ref, ".lock") {
		return false
	}
	if strings.Contains(ref, "..") || strings.Contains(ref, "//") || strings.Contains(ref, "@{") {
		return false
	}
	return true
}

// validBranchPrefix 校验允许合入的源分支前缀（允许以 "/" 结尾，如 "feat/"）。
func validBranchPrefix(prefix string) bool {
	if !releaseRefPattern.MatchString(prefix) {
		return false
	}
	if strings.HasPrefix(prefix, "-") || strings.HasPrefix(prefix, "/") || strings.HasPrefix(prefix, ".") {
		return false
	}
	if strings.Contains(prefix, "..") || strings.Contains(prefix, "//") {
		return false
	}
	return true
}
