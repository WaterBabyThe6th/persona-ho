// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { t } from "../i18n";
import enAgentTree from "../i18n/locales/en/agent-tree.json";
import jaAgentTree from "../i18n/locales/ja/agent-tree.json";
import zhAgentTree from "../i18n/locales/zh-Hans/agent-tree.json";
import enAgentsPage from "../i18n/locales/en/agentspage.json";
import jaAgentsPage from "../i18n/locales/ja/agentspage.json";
import zhAgentsPage from "../i18n/locales/zh-Hans/agentspage.json";
import startupNamespaces from "../i18n/startup-namespaces.json";
import {
  AGENT_TREE_DETAIL_MODE_KEY,
  collectExpandableIds,
  filterAgentTree,
  findNodePath,
  maskColorClass,
  nodeRoute,
  readAgentTreeDetailMode,
  resolveTreeSessionTarget,
  writeAgentTreeDetailMode,
  type AgentTreeNode,
  type AgentTreeResponse,
} from "../lib/agent-tree";
import { href, parse } from "../lib/router";

const mockApi = vi.fn();

vi.mock("../lib/api", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/api")>();
  return {
    ...actual,
    api: (...args: unknown[]) => mockApi(...args),
  };
});
vi.mock("./ShellSwitch", () => ({
  ShellHeaderSlots: ({ end }: { end?: React.ReactNode }) => <div data-testid="header-end">{end}</div>,
}));
vi.mock("./agents/AgentsAdd", () => ({
  AgentsAdd: () => <button type="button" data-testid="mock-new-agent">+</button>,
}));
vi.mock("../lib/manager-choice", async (importOriginal) => {
  const actual = await importOriginal<typeof import("../lib/manager-choice")>();
  return {
    ...actual,
    useChosenManager: () => null,
  };
});

const mockSessionPaneProps = vi.fn();
vi.mock("./AgentTreeSessionPane", () => ({
  AgentTreeSessionPane: (props: { mid: string; sid: string; assistant: boolean; manager?: string }) => {
    mockSessionPaneProps(props);
    return (
      <div
        data-testid="tree-detail-session"
        data-session-key={`${props.mid}/${props.sid}`}
        data-session-assistant={String(props.assistant)}
      >
        <textarea data-testid="mock-session-composer" aria-label="Mock composer" />
      </div>
    );
  },
}));

import { AgentTree } from "./AgentTree";
import { phoneTabOf } from "./PhoneTabBar";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

function sampleTree(includeDone = true): AgentTreeResponse {
  const leafIdleChild: AgentTreeNode = {
    id: "agent:m1/s-idle-sub",
    kind: "agent",
    machine_id: "m1",
    session_id: "s-idle-sub",
    parent_id: "agent:m1/s-backend",
    depth: 4,
    title: "Idle Helper",
    cwd: "/srv/persona/server",
    status: "idle",
    current_activity: "Standing by",
    updated_at: new Date().toISOString(),
    child_count: 0,
    active_child_count: 0,
    descendant_count: 0,
    active_descendant_count: 0,
    children: [],
  };

  const leafBackend: AgentTreeNode = {
    id: "agent:m1/s-backend",
    kind: "agent",
    machine_id: "m1",
    session_id: "s-backend",
    parent_id: "agent:m1/s-req3",
    depth: 3,
    title: "Backend Tree API",
    cwd: "/srv/persona/server",
    mask_id: "backend-go",
    mask_name: "Go Backend",
    mask_icon: "code",
    mask_color: "green",
    launcher: "agy",
    model: "gemini-4-neon-high",
    effort: "high",
    status: "working",
    current_activity: "Running go test ./internal/assistant",
    output_preview: "PASS ok github.com/persona/server/internal/assistant 0.42s",
    todo_id: "todo_backend",
    todo_title: "Implement GET /api/v1/agents/tree",
    updated_at: new Date().toISOString(),
    child_count: 1,
    active_child_count: 0,
    descendant_count: 1,
    active_descendant_count: 0,
    children: [leafIdleChild],
  };

  const leafQa: AgentTreeNode = {
    id: "agent:m1/s-qa",
    kind: "agent",
    machine_id: "m1",
    session_id: "s-qa",
    parent_id: "agent:m1/s-req3",
    depth: 3,
    title: "QA Verification",
    cwd: "/srv/persona/web",
    mask_id: "qa-auditor",
    mask_name: "QA Auditor",
    mask_icon: "shield",
    mask_color: "orange",
    launcher: "agy",
    model: "gemini-4-neon-high",
    status: "needs_user",
    current_activity: "Waiting for approval on screenshot diff",
    output_preview: "Needs confirmation on dark-mode contrast",
    updated_at: new Date().toISOString(),
    child_count: 0,
    active_child_count: 0,
    descendant_count: 0,
    active_descendant_count: 0,
    children: [],
  };

  const leafDone: AgentTreeNode = {
    id: "agent:m1/s-done",
    kind: "agent",
    machine_id: "m1",
    session_id: "s-done",
    parent_id: "agent:m1/s-req3",
    depth: 3,
    title: "Schema Migration",
    cwd: "/srv/persona/server/migrations",
    mask_id: "db-admin",
    mask_name: "DB Admin",
    mask_icon: "layers",
    mask_color: "purple",
    status: "done",
    current_activity: "Completed migration 042",
    output_preview: "Migration applied cleanly",
    updated_at: new Date().toISOString(),
    child_count: 0,
    active_child_count: 0,
    descendant_count: 0,
    active_descendant_count: 0,
    children: [],
  };

  const req3Children = includeDone ? [leafBackend, leafQa, leafDone] : [leafBackend, leafQa];

  const req3Leader: AgentTreeNode = {
    id: "agent:m1/s-req3",
    kind: "agent",
    machine_id: "m1",
    session_id: "s-req3",
    parent_id: "conv:c-persona",
    depth: 2,
    title: "Req3 Leader",
    cwd: "/srv/persona",
    mask_id: "task-leader",
    mask_name: "Task Leader",
    mask_icon: "spark",
    mask_color: "blue",
    launcher: "agy",
    model: "gemini-4-neon-high",
    status: "idle",
    current_activity: "Supervising 2 child agents",
    output_preview: "Backend and QA dispatched in parallel",
    updated_at: new Date().toISOString(),
    child_count: req3Children.length,
    active_child_count: 2,
    descendant_count: req3Children.length + 1,
    active_descendant_count: 2,
    children: req3Children,
  };

  const convNode: AgentTreeNode = {
    id: "conv:c-persona",
    kind: "conversation",
    machine_id: "hub-1",
    session_id: "c-persona",
    parent_id: "root",
    depth: 1,
    title: "Persona Self-Iteration",
    mask_id: "self-dev-lead",
    mask_name: "Self-Dev Lead",
    mask_icon: "spark",
    mask_color: "blue",
    status: "idle",
    current_activity: "Coordinating Round 3",
    output_preview: "Round 3 tree view started",
    updated_at: new Date().toISOString(),
    child_count: 1,
    active_child_count: 1,
    descendant_count: 2 + req3Children.length,
    active_descendant_count: 2,
    children: [req3Leader],
  };

  return {
    root: {
      id: "root",
      kind: "root",
      depth: 0,
      title: "Me (Root)",
      status: "working",
      child_count: 1,
      active_child_count: 1,
      descendant_count: 3 + req3Children.length,
      active_descendant_count: 2,
      children: [convNode],
    },
    summary: {
      total: 3 + req3Children.length,
      working: 1,
      waiting: 0,
      needs_user: 1,
      idle: 3,
      done: includeDone ? 1 : 0,
      ...(includeDone ? {} : { hidden_done: 1 }),
    },
    generated_at: new Date().toISOString(),
  };
}

function emptyTree(): AgentTreeResponse {
  return {
    root: {
      id: "root",
      kind: "root",
      depth: 0,
      title: "Me (Root)",
      status: "idle",
      child_count: 0,
      active_child_count: 0,
      descendant_count: 0,
      active_descendant_count: 0,
      children: [],
    },
    summary: { total: 0, working: 0, waiting: 0, needs_user: 0, idle: 0, done: 0 },
    generated_at: new Date().toISOString(),
  };
}

async function flush() {
  await act(async () => {
    await Promise.resolve();
    await Promise.resolve();
  });
}

describe("agent-tree pure helpers and routing", () => {
  it("parses and formats /agents/tree route and maps phone tab to agents", () => {
    expect(parse("/agents/tree")).toEqual({ name: "agent-tree" });
    expect(href({ name: "agent-tree" })).toBe("/agents/tree");
    expect(parse("/agents/archived")).toEqual({ name: "agent-archives" });
    expect(parse("/agents")).toEqual({ name: "agent-list" });
    expect(phoneTabOf({ name: "agent-tree" })).toBe("agents");
  });

  it("preserves ancestor paths and marks ancestors for auto-expansion when filtering by status or query", () => {
    const tree = sampleTree(true).root;
    const workingOnly = filterAgentTree(tree, { status: "working", query: "" });
    expect(workingOnly.matchedIds.has("agent:m1/s-backend")).toBe(true);
    expect(workingOnly.matchedIds.has("conv:c-persona")).toBe(false);
    // Ancestors are preserved up to root even though their own status is idle.
    expect(workingOnly.root.children.map((n) => n.id)).toEqual(["conv:c-persona"]);
    expect(workingOnly.root.children[0]!.children.map((n) => n.id)).toEqual(["agent:m1/s-req3"]);
    expect(workingOnly.root.children[0]!.children[0]!.children.map((n) => n.id)).toEqual(["agent:m1/s-backend"]);
    expect(workingOnly.autoExpandIds.has("root")).toBe(true);
    expect(workingOnly.autoExpandIds.has("conv:c-persona")).toBe(true);
    expect(workingOnly.autoExpandIds.has("agent:m1/s-req3")).toBe(true);

    const idleOnly = filterAgentTree(tree, { status: "idle", query: "" });
    expect(idleOnly.matchedIds.has("conv:c-persona")).toBe(true);
    expect(idleOnly.matchedIds.has("agent:m1/s-req3")).toBe(true);
    expect(idleOnly.matchedIds.has("agent:m1/s-idle-sub")).toBe(true);
    // Working parent is preserved as context ancestor for its idle child and marked for auto-expand.
    expect(idleOnly.matchedIds.has("agent:m1/s-backend")).toBe(false);
    expect(idleOnly.autoExpandIds.has("agent:m1/s-backend")).toBe(true);
    expect(idleOnly.root.children[0]!.children[0]!.children.map((n) => n.id)).toEqual(["agent:m1/s-backend"]);
    expect(idleOnly.root.children[0]!.children[0]!.children[0]!.children.map((n) => n.id)).toEqual(["agent:m1/s-idle-sub"]);

    const byCwd = filterAgentTree(tree, { status: "all", query: "migrations" });
    expect(byCwd.matchedIds.has("agent:m1/s-done")).toBe(true);
    expect(byCwd.root.children[0]!.children[0]!.children.map((n) => n.id)).toEqual(["agent:m1/s-done"]);
  });

  it("computes breadcrumb paths, expandable IDs, routes, and mask color classes", () => {
    const tree = sampleTree(false).root;
    const path = findNodePath(tree, "agent:m1/s-backend");
    expect(path.map((n) => n.id)).toEqual(["root", "conv:c-persona", "agent:m1/s-req3", "agent:m1/s-backend"]);
    expect(collectExpandableIds(tree)).toEqual(["root", "conv:c-persona", "agent:m1/s-req3", "agent:m1/s-backend"]);

    expect(nodeRoute(path[0]!)).toBeNull();
    expect(nodeRoute(path[1]!)).toEqual({ name: "persona", sid: "c-persona", mid: "hub-1" });
    expect(nodeRoute(path[3]!)).toEqual({ name: "session", mid: "m1", sid: "s-backend" });
    expect(maskColorClass("emerald")).toBe("at-mask--emerald");
    expect(maskColorClass("unknown")).toBe("at-mask--blue");
  });

  it("reads/writes persisted detail mode safely and resolves live session targets", () => {
    const bag = new Map<string, string>();
    const storage = {
      getItem: (k: string) => bag.get(k) ?? null,
      setItem: (k: string, v: string) => {
        bag.set(k, v);
      },
    };
    expect(readAgentTreeDetailMode(storage)).toBe("overview");
    writeAgentTreeDetailMode("session", storage);
    expect(bag.get(AGENT_TREE_DETAIL_MODE_KEY)).toBe("session");
    expect(readAgentTreeDetailMode(storage)).toBe("session");
    writeAgentTreeDetailMode("overview", storage);
    expect(readAgentTreeDetailMode(storage)).toBe("overview");

    // 异常值或存储抛出错误时安全降级回 "overview"。
    bag.set(AGENT_TREE_DETAIL_MODE_KEY, "invalid-mode");
    expect(readAgentTreeDetailMode(storage)).toBe("overview");
    expect(
      readAgentTreeDetailMode({
        getItem: () => {
          throw new Error("blocked");
        },
      }),
    ).toBe("overview");
    expect(() =>
      writeAgentTreeDetailMode("session", {
        setItem: () => {
          throw new Error("quota");
        },
      }),
    ).not.toThrow();

    const tree = sampleTree().root;
    const conv = tree.children[0]!;
    const backend = conv.children[0]!.children[0]!;
    expect(resolveTreeSessionTarget(tree)).toBeNull();
    expect(resolveTreeSessionTarget(backend)).toEqual({ mid: "m1", sid: "s-backend", assistant: false });
    expect(resolveTreeSessionTarget(conv)).toEqual({ mid: "hub-1", sid: "c-persona", assistant: true });
    expect(resolveTreeSessionTarget({ ...conv, machine_id: undefined }, "hub-fallback")).toEqual({
      mid: "hub-fallback",
      sid: "c-persona",
      assistant: true,
    });
    expect(resolveTreeSessionTarget({ ...backend, machine_id: undefined })).toBeNull();
  });
});

describe("AgentTree view", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    mockApi.mockReset();
    mockSessionPaneProps.mockReset();
    window.localStorage.removeItem(AGENT_TREE_DETAIL_MODE_KEY);
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
    history.replaceState(null, "", "/agents/tree");
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    window.localStorage.removeItem(AGENT_TREE_DETAIL_MODE_KEY);
    history.replaceState(null, "", "/");
  });

  it("defaults to includeDone=true (?include_done=1), renders root/summary/nested nodes, and supports expand/collapse", async () => {
    mockApi.mockImplementation((path: string) =>
      Promise.resolve(sampleTree(path.includes("include_done=1"))),
    );
    await act(async () => {
      root.render(<AgentTree onToggleSidebar={() => {}} onNewAgent={() => {}} />);
    });
    await flush();

    // Default initial fetch includes completed nodes so the full hierarchy is immediately visible.
    expect(mockApi).toHaveBeenCalledWith("/agents/tree?include_done=1", expect.any(Object));
    const includeDoneToggle = host.querySelector<HTMLInputElement>('[data-testid="tree-include-done"]')!;
    expect(includeDoneToggle.checked).toBe(true);

    const rootRow = host.querySelector('[data-testid="tree-root-row"]');
    expect(rootRow?.textContent).toContain(t("agent-tree.root_label"));
    expect(host.querySelector('[data-testid="summary-working"]')?.textContent).toContain("1");
    expect(host.querySelector('[data-testid="summary-attention"]')?.textContent).toContain("1");
    expect(host.querySelector('[data-testid="summary-total"]')?.textContent).toContain("6");

    // All 5 filter pills reconcile with summary.total (1 + 1 + 3 + 1 = 6).
    expect(host.querySelector('[data-testid="tree-filter-all"] .at-pill-count')?.textContent).toBe("6");
    expect(host.querySelector('[data-testid="tree-filter-working"] .at-pill-count')?.textContent).toBe("1");
    expect(host.querySelector('[data-testid="tree-filter-needs_user"] .at-pill-count')?.textContent).toBe("1");
    expect(host.querySelector('[data-testid="tree-filter-idle"] .at-pill-count')?.textContent).toBe("3");
    expect(host.querySelector('[data-testid="tree-filter-done"] .at-pill-count')?.textContent).toBe("1");
    expect(host.querySelector('[data-testid="tree-filter-done-hidden-tag"]')).toBeNull();

    // Depth 0, 1, 2 start expanded so depth 3 leaves (including done leaf) are visible immediately.
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-backend"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-qa"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-done"]')).not.toBeNull();

    // Collapse single branch (Req3 Leader).
    const toggleReq3 = host.querySelector<HTMLButtonElement>('[data-testid="tree-toggle-agent:m1/s-req3"]')!;
    await act(async () => toggleReq3.click());
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-backend"]')).toBeNull();

    // Expand All brings depth 3 and 4 back.
    const expandAll = host.querySelector<HTMLButtonElement>('[data-testid="tree-expand-all"]')!;
    await act(async () => expandAll.click());
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-backend"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-idle-sub"]')).not.toBeNull();

    // Collapse All hides everything under root.
    const collapseAll = host.querySelector<HTMLButtonElement>('[data-testid="tree-collapse-all"]')!;
    await act(async () => collapseAll.click());
    expect(host.querySelector('[data-testid="tree-node-conv:c-persona"]')).toBeNull();
  });

  it("renders mask badges, depth tags (D1/D2/D3), runtime tags, and inline activity & output previews", async () => {
    mockApi.mockResolvedValue(sampleTree(false));
    await act(async () => {
      root.render(<AgentTree onToggleSidebar={() => {}} onNewAgent={() => {}} />);
    });
    await flush();

    expect(host.querySelector('[data-testid="tree-depth-conv:c-persona"]')?.textContent).toBe("D1");
    expect(host.querySelector('[data-testid="tree-depth-agent:m1/s-req3"]')?.textContent).toBe("D2");
    expect(host.querySelector('[data-testid="tree-depth-agent:m1/s-backend"]')?.textContent).toBe("D3");

    const backendMask = host.querySelector('[data-testid="tree-mask-agent:m1/s-backend"]');
    expect(backendMask?.textContent).toContain("Go Backend");
    expect(backendMask?.className).toContain("at-mask--green");

    const backendRow = host.querySelector('[data-testid="tree-node-agent:m1/s-backend"]')!;
    expect(backendRow.textContent).toContain("agy · gemini-4-neon-high (high)");
    expect(backendRow.textContent).toContain("Running go test ./internal/assistant");
    expect(backendRow.textContent).toContain("PASS ok github.com/persona/server/internal/assistant 0.42s");
  });

  it("filters by idle/attention preserving ancestors, shows done+hidden_done when includeDone=false, and auto-enables includeDone on Done click", async () => {
    mockApi.mockImplementation((path: string) => {
      if (path.includes("include_done=1")) {
        return Promise.resolve(sampleTree(true));
      }
      // Simulate 1 visible done ancestor + 2 hidden done leaves when include_done=0.
      const pruned = sampleTree(false);
      pruned.summary = { ...pruned.summary, done: 1, hidden_done: 2 };
      return Promise.resolve(pruned);
    });
    await act(async () => {
      root.render(<AgentTree onToggleSidebar={() => {}} onNewAgent={() => {}} />);
    });
    await flush();

    // Filter to Idle: keeps idle nodes and preserves working ancestor (s-backend) for idle child (s-idle-sub).
    const idleBtn = host.querySelector<HTMLButtonElement>('[data-testid="tree-filter-idle"]')!;
    await act(async () => idleBtn.click());
    expect(host.querySelector('[data-testid="tree-node-conv:c-persona"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-req3"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-backend"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-idle-sub"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-qa"]')).toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-done"]')).toBeNull();

    // Filter to Attention (needs_user): keeps idle ancestors up to root and hides working backend leaf.
    const attentionBtn = host.querySelector<HTMLButtonElement>('[data-testid="tree-filter-needs_user"]')!;
    await act(async () => attentionBtn.click());
    expect(host.querySelector('[data-testid="tree-node-conv:c-persona"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-req3"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-qa"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-backend"]')).toBeNull();

    // Uncheck "Include completed": fetches /agents/tree (include_done=0), hides done leaf,
    // shows done + hidden_done (= 3) in the Done pill with muted styling + tooltip.
    const includeDoneToggle = host.querySelector<HTMLInputElement>('[data-testid="tree-include-done"]')!;
    await act(async () => includeDoneToggle.click());
    await flush();
    expect(includeDoneToggle.checked).toBe(false);
    expect(mockApi).toHaveBeenCalledWith("/agents/tree", expect.any(Object));

    const doneBtn = host.querySelector<HTMLButtonElement>('[data-testid="tree-filter-done"]')!;
    expect(doneBtn.querySelector(".at-pill-count")?.textContent).toBe("3");
    expect(doneBtn.className).toContain("at-pill--done-hidden");
    expect(doneBtn.getAttribute("data-hidden-done")).toBe("2");
    expect(doneBtn.title).toBe(t("agent-tree.filter_done_hidden_hint", { count: 2 }));
    expect(host.querySelector('[data-testid="tree-filter-done-hidden-tag"]')?.textContent).toBe(
      t("agent-tree.filter_done_hidden_tag"),
    );

    // Clicking Done automatically re-enables includeDone=true, switches to done filter,
    // fetches ?include_done=1, removes the muted hidden indicator, and renders the done leaf with ancestors.
    await act(async () => doneBtn.click());
    await flush();
    expect(includeDoneToggle.checked).toBe(true);
    expect(doneBtn.getAttribute("aria-pressed")).toBe("true");
    expect(doneBtn.className).not.toContain("at-pill--done-hidden");
    expect(host.querySelector('[data-testid="tree-filter-done-hidden-tag"]')).toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-done"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-node-conv:c-persona"]')).not.toBeNull();
  });

  it("auto-expands matching branches on live search across title, mask, activity, output, and cwd", async () => {
    mockApi.mockResolvedValue(sampleTree(false));
    await act(async () => {
      root.render(<AgentTree onToggleSidebar={() => {}} onNewAgent={() => {}} />);
    });
    await flush();

    // Collapse all branches first so search must auto-expand the matching path.
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="tree-collapse-all"]')!.click();
    });
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-qa"]')).toBeNull();

    const searchInput = host.querySelector<HTMLInputElement>('[data-testid="tree-search-input"]')!;
    const setValue = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    await act(async () => {
      setValue.call(searchInput, "QA Auditor");
      searchInput.dispatchEvent(new Event("input", { bubbles: true }));
    });

    // Ancestor chain auto-expanded and matching QA leaf is visible; non-matching backend leaf is filtered out.
    expect(host.querySelector('[data-testid="tree-node-conv:c-persona"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-req3"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-qa"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-backend"]')).toBeNull();
  });

  it("opens detail panel with breadcrumbs & output preview and navigates on Open Session for agent and conversation", async () => {
    mockApi.mockResolvedValue(sampleTree(false));
    await act(async () => {
      root.render(<AgentTree onToggleSidebar={() => {}} onNewAgent={() => {}} />);
    });
    await flush();

    // Click agent node -> detail panel shows full breadcrumb path and output preview.
    const backendRow = host.querySelector<HTMLDivElement>('[data-testid="tree-node-agent:m1/s-backend"]')!;
    await act(async () => backendRow.click());

    const crumbs = host.querySelector('[data-testid="tree-detail-breadcrumbs"]');
    expect(crumbs?.textContent).toContain(t("agent-tree.root_label"));
    expect(crumbs?.textContent).toContain("Persona Self-Iteration");
    expect(crumbs?.textContent).toContain("Req3 Leader");
    expect(crumbs?.textContent).toContain("Backend Tree API");
    expect(host.querySelector('[data-testid="tree-detail-output"]')?.textContent).toContain(
      "PASS ok github.com/persona/server/internal/assistant 0.42s",
    );

    const openBtn = host.querySelector<HTMLButtonElement>('[data-testid="tree-open-session-btn"]')!;
    await act(async () => openBtn.click());
    expect(location.pathname).toBe("/s/m1/s-backend");

    // Reset location and click conversation node -> Open Session navigates to /persona/{sid}.
    history.replaceState(null, "", "/agents/tree");
    const convRow = host.querySelector<HTMLDivElement>('[data-testid="tree-node-conv:c-persona"]')!;
    await act(async () => convRow.click());
    const openConvBtn = host.querySelector<HTMLButtonElement>('[data-testid="tree-open-session-btn"]')!;
    await act(async () => openConvBtn.click());
    expect(location.pathname).toBe("/persona/c-persona");
    expect(location.search).toBe("?machine=hub-1");
  });

  it("shows empty tree state and no-search-results state with clear filters", async () => {
    mockApi.mockResolvedValueOnce(emptyTree());
    await act(async () => {
      root.render(<AgentTree onToggleSidebar={() => {}} onNewAgent={() => {}} />);
    });
    await flush();
    expect(host.querySelector('[data-testid="tree-empty-state"]')).not.toBeNull();

    // Re-render with populated tree and search for a non-matching term.
    act(() => root.unmount());
    root = createRoot(host);
    mockApi.mockResolvedValue(sampleTree(false));
    await act(async () => {
      root.render(<AgentTree onToggleSidebar={() => {}} onNewAgent={() => {}} />);
    });
    await flush();

    const searchInput = host.querySelector<HTMLInputElement>('[data-testid="tree-search-input"]')!;
    const setValue = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, "value")!.set!;
    await act(async () => {
      setValue.call(searchInput, "definitely-no-match-xyz");
      searchInput.dispatchEvent(new Event("input", { bubbles: true }));
    });
    expect(host.querySelector('[data-testid="tree-empty-filter"]')).not.toBeNull();

    const clearBtn = host.querySelector<HTMLButtonElement>('[data-testid="tree-empty-filter"] button')!;
    await act(async () => clearBtn.click());
    expect(host.querySelector('[data-testid="tree-empty-filter"]')).toBeNull();
    expect(host.querySelector('[data-testid="tree-node-agent:m1/s-backend"]')).not.toBeNull();
  });

  it("switches between Overview and Session in the right panel and remembers the choice across node switches and remounts", async () => {
    mockApi.mockResolvedValue(sampleTree(true));
    await act(async () => {
      root.render(<AgentTree onToggleSidebar={() => {}} onNewAgent={() => {}} />);
    });
    await flush();

    // 选中 Agent 节点：默认进入概览模式。
    await act(async () => {
      host.querySelector<HTMLDivElement>('[data-testid="tree-node-agent:m1/s-backend"]')!.click();
    });
    const detailPanel = host.querySelector<HTMLElement>('[data-testid="tree-detail-panel"]')!;
    expect(detailPanel.getAttribute("data-detail-mode")).toBe("overview");
    expect(host.querySelector('[data-testid="tree-detail-overview"]')).not.toBeNull();
    expect(host.querySelector('[data-testid="tree-detail-session"]')).toBeNull();

    // 切换为会话模式：挂载 m1/s-backend 嵌入会话并持久化记忆。
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="tree-detail-tab-session"]')!.click();
    });
    await flush();
    expect(window.localStorage.getItem(AGENT_TREE_DETAIL_MODE_KEY)).toBe("session");
    expect(detailPanel.getAttribute("data-detail-mode")).toBe("session");
    expect(detailPanel.className).toContain("at-detail-pane--session");
    const backendSession = host.querySelector<HTMLElement>('[data-testid="tree-detail-session"]')!;
    expect(backendSession.getAttribute("data-session-key")).toBe("m1/s-backend");
    expect(backendSession.getAttribute("data-session-assistant")).toBe("false");

    // 嵌入会话输入框内按 Escape 不得误关右侧面板。
    const composer = host.querySelector<HTMLTextAreaElement>('[data-testid="mock-session-composer"]')!;
    await act(async () => {
      composer.dispatchEvent(new KeyboardEvent("keydown", { key: "Escape", bubbles: true }));
    });
    expect(host.querySelector('[data-testid="tree-detail-session"]')).not.toBeNull();

    // 切换左侧另一个 Agent 节点：必须保持会话模式并展示新节点会话。
    await act(async () => {
      host.querySelector<HTMLDivElement>('[data-testid="tree-node-agent:m1/s-qa"]')!.click();
    });
    await flush();
    expect(detailPanel.getAttribute("data-detail-mode")).toBe("session");
    expect(host.querySelector('[data-testid="tree-detail-session"]')?.getAttribute("data-session-key")).toBe(
      "m1/s-qa",
    );

    // 切换至对话节点：保持会话模式并传递 assistant=true。
    await act(async () => {
      host.querySelector<HTMLDivElement>('[data-testid="tree-node-conv:c-persona"]')!.click();
    });
    await flush();
    expect(detailPanel.getAttribute("data-detail-mode")).toBe("session");
    const convSession = host.querySelector<HTMLElement>('[data-testid="tree-detail-session"]')!;
    expect(convSession.getAttribute("data-session-key")).toBe("hub-1/c-persona");
    expect(convSession.getAttribute("data-session-assistant")).toBe("true");

    // 点击无实时会话的 Root 节点：展示提示且绝不重置模式回概览。
    await act(async () => {
      host.querySelector<HTMLDivElement>('[data-testid="tree-root-row"]')!.click();
    });
    expect(detailPanel.getAttribute("data-detail-mode")).toBe("session");
    expect(window.localStorage.getItem(AGENT_TREE_DETAIL_MODE_KEY)).toBe("session");
    expect(host.querySelector('[data-testid="tree-detail-session-unavailable"]')).not.toBeNull();

    // 再切回 Agent 节点：直接保持会话模式。
    await act(async () => {
      host.querySelector<HTMLDivElement>('[data-testid="tree-node-agent:m1/s-backend"]')!.click();
    });
    await flush();
    expect(host.querySelector('[data-testid="tree-detail-session"]')?.getAttribute("data-session-key")).toBe(
      "m1/s-backend",
    );

    // 会话顶部快捷「全屏打开」按钮可跳转完整会话页。
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="tree-open-full-session-btn"]')!.click();
    });
    expect(location.pathname).toBe("/s/m1/s-backend");
    history.replaceState(null, "", "/agents/tree");

    // 模拟刷新/重新打开视图：卸载并重新挂载 AgentTree，自动恢复 "session" 模式。
    act(() => root.unmount());
    root = createRoot(host);
    await act(async () => {
      root.render(<AgentTree onToggleSidebar={() => {}} onNewAgent={() => {}} />);
    });
    await flush();
    await act(async () => {
      host.querySelector<HTMLDivElement>('[data-testid="tree-node-agent:m1/s-qa"]')!.click();
    });
    await flush();
    expect(host.querySelector('[data-testid="tree-detail-panel"]')?.getAttribute("data-detail-mode")).toBe("session");
    expect(host.querySelector('[data-testid="tree-detail-session"]')?.getAttribute("data-session-key")).toBe(
      "m1/s-qa",
    );

    // 切回概览模式：持久化 "overview" 并在重新挂载后保持。
    await act(async () => {
      host.querySelector<HTMLButtonElement>('[data-testid="tree-detail-tab-overview"]')!.click();
    });
    expect(window.localStorage.getItem(AGENT_TREE_DETAIL_MODE_KEY)).toBe("overview");
    expect(host.querySelector('[data-testid="tree-detail-overview"]')).not.toBeNull();

    act(() => root.unmount());
    root = createRoot(host);
    await act(async () => {
      root.render(<AgentTree onToggleSidebar={() => {}} onNewAgent={() => {}} />);
    });
    await flush();
    await act(async () => {
      host.querySelector<HTMLDivElement>('[data-testid="tree-node-agent:m1/s-backend"]')!.click();
    });
    expect(host.querySelector('[data-testid="tree-detail-panel"]')?.getAttribute("data-detail-mode")).toBe("overview");
    expect(host.querySelector('[data-testid="tree-detail-overview"]')).not.toBeNull();
  });

  it("displays the bound mask badge on the main conversation node and overview detail panel", async () => {
    mockApi.mockResolvedValue(sampleTree(true));
    await act(async () => {
      root.render(<AgentTree onToggleSidebar={vi.fn()} onNewAgent={vi.fn()} />);
    });
    await flush();

    const mainRow = host.querySelector('[data-testid="tree-node-conv:c-persona"]')!;
    expect(mainRow).not.toBeNull();
    expect(mainRow.textContent).toContain("Self-Dev Lead");

    await act(async () => {
      (mainRow as HTMLElement).click();
    });
    await flush();
    const overview = host.querySelector('[data-testid="tree-detail-overview"]')!;
    expect(overview.textContent).toContain("Self-Dev Lead");
  });
});

describe("agent-tree i18n completeness and startup-budget isolation", () => {
  it("keeps en, zh-Hans, and ja agent-tree.json and agentspage.json complete with identical keys", () => {
    const enTreeKeys = Object.keys(enAgentTree).sort();
    expect(Object.keys(zhAgentTree).sort()).toEqual(enTreeKeys);
    expect(Object.keys(jaAgentTree).sort()).toEqual(enTreeKeys);
    for (const [lang, catalog] of [
      ["en", enAgentTree],
      ["zh-Hans", zhAgentTree],
      ["ja", jaAgentTree],
    ] as const) {
      for (const [key, value] of Object.entries(catalog)) {
        expect(value.trim(), `${lang}/agent-tree.json:${key}`).not.toBe("");
      }
    }

    for (const requiredKey of [
      "filter_idle",
      "filter_done_hidden_tag",
      "filter_done_hidden_hint",
      "detail_mode_aria",
      "detail_tab_overview",
      "detail_tab_session",
      "open_full_session",
      "session_loading",
      "session_unavailable_title",
      "session_unavailable_hint",
      "switch_to_overview",
    ] as const) {
      expect(enTreeKeys).toContain(requiredKey);
    }
    const enPageKeys = Object.keys(enAgentsPage).sort();
    expect(Object.keys(zhAgentsPage).sort()).toEqual(enPageKeys);
    expect(Object.keys(jaAgentsPage).sort()).toEqual(enPageKeys);
    expect(enAgentsPage.view_list.trim()).not.toBe("");
    expect(enAgentsPage.view_tree.trim()).not.toBe("");
  });

  it("keeps agent-tree namespace completely out of startup-namespaces.json", () => {
    const leaked = startupNamespaces.filter(
      (entry) => entry === "agent-tree" || entry.startsWith("agent-tree."),
    );
    expect(leaked).toEqual([]);
    expect(startupNamespaces).toContain("agentspage.view_list");
    expect(startupNamespaces).toContain("agentspage.view_tree");
  });
});
