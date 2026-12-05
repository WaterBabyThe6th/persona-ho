// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import type { AgentMask, AgentSkill } from "../../lib/agent-masks";

vi.mock("react-dom", async (original) => ({
  ...(await original<typeof import("react-dom")>()),
  createPortal: (children: React.ReactNode) => children,
}));

import { t } from "../../i18n";
import { AgentMasksSettings } from "./AgentMasksSettings";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const json = (body: unknown, status = 200) =>
  new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });

const flush = async () => {
  for (let i = 0; i < 8; i++) {
    await act(async () => {
      await Promise.resolve();
    });
  }
};

function setInputValue(el: HTMLInputElement | HTMLTextAreaElement, value: string) {
  const proto = el instanceof HTMLTextAreaElement ? HTMLTextAreaElement.prototype : HTMLInputElement.prototype;
  Object.getOwnPropertyDescriptor(proto, "value")!.set!.call(el, value);
  el.dispatchEvent(new Event("input", { bubbles: true }));
  el.dispatchEvent(new Event("change", { bubbles: true }));
}

function setSelectValue(el: HTMLSelectElement, value: string) {
  Object.getOwnPropertyDescriptor(HTMLSelectElement.prototype, "value")!.set!.call(el, value);
  el.dispatchEvent(new Event("change", { bubbles: true }));
}

const SAMPLE_SKILL: AgentSkill = {
  id: "sec-review",
  name: "Security Review",
  description: "Audit authentication and injection risks",
  content: "# Security Review\nCheck all inputs.",
  tags: ["security", "audit"],
  source: "managed",
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-01T00:00:00Z",
};

const SAMPLE_MASK: AgentMask = {
  id: "auditor",
  name: "Security Auditor",
  description: "Read-only security reviewer",
  icon: "shield",
  color: "purple",
  launcher: "claude",
  model: "claude-sonnet-4",
  effort: "high",
  permission_mode: "plan",
  readonly: true,
  skills: ["sec-review"],
  plugins: ["vuln-scanner"],
  system_prompt: "Focus on security vulnerabilities.",
  created_at: "2026-12-01T00:00:00Z",
  updated_at: "2026-12-01T00:00:00Z",
};

let host: HTMLDivElement;
let root: Root;

beforeEach(() => {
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

describe("AgentMasksSettings", () => {
  it("lists masks and managed skills with summary pills", async () => {
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const path = new URL(String(input), "http://hub.example.com").pathname;
        if (path === "/api/v1/agent-masks") return json({ masks: [SAMPLE_MASK] });
        if (path === "/api/v1/agent-skills") return json({ skills: [SAMPLE_SKILL] });
        return json({});
      }),
    );

    act(() => root.render(<AgentMasksSettings />));
    await flush();

    const maskRow = host.querySelector('[data-agent-mask="auditor"]')!;
    expect(maskRow).not.toBeNull();
    expect(maskRow.textContent).toContain("Security Auditor");
    expect(maskRow.textContent).toContain("auditor");
    expect(maskRow.textContent).toContain("claude");
    expect(maskRow.textContent).toContain("claude-sonnet-4");
    expect(maskRow.textContent).toContain(t("agent-masks.pill_readonly"));
    expect(maskRow.textContent).toContain(t("agent-masks.pill_skills_count", { count: 1 }));
    expect(maskRow.textContent).toContain(t("agent-masks.pill_plugins_count", { count: 1 }));

    const skillRow = host.querySelector('[data-agent-skill="sec-review"]')!;
    expect(skillRow).not.toBeNull();
    expect(skillRow.textContent).toContain("Security Review");
    expect(skillRow.textContent).toContain("security");
    expect(skillRow.textContent).toContain("audit");
    expect(skillRow.textContent).toContain(t("agent-masks.source_managed"));
  });

  it("creates, edits, and deletes an Agent Mask with full configuration", async () => {
    let masks: AgentMask[] = [];
    const requests: { method: string; path: string; body?: unknown }[] = [];

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const path = new URL(String(input), "http://hub.example.com").pathname;
        const method = (init?.method ?? "GET").toUpperCase();
        const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
        requests.push({ method, path, body });

        if (path === "/api/v1/agent-masks" && method === "GET") return json({ masks });
        if (path === "/api/v1/agent-skills" && method === "GET") return json({ skills: [SAMPLE_SKILL] });
        if (path === "/api/v1/agent-masks" && method === "POST") {
          const created: AgentMask = {
            id: body.id || "reviewer",
            name: body.name,
            description: body.description,
            icon: body.icon,
            color: body.color,
            launcher: body.launcher,
            model: body.model,
            effort: body.effort,
            permission_mode: body.permission_mode,
            readonly: body.readonly,
            skills: body.skills,
            plugins: body.plugins,
            system_prompt: body.system_prompt,
            created_at: "2026-12-05T00:00:00Z",
            updated_at: "2026-12-05T00:00:00Z",
          };
          masks = [...masks, created];
          return json({ mask: created }, 201);
        }
        if (path === "/api/v1/agent-masks/reviewer" && method === "PUT") {
          const updated: AgentMask = { ...masks[0], ...body, updated_at: "2026-12-05T01:00:00Z" };
          masks = [updated];
          return json({ mask: updated });
        }
        if (path === "/api/v1/agent-masks/reviewer" && method === "DELETE") {
          masks = [];
          return json({ ok: true, id: "reviewer" });
        }
        return json({});
      }),
    );

    act(() => root.render(<AgentMasksSettings />));
    await flush();

    expect(host.querySelector('[data-testid="agent-masks-empty"]')).not.toBeNull();

    // Open Create Mask dialog
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="agent-mask-add"]')!.click());
    await flush();

    act(() => {
      setInputValue(document.body.querySelector<HTMLInputElement>('[data-testid="agent-mask-name"]')!, "PR Reviewer");
      setInputValue(document.body.querySelector<HTMLInputElement>('[data-testid="agent-mask-id"]')!, "reviewer");
      setInputValue(document.body.querySelector<HTMLInputElement>('[data-testid="agent-mask-description"]')!, "Reviews diffs carefully");
      document.body.querySelector<HTMLButtonElement>('[data-mask-icon="code"]')!.click();
      document.body.querySelector<HTMLButtonElement>('[data-mask-color="green"]')!.click();
      setInputValue(document.body.querySelector<HTMLInputElement>('[data-testid="agent-mask-launcher"]')!, "codex");
      setInputValue(document.body.querySelector<HTMLInputElement>('[data-testid="agent-mask-model"]')!, "gpt-5-codex");
      setSelectValue(document.body.querySelector<HTMLSelectElement>('[data-testid="agent-mask-effort"]')!, "high");
      setSelectValue(document.body.querySelector<HTMLSelectElement>('[data-testid="agent-mask-permission-mode"]')!, "plan");
      document.body.querySelector<HTMLButtonElement>('[role="switch"]')!.click();
      document.body.querySelector<HTMLInputElement>('[data-mask-skill-checkbox="sec-review"]')!.click();
      setInputValue(document.body.querySelector<HTMLInputElement>('[data-testid="agent-mask-custom-skill"]')!, "local-linter");
    });
    act(() => {
      document.body.querySelector<HTMLButtonElement>('[data-testid="agent-mask-custom-skill-add"]')!.click();
    });
    act(() => {
      setInputValue(document.body.querySelector<HTMLInputElement>('[data-testid="agent-mask-plugins"]')!, "github, lint");
      setInputValue(document.body.querySelector<HTMLTextAreaElement>('[data-testid="agent-mask-system-prompt"]')!, "Always inspect edge cases.");
    });

    act(() => document.body.querySelector<HTMLButtonElement>('[data-testid="agent-mask-save"]')!.click());
    await flush();

    const post = requests.find((r) => r.method === "POST" && r.path === "/api/v1/agent-masks");
    expect(post?.body).toEqual({
      id: "reviewer",
      name: "PR Reviewer",
      description: "Reviews diffs carefully",
      icon: "code",
      color: "green",
      launcher: "codex",
      model: "gpt-5-codex",
      effort: "high",
      permission_mode: "plan",
      readonly: true,
      skills: ["sec-review", "local-linter"],
      plugins: ["github", "lint"],
      system_prompt: "Always inspect edge cases.",
    });
    expect(host.querySelector('[data-agent-mask="reviewer"]')?.textContent).toContain("PR Reviewer");

    // Edit Mask
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="agent-mask-edit-reviewer"]')!.click());
    await flush();
    const idField = document.body.querySelector<HTMLInputElement>('[data-testid="agent-mask-id"]')!;
    expect(idField.disabled).toBe(true);
    act(() => {
      setInputValue(document.body.querySelector<HTMLInputElement>('[data-testid="agent-mask-name"]')!, "Senior PR Reviewer");
    });
    act(() => document.body.querySelector<HTMLButtonElement>('[data-testid="agent-mask-save"]')!.click());
    await flush();

    const put = requests.find((r) => r.method === "PUT" && r.path === "/api/v1/agent-masks/reviewer");
    expect((put?.body as Record<string, unknown>)?.name).toBe("Senior PR Reviewer");
    expect(host.querySelector('[data-agent-mask="reviewer"]')?.textContent).toContain("Senior PR Reviewer");

    // Delete Mask (inline RowConfirm)
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="agent-mask-delete-reviewer"]')!.click());
    await flush();
    const confirmBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find(
      (b) => b.textContent?.trim() === t("agent-masks.delete"),
    )!;
    act(() => confirmBtn.click());
    await flush();

    expect(requests.some((r) => r.method === "DELETE" && r.path === "/api/v1/agent-masks/reviewer")).toBe(true);
    expect(host.querySelector('[data-agent-mask="reviewer"]')).toBeNull();
  });

  it("creates, edits, and deletes a Managed Skill", async () => {
    let skills: AgentSkill[] = [];
    const requests: { method: string; path: string; body?: unknown }[] = [];

    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const path = new URL(String(input), "http://hub.example.com").pathname;
        const method = (init?.method ?? "GET").toUpperCase();
        const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
        requests.push({ method, path, body });

        if (path === "/api/v1/agent-masks" && method === "GET") return json({ masks: [] });
        if (path === "/api/v1/agent-skills" && method === "GET") return json({ skills });
        if (path === "/api/v1/agent-skills" && method === "POST") {
          const created: AgentSkill = {
            id: body.id || "go-style",
            name: body.name,
            description: body.description,
            content: body.content,
            tags: body.tags,
            source: body.source,
            created_at: "2026-12-05T00:00:00Z",
            updated_at: "2026-12-05T00:00:00Z",
          };
          skills = [...skills, created];
          return json({ skill: created }, 201);
        }
        if (path === "/api/v1/agent-skills/go-style" && method === "PUT") {
          const updated: AgentSkill = { ...skills[0], ...body };
          skills = [updated];
          return json({ skill: updated });
        }
        if (path === "/api/v1/agent-skills/go-style" && method === "DELETE") {
          skills = [];
          return json({ ok: true, id: "go-style" });
        }
        return json({});
      }),
    );

    act(() => root.render(<AgentMasksSettings />));
    await flush();

    expect(host.querySelector('[data-testid="agent-skills-empty"]')).not.toBeNull();

    // Create Skill
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="agent-skill-add"]')!.click());
    await flush();

    act(() => {
      setInputValue(document.body.querySelector<HTMLInputElement>('[data-testid="agent-skill-name"]')!, "Go Style");
      setInputValue(document.body.querySelector<HTMLInputElement>('[data-testid="agent-skill-id"]')!, "go-style");
      setInputValue(document.body.querySelector<HTMLInputElement>('[data-testid="agent-skill-description"]')!, "Idiomatic Go guidelines");
      setInputValue(document.body.querySelector<HTMLInputElement>('[data-testid="agent-skill-tags"]')!, "go, style");
      setInputValue(document.body.querySelector<HTMLTextAreaElement>('[data-testid="agent-skill-content"]')!, "# Go Style\nUse gofmt.");
    });
    act(() => document.body.querySelector<HTMLButtonElement>('[data-testid="agent-skill-save"]')!.click());
    await flush();

    const post = requests.find((r) => r.method === "POST" && r.path === "/api/v1/agent-skills");
    expect(post?.body).toEqual({
      id: "go-style",
      name: "Go Style",
      description: "Idiomatic Go guidelines",
      tags: ["go", "style"],
      content: "# Go Style\nUse gofmt.",
      source: "managed",
    });
    expect(host.querySelector('[data-agent-skill="go-style"]')?.textContent).toContain("Go Style");

    // Edit Skill
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="agent-skill-edit-go-style"]')!.click());
    await flush();
    expect(document.body.querySelector<HTMLInputElement>('[data-testid="agent-skill-id"]')!.disabled).toBe(true);
    act(() => {
      setInputValue(document.body.querySelector<HTMLInputElement>('[data-testid="agent-skill-name"]')!, "Go Style Guide");
    });
    act(() => document.body.querySelector<HTMLButtonElement>('[data-testid="agent-skill-save"]')!.click());
    await flush();
    expect(requests.some((r) => r.method === "PUT" && r.path === "/api/v1/agent-skills/go-style")).toBe(true);
    expect(host.querySelector('[data-agent-skill="go-style"]')?.textContent).toContain("Go Style Guide");

    // Delete Skill
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="agent-skill-delete-go-style"]')!.click());
    await flush();
    const confirmBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find(
      (b) => b.textContent?.trim() === t("agent-masks.delete"),
    )!;
    act(() => confirmBtn.click());
    await flush();
    expect(requests.some((r) => r.method === "DELETE" && r.path === "/api/v1/agent-skills/go-style")).toBe(true);
    expect(host.querySelector('[data-agent-skill="go-style"]')).toBeNull();
  });

  it("handles fetch failures gracefully and allows retry", async () => {
    let fail = true;
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL) => {
        const path = new URL(String(input), "http://hub.example.com").pathname;
        if (fail) return json({ error: "boom" }, 500);
        if (path === "/api/v1/agent-masks") return json({ masks: [SAMPLE_MASK] });
        if (path === "/api/v1/agent-skills") return json({ skills: [SAMPLE_SKILL] });
        return json({});
      }),
    );

    act(() => root.render(<AgentMasksSettings />));
    await flush();

    expect(host.textContent).toContain("HTTP 500");
    fail = false;
    const retryButtons = [...host.querySelectorAll<HTMLButtonElement>("button")].filter(
      (b) => b.textContent?.trim() === t("agent-masks.retry"),
    );
    expect(retryButtons.length).toBe(2);
    act(() => retryButtons.forEach((b) => b.click()));
    await flush();

    expect(host.querySelector('[data-agent-mask="auditor"]')).not.toBeNull();
    expect(host.querySelector('[data-agent-skill="sec-review"]')).not.toBeNull();
  });

  it("displays Main chat badge and allows binding/unbinding a mask to Main chat", async () => {
    let mainMask = "";
    const writes: { manager: string | null; body: unknown }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const path = new URL(String(input), "http://hub.example.com").pathname;
        const method = (init?.method ?? "GET").toUpperCase();
        if (path === "/api/v1/agent-masks") return json({ masks: [SAMPLE_MASK] });
        if (path === "/api/v1/agent-skills") return json({ skills: [] });
        if (path === "/api/v1/assistant" && method === "GET") {
          return json({ manager: "assistant", main_mask: mainMask });
        }
        if (path === "/api/v1/assistant" && method === "PUT") {
          const body = JSON.parse(String(init?.body ?? "{}")) as { main_mask?: string };
          writes.push({ manager: new Headers(init?.headers).get("X-Persona-Manager"), body });
          mainMask = body.main_mask ?? "";
          return json({ manager: "assistant", main_mask: mainMask });
        }
        return json({});
      }),
    );

    act(() => root.render(<AgentMasksSettings />));
    await flush();

    expect(host.querySelector('[data-testid="agent-mask-main-badge-auditor"]')).toBeNull();
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="agent-mask-main-toggle-auditor"]')!.click());
    await flush();

    expect(writes[0]).toEqual({ manager: "assistant", body: { main_mask: "auditor" } });
    expect(host.querySelector('[data-testid="agent-mask-main-badge-auditor"]')).not.toBeNull();

    // Unbind Main chat mask
    act(() => host.querySelector<HTMLButtonElement>('[data-testid="agent-mask-main-toggle-auditor"]')!.click());
    await flush();
    expect(writes[1]).toEqual({ manager: "assistant", body: { main_mask: "" } });
    expect(host.querySelector('[data-testid="agent-mask-main-badge-auditor"]')).toBeNull();
  });

  it("displays all tool-providing plugins equally in the editor and toggles plugin assembly", async () => {
    const requests: { method: string; path: string; body?: unknown }[] = [];
    vi.stubGlobal(
      "fetch",
      vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
        const path = new URL(String(input), "http://hub.example.com").pathname;
        const method = (init?.method ?? "GET").toUpperCase();
        const body = typeof init?.body === "string" ? JSON.parse(init.body) : undefined;
        requests.push({ method, path, body });
        if (path === "/api/v1/agent-masks" && method === "GET") return json({ masks: [SAMPLE_MASK] });
        if (path === "/api/v1/agent-skills" && method === "GET") return json({ skills: [] });
        if (path === "/api/v1/extensions" && method === "GET") {
          return json({
            extensions: [
              { id: "release", name: "受控上线发布", enabled: false, contributes: { release: ["release"] } },
              { id: "ordinary", name: "普通插件", enabled: true, contributes: { connectors: ["ordinary"] } },
              { id: "theme-pack", name: "外观主题", enabled: true, contributes: { looks: ["ocean"] } },
            ],
          });
        }
        if (path === "/api/v1/connectors" && method === "GET") {
          return json({
            connectors: [
              { id: "mail", name: "邮件", enabled: true, config_source: "hub_config", capabilities: ["status", "tools"] },
              { id: "larksync", name: "飞书同步", enabled: true, config_source: "hub_config", capabilities: ["archive", "inbox"] },
              { id: "ordinary", name: "普通插件", enabled: true, config_source: "extension", capabilities: ["tools"] },
            ],
          });
        }
        if (path === "/api/v1/agent-masks/auditor" && method === "PUT") {
          return json({ mask: { ...SAMPLE_MASK, ...body } });
        }
        return json({});
      }),
    );

    act(() => root.render(<AgentMasksSettings />));
    await flush();

    act(() => host.querySelector<HTMLButtonElement>('[data-testid="agent-mask-edit-auditor"]')!.click());
    await flush();

    const pluginsBox = document.body.querySelector('[data-testid="agent-mask-available-plugins"]');
    expect(pluginsBox).not.toBeNull();
    expect(pluginsBox?.textContent).toContain("release");
    expect(pluginsBox?.textContent).toContain("ordinary");
    expect(pluginsBox?.textContent).toContain("mail");
    expect(pluginsBox?.textContent).not.toContain("theme-pack");
    expect(pluginsBox?.textContent).not.toContain("larksync");

    const releaseCb = document.body.querySelector<HTMLInputElement>('[data-mask-plugin-checkbox="release"]')!;
    const mailCb = document.body.querySelector<HTMLInputElement>('[data-mask-plugin-checkbox="mail"]')!;
    expect(releaseCb.checked).toBe(false);
    expect(mailCb.checked).toBe(false);
    act(() => releaseCb.click());
    await flush();
    act(() => mailCb.click());
    await flush();
    const inputVal = document.body.querySelector<HTMLInputElement>('[data-testid="agent-mask-plugins"]')?.value;
    expect(inputVal).toContain("release");
    expect(inputVal).toContain("mail");

    act(() => document.body.querySelector<HTMLButtonElement>('[data-testid="agent-mask-save"]')!.click());
    await flush();

    const put = requests.find((r) => r.method === "PUT" && r.path === "/api/v1/agent-masks/auditor");
    expect((put?.body as { plugins?: string[] })?.plugins).toEqual(["vuln-scanner", "release", "mail"]);
  });
});
