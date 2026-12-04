import { AgentsAdd } from "./agents/AgentsAdd";
// The phone's "Agents" page (`/agents`, #1996): the sidebar's Agents block filling the page, next to the assistant in the top bar's
// switch. Its top bar has ChatView's side slots (sidebar on the left, "New agent" on the right), so switching pages leaves
// the buttons in place. A wide screen opens it too, as a page titled Agents (no switch there). Bots, Search chats (⌘K)
// and New agent sit at the right; the list has no search field of its own, and the sidebar's search box is in the drawer here (#6589).
import { HiddenAgentSessions } from "./HiddenAgentSessions";
import { IconButton, Button } from "../ui/atoms";
import { Icon } from "../ui/icons";
import { ShellHeaderSlots } from "./ShellSwitch";
import { AgentsList } from "./Sidebar";
import { t } from "../i18n";
import { href, navigate, onLinkClick } from "../lib/router";
import type { Route } from "../lib/router";
import { openPalette } from "../lib/palette";
import type { WorkspaceTreeActions } from "./SidebarTree";

export function AgentsPage({ route, onToggleSidebar, onNewAgent, workspaceActions }: { route: Route; onToggleSidebar: () => void; onNewAgent: () => void; workspaceActions?: WorkspaceTreeActions }) {
  return (
    <div className="flex h-full min-w-0 flex-col">
      <header className="flex h-14 shrink-0 items-center gap-2 border-b border-line bg-page/85 px-3 backdrop-blur-md sm:px-4">
        <h1 className="hidden min-w-0 flex-1 truncate text-[14px] font-semibold text-ink lg:block">{t("agentspage.title")}</h1>
        <ShellHeaderSlots page="agents" onToggleSidebar={onToggleSidebar} endWide end={<>
          <div className="flex h-7 items-center gap-0.5 rounded-full bg-inset p-0.5 shadow-hairline" data-testid="agents-view-switch">
            <a href={href({ name: "agent-list" })} onClick={(e) => e.preventDefault()} aria-current="page" aria-label={t("agentspage.view_list")} className="flex h-6 items-center gap-1 whitespace-nowrap rounded-full bg-surface px-2 text-xs font-medium text-ink shadow-btn">
              <Icon name="list" size={13} /><span className="max-sm:hidden">{t("agentspage.view_list")}</span>
            </a>
            <a href={href({ name: "agent-tree" })} onClick={(e) => onLinkClick(e, { name: "agent-tree" })} aria-label={t("agentspage.view_tree")} className="flex h-6 items-center gap-1 whitespace-nowrap rounded-full px-2 text-xs text-ink-2 transition-colors hover:text-ink">
              <Icon name="branch" size={13} /><span className="max-sm:hidden">{t("agentspage.view_tree")}</span>
            </a>
          </div>
          <Button tone="quiet" icon="chat" onClick={() => navigate({ name: "agents" })}>{t("sidebar.personal_agents")}</Button>
          <IconButton icon="search" label={t("sidebar.search_sessions")} onClick={() => openPalette("jump")} />
          <AgentsAdd header onNewAgent={onNewAgent} />
        </>} />
      </header>
      <div className="flex min-h-0 flex-1 flex-col">
        <HiddenAgentSessions />
        <div className="min-h-0 flex-1"><AgentsList route={route} onNewAgent={onNewAgent} workspaceActions={workspaceActions} /></div>
      </div>
    </div>
  );
}
