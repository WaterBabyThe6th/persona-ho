// @vitest-environment jsdom
// Declarative chapter grouping (SettingsChapter) and adaptive in-page TOC (SettingsToc):
// wide right-rail outline (>= 1040px), narrow sticky pill bar (< 1040px), hidden on short pages (< 3 chapters),
// DOM-order registration, scroll-spy with bottom fallback, click lock, and real Settings page integration.
import { act, useRef, useState } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeAll, beforeEach, describe, expect, it, vi } from "vitest";

const motionState = vi.hoisted(() => ({ reduced: false }));
vi.hoisted(() => {
  window.matchMedia = ((query: string) => ({
    get matches() { return query === "(prefers-reduced-motion: reduce)" && motionState.reduced; },
    media: query,
    onchange: null,
    addEventListener() {},
    removeEventListener() {},
    addListener() {},
    removeListener() {},
    dispatchEvent: () => false,
  })) as typeof window.matchMedia;
});

import { initI18n, t } from "../../i18n";
import { loadPages } from "../../lib/lazy-page";
import { Settings } from "../Settings";
import { SettingsChapter, SettingsTocLayout, TOC_WIDE_MIN_WIDTH } from "./SettingsToc";
import { AssistantSettings } from "./AssistantSettings";
import { HubSettings } from "./HubSettings";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

interface ObserverRecord {
  target: Element;
  callback: ResizeObserverCallback;
}

let observers: ObserverRecord[] = [];
let host: HTMLDivElement;
let root: Root;

function installResizeObserver() {
  observers = [];
  class FakeResizeObserver {
    private cb: ResizeObserverCallback;
    constructor(cb: ResizeObserverCallback) {
      this.cb = cb;
    }
    observe(target: Element) {
      observers.push({ target, callback: this.cb });
    }
    unobserve() {}
    disconnect() {
      observers = observers.filter((o) => o.callback !== this.cb);
    }
  }
  vi.stubGlobal("ResizeObserver", FakeResizeObserver);
}

function triggerResize(target: HTMLElement, width: number) {
  Object.defineProperty(target, "clientWidth", { configurable: true, value: width });
  for (const rec of observers) {
    if (rec.target === target) {
      rec.callback([{ contentRect: { width } } as ResizeObserverEntry], {} as ResizeObserver);
    }
  }
}

function setHorizontalRect(el: Element, left: number, width: number) {
  vi.spyOn(el, "getBoundingClientRect").mockReturnValue({
    top: 0,
    bottom: 36,
    left,
    right: left + width,
    width,
    height: 36,
    x: left,
    y: 0,
    toJSON: () => ({}),
  });
}

function setRectTop(el: Element, top: number) {
  vi.spyOn(el, "getBoundingClientRect").mockReturnValue({
    top,
    bottom: top + 200,
    left: 0,
    right: 760,
    width: 760,
    height: 200,
    x: 0,
    y: top,
    toJSON: () => ({}),
  });
}

function setScrollerGeometry(el: HTMLElement, opts: { width: number; top?: number; scrollTop?: number; clientHeight?: number; scrollHeight?: number }) {
  Object.defineProperty(el, "clientWidth", { configurable: true, value: opts.width });
  if (opts.clientHeight !== undefined) Object.defineProperty(el, "clientHeight", { configurable: true, value: opts.clientHeight });
  if (opts.scrollHeight !== undefined) Object.defineProperty(el, "scrollHeight", { configurable: true, value: opts.scrollHeight });
  if (opts.scrollTop !== undefined) Object.defineProperty(el, "scrollTop", { configurable: true, writable: true, value: opts.scrollTop });
  vi.spyOn(el, "getBoundingClientRect").mockReturnValue({
    top: opts.top ?? 0,
    bottom: (opts.top ?? 0) + (opts.clientHeight ?? 600),
    left: 0,
    right: opts.width,
    width: opts.width,
    height: opts.clientHeight ?? 600,
    x: 0,
    y: opts.top ?? 0,
    toJSON: () => ({}),
  });
}

const flush = async () => {
  for (let i = 0; i < 8; i++) await act(async () => { await Promise.resolve(); });
};

beforeAll(() => loadPages());

beforeEach(async () => {
  motionState.reduced = false;
  await initI18n("en");
  installResizeObserver();
  vi.stubGlobal("isSecureContext", true);
  host = document.createElement("div");
  document.body.append(host);
  root = createRoot(host);
});

afterEach(async () => {
  act(() => root.unmount());
  host.remove();
  vi.useRealTimers();
  vi.restoreAllMocks();
  vi.unstubAllGlobals();
  await initI18n("zh-Hans");
});

function DemoPage({
  width,
  chapters,
  activeAnchor,
}: {
  width: number;
  chapters: { id: string; title: string }[];
  activeAnchor?: string | null;
}) {
  const scrollerRef = useRef<HTMLDivElement>(null);
  return (
    <div
      ref={(el) => {
        scrollerRef.current = el;
        if (el) setScrollerGeometry(el, { width, clientHeight: 600, scrollHeight: 2400, scrollTop: 0 });
      }}
      data-testid="scroller"
    >
      <SettingsTocLayout scrollerRef={scrollerRef} activeAnchor={activeAnchor}>
        <StatefulField />
        {chapters.map((ch) => (
          <SettingsChapter key={ch.id} id={ch.id} title={ch.title}>
            <div data-settings-group={ch.id}>{ch.title} content</div>
          </SettingsChapter>
        ))}
      </SettingsTocLayout>
    </div>
  );
}

function StatefulField() {
  const [val, setVal] = useState("draft-kept");
  return <input data-testid="stateful-input" value={val} onChange={(e) => setVal(e.target.value)} />;
}

describe("SettingsToc and SettingsChapter", () => {
  it("renders sticky right-rail outline on wide containers (>= 1040px) without compressing the 760px column", async () => {
    await act(async () => {
      root.render(
        <DemoPage
          width={TOC_WIDE_MIN_WIDTH}
          chapters={[
            { id: "one", title: "Chapter One" },
            { id: "two", title: "Chapter Two" },
            { id: "three", title: "Chapter Three" },
          ]}
        />,
      );
    });

    const rail = host.querySelector<HTMLElement>('[data-settings-toc="rail"]');
    expect(rail).not.toBeNull();
    expect(host.querySelector('[data-settings-toc="pills"]')).toBeNull();
    expect(rail?.getAttribute("aria-label")).toBe("On this page");
    expect(rail?.textContent).toContain("On this page");

    const buttons = [...rail!.querySelectorAll<HTMLButtonElement>("button")];
    expect(buttons.map((b) => b.textContent)).toEqual(["Chapter One", "Chapter Two", "Chapter Three"]);
    expect(buttons[0].getAttribute("aria-current")).toBe("location");
    expect(buttons[1].getAttribute("aria-current")).toBeNull();

    // Main column keeps max-w-[760px] intact beside the right rail.
    const mainColumn = rail!.previousElementSibling as HTMLElement;
    expect(mainColumn.className).toContain("max-w-[760px]");
  });

  it("switches smoothly between right-rail and sticky top pills on resize without unmounting child forms", async () => {
    await act(async () => {
      root.render(
        <DemoPage
          width={1180}
          chapters={[
            { id: "one", title: "Chapter One" },
            { id: "two", title: "Chapter Two" },
            { id: "three", title: "Chapter Three" },
          ]}
        />,
      );
    });

    const scroller = host.querySelector<HTMLElement>('[data-testid="scroller"]')!;
    const inputBefore = host.querySelector<HTMLInputElement>('[data-testid="stateful-input"]')!;
    expect(host.querySelector('[data-settings-toc="rail"]')).not.toBeNull();

    await act(async () => triggerResize(scroller, 820));
    expect(host.querySelector('[data-settings-toc="rail"]')).toBeNull();
    const pills = host.querySelector<HTMLElement>('[data-settings-toc="pills"]');
    expect(pills).not.toBeNull();
    expect(pills?.className).toContain("sticky");
    expect(pills?.querySelector("button")?.className).toContain("pointer-coarse:min-h-9");
    expect(scroller.style.scrollPaddingTop).toBe("56px");

    // Exact same DOM input instance survived the mode transition without remounting.
    expect(host.querySelector('[data-testid="stateful-input"]')).toBe(inputBefore);

    await act(async () => triggerResize(scroller, 1120));
    expect(host.querySelector('[data-settings-toc="rail"]')).not.toBeNull();
    expect(host.querySelector('[data-settings-toc="pills"]')).toBeNull();
    expect(scroller.style.scrollPaddingTop).toBe("");
    expect(host.querySelector('[data-testid="stateful-input"]')).toBe(inputBefore);
  });

  it("renders zero TOC chrome on short pages (< 3 chapters)", async () => {
    await act(async () => {
      root.render(
        <DemoPage
          width={1280}
          chapters={[
            { id: "one", title: "Chapter One" },
            { id: "two", title: "Chapter Two" },
          ]}
        />,
      );
    });

    expect(host.querySelector("[data-settings-toc]")).toBeNull();
    expect(host.querySelector('[data-settings-toc-mode="none"]')).not.toBeNull();
  });

  it("maintains exact DOM document order when conditional chapters mount or unmount in the middle", async () => {
    function DynamicPage() {
      const scrollerRef = useRef<HTMLDivElement>(null);
      const [showMiddle, setShowMiddle] = useState(false);
      return (
        <div
          ref={(el) => {
            scrollerRef.current = el;
            if (el) setScrollerGeometry(el, { width: 1200, clientHeight: 600, scrollHeight: 2400 });
          }}
        >
          <button type="button" data-toggle-mid onClick={() => setShowMiddle((v) => !v)}>toggle</button>
          <SettingsTocLayout scrollerRef={scrollerRef}>
            <SettingsChapter id="first" title="First"><div>1</div></SettingsChapter>
            {showMiddle && <SettingsChapter id="middle" title="Middle"><div>2</div></SettingsChapter>}
            <SettingsChapter id="third" title="Third"><div>3</div></SettingsChapter>
            <SettingsChapter id="fourth" title="Fourth"><div>4</div></SettingsChapter>
          </SettingsTocLayout>
        </div>
      );
    }

    await act(async () => root.render(<DynamicPage />));
    const labels = () => [...host.querySelectorAll('[data-settings-toc="rail"] button')].map((b) => b.textContent);
    expect(labels()).toEqual(["First", "Third", "Fourth"]);

    await act(async () => host.querySelector<HTMLButtonElement>("[data-toggle-mid]")!.click());
    expect(labels()).toEqual(["First", "Middle", "Third", "Fourth"]);

    await act(async () => host.querySelector<HTMLButtonElement>("[data-toggle-mid]")!.click());
    expect(labels()).toEqual(["First", "Third", "Fourth"]);
  });

  it("scrolls smoothly to target chapter on click, respects reduced motion, and locks scroll-spy briefly", async () => {
    vi.useFakeTimers();
    vi.stubGlobal("requestAnimationFrame", (cb: FrameRequestCallback) => {
      cb(0);
      return 1;
    });
    vi.stubGlobal("cancelAnimationFrame", () => {});

    await act(async () => {
      root.render(
        <DemoPage
          width={1200}
          chapters={[
            { id: "alpha", title: "Alpha" },
            { id: "beta", title: "Beta" },
            { id: "gamma", title: "Gamma" },
          ]}
        />,
      );
    });

    const scroller = host.querySelector<HTMLElement>('[data-testid="scroller"]')!;
    const scrollToSpy = vi.fn();
    scroller.scrollTo = scrollToSpy;
    const [alphaEl, betaEl, gammaEl] = [...host.querySelectorAll("[data-settings-chapter]")];
    setRectTop(alphaEl, 24);
    setRectTop(betaEl, 420);
    setRectTop(gammaEl, 920);

    const buttons = [...host.querySelectorAll<HTMLButtonElement>('[data-settings-toc="rail"] button')];
    await act(async () => buttons[2].click());

    expect(buttons[2].getAttribute("aria-current")).toBe("location");
    expect(scrollToSpy).toHaveBeenCalledWith({ top: 920 - 24, behavior: "smooth" });

    // Intermediate scroll event while locked must not flicker active back to alpha.
    await act(async () => scroller.dispatchEvent(new Event("scroll")));
    expect(buttons[2].getAttribute("aria-current")).toBe("location");

    // Once lock expires, scroll-spy resumes tracking normally.
    await act(async () => {
      vi.advanceTimersByTime(600);
      scroller.scrollTop = 320;
      setRectTop(alphaEl, -300);
      setRectTop(betaEl, 30);
      setRectTop(gammaEl, 500);
      scroller.dispatchEvent(new Event("scroll"));
    });
    expect(buttons[1].getAttribute("aria-current")).toBe("location");

    // Reduced motion switches scroll behavior to "auto".
    motionState.reduced = true;
    await act(async () => buttons[0].click());
    expect(scrollToSpy).toHaveBeenLastCalledWith({ top: 0, behavior: "auto" });
  });

  it("updates active chapter on scroll including bottom-of-page fallback and scrolls only the pill strip horizontally", async () => {
    vi.stubGlobal("requestAnimationFrame", (cb: FrameRequestCallback) => {
      cb(0);
      return 1;
    });
    vi.stubGlobal("cancelAnimationFrame", () => {});

    await act(async () => {
      root.render(
        <DemoPage
          width={700}
          chapters={[
            { id: "one", title: "One" },
            { id: "two", title: "Two" },
            { id: "three", title: "Three" },
            { id: "four", title: "Four" },
          ]}
        />,
      );
    });

    const scroller = host.querySelector<HTMLElement>('[data-testid="scroller"]')!;
    const scrollerScrollToSpy = vi.fn();
    scroller.scrollTo = scrollerScrollToSpy;

    const strip = host.querySelector<HTMLDivElement>('[data-settings-toc="pills"] > div')!;
    const stripScrollToSpy = vi.fn((arg?: ScrollToOptions | number, _y?: number) => {
      if (typeof arg === "object" && arg && typeof arg.left === "number") strip.scrollLeft = arg.left;
    });
    strip.scrollTo = stripScrollToSpy;
    strip.scrollLeft = 0;
    setHorizontalRect(strip, 20, 200); // visible x: [20, 220]

    const pills = [...host.querySelectorAll<HTMLButtonElement>('[data-settings-toc="pills"] button')];
    const pillScrollSpy = vi.fn();
    for (const pill of pills) pill.scrollIntoView = pillScrollSpy;

    const [one, two, three, four] = [...host.querySelectorAll("[data-settings-chapter]")];

    // Case 1: active pill is already fully inside the strip -> no-op, never touches outer scroller or scrollIntoView.
    setHorizontalRect(pills[1], 80, 90); // [80, 170] inside [20, 220]
    scroller.scrollTop = 420;
    setRectTop(one, -400);
    setRectTop(two, 40);
    setRectTop(three, 480);
    setRectTop(four, 960);

    await act(async () => scroller.dispatchEvent(new Event("scroll")));
    expect(pills[1].getAttribute("aria-current")).toBe("location");
    expect(pillScrollSpy).not.toHaveBeenCalled();
    expect(stripScrollToSpy).not.toHaveBeenCalled();
    expect(scrollerScrollToSpy).not.toHaveBeenCalled();
    expect(scroller.scrollTop).toBe(420);

    // Case 2: active pill overflows the right edge of the strip -> scroll strip right to nearest edge.
    setHorizontalRect(pills[2], 190, 90); // [190, 280], overflows right edge 220 by 60px
    scroller.scrollTop = 900;
    setRectTop(one, -880);
    setRectTop(two, -440);
    setRectTop(three, 40);
    setRectTop(four, 520);

    await act(async () => scroller.dispatchEvent(new Event("scroll")));
    expect(pills[2].getAttribute("aria-current")).toBe("location");
    expect(pillScrollSpy).not.toHaveBeenCalled();
    expect(stripScrollToSpy).toHaveBeenCalledTimes(1);
    expect(stripScrollToSpy).toHaveBeenLastCalledWith({ left: 60, behavior: "smooth" });
    expect(scrollerScrollToSpy).not.toHaveBeenCalled();
    expect(scroller.scrollTop).toBe(900);

    // Case 3: active pill overflows the left edge of the strip -> scroll strip left to nearest edge, respecting reduced motion.
    motionState.reduced = true;
    strip.scrollLeft = 100;
    setHorizontalRect(pills[0], -15, 80); // [-15, 65], overflows left edge 20 by -35px -> left = 65
    scroller.scrollTop = 10;
    setRectTop(one, 10);
    setRectTop(two, 450);
    setRectTop(three, 930);
    setRectTop(four, 1410);

    await act(async () => scroller.dispatchEvent(new Event("scroll")));
    expect(pills[0].getAttribute("aria-current")).toBe("location");
    expect(pillScrollSpy).not.toHaveBeenCalled();
    expect(stripScrollToSpy).toHaveBeenCalledTimes(2);
    expect(stripScrollToSpy).toHaveBeenLastCalledWith({ left: 65, behavior: "auto" });
    expect(scrollerScrollToSpy).not.toHaveBeenCalled();
    expect(scroller.scrollTop).toBe(10);

    // Case 4: bottom-of-page fallback highlights the final chapter and falls back to scrollLeft when strip.scrollTo is unavailable.
    Reflect.deleteProperty(strip, "scrollTo");
    Object.defineProperty(strip, "scrollTo", { configurable: true, value: undefined });
    strip.scrollLeft = 65;
    setHorizontalRect(pills[3], 210, 70); // [210, 280], overflows right edge 220 by 60px -> left = 125
    setScrollerGeometry(scroller, { width: 700, clientHeight: 600, scrollHeight: 2400, scrollTop: 1790 });
    await act(async () => scroller.dispatchEvent(new Event("scroll")));
    expect(pills[3].getAttribute("aria-current")).toBe("location");
    expect(pillScrollSpy).not.toHaveBeenCalled();
    expect(strip.scrollLeft).toBe(125);
    expect(scroller.scrollTop).toBe(1790);
  });

  it("localizes the TOC heading across en, zh-Hans, and ja", async () => {
    const expected: Record<string, string> = {
      en: "On this page",
      "zh-Hans": "本页目录",
      ja: "このページ",
    };
    for (const [lang, label] of Object.entries(expected)) {
      await initI18n(lang);
      await act(async () => {
        root.render(
          <DemoPage
            width={1200}
            chapters={[
              { id: "a", title: "A" },
              { id: "b", title: "B" },
              { id: "c", title: "C" },
            ]}
          />,
        );
      });
      const rail = host.querySelector('[data-settings-toc="rail"]')!;
      expect(rail.getAttribute("aria-label")).toBe(label);
      expect(rail.textContent).toContain(label);
    }
  });
});

describe("SettingsToc integration with real Settings pages", () => {
  const json = (body: unknown) => new Response(JSON.stringify(body), { headers: { "Content-Type": "application/json" } });

  it("renders all 6 chapters in AssistantSettings while preserving existing data-settings-group anchors", async () => {
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL) => {
      const path = new URL(String(input), "http://hub.example.com").pathname;
      if (path === "/api/v1/assistant") {
        return Promise.resolve(json({
          manager: "assistant",
          default_permission_mode: "default",
          readonly_mode: "sandbox",
          main_tasks_quiet: true,
          main_background_folded: true,
          fold_routine_relay_replies: false,
          recent_task_chats: false,
          next_suggestions: false,
          start_requested_tasks: true,
          task_workspace_preference: "prefer-existing",
          agent_tasks: false,
          approval_mirror_main: true,
          owner_reply_approval: false,
          persistent_owner_action_cards: false,
          owner_reply_approval_phrases: ["approve"],
          meeting_attendance_default: "off",
          recording_audio_days: 30,
          recording_text_days: 0,
          minutes_days: 0,
          memory_extension_standing_bytes: 4096,
          memory_dreaming: false,
          task_lessons: false,
          claude_interactive: false,
          cwd: "~/.persona/assistant",
        }));
      }
      if (path === "/api/v1/assistant/tasks") return Promise.resolve(json({ tasks: [] }));
      if (path === "/api/v1/assistant/memory") return Promise.resolve(json({ files: [] }));
      if (path === "/api/v1/assistant/skills") return Promise.resolve(json({ skills: [] }));
      if (path === "/api/v1/assistant/direction-notes") return Promise.resolve(json({ notes: [] }));
      if (path === "/api/v1/assistant/task-trust") return Promise.resolve(json({ entries: [] }));
      if (path === "/api/v1/assistant/outbound") return Promise.resolve(json({ policies: [] }));
      if (path === "/api/v1/assistant/standing-authorizations") return Promise.resolve(json({ authorizations: [] }));
      if (path === "/api/v1/assistant/repositories") return Promise.resolve(json({ repositories: [] }));
      return Promise.resolve(json({}));
    }));

    function AssistantHost() {
      const scrollerRef = useRef<HTMLDivElement>(null);
      return (
        <div
          ref={(el) => {
            scrollerRef.current = el;
            if (el) setScrollerGeometry(el, { width: 1200, clientHeight: 800, scrollHeight: 4000 });
          }}
        >
          <SettingsTocLayout scrollerRef={scrollerRef}>
            <AssistantSettings bare manager="assistant" />
          </SettingsTocLayout>
        </div>
      );
    }

    await act(async () => root.render(<AssistantHost />));
    await flush();

    const chapterIds = [...host.querySelectorAll<HTMLElement>("[data-settings-chapter]")].map((el) => el.dataset.settingsChapter);
    expect(chapterIds).toEqual([
      "proactive",
      "tasks-agents",
      "models-permissions",
      "outbound-auth",
      "meetings-recordings",
      "memory-repos",
    ]);

    const tocButtons = [...host.querySelectorAll<HTMLButtonElement>('[data-settings-toc="rail"] button')];
    expect(tocButtons.map((b) => b.textContent)).toEqual([
      t("settings-toc.assistant_proactive"),
      t("settings-toc.assistant_tasks_agents"),
      t("settings-toc.assistant_models_permissions"),
      t("settings-toc.assistant_outbound_auth"),
      t("settings-toc.assistant_meetings_recordings"),
      t("settings-toc.assistant_memory_repos"),
    ]);

    // Every existing Group and Row anchor remains present for Settings search & deep links.
    for (const anchor of [
      "background-folded",
      "relay-replies",
      "recent-task-chats",
      "next-suggestions",
      "dispatch-tasks",
      "agents",
      "approval-routing",
      "owner-reply-approval",
      "meetings",
      "recordings",
      "knows",
      "memory-dreaming",
      "standing-memory",
      "task-lessons",
      "runs-on",
      "advanced-automation",
    ]) {
      expect(host.querySelector(`[data-settings-group="${anchor}"]`), `missing group anchor ${anchor}`).not.toBeNull();
    }
    for (const rowAnchor of ["routines", "quiet-tasks", "start-requested", "default-permissions", "readonly-mode"]) {
      expect(host.querySelector(`[data-settings-row="${rowAnchor}"]`), `missing row anchor ${rowAnchor}`).not.toBeNull();
    }
  });

  it("registers conditional HubSettings chapters only when mounted (web-dev backup & history)", async () => {
    let source: "release" | "web-dev" = "release";
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL) => {
      const path = new URL(String(input), "http://hub.example.com").pathname;
      if (path === "/api/v1/hub/update") {
        return Promise.resolve(json({
          version: "1.0.0",
          channel: "release",
          source,
          state: "idle",
          can_update: true,
          auto: false,
          development: source === "web-dev" ? { configured: true, branch: "main", backup_default_directory: "/tmp/backups", backup_retain: 3 } : undefined,
        }));
      }
      if (path === "/api/v1/hub/update/history") {
        return Promise.resolve(json({
          history: [{ from_version: "0.9.0", to_version: "1.0.0", to_build: 2, started: "2026-11-28T10:00:00Z", result: "updated", auto: false }],
        }));
      }
      if (path === "/api/v1/hub/update/backups") return Promise.resolve(json({ backups: [] }));
      if (path === "/api/v1/extensions/market/settings") return Promise.resolve(json({ registry_mirror: "", catalog_mirror: "" }));
      return Promise.resolve(json({}));
    }));

    function HubHost({ id }: { id: string }) {
      const scrollerRef = useRef<HTMLDivElement>(null);
      return (
        <div
          key={id}
          ref={(el) => {
            scrollerRef.current = el;
            if (el) setScrollerGeometry(el, { width: 1200, clientHeight: 800, scrollHeight: 2400 });
          }}
        >
          <SettingsTocLayout scrollerRef={scrollerRef}>
            <HubSettings onOpenRecovery={() => {}} />
          </SettingsTocLayout>
        </div>
      );
    }

    await act(async () => root.render(<HubHost id="release" />));
    await flush();
    expect([...host.querySelectorAll<HTMLElement>("[data-settings-chapter]")].map((el) => el.dataset.settingsChapter)).toEqual([
      "hub-updates",
      "hub-history",
      "hub-recovery-mirrors",
    ]);
    expect(host.querySelector('[data-settings-toc="rail"]')).not.toBeNull();

    source = "web-dev";
    await act(async () => root.render(<HubHost id="web-dev" />));
    await flush();
    expect([...host.querySelectorAll<HTMLElement>("[data-settings-chapter]")].map((el) => el.dataset.settingsChapter)).toEqual([
      "hub-updates",
      "hub-dev-backup",
      "hub-history",
      "hub-recovery-mirrors",
    ]);
  });

  // A desktop's Settings is one long page (SettingsOverview.tsx): its table of contents is the sidebar, which lists the
  // chapters of the section being read under its category, and the right of the page explains a setting instead.
  it("lists a long section's chapters under its category in the sidebar (general, appearance, agents), none for paged or short ones (models, avatar, advanced)", async () => {
    vi.stubGlobal("fetch", vi.fn((input: RequestInfo | URL) => {
      const path = new URL(String(input), "http://hub.example.com").pathname;
      if (path.startsWith("/api/v1/model-config/")) {
        return Promise.resolve(json({ purpose: { id: "translate", name: "Translation", effective: {} }, providers: [] }));
      }
      return Promise.resolve(json({ launchers: [], sync: [], purposes: [], providers: [], runtimes: [], channels: [], accounts: [], managers: [] }));
    }));

    const mountTab = async (tab: string, width: number) => {
      history.replaceState(null, "", `/settings?tab=${tab}`);
      await act(async () => root.render(<Settings key={tab} onToggleSidebar={() => {}} />));
      await flush();
      const region = host.querySelector<HTMLElement>('[role="region"]')!;
      await act(async () => triggerResize(region, width));
      await flush();
    };
    const listed = () => [...host.querySelectorAll<HTMLButtonElement>("[data-settings-nav-chapters] button")].map((b) => b.textContent);
    const chapterIds = () => [...host.querySelectorAll<HTMLElement>("[data-settings-chapter]")].map((el) => el.dataset.settingsChapter);
    const titles = () => [...host.querySelectorAll<HTMLElement>("[data-settings-chapter]")].map((el) => el.dataset.settingsChapterTitle);

    await mountTab("general", 1200);
    expect(chapterIds()).toEqual(["general-basics", "general-features", "general-agents", "general-hub-about"]);
    expect(listed()).toEqual(titles());
    expect(host.querySelector('[data-settings-nav-chapters] [aria-current="location"]')).not.toBeNull();
    expect(host.querySelector("[data-settings-toc]")).toBeNull();
    expect(host.querySelector('[data-settings-group="about-persona"]')).not.toBeNull();
    // a chapter of the sidebar brings its chapter to the top of the page
    const scroll = vi.fn();
    const features = host.querySelector<HTMLElement>('[data-settings-chapter="general-features"]')!;
    features.scrollIntoView = scroll;
    await act(async () => host.querySelectorAll<HTMLButtonElement>("[data-settings-nav-chapters] button")[1].click());
    expect(scroll).toHaveBeenCalledWith(expect.objectContaining({ block: "start" }));
    expect(host.querySelector('[data-settings-nav-chapters] [aria-current="location"]')?.textContent).toBe(titles()[1]);

    await mountTab("appearance", 1200);
    expect(chapterIds()).toEqual(["appearance-theme", "appearance-typography", "appearance-icons-nav", "appearance-turn-loading"]);
    expect(listed()).toEqual(titles());

    // Models is pages, not one long scroll (#18378, ModelsSettings.test.tsx): its page control is its outline, so it
    // has no chapters. A hub that has not announced pools opens on the providers, and their #settings-* anchors stay.
    await mountTab("models", 1200);
    expect(host.querySelector("[data-models-page]")?.getAttribute("data-models-page")).toBe("connections");
    expect(host.querySelectorAll("[data-settings-chapter]")).toHaveLength(0);
    for (const id of ["settings-providers", "settings-execution-channels"]) {
      expect(document.getElementById(id), `missing #${id}`).not.toBeNull();
    }
    expect(host.querySelector("[data-settings-nav-chapters]")).toBeNull();

    // Agents (7 chapters: Display & filters + Agent Masks & Managed Skills + 5 agent runtimes) -> preserves #settings-claude etc.
    await mountTab("agents", 1200);
    expect(chapterIds()).toEqual(["agents-general", "agents-masks", "agent-claude", "agent-codex", "agent-agy", "agent-omp", "agent-grok"]);
    expect(document.getElementById("settings-claude")).not.toBeNull();
    expect(listed()).toEqual(titles());

    // Short pages (Avatar, Advanced) -> no chapters listed.
    await mountTab("avatar", 1200);
    expect(host.querySelector("[data-settings-nav-chapters]")).toBeNull();

    await mountTab("advanced", 1200);
    expect(host.querySelector("[data-settings-nav-chapters]")).toBeNull();
  });
});
