// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { initI18n, t } from "../../i18n";
import type { AgentMask } from "../../lib/agent-masks";
import AssistantMaskPicker from "./AssistantMaskPicker";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

const MASKS: AgentMask[] = [
  {
    id: "researcher",
    name: "研究员",
    description: "深度调研",
    icon: "search",
    color: "purple",
    launcher: "agy",
    model: "gemini-4-neon-high",
    effort: "high",
    permission_mode: "plan",
    readonly: true,
    skills: [],
    plugins: [],
    system_prompt: "",
    created_at: "2026-12-05T00:00:00Z",
    updated_at: "2026-12-05T00:00:00Z",
  },
];

const json = (value: unknown, status = 200) => new Response(JSON.stringify(value), { status });

describe("AssistantMaskPicker", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(async () => {
    await initI18n("zh-Hans");
    host = document.createElement("div");
    document.body.appendChild(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
    vi.unstubAllGlobals();
  });

  const flush = async () => {
    for (let i = 0; i < 6; i++) {
      await act(async () => {
        await Promise.resolve();
      });
    }
  };

  it("零面具实例静默隐藏，不渲染任何选择条", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => json({ masks: [] })));
    act(() => root.render(<AssistantMaskPicker value="" onChange={() => {}} />));
    await flush();
    expect(host.querySelector('[data-testid="assistant-new-mask-picker"]')).toBeNull();
  });

  it("支持新建助手对话按需点选和取消人格面具", async () => {
    vi.stubGlobal("fetch", vi.fn(async () => json({ masks: MASKS })));
    const onChange = vi.fn();
    act(() => root.render(<AssistantMaskPicker value="" onChange={onChange} />));
    await flush();

    const opt = host.querySelector<HTMLButtonElement>('[data-testid="assistant-mask-option-researcher"]')!;
    expect(opt).not.toBeNull();
    expect(opt.textContent).toContain("研究员");
    act(() => opt.click());
    expect(onChange).toHaveBeenCalledWith("researcher");

    // 选中态支持取消佩戴
    act(() => root.render(<AssistantMaskPicker value="researcher" onChange={onChange} />));
    await flush();
    const clearBtn = [...host.querySelectorAll<HTMLButtonElement>("button")].find(
      (b) => b.textContent?.trim() === t("agent-masks.clear_mask"),
    )!;
    act(() => clearBtn.click());
    expect(onChange).toHaveBeenCalledWith("");
  });
});
