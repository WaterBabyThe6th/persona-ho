// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentMask } from "../lib/agent-masks";
import type { Machine } from "../lib/types";

const state = vi.hoisted(() => ({
  loaded: true,
  features: [] as string[],
  machines: [{ id: "m1", name: "Studio", online: true }] as Machine[],
  sessions: {} as Record<string, unknown[]>,
  sessionSummaries: [] as unknown[],
  launches: {} as Record<string, unknown>,
}));

const navMock = vi.hoisted(() => ({ navigate: vi.fn() }));

vi.mock("../lib/current-assistant", async () => {
  const store = (await import("../lib/store")) as unknown as {
    useStore: <T>(select: (s: { machines: Machine[] }) => T) => T;
  };
  return { useScopedMachines: () => store.useStore((s) => s.machines) };
});

vi.mock("../lib/store", () => ({
  getState: () => state,
  useStore: (selector: (s: typeof state) => unknown) => selector(state),
  putLaunch: (launch: { id: string }) => {
    state.launches[launch.id] = launch;
  },
  upsertSession: () => {},
  hubHas: () => false,
}));

vi.mock("../lib/router", async (original) => ({
  ...(await original<typeof import("../lib/router")>()),
  navigate: navMock.navigate,
}));

vi.mock("react-dom", async (original) => ({
  ...(await original<typeof import("react-dom")>()),
  createPortal: (children: React.ReactNode) => children,
}));

import { t } from "../i18n";
import { resetModelListsForTests } from "../lib/session-models";
import { NewAgent } from "./NewAgent";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

const flush = async (times = 10) => {
  for (let i = 0; i < times; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

const AUDITOR_MASK: AgentMask = {
  id: "auditor",
  name: "Security Auditor",
  description: "Read-only security audit preset",
  icon: "shield",
  color: "purple",
  launcher: "claude",
  model: "claude-sonnet-4",
  effort: "high",
  permission_mode: "",
  readonly: true,
  skills: ["sec-review", "owasp"],
  plugins: ["scanner"],
  system_prompt: "Audit carefully.",
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-01T00:00:00Z",
};

const CODER_MASK: AgentMask = {
  id: "fast-coder",
  name: "Fast Coder",
  description: "Quick implementation helper",
  icon: "code",
  color: "green",
  launcher: "claude",
  model: "claude-haiku-4",
  effort: "low",
  permission_mode: "acceptEdits",
  readonly: false,
  skills: [],
  plugins: [],
  system_prompt: "",
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-01T00:00:00Z",
};

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
  resetModelListsForTests();
  localStorage.clear();
  localStorage.setItem("new.cwd.m1", "/code/app");
  state.launches = {};
  navMock.navigate.mockClear();
  vi.stubGlobal("matchMedia", () => ({
    matches: false,
    addEventListener() {},
    removeEventListener() {},
  }));
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(() => {
  act(() => root.unmount());
  host.remove();
  vi.unstubAllGlobals();
});

describe("NewAgent masks integration", () => {
  it("loads masks, applies settings on click, clears cleanly, and sends mask in POST /sessions", async () => {
    const sessionPosts: Record<string, unknown>[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const path = new URL(url, "http://hub.example.com").pathname;
        if (path === "/api/v1/agent-masks") return json({ masks: [AUDITOR_MASK, CODER_MASK] });
        if (path === "/api/v1/sessions" && init?.method === "POST") {
          const payload = JSON.parse(String(init.body)) as Record<string, unknown>;
          sessionPosts.push(payload);
          return json({ session: { machine_id: "m1", session_id: "s-1", title: "Audit", cwd: "/code/app", status: "running" } });
        }
        if (path.includes("/model-config/purposes/")) return json({ error: "not found" }, 404);
        if (path === "/api/v1/machines/m1/launchers") {
          return json({ launchers: [{ name: "claude", agent: "claude", agent_type: "claude" }] });
        }
        if (path === "/api/v1/machines/m1/launchers/claude/models") {
          return json({
            agent: "claude",
            models: [
              { id: "claude-sonnet-4", name: "Claude Sonnet 4", efforts: ["low", "medium", "high", "max"] },
              { id: "claude-haiku-4", name: "Claude Haiku 4", efforts: ["low", "medium", "high"] },
            ],
          });
        }
        if (url.includes("/dirs?")) return json({ path: "/code/app", entries: [] });
        return json({});
      }),
    );

    const onClose = vi.fn();
    act(() => root.render(<NewAgent open onClose={onClose} />));
    await flush();

    // 面具选择器展示两个面具，芯片 title 透出 description，且未选时显示按描述挑选的引导提示
    const picker = document.body.querySelector('[data-testid="new-agent-masks"]')!;
    expect(picker).not.toBeNull();
    const auditorChip = picker.querySelector('[data-mask-chip="auditor"]');
    const coderChip = picker.querySelector('[data-mask-chip="fast-coder"]');
    expect(auditorChip?.textContent).toContain("Security Auditor");
    expect(auditorChip?.getAttribute("title")).toBe("Read-only security audit preset");
    expect(coderChip?.textContent).toContain("Fast Coder");
    expect(coderChip?.getAttribute("title")).toBe("Quick implementation helper");
    expect(document.body.querySelector('[data-testid="new-agent-mask-hint"]')?.textContent).toContain(t("agent-masks.picker_hint"));
    expect(document.body.querySelector('[data-testid="new-agent-active-mask"]')).toBeNull();

    // Clicking Security Auditor wears it and applies its settings (readonly -> plan)
    act(() => {
      picker.querySelector<HTMLButtonElement>('[data-mask-chip="auditor"]')!.click();
    });
    await flush();

    expect(document.body.querySelector('[data-testid="new-agent-mask-hint"]')).toBeNull();
    const activeBanner = document.body.querySelector('[data-testid="new-agent-active-mask"]')!;
    expect(activeBanner).not.toBeNull();
    expect(activeBanner.textContent).toContain(t("agent-masks.wearing_mask", { name: "Security Auditor" }));
    expect(activeBanner.textContent).toContain("Read-only security audit preset");
    expect(activeBanner.textContent).toContain(t("agent-masks.pill_skills_count", { count: 2 }));
    expect(activeBanner.textContent).toContain(t("agent-masks.pill_readonly"));

    const effortSelect = document.body.querySelector<HTMLSelectElement>('[data-testid="new-agent-effort"]')!;
    expect(effortSelect.value).toBe("high");

    // Clear removes the worn mask
    act(() => {
      document.body.querySelector<HTMLButtonElement>('[data-testid="new-agent-clear-mask"]')!.click();
    });
    await flush();
    expect(document.body.querySelector('[data-testid="new-agent-active-mask"]')).toBeNull();
    expect(document.body.querySelector('[data-testid="new-agent-mask-hint"]')).not.toBeNull();

    // Re-select Security Auditor and launch
    act(() => {
      picker.querySelector<HTMLButtonElement>('[data-mask-chip="auditor"]')!.click();
    });
    await flush();

    const startBtn = [...document.body.querySelectorAll<HTMLButtonElement>("button")].find(
      (b) => b.textContent?.trim() === t("newagent.start"),
    )!;
    expect(startBtn.disabled).toBe(false);

    act(() => startBtn.click());
    await vi.waitFor(() => {
      expect(sessionPosts).toHaveLength(1);
    });
    expect(sessionPosts[0]).toMatchObject({
      machine_id: "m1",
      cwd: "/code/app",
      launcher: "claude",
      model: "claude-sonnet-4",
      effort: "high",
      permission_mode: "plan",
      mask: "auditor",
    });
  });

  it("navigates to Settings > Agents > Masks when clicking Manage", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const path = new URL(String(input), "http://hub.example.com").pathname;
        if (path === "/api/v1/agent-masks") return json({ masks: [AUDITOR_MASK] });
        if (path.includes("/dirs")) return json({ path: "/code/app", entries: [] });
        return json({});
      }),
    );

    const onClose = vi.fn();
    act(() => root.render(<NewAgent open onClose={onClose} />));
    await flush();

    act(() => {
      document.body.querySelector<HTMLButtonElement>('[data-testid="new-agent-manage-masks"]')!.click();
    });
    expect(onClose).toHaveBeenCalledTimes(1);
    expect(navMock.navigate).toHaveBeenCalledWith("/settings?tab=agents#agents-masks");
  });

  it("falls back silently when /agent-masks fails", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const path = new URL(String(input), "http://hub.example.com").pathname;
        if (path === "/api/v1/agent-masks") return new Response("not found", { status: 404 });
        if (path.includes("/dirs")) return json({ path: "/code/app", entries: [] });
        return json({});
      }),
    );

    act(() => root.render(<NewAgent open onClose={() => {}} />));
    await flush();

    expect(document.body.querySelector('[data-testid="new-agent-masks"]')).toBeNull();
  });

  it("allows starting without mask when instance has zero masks configured", async () => {
    const sessionPosts: Record<string, unknown>[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const url = String(input);
        const path = new URL(url, "http://hub.example.com").pathname;
        if (path === "/api/v1/agent-masks") return json({ masks: [] });
        if (path === "/api/v1/sessions" && init?.method === "POST") {
          sessionPosts.push(JSON.parse(String(init.body)));
          return json({ session: { session_id: "s-zero", machine_id: "m1" } });
        }
        if (url.includes("/dirs?")) return json({ path: "/code/app", entries: [] });
        return json({});
      }),
    );

    act(() => root.render(<NewAgent open onClose={() => {}} />));
    await flush();

    expect(document.body.querySelector('[data-testid="new-agent-masks"]')).toBeNull();
    const startBtn = [...document.body.querySelectorAll<HTMLButtonElement>("button")].find(
      (b) => b.textContent?.trim() === t("newagent.start"),
    )!;
    expect(startBtn.disabled).toBe(false);
    act(() => startBtn.click());
    await vi.waitFor(() => {
      expect(sessionPosts).toHaveLength(1);
    });
    expect(sessionPosts[0]).not.toHaveProperty("mask");
  });
});
