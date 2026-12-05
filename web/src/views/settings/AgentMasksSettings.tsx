// Settings › Agents › Agent Masks & Managed Skills: manage reusable Agent Mask presets and hub-hosted Markdown skills.
import { useCallback, useEffect, useId, useRef, useState } from "react";
import { t } from "../../i18n";
import {
  createAgentMask,
  createAgentSkill,
  deleteAgentMask,
  deleteAgentSkill,
  listAgentMasks,
  listAgentSkills,
  MASK_COLOR_PRESETS,
  MASK_ICON_PRESETS,
  maskColorClasses,
  maskIconName,
  updateAgentMask,
  updateAgentSkill,
  type AgentMask,
  type AgentSkill,
} from "../../lib/agent-masks";
import { api, errorText, isAbort } from "../../lib/api";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import { refreshAssistant } from "../../lib/store";
import { Button, cx, Dialog, Loading, toast } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { Group, Pill, RowConfirm, RowFailed, settingsFieldClass, settingsInputClass, Switch } from "./SettingsParts";

const LAUNCHER_SUGGESTIONS = ["agy", "claude", "codex", "omp", "pi"] as const;
const EFFORT_OPTIONS = ["low", "medium", "high", "max"] as const;
const PERMISSION_OPTIONS = ["default", "acceptEdits", "plan", "auto", "bypassPermissions"] as const;

const areaClass =
  "block w-full resize-y rounded-control bg-field px-2.5 py-2 text-label leading-relaxed text-ink shadow-inset-field outline-none placeholder:text-ink-3 focus:shadow-[inset_0_0_0_1px_var(--accent)] disabled:opacity-60";

function parseCommaList(raw: string): string[] {
  const seen = new Set<string>();
  const out: string[] = [];
  for (const part of raw.split(",")) {
    const trimmed = part.trim();
    if (!trimmed || seen.has(trimmed)) continue;
    seen.add(trimmed);
    out.push(trimmed);
  }
  return out;
}

function effortLabel(effort: string): string {
  switch (effort) {
    case "low":
      return t("agent-masks.effort_low");
    case "medium":
      return t("agent-masks.effort_medium");
    case "high":
      return t("agent-masks.effort_high");
    case "max":
      return t("agent-masks.effort_max");
    default:
      return effort;
  }
}

function permissionLabel(mode: string): string {
  switch (mode) {
    case "default":
      return t("agent-masks.perm_default");
    case "acceptEdits":
      return t("agent-masks.perm_acceptEdits");
    case "plan":
      return t("agent-masks.perm_plan");
    case "auto":
      return t("agent-masks.perm_auto");
    case "bypassPermissions":
      return t("agent-masks.perm_bypassPermissions");
    default:
      return mode;
  }
}

function skillSourceLabel(source: string): string {
  switch (source) {
    case "filesystem":
      return t("agent-masks.source_filesystem");
    case "imported":
      return t("agent-masks.source_imported");
    case "managed":
    default:
      return t("agent-masks.source_managed");
  }
}

type EditingMask = { item: AgentMask | null; n: number; open: boolean };
type EditingSkill = { item: AgentSkill | null; n: number; open: boolean };
type PluginOption = { id: string; name: string; enabled: boolean };

// 提供工具能力的扩展贡献点集合（纯外观、语音、技能等非工具类扩展不纳入插件工具装配候选）。
const TOOL_CONTRIBUTION_POINTS = new Set([
  "connectors",
  "computer",
  "browser",
  "iphone",
  "release",
  "cloud_hosts",
  "messaging",
  "imessage",
]);

function providesExtensionTools(contributes?: Record<string, unknown> | null): boolean {
  if (!contributes || typeof contributes !== "object") return true;
  const keys = Object.keys(contributes);
  if (keys.length === 0) return true;
  return keys.some((k) => TOOL_CONTRIBUTION_POINTS.has(k));
}

// 仅纳入声明了 tools 能力的连接器（排除如 larksync 等仅做归档/收件箱同步、无 MCP/CLI 工具的连接器）。
function connectorProvidesTools(capabilities?: string[] | null): boolean {
  if (!Array.isArray(capabilities)) return true;
  return capabilities.includes("tools");
}

export function AgentMasksSettings() {
  const [masks, setMasks] = useState<AgentMask[] | null>(null);
  const [masksError, setMasksError] = useState("");
  const [skills, setSkills] = useState<AgentSkill[] | null>(null);
  const [skillsError, setSkillsError] = useState("");
  const [editingMask, setEditingMask] = useState<EditingMask | null>(null);
  const [editingSkill, setEditingSkill] = useState<EditingSkill | null>(null);
  const [deletingMask, setDeletingMask] = useState<string | null>(null);
  const [deletingSkill, setDeletingSkill] = useState<string | null>(null);
  const [mainMaskId, setMainMaskId] = useState<string>("");
  const [mainManager, setMainManager] = useState<string>("assistant");
  const [supportsMainMask, setSupportsMainMask] = useState(false);
  const [availablePlugins, setAvailablePlugins] = useState<PluginOption[]>([]);
  const [busyKey, setBusyKey] = useState<string | null>(null);
  const mountedRef = useRef(true);
  const masksCtrl = useRef<AbortController | null>(null);
  const skillsCtrl = useRef<AbortController | null>(null);
  const pluginsCtrl = useRef<AbortController | null>(null);

  const loadMasks = useCallback(async () => {
    masksCtrl.current?.abort();
    const controller = new AbortController();
    masksCtrl.current = controller;
    try {
      const list = await listAgentMasks({ signal: controller.signal });
      if (!mountedRef.current || controller.signal.aborted) return;
      setMasks(list);
      setMasksError("");
    } catch (e) {
      if (!mountedRef.current || controller.signal.aborted || isAbort(e)) return;
      setMasks([]);
      setMasksError(errorText(e));
    }
  }, []);

  const loadSkills = useCallback(async () => {
    skillsCtrl.current?.abort();
    const controller = new AbortController();
    skillsCtrl.current = controller;
    try {
      const list = await listAgentSkills({ signal: controller.signal });
      if (!mountedRef.current || controller.signal.aborted) return;
      setSkills(list);
      setSkillsError("");
    } catch (e) {
      if (!mountedRef.current || controller.signal.aborted || isAbort(e)) return;
      setSkills([]);
      setSkillsError(errorText(e));
    }
  }, []);

  const loadMainMask = useCallback(async () => {
    try {
      const res = await api<{ main_mask?: string; manager?: string }>("/assistant");
      if (!mountedRef.current) return;
      if (typeof res?.main_mask === "string") {
        setSupportsMainMask(true);
        setMainMaskId(res.main_mask);
        if (res.manager) setMainManager(res.manager);
      }
    } catch {
      // 容错：旧版 Hub 或助手接口不可用时不影响面具管理
    }
  }, []);

  const loadPlugins = useCallback(async () => {
    pluginsCtrl.current?.abort();
    const controller = new AbortController();
    pluginsCtrl.current = controller;
    type ExtRow = {
      id?: string;
      name?: string;
      enabled?: boolean;
      contributes?: Record<string, unknown> | null;
    };
    type ExtResp = { extensions?: ExtRow[]; plugins?: ExtRow[] };
    type ConnRow = {
      id?: string;
      name?: string;
      enabled?: boolean;
      config_source?: string;
      capabilities?: string[] | null;
    };
    type ConnResp = { connectors?: ConnRow[] };

    const fetchExtensions = async (): Promise<ExtRow[]> => {
      try {
        const res = await api<ExtResp>("/extensions", { signal: controller.signal });
        return res?.extensions ?? res?.plugins ?? [];
      } catch (e) {
        if (controller.signal.aborted || isAbort(e)) throw e;
      }
      try {
        const res = await api<ExtResp>("/plugins", { signal: controller.signal });
        return res?.extensions ?? res?.plugins ?? [];
      } catch {
        return [];
      }
    };

    const fetchConnectors = async (): Promise<ConnRow[]> => {
      try {
        const res = await api<ConnResp>("/connectors?all=1", { signal: controller.signal });
        return res?.connectors ?? [];
      } catch {
        return [];
      }
    };

    try {
      const [extList, connList] = await Promise.all([fetchExtensions(), fetchConnectors()]);
      if (!mountedRef.current || controller.signal.aborted) return;
      const byId = new Map<string, PluginOption>();
      for (const item of extList) {
        if (!item?.id || !providesExtensionTools(item.contributes)) continue;
        byId.set(item.id, {
          id: item.id,
          name: item.name || item.id,
          enabled: Boolean(item.enabled),
        });
      }
      for (const conn of connList) {
        if (!conn?.id || byId.has(conn.id) || conn.config_source === "extension" || !connectorProvidesTools(conn.capabilities)) continue;
        byId.set(conn.id, {
          id: conn.id,
          name: conn.name || conn.id,
          enabled: Boolean(conn.enabled),
        });
      }
      const merged = Array.from(byId.values()).sort((a, b) => {
        if (a.enabled !== b.enabled) return a.enabled ? -1 : 1;
        return a.id.localeCompare(b.id);
      });
      setAvailablePlugins(merged);
    } catch {
      // 容错：拉取失败或中止时静默忽略，不影响面具编辑。
    }
  }, []);

  useEffect(() => {
    mountedRef.current = true;
    void loadMasks();
    void loadSkills();
    void loadMainMask();
    return () => {
      mountedRef.current = false;
      masksCtrl.current?.abort();
      skillsCtrl.current?.abort();
      pluginsCtrl.current?.abort();
    };
  }, [loadMasks, loadSkills, loadMainMask]);

  const runAction = async (key: string, fn: () => Promise<void>) => {
    if (busyKey) return;
    setBusyKey(key);
    try {
      await fn();
    } catch (e) {
      toast(errorText(e), "error");
    } finally {
      if (mountedRef.current) setBusyKey(null);
    }
  };

  const openMaskDialog = (item: AgentMask | null) => {
    void loadPlugins();
    setEditingMask((prev) => ({ item, n: (prev?.n ?? 0) + 1, open: true }));
  };
  const openSkillDialog = (item: AgentSkill | null) =>
    setEditingSkill((prev) => ({ item, n: (prev?.n ?? 0) + 1, open: true }));

  const masksReady = masks !== null && !masksError;
  const skillsReady = skills !== null && !skillsError;

  const addMaskButton = (
    <Button
      tone="secondary"
      icon="plus"
      disabled={!masksReady}
      onClick={() => openMaskDialog(null)}
      testId="agent-mask-add"
    >
      {t("agent-masks.mask_add")}
    </Button>
  );

  const addSkillButton = (
    <Button
      tone="secondary"
      icon="plus"
      disabled={!skillsReady}
      onClick={() => openSkillDialog(null)}
      testId="agent-skill-add"
    >
      {t("agent-masks.skill_add")}
    </Button>
  );

  return (
    <div id="agents-masks">
      <Group
        anchor="agent-masks"
        title={t("agent-masks.masks_title")}
        right={masksReady && masks.length > 0 ? addMaskButton : undefined}
        footer={t("agent-masks.masks_footer")}
      >
        {masks === null ? (
          <div className="px-4 py-4">
            <Loading />
          </div>
        ) : masksError ? (
          <RowFailed
            text={t("agent-masks.masks_load_failed", { error: masksError })}
            retry={t("agent-masks.retry")}
            onRetry={() => void loadMasks()}
          />
        ) : masks.length === 0 ? (
          <div className="flex flex-col items-center gap-2 px-6 py-8 text-center" data-testid="agent-masks-empty">
            <span className="flex size-9 items-center justify-center rounded-card bg-inset text-ink-2 shadow-hairline">
              <Icon name="spark" size={18} />
            </span>
            <p className="text-meta font-medium text-ink">{t("agent-masks.masks_empty_title")}</p>
            <p className="max-w-[380px] text-label leading-relaxed text-ink-3">{t("agent-masks.masks_empty_body")}</p>
            <div className="mt-1">{addMaskButton}</div>
          </div>
        ) : (
          masks.map((mask) => {
            const colors = maskColorClasses(mask.color);
            return (
              <div key={mask.id} className="flex items-start gap-3 px-4 py-3" data-agent-mask={mask.id}>
                <span
                  className={cx(
                    "relative mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-control",
                    colors.badge,
                  )}
                >
                  <Icon name={maskIconName(mask.icon)} size={15} />
                  <span
                    aria-hidden
                    className={cx(
                      "absolute -right-0.5 -bottom-0.5 size-2 rounded-full ring-2 ring-surface",
                      colors.dot,
                    )}
                  />
                </span>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
                    <span className="truncate text-meta font-medium text-ink">{mask.name}</span>
                    <span className="truncate font-mono text-submeta text-ink-3">{mask.id}</span>
                    {supportsMainMask && mainMaskId === mask.id && (
                      <span data-testid={`agent-mask-main-badge-${mask.id}`}>
                        <Pill tone="accent">{t("agent-masks.main_badge")}</Pill>
                      </span>
                    )}
                  </div>
                  {mask.description && (
                    <p className="mt-0.5 line-clamp-2 text-submeta leading-snug text-ink-3">{mask.description}</p>
                  )}
                  <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                    {mask.launcher && <Pill>{mask.launcher}</Pill>}
                    {mask.model && <Pill>{mask.model}</Pill>}
                    {mask.effort && <Pill>{effortLabel(mask.effort)}</Pill>}
                    {mask.permission_mode && (
                      <Pill tone={mask.permission_mode === "bypassPermissions" ? "red" : undefined}>
                        {permissionLabel(mask.permission_mode)}
                      </Pill>
                    )}
                    {mask.readonly && <Pill tone="orange">{t("agent-masks.pill_readonly")}</Pill>}
                    {mask.skills.length > 0 && (
                      <Pill tone="accent">{t("agent-masks.pill_skills_count", { count: mask.skills.length })}</Pill>
                    )}
                    {mask.plugins.length > 0 && (
                      <Pill>{t("agent-masks.pill_plugins_count", { count: mask.plugins.length })}</Pill>
                    )}
                  </div>
                </div>
                <div className="flex shrink-0 items-center gap-1 self-center">
                  <RowConfirm
                    open={deletingMask === mask.id}
                    confirm={t("agent-masks.delete")}
                    busy={busyKey === `delete-mask:${mask.id}`}
                    onCancel={() => setDeletingMask(null)}
                    onConfirm={() =>
                      void runAction(`delete-mask:${mask.id}`, async () => {
                        await deleteAgentMask(mask.id);
                        setMasks((prev) => (prev ?? []).filter((m) => m.id !== mask.id));
                        if (mainMaskId === mask.id) {
                          setMainMaskId("");
                          void refreshAssistant().catch(() => {});
                        }
                        setDeletingMask(null);
                        toast(t("agent-masks.mask_deleted", { name: mask.name }), "info");
                      })
                    }
                    trigger={
                      <>
                        {supportsMainMask && (
                          <Button
                            tone="quiet"
                            size="sm"
                            disabled={Boolean(busyKey)}
                            onClick={() =>
                              void runAction(`main-mask:${mask.id}`, async () => {
                                const next = mainMaskId === mask.id ? "" : mask.id;
                                const res = await api<{ main_mask?: string }>("/assistant", {
                                  method: "PUT",
                                  headers: { [MANAGER_HEADER]: mainManager },
                                  json: { main_mask: next },
                                });
                                const confirmed = typeof res?.main_mask === "string" ? res.main_mask : next;
                                setMainMaskId(confirmed);
                                void refreshAssistant().catch(() => {});
                                toast(
                                  confirmed
                                    ? t("agent-masks.main_bound_toast", { name: mask.name })
                                    : t("agent-masks.main_unbound_toast"),
                                  "info",
                                );
                              })
                            }
                            testId={`agent-mask-main-toggle-${mask.id}`}
                          >
                            {t(mainMaskId === mask.id ? "agent-masks.main_unbind" : "agent-masks.main_set")}
                            <span className="sr-only"> {mask.name}</span>
                          </Button>
                        )}
                        <Button
                          tone="quiet"
                          size="sm"
                          disabled={Boolean(busyKey)}
                          onClick={() => openMaskDialog(mask)}
                          testId={`agent-mask-edit-${mask.id}`}
                        >
                          {t("agent-masks.edit")}
                          <span className="sr-only"> {mask.name}</span>
                        </Button>
                        <Button
                          tone="quiet"
                          size="sm"
                          disabled={Boolean(busyKey)}
                          onClick={() => setDeletingMask(mask.id)}
                          testId={`agent-mask-delete-${mask.id}`}
                        >
                          {t("agent-masks.delete")}
                          <span className="sr-only"> {mask.name}</span>
                        </Button>
                      </>
                    }
                  />
                </div>
              </div>
            );
          })
        )}
      </Group>

      <Group
        anchor="agent-skills"
        title={t("agent-masks.skills_title")}
        right={skillsReady && skills.length > 0 ? addSkillButton : undefined}
        footer={t("agent-masks.skills_footer")}
      >
        {skills === null ? (
          <div className="px-4 py-4">
            <Loading />
          </div>
        ) : skillsError ? (
          <RowFailed
            text={t("agent-masks.skills_load_failed", { error: skillsError })}
            retry={t("agent-masks.retry")}
            onRetry={() => void loadSkills()}
          />
        ) : skills.length === 0 ? (
          <div className="flex flex-col items-center gap-2 px-6 py-8 text-center" data-testid="agent-skills-empty">
            <span className="flex size-9 items-center justify-center rounded-card bg-inset text-ink-2 shadow-hairline">
              <Icon name="book" size={18} />
            </span>
            <p className="text-meta font-medium text-ink">{t("agent-masks.skills_empty_title")}</p>
            <p className="max-w-[380px] text-label leading-relaxed text-ink-3">{t("agent-masks.skills_empty_body")}</p>
            <div className="mt-1">{addSkillButton}</div>
          </div>
        ) : (
          skills.map((skill) => (
            <div key={skill.id} className="flex items-start gap-3 px-4 py-3" data-agent-skill={skill.id}>
              <span className="mt-0.5 flex size-7 shrink-0 items-center justify-center rounded-control bg-inset text-ink-2 shadow-hairline">
                <Icon name="book" size={14} />
              </span>
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
                  <span className="truncate text-meta font-medium text-ink">{skill.name}</span>
                  <span className="truncate font-mono text-submeta text-ink-3">{skill.id}</span>
                </div>
                {skill.description && (
                  <p className="mt-0.5 line-clamp-2 text-submeta leading-snug text-ink-3">{skill.description}</p>
                )}
                <div className="mt-1.5 flex flex-wrap items-center gap-1.5">
                  <Pill tone={skill.source === "managed" ? "accent" : undefined}>{skillSourceLabel(skill.source)}</Pill>
                  {skill.tags.map((tag) => (
                    <Pill key={tag}>{tag}</Pill>
                  ))}
                </div>
              </div>
              <div className="flex shrink-0 items-center gap-1 self-center">
                <RowConfirm
                  open={deletingSkill === skill.id}
                  confirm={t("agent-masks.delete")}
                  busy={busyKey === `delete-skill:${skill.id}`}
                  onCancel={() => setDeletingSkill(null)}
                  onConfirm={() =>
                    void runAction(`delete-skill:${skill.id}`, async () => {
                      await deleteAgentSkill(skill.id);
                      setSkills((prev) => (prev ?? []).filter((s) => s.id !== skill.id));
                      setDeletingSkill(null);
                      toast(t("agent-masks.skill_deleted", { name: skill.name }), "info");
                    })
                  }
                  trigger={
                    <>
                      <Button
                        tone="quiet"
                        size="sm"
                        disabled={Boolean(busyKey)}
                        onClick={() => openSkillDialog(skill)}
                        testId={`agent-skill-edit-${skill.id}`}
                      >
                        {t("agent-masks.edit")}
                        <span className="sr-only"> {skill.name}</span>
                      </Button>
                      <Button
                        tone="quiet"
                        size="sm"
                        disabled={Boolean(busyKey)}
                        onClick={() => setDeletingSkill(skill.id)}
                        testId={`agent-skill-delete-${skill.id}`}
                      >
                        {t("agent-masks.delete")}
                        <span className="sr-only"> {skill.name}</span>
                      </Button>
                    </>
                  }
                />
              </div>
            </div>
          ))
        )}
      </Group>

      {editingMask && (
        <MaskEditorDialog
          key={editingMask.n}
          open={editingMask.open}
          editing={editingMask.item}
          managedSkills={skills ?? []}
          availablePlugins={availablePlugins}
          onClose={() => setEditingMask((prev) => (prev ? { ...prev, open: false } : null))}
          onSaved={(saved, created) => {
            setMasks((prev) => {
              const list = prev ?? [];
              return created ? [...list, saved] : list.map((m) => (m.id === saved.id ? saved : m));
            });
            toast(t(created ? "agent-masks.mask_created" : "agent-masks.mask_updated", { name: saved.name }), "ok");
          }}
        />
      )}

      {editingSkill && (
        <SkillEditorDialog
          key={editingSkill.n}
          open={editingSkill.open}
          editing={editingSkill.item}
          onClose={() => setEditingSkill((prev) => (prev ? { ...prev, open: false } : null))}
          onSaved={(saved, created) => {
            setSkills((prev) => {
              const list = prev ?? [];
              return created ? [...list, saved] : list.map((s) => (s.id === saved.id ? saved : s));
            });
            toast(t(created ? "agent-masks.skill_created" : "agent-masks.skill_updated", { name: saved.name }), "ok");
          }}
        />
      )}
    </div>
  );
}

function MaskEditorDialog({
  open,
  editing,
  managedSkills,
  availablePlugins,
  onClose,
  onSaved,
}: {
  open: boolean;
  editing: AgentMask | null;
  managedSkills: AgentSkill[];
  availablePlugins: PluginOption[];
  onClose: () => void;
  onSaved: (mask: AgentMask, created: boolean) => void;
}) {
  const [name, setName] = useState(editing?.name ?? "");
  const [slugId, setSlugId] = useState(editing?.id ?? "");
  const [description, setDescription] = useState(editing?.description ?? "");
  const [icon, setIcon] = useState(editing?.icon || "spark");
  const [color, setColor] = useState(editing?.color || "blue");
  const [launcher, setLauncher] = useState(editing?.launcher ?? "");
  const [model, setModel] = useState(editing?.model ?? "");
  const [effort, setEffort] = useState(editing?.effort ?? "");
  const [permissionMode, setPermissionMode] = useState(editing?.permission_mode ?? "");
  const [readonly, setReadonly] = useState(editing?.readonly ?? false);
  const [selectedSkills, setSelectedSkills] = useState<string[]>(editing?.skills ?? []);
  const [customSkill, setCustomSkill] = useState("");
  const [pluginsText, setPluginsText] = useState((editing?.plugins ?? []).join(", "));
  const [systemPrompt, setSystemPrompt] = useState(editing?.system_prompt ?? "");
  const [tried, setTried] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const ids = {
    name: useId(),
    slug: useId(),
    description: useId(),
    launcher: useId(),
    launcherList: useId(),
    model: useId(),
    effort: useId(),
    permission: useId(),
    customSkill: useId(),
    plugins: useId(),
    systemPrompt: useId(),
  };

  const nameMissing = !name.trim();

  const toggleSkill = (slug: string) => {
    setSelectedSkills((prev) => (prev.includes(slug) ? prev.filter((s) => s !== slug) : [...prev, slug]));
  };

  const selectedPlugins = parseCommaList(pluginsText);
  const togglePlugin = (pluginId: string) => {
    const next = selectedPlugins.includes(pluginId)
      ? selectedPlugins.filter((id) => id !== pluginId)
      : [...selectedPlugins, pluginId];
    setPluginsText(next.join(", "));
  };

  const addCustomSkill = () => {
    const slug = customSkill.trim();
    if (!slug) return;
    setSelectedSkills((prev) => (prev.includes(slug) ? prev : [...prev, slug]));
    setCustomSkill("");
  };

  const save = async () => {
    setTried(true);
    if (nameMissing || busy) return;
    setBusy(true);
    setError("");
    const payload = {
      name: name.trim(),
      description: description.trim(),
      icon,
      color,
      launcher: launcher.trim(),
      model: model.trim(),
      effort,
      permission_mode: permissionMode,
      readonly,
      skills: selectedSkills,
      plugins: parseCommaList(pluginsText),
      system_prompt: systemPrompt,
    };
    try {
      const saved = editing
        ? await updateAgentMask(editing.id, payload)
        : await createAgentMask({ ...payload, id: slugId.trim() || undefined });
      onSaved(saved, !editing);
      onClose();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open}
      onClose={() => !busy && onClose()}
      width={560}
      title={t(editing ? "agent-masks.mask_edit_title" : "agent-masks.mask_new_title")}
      footer={
        <>
          <Button tone="quiet" disabled={busy} onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button tone="primary" busy={busy} disabled={busy} onClick={() => void save()} testId="agent-mask-save">
            {t("agent-masks.save")}
          </Button>
        </>
      }
    >
      <form
        className="space-y-3"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div>
            <label htmlFor={ids.name} className="block text-xs font-medium text-ink-2">
              {t("agent-masks.field_name")}
            </label>
            <input
              id={ids.name}
              className={cx(settingsInputClass, "mt-1")}
              value={name}
              placeholder={t("agent-masks.field_name_placeholder")}
              disabled={busy}
              autoFocus
              aria-invalid={tried && nameMissing ? true : undefined}
              data-testid="agent-mask-name"
              onChange={(e) => {
                setName(e.target.value);
                setError("");
              }}
            />
            {tried && nameMissing && (
              <p role="alert" className="mt-1 text-xs text-red">
                {t("agent-masks.field_name_required")}
              </p>
            )}
          </div>
          <div>
            <label htmlFor={ids.slug} className="block text-xs font-medium text-ink-2">
              {t(editing ? "agent-masks.field_id_readonly" : "agent-masks.field_id")}
            </label>
            <input
              id={ids.slug}
              className={cx(settingsInputClass, "mt-1 font-mono")}
              value={slugId}
              placeholder={t("agent-masks.field_id_placeholder")}
              disabled={busy || Boolean(editing)}
              readOnly={Boolean(editing)}
              spellCheck={false}
              data-testid="agent-mask-id"
              onChange={(e) => setSlugId(e.target.value)}
            />
          </div>
        </div>

        <div>
          <label htmlFor={ids.description} className="block text-xs font-medium text-ink-2">
            {t("agent-masks.field_description")}
          </label>
          <input
            id={ids.description}
            className={cx(settingsInputClass, "mt-1")}
            value={description}
            placeholder={t("agent-masks.field_description_placeholder")}
            disabled={busy}
            data-testid="agent-mask-description"
            onChange={(e) => setDescription(e.target.value)}
          />
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div>
            <div className="text-xs font-medium text-ink-2">{t("agent-masks.field_icon")}</div>
            <div className="mt-1 flex flex-wrap gap-1.5" role="group" aria-label={t("agent-masks.field_icon")}>
              {MASK_ICON_PRESETS.map((preset) => {
                const selected = icon === preset;
                const label = t(`agent-masks.icon_${preset}`);
                return (
                  <button
                    key={preset}
                    type="button"
                    aria-label={label}
                    aria-pressed={selected}
                    title={label}
                    disabled={busy}
                    data-mask-icon={preset}
                    onClick={() => setIcon(preset)}
                    className={cx(
                      "flex size-8 items-center justify-center rounded-control transition-colors",
                      selected
                        ? "bg-ink text-surface"
                        : "bg-surface text-ink-2 shadow-btn hover:bg-hover hover:text-ink",
                    )}
                  >
                    <Icon name={preset} size={14} />
                  </button>
                );
              })}
            </div>
          </div>
          <div>
            <div className="text-xs font-medium text-ink-2">{t("agent-masks.field_color")}</div>
            <div className="mt-1 flex flex-wrap gap-1.5" role="group" aria-label={t("agent-masks.field_color")}>
              {MASK_COLOR_PRESETS.map((preset) => {
                const selected = color === preset;
                const label = t(`agent-masks.color_${preset}`);
                const classes = maskColorClasses(preset);
                return (
                  <button
                    key={preset}
                    type="button"
                    aria-label={label}
                    aria-pressed={selected}
                    title={label}
                    disabled={busy}
                    data-mask-color={preset}
                    onClick={() => setColor(preset)}
                    className={cx(
                      "flex size-8 items-center justify-center rounded-control bg-surface transition-shadow",
                      selected ? classes.border : "shadow-btn hover:bg-hover",
                    )}
                  >
                    <span className={cx("size-3.5 rounded-full", classes.dot)} />
                  </button>
                );
              })}
            </div>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div>
            <label htmlFor={ids.launcher} className="block text-xs font-medium text-ink-2">
              {t("agent-masks.field_launcher")}
            </label>
            <input
              id={ids.launcher}
              list={ids.launcherList}
              className={cx(settingsInputClass, "mt-1 font-mono")}
              value={launcher}
              placeholder={t("agent-masks.field_launcher_placeholder")}
              disabled={busy}
              spellCheck={false}
              data-testid="agent-mask-launcher"
              onChange={(e) => setLauncher(e.target.value)}
            />
            <datalist id={ids.launcherList}>
              {LAUNCHER_SUGGESTIONS.map((item) => (
                <option key={item} value={item} />
              ))}
            </datalist>
          </div>
          <div>
            <label htmlFor={ids.model} className="block text-xs font-medium text-ink-2">
              {t("agent-masks.field_model")}
            </label>
            <input
              id={ids.model}
              className={cx(settingsInputClass, "mt-1 font-mono")}
              value={model}
              placeholder={t("agent-masks.field_model_placeholder")}
              disabled={busy}
              spellCheck={false}
              data-testid="agent-mask-model"
              onChange={(e) => setModel(e.target.value)}
            />
          </div>
        </div>

        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div>
            <label htmlFor={ids.effort} className="block text-xs font-medium text-ink-2">
              {t("agent-masks.field_effort")}
            </label>
            <select
              id={ids.effort}
              className={cx(settingsFieldClass, "mt-1 w-full")}
              value={effort}
              disabled={busy}
              data-testid="agent-mask-effort"
              onChange={(e) => setEffort(e.target.value)}
            >
              <option value="">{t("agent-masks.field_effort_default")}</option>
              {EFFORT_OPTIONS.map((opt) => (
                <option key={opt} value={opt}>
                  {effortLabel(opt)}
                </option>
              ))}
            </select>
          </div>
          <div>
            <label htmlFor={ids.permission} className="block text-xs font-medium text-ink-2">
              {t("agent-masks.field_permission_mode")}
            </label>
            <select
              id={ids.permission}
              className={cx(settingsFieldClass, "mt-1 w-full")}
              value={permissionMode}
              disabled={busy}
              data-testid="agent-mask-permission-mode"
              onChange={(e) => setPermissionMode(e.target.value)}
            >
              <option value="">{t("agent-masks.field_permission_default")}</option>
              {PERMISSION_OPTIONS.map((opt) => (
                <option key={opt} value={opt}>
                  {permissionLabel(opt)}
                </option>
              ))}
            </select>
          </div>
        </div>

        <div className="flex items-center justify-between gap-3 rounded-control bg-inset px-3 py-2 shadow-hairline">
          <div className="min-w-0 flex-1">
            <div className="text-meta font-medium text-ink">{t("agent-masks.field_readonly")}</div>
            <p className="text-submeta text-ink-3">{t("agent-masks.field_readonly_hint")}</p>
          </div>
          <Switch on={readonly} onChange={setReadonly} disabled={busy} label={t("agent-masks.field_readonly")} />
        </div>

        <div>
          <div className="text-xs font-medium text-ink-2">{t("agent-masks.field_skills")}</div>
          {managedSkills.length > 0 && (
            <div className="mt-1.5 rounded-control bg-inset p-2.5 shadow-hairline">
              <div className="mb-1.5 text-submeta font-medium text-ink-3">{t("agent-masks.field_skills_managed")}</div>
              <div className="flex flex-wrap gap-1.5">
                {managedSkills.map((skill) => {
                  const checked = selectedSkills.includes(skill.id);
                  return (
                    <label
                      key={skill.id}
                      className={cx(
                        "inline-flex cursor-pointer items-center gap-1.5 rounded-control px-2.5 py-1 text-label transition-colors",
                        checked
                          ? "bg-accent-tint font-medium text-accent-ink"
                          : "bg-surface text-ink-2 shadow-btn hover:bg-hover hover:text-ink",
                      )}
                    >
                      <input
                        type="checkbox"
                        checked={checked}
                        disabled={busy}
                        onChange={() => toggleSkill(skill.id)}
                        className="accent-accent"
                        data-mask-skill-checkbox={skill.id}
                      />
                      <span>{skill.name}</span>
                    </label>
                  );
                })}
              </div>
            </div>
          )}
          <div className="mt-2 flex items-center gap-2">
            <input
              id={ids.customSkill}
              className={cx(settingsInputClass, "flex-1 font-mono")}
              value={customSkill}
              placeholder={t("agent-masks.field_skills_custom_placeholder")}
              disabled={busy}
              spellCheck={false}
              data-testid="agent-mask-custom-skill"
              onChange={(e) => setCustomSkill(e.target.value)}
              onKeyDown={(e) => {
                if (e.key === "Enter") {
                  e.preventDefault();
                  addCustomSkill();
                }
              }}
            />
            <Button
              tone="secondary"
              disabled={busy || !customSkill.trim()}
              onClick={addCustomSkill}
              testId="agent-mask-custom-skill-add"
            >
              {t("agent-masks.field_skills_add")}
            </Button>
          </div>
          {selectedSkills.length > 0 && (
            <div className="mt-2 flex flex-wrap gap-1.5" data-testid="agent-mask-selected-skills">
              {selectedSkills.map((slug) => {
                const matched = managedSkills.find((s) => s.id === slug);
                const display = matched ? `${matched.name} (${slug})` : slug;
                return (
                  <span
                    key={slug}
                    className="inline-flex h-6 items-center gap-1 rounded-full bg-inset px-2 text-submeta text-ink-2 shadow-hairline"
                  >
                    <span className="font-mono">{display}</span>
                    <button
                      type="button"
                      disabled={busy}
                      aria-label={t("agent-masks.field_skills_remove", { name: slug })}
                      onClick={() => toggleSkill(slug)}
                      className="flex size-4 items-center justify-center rounded-full text-ink-3 hover:bg-hover hover:text-ink"
                    >
                      <Icon name="x" size={10} stroke={2.4} />
                    </button>
                  </span>
                );
              })}
            </div>
          )}
        </div>

        <div>
          <label htmlFor={ids.plugins} className="block text-xs font-medium text-ink-2">
            {t("agent-masks.field_plugins")}
          </label>
          {availablePlugins.length > 0 && (
            <div className="mt-1.5 rounded-control bg-inset p-2.5 shadow-hairline" data-testid="agent-mask-available-plugins">
              <div className="text-submeta font-medium text-ink-3">{t("agent-masks.field_plugins_available")}</div>
              <p className="mt-0.5 text-submeta text-ink-3">{t("agent-masks.field_plugins_available_hint")}</p>
              <div className="mt-1.5 flex flex-wrap gap-1.5">
                {availablePlugins.map((plugin) => {
                  const checked = selectedPlugins.includes(plugin.id);
                  return (
                    <label
                      key={plugin.id}
                      className={cx(
                        "inline-flex cursor-pointer items-center gap-1.5 rounded-control px-2.5 py-1 text-label transition-colors",
                        checked
                          ? "bg-accent-tint font-medium text-accent-ink"
                          : "bg-surface text-ink-2 shadow-btn hover:bg-hover hover:text-ink",
                      )}
                    >
                      <input
                        type="checkbox"
                        checked={checked}
                        disabled={busy}
                        onChange={() => togglePlugin(plugin.id)}
                        className="accent-accent"
                        data-mask-plugin-checkbox={plugin.id}
                      />
                      <span>{plugin.name}</span>
                      <span className="font-mono text-submeta text-ink-3">({plugin.id})</span>
                      <span
                        className={cx(
                          "rounded-full px-1.5 py-0.5 text-submeta shadow-hairline",
                          plugin.enabled ? "bg-surface text-ink-2" : "bg-surface text-ink-3",
                        )}
                      >
                        {t(plugin.enabled ? "agent-masks.field_plugins_enabled_tag" : "agent-masks.field_plugins_disabled_tag")}
                      </span>
                    </label>
                  );
                })}
              </div>
            </div>
          )}
          <input
            id={ids.plugins}
            className={cx(settingsInputClass, "mt-1.5 font-mono")}
            value={pluginsText}
            placeholder={t("agent-masks.field_plugins_placeholder")}
            disabled={busy}
            spellCheck={false}
            data-testid="agent-mask-plugins"
            onChange={(e) => setPluginsText(e.target.value)}
          />
        </div>

        <div>
          <label htmlFor={ids.systemPrompt} className="block text-xs font-medium text-ink-2">
            {t("agent-masks.field_system_prompt")}
          </label>
          <textarea
            id={ids.systemPrompt}
            className={cx(areaClass, "mt-1 min-h-24")}
            rows={4}
            value={systemPrompt}
            placeholder={t("agent-masks.field_system_prompt_placeholder")}
            disabled={busy}
            data-testid="agent-mask-system-prompt"
            onChange={(e) => setSystemPrompt(e.target.value)}
          />
        </div>

        {error && (
          <p role="alert" className="text-xs text-red">
            {error}
          </p>
        )}
      </form>
    </Dialog>
  );
}

function SkillEditorDialog({
  open,
  editing,
  onClose,
  onSaved,
}: {
  open: boolean;
  editing: AgentSkill | null;
  onClose: () => void;
  onSaved: (skill: AgentSkill, created: boolean) => void;
}) {
  const [name, setName] = useState(editing?.name ?? "");
  const [slugId, setSlugId] = useState(editing?.id ?? "");
  const [description, setDescription] = useState(editing?.description ?? "");
  const [tagsText, setTagsText] = useState((editing?.tags ?? []).join(", "));
  const [content, setContent] = useState(editing?.content ?? "");
  const [tried, setTried] = useState(false);
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");

  const ids = {
    name: useId(),
    slug: useId(),
    description: useId(),
    tags: useId(),
    content: useId(),
  };

  const nameMissing = !name.trim();

  const save = async () => {
    setTried(true);
    if (nameMissing || busy) return;
    setBusy(true);
    setError("");
    const payload = {
      name: name.trim(),
      description: description.trim(),
      content,
      tags: parseCommaList(tagsText),
      source: editing?.source || "managed",
    };
    try {
      const saved = editing
        ? await updateAgentSkill(editing.id, payload)
        : await createAgentSkill({ ...payload, id: slugId.trim() || undefined });
      onSaved(saved, !editing);
      onClose();
    } catch (e) {
      setError(errorText(e));
    } finally {
      setBusy(false);
    }
  };

  return (
    <Dialog
      open={open}
      onClose={() => !busy && onClose()}
      width={560}
      title={t(editing ? "agent-masks.skill_edit_title" : "agent-masks.skill_new_title")}
      footer={
        <>
          <Button tone="quiet" disabled={busy} onClick={onClose}>
            {t("common.cancel")}
          </Button>
          <Button tone="primary" busy={busy} disabled={busy} onClick={() => void save()} testId="agent-skill-save">
            {t("agent-masks.save")}
          </Button>
        </>
      }
    >
      <form
        className="space-y-3"
        onSubmit={(e) => {
          e.preventDefault();
          void save();
        }}
      >
        <div className="grid grid-cols-1 gap-3 sm:grid-cols-2">
          <div>
            <label htmlFor={ids.name} className="block text-xs font-medium text-ink-2">
              {t("agent-masks.field_name")}
            </label>
            <input
              id={ids.name}
              className={cx(settingsInputClass, "mt-1")}
              value={name}
              placeholder={t("agent-masks.skill_name_placeholder")}
              disabled={busy}
              autoFocus
              aria-invalid={tried && nameMissing ? true : undefined}
              data-testid="agent-skill-name"
              onChange={(e) => {
                setName(e.target.value);
                setError("");
              }}
            />
            {tried && nameMissing && (
              <p role="alert" className="mt-1 text-xs text-red">
                {t("agent-masks.field_name_required")}
              </p>
            )}
          </div>
          <div>
            <label htmlFor={ids.slug} className="block text-xs font-medium text-ink-2">
              {t(editing ? "agent-masks.field_id_readonly" : "agent-masks.field_id")}
            </label>
            <input
              id={ids.slug}
              className={cx(settingsInputClass, "mt-1 font-mono")}
              value={slugId}
              placeholder={t("agent-masks.field_id_placeholder")}
              disabled={busy || Boolean(editing)}
              readOnly={Boolean(editing)}
              spellCheck={false}
              data-testid="agent-skill-id"
              onChange={(e) => setSlugId(e.target.value)}
            />
          </div>
        </div>

        <div>
          <label htmlFor={ids.description} className="block text-xs font-medium text-ink-2">
            {t("agent-masks.field_description")}
          </label>
          <input
            id={ids.description}
            className={cx(settingsInputClass, "mt-1")}
            value={description}
            placeholder={t("agent-masks.skill_description_placeholder")}
            disabled={busy}
            data-testid="agent-skill-description"
            onChange={(e) => setDescription(e.target.value)}
          />
        </div>

        <div>
          <label htmlFor={ids.tags} className="block text-xs font-medium text-ink-2">
            {t("agent-masks.skill_tags")}
          </label>
          <input
            id={ids.tags}
            className={cx(settingsInputClass, "mt-1")}
            value={tagsText}
            placeholder={t("agent-masks.skill_tags_placeholder")}
            disabled={busy}
            data-testid="agent-skill-tags"
            onChange={(e) => setTagsText(e.target.value)}
          />
        </div>

        <div>
          <label htmlFor={ids.content} className="block text-xs font-medium text-ink-2">
            {t("agent-masks.skill_content")}
          </label>
          <textarea
            id={ids.content}
            className={cx(areaClass, "mt-1 min-h-36 font-mono")}
            rows={8}
            value={content}
            placeholder={t("agent-masks.skill_content_placeholder")}
            disabled={busy}
            data-testid="agent-skill-content"
            onChange={(e) => setContent(e.target.value)}
          />
        </div>

        {error && (
          <p role="alert" className="text-xs text-red">
            {error}
          </p>
        )}
      </form>
    </Dialog>
  );
}
