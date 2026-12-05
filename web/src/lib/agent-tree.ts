// Data types, REST client, and pure tree helpers for the Agent directory-tree observability view (/agents/tree).
// Keep off the first screen: only import from lazy AgentTree chunks so FIRST_SCREEN_BUDGET is unaffected.
import { api } from "./api";
import { itemHeaders } from "./manager-choice";
import type { Route } from "./router";
import { supportsIcon, type IconName } from "../ui/icons";

export type AgentTreeNodeKind = "root" | "conversation" | "agent";

export type AgentTreeNodeStatus =
  | "working"
  | "waiting"
  | "needs_user"
  | "idle"
  | "done"
  | "error"
  | "offline";

export type TreeStatusFilter = "all" | "working" | "needs_user" | "idle" | "done";

export type AgentTreeDetailMode = "overview" | "session";

export const AGENT_TREE_DETAIL_MODE_KEY = "persona.agent-tree.detail-mode";

export interface TreeSessionTarget {
  mid: string;
  sid: string;
  assistant: boolean;
}

export interface AgentTreeSummary {
  total: number;
  working: number;
  waiting: number;
  needs_user: number;
  idle: number;
  done: number;
  hidden_done?: number;
  error?: number;
  offline?: number;
}

export interface AgentTreeNode {
  id: string;
  kind: AgentTreeNodeKind;
  machine_id?: string;
  session_id?: string;
  parent_id?: string;
  depth: number;
  title: string;
  cwd?: string;
  mask_id?: string;
  mask_name?: string;
  mask_icon?: string;
  mask_color?: string;
  launcher?: string;
  model?: string;
  effort?: string;
  status: AgentTreeNodeStatus;
  current_activity?: string;
  output_preview?: string;
  todo_id?: string;
  todo_title?: string;
  updated_at?: string;
  child_count: number;
  active_child_count: number;
  descendant_count: number;
  active_descendant_count: number;
  children: AgentTreeNode[];
}

export interface AgentTreeResponse {
  root: AgentTreeNode;
  summary: AgentTreeSummary;
  generated_at: string;
}

export interface AgentTreeFilter {
  status: TreeStatusFilter;
  query: string;
}

export interface FilteredAgentTree {
  root: AgentTreeNode;
  matchedIds: Set<string>;
  autoExpandIds: Set<string>;
}

export const MASK_COLOR_NAMES = [
  "blue",
  "indigo",
  "purple",
  "violet",
  "green",
  "emerald",
  "teal",
  "orange",
  "red",
  "slate",
] as const;

export type AgentTreeMaskColor = (typeof MASK_COLOR_NAMES)[number];

const MASK_COLOR_SET = new Set<string>(MASK_COLOR_NAMES);

function normalizeNode(raw: AgentTreeNode): AgentTreeNode {
  const children = Array.isArray(raw.children) ? raw.children.map(normalizeNode) : [];
  return { ...raw, children };
}

/** Fetch the hierarchical agent observability tree from GET /api/v1/agents/tree. */
export async function fetchAgentTree(opts?: {
  includeDone?: boolean;
  signal?: AbortSignal;
  manager?: string;
}): Promise<AgentTreeResponse> {
  const path = opts?.includeDone ? "/agents/tree?include_done=1" : "/agents/tree";
  const headers = opts?.manager ? itemHeaders(opts.manager) : undefined;
  const res = await api<AgentTreeResponse>(path, {
    ...(headers ? { headers } : {}),
    ...(opts?.signal ? { signal: opts.signal } : {}),
  });
  return {
    root: normalizeNode(res.root),
    summary: res.summary ?? { total: 0, working: 0, waiting: 0, needs_user: 0, idle: 0, done: 0 },
    generated_at: res.generated_at ?? "",
  };
}

/** Whether a node status matches the active status filter pill. */
export function matchesTreeStatus(status: AgentTreeNodeStatus, filter: TreeStatusFilter): boolean {
  switch (filter) {
    case "all":
      return true;
    case "working":
      return status === "working" || status === "waiting";
    case "needs_user":
      return status === "needs_user" || status === "error";
    case "idle":
      return status === "idle" || status === "offline";
    case "done":
      return status === "done";
  }
}

/** Case-insensitive substring search across a node's observable fields. */
export function matchesTreeQuery(node: AgentTreeNode, normalizedQuery: string): boolean {
  if (!normalizedQuery) return true;
  const fields = [
    node.title,
    node.mask_name,
    node.mask_id,
    node.current_activity,
    node.output_preview,
    node.cwd,
    node.todo_title,
    node.model,
    node.launcher,
    node.machine_id,
    node.session_id,
  ];
  return fields.some((value) => typeof value === "string" && value.toLowerCase().includes(normalizedQuery));
}

/**
 * Filter the agent tree by status and search query while preserving all ancestor nodes up to root
 * whenever a descendant matches, and marking those ancestors for automatic expansion.
 */
export function filterAgentTree(root: AgentTreeNode, filter: AgentTreeFilter): FilteredAgentTree {
  const normalizedQuery = filter.query.trim().toLowerCase();
  const isFiltering = filter.status !== "all" || normalizedQuery.length > 0;
  const matchedIds = new Set<string>();
  const autoExpandIds = new Set<string>();

  function visit(node: AgentTreeNode): AgentTreeNode | null {
    const keptChildren: AgentTreeNode[] = [];
    for (const child of node.children) {
      const kept = visit(child);
      if (kept) keptChildren.push(kept);
    }

    if (node.kind === "root") {
      if (isFiltering && keptChildren.length > 0) autoExpandIds.add(node.id);
      return { ...node, children: keptChildren };
    }

    const selfMatches =
      matchesTreeStatus(node.status, filter.status) && matchesTreeQuery(node, normalizedQuery);
    if (selfMatches) matchedIds.add(node.id);

    if (keptChildren.length > 0) {
      if (isFiltering) autoExpandIds.add(node.id);
      return { ...node, children: keptChildren };
    }

    if (selfMatches) {
      return { ...node, children: [] };
    }

    return null;
  }

  const filteredRoot = visit(root) ?? { ...root, children: [] };
  return { root: filteredRoot, matchedIds, autoExpandIds };
}

/** Return the inclusive breadcrumb path from root to targetId, or [] if not found. */
export function findNodePath(root: AgentTreeNode, targetId: string): AgentTreeNode[] {
  if (root.id === targetId) return [root];
  for (const child of root.children) {
    const sub = findNodePath(child, targetId);
    if (sub.length > 0) return [root, ...sub];
  }
  return [];
}

/** Locate a node in the tree by id. */
export function findNodeById(root: AgentTreeNode, targetId: string): AgentTreeNode | null {
  if (root.id === targetId) return root;
  for (const child of root.children) {
    const found = findNodeById(child, targetId);
    if (found) return found;
  }
  return null;
}

/** Collect all node IDs that currently have children (for Expand All / Collapse All). */
export function collectExpandableIds(root: AgentTreeNode): string[] {
  const ids: string[] = [];
  function walk(node: AgentTreeNode) {
    if (node.children.length > 0) {
      ids.push(node.id);
      for (const child of node.children) walk(child);
    }
  }
  walk(root);
  return ids;
}

/** Collect expandable node IDs up to a default initial depth so top levels start open. */
export function collectInitialExpandedIds(root: AgentTreeNode, maxDepth = 2): string[] {
  const ids: string[] = [];
  function walk(node: AgentTreeNode) {
    if (node.children.length > 0 && node.depth <= maxDepth) {
      ids.push(node.id);
      for (const child of node.children) walk(child);
    }
  }
  walk(root);
  return ids;
}

/** Resolve the in-app destination route for a tree node, or null if not directly openable. */
export function nodeRoute(node: AgentTreeNode): Route | null {
  if (node.kind === "conversation" && node.session_id) {
    return {
      name: "persona",
      sid: node.session_id,
      ...(node.machine_id ? { mid: node.machine_id } : {}),
    };
  }
  if (node.kind === "agent" && node.machine_id && node.session_id) {
    return { name: "session", mid: node.machine_id, sid: node.session_id };
  }
  return null;
}

/** 读取持久化的右侧详情面板视图模式（"overview" | "session"），默认 "overview"。 */
export function readAgentTreeDetailMode(storage?: Pick<Storage, "getItem"> | null): AgentTreeDetailMode {
  try {
    const store = storage ?? (typeof window !== "undefined" ? window.localStorage : null);
    const raw = store?.getItem(AGENT_TREE_DETAIL_MODE_KEY);
    return raw === "session" ? "session" : "overview";
  } catch {
    return "overview";
  }
}

/** 持久化右侧详情面板视图模式（"overview" | "session"），在切换节点与刷新后保持记忆。 */
export function writeAgentTreeDetailMode(
  mode: AgentTreeDetailMode,
  storage?: Pick<Storage, "setItem"> | null,
): void {
  try {
    const store = storage ?? (typeof window !== "undefined" ? window.localStorage : null);
    store?.setItem(AGENT_TREE_DETAIL_MODE_KEY, mode);
  } catch {
    // 隐私模式或存储配额受限时降级为仅内存记忆。
  }
}

/** 解析树节点对应的嵌入式 ChatView 目标；无实时会话时返回 null。 */
export function resolveTreeSessionTarget(
  node: AgentTreeNode | null,
  assistantMachineId?: string,
): TreeSessionTarget | null {
  if (!node || !node.session_id) return null;
  if (node.kind === "agent") {
    if (!node.machine_id) return null;
    return { mid: node.machine_id, sid: node.session_id, assistant: false };
  }
  if (node.kind === "conversation") {
    const mid = node.machine_id || assistantMachineId || "";
    if (!mid) return null;
    return { mid, sid: node.session_id, assistant: true };
  }
  return null;
}

/** Resolve a mask's icon name to a valid Persona IconName. */
export function maskIconName(icon: string | undefined): IconName {
  return icon && supportsIcon(icon) ? (icon as IconName) : "spark";
}

/** Resolve a mask color preset to its theme-aware agent-tree.css modifier class. */
export function maskColorClass(color: string | undefined): string {
  const normalized = color?.trim().toLowerCase() ?? "";
  const token: AgentTreeMaskColor = MASK_COLOR_SET.has(normalized)
    ? (normalized as AgentTreeMaskColor)
    : "blue";
  return `at-mask--${token}`;
}

/** Format a compact launcher / model / effort tag string when metadata is present. */
export function formatRuntimeTag(node: Pick<AgentTreeNode, "launcher" | "model" | "effort">): string {
  const main = [node.launcher, node.model].filter(Boolean).join(" · ");
  if (!main) return node.effort ?? "";
  return node.effort ? `${main} (${node.effort})` : main;
}

/** Total non-root nodes present in a tree. */
export function countTreeNodes(root: AgentTreeNode): number {
  let count = 0;
  function walk(node: AgentTreeNode) {
    for (const child of node.children) {
      count += 1;
      walk(child);
    }
  }
  walk(root);
  return count;
}
