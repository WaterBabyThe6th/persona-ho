// Agent 目录树（/agents/tree）右侧嵌入的实时会话面板。
// 在 AgentTree 内部懒加载并直接复用 ChatView，确保不增加 FIRST_SCREEN_BUDGET 首屏体积。
import { PageBoundary } from "./PageBoundary";
import { ChatView } from "./chat/ChatView";

export interface AgentTreeSessionPaneProps {
  mid: string;
  sid: string;
  assistant: boolean;
  manager?: string;
}

export function AgentTreeSessionPane({ mid, sid, assistant, manager }: AgentTreeSessionPaneProps) {
  const sessionKey = `${mid}/${sid}`;
  return (
    <div className="at-session-pane" data-testid="tree-detail-session" data-session-key={sessionKey}>
      <PageBoundary page={`agent-tree:${sessionKey}`}>
        <ChatView
          key={sessionKey}
          mid={mid}
          sid={sid}
          assistant={assistant}
          assistantManager={assistant ? manager : undefined}
          embedded
        />
      </PageBoundary>
    </div>
  );
}
