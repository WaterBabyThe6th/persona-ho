// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, expect, it, vi } from "vitest";
vi.hoisted(() => {
  window.matchMedia ??= ((query: string) => ({
    matches: false,
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
  })) as typeof window.matchMedia;
});
vi.mock("../../ui/Markdown", () => ({ Markdown: () => null }));
vi.mock("./ModelProfiles", () => ({ ModelProfiles: () => null }));
vi.mock("./StandingAuthorizations", () => ({ StandingAuthorizations: () => null }));
vi.mock("./OutboundMessages", () => ({ OutboundMessages: () => null }));
vi.mock("./Repositories", () => ({ Repositories: () => null }));
vi.mock("../../ui/WorkspaceNaming", () => ({ WorkspaceNamingSettingsGroup: () => null }));
vi.mock("../../lib/managers", () => ({
  useRoster: () => ({ default: "assistant", managers: [{ id: "assistant", name: "Personal" }] }),
  managerOrder: (r: { managers: unknown[] }) => r.managers,
}));
vi.mock("../assistant/Persona", () => ({ usePersona: () => ({ name: "Persona" }), PersonaAvatar: () => null }));
vi.mock("./Skills", () => ({ SkillsGroup: () => null }));
const mockRefreshAssistant = vi.fn().mockResolvedValue(undefined);
vi.mock("../../lib/store", () => ({ useStore: () => [], refreshAssistant: () => mockRefreshAssistant() }));
vi.mock("../../ui/atoms", async (original) => ({ ...(await original<typeof import("../../ui/atoms")>()), toast: vi.fn() }));

import { initI18n, t } from "../../i18n";
import { resetManagerChoice, setRosterDefault } from "../../lib/manager-choice";
import type { AgentMask } from "../../lib/agent-masks";
import { toast } from "../../ui/atoms";
import { AssistantSettings } from "./AssistantSettings";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

let root: Root;
let host: HTMLDivElement;
let mainMask: string | undefined;
let mainMaskMissing = false;
let masks: AgentMask[];
let writes: { manager: string; body: Record<string, unknown> }[];
let rejectWrite = false;

const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });
const flush = async () => {
  for (let i = 0; i < 8; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

const SAMPLE_MASKS: AgentMask[] = [
  {
    id: "chief",
    name: "幕僚长",
    description: "主对话全局统筹",
    icon: "spark",
    color: "blue",
    launcher: "agy",
    model: "gemini-4-neon-high",
    effort: "high",
    permission_mode: "bypassPermissions",
    readonly: false,
    skills: [],
    plugins: [],
    system_prompt: "",
    created_at: "2026-12-05T00:00:00Z",
    updated_at: "2026-12-05T00:00:00Z",
  },
  {
    id: "minimal",
    name: "极简模式",
    description: "短答精炼",
    icon: "book",
    color: "green",
    launcher: "",
    model: "",
    effort: "",
    permission_mode: "",
    readonly: false,
    skills: [],
    plugins: [],
    system_prompt: "",
    created_at: "2026-12-05T00:00:00Z",
    updated_at: "2026-12-05T00:00:00Z",
  },
];

const selector = () => host.querySelector<HTMLSelectElement>('[data-testid="assistant-main-mask-select"]');

async function choose(value: string) {
  await act(async () => {
    const node = selector()!;
    node.value = value;
    node.dispatchEvent(new Event("change", { bubbles: true }));
  });
  await flush();
}

beforeEach(async () => {
  await initI18n("zh-Hans");
  history.replaceState(null, "", "/settings?tab=assistant");
  resetManagerChoice();
  setRosterDefault("assistant");
  mainMask = "";
  mainMaskMissing = false;
  masks = [...SAMPLE_MASKS];
  writes = [];
  rejectWrite = false;
  mockRefreshAssistant.mockClear();
  vi.mocked(toast).mockClear();
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
  vi.stubGlobal(
    "fetch",
    vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      const path = new URL(String(input), "http://hub.example.com").pathname;
      const manager = new Headers(init?.headers).get("X-Persona-Manager") ?? "assistant";
      if (path === "/api/v1/assistant") {
        if (init?.method === "PUT") {
          const body = JSON.parse(String(init.body));
          writes.push({ manager, body });
          if (rejectWrite) return json({ error: "Forbidden" }, 403);
          if (typeof body.main_mask === "string") {
            mainMask = body.main_mask;
            mainMaskMissing = false;
          }
        }
        const bound = masks.find((m) => m.id === mainMask);
        return json({
          manager,
          ...(mainMask !== undefined
            ? {
                main_mask: mainMask,
                ...(bound ? { main_mask_name: bound.name, main_mask_icon: bound.icon, main_mask_color: bound.color } : {}),
                ...(mainMaskMissing ? { main_mask_missing: true } : {}),
              }
            : {}),
        });
      }
      if (path === "/api/v1/agent-masks") return json({ masks });
      if (path === "/api/v1/assistant/tasks") return json({ tasks: [] });
      if (path === "/api/v1/assistant/memory") return json({ files: [] });
      return json({});
    }),
  );
});

afterEach(async () => {
  await flush();
  await act(async () => {
    root.unmount();
  });
  host.remove();
  vi.unstubAllGlobals();
  resetManagerChoice();
});

it("绑定、切换与解绑主对话人格面具并刷新全局助手状态", async () => {
  await act(async () => root.render(<AssistantSettings />));
  await flush();

  const node = selector()!;
  expect(node).not.toBeNull();
  expect(node.value).toBe("");
  expect([...node.options].map((o) => o.value)).toEqual(["", "chief", "minimal"]);

  await choose("chief");
  expect(writes[0]).toEqual({ manager: "assistant", body: { main_mask: "chief" } });
  expect(selector()!.value).toBe("chief");
  expect(mockRefreshAssistant).toHaveBeenCalledTimes(1);

  await choose("");
  expect(writes[1]).toEqual({ manager: "assistant", body: { main_mask: "" } });
  expect(selector()!.value).toBe("");
});

it("在零面具实例与已删除面具场景下平滑降级显示，并在旧版 Hub 省略 main_mask 时隐藏区块", async () => {
  masks = [];
  mainMask = "stale-id";
  mainMaskMissing = true;
  await act(async () => root.render(<AssistantSettings />));
  await flush();

  expect(host.textContent).toContain(t("settings-assistantsettings.main_mask_empty_hint"));
  expect(host.textContent).toContain(t("settings-assistantsettings.main_mask_missing", { id: "stale-id" }));

  // 旧版 Hub 不返回 main_mask 时不渲染该区块
  await flush();
  await act(async () => {
    root.unmount();
  });
  root = createRoot(host);
  mainMask = undefined;
  await act(async () => root.render(<AssistantSettings />));
  await flush();
  expect(selector()).toBeNull();
});

it("保存失败时提示错误并保持原值", async () => {
  await act(async () => root.render(<AssistantSettings />));
  await flush();
  rejectWrite = true;
  await choose("chief");
  expect(selector()!.value).toBe("");
  expect(toast).toHaveBeenCalledWith(expect.stringContaining("Forbidden"), "error");
});
