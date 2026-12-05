// Filesystem / directory-tree Agent observability view (/agents/tree).
// Lazy-loaded via App.tsx so its code, CSS (agent-tree.css), and i18n namespace (agent-tree.json)
// add zero bytes to FIRST_SCREEN_BUDGET.
import "./agent-tree.css";
import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type CSSProperties } from "react";
import { t } from "../i18n";
import { errorText } from "../lib/api";
import { ago } from "../lib/format";
import { useChosenManager } from "../lib/manager-choice";
import { href, navigate, onLinkClick } from "../lib/router";
import { getState, subscribe, useStore } from "../lib/store";
import {
  collectExpandableIds,
  collectInitialExpandedIds,
  countTreeNodes,
  fetchAgentTree,
  filterAgentTree,
  findNodeById,
  findNodePath,
  formatRuntimeTag,
  maskColorClass,
  maskIconName,
  nodeRoute,
  readAgentTreeDetailMode,
  resolveTreeSessionTarget,
  writeAgentTreeDetailMode,
  type AgentTreeDetailMode,
  type AgentTreeNode,
  type AgentTreeResponse,
  type TreeStatusFilter,
} from "../lib/agent-tree";
import { Button, cx, Loading } from "../ui/atoms";
import { Icon } from "../ui/icons";
import { AgentsAdd } from "./agents/AgentsAdd";
import { ShellHeaderSlots } from "./ShellSwitch";

const AgentTreeSessionPane = lazy(() =>
  import("./AgentTreeSessionPane").then((m) => ({ default: m.AgentTreeSessionPane })),
);

const POLL_INTERVAL_MS = 10_000;
const STORE_DEBOUNCE_MS = 600;

function isEditableTarget(target: EventTarget | null): boolean {
  if (!(target instanceof HTMLElement)) return false;
  if (target.isContentEditable) return true;
  const tag = target.tagName;
  return tag === "INPUT" || tag === "TEXTAREA" || tag === "SELECT";
}

export interface AgentTreeProps {
  onToggleSidebar: () => void;
  onNewAgent: () => void;
}

function displayNodeTitle(node: AgentTreeNode): string {
  return node.kind === "root" ? t("agent-tree.root_label") : node.title;
}

export function AgentTree({ onToggleSidebar, onNewAgent }: AgentTreeProps) {
  const manager = useChosenManager() ?? undefined;
  const assistantMachineId = useStore((s) => s.assistant?.machine_id ?? "");
  const [data, setData] = useState<AgentTreeResponse | null>(null);
  const [loading, setLoading] = useState(true);
  const [refreshing, setRefreshing] = useState(false);
  const [error, setError] = useState("");
  const [statusFilter, setStatusFilter] = useState<TreeStatusFilter>("all");
  const [query, setQuery] = useState("");
  const [includeDone, setIncludeDone] = useState(true);
  const [expandedIds, setExpandedIds] = useState<Set<string>>(() => new Set());
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [detailMode, setDetailMode] = useState<AgentTreeDetailMode>(() => readAgentTreeDetailMode());

  const initializedExpandRef = useRef(false);
  const abortRef = useRef<AbortController | null>(null);
  const debounceRef = useRef<ReturnType<typeof setTimeout> | null>(null);

  const loadTree = useCallback(
    async (opts?: { silent?: boolean }) => {
      abortRef.current?.abort();
      const controller = new AbortController();
      abortRef.current = controller;
      if (opts?.silent) setRefreshing(true);
      else setLoading((prev) => prev || !data);

      try {
        const res = await fetchAgentTree({
          includeDone,
          manager,
          signal: controller.signal,
        });
        if (controller.signal.aborted) return;
        setData(res);
        setError("");
        if (!initializedExpandRef.current) {
          initializedExpandRef.current = true;
          setExpandedIds(new Set(collectInitialExpandedIds(res.root, 2)));
        }
      } catch (err) {
        if (controller.signal.aborted) return;
        setError(errorText(err) || t("agent-tree.load_failed"));
      } finally {
        if (!controller.signal.aborted) {
          setLoading(false);
          setRefreshing(false);
        }
      }
    },
    // eslint-disable-next-line react-hooks/exhaustive-deps
    [includeDone, manager],
  );

  // Initial load and reload when includeDone / manager changes.
  useEffect(() => {
    void loadTree({ silent: Boolean(data) });
    return () => {
      abortRef.current?.abort();
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [loadTree]);

  // Background polling every 10s without scroll jump or losing expand state.
  useEffect(() => {
    const timer = setInterval(() => {
      if (typeof document === "undefined" || document.visibilityState === "visible") {
        void loadTree({ silent: true });
      }
    }, POLL_INTERVAL_MS);
    return () => clearInterval(timer);
  }, [loadTree]);

  // Refresh quietly when store sessions/todos change or window regains focus.
  useEffect(() => {
    let lastSessions = getState().sessions;
    let lastTodos = getState().todos;

    const scheduleSilentRefresh = () => {
      if (debounceRef.current) clearTimeout(debounceRef.current);
      debounceRef.current = setTimeout(() => {
        debounceRef.current = null;
        void loadTree({ silent: true });
      }, STORE_DEBOUNCE_MS);
    };

    const unsub = subscribe(() => {
      const state = getState();
      if (state.sessions !== lastSessions || state.todos !== lastTodos) {
        lastSessions = state.sessions;
        lastTodos = state.todos;
        scheduleSilentRefresh();
      }
    });

    const onFocus = () => scheduleSilentRefresh();
    if (typeof window !== "undefined") window.addEventListener("focus", onFocus);

    return () => {
      unsub();
      if (typeof window !== "undefined") window.removeEventListener("focus", onFocus);
      if (debounceRef.current) clearTimeout(debounceRef.current);
    };
  }, [loadTree]);

  // 按 Esc 关闭右侧详情抽屉/取消选中；若焦点位于可编辑区域（如会话输入框或搜索框）或已被上层浮层处理则忽略。
  useEffect(() => {
    if (!selectedId || typeof window === "undefined") return;
    const onKeyDown = (e: KeyboardEvent) => {
      if (e.key !== "Escape" || e.defaultPrevented || isEditableTarget(e.target)) return;
      setSelectedId(null);
    };
    window.addEventListener("keydown", onKeyDown);
    return () => window.removeEventListener("keydown", onKeyDown);
  }, [selectedId]);

  const isFiltering = statusFilter !== "all" || query.trim().length > 0;

  const filtered = useMemo(() => {
    if (!data) return null;
    return filterAgentTree(data.root, { status: statusFilter, query });
  }, [data, statusFilter, query]);

  const effectiveExpandedIds = useMemo(() => {
    if (!filtered || filtered.autoExpandIds.size === 0) return expandedIds;
    const next = new Set(expandedIds);
    for (const id of filtered.autoExpandIds) next.add(id);
    return next;
  }, [expandedIds, filtered]);

  const selectedNode = useMemo(() => {
    if (!data || !selectedId) return null;
    return findNodeById(data.root, selectedId);
  }, [data, selectedId]);

  const selectedPath = useMemo(() => {
    if (!data || !selectedNode) return [];
    return findNodePath(data.root, selectedNode.id);
  }, [data, selectedNode]);

  const summary = data?.summary;
  const totalInSource = data ? countTreeNodes(data.root) : 0;
  const totalInFiltered = filtered ? countTreeNodes(filtered.root) : 0;

  const toggleExpand = useCallback((id: string) => {
    setExpandedIds((prev) => {
      const next = new Set(prev);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  }, []);

  const handleExpandAll = useCallback(() => {
    if (!filtered) return;
    setExpandedIds(new Set(collectExpandableIds(filtered.root)));
  }, [filtered]);

  const handleCollapseAll = useCallback(() => {
    setExpandedIds(new Set());
  }, []);

  const handleFilterClick = useCallback((next: TreeStatusFilter) => {
    setStatusFilter(next);
    if (next === "done") setIncludeDone(true);
  }, []);

  const handleIncludeDoneChange = useCallback((checked: boolean) => {
    setIncludeDone(checked);
    if (!checked) {
      setStatusFilter((prev) => (prev === "done" ? "all" : prev));
    }
  }, []);

  const handleClearFilters = useCallback(() => {
    setStatusFilter("all");
    setQuery("");
  }, []);

  const openNodeSession = useCallback((node: AgentTreeNode) => {
    const dest = nodeRoute(node);
    if (dest) navigate(dest);
  }, []);

  const handleDetailModeChange = useCallback((next: AgentTreeDetailMode) => {
    setDetailMode(next);
    writeAgentTreeDetailMode(next);
  }, []);

  const workingCount = (summary?.working ?? 0) + (summary?.waiting ?? 0);
  const attentionCount = (summary?.needs_user ?? 0) + (summary?.error ?? 0);
  const idleCount = (summary?.idle ?? 0) + (summary?.offline ?? 0);
  const hiddenDoneCount = summary?.hidden_done ?? 0;
  const doneCount = (summary?.done ?? 0) + hiddenDoneCount;
  const hasHiddenDone = !includeDone && hiddenDoneCount > 0;
  const totalCount = summary?.total ?? totalInSource;

  const filterOptions: {
    id: TreeStatusFilter;
    label: string;
    count: number;
    tone?: string;
    title?: string;
    hint?: string;
  }[] = [
    { id: "all", label: t("agent-tree.filter_all"), count: totalCount },
    { id: "working", label: t("agent-tree.filter_working"), count: workingCount, tone: "at-pill--working" },
    { id: "needs_user", label: t("agent-tree.filter_needs_user"), count: attentionCount, tone: "at-pill--attention" },
    { id: "idle", label: t("agent-tree.filter_idle"), count: idleCount, tone: "at-pill--idle" },
    {
      id: "done",
      label: t("agent-tree.filter_done"),
      count: doneCount,
      tone: hasHiddenDone ? "at-pill--done-hidden" : undefined,
      title: hasHiddenDone ? t("agent-tree.filter_done_hidden_hint", { count: hiddenDoneCount }) : undefined,
      hint: hasHiddenDone ? t("agent-tree.filter_done_hidden_tag") : undefined,
    },
  ];

  const renderBranch = (nodes: AgentTreeNode[]): React.ReactNode =>
    nodes.map((node) => {
      const hasVisibleChildren = node.children.length > 0;
      const isFolder = hasVisibleChildren || node.child_count > 0;
      const isExpanded = effectiveExpandedIds.has(node.id);
      const isSelected = selectedNode?.id === node.id;
      const isDirectMatch = !isFiltering || Boolean(filtered?.matchedIds.has(node.id));
      const dest = nodeRoute(node);
      const runtimeTag = formatRuntimeTag(node);
      const maskLabel = node.mask_name || node.mask_id;
      const depth = Math.max(1, node.depth);
      const rowStyle = { "--at-depth": depth } as CSSProperties;
      const badgeTitle =
        node.active_child_count > 0
          ? t("agent-tree.child_badge_active", { active: node.active_child_count, total: node.child_count })
          : t("agent-tree.child_badge_total", { total: node.child_count });

      return (
        <div key={node.id} role="treeitem" aria-expanded={hasVisibleChildren ? isExpanded : undefined} aria-selected={isSelected}>
          <div
            data-testid={`tree-node-${node.id}`}
            data-node-kind={node.kind}
            data-node-status={node.status}
            data-depth={depth}
            style={rowStyle}
            className={cx(
              "at-node-row",
              isSelected && "at-node-row--selected",
              isFiltering && !isDirectMatch && "at-node-row--context",
            )}
            onClick={() => setSelectedId(node.id)}
            onDoubleClick={() => openNodeSession(node)}
          >
            <span className="at-guides" aria-hidden="true">
              {Array.from({ length: depth }, (_, level) => (
                <span
                  key={level}
                  className="at-guide-line"
                  style={{ left: `calc(${level} * var(--at-indent) + 16px)` }}
                />
              ))}
            </span>

            {hasVisibleChildren ? (
              <button
                type="button"
                className="at-chevron-btn"
                data-testid={`tree-toggle-${node.id}`}
                aria-label={isExpanded ? t("agent-tree.collapse_node") : t("agent-tree.expand_node")}
                onClick={(e) => {
                  e.stopPropagation();
                  toggleExpand(node.id);
                }}
              >
                <Icon
                  name="chevronRight"
                  size={13}
                  className={cx("at-chevron-icon", isExpanded && "at-chevron-icon--open")}
                />
              </button>
            ) : (
              <span className="at-chevron-spacer" aria-hidden="true" />
            )}

            <span className={cx("at-node-icon", isFolder && "at-node-icon--folder")} aria-hidden="true">
              <Icon
                name={isFolder ? "folder" : node.kind === "conversation" ? "chat" : "agent"}
                size={15}
              />
            </span>

            <div className="at-node-main">
              <div className="at-node-top">
                <span
                  className={cx("at-dot", `at-dot--${node.status}`)}
                  title={t(`agent-tree.status_${node.status}`)}
                />
                <span
                  className={cx(
                    "at-node-title",
                    (isFolder || node.status === "working" || node.status === "needs_user") &&
                      "at-node-title--strong",
                  )}
                >
                  {node.title}
                </span>

                {isFolder && node.child_count > 0 && (
                  <span
                    className={cx(
                      "at-count-badge",
                      node.active_child_count > 0 && "at-count-badge--active",
                    )}
                    title={badgeTitle}
                    aria-label={badgeTitle}
                  >
                    {node.active_child_count > 0
                      ? `${node.active_child_count}/${node.child_count}`
                      : String(node.child_count)}
                  </span>
                )}

                {maskLabel && (
                  <span
                    className={cx("at-mask", maskColorClass(node.mask_color))}
                    data-testid={`tree-mask-${node.id}`}
                  >
                    <Icon name={maskIconName(node.mask_icon)} size={11} />
                    <span className="at-mask-text">{maskLabel}</span>
                  </span>
                )}

                <span className="at-depth" data-testid={`tree-depth-${node.id}`}>
                  {`D${depth}`}
                </span>

                {runtimeTag && (
                  <span className="at-runtime" title={runtimeTag}>
                    {runtimeTag}
                  </span>
                )}

                {dest && (
                  <button
                    type="button"
                    className="at-quick-open"
                    title={t("agent-tree.quick_open")}
                    aria-label={t("agent-tree.quick_open")}
                    onClick={(e) => {
                      e.stopPropagation();
                      navigate(dest);
                    }}
                  >
                    <Icon name="arrowUpRight" size={14} />
                  </button>
                )}
              </div>

              {(node.current_activity || node.output_preview) && (
                <div className="at-node-sub">
                  {node.current_activity && (
                    <div className="at-activity-line">
                      <Icon name="activity" size={11} />
                      <span className="at-activity-text">{node.current_activity}</span>
                    </div>
                  )}
                  {node.output_preview && (
                    <div className="at-output-line">{node.output_preview}</div>
                  )}
                </div>
              )}
            </div>
          </div>

          {hasVisibleChildren && isExpanded && (
            <div role="group">{renderBranch(node.children)}</div>
          )}
        </div>
      );
    });

  const rootNode = filtered?.root ?? null;
  const rootExpanded = rootNode ? effectiveExpandedIds.has(rootNode.id) : false;
  const selectedRoute = selectedNode ? nodeRoute(selectedNode) : null;
  const selectedSessionTarget = useMemo(
    () => resolveTreeSessionTarget(selectedNode, assistantMachineId),
    [selectedNode, assistantMachineId],
  );

  return (
    <div className="at-page" data-testid="agent-tree-page">
      <header className="at-header">
        <h1 className="at-title">{t("agent-tree.title")}</h1>
        <ShellHeaderSlots
          page="agents"
          onToggleSidebar={onToggleSidebar}
          endWide
          end={
            <>
              <div className="at-view-switch" data-testid="agents-view-switch">
                <a
                  href={href({ name: "agent-list" })}
                  onClick={(e) => onLinkClick(e, { name: "agent-list" })}
                  aria-label={t("agentspage.view_list")}
                  className="at-view-switch-item"
                >
                  <Icon name="list" size={13} />
                  <span className="at-view-switch-label">{t("agentspage.view_list")}</span>
                </a>
                <a
                  href={href({ name: "agent-tree" })}
                  onClick={(e) => e.preventDefault()}
                  aria-current="page"
                  aria-label={t("agentspage.view_tree")}
                  className="at-view-switch-item at-view-switch-item--active"
                >
                  <Icon name="branch" size={13} />
                  <span className="at-view-switch-label">{t("agentspage.view_tree")}</span>
                </a>
              </div>
              <AgentsAdd header onNewAgent={onNewAgent} />
            </>
          }
        />
      </header>

      <div className="at-toolbar">
        <div className="at-filter-pills" role="group" aria-label={t("agent-tree.title")}>
          {filterOptions.map((opt) => (
            <button
              key={opt.id}
              type="button"
              data-testid={`tree-filter-${opt.id}`}
              data-hidden-done={opt.id === "done" && hasHiddenDone ? hiddenDoneCount : undefined}
              aria-pressed={statusFilter === opt.id}
              title={opt.title}
              className={cx("at-pill", opt.tone, statusFilter === opt.id && "at-pill--active")}
              onClick={() => handleFilterClick(opt.id)}
            >
              <span>{opt.label}</span>
              <span className="at-pill-count">{opt.count}</span>
              {opt.hint && (
                <span className="at-pill-hint" data-testid="tree-filter-done-hidden-tag">
                  {opt.hint}
                </span>
              )}
            </button>
          ))}
        </div>

        <label className="at-search-wrap">
          <Icon name="search" size={13} />
          <input
            type="search"
            value={query}
            onChange={(e) => setQuery(e.target.value)}
            placeholder={t("agent-tree.search_placeholder")}
            aria-label={t("agent-tree.search_placeholder")}
            data-testid="tree-search-input"
            className="at-search-input"
          />
          {query && (
            <button
              type="button"
              className="at-search-clear"
              aria-label={t("agent-tree.clear_search")}
              onClick={() => setQuery("")}
            >
              <Icon name="x" size={12} />
            </button>
          )}
        </label>

        <div className="at-toolbar-actions">
          <label className="at-done-toggle">
            <input
              type="checkbox"
              checked={includeDone}
              onChange={(e) => handleIncludeDoneChange(e.target.checked)}
              data-testid="tree-include-done"
            />
            <span>{t("agent-tree.include_done")}</span>
          </label>

          <button
            type="button"
            className="at-action-btn"
            data-testid="tree-expand-all"
            title={t("agent-tree.expand_all")}
            aria-label={t("agent-tree.expand_all")}
            onClick={handleExpandAll}
            disabled={!rootNode}
          >
            <Icon name="unfoldToggle" size={13} />
            <span className="at-action-label">{t("agent-tree.expand_all")}</span>
          </button>

          <button
            type="button"
            className="at-action-btn"
            data-testid="tree-collapse-all"
            title={t("agent-tree.collapse_all")}
            aria-label={t("agent-tree.collapse_all")}
            onClick={handleCollapseAll}
            disabled={!rootNode}
          >
            <Icon name="foldToggle" size={13} />
            <span className="at-action-label">{t("agent-tree.collapse_all")}</span>
          </button>

          <button
            type="button"
            className="at-action-btn"
            data-testid="tree-refresh"
            title={t("agent-tree.refresh")}
            aria-label={t("agent-tree.refresh")}
            onClick={() => void loadTree({ silent: true })}
            disabled={refreshing}
          >
            <Icon name="retry" size={13} className={cx(refreshing && "at-spin")} />
            <span className="at-action-label">{t("agent-tree.refresh")}</span>
          </button>

          {data?.generated_at && (
            <span className="at-updated-hint">
              {t("agent-tree.live_updated", { time: ago(data.generated_at) })}
            </span>
          )}
        </div>
      </div>

      {error && (
        <div className="at-error-banner" role="alert" data-testid="tree-error-banner">
          <span className="at-error-text">
            <Icon name="alertCircle" size={15} />
            <span>{error}</span>
          </span>
          <Button tone="secondary" size="sm" onClick={() => void loadTree({ silent: Boolean(data) })}>
            {t("agent-tree.retry")}
          </Button>
        </div>
      )}

      <div className="at-body">
        <div className="at-tree-pane">
          {loading && !data ? (
            <div className="at-skeleton-list" role="status" aria-label={t("agent-tree.loading")}>
              <div className="at-skeleton-row" />
              <div className="at-skeleton-row" />
              <div className="at-skeleton-row" />
              <div className="at-skeleton-row" />
            </div>
          ) : rootNode ? (
            <div role="tree" aria-label={t("agent-tree.tree_aria")} className="at-tree-list">
              <div
                data-testid="tree-root-row"
                className={cx(
                  "at-root-row",
                  selectedNode?.id === rootNode.id && "at-root-row--selected",
                )}
                onClick={() => setSelectedId(rootNode.id)}
              >
                {rootNode.children.length > 0 ? (
                  <button
                    type="button"
                    className="at-chevron-btn"
                    data-testid="tree-toggle-root"
                    aria-label={
                      rootExpanded ? t("agent-tree.collapse_node") : t("agent-tree.expand_node")
                    }
                    onClick={(e) => {
                      e.stopPropagation();
                      toggleExpand(rootNode.id);
                    }}
                  >
                    <Icon
                      name="chevronRight"
                      size={13}
                      className={cx("at-chevron-icon", rootExpanded && "at-chevron-icon--open")}
                    />
                  </button>
                ) : (
                  <span className="at-chevron-spacer" aria-hidden="true" />
                )}

                <span className="at-root-title">
                  <span className="at-root-icon" aria-hidden="true">
                    <Icon name="hub" size={13} />
                  </span>
                  <span>{t("agent-tree.root_label")}</span>
                </span>

                <div className="at-summary-chips">
                  <span className="at-summary-chip at-summary-chip--working" data-testid="summary-working">
                    <span className="at-dot at-dot--working" aria-hidden="true" />
                    {t("agent-tree.summary_working", { count: workingCount })}
                  </span>
                  {attentionCount > 0 && (
                    <span className="at-summary-chip at-summary-chip--attention" data-testid="summary-attention">
                      <span className="at-dot at-dot--needs_user" aria-hidden="true" />
                      {t("agent-tree.summary_needs_user", { count: attentionCount })}
                    </span>
                  )}
                  <span className="at-summary-chip" data-testid="summary-total">
                    {t("agent-tree.summary_total", { count: totalCount })}
                  </span>
                </div>
              </div>

              {totalInSource === 0 ? (
                <div className="at-state-box" data-testid="tree-empty-state">
                  <span className="at-state-icon" aria-hidden="true">
                    <Icon name="branch" size={20} />
                  </span>
                  <h2 className="at-state-title">{t("agent-tree.empty_title")}</h2>
                  <p className="at-state-hint">{t("agent-tree.empty_hint")}</p>
                </div>
              ) : totalInFiltered === 0 ? (
                <div className="at-state-box" data-testid="tree-empty-filter">
                  <span className="at-state-icon" aria-hidden="true">
                    <Icon name="search" size={20} />
                  </span>
                  <h2 className="at-state-title">{t("agent-tree.empty_filter_title")}</h2>
                  <p className="at-state-hint">{t("agent-tree.empty_filter_hint")}</p>
                  <Button tone="secondary" size="sm" onClick={handleClearFilters}>
                    {t("agent-tree.clear_filters")}
                  </Button>
                </div>
              ) : (
                rootExpanded && renderBranch(rootNode.children)
              )}
            </div>
          ) : null}
        </div>

        {selectedNode && (
          <div
            className="at-detail-backdrop"
            aria-hidden="true"
            onClick={() => setSelectedId(null)}
          />
        )}

        <aside
          aria-label={t("agent-tree.detail_aria")}
          data-testid="tree-detail-panel"
          data-detail-mode={detailMode}
          className={cx(
            "at-detail-pane",
            selectedNode && "at-detail-pane--open",
            selectedNode && detailMode === "session" && "at-detail-pane--session",
          )}
        >
          {selectedNode ? (
            <>
              <div className="at-detail-chrome">
                <div className="at-detail-head">
                  <nav className="at-breadcrumbs" aria-label={t("agent-tree.detail_breadcrumb")} data-testid="tree-detail-breadcrumbs">
                    {selectedPath.map((crumb, idx) => {
                      const isLast = idx === selectedPath.length - 1;
                      return (
                        <span key={crumb.id} style={{ display: "inline-flex", alignItems: "center", gap: 4 }}>
                          {idx > 0 && <span aria-hidden="true">/</span>}
                          <button
                            type="button"
                            className={cx("at-crumb-btn", isLast && "at-crumb-current")}
                            onClick={() => setSelectedId(crumb.id)}
                          >
                            {displayNodeTitle(crumb)}
                          </button>
                        </span>
                      );
                    })}
                  </nav>
                  <div className="at-detail-head-actions">
                    {selectedRoute && detailMode === "session" && (
                      <button
                        type="button"
                        className="at-detail-icon-btn"
                        data-testid="tree-open-full-session-btn"
                        title={t("agent-tree.open_full_session")}
                        aria-label={t("agent-tree.open_full_session")}
                        onClick={() => navigate(selectedRoute)}
                      >
                        <Icon name="arrowUpRight" size={14} />
                      </button>
                    )}
                    <button
                      type="button"
                      className="at-detail-close"
                      aria-label={t("agent-tree.close_detail")}
                      onClick={() => setSelectedId(null)}
                    >
                      <Icon name="x" size={15} />
                    </button>
                  </div>
                </div>

                <div className="at-detail-mode-bar">
                  <div
                    role="tablist"
                    aria-label={t("agent-tree.detail_mode_aria")}
                    data-testid="tree-detail-mode-switch"
                    className="at-detail-tabs"
                  >
                    <button
                      type="button"
                      role="tab"
                      aria-selected={detailMode === "overview"}
                      data-testid="tree-detail-tab-overview"
                      className={cx("at-detail-tab", detailMode === "overview" && "at-detail-tab--active")}
                      onClick={() => handleDetailModeChange("overview")}
                    >
                      <Icon name="activity" size={12} />
                      <span>{t("agent-tree.detail_tab_overview")}</span>
                    </button>
                    <button
                      type="button"
                      role="tab"
                      aria-selected={detailMode === "session"}
                      data-testid="tree-detail-tab-session"
                      className={cx("at-detail-tab", detailMode === "session" && "at-detail-tab--active")}
                      onClick={() => handleDetailModeChange("session")}
                    >
                      <Icon name="chat" size={12} />
                      <span>{t("agent-tree.detail_tab_session")}</span>
                    </button>
                  </div>

                  {detailMode === "session" && (
                    <div className="at-detail-session-meta" data-testid="tree-detail-session-header">
                      <span
                        className={cx("at-dot", `at-dot--${selectedNode.status}`)}
                        title={t(`agent-tree.status_${selectedNode.status}`)}
                      />
                      <span className="at-detail-session-title" title={displayNodeTitle(selectedNode)}>
                        {displayNodeTitle(selectedNode)}
                      </span>
                    </div>
                  )}
                </div>
              </div>

              {detailMode === "overview" ? (
                <div className="at-detail-scroll" data-testid="tree-detail-overview">
                  <div className="at-detail-badges">
                    <span className={cx("at-status-pill", `at-status-pill--${selectedNode.status}`)}>
                      <span className={cx("at-dot", `at-dot--${selectedNode.status}`)} aria-hidden="true" />
                      {t(`agent-tree.status_${selectedNode.status}`)}
                    </span>
                    <span className="at-count-badge">{t(`agent-tree.kind_${selectedNode.kind}`)}</span>
                    {selectedNode.depth >= 1 && (
                      <span className="at-depth">{`D${selectedNode.depth}`}</span>
                    )}
                  </div>

                  <h2 className="at-detail-title" data-testid="tree-detail-title">
                    {displayNodeTitle(selectedNode)}
                  </h2>

                  {selectedRoute && (
                    <button
                      type="button"
                      className="at-open-cta"
                      data-testid="tree-open-session-btn"
                      onClick={() => navigate(selectedRoute)}
                    >
                      <Icon name="arrowUpRight" size={15} />
                      <span>{t("agent-tree.open_session")}</span>
                    </button>
                  )}

                  <dl className="at-meta-grid">
                    {(selectedNode.mask_name || selectedNode.mask_id) && (
                      <>
                        <dt className="at-meta-label">{t("agent-tree.detail_mask")}</dt>
                        <dd className="at-meta-value">
                          <span className={cx("at-mask", maskColorClass(selectedNode.mask_color))}>
                            <Icon name={maskIconName(selectedNode.mask_icon)} size={11} />
                            <span>{selectedNode.mask_name || selectedNode.mask_id}</span>
                          </span>
                        </dd>
                      </>
                    )}

                    <dt className="at-meta-label">{t("agent-tree.detail_depth")}</dt>
                    <dd className="at-meta-value at-meta-mono">{`D${selectedNode.depth}`}</dd>

                    {formatRuntimeTag(selectedNode) && (
                      <>
                        <dt className="at-meta-label">{t("agent-tree.detail_runtime")}</dt>
                        <dd className="at-meta-value at-meta-mono">{formatRuntimeTag(selectedNode)}</dd>
                      </>
                    )}

                    {selectedNode.cwd && (
                      <>
                        <dt className="at-meta-label">{t("agent-tree.detail_cwd")}</dt>
                        <dd className="at-meta-value at-meta-mono">{selectedNode.cwd}</dd>
                      </>
                    )}

                    {(selectedNode.todo_title || selectedNode.todo_id) && (
                      <>
                        <dt className="at-meta-label">{t("agent-tree.detail_todo")}</dt>
                        <dd className="at-meta-value">{selectedNode.todo_title || selectedNode.todo_id}</dd>
                      </>
                    )}

                    {selectedNode.updated_at && (
                      <>
                        <dt className="at-meta-label">{t("agent-tree.detail_updated")}</dt>
                        <dd className="at-meta-value">{ago(selectedNode.updated_at)}</dd>
                      </>
                    )}

                    <dt className="at-meta-label">{t("agent-tree.detail_children")}</dt>
                    <dd className="at-meta-value">
                      {t("agent-tree.detail_active_count", {
                        active: selectedNode.active_child_count,
                        total: selectedNode.child_count,
                      })}
                    </dd>

                    <dt className="at-meta-label">{t("agent-tree.detail_descendants")}</dt>
                    <dd className="at-meta-value">
                      {t("agent-tree.detail_active_count", {
                        active: selectedNode.active_descendant_count,
                        total: selectedNode.descendant_count,
                      })}
                    </dd>
                  </dl>

                  {selectedNode.current_activity && (
                    <section className="at-section">
                      <div className="at-section-title">{t("agent-tree.activity_label")}</div>
                      <div className="at-box" data-testid="tree-detail-activity">
                        {selectedNode.current_activity}
                      </div>
                    </section>
                  )}

                  <section className="at-section">
                    <div className="at-section-title">{t("agent-tree.output_label")}</div>
                    <div
                      className={cx("at-box", !selectedNode.output_preview && "at-box--muted")}
                      data-testid="tree-detail-output"
                    >
                      {selectedNode.output_preview || t("agent-tree.no_output")}
                    </div>
                  </section>
                </div>
              ) : selectedSessionTarget ? (
                <div className="at-detail-session-body">
                  <Suspense
                    fallback={
                      <div className="at-session-loading" role="status" aria-label={t("agent-tree.session_loading")}>
                        <Loading />
                      </div>
                    }
                  >
                    <AgentTreeSessionPane
                      mid={selectedSessionTarget.mid}
                      sid={selectedSessionTarget.sid}
                      assistant={selectedSessionTarget.assistant}
                      manager={manager}
                    />
                  </Suspense>
                </div>
              ) : (
                <div className="at-detail-scroll">
                  <div className="at-state-box" data-testid="tree-detail-session-unavailable">
                    <span className="at-state-icon" aria-hidden="true">
                      <Icon name="chat" size={20} />
                    </span>
                    <h2 className="at-state-title">{t("agent-tree.session_unavailable_title")}</h2>
                    <p className="at-state-hint">{t("agent-tree.session_unavailable_hint")}</p>
                    <Button tone="secondary" size="sm" onClick={() => handleDetailModeChange("overview")}>
                      {t("agent-tree.switch_to_overview")}
                    </Button>
                  </div>
                </div>
              )}
            </>
          ) : (
            <div className="at-state-box">
              <span className="at-state-icon" aria-hidden="true">
                <Icon name="branch" size={20} />
              </span>
              <h2 className="at-state-title">{t("agent-tree.detail_empty_title")}</h2>
              <p className="at-state-hint">{t("agent-tree.detail_empty_hint")}</p>
            </div>
          )}
        </aside>
      </div>
    </div>
  );
}
