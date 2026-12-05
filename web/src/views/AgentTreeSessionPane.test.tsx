// @vitest-environment jsdom
import { act } from "react";
import { createRoot, type Root } from "react-dom/client";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";

const mockChatView = vi.fn();

vi.mock("./chat/ChatView", () => ({
  ChatView: (props: Record<string, unknown>) => {
    mockChatView(props);
    return <div data-testid="mock-chat-view" data-mid={String(props.mid)} data-sid={String(props.sid)} />;
  },
}));

import { AgentTreeSessionPane } from "./AgentTreeSessionPane";

(globalThis as { IS_REACT_ACT_ENVIRONMENT?: boolean }).IS_REACT_ACT_ENVIRONMENT = true;

describe("AgentTreeSessionPane", () => {
  let host: HTMLDivElement;
  let root: Root;

  beforeEach(() => {
    mockChatView.mockReset();
    host = document.createElement("div");
    document.body.append(host);
    root = createRoot(host);
  });

  afterEach(() => {
    act(() => root.unmount());
    host.remove();
  });

  it("mounts embedded ChatView for an agent session and remounts cleanly when switching nodes", () => {
    act(() => {
      root.render(<AgentTreeSessionPane mid="m1" sid="s-agent-1" assistant={false} manager="mgr-1" />);
    });

    const pane = host.querySelector<HTMLElement>('[data-testid="tree-detail-session"]')!;
    expect(pane.getAttribute("data-session-key")).toBe("m1/s-agent-1");
    expect(mockChatView).toHaveBeenLastCalledWith(
      expect.objectContaining({
        mid: "m1",
        sid: "s-agent-1",
        assistant: false,
        assistantManager: undefined,
        embedded: true,
      }),
    );

    act(() => {
      root.render(<AgentTreeSessionPane mid="hub-1" sid="c-conv-1" assistant={true} manager="mgr-1" />);
    });

    expect(pane.getAttribute("data-session-key")).toBe("hub-1/c-conv-1");
    expect(mockChatView).toHaveBeenLastCalledWith(
      expect.objectContaining({
        mid: "hub-1",
        sid: "c-conv-1",
        assistant: true,
        assistantManager: "mgr-1",
        embedded: true,
      }),
    );
  });
});
