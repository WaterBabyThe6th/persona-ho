import { pendingPlanCounts } from "../lib/pending-plan-counts";
import { loadFeed, useFeed } from "../lib/feed";
import { chooseAgentRowStyle, chooseAgentSort, useAgentRowStyle, type AgentRowStyle, shareGrouping, useAgentSort, useAgentsDisplay, useAgentsDisplayEditable, useBotmuxHidden, useBotmuxShown, useHideAgentIntroducedUnread, useHubGrouping, type AgentSort, type AgentsDisplay } from "../lib/agents-display";
import { useBotmuxMode } from "../lib/botmux-mode";
import { activityOrder, priorityOrder, priorityTrees, useActivityDates, useActivityRanks } from "../lib/agent-sort";
import { useSpaceOrder } from "../lib/space-order";
import { arrangePageList, SidebarPageList } from "./SidebarPageList";
import { keepAgentsSnapshot, useAgentsSnapshot, type AgentsSnapshot } from "../lib/agents-snapshot";
import { useSidebarEngaged } from "../lib/sidebar-engaged";
import { setChatList, useChatList } from "../lib/agent-chat-list";
import { SectionAdd } from "./SectionAdd";
import { AgentsAdd } from "./agents/AgentsAdd";
import { isSidebarAgent } from "../lib/sidebar-agent";
import { launchDisplayEngine } from "../lib/new-agent";
import { storedValue, storeValue } from "../lib/compatibility";
// Beautiful UI's Sidebar Nav: workspace row, quick search, sections, one gliding highlight. Persona's main conversation
// is the first entry (the app opens on the assistant); a new conversation and a new agent are the "+" of their sections (#1239).
import { Fragment, lazy, memo, Suspense, useCallback, useEffect, useLayoutEffect, useMemo, useRef, useState, useSyncExternalStore } from "react";
import { t } from "../i18n";
import { NARROW, useMedia } from "../lib/viewport";
import { AGENT_FILTERS, agentFilter, applyFilter, arrangeSpaces, extendKept, filterCounts, isAgentIntroduced, isBotmux, isSpaceMuted, matchesFilter, matchingKeys, removeKept, shownFilters, unreadOf, withoutBotmux, type AgentFilter, type FilterCounts } from "../lib/agent-filter";
import { applyDimensionFilters, buildAgentFacets, DEFAULT_DIMENSION_FILTERS, hasActiveDimensionFilters, type AgentDimensionFilters, type AgentFacetCounts } from "../lib/agent-chatlist-filter";
import { pagedFilterOf, setAgentListFilters, useAgentListFilters } from "../lib/agent-list-filters";
import { activeFilterCount, AgentChatListRow, AgentFilterChips, agentFilterItem, agentFilterLit, AgentFilterMenuHost, type AgentFilterMenuControl, useAgentFilterMenu } from "./agents/AgentChatListControls";
import { agentGrouping, AGENT_GROUPINGS, HIGHLIGHTS_GROUPING, type AgentGrouping, type OrdinaryAgentGrouping, buildAgentGroups, buildSpaces, heldPlace, hostsOf, isHeldSeen, isQuiet, needsSeenOf, sessionHost, splitAgentSessions, type AgentGroup, type Space } from "../lib/agent-groups";
import { onCredentialChange } from "../lib/api";
import { isMuted } from "../lib/session-actions";
import { engineName } from "../lib/engine-names";
import { heldOrderFor, holdNotedSeen, noteShownUnseen, releaseAllSeen, releaseSeen, useSeenVisit } from "../lib/seen-rows";
import { reportBoundary } from "../lib/error-reports";
import { isChunkError, reloadForStaleChunk, reloadPage } from "./PageBoundary";
import { useWorkspaceCatalog } from "../lib/workspace-catalog";
import { keyedRefs } from "../lib/keyed-refs";
import { buildMachineTree, machineSessionOrder, machineSessionPresentation } from "../lib/herdr-tree";
import { selectSidebarMachines } from "../lib/sidebar-machines";
import { machineWithHub } from "../lib/mesh";
import { backgroundWaiting, baseName, sessionTitle, stateOf, tabLabel } from "../lib/format";
import { cardState } from "../lib/card-focus";
import { agentKey, isSpacePinned, pinnedSessions } from "../lib/pins";
import { firstAndCurrent } from "../lib/persona-nav";
import { recentConversations } from "../lib/conversation-origins";
import { groupConversationsByPinnedTags } from "../lib/conversation-tag-groups";
import { isBackgroundSupervisor } from "../lib/background-supervisor";
import { useRecentCount } from "../lib/sidebar-recent";
import { useTagGroupFolds } from "../lib/use-tag-group-folds";
import { countsLabel, directionExternal, directionHint, directionLabel, useDirectionNames, useLeaderCounts, userCheckLabel, visibleSectionCounts } from "../lib/direction-names";
import { resolveSidebarDirections, sidebarConversations, SidebarDirectionsSection, type SidebarDirectionEntry } from "./SidebarDirections";
import { conversationPage } from "../lib/conversation-page";
import { href, navigate, onLinkClick, showsSession, type Route } from "../lib/router";
import { useScrollMemory } from "../lib/scroll-memory";
import { boundedCounts, retryFullAgentSessions, useAgentSessions, useFullAgentSessions } from "../lib/sessions";
import type { FoldedCounts } from "../lib/folded-counts";
import { heldAsWorking, rowCards } from "../lib/supervisor-held";
import { isInFlightLaunch } from "../lib/launch-handoff";
import { getState, refresh, refreshTodos, useHubUnreachable, useStore } from "../lib/store";
import { SESSIONS_SIDE_FOLD_FEATURE } from "../lib/side-fold";
import { conversationTitle } from "./assistant/conversations";
import { holdArrangeDown, preloadHoldArrange } from "./assistant/hold-arrange-trigger";
import { useShownManager } from "../lib/manager-choice";
import { agentGroupLabel, agentTreeState, buildTodoTree, shareTree, worstTreeState, type TodoTree } from "../lib/todo-tree";
import { openTodoFromTag, sortTodos, TODO_STATUS_INFO, TODO_TONE_CLASS, type TodoStatus } from "../lib/todos";
import type { Machine, Session } from "../lib/types";
import { Collapse, cx, EASE, Menu, sidebarFoldMotion, useMenu, useNow, type MenuItem } from "../ui/atoms";
import { StateTally, StatusMark } from "../ui/StatusMark";
import { Icon, type IconName } from "../ui/icons";
import { HubNoticeLine as HubNoticeLineContent } from "./agents/HubNoticeRow";
import { DeleteSessionDialog, RenameDialog, RenameSpaceDialog } from "./chat/SessionDialogs";
import { AGENT_ARCHIVES_FEATURE } from "../lib/agent-archives";
import { AgentRowMenu, MarkSeenDialog as MarkSeenDialogContent, NodeMenu, SpaceMenu } from "./AgentMenus";
import { SPACE_CLOSE_FEATURE } from "../lib/close-space-request";
import type { MenuNode } from "../lib/node-actions";
import type { MenuAt } from "../ui/menu-model";
import { useSidebarTerminals } from "../lib/sidebar-terminals";
import { usePanes } from "../lib/terminal-panes";
import { buildTerminalTree, filterTerminalTree, shellsOnly, type TermSpace } from "../lib/terminals";
import type { LinkTargetSpace } from "./LinkTodoDialog";
import { lazyDialog } from "./LazyOverlay";
import { lazyPage, type LazyPageComponent } from "../lib/lazy-page";
import { SegmentedTrack } from "../ui/Segmented";
import { FoldScope, useFolded } from "../lib/use-folded";
import { clipsOverflow, glideBox, glideStyle, sameBox, type GlideBox, type Span } from "../lib/glide";
import { AGENTS_FOLD, onGrouping, pagedAgentList, PREVIOUS_GROUPING_KEY, sidebarScrollHeld } from "../lib/sidebar-api";
import { jumpHint, useBindings } from "../lib/shortcuts";
import { markAllSeenLabel, stateCount } from "../lib/state-labels";
import { PagedSessionList, type PagedQuickFilters } from "./agents/PagedSessionList";
import type { HeldSeenGroups } from "./agents/GroupedSessions";
import { ListError } from "../ui/ListError";
import { SESSION_LIST_STYLE } from "../ui/list-metrics";
import { RUNTIME_AGENTS_PATH, supportsPagedAgents, runtimeActiveAt, runtimeAgents, runtimeIdentity, runtimeNeedsYou, runtimeOrder, runtimeParentIdentity, runtimePlace, runtimeRemoval } from "../lib/runtime-list";
import { heldGroupForSession, JUST_FINISHED_KEY, SESSIONS_AGENT_INTRODUCED_FEATURE, SESSIONS_CATALOG_FEATURE, SESSIONS_JUST_FINISHED_FEATURE, SESSIONS_QUICK_FILTERS_FEATURE, SESSIONS_TODO_FEATURE, type GroupDimension, type TodoNames } from "../lib/session-groups";
const AgentIntroducedUnreadControl = lazy(() => import("./agents/AgentIntroducedUnreadControl"));
import { filterQuery, SESSIONS_LIST_FEATURE, type ListCounts, type ListFilters } from "../lib/session-list";
import { followHinted } from "../lib/hinted-read";
import { heldCounts } from "../lib/seen-outbox";
import { heldSidesOf, useHeldVersion } from "../lib/use-child-sessions";
import { NoComputers, useAddComputer } from "./machines/AddComputerEntry";
import { BADGE_CLASS, DOT_CLASS, type GoFn, GroupCount, HISTORY_ICON, holdsRow, morePagesLabel, morePagesMenu, type NavPage, type NodeMenuFn, pageIconStyle, pageLabel, type RegFn, rowKey, type RowMenuFn, Section, SidebarGroup, useActiveKey, useGo, useGroupFoldItem, useNavPages } from "./SidebarParts";
import { NavPageIcon } from "./extensions/NavPageIcon";
import { InGroupFill, InSidebarRoot, NavRow, PersonalAgents, PersonaRow, SessionRow, SubHeading, unreadShown } from "./SidebarRows";
import { SnapshotMenu, SnapshotNote } from "./SidebarSnapshot";
import { GROUP_FILL, groupFill } from "./SidebarTree";
import { GroupBranch, LooseSection, MachineSection, RepoMachineSection, SessionTally, ShellSpaceSection, type SpaceMenuFn, type WorkspaceTreeActions, SpaceSection, TodoTreeView } from "./SidebarTree";
import { CollapseButton, PagesTally } from "./SidebarRail";
import type { PageSection } from "../lib/sidebar-pages";
import { WindowedRows } from "./WindowedRows";
import { scoped, useScope, useScoped, useScopedInteractions, useScopedMachines, useScopedTodos } from "../lib/current-assistant";
import { useTodoRead } from "../lib/todo-owner-needs";
import { AssistantSwitcher } from "./AssistantSwitcher";
import { sidebarPending } from "./sidebar-pending";
import { usePendingWorkSessions } from "./sidebar-pending-sessions";
import { useMainWaiting } from "./assistant/use-main-waiting";
import { ShellLive } from "../core/ShellSlots";
// Declared in the files split out of this one; re-exported so the files that import them from here stay as they are.
export { useNavPages, type NavPage } from "./SidebarParts";
export { AgentRow, PersonaRow, SessionRow, ShellRow } from "./SidebarRows";
export { SidebarRail } from "./SidebarRail";

// The "herdr isn't running" rows (#1916) draw nothing until a computer's herdr is read as stopped, so their code, its
// polling and their words are off the first screen and load with the sidebar's first render (#14339). Drawn only once
// the chunk is in, never suspending: a Suspense here would hold the sidebar's other updates (a navigation) while it
// loads. A chunk that will not load is reported, and the next mount asks again.
const HerdrNoticesContent = lazyPage(() => import("./agents/HerdrNotices").then((m) => m.HerdrNotices));
const SidebarSpacesLazy = lazy(() => import("./SidebarSpaces").then((m) => ({ default: m.SidebarSpaces })));
/** A lazy part of the sidebar drawn only once its chunk is in, never suspending (see HerdrNotices above). */
function drawnWhenIn(Content: LazyPageComponent<object>, report: string) {
  return memo(function DrawnWhenIn() {
    const [ready, setReady] = useState(Content.ready);
    useEffect(() => {
      if (ready) return;
      let live = true;
      Content.preload().then(
        () => live && setReady(true),
        (error: unknown) => reportBoundary(error, report, isChunkError(error)),
      );
      return () => {
        live = false;
      };
    }, [ready]);
    return ready ? <Content /> : null;
  });
}
export const HerdrNotices = drawnWhenIn(HerdrNoticesContent, "herdr_notices");

// Skip parent pushes with unchanged props; each leaf still receives its own state and subscription updates.
const HubNoticeLine = memo(HubNoticeLineContent);
// The usage card (#2432) draws nothing until a reading is in, so its code waits off the first screen too (#20767).
const SidebarUsage = drawnWhenIn(lazyPage(() => import("./UsageBars").then((m) => m.SidebarUsage)), "sidebar_usage");
const LinkTodoDialog = memo(lazyDialog(() => import("./LinkTodoDialog").then((m) => m.LinkTodoDialog)));
// All Persona chats as a panel beside the sidebar, from its own chunk on the first open
const AllChatsPopover = lazyDialog(() => import("./assistant/AllChatsPopover").then((m) => m.AllChatsPopover));
const BotmuxModeChip = lazy(() => import("./BotmuxModeChip"));
const PinnedQuickChip = lazy(() => import("./agents/PinnedQuickChip"));
/** The pinned Agents a press away, on the Agents title row from the first pin on (its menu: agents/PinnedQuickChip.tsx,
 *  loaded off the first screen). */
function PinnedAgentsButton({ onNavigate }: { onNavigate?: () => void }) {
  const hasPinned = useStore((s) => (s.pins?.sessions.length ?? 0) > 0);
  return hasPinned ? <Suspense fallback={null}><PinnedQuickChip onNavigate={onNavigate} className={PIN_BUTTON} countClassName={TITLE_COUNT} /></Suspense> : null;
}
function AgentTreeButton({ active, go }: { active: boolean; go: GoFn }) {
  const label = t("agentspage.view_tree");
  return (
    <a href={href({ name: "agent-tree" })} onClick={go({ name: "agent-tree" })} title={label} aria-label={label} aria-current={active ? "page" : undefined} data-testid="agents-tree-entry" className={cx(PIN_BUTTON, active ? "bg-hover text-ink" : "text-ink-3")}>
      <Icon name="branch" size={12} stroke={2} />
    </a>
  );
}
// Menus and edit controls load on intent; the ordinary sidebar keeps its first-screen budget (#12017).
const ConversationRowMenu = lazy(() => import("./ConversationRowMenu"));
const SidebarTagGroups = lazy(() => import("./SidebarTagGroups"));
const SidebarTagGroupsEditor = lazy(() => import("./assistant/SidebarTagGroupsEditor"));
const ClearSeenButton = lazy(() => import("./agents/ClearSeenButton"));
const MarkSeenDialog = memo(MarkSeenDialogContent);

/** Releases held seen rows when the computer filter or assistant scope changes (#12585). */
function useReleaseSeenOnScope(machineKey: string, assistantId: string, onChange: (machineChanged: boolean) => void) {
  const prev = useRef({ machine: machineKey, assistant: assistantId });
  const cb = useRef(onChange);
  cb.current = onChange;
  useEffect(() => {
    const machineChanged = prev.current.machine !== machineKey;
    if (!machineChanged && prev.current.assistant === assistantId) return;
    prev.current = { machine: machineKey, assistant: assistantId };
    cb.current(machineChanged);
  }, [machineKey, assistantId]);
}

/** Brings `el` to the middle of its nearest scrolling ancestor when it is not fully in view (rows loading above it
 *  later still leave it on screen). Not `scrollIntoView`: that also scrolls the clipped (overflow-hidden) box of a
 *  Collapse that is still opening, and it stays scrolled. */
function reveal(el: HTMLElement): boolean {
  for (let p = el.parentElement; p; p = p.parentElement) {
    const o = getComputedStyle(p).overflowY;
    if (o !== "auto" && o !== "scroll") continue;
    const r = el.getBoundingClientRect(),
      b = p.getBoundingClientRect();
    // a row under the pinned Persona row (#5581) is not in view; that row itself always is
    const pinned = p.querySelector<HTMLElement>(":scope > [data-sidebar-sticky]");
    let top = pinned && !pinned.contains(el) ? pinned.getBoundingClientRect().bottom : b.top;
    for (let group = el.closest("[data-sidebar-group]"); group; group = group.parentElement?.closest("[data-sidebar-group]") ?? null) {
      const heading = group.querySelector<HTMLElement>(":scope > [data-sidebar-group-heading]");
      if (heading && !heading.contains(el)) top = Math.max(top, heading.getBoundingClientRect().bottom);
    }
    if (r.top >= top && r.bottom <= b.bottom) return false;
    p.scrollTop += r.top + r.height / 2 - (b.top + b.height / 2);
    return true;
  }
  return false;
}

/** The gliding highlight under a list of rows (Beautiful UI's Sidebar Nav): rows register under their keys, and a
 *  hovered non-active row gets the box; the open row owns CURRENT_ROW, so the box fades out instead of overlapping it
 *  when the pointer leaves or lands on the active row. When `track` (the scroller) is provided, the box mounts inside
 *  it and scrolls natively on the compositor without scroll-listener wobble. */
function useGlide(activeKey: string) {
  const nav = useRef<HTMLDivElement>(null);
  const track = useRef<HTMLDivElement>(null);
  const rows = useRef(new Map<string, HTMLElement>());
  const lastKey = useRef<string | null>(null);
  const following = useRef(false);
  const hovered = useRef<string | null>(null);
  const [box] = useState(glideStore);
  const active = useRef(activeKey);
  active.current = activeKey;
  const sizes = useRef<ResizeObserver | null>(null);
  const measure = useRef(() => {});
  measure.current = () => {
    const host = track.current ?? nav.current;
    const k = hovered.current;
    const el = k && k !== active.current ? rows.current.get(k) : undefined;
    let next: GlideBox | null = null;
    if (host && el?.isConnected && host.contains(el)) {
      const clips: Span[] = [];
      for (let p = el.parentElement; p && p !== host; p = p.parentElement) if (clipsOverflow(getComputedStyle(p).overflowY)) clips.push(p.getBoundingClientRect());
      next = glideBox(el.getBoundingClientRect(), clips, host.getBoundingClientRect(), host.scrollTop);
    }
    // only a real move updates; snap into position when revealing from hidden instead of sliding from a stale row
    box.set((b) => (next ? (b.on && sameBox(b.at, next) ? b : { at: next, on: true, snap: !b.on }) : b.on ? { at: b.at, on: false } : b));
  };
  useEffect(() => {
    const n = nav.current;
    if (!n) return;
    const stop = () => (following.current = false);
    const events = ["wheel", "touchstart", "pointerdown", "keydown"] as const;
    for (const e of events) n.addEventListener(e, stop, { passive: true });
    // layout moves the list doesn't re-render for, measured once per frame however many come in it
    let frame = 0;
    const soon = () => {
      if (!frame) frame = requestAnimationFrame(() => ((frame = 0), measure.current()));
    };
    const ro = new ResizeObserver(soon);
    sizes.current = ro;
    // the list and its blocks (sections) change height as a group inside folds or opens, and as rows come and go;
    // the rows themselves are observed as they register (one growing moves the rest)
    const scroller = track.current;
    const watch = () => {
      ro.observe(n);
      for (const c of n.children) ro.observe(c);
      if (scroller) for (const c of scroller.children) ro.observe(c);
      for (const el of rows.current.values()) ro.observe(el);
    };
    watch();
    const mo = new MutationObserver(() => (ro.disconnect(), watch(), soon()));
    mo.observe(n, { childList: true });
    if (scroller) mo.observe(scroller, { childList: true });
    // a Collapse's transition ending (it may end without a size change, e.g. its opacity)
    n.addEventListener("transitionend", soon);
    return () => {
      events.forEach((e) => n.removeEventListener(e, stop));
      n.removeEventListener("transitionend", soon);
      mo.disconnect();
      ro.disconnect();
      sizes.current = null;
      cancelAnimationFrame(frame);
    };
  }, []);
  useLayoutEffect(() => {
    if (lastKey.current !== activeKey) {
      lastKey.current = activeKey;
      // a move from the pinned chip leaves the list's scroll alone (lib/sidebar-api.ts holdSidebarScroll)
      following.current = !sidebarScrollHeld(activeKey);
    }
    const open = following.current ? rows.current.get(activeKey) : undefined;
    // a group that opened for it is still growing, and the list can't scroll past its end yet: again once it has
    if (open?.offsetHeight && reveal(open)) setTimeout(() => following.current && open.isConnected && reveal(open), 350);
    // runs after every render (rows fold, lists change)
    measure.current();
  });
  // keyedRefs keeps a key's entry for the element that holds it (a folded tab's row and its hidden pane row may share a
  // key, #2320); on top, each row's size is watched while it is registered, so a row growing or folding away moves the
  // glide (#2476). The open row drawn after the list's own render (a group opening for it mounts its rows then, a long
  // group draws its part later, WindowedRows) is brought into view the frame after, as the render's would have.
  const [reg] = useState<RegFn>(() => {
    const keyed = keyedRefs(rows.current);
    let later = 0;
    const revealLater = () => {
      later = 0;
      const open = following.current ? rows.current.get(active.current) : undefined;
      if (open?.isConnected && open.offsetHeight && reveal(open)) setTimeout(() => following.current && open.isConnected && reveal(open), 350);
    };
    return (k: string) => {
      const set = keyed(k);
      let mine: HTMLElement | null = null;
      return (el: HTMLElement | null) => {
        if (mine && mine !== el) sizes.current?.unobserve(mine);
        set(el);
        mine = el;
        if (el) sizes.current?.observe(el);
        if (el && k === active.current && following.current && !later) later = requestAnimationFrame(revealLater);
      };
    };
  });
  // one function for the list's life: it moves the box straight away (as a render's layout effect did) and changes
  // nothing the rows or the list render from
  const [hover] = useState(() => (k: string | null) => {
    hovered.current = k;
    measure.current();
  });
  const highlight = <GlideHighlight box={box} />;
  return { nav, track, reg, hover, highlight };
}

/** Where the box is: `at` is the last place it was on show; a box that goes away (`on` false) fades out there;
 *  `snap` suppresses the transform slide when appearing directly from hidden. */
type GlideState = { at: GlideBox | null; on: boolean; snap?: boolean };

/** The box's place outside React state, so moving it re-renders only GlideHighlight. */
function glideStore() {
  let state: GlideState = { at: null, on: false };
  const subs = new Set<() => void>();
  return {
    get: () => state,
    set(f: (b: GlideState) => GlideState) {
      const next = f(state);
      if (next === state) return;
      state = next;
      subs.forEach((s) => s());
    },
    subscribe(s: () => void) {
      subs.add(s);
      return () => void subs.delete(s);
    },
  };
}

function GlideHighlight({ box }: { box: ReturnType<typeof glideStore> }) {
  // box.get is the server snapshot too: the shell views are also rendered to a string (shell-views.test)
  const { at, on, snap } = useSyncExternalStore(box.subscribe, box.get, box.get);
  return <span aria-hidden data-glide className="pointer-events-none absolute rounded-[7px] bg-hover" style={glideStyle(at, on, EASE, snap)} />;
}


const NO_CONVERSATIONS: Session[] = [];

/** A folded Persona chats or Recent heading's count of the chats it hides that are Unread (#13425): the Agents list's
 *  folded tally (StateTally), so the mark and its number read as they do there, spoken as chats. Nothing at 0. */
function UnreadTally({ n }: { n: number }) {
  return n > 0 ? <StateTally chats counts={{ needs_you: 0, working: 0, bg_waiting: 0, unread: n }} /> : null;
}

export function Sidebar({ route, onSearch, onNewAgent, onNavigate, workspaceActions, active = true, hideCollapse = false }: { route: Route; onSearch: () => void; onNewAgent: () => void; onNavigate?: () => void; workspaceActions?: WorkspaceTreeActions; active?: boolean; hideCollapse?: boolean }) {
  const bindings = useBindings();
  const searchHint = jumpHint(bindings);
  const assistant = useStore((s) => s.assistant);
  const manager = useShownManager();
  const assistantMachine = assistant?.machine_id;
  const liveChats = useStore((s) => (assistantMachine ? s.sessions[assistantMachine] ?? NO_CONVERSATIONS : NO_CONVERSATIONS));
  const allConversations = useMemo(
    () => sidebarConversations(assistant?.conversations ?? NO_CONVERSATIONS, liveChats, manager),
    [assistant?.conversations, liveChats, manager],
  );
  const unarchived = allConversations.length;
  const { phase, online, total, main: mainConversation, sections, more } = useNavPages();
  // every page is in the list again, the ones used now and then (Scheduled tasks, Knowledge, Machines, Settings) under
  // More with the others (the owner, 2026-12-01: as before, folded away)
  const gridPages = useMemo(() => sections.find((g) => !g.id)?.pages ?? [], [sections]);
  const gridMore = more;
  // the built-in pages are a fixed few (icons); the extensions' pages grow with what is installed (rows)
  const builtInPages = useMemo(() => gridPages.filter((p) => !p.k.startsWith("p:")), [gridPages]);
  const extensionPages = useMemo(() => gridPages.filter((p) => p.k.startsWith("p:")), [gridPages]);
  // a wide screen lists the pages in groups, as Lark does (SidebarPageList); a phone's drawer keeps the icons
  const pageList = useMemo(() => arrangePageList(sections, gridMore), [sections, gridMore]);
  const pageNotice = useMemo(() => (active ? <HubNoticeLine /> : null), [active]);
  const mainWaiting = useMainWaiting(active ? mainConversation : undefined);
  // a phone's drawer has the pages as two rows of icons, so its first screen reaches the Agents (#1996)
  const narrow = useMedia(NARROW);
  const activeKey = useActiveKey(route);
  const workBrowserReady = useStore((s) => s.features.includes("sessions_dimensions"));
  // Persona chats are the main conversation (its row above) and the leaders, "常驻" (#4331): making a chat one and ending
  // it is the menu's 设为常驻 / 取消常驻, on the hub for every device. Each says what it has open, Working and Waiting on
  // you, and an open sidebar follows the hub's `directions` (lib/store.ts). Then "最近", the newest of the user's other
  // chats (#4873): as many as the setting says, more after each Show more (#5146); every chat is under 全部对话.
  // The background supervisor is neither: it is built in, listed with the scheduled tasks' chats under 全部对话 (#5082).
  const leaders = useMemo(
    () => (assistant?.leaders ?? []).filter((id) => id !== assistant?.main && !isBackgroundSupervisor(assistant, id)),
    [assistant],
  );
  const isLeader = (id: string) => leaders.includes(id);
  const conversationById = useMemo(
    () => new Map(allConversations.map((c) => [c.session_id, c])),
    [allConversations],
  );
  const conversationOf = (id: string) => conversationById.get(id);
  // Every direction id belongs in the key: with only conversationless directions there is still a `/leaders` fallback ask.
  const directionNames = useDirectionNames(leaders.map((id) => `${id}\u0000${conversationOf(id)?.title ?? ""}`).join("\u0001"));
  const baseCounts = useLeaderCounts();
  const directions = useMemo(
    () => resolveSidebarDirections({
      leaders,
      main: assistant?.main,
      backgroundSupervisor: assistant?.background_supervisor,
      conversations: allConversations,
      externalOf: directionExternal,
    }),
    // directionNames and baseCounts re-run when direction tree / leaders metadata refreshes directionExternal.
    [leaders, assistant?.main, assistant?.background_supervisor, allConversations, directionNames, baseCounts],
  );
  // All Persona chats opens a panel beside the sidebar on a wide screen (the full page took the main screen for a pick);
  // a ⌘ / Ctrl click, and a phone's drawer, still open the page
  const [allChats, setAllChats] = useState<HTMLElement | null>(null);
  const closeAllChats = useCallback(() => setAllChats(null), []);
  const openAllChats: GoFn = (to, open) => (e) => {
    if (narrow || e.metaKey || e.ctrlKey || e.shiftKey) return go(to, open)(e);
    e.preventDefault();
    const row = e.currentTarget as HTMLElement;
    setAllChats((cur) => (cur ? null : row));
  };
  const listedChats = useMemo(() => allConversations.filter((c) => c.session_id !== assistant?.main && !isBackgroundSupervisor(assistant, c.session_id)), [allConversations, assistant]);
  const chatRoute = useCallback((c: Session) => conversationPage(c.session_id, c.machine_id, c.manager), []);
  const recentCount = useRecentCount();
  const ownChats = recentConversations(allConversations, assistant?.main, leaders, assistant?.background_supervisor, assistant?.recent_task_chats === true, assistant?.conversation_order);
  // a press and hold on a Recent row moves it (hold-arrange-trigger.ts), in the order the list is drawn from
  const arrangeDown = (e: React.PointerEvent<HTMLElement>) => holdArrangeDown(e, () => ownChats);
  const tagFiltersSupported = assistant?.conversation_tag_filters !== undefined;
  const tagFiltersCustomized = Array.isArray(assistant?.conversation_tag_filters);
  const [editingTagGroups, setEditingTagGroups] = useState(false);
  // the newest few (the setting's count); the rest are one click away under All chats, with its count: no Show more
  // row repeating what that row says. When pinned tag groups are on, pinned-tag chats render in their groups while
  // ungrouped chats stay capped to recentCount, so header counts only see rows actually drawn in the sidebar.
  const { groups: pinnedTagGroups, ungrouped: ungroupedChats } = useMemo(
    () => groupConversationsByPinnedTags(ownChats, assistant?.conversation_tag_filters),
    [ownChats, assistant?.conversation_tag_filters],
  );
  const hasPinnedTags = pinnedTagGroups.length > 0;
  const recent = useMemo(() => ungroupedChats.slice(0, recentCount), [ungroupedChats, recentCount]);
  const { isFolded: isTagGroupFolded, toggle: toggleTagGroup } = useTagGroupFolds(pinnedTagGroups, activeKey);
  const plans = useFeed((s) => s.plans);
  useEffect(() => { if (active && assistant?.main) void loadFeed(assistant.main); }, [active, assistant?.main, manager]);
  const counts = useMemo(() => {
    const owned = new Set(allConversations.map((c) => c.session_id));
    if (assistant?.main) owned.add(assistant.main);
    return pendingPlanCounts(baseCounts, plans, manager, owned);
  }, [baseCounts, plans, allConversations, assistant?.main, manager]);
  // the main row sits above the pages, so"Persona chats"waits for the assistant (a hub without it has none)
  const chats = !!assistant;
  // a conversation row's ⋯ / right click (iOS: its long press)
  const [convMenu, setConvMenu] = useState<{ s: Session; anchor: HTMLElement; at?: MenuAt; main?: boolean } | null>(null);
  // one function for the sidebar's life: the conversation rows and the main row keep their memo across pushes
  const onConvMenu = useCallback<RowMenuFn>((s, anchor, at) => setConvMenu((m) => (!at && m?.anchor === anchor ? null : { s, anchor, at })), []);
  const onMainMenu = useCallback<RowMenuFn>((s, anchor, at) => setConvMenu((m) => (!at && m?.anchor === anchor ? null : { s, anchor, at, main: true })), []);
  if (convMenu?.main && convMenu.s.session_id !== assistant?.main) setConvMenu(null);
  const [personaFolded, togglePersona] = useFolded("persona", false, {
    holds: activeKey === "history"
      || activeKey === "j:new"
      || directions.some((d) => activeKey === `j:${d.id}`)
      || pinnedTagGroups.some((g) => g.items.some((c) => activeKey === `j:${c.session_id}`))
      || recent.some((c) => activeKey === `j:${c.session_id}`),
  });
  // 最近 folds on its own too (#6228): the choice is kept in this browser, and it opens by itself while it holds the
  // open conversation, so folding never hides where a message lands. The Agents block's Recent uses another key.
  const [recentFolded, toggleRecent] = useFolded("recent-chats", false, { holds: recent.some((c) => activeKey === `j:${c.session_id}`) });
  // Folded, the Persona chats heading and Recent's still say how many of the chats they hide are Unread (#13425), with
  // the folded tally the Agents list's groups use (StateTally); open, each row marks its own. The rows are the store's,
  // which the seen outbox already holds seen (lib/store.ts holdSeen), so a chat just opened is not counted
  // A pinned direction counts through its conversation; an external one (#12557) has no chat row, so no Unread mark.
  const unreadPinned = directions.filter((d) => d.conversation !== undefined && unreadShown(d.conversation)).length;
  const unreadPinnedTags = pinnedTagGroups.reduce((n, g) => n + g.items.filter(unreadShown).length, 0);
  const unreadRecent = recent.filter(unreadShown).length;
  const unreadDrawn = unreadPinned + unreadPinnedTags + unreadRecent;
  const visibleChatIds = [
    ...pinnedTagGroups.flatMap((g) => (isTagGroupFolded(g.tag) ? [] : g.items.map((c) => c.session_id))),
    ...(recentFolded ? [] : recent.map((c) => c.session_id)),
  ];
  const leaderTotal = visibleSectionCounts(counts, directions.map((d) => d.id), visibleChatIds);
  const hasSubgroups = directions.length > 0 || hasPinnedTags;
  const { nav, track, reg, hover, highlight } = useGlide(activeKey);
  const go = useGo(onNavigate);

  // A conversation-backed lead's row is unchanged. An external one reuses that row, but opens only its actual outside
  // Agent (never a fabricated `/persona/<direction-id>`), has no conversation menu, and is a plain row without a pair.
  const directionName = (d: SidebarDirectionEntry) => directionLabel(directionNames, d.id, d.conversation ? conversationTitle(d.conversation) : t("lib-format.untitled_session"));
  const directionRow = (d: SidebarDirectionEntry) => {
    if (d.conversation) {
      const c = d.conversation;
      return <SessionRow key={c.session_id} s={c} k={`j:${c.session_id}`} reg={reg} hover={hover} active={activeKey === `j:${c.session_id}`} to={conversationPage(c.session_id, c.machine_id, c.manager)} go={go} label={directionName(d)} hint={directionHint(counts.get(c.session_id), t) || undefined} hintFull showState={false} workingMark={counts.get(c.session_id)?.running ?? false} keepTrailing onMenu={onConvMenu} menuLabel={t("conversation-menu.actions")} />;
    }
    const { machine_id: mid, session_id: sid } = d.external ?? {};
    const key = mid && sid ? `s:${mid}/${sid}` : `j:${d.id}`;
    const label = directionName(d);
    const s: Session = {
      machine_id: mid ?? assistant?.machine_id ?? "",
      session_id: sid ?? d.id,
      title: label,
      cwd: "",
      status: "idle",
      state: "idle",
      assistant: !mid || !sid,
    };
    return <SessionRow key={d.id} s={s} k={key} reg={reg} hover={hover} active={activeKey === key} to={mid && sid ? { name: "session", mid, sid } : null} go={go} label={label} hint={directionHint(counts.get(d.id), t) || undefined} hintFull showState={false} workingMark={counts.get(d.id)?.running ?? false} keepTrailing />;
  };

  // a chat's counts (in progress, waiting on you) stay beside its ⋯ (#6214); a plain chat's time gives way to it on hover
  const recentRow = (c: Session) => {
    const hint = directionHint(counts.get(c.session_id), t) || undefined;
    return <SessionRow key={c.session_id} s={c} k={`j:${c.session_id}`} reg={reg} hover={hover} active={activeKey === `j:${c.session_id}`} to={conversationPage(c.session_id, c.machine_id, c.manager)} go={go} label={conversationTitle(c)} arrangeId={c.session_id} hint={hint} hintFull keepTrailing={Boolean(hint)} showState={false} onMenu={onConvMenu} menuLabel={t("conversation-menu.actions")} />;
  };

  // All Persona chats: the last row of the recent chats' fill, or a row of its own beside the 常驻 groups
  const allChatsRow = assistant ? (
    <NavRow k="history" reg={reg} hover={hover} active={activeKey === "history" || allChats !== null} to={{ name: "history" }} go={openAllChats} icon="list"
        label={t("sidebar.all_chats")}
        hintCount={unarchived > 0 ? {
          n: unarchived,
          label: t("sidebar.unarchived_chat_count", { count: unarchived }),
        } : undefined} />
  ) : null;

  const mainChat = { active: activeKey === "persona", go, main: assistant?.main ? (conversationOf(assistant.main) ?? mainConversation) : mainConversation, chord: bindings.persona, waiting: mainWaiting.count, onMenu: onMainMenu };
  return (
    <InSidebarRoot.Provider value>
    <aside data-sidebar-root className="flex h-full w-full flex-col bg-canvas">
      <div className="px-2.5 pt-2.5">
        {/* the head: the assistant, then search (⌘K) as an icon beside it, then the fold to the rail; the main chat is
            Persona chats' first row (a phone's drawer keeps its icon here, where the rows are further down) */}
        <div className={cx("flex items-center gap-0.5", hideCollapse ? "mb-1" : "mb-2")}>
          <div className="min-w-0 flex-1"><AssistantSwitcher phase={phase} online={online} total={total} route={route} /></div>
          {!hideCollapse && (
            <button type="button" onClick={onSearch} aria-label={t("sidebar.search_sessions")} title={`${t("sidebar.search_sessions")} ${searchHint}`} className="touch-hit flex size-7 shrink-0 items-center justify-center rounded-control text-ink-2 transition-[background-color,transform] duration-150 hover:bg-hover hover:text-ink active:scale-[0.96]">
              <Icon name="search" size={16} stroke={1.8} />
            </button>
          )}
          {(narrow || !chats) && <PersonaRow {...mainChat} />}
          {/* folds the column to the rail of icons (a wide screen; macOS desktop hosts it in MacBayTools; the drawer closes by its scrim) */}
          {!narrow && !hideCollapse && <CollapseButton collapsed={false} chord={bindings["left-sidebar"]} />}
        </div>
      </div>

      {/* scroll-pt: a row reached by Tab doesn't stop under the pinned Persona row — about 62px with its 主对话 line
          (4 + 48 + 1 gap + 1 line + 8 margins), 58px on a coarse pointer (44px touch row): 64px covers both */}
      {/* isolate: the rows' own layers (the sticky Persona row and group headers at z-30, chips, segments) stay inside this
          column, so the usage popover that opens upward over it from the bottom is never drawn under them */}
      <div className="relative flex min-h-0 flex-1 flex-col">
      <div ref={nav} data-sidebar-rows onMouseLeave={() => hover(null)} className="relative isolate flex min-h-0 flex-1 flex-col scroll-pt-16 px-2.5">
        <div ref={track} data-row-scroller data-sidebar-scroller className="relative min-h-0 flex-1 -mx-2.5 overflow-y-auto overscroll-contain px-2.5 pb-3">
        {highlight}
        {narrow ? (
          <>
            {/* a phone's drawer: the built-in pages as a grid of icons, so its first screen reaches the Agents (#1996) */}
            <NavGrid showHubNotice={active} pages={builtInPages} more={gridMore} activeKey={activeKey} go={go} onNavigate={onNavigate} />
            {extensionPages.length > 0 && (
              <div className="mb-1 flex flex-col gap-px">
                {extensionPages.map((p) => <NavRow key={p.k} {...p} reg={reg} hover={hover} active={activeKey === p.k} go={go} />)}
              </div>
            )}
          </>
        ) : (
          <SidebarPageList list={pageList} reg={reg} hover={hover} activeKey={activeKey} go={go} notice={pageNotice} />
        )}
        <Suspense fallback={null}><SidebarSpacesLazy route={route} reg={reg} hover={hover} activeKey={activeKey} go={go} /></Suspense>
        {narrow && sections
          .filter((g) => g.id && g.pages.length > 0)
          .map((g) => <PageGroup showHubNotice={active} key={g.id} group={g} reg={reg} hover={hover} activeKey={activeKey} go={go} />)}

        {chats && (
          // a rule over each top-level section (Persona chats, Agents) parts them from what is above
          <div className="mt-2 border-t border-line pt-2">
          <Section
            top
            // the rule above gives the room: no section gap over it
            first
            title={<span className={SECTION_TITLE}>{t("sidebar.persona_chats")}</span>}
            folded={personaFolded}
            onToggle={togglePersona}
            // the main chat, first and pinned: never folded away with the other chats
            pinned={!narrow && <div className="mb-1"><PersonaRow {...mainChat} row /></div>}
            // New chat lives with the chats it makes (#3231, after #2303 moved it above the main chat): the compose icon at
            // the end of the section's title, as on the phone's sidebar, folded or not
            right={
              <>
                {/* folded, what the leaders have going stays: the working arc while anything under one runs, and their
                    tasks waiting on you (#6626: the arc, never "在做 N" as well) */}
                {(countsLabel(leaderTotal, t) || userCheckLabel(leaderTotal, t) || (personaFolded && leaderTotal.running)) && (
                  <span data-direction-counts data-running={leaderTotal.running || undefined} className="flex min-w-0 items-center gap-1 text-[11px] tabular-nums text-ink-3">
                    {leaderTotal.running && <StatusMark state="working" size="sm" />}
                    {countsLabel(leaderTotal, t) && <span className="truncate font-semibold text-status-needs-ink">{countsLabel(leaderTotal, t)}</span>}
                    {countsLabel(leaderTotal, t) && userCheckLabel(leaderTotal, t) && <span aria-hidden>·</span>}
                    {userCheckLabel(leaderTotal, t) && <span data-direction-user-check className="truncate">{userCheckLabel(leaderTotal, t)}</span>}
                  </span>
                )}
                {personaFolded && <UnreadTally n={unreadDrawn} />}
                {tagFiltersSupported && (
                  <SectionAdd
                    icon="tag"
                    label={t("sidebar.tag_groups_customize")}
                    active={editingTagGroups}
                    className={!hasPinnedTags && !editingTagGroups ? "opacity-0 group-hover/sec:opacity-100 focus-visible:opacity-100 [@media(hover:none)]:opacity-100" : undefined}
                    onClick={() => {
                      if (personaFolded) togglePersona();
                      setEditingTagGroups((v) => !v);
                    }}
                  />
                )}
                <SectionAdd icon="compose" label={t("sidebar.new_chat")} to={{ name: "persona-new" }} go={go} active={activeKey === "j:new"} />
              </>
            }
          >
            {/* one list of chats starts at the title's edge; with 常驻 chats or pinned tag groups the subgroups sit a level in */}
            <div className={hasSubgroups ? "sidebar-indent" : undefined}>
              <SidebarDirectionsSection directions={directions} nameOf={directionName} renderRow={directionRow} reg={reg} hover={hover} go={go} onNavigate={onNavigate} />
              {editingTagGroups && tagFiltersSupported && (
                <Suspense fallback={null}>
                  <SidebarTagGroupsEditor filters={assistant?.conversation_tag_filters} chats={ownChats} customized={tagFiltersCustomized} onClose={() => setEditingTagGroups(false)} />
                </Suspense>
              )}
              {hasPinnedTags ? (
                <Suspense fallback={null}>
                  <SidebarTagGroups
                    groups={pinnedTagGroups}
                    recent={recent}
                    isGroupFolded={isTagGroupFolded}
                    onToggleGroup={toggleTagGroup}
                    recentFolded={recentFolded}
                    onToggleRecent={toggleRecent}
                    counts={counts}
                    renderRow={recentRow}
                    allChatsRow={allChatsRow}
                  />
                </Suspense>
              ) : (
                <>
                  {recent.length > 0 && (directions.length === 0 ? (
                    // with no 常驻 chats there is one list, on a group's fill as the Agents' groups are; All Persona chats is its
                    // last row
                    <InGroupFill.Provider value>
                      <div className={GROUP_FILL} onPointerDown={arrangeDown} onPointerEnter={preloadHoldArrange}>
                        {recent.map(recentRow)}
                        {allChatsRow}
                      </div>
                    </InGroupFill.Provider>
                  ) : (
                    <>
                      <SubHeading label={t("sidebar.recent_chats")} folded={recentFolded} onToggle={toggleRecent} help={t("sidebar.recent_chats_help")} tally={recentFolded && <UnreadTally n={unreadRecent} />} />
                      <Collapse open={!recentFolded} sidebarFold>
                        <div className="sidebar-indent" inert={recentFolded || undefined} onPointerDown={arrangeDown} onPointerEnter={preloadHoldArrange}>
                          {recent.map(recentRow)}
                        </div>
                      </Collapse>
                    </>
                  ))}
                  {(directions.length > 0 || recent.length === 0) && allChatsRow}
                </>
              )}
            </div>
          </Section>
          </div>
        )}

        {allChats && <AllChatsPopover open onClose={closeAllChats} anchor={allChats} chats={listedChats} activeKey={activeKey} routeOf={chatRoute} />}

        <PersonalAgents reg={reg} hover={hover} activeKey={activeKey} go={go} />

        {active && (workBrowserReady ? <PendingAgents route={route} reg={reg} hover={hover} go={go} onNewAgent={onNewAgent} onNavigate={onNavigate} />
          : !(narrow && route.name === "agent-list") && <div className="mt-4 border-t border-line pt-2"><AgentsBlock reg={reg} hover={hover} activeKey={activeKey} go={go} onNewAgent={onNewAgent} onNavigate={onNavigate} workspaceActions={workspaceActions} foldable /></div>)}
        {!workBrowserReady && <NavRow k="terminal" reg={reg} hover={hover} active={activeKey === "terminal"} to={{ name: "terminal" }} go={go} label={t("work-entry.title")} icon={HISTORY_ICON} />}
        </div>
      </div>
      </div>
      {convMenu && (() => {
        const activeSession = conversationOf(convMenu.s.session_id) ?? convMenu.s;
        return (
          <Suspense fallback={null}>
            <ConversationRowMenu
              s={activeSession}
              main={activeSession.session_id === assistant?.main}
              leader={isLeader(activeSession.session_id)}
              builtIn={isBackgroundSupervisor(assistant, activeSession.session_id)}
              anchor={convMenu.anchor}
              at={convMenu.at}
              onClose={() => setConvMenu(null)}
              onNavigate={onNavigate}
              order={ownChats.includes(activeSession) ? ownChats : undefined}
              onEditTagGroups={tagFiltersSupported ? () => { if (personaFolded) togglePersona(); setEditingTagGroups(true); } : undefined}
            />
          </Suspense>
        );
      })()}
      {/* what a module keeps live away from its page (a voice call, #20622): nothing is drawn while nothing is */}
      <ShellLive place="sidebar" />
      {/* subscription rate-limit windows (#2432): nothing is drawn without data */}
      <SidebarUsage />
    </aside>
    </InSidebarRoot.Provider>
  );
}

function PendingAgents({ route, reg, hover, go, onNewAgent, onNavigate }: {
  route: Route; reg: RegFn; hover: (key: string | null) => void; go: GoFn; onNewAgent: () => void; onNavigate?: () => void;
}) {
  const scope = useScope();
  const { sessions, loaded } = usePendingWorkSessions(scope.several ? scope.id : undefined);
  const interactions = useScopedInteractions();
  const answered = useStore((s) => s.answered);
  const machines = useScopedMachines();
  const rows = useMemo(() => sidebarPending(sessions, interactions, answered), [sessions, interactions, answered]);
  const [folded, toggle] = useFolded("work-pending", false, { all: false });
  return (
    <Section top title={t("work-entry.pending")} folded={folded} onToggle={toggle} right={<AgentsAdd onNewAgent={onNewAgent} onNavigate={onNavigate} />}>
      {loaded && !rows.length && <p className="px-2 py-1.5 text-[12px] text-ink-3">{t("work-entry.pending_empty")}</p>}
      {rows.map((row) => {
        const card = row.cards[0];
        const label = card?.session_title || (row.session && sessionTitle(row.session)) || baseName(card?.cwd) || t("work-entry.pending_request");
        const active = row.to.name === "request" ? route.name === "request" && route.id === row.to.id
          : row.to.name === "session" && showsSession(route, row.to.mid, row.to.sid);
        return <NavRow key={row.key} k={row.key} reg={reg} hover={hover} active={active} to={row.to}
          go={(to) => (e) => { onLinkClick(e, to, card ? cardState(card.id) : null); if (e.defaultPrevented) onNavigate?.(); }}
          label={label} title={[label, machineWithHub(row.machineId, machines), row.cards.length > 1 ? t("sidebar.pending_requests_badge_title", { count: row.cards.length }) : ""].filter(Boolean).join(" · ")} icon="chat" dot="needs_you"
          badge={row.cards.length > 1 ? row.cards.length : undefined} badgeTone="attention" badgeLabel={row.cards.length > 1 ? t("sidebar.pending_requests_badge_title", { count: row.cards.length }) : undefined} />;
      })}
      <NavRow k="work:all" reg={reg} hover={hover} active={false} to={{ name: "terminal" }} go={go} label={t("work-entry.all")} icon={HISTORY_ICON} />
    </Section>
  );
}

/** The phone's "Agents" page (#1996): the sidebar's Agents block, the same components, filling the page. */
export function AgentsList({ route, onNewAgent, workspaceActions }: { route: Route; onNewAgent: () => void; workspaceActions?: WorkspaceTreeActions }) {
  const activeKey = useActiveKey(route);
  const { nav, reg, hover, highlight } = useGlide(activeKey);
  const go = useGo();
  // no computer and nothing to list (docs/assistant/onboarding.md 4.5): the machines page's empty state, not a bare title
  const bare = useStore((s) => s.loaded && s.machines.length === 0 && Object.keys(s.launches).length === 0);
  const none = useAgentSessions().length === 0 && bare;
  const adding = useAddComputer();
  // Back from an Agent it opened lands where the list was; a fresh visit starts at the top
  const scroller = useRef<HTMLDivElement>(null);
  useScrollMemory(scroller, "/agents");
  return (
    <div className="relative flex h-full flex-col">
      <div ref={scroller} data-row-scroller className="min-h-0 flex-1 overflow-y-auto overscroll-contain">
        <div ref={nav} onMouseLeave={() => hover(null)} className="relative mx-auto max-w-[640px] px-2.5 pb-6">
          {highlight}
          {none ? <NoComputers body={t("agentspage.no_computers_body")} onAdd={adding.open} /> : <AgentsBlock reg={reg} hover={hover} activeKey={activeKey} go={go} onNewAgent={onNewAgent} workspaceActions={workspaceActions} add={false} />}
          <NavRow k="terminal" reg={reg} hover={hover} active={activeKey === "terminal"} to={{ name: "terminal" }} go={go} label={t("work-entry.title")} icon={HISTORY_ICON} />
        </div>
        {adding.dialog}
      </div>
    </div>
  );
}

/** A group of pages #9071 brought (an extension's or the user's own), folding under its own title (#2524), each fold
 *  kept apart. The Pages themselves are the grid (NavGrid) and the head's menu. */
function PageGroup({ showHubNotice, group, reg, hover, activeKey, go }: { showHubNotice: boolean; group: PageSection<NavPage>; reg: RegFn; hover: (k: string | null) => void; activeKey: string; go: GoFn }) {
  const [folded, toggle] = useFolded(`pages:${group.id}`, false, { all: false });
  return (
    <Section top title={group.title ?? t("sidebar.pages")} folded={folded} onToggle={toggle} right={folded ? <PagesTally pages={group.pages} /> : undefined}>
      {group.pages.map((p) => (
        <Fragment key={p.k}>
          <NavRow {...p} reg={reg} hover={hover} active={activeKey === p.k} go={go} />
          {showHubNotice && p.k === "settings" && <HubNoticeLine />}
        </Fragment>
      ))}
    </Section>
  );
}

/** How many columns the page grid has for `n` pages: one row up to 6, then two even rows (8 → 4 + 4), at most 6 to a row. */
export function navGridColumns(n: number): number {
  return Math.max(1, n <= 6 ? n : Math.min(6, Math.ceil(n / 2)));
}


/** The pages as a row or two of icons, in the sidebar and a phone's drawer: one tap away like a list, a third of its height. */
export function NavGrid({ showHubNotice, pages, more = [], activeKey, go, onNavigate }: { showHubNotice?: boolean; pages: NavPage[]; more?: NavPage[]; activeKey: string; go: GoFn; onNavigate?: () => void }) {
  const [menu, setMenu] = useState<HTMLElement | null>(null);
  const moreActive = more.some((p) => p.k === activeKey);
  const moreBadge = more.find((p) => p.badge !== undefined);
  const columns = navGridColumns(pages.length + (more.length ? 1 : 0));
  const settingsIndex = pages.findIndex((p) => p.k === "settings");
  return (
    <nav aria-label={t("sidebar.pages")} className="mb-1 grid gap-0.5" style={{ gridTemplateColumns: `repeat(${columns}, minmax(0, 1fr))` }}>
      {pages.map((p) => {
        const active = activeKey === p.k;
        return (
          <a
            key={p.k}
            href={href(p.to)}
            onClick={go(p.to)}
            title={p.title ?? p.label}
            aria-label={pageLabel(p)}
            aria-current={active ? "page" : undefined}
            className={cx("relative z-10 flex min-h-12 min-w-0 flex-col items-center justify-center gap-1 rounded-[9px] py-1.5 transition-[background-color,transform] duration-150 active:scale-[0.96]", p.k !== "settings" && "px-0.5", active ? "bg-hover" : "hover:bg-hover")}
          >
            <span className={cx("relative", active ? "text-ink" : "text-ink-3")} style={pageIconStyle(p.color, active)}>
              <NavPageIcon icon={p.icon} navIconUrl={p.navIconUrl} manager={p.manager} size={17} templateSize={17} stroke={1.8} />
              {p.badge !== undefined && (
                <span className={cx("absolute -top-1.5 left-2.5 flex h-4 min-w-4 items-center justify-center whitespace-nowrap rounded-full px-1 text-[10px] font-semibold tabular-nums", BADGE_CLASS[p.badgeTone ?? "accent"])}>{p.badge}</span>
              )}
            </span>
            <span className={cx("w-full truncate text-center text-[11px] leading-tight", active ? "font-medium text-ink" : "text-ink-2")}>{p.short ?? p.label}</span>
          </a>
        );
      })}
      {more.length > 0 && (
        <button
          type="button"
          onClick={(e) => setMenu(menu ? null : e.currentTarget)}
          aria-haspopup="menu"
          aria-expanded={!!menu}
          aria-label={morePagesLabel(more)}
          className={cx("relative z-10 flex min-h-12 min-w-0 flex-col items-center justify-center gap-1 rounded-[9px] px-0.5 py-1.5 transition-[background-color,transform] duration-150 active:scale-[0.96]", moreActive || menu ? "bg-hover" : "hover:bg-hover")}
        >
          <span className={cx("relative", moreActive ? "text-ink" : "text-ink-3")}>
            <Icon name="more" size={17} stroke={1.8} />
            {moreBadge && <span aria-hidden className={cx("absolute -top-0.5 -right-1 size-2 rounded-full ring-2 ring-canvas", DOT_CLASS[moreBadge.badgeTone ?? "accent"])} />}
          </span>
          <span className={cx("w-full truncate text-center text-[11px] leading-tight", moreActive ? "font-medium text-ink" : "text-ink-2")}>{t("sidebar.more_pages")}</span>
        </button>
      )}
      {showHubNotice && (
        // under Settings' row while Settings is in the grid, under the grid once it is in the head's menu
        <div className="col-span-full empty:hidden" style={settingsIndex >= 0 ? { gridRowStart: Math.floor(settingsIndex / columns) + 2 } : undefined}>
          <HubNoticeLine onNavigate={onNavigate} />
        </div>
      )}
      {menu && <Menu anchor={menu} onClose={() => setMenu(null)} align="right" width={220} header={t("sidebar.more_pages")} items={morePagesMenu(more, activeKey, onNavigate)} />}
    </nav>
  );
}

/** The sidebar's "Agents": grouping, the quick filter, "Pinned", "Starting", the groups (spaces, machines, repositories,
 *  states or todos) and "Recent". The drawer and the phone's Agents page both show it. `add`: the title row's "+". */
/** What Settings › Agents turned on and what the Filter holds, read once by AgentsBlock for whichever list it draws. */
type AgentsDisplayProps = { dimFilters: AgentDimensionFilters; chatList: boolean; /** the hub's display settings, for the ⋯ menu's switches (null: an older hub, or not read yet) */ displayValue: AgentsDisplay | null };
type AgentsBlockProps = { workspaceActions?: WorkspaceTreeActions; reg: RegFn; hover: (k: string | null) => void; activeKey: string; go: GoFn; onNewAgent: () => void; onNavigate?: () => void; add?: boolean; foldable?: boolean; chooseGrouping?: (g: AgentGrouping) => void };

/** The to-dos could not be read and none are known (audit item 27): By to-do has nothing to group by, so it shows By
 *  status for now, saying why with Retry (TodosUnread); a later read that answers brings it back. */
const useTodosUnread = () => useStore((s) => s.todosError !== null && s.todos.length === 0);

/** A failed read of the Agents list, the complete one's or the paged one's (audit item 4): the same words either way. */
const agentsReadFailed = (error: string) => t("sidebar.agents_read_failed", { error });

/** By to-do while its to-dos cannot be read: why the list is by status instead, and Retry. */
function TodosUnread() {
  const error = useStore((s) => s.todosError) ?? "";
  return <ListError text={t("sidebar.todos_read_failed", { error })} onRetry={() => void refreshTodos()} />;
}

let highlightsUnsupported = false;
const highlightsSupportListeners = new Set<() => void>();
const readHighlightsUnsupported = () => highlightsUnsupported;
const subHighlightsUnsupported = (f: () => void) => { highlightsSupportListeners.add(f); return () => { highlightsSupportListeners.delete(f); }; };
function markHighlightsUnsupported() {
  if (highlightsUnsupported) return;
  highlightsUnsupported = true;
  highlightsSupportListeners.forEach((f) => f());
}
onCredentialChange(() => {
  if (!highlightsUnsupported) return;
  highlightsUnsupported = false;
  highlightsSupportListeners.forEach((f) => f());
});
/** Tests: clear any cached 404 fallback state for the Highlights endpoint. */
export function resetHighlightsUnsupportedForTest() {
  highlightsUnsupported = false;
  highlightsSupportListeners.forEach((f) => f());
}
function useHighlightsEnabled(): boolean {
  const on = useStore((s) => s.assistant?.agents_highlights === true);
  const unsupported = useSyncExternalStore(subHighlightsUnsupported, readHighlightsUnsupported, () => false);
  return on && !unsupported;
}

type HighlightsMod = typeof import("./agents/HighlightsList");
let highlightsLoader: () => Promise<HighlightsMod> = () => import("./agents/HighlightsList");
let loadedHighlights: HighlightsMod | null = null;
let loadingHighlights: Promise<HighlightsMod> | null = null;
/** Tests: override the lazy Highlights chunk loader and reset its cache. */
export function setHighlightsLoaderForTest(loader: (() => Promise<HighlightsMod>) | null) {
  highlightsLoader = loader ?? (() => import("./agents/HighlightsList"));
  loadedHighlights = null;
  loadingHighlights = null;
}
function useHighlightsModule(enabled: boolean): { mod: HighlightsMod | null; error: { message: string; chunk: boolean } | null; retry: () => void } {
  const [mod, setMod] = useState<HighlightsMod | null>(() => loadedHighlights);
  const [error, setError] = useState<{ message: string; chunk: boolean } | null>(null);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!enabled || mod) return;
    let live = true;
    const req = (loadingHighlights ??= highlightsLoader().then((m) => { loadedHighlights = m; return m; }));
    req.then(
      (m) => { if (live) { setError(null); setMod(m); } },
      (err: unknown) => {
        if (loadingHighlights === req) loadingHighlights = null;
        if (reloadForStaleChunk(err)) return;
        const chunk = isChunkError(err);
        reportBoundary(err, "sidebar_agent_highlights", chunk);
        if (live) setError({ message: err instanceof Error ? err.message : String(err), chunk });
      },
    );
    return () => { live = false; };
  }, [enabled, mod, attempt]);
  const retry = useCallback(() => { setError(null); setAttempt((n) => n + 1); }, []);
  return enabled ? { mod, error, retry } : { mod: null, error: null, retry };
}

function AgentsBlock(props: AgentsBlockProps) {
  const bounded = useStore((s) => supportsPagedAgents(s.features));
  const byTodo = useStore((s) => s.features.includes(SESSIONS_TODO_FEATURE));
  const todosSupported = useStore((s) => s.todosSupported);
  const todosUnread = useTodosUnread();
  // never reached since the page opened (the page's Offline, the same flag): the complete list's block says so (the
  // paged one would only load), whatever features an earlier login left (audit item 36)
  const hubUnreachable = useHubUnreachable();
  const pins = useStore((s) => s.pins);
  const highlightsEnabled = useHighlightsEnabled();
  const dimFilters = useAgentListFilters();
  const chatList = useChatList();
  const displayValue = useAgentsDisplay().value;
  const [local, setGrouping] = useState(() => storedValue("persona.agentGrouping"));
  useEffect(() => onGrouping(setGrouping), []);
  // the hub's grouping, one arrangement on every device (#18750); one this browser does not offer keeps its own
  const hubGrouping = useHubGrouping();
  const stored = hubGrouping && AGENT_GROUPINGS.some((x) => x.key === hubGrouping) ? hubGrouping : local;
  const fallbackGrouping = agentGrouping(storedValue(PREVIOUS_GROUPING_KEY));
  const grouping: AgentGrouping = stored === "highlights" ? (highlightsEnabled ? "highlights" : fallbackGrouping) : agentGrouping(stored);
  const display: AgentsDisplayProps = { dimFilters, chatList, displayValue };
  const chooseGrouping = useCallback((g: AgentGrouping) => {
    if (g !== "highlights") storeValue(PREVIOUS_GROUPING_KEY, g);
    storeValue("persona.agentGrouping", g);
    setGrouping(g);
    if (g !== "highlights") shareGrouping(g);
    // By to-do while its to-dos cannot be read (shown by status): the tap reads them again, as the note's Retry does
    const { todosError, todos } = getState();
    if (g === "todo" && todosError !== null && todos.length === 0) void refreshTodos();
    props.hover(null);
  }, [props.hover]);
  // several assistants: the list is the current one's (docs/assistant/managers.md "Clients"), which the hub's paged list
  // cannot ask for, so the complete list is read and filtered here
  const several = useScope().several;
  // a reload: the last list this browser showed, at once, until the hub answers (lib/agents-snapshot.ts). By to-do and
  // Highlights need what the hub sends with it, so the snapshot is drawn by machine
  const snapshot = useAgentsSnapshot();
  if (snapshot) {
    const kept: OrdinaryAgentGrouping = grouping === "highlights" || grouping === "todo" ? "machine" : grouping;
    return <LegacyAgentsBlock {...props} {...display} grouping={kept} hubUnreachable={hubUnreachable} chooseGrouping={chooseGrouping} snapshot={snapshot} />;
  }
  if (grouping === "highlights") {
    return (
      <HighlightsAgentsBlock
        {...props}
        {...display}
        hubUnreachable={hubUnreachable}
        chooseGrouping={chooseGrouping}
        fallbackGrouping={fallbackGrouping}
      />
    );
  }
  // a hub without todos shows by machine, a by-todo choice kept for when it has them; to-dos that cannot be read, by
  // status until they can
  const shown: OrdinaryAgentGrouping = todosSupported === false && grouping === "todo" ? "machine" : todosUnread && grouping === "todo" ? "state" : grouping;
  // One set of groupings either way (#6662): the paged list draws them all but By repository, whose worktree level needs
  // every session, and By to-do only on a hub that lists sessions by to-do; pins need the complete list too.
  // A filter or view the hub's paged list cannot ask for (model, pinned, search scope, several computers, the chat list…)
  // is answered by the complete list, which has every one of them: never a filter that half works
  const paged = shown !== "state" && pagedAgentList({ bounded, byTodo, todosSupported, pins, stored, several }) && !chatList && pagedFilterOf(dimFilters) !== null;
  // `shown !== "repo"` only tells TypeScript what pagedAgentList already rules out
  return paged && shown !== "repo" && !hubUnreachable ? <BoundedAgentsBlock {...props} {...display} grouping={shown} todosUnread={todosUnread && grouping === "todo"} chooseGrouping={chooseGrouping} />
    : <LegacyAgentsBlock {...props} {...display} grouping={grouping} hubUnreachable={hubUnreachable} chooseGrouping={chooseGrouping} />;
}

function HighlightsAgentsBlock({
  reg, hover, activeKey, go, onNewAgent, onNavigate, add = true, foldable = false,
  hubUnreachable, chooseGrouping, fallbackGrouping, dimFilters, displayValue,
}: AgentsBlockProps & AgentsDisplayProps & {
  hubUnreachable: boolean;
  chooseGrouping: (g: AgentGrouping) => void;
  fallbackGrouping: OrdinaryAgentGrouping;
}) {
  const [blockFolded, toggleBlock] = useFolded("agents", false, { all: false, holds: dimFilters.query.trim() !== "" });
  const folded = foldable && blockFolded;
  const groupings = useGroupings();
  const groupsRef = useRef<HTMLDivElement>(null);
  const listMenu = useMenu();
  const archives = useStore((s) => s.features.includes(AGENT_ARCHIVES_FEATURE));
  const sort = useAgentSort();
  const rowStyle = useAgentRowStyle();
  const foldItem = useGroupFoldItem({ groups: groupsRef, onAction: () => hover(null), block: foldable ? { folded, toggle: toggleBlock } : undefined });
  const listItems = [...(foldItem ? [foldItem] : []), ...agentListItems({ archives, hover, onNavigate, display: { value: displayValue, sort, rowStyle } })];
  const { mod, error, retry } = useHighlightsModule(!folded);
  const onViewAll = useCallback(() => chooseGrouping(fallbackGrouping), [chooseGrouping, fallbackGrouping]);
  const onUnsupported = useCallback(() => {
    markHighlightsUnsupported();
    chooseGrouping(fallbackGrouping);
  }, [chooseGrouping, fallbackGrouping]);
  const clearQuery = useCallback(() => setAgentListFilters({ ...dimFilters, query: "" }), [dimFilters]);

  return (
    <div data-sidebar-agents ref={groupsRef}>
      <SidebarGroup className="mt-3" heading={
        <div data-sidebar-agents-controls className="pb-1">
          <div className={cx("group/sec relative flex sidebar-heading items-center gap-1 px-2", TITLE_ROW_TOUCH)}>
            {foldable ? (
              <button type="button" aria-expanded={!folded} onClick={toggleBlock} className="touch-hit relative z-10 flex min-w-0 flex-1 items-center gap-1 whitespace-nowrap text-left text-submeta font-semibold text-ink-3 hover:text-ink-2">
                <span className="min-w-0 truncate">Agents</span>
                <Icon name="chevron" size={10} stroke={2.4} className="shrink-0 opacity-0 transition-[opacity,transform] group-hover/sec:opacity-100 [@media(hover:none)]:opacity-100" style={{ ...sidebarFoldMotion(!folded), transform: folded ? "rotate(-90deg)" : "none" }} />
              </button>
            ) : (
              <span className={AGENTS_TITLE}>Agents</span>
            )}
            {!folded && <AgentTreeButton active={activeKey === "agent-tree"} go={go} />}
            {listItems.length > 0 && <ListMenuButton open={Boolean(listMenu.anchor)} onClick={listMenu.open} />}
            {add && <AgentsAdd onNewAgent={onNewAgent} onNavigate={onNavigate} className={TITLE_ICON_TOUCH} />}
          </div>
          <Collapse open={!folded} sidebarFold>
            <GroupingBar groupings={groupings} selection="highlights" onChoose={chooseGrouping} />
          </Collapse>
        </div>
      }>
        {listMenu.anchor && <Menu anchor={listMenu.anchor} onClose={listMenu.close} align="right" items={listItems} />}
        <FoldScope.Provider value={AGENTS_FOLD}>
          <Collapse open={!folded} sidebarFold unclipped>
            <div inert={folded || undefined}>
              {error ? (
                <ListError text={agentsReadFailed(error.message)} onRetry={error.chunk ? reloadPage : retry} />
              ) : mod ? (
                <mod.HighlightsList
                  groupsRef={groupsRef}
                  reg={reg}
                  hover={hover}
                  activeKey={activeKey}
                  go={go}
                  query={dimFilters.query}
                  hubUnreachable={hubUnreachable}
                  onClearQuery={dimFilters.query ? clearQuery : undefined}
                  onViewAll={onViewAll}
                  onUnsupported={onUnsupported}
                />
              ) : (
                <div className="px-2 py-1.5 text-label text-ink-3">{t("sidebar.loading")}</div>
              )}
            </div>
          </Collapse>
        </FoldScope.Provider>
      </SidebarGroup>
    </div>
  );
}

/** The Agents block's title, the paged list's as the complete list's (#6662): unpinning changes nothing above the list. */
/** A top-level section's title (Persona chats, Agents): the sidebar's largest words, a step above the machines and
 *  workspaces inside them, so the sections read as sections and never as one more group. */
const SECTION_TITLE = "text-base font-semibold text-ink";
const AGENTS_TITLE = `min-w-0 flex-1 ${SECTION_TITLE}`;
/** The title row's ⋯ and + keep their 12 px icons on a 28 px box, with a transparent 2 px outset (32 px total).
 *  On a touch screen each takes a real 44 px box 4 px apart, as the fold-all button has: centred touch-hit squares
 *  would overlap and the later button would take the earlier one's taps. */
const TITLE_ICON_TOUCH = "size-7 before:absolute before:-inset-0.5 before:content-[''] [@media(pointer:coarse)]:size-11";
/** A count beside a title-row icon (the ⋯'s filters, the pinned Agents'). */
const TITLE_COUNT = "text-[11px] tabular-nums leading-none";
/** The pinned Agents' button (agents/PinnedQuickChip.tsx): an icon button as the ⋯ and + beside it, so the title keeps
 *  its room in the sidebar's default width. */
const PIN_BUTTON = cx("touch-hit relative z-10 flex shrink-0 items-center justify-center gap-0.5 rounded-[5px] hover:bg-hover hover:text-ink-2", TITLE_ICON_TOUCH);
/** And the row drops its end padding there, so its last box ends where the rows' ⋯ boxes do, its icon in their column. */
const TITLE_ROW_TOUCH = "[@media(pointer:coarse)]:pr-0";

/** The Agents title row's ⋯ (Agent list options): Filter, Collapse all / Expand all, the order, the row style and the
 *  archived Agents. Lit, with the filters' count after it, while something shapes the list (`filter`), as the Filter
 *  button it took in was (2026-12-02). Ordering is stable, not an activity choice (#11801). */
function ListMenuButton({ open, onClick, buttonRef, filter }: {
  open: boolean;
  onClick: React.MouseEventHandler<HTMLButtonElement>;
  buttonRef?: React.Ref<HTMLButtonElement>;
  filter?: { filters: AgentDimensionFilters; chatList: boolean };
}) {
  const count = filter ? activeFilterCount(filter.filters) : 0;
  const lit = filter ? agentFilterLit(filter.filters, filter.chatList) : false;
  const label = count > 0 ? `${t("sidebar.list_menu")}, ${t("lib-agent-filter.filter")} (${count})` : t("sidebar.list_menu");
  return (
    <button ref={buttonRef} type="button" title={label} aria-label={label} aria-haspopup="menu" aria-expanded={open} onClick={onClick} data-testid="agents-list-menu" className={cx("touch-hit relative z-10 flex shrink-0 items-center justify-center gap-0.5 rounded-[5px] hover:bg-hover hover:text-ink-2", TITLE_ICON_TOUCH, lit ? "font-semibold text-accent" : "text-ink-3", open && "bg-hover")}>
      <Icon name="more" size={12} stroke={2} />
      {count > 0 && <span className={TITLE_COUNT}>{count}</span>}
    </button>
  );
}

/** The ⋯'s click: closes the Filter's menu when that is what is open at it, else toggles the ⋯'s own. */
const listMenuClick = (listMenu: { open: (e: React.MouseEvent<HTMLElement>) => void }, filterMenu: AgentFilterMenuControl) =>
  (e: React.MouseEvent<HTMLButtonElement>) => (filterMenu.anchor ? filterMenu.close() : listMenu.open(e));

/** What the ⋯ switches show: the hub's answer (null when unread or an older hub), the order and the row style. */
type ListDisplay = { value: AgentsDisplay | null; sort: AgentSort; rowStyle: AgentRowStyle };
// the iPhone's four row styles (#18851), in its order and words
const ROW_STYLE_CHOICES: { k: AgentRowStyle; label: () => string; icon: IconName }[] = [
  { k: "avatar", label: () => t("sidebar.style_avatar"), icon: "person" },
  { k: "compact", label: () => t("sidebar.style_compact"), icon: "list" },
  { k: "cards", label: () => t("sidebar.style_cards"), icon: "square" },
  { k: "list", label: () => t("sidebar.style_list"), icon: "menu" },
];
const SORTS: { k: AgentSort; label: () => string; icon: IconName }[] = [
  { k: "priority", label: () => t("sidebar.sort_priority"), icon: "flag" },
  { k: "updated", label: () => t("sidebar.sort_updated"), icon: "clock" },
  { k: "structural", label: () => t("sidebar.sort_structural"), icon: "list" },
];
/** Local-only By repo switch (#14607): off by default, persisted in this browser. */
type EmptyWorkspacesOption = { show: boolean; onToggle: () => void };

/** The ⋯'s items, the paged list's as the complete list's (#6662), after the Filter and Collapse all / Expand all rows
 *  each list puts first (#6447, 2026-12-02). The order and the row style are the hub's where it keeps them (#18750, #18851); the compact Filter is always available. */
function agentListItems({ archives, hover, onNavigate, display, emptyWorkspaces }: { archives: boolean; hover: (k: string | null) => void; onNavigate?: () => void; display: ListDisplay; emptyWorkspaces?: EmptyWorkspacesOption }): MenuItem[] {
  // the order (#18750): on the hub where it keeps one, so every device follows; this browser's own on an older hub
  const sortable = true;
  const hasDisplay = sortable || Boolean(emptyWorkspaces);
  return [
    { key: "sort-heading", label: t("sidebar.sort_title"), heading: true, divider: true, onSelect: () => {} },
    ...SORTS.map((o): MenuItem => ({ key: `sort-${o.k}`, label: o.label(), icon: o.icon, radio: true, checked: display.sort === o.k, keepOpen: true, onSelect: () => { chooseAgentSort(o.k); hover(null); } })),
    { key: "style-heading", label: t("sidebar.style_title"), heading: true, divider: true, onSelect: () => {} },
    ...ROW_STYLE_CHOICES.map((o): MenuItem => ({ key: `style-${o.k}`, label: o.label(), icon: o.icon, radio: true, checked: display.rowStyle === o.k, keepOpen: true, onSelect: () => { chooseAgentRowStyle(o.k); hover(null); } })),
    ...(emptyWorkspaces ? [{ key: "show-empty-workspaces", label: t("sidebar.show_empty_workspaces"), icon: "folder" as const, checked: emptyWorkspaces.show, keepOpen: true, divider: true, onSelect: () => { emptyWorkspaces.onToggle(); hover(null); } }] : []),
    ...(archives ? [{ key: "archived", label: t("agentmenus.archived_agents"), icon: "archive" as const, divider: hasDisplay, onSelect: () => { navigate({ name: "agent-archives" }); onNavigate?.(); hover(null); } }] : []),
  ];
}

/** The groupings this hub offers: Highlights first when enabled in Labs, and By to-do only where the hub has to-dos. */
function useGroupings() {
  const todosSupported = useStore((s) => s.todosSupported);
  const highlightsEnabled = useHighlightsEnabled();
  return useMemo(
    () => [
      ...(highlightsEnabled ? [HIGHLIGHTS_GROUPING] : []),
      ...AGENT_GROUPINGS.filter((g) => g.key !== "todo" || todosSupported !== false),
    ],
    [highlightsEnabled, todosSupported],
  );
}

/** What each quick filter selects on the paged list (`sessions_quick_filters`, #6662), as the complete list matches them
 *  (lib/agent-filter.ts): Working without the ones that only wait in the background, which have their own chip. */
const QUICK_SELECT: Record<AgentFilter, ListFilters> = {
  all: {}, needs: { state: "needs_you" }, unread: { state: "unread" }, working: { state: "working", waiting: "0" },
  bg_waiting: { state: "working", waiting: "1" }, feishu: { pane_source: "feishu" }, terminal: { pane_source: "terminal" },
};
/** The botmux sessions hidden: every read leaves out their origin (a botmux session is a Lark group's). */
const HIDE_BOTMUX: ListFilters = { exclude_pane_source: "feishu" };
const SHOW_ALL: ListFilters = {};
const NO_COUNTS: FilterCounts = { needs: 0, unread: 0, working: 0, bg_waiting: 0, feishu: 0, terminal: 0 };

/** The paged list's section kind for each grouping it draws (#6662): By project is the space (`group`). */
const PAGED_DIMENSION: Record<Exclude<OrdinaryAgentGrouping, "repo">, GroupDimension> = { todo: "todo", machine: "machine", space: "group", state: "state" };

const NO_EXCLUDED_IDS: ReadonlySet<string> = new Set();


/** The Filter's options on the paged list: the loaded sessions' harnesses, projects and models (the hub counts none of them)
 *  and the hub's own counts of the computers. Only drawn while the Filter is on, so the list does not follow every push
 *  for it otherwise. */
function usePagedFacets(machines: readonly Machine[]): AgentFacetCounts {
  const summaryAgents = useAgentSessions();
  const pins = useStore((s) => s.pins);
  const botmuxHidden = useBotmuxHidden();
  const rootCounts = useSyncExternalStore(runtimeAgents.subscribe, runtimeAgents.getSnapshot, runtimeAgents.getSnapshot).counts;
  return useMemo(() => {
    const loaded = buildAgentFacets(withoutBotmux(summaryAgents.filter(isSidebarAgent), botmuxHidden), machines, pins);
    const counted = Object.entries(rootCounts?.machine ?? {}).filter(([id, n]) => id && n > 0);
    if (!counted.length) return loaded;
    const options = counted.map(([id, count]) => ({ id, count, label: machineWithHub(id, [...machines]) || id }));
    return { ...loaded, machines: options.sort((a, b) => b.count - a.count || a.label.localeCompare(b.label)) };
  }, [summaryAgents, botmuxHidden, machines, pins, rootCounts]);
}

type PagedFilterProps = { menu: AgentFilterMenuControl; filters: AgentDimensionFilters; machines: readonly Machine[]; chatList: boolean; onToggleChatList: () => void };
/** The paged list's Filter menu: its options are read only while it is open, so the list does not follow every push for them. */
function PagedFilterMenu(props: PagedFilterProps) {
  return props.menu.anchor ? <OpenPagedFilterMenu {...props} /> : null;
}
function OpenPagedFilterMenu({ menu, filters, machines, chatList, onToggleChatList }: PagedFilterProps) {
  const facets = usePagedFacets(machines);
  return <AgentFilterMenuHost menu={menu} filters={filters} onChange={setAgentListFilters} facets={facets} chatList={chatList} onToggleChatList={onToggleChatList} />;
}

function PagedFilterChips({ filters, machines }: { filters: AgentDimensionFilters; machines: readonly Machine[] }) {
  const facets = usePagedFacets(machines);
  return <AgentFilterChips filters={filters} onChange={setAgentListFilters} facets={facets} />;
}

function BoundedAgentsBlock({ reg, hover, activeKey, go, onNewAgent, onNavigate, add = true, foldable = false, grouping, todosUnread = false, chooseGrouping, dimFilters, chatList, displayValue }: AgentsBlockProps & AgentsDisplayProps & { grouping: Exclude<OrdinaryAgentGrouping, "repo">; /** By to-do shown by status: its to-dos cannot be read */ todosUnread?: boolean; chooseGrouping: (g: AgentGrouping) => void }) {
  const [blockFolded, toggleBlock] = useFolded("agents", false, { all: false, holds: dimFilters.query.trim() !== "" });
  const folded = foldable && blockFolded;
  const machines = useStore(selectSidebarMachines);
  const mutes = useStore((s) => s.mutes);
  const scope = useScope();
  const visit = useSeenVisit();
  const heldOrder = useMemo(() => heldOrderFor(visit), [visit]);
  const rootAgents = useSyncExternalStore(runtimeAgents.subscribe, runtimeAgents.getSnapshot, runtimeAgents.getSnapshot);
  const rootRows = rootAgents.rows;
  // the rows read so far, kept for the next reload (lib/agents-snapshot.ts)
  useEffect(() => { if (rootAgents.loaded) keepAgentsSnapshot(machines, rootRows); }, [rootAgents.loaded, machines, rootRows]);
  useEffect(() => {
    if (!folded && rootRows.length) noteShownUnseen(needsSeenOf(rootRows, mutes), rootRows);
  }, [folded, rootRows, mutes]);
  const allLaunches = useStore((s) => s.launches);
  const launches = useMemo(() => Object.values(allLaunches).filter((launch) => launch.phase !== "ready"), [allLaunches]);
  // Keep actively starting/sending launches out of the paged list and its groups until handoff completes so a newly
  // created session does not render in both Starting and its group at once.
  const inFlightLaunchIds = useMemo(() => {
    let ids: Set<string> | undefined;
    for (const launch of launches) {
      if (isInFlightLaunch(launch) && launch.session) {
        ids ??= new Set();
        ids.add(runtimeIdentity(launch.session));
      }
    }
    return ids ?? NO_EXCLUDED_IDS;
  }, [launches]);
  const [launchesFolded, toggleLaunches] = useFolded("agents-launching", false, { holds: launches.some((l) => activeKey === `s:${l.machineId}/${l.id}`), scope: AGENTS_FOLD });
  const catalog = useStore((s) => s.features.includes(SESSIONS_CATALOG_FEATURE));
  const justFinished = useStore((s) => s.features.includes(SESSIONS_JUST_FINISHED_FEATURE));
  // a hub that folds side sessions (#7944) leaves them out of the list: nothing to nest under a parent
  const sideFold = useStore((s) => s.features.includes(SESSIONS_SIDE_FOLD_FEATURE));
  const archives = useStore((s) => s.features.includes(AGENT_ARCHIVES_FEATURE));
  const [rowMenu, setRowMenu] = useState<{ s: Session; anchor: HTMLElement; at?: MenuAt; readSource?: () => Session | undefined } | null>(null);
  const [renaming, setRenaming] = useState<Session | null>(null);
  const [deleting, setDeleting] = useState<Session | null>(null);
  const [linkTarget, setLinkTarget] = useState<Session>();
  const closeLinkTarget = useCallback(() => setLinkTarget(undefined), []);
  // the ⋯ toggles the menu, as in the full list
  const onRowMenu = useCallback<RowMenuFn>((s, anchor, at, readSource) => setRowMenu((m) => (!at && m?.anchor === anchor ? null : { s, anchor, at, readSource })), []);
  // The complete list's grouping bar (#6662): the same segments, so a pin or an unpin changes nothing above the list.
  // By repository takes the complete list (AgentsBlock).
  const groupings = useGroupings();
  // by to-do: the open to-dos' titles and the To-dos page's order; the hub counts their sessions by id
  const todos = useScopedTodos();
  const todoNames = useMemo((): TodoNames => {
    const open = sortTodos(todos.filter((td) => !td.done_at));
    const titles = new Map(open.map((td) => [td.id, td.title]));
    return { order: open.map((td) => td.id), title: (id) => titles.get(id) };
  }, [todos]);
  const quickFilters = useStore((s) => s.features.includes(SESSIONS_QUICK_FILTERS_FEATURE));
  const agentIntroducedSupported = useStore((s) => s.features.includes(SESSIONS_AGENT_INTRODUCED_FEATURE));
  const botmuxHidden = useBotmuxHidden();
  const hideAgentIntroducedPref = useHideAgentIntroducedUnread(), [showHiddenAgentIntroduced, setShowHiddenAgentIntroduced] = useState(false), [agentIntroducedUnread, setAgentIntroducedUnread] = useState(0);
  const reportAgentIntroducedUnread = useCallback((n: number | undefined) => setAgentIntroducedUnread(n ?? 0), []);
  // an agent opened here is seen at once in the chips' numbers and By state's sections too, not only on its row, while
  // the list's last read still counts it Unread (lib/seen-outbox.ts heldCounts)
  const seenMarks = useStore((s) => s.seen);
  // and a parent whose unread side sessions were all seen here (the side rows held for its row, lib/use-child-sessions.ts)
  const heldAt = useHeldVersion();
  // eslint-disable-next-line react-hooks/exhaustive-deps -- heldAt: heldSidesOf reads the held rows, which it versions
  const holdCounts = useCallback((counts: ListCounts, rows: readonly Session[]) => heldCounts(counts, rows, seenMarks, Date.now(), heldSidesOf), [seenMarks, heldAt]);
  const [savedFilter, setFilter] = useState(() => agentFilter(storedValue("persona.agentFilter")));
  const [larkCount, setLarkCount] = useState<number>();
  const reportCounts = useCallback((counts: FilterCounts | undefined) => setLarkCount(counts?.feishu), []);
  const filter = (botmuxHidden || larkCount === 0) && savedFilter === "feishu" ? "all" : savedFilter;
  const chooseFilter = useCallback((f: AgentFilter) => {
    storeValue("persona.agentFilter", f);
    setFilter(f);
    if (f !== "unread") setShowHiddenAgentIntroduced(false);
    releaseAllSeen(needsSeenOf(runtimeAgents.getSnapshot().rows, getState().mutes));
    hover(null);
  }, [hover]);
  useReleaseSeenOnScope(dimFilters.machines.join("\u0000"), scope.id, () => {
    releaseAllSeen(needsSeenOf(runtimeAgents.getSnapshot().rows, getState().mutes));
  });
  const effectiveHideAgentIntroduced = hideAgentIntroducedPref && !showHiddenAgentIntroduced && agentIntroducedSupported;
  const quick = useMemo((): PagedQuickFilters | undefined => quickFilters || botmuxHidden ? {
    select: quickFilters ? (filter === "unread" && effectiveHideAgentIntroduced ? { state: "unread", agent_introduced: "0" } : QUICK_SELECT[filter]) : SHOW_ALL,
    exclude: botmuxHidden ? HIDE_BOTMUX : SHOW_ALL,
    onCounts: reportCounts,
    hideAgentIntroducedUnread: effectiveHideAgentIntroduced,
    onAgentIntroducedUnread: reportAgentIntroducedUnread,
    bar: (counts) => quickFilters ? <FilterBar selection={filter} counts={counts ?? NO_COUNTS} onChoose={chooseFilter} /> : null,
  } : undefined, [quickFilters, filter, effectiveHideAgentIntroduced, botmuxHidden, chooseFilter, reportCounts, reportAgentIntroducedUnread]);
  const groupsRef = useRef<HTMLDivElement>(null);
  // the words ⌘K's "Filter Agents list" put on the list, its search (#6589): only its words, which the hub matches as
  // text; the Filter menu's choices are the complete list's, so a chip shows here only what this list is narrowed by
  // the Filter's choices (and ⌘K's words) that the hub's paged read can express: the words as `q`, one computer as
  // `machine_id`; AgentsBlock draws the complete list for any other
  const listQuery = dimFilters.query;
  const narrowed = useMemo(() => pagedFilterOf(dimFilters) ?? {}, [dimFilters]);
  // The activity order (Settings › Agents), held still while the pointer or the keyboard is in the sidebar; off, the
  // hub pages newest first for its cursors but the sidebar presents the same stable herdr order as the complete list.
  const sort = useAgentSort();
  const rowStyle = useAgentRowStyle();
  const engaged = useSidebarEngaged(groupsRef);
  const byUpdate = sort === "updated" && grouping !== "state";
  const listMenu = useMenu();
  const machineOrder = useMemo(() => machines.map((m) => m.id), [machines]);
  // priority: the hub's rank, then the latest update (#18750); otherwise the stable structural order
  const rowOrder = useMemo(() => (sort === "priority" && grouping !== "state" ? { compare: priorityOrder() } : machineSessionPresentation(machines)), [machines, sort, grouping]);
  const rowNeedsYou = useCallback((s: Session) => s.view ? s.view.counted === true : runtimeNeedsYou(s) && !rowCards(getState().interactions, s.machine_id, s.session_id).heldOnly, []);
  const filterMenu = useAgentFilterMenu();
  const listButton = useRef<HTMLButtonElement>(null);
  const foldItem = useGroupFoldItem({ groups: groupsRef, onAction: () => hover(null), block: foldable ? { folded, toggle: toggleBlock } : undefined, flat: chatList });
  const listItems = [
    agentFilterItem(dimFilters, () => filterMenu.openAt(listButton.current)),
    ...(foldItem ? [foldItem] : []),
    ...agentListItems({ archives, hover, onNavigate, display: { value: displayValue, sort, rowStyle } }),
  ];
  const pagedHeldRows = useMemo(() => {
    if (listQuery.trim()) return [];
    return Object.values(visit.snapshots).filter((s) =>
      isHeldSeen(s, mutes, heldOrder)
      && (!botmuxHidden || !isBotmux(s))
      && (!(filter === "unread" && effectiveHideAgentIntroduced) || !isAgentIntroduced(s))
      && (!dimFilters.machines.length || dimFilters.machines.includes(s.machine_id))
      && !inFlightLaunchIds.has(runtimeIdentity(s))
      && !isMuted(s, mutes),
    );
  }, [visit.snapshots, mutes, heldOrder, botmuxHidden, filter, effectiveHideAgentIntroduced, dimFilters.machines, inFlightLaunchIds, listQuery]);
  const onPagedSectionRows = useCallback((rows: readonly Session[]) => {
    const currentMutes = getState().mutes;
    noteShownUnseen(needsSeenOf(rows, currentMutes), rows);
    holdNotedSeen(rows);
  }, []);
  const pagedHeld = useMemo((): HeldSeenGroups<Session> => ({
    rows: pagedHeldRows,
    sectionOf: (s) => {
      const place = heldPlace(s, heldOrder);
      return place === "just_finished" ? JUST_FINISHED_KEY : place;
    },
    groupOf: (s, dim) => heldGroupForSession(dim, runtimePlace(s), {
      spaceName: s.space_name,
      todoTitle: s.todo?.id ? (todoNames.title(s.todo.id) || s.todo.title) : undefined,
      catalog,
    }),
    onClear: (rows) => { releaseSeen(rows.map(agentKey)); hover(null); },
    onRows: onPagedSectionRows,
  }), [pagedHeldRows, heldOrder, todoNames, catalog, hover, onPagedSectionRows]);
  const pagedGrouping = useMemo(() => ({
    dimension: PAGED_DIMENSION[grouping],
    label: AGENT_GROUPINGS.find((g) => g.key === grouping)?.label ?? "",
    todos: todoNames,
    quick,
    // its sections follow the title row's fold-all, as the complete list's groups do
    foldScope: AGENTS_FOLD,
    rowOrder: byUpdate ? undefined : rowOrder,
    byUpdate,
    hold: engaged,
    filters: narrowed,
    bar: null,
    query: listQuery,
    // the to-dos' failure under the chips, lined up with the list's own errors below (the chips' row is padded)
    chips: <><PagedFilterChips filters={dimFilters} machines={machines} />{filter === "unread" && agentIntroducedUnread > 0 && <Suspense fallback={null}><AgentIntroducedUnreadControl count={agentIntroducedUnread} showing={showHiddenAgentIntroduced} onToggleShowing={() => setShowHiddenAgentIntroduced((v) => !v)} /></Suspense>}{todosUnread && <div className="-mx-1"><TodosUnread /></div>}</>,
    heldSeen: pagedHeld,
  }), [grouping, todoNames, groupings, chooseGrouping, quick, rowOrder, byUpdate, engaged, narrowed, listQuery, dimFilters, machines, filter, agentIntroducedUnread, showHiddenAgentIntroduced, todosUnread, pagedHeld]);
  const trimmedQuery = listQuery.trim();
  const quickSelect = quick?.select ?? SHOW_ALL;
  const quickExclude = quick?.exclude ?? SHOW_ALL;
  const tallyFilters = useMemo((): ListFilters => ({
    ...(trimmedQuery ? { q: trimmedQuery } : {}),
    ...quickSelect,
    ...narrowed,
    ...quickExclude,
  }), [trimmedQuery, quickSelect, narrowed, quickExclude]);
  const tallyScoped = Object.keys(tallyFilters).length > 0;
  const rootsMode = runtimeAgents.isRoots();
  const crossMode = runtimeAgents.isCrossMachineHierarchy();
  const tallyPath = `${RUNTIME_AGENTS_PATH}&${rootsMode ? `roots=1&${crossMode ? "cross_machine_hierarchy=1&" : ""}` : ""}${filterQuery(tallyFilters)}`;
  const [scopedTally, setScopedTally] = useState<{ path: string; counts: ListCounts } | null>(null);
  useEffect(() => {
    if (!folded || !tallyScoped) return;
    return followHinted<ListCounts>("sessions_list", tallyPath, (c) => {
      if (c?.state) setScopedTally({ path: tallyPath, counts: c });
    }, () => {});
  }, [folded, tallyScoped, tallyPath]);
  const tallyCounts = useMemo((): FoldedCounts => {
    const effective = tallyScoped
      ? (scopedTally?.path === tallyPath ? scopedTally.counts : null)
      : (rootAgents.counts && runtimeAgents.usesPageCounts() ? holdCounts(rootAgents.counts, rootRows) : rootAgents.counts);
    const base = effective ? boundedCounts(effective, false, effectiveHideAgentIntroduced) : { needs: 0, working: 0, waiting: 0, unread: 0 };
    const terms = trimmedQuery ? trimmedQuery.toLowerCase().split(/\s+/) : null;
    const pendingLaunches = (!quickSelect.state || quickSelect.state === "working") && quickSelect.waiting !== "1" && !quickSelect.pane_source
      ? launches.filter((l) =>
        isInFlightLaunch(l)
        && !l.session
        && (!dimFilters.machines.length || dimFilters.machines.includes(l.machineId))
        && (!terms || terms.every((term) => [l.text, l.nameHint, l.cwd, l.launcher, l.displayLauncher, l.displayEngine, l.model, l.displayModel, l.machineId, machines.find((m) => m.id === l.machineId)?.name].join("\n").toLowerCase().includes(term))),
      ).length
      : 0;
    return {
      needs_you: base.needs,
      working: base.working + pendingLaunches,
      bg_waiting: base.waiting,
      unread: base.unread,
    };
  }, [tallyScoped, scopedTally, tallyPath, rootAgents.counts, rootRows, holdCounts, effectiveHideAgentIntroduced, quickSelect, launches, dimFilters.machines, trimmedQuery, machines]);
  return <div data-sidebar-agents ref={groupsRef}>
    {/* the complete list's title row (#6662): the ⋯ with Filter, fold all, its sorts and the archived Agents, and "+" */}
    <div className={cx("group/sec relative", SESSION_LIST_STYLE.heading, TITLE_ROW_TOUCH)}>
      {foldable ? (
        <button type="button" aria-expanded={!folded} onClick={toggleBlock} className={`touch-hit relative z-10 flex min-w-0 flex-1 items-center gap-1 whitespace-nowrap text-left ${SECTION_TITLE}`}>
          <span className="min-w-0 truncate">Agents</span>
          <Icon name="chevron" size={10} stroke={2.4} className="shrink-0 transition-transform" style={{ ...sidebarFoldMotion(!folded), transform: folded ? "rotate(-90deg)" : "none" }} />
        </button>
      ) : (
        <span className={AGENTS_TITLE}>Agents</span>
      )}
      {folded && <StateTally counts={tallyCounts} />}
      {!folded && <PinnedAgentsButton onNavigate={onNavigate} />}
      {!folded && <AgentTreeButton active={activeKey === "agent-tree"} go={go} />}
      {!folded && <GroupingBar groupings={groupings} selection={grouping} onChoose={chooseGrouping} />}
      <ListMenuButton buttonRef={listButton} open={Boolean(listMenu.anchor || filterMenu.anchor)} onClick={listMenuClick(listMenu, filterMenu)} filter={{ filters: dimFilters, chatList }} />
      {add && <AgentsAdd onNewAgent={onNewAgent} onNavigate={onNavigate} className={TITLE_ICON_TOUCH} />}
    </div>
    {listMenu.anchor && <Menu anchor={listMenu.anchor} onClose={listMenu.close} align="right" items={listItems} />}
    <PagedFilterMenu menu={filterMenu} filters={dimFilters} machines={machines} chatList={chatList} onToggleChatList={() => { setChatList(!chatList); hover(null); }} />
    {!folded && <>
      <HerdrNotices />
      {launches.length > 0 && <Section title={t("sidebar.launching")} folded={launchesFolded} onToggle={toggleLaunches} right={<GroupCount n={launches.length} label={t("sidebar.launching_count", { count: launches.length })} />}>
        {launches.map((launch) => <NavRow key={launch.id} k={`s:${launch.machineId}/${launch.id}`} reg={reg} hover={hover} active={activeKey === `s:${launch.machineId}/${launch.id}`} to={{ name: "session", mid: launch.machineId, sid: launch.id }} go={go} icon={launch.phase === "failed" ? "retry" : "agent"} agent={launch.phase === "failed" ? undefined : launchDisplayEngine(launch)} label={launch.text || baseName(launch.cwd) || t("sidebar.launch_untitled")} hint={launch.phase === "failed" ? t("sidebar.launch_failed") : t("sidebar.launch_background")} />)}
      </Section>}
      <PagedSessionList root={runtimeAgents} path={RUNTIME_AGENTS_PATH} identity={runtimeIdentity} compare={runtimeOrder} removeIdentity={runtimeRemoval} parentOf={sideFold ? undefined : runtimeParentIdentity} excludeIdentities={inFlightLaunchIds} event="sessions_list" grouping={pagedGrouping}
        activeAt={runtimeActiveAt} needsYou={rowNeedsYou} isOpen={(s) => activeKey === `s:${s.machine_id}/${s.session_id}`}
        catalog={catalog} justFinished={justFinished} placeOf={runtimePlace} failureText={agentsReadFailed} holdCounts={holdCounts}
        machineOrder={machineOrder} label={(dimension, id) => dimension === "machine" ? machineWithHub(id, machines) : id}
        renderRow={(s, within, group) => {
          const k = `s:${s.machine_id}/${s.session_id}`;
          // under a group's heading the row leaves out what the heading says: its computer (a space of the catalog's sits
          // under its computer's heading, or the list has one computer, #13522), its space, its to-do
          const where = [within === "machine" || (within === "group" && group?.places[0]?.machine) ? "" : machineWithHub(s.machine_id, machines), within === "group" ? "" : s.space_name || baseName(s.cwd)];
          return <SessionRow s={s} k={k} reg={reg} hover={hover} active={activeKey === k} to={{ name: "session", mid: s.machine_id, sid: s.session_id }} go={go} onMenu={onRowMenu} hint={where.filter(Boolean).join(" · ")} showTodoTag={within !== "todo"} />;
        }} />
    </>}
    {rowMenu && <AgentRowMenu s={rowMenu.s} readSource={rowMenu.readSource} anchor={rowMenu.anchor} at={rowMenu.at} onClose={() => setRowMenu(null)} onRename={setRenaming} onDelete={setDeleting} onLinkTodo={setLinkTarget} />}
    {renaming && <RenameDialog open session={renaming} onClose={() => setRenaming(null)} />}
    {deleting && <DeleteSessionDialog open session={deleting} machineName={machineWithHub(deleting.machine_id, machines)} onClose={() => setDeleting(null)} />}
    <LinkTodoDialog open={Boolean(linkTarget)} session={linkTarget} onClose={closeLinkTarget} />
  </div>;
}


// Tab-scoped UI memory: a reload presents the same active/Idle membership, but a new tab starts from current activity.
// Undefined means no stored membership; a stored empty set is a deliberate all-Idle layout, not a new browser tab.
const ACTIVE_SPACES_KEY = "persona.agentActiveSpaces";
const SHOW_EMPTY_WORKSPACES_KEY = "persona.showEmptyWorkspaces";
const emptyWorkspaceListeners = new Set<() => void>();
let emptyWorkspacesFallback: boolean | null = null;
function readShowEmptyWorkspaces(): boolean {
  try {
    const stored = localStorage.getItem(SHOW_EMPTY_WORKSPACES_KEY);
    if (stored !== null) return stored === "1";
    return emptyWorkspacesFallback ?? false;
  } catch { return emptyWorkspacesFallback ?? false; }
}
function toggleShowEmptyWorkspacesPref() {
  const next = !readShowEmptyWorkspaces();
  try {
    localStorage.setItem(SHOW_EMPTY_WORKSPACES_KEY, next ? "1" : "0");
    emptyWorkspacesFallback = null;
  } catch {
    emptyWorkspacesFallback = next;
  }
  emptyWorkspaceListeners.forEach((fn) => fn());
}
function subscribeShowEmptyWorkspaces(listener: () => void): () => void {
  emptyWorkspaceListeners.add(listener);
  const onStorage = (e: StorageEvent) => { if (e.key === SHOW_EMPTY_WORKSPACES_KEY || e.key === null) listener(); };
  window.addEventListener("storage", onStorage);
  return () => { emptyWorkspaceListeners.delete(listener); window.removeEventListener("storage", onStorage); };
}
function useShowEmptyWorkspaces(): boolean {
  return useSyncExternalStore(subscribeShowEmptyWorkspaces, readShowEmptyWorkspaces, () => false);
}
// By repo's catalog projection lives in its own chunk so cold first screens (which default to By to-do) do not pay for
// it. Loaded once on demand without Suspense; stale-hash chunk failures reload once via PageBoundary's recovery and offer
// Reload on repeat failure instead of retrying a deleted hash forever.
type AgentReposMod = typeof import("../lib/agent-repos");
let agentReposLoader: () => Promise<AgentReposMod> = () => import("../lib/agent-repos");
let loadedAgentRepos: AgentReposMod | null = null;
let loadingAgentRepos: Promise<AgentReposMod> | null = null;
/** Tests: override the dynamic chunk loader and reset its cache. */
export function setAgentReposLoaderForTest(loader: (() => Promise<AgentReposMod>) | null) {
  agentReposLoader = loader ?? (() => import("../lib/agent-repos"));
  loadedAgentRepos = null;
  loadingAgentRepos = null;
}
function useAgentReposModule(enabled: boolean): { mod: AgentReposMod | null; error: { message: string; chunk: boolean } | null; retry: () => void } {
  const [mod, setMod] = useState<AgentReposMod | null>(() => loadedAgentRepos);
  const [error, setError] = useState<{ message: string; chunk: boolean } | null>(null);
  const [attempt, setAttempt] = useState(0);
  useEffect(() => {
    if (!enabled || mod) return;
    let live = true;
    const req = (loadingAgentRepos ??= agentReposLoader().then((m) => { loadedAgentRepos = m; return m; }));
    req.then(
      (m) => { if (live) { setError(null); setMod(m); } },
      (err: unknown) => {
        if (loadingAgentRepos === req) loadingAgentRepos = null;
        if (reloadForStaleChunk(err)) return;
        const chunk = isChunkError(err);
        reportBoundary(err, "sidebar_agent_repos", chunk);
        if (live) setError({ message: err instanceof Error ? err.message : String(err), chunk });
      },
    );
    return () => { live = false; };
  }, [enabled, mod, attempt]);
  const retry = useCallback(() => { setError(null); setAttempt((n) => n + 1); }, []);
  return enabled ? { mod, error, retry } : { mod: null, error: null, retry };
}
function retainedActiveSpaces(): ReadonlySet<string> | undefined {
  try {
    const stored = sessionStorage.getItem(ACTIVE_SPACES_KEY);
    if (stored === null) return undefined;
    const value: unknown = JSON.parse(stored);
    return Array.isArray(value) ? new Set(value.filter((key): key is string => typeof key === "string")) : undefined;
  } catch {
    return undefined;
  }
}

function LegacyAgentsBlock({ reg, hover, activeKey, go, onNewAgent, onNavigate, workspaceActions, add = true, foldable = false, grouping, hubUnreachable, chooseGrouping, dimFilters, chatList, displayValue, snapshot }: AgentsBlockProps & AgentsDisplayProps & { grouping: OrdinaryAgentGrouping; /** useHubUnreachable */ hubUnreachable: boolean; chooseGrouping: (g: AgentGrouping) => void; /** The last list, drawn until the hub answers: read only. */ snapshot?: AgentsSnapshot }) {
  // the current assistant's computers, agents and to-dos (all of them with one assistant)
  const scope = useScope();
  const sidebarMachines = useStore(selectSidebarMachines);
  // the ids of the current assistant's computers (null with one assistant): strings, so a push of a computer's load or
  // memory leaves them equal and doesn't draw the block again
  const ownIds = useStore((s) => (scope.several ? scoped(s.machines, scope).map((m) => m.id) : null));
  const machines = useMemo(() => {
    if (snapshot) return snapshot.machines;
    if (!ownIds) return sidebarMachines;
    const own = new Set(ownIds);
    return sidebarMachines.filter((m) => own.has(m.id));
  }, [ownIds, sidebarMachines, snapshot]);
  const structuralOrder = useMemo(() => machineSessionOrder(machines), [machines]);
  const pagedTransport = useStore((s) => s.features.includes(SESSIONS_LIST_FEATURE));
  // the whole block folds under its title in the sidebar (#2524); the phone's Agents page is the block, it doesn't
  // and opens by itself when ⌘K puts words on the list, so what was asked for is in view (#6589)
  const [blockFolded, toggleBlock] = useFolded("agents", false, { all: false, holds: dimFilters.query.trim() !== "" });
  const folded = foldable && blockFolded;
  const full = useFullAgentSessions(!folded || !pagedTransport);
  const { loaded, error: listError } = full;
  const every = snapshot?.sessions ?? full.sessions;
  const summaryAgents = useAgentSessions();
  const allLaunches = useStore((s) => s.launches);
  const launches = useMemo(() => Object.values(allLaunches).filter((launch) => launch.phase !== "ready"), [allLaunches]);
  // A session whose launch is still actively starting/sending is already listed under "Starting": keep it out of the
  // regular groups until handoff completes so it moves cleanly from Starting to Working without duplicating (#12380).
  const inFlightLaunchKeys = useMemo(() => {
    const keys = new Set<string>();
    for (const launch of launches) {
      if (isInFlightLaunch(launch) && launch.session) keys.add(`${launch.machineId}\u0000${launch.session.session_id}`);
    }
    return keys;
  }, [launches]);
  const [agents, previewAgents] = useMemo(() => {
    const visible = (rows: Session[]) => rows.filter((s) => isSidebarAgent(s) && (!inFlightLaunchKeys.size || !inFlightLaunchKeys.has(`${s.machine_id}\u0000${s.session_id}`)));
    const primary = folded && pagedTransport && !every.length ? summaryAgents : every;
    return [visible(primary), pagedTransport ? visible(summaryAgents) : []];
  }, [every, summaryAgents, pagedTransport, folded, inFlightLaunchKeys]);
  const all = useScoped(agents);
  const previewAll = useScoped(previewAgents);
  // the list as the hub has it now, kept for the next reload (lib/agents-snapshot.ts)
  useEffect(() => { if (!snapshot && loaded && !hubUnreachable) keepAgentsSnapshot(machines, agents); }, [snapshot, loaded, hubUnreachable, machines, agents]);
  const mutes = useStore((s) => s.mutes);
  const pins = useStore((s) => s.pins);
  const interactions = useStore((s) => s.interactions);
  const todos = useScopedTodos();
  const todosSupported = useStore((s) => s.todosSupported);
  const todosLoaded = useStore((s) => s.todosLoaded);
  const todosUnread = useTodosUnread();
  // The Filter menu's choices and the words ⌘K's "Filter Agents list" put on it (#6589): the list has no field of its own.
  // Both read the same always-available filter state from AgentsBlock.
  const setDimFilters = setAgentListFilters;
  // chat-list rows only for someone who picked them in the Filter menu; the grouped list is the default (#4397)
  const toggleChatList = () => {
    setChatList(!chatList);
    hover(null);
  };
  // Stable, so the memoized grouping bar skips store pushes that leave its props equal.
  const chooseGroupingOutOfChatList = useCallback((g: AgentGrouping) => {
    setChatList(false);
    chooseGrouping(g);
  }, [chooseGrouping]);
  // a hub without todos shows by machine, a by-todo choice kept for when it has them; to-dos that cannot be read, by
  // status until they can (TodosUnread says so). The chat list's rows are on no grouping and need no to-dos: it is
  // drawn as it is, with no word about them
  const todosFailed = !chatList && todosUnread && grouping === "todo" && todosSupported !== false;
  const shownGrouping = todosSupported === false && grouping === "todo" ? "machine" : todosFailed ? "state" : grouping;
  const catalog = useWorkspaceCatalog(shownGrouping === "repo");
  const agentRepos = useAgentReposModule(shownGrouping === "repo");
  const byTodo = shownGrouping === "todo" && !chatList;
  const { layout, board: serverBoard, foldChildren } = useTodoRead(scope, byTodo);
  const wantsV2Tree = byTodo && layout === true;
  const [v2Sidebar, setV2Sidebar] = useState<typeof import("../features/todos/board-sidebar-tree")>();
  useEffect(() => {
    if (!wantsV2Tree || v2Sidebar) return;
    let active = true;
    void import("../features/todos/board-sidebar-tree").then(
      (mod) => { if (active) setV2Sidebar(mod); },
      (err: unknown) => {
        if (active && !reloadForStaleChunk(err)) reportBoundary(err, "sidebar_todo_tree", isChunkError(err));
      },
    );
    return () => { active = false; };
  }, [wantsV2Tree, v2Sidebar]);
  const todoTreePending = byTodo && (layout === null || (wantsV2Tree && serverBoard !== null && !v2Sidebar));
  const olderClosed = useStore((s) => wantsV2Tree ? s.olderClosedTodos : undefined);
  const availableGroupings = useGroupings();
  // the title row's ⋯ (#2812): the archived Agents

  const listMenu = useMenu();
  // the quick filter ("All" / "Needs you" / "Unread" / "Working"), stacked on any grouping; what it showed when chosen stays (`kept`)
  const [savedFilter, setFilter] = useState(() => agentFilter(storedValue("persona.agentFilter")));
  const [kept, setKept] = useState<ReadonlySet<string>>(() => new Set());
  const showEmptyWorkspaces = useShowEmptyWorkspaces();
  const botmuxHidden = useBotmuxHidden();
  const hideAgentIntroducedPref = useHideAgentIntroducedUnread();
  const [showHiddenAgentIntroduced, setShowHiddenAgentIntroduced] = useState(false);
  const effectiveHideAgentIntroduced = hideAgentIntroducedPref && !showHiddenAgentIntroduced;
  // The activity order (Settings › Agents), held still while the pointer or the keyboard is in the sidebar; off, the
  // stable structural order of #11801. By status keeps its own order either way.
  const sort = useAgentSort();
  const rowStyle = useAgentRowStyle();
  const groupsRef = useRef<HTMLDivElement>(null);
  const engaged = useSidebarEngaged(groupsRef);
  const byUpdate = sort === "updated" && shownGrouping !== "state";
  const activityDates = useActivityDates(agents, engaged);
  const activityRanks = useActivityRanks(agents, engaged);
  const activity = useMemo(() => activityOrder(activityDates), [activityDates]);
  const byPriority = useMemo(() => priorityOrder(activityRanks, activityDates), [activityRanks, activityDates]);
  // By status keeps its own order; priority sorts every other grouping (#18750): its rows, and its sections inside each
  // machine (spaces, tabs, repositories) by their most urgent agent, as the phone's list does
  const priorityOn = sort === "priority" && shownGrouping !== "state";
  // the hub's order of the spaces, the iPhone's (#19150): By machine takes it where the hub sends one
  const spaceOrder = useSpaceOrder(priorityOn);
  const priority = useMemo(() => (priorityOn ? priorityTrees(activityRanks, activityDates, spaceOrder) : undefined), [priorityOn, activityRanks, activityDates, spaceOrder]);
  const rowOrder = byUpdate ? activity.byUpdated : priorityOn ? byPriority : structuralOrder;
  const listed = useMemo(() => heldAsWorking(withoutBotmux(all, botmuxHidden), interactions), [all, botmuxHidden, interactions]);
  const previewListed = useMemo(() => [...withoutBotmux(previewAll, botmuxHidden)].sort(rowOrder), [previewAll, botmuxHidden, rowOrder]);
  const facets = useMemo(() => buildAgentFacets(listed, machines, pins), [listed, machines, pins]);
  const dimActive = hasActiveDimensionFilters(dimFilters);
  const clock = useNow(60_000, dimActive);
  const evalCtx = useMemo(() => ({ machines, pins, interactions, now: Date.now() }), [listed, dimFilters, machines, pins, interactions, clock]);
  const { sessions: dimFiltered, plan: searchPlan } = useMemo(
    () => applyDimensionFilters(listed, dimFilters, evalCtx, facets),
    [listed, dimFilters, evalCtx, facets],
  );
  // A host pin keeps its saved conversations in the repository tree, including ones older than Recent's 40 rows.
  const { live, recent: offline } = useMemo(() => splitAgentSessions(dimFiltered, machines,
    shownGrouping === "repo" && !chatList && agentRepos.mod ? (s) => agentRepos.mod!.hasWorkspacePin(s, catalog.workspaces, catalog.manager) : undefined),
  [dimFiltered, machines, shownGrouping, chatList, catalog, agentRepos.mod]);
  const filter = savedFilter === "feishu" && !live.some((s) => matchesFilter(s, "feishu", mutes)) ? "all" : savedFilter;
  const visit = useSeenVisit();
  const heldOrder = useMemo(() => heldOrderFor(visit), [visit]);
  const needsSeen = useMemo(() => needsSeenOf(live, mutes), [live, mutes]);
  useEffect(() => {
    noteShownUnseen(needsSeen, live);
  }, [needsSeen, live]);
  const matching = useMemo(() => matchingKeys(live, filter, mutes, effectiveHideAgentIntroduced), [live, filter, mutes, effectiveHideAgentIntroduced]);
  const seeded = useRef<number>(null);
  const lastHiddenMode = useRef(effectiveHideAgentIntroduced);
  useLayoutEffect(() => {
    // a filter saved in this browser starts from what it matches once the list has loaded; while chosen, newly matching rows join `kept` (#12585)
    if (!loaded) return;
    if (seeded.current !== visit.generation || (filter === "unread" && lastHiddenMode.current !== effectiveHideAgentIntroduced)) {
      seeded.current = visit.generation;
      lastHiddenMode.current = effectiveHideAgentIntroduced;
      setKept(matching);
      return;
    }
    lastHiddenMode.current = effectiveHideAgentIntroduced;
    if (filter !== "all") setKept((cur) => extendKept(cur, matching));
  }, [loaded, filter, matching, visit.generation, effectiveHideAgentIntroduced]);
  const filtered = filter !== "all" || dimActive;
  const sidebarTerminals = useSidebarTerminals();
  // Shells with no Agent sit alongside Agents in their workspace only when Settings › Appearance › Show terminals in
  // sidebar is on (#14893 drew them whenever the hub had terminal panes, so a workspace of idle prompts filled the
  // list). The quick filters describe Agents only.
  const wantsShells = sidebarTerminals && !chatList && filter === "all" && (shownGrouping === "machine" || shownGrouping === "space");
  const { listing: panes, refresh: refreshPanes } = usePanes(machines, wantsShells);
  const visibleShellTrees = useMemo(() => {
    if (!wantsShells) return undefined;
    const machineFilter = dimFilters.machines.length > 0 ? new Set(dimFilters.machines) : null;
    const query = dimFilters.query.trim();
    const out: Record<string, TermSpace[]> = {};
    for (const m of machines) {
      if (machineFilter && !machineFilter.has(m.id)) continue;
      let spaces = shellsOnly(buildTerminalTree(panes[m.id]?.data, []));
      if (query) spaces = filterTerminalTree(spaces, query, machineWithHub(m.id, machines));
      if (spaces.length > 0) out[m.id] = spaces;
    }
    return Object.keys(out).length ? out : undefined;
  }, [wantsShells, machines, panes, dimFilters.machines, dimFilters.query]);
  const { needs, unread, working, bg_waiting, feishu, terminal, agent_introduced_unread: legacyAgentIntroducedUnread = 0 } = useMemo(() => filterCounts(live, mutes, effectiveHideAgentIntroduced), [live, mutes, effectiveHideAgentIntroduced]);
  // A session can change its text or timestamp without changing any filter's count.
  const filterTotals = useMemo(() => ({ needs, unread, working, bg_waiting, feishu, terminal }), [needs, unread, working, bg_waiting, feishu, terminal]);
  const shown = useMemo(() => applyFilter(live, filter, mutes, kept, effectiveHideAgentIntroduced), [live, filter, mutes, kept, effectiveHideAgentIntroduced]);
  // a pinned agent shows once, under "Pinned" (an offline one too, unless a filter is on); the groups below are the rest
  const pinnedAgents = useMemo(() => pinnedSessions(filter !== "all" ? shown : [...shown, ...offline], pins), [filter, shown, offline, pins]);
  const unpinned = useMemo(() => {
    const keys = new Set(pinnedAgents.map(agentKey));
    return keys.size ? shown.filter((s) => !keys.has(agentKey(s))) : shown;
  }, [shown, pinnedAgents]);
  const chatListUnpinned = useMemo(() => [...unpinned].sort(rowOrder), [unpinned, rowOrder]);
  const recent = useMemo(() => (filter !== "all" ? [] : offline.filter((s) => !pinnedAgents.some((p) => agentKey(p) === agentKey(s)))), [filter, offline, pinnedAgents]);
  const { spaces, loose } = useMemo(() => {
    const built = buildSpaces(unpinned, machines);
    const placed = { spaces: built.spaces.map((sp) => ({ ...sp, sessions: [...sp.sessions].sort(rowOrder) })), loose: [...built.loose].sort(rowOrder) };
    return byUpdate ? activity.projectsByUpdate(placed) : priority ? priority.projects(placed) : placed;
  }, [unpinned, machines, rowOrder, byUpdate, activity, priority]);
  const groups = useMemo(() => {
    if (shownGrouping === "space" || shownGrouping === "repo" || shownGrouping === "machine") return [];
    if (shownGrouping === "todo") return [];
    return buildAgentGroups(unpinned, machines, "state", mutes, undefined, heldOrder);
  }, [unpinned, machines, shownGrouping, mutes, todos, rowOrder, heldOrder]);
  // by todo waits for the first GET /todos: the socket pushes the sessions before it answers, and a tree drawn without
  // the todos puts every agent under No to-do for a moment, then moves them under their todos (#2812); the chat list's
  // rows are drawn at once
  const todosPending = !chatList && shownGrouping === "todo" && !todosLoaded;
  // The first summary page can orient the owner while the complete baseline is read. By to-do still waits for its
  // grouping input; neutral rows never invent provisional groups or counts, and the complete tree replaces them at once.
  const loadingPreview = !loaded && !todosPending && !chatList && !filtered && !hubUnreachable && !listError && previewListed.length > 0;
  // Keep showing progress until the grouping inputs and session list are ready. On an older hub the socket's rows
  // can already be shown while the first GET /sessions is still in flight (#2812).
  const listNote = snapshot ? null : hubUnreachable ? <p className="px-2 py-1 text-xs leading-normal text-ink-3">{t("sidebar.agents_offline")}</p>
    : !loaded && listError ? <ListError text={agentsReadFailed(listError)} onRetry={retryFullAgentSessions} />
    : shownGrouping === "repo" && !chatList && agentRepos.error ? (
      agentRepos.error.chunk
        ? <ListError text={t("pageboundary.chunk_title")} action={t("pageboundary.reload")} onRetry={reloadPage} />
        : <ListError text={agentsReadFailed(agentRepos.error.message)} onRetry={agentRepos.retry} />
    )
    : todosPending || todoTreePending || (shownGrouping === "repo" && !chatList && !agentRepos.mod) || (!loaded && every.length === 0) ? <p className="px-2 py-1 text-[12px] text-ink-3">{t("sidebar.loading")}</p>
    : null;
  // Only inputs the tree reads rebuild it; unchanged nodes keep their objects so their rows' memo holds.
  const lastTodoTree = useRef<TodoTree | undefined>(undefined);
  // its groups of agents on no to-do are listed only when they hold one: an empty "Not on a to-do 0" under every list
  // said what would be there (#6458) each time, the ⓘ beside a group's title says it when there is something
  const keepEmptyGroups = false;
  const todoTree = useMemo(() => {
    if (shownGrouping !== "todo" || !todosLoaded || todoTreePending) return undefined;
    const options = { keepEmpty: keepEmptyGroups, compareSessions: rowOrder };
    const now = Date.now();
    const built = wantsV2Tree && v2Sidebar
      ? v2Sidebar.buildV2SidebarTree(unpinned, machines, todos, mutes, now, { ...options, board: serverBoard, foldChildren, olderClosed })
      : buildTodoTree(unpinned, machines, todos, mutes, now, options);
    return shareTree(lastTodoTree.current, byUpdate ? activity.todoTreeByUpdate(built) : built);
  }, [unpinned, machines, shownGrouping, mutes, todos, todosLoaded, keepEmptyGroups, rowOrder, byUpdate, activity, wantsV2Tree, v2Sidebar, foldChildren, serverBoard, olderClosed, todoTreePending]);
  lastTodoTree.current = todoTree;
  const repoMachines = useMemo(() => {
    if (shownGrouping !== "repo" || !agentRepos.mod) return [];
    const built = agentRepos.mod.buildRepoMachineTree(unpinned, machines, { ...catalog, hiddenSources: botmuxHidden ? ["botmux"] : undefined, navigationSessions: [...shown, ...pinnedAgents.filter((p) => !shown.includes(p))], hideEmpty: filtered, showEmptyWorkspaces, compareSessions: rowOrder });
    return byUpdate ? activity.repoMachinesByUpdate(built) : priority ? priority.repoMachines(built) : built;
  }, [unpinned, machines, shownGrouping, agentRepos.mod, catalog, shown, pinnedAgents, filtered, showEmptyWorkspaces, botmuxHidden, rowOrder, byUpdate, activity, priority]);
  const machineTree = useMemo(() => {
    if (shownGrouping !== "machine") return [];
    const built = buildMachineTree(machines, unpinned, {
      pins,
      hideEmpty: filtered,
      keepMachine: visibleShellTrees ? (id) => Boolean(visibleShellTrees[id]?.length) : undefined,
    });
    return byUpdate ? activity.machineTreeByUpdate(built) : priority ? priority.machineTree(built) : built;
  }, [shownGrouping, machines, unpinned, pins, filtered, visibleShellTrees, byUpdate, activity, priority]);
  // by todo a group mixes hosts (herdr, botmux…): when the list has more than one, rows outside herdr name theirs (#1836)
  const mixedHosts = useMemo(() => shownGrouping === "todo" && hostsOf(live).size > 1, [shownGrouping, live]);
  const unreadShown = filter === "unread" ? unreadOf(shown) : [];
  // Stable event handlers read the last committed list, including pushes received since the bar last rendered.
  const filterInputs = useRef({ live, mutes, needsSeen, hideAgentIntroducedPref });
  useLayoutEffect(() => { filterInputs.current = { live, mutes, needsSeen, hideAgentIntroducedPref }; }, [live, mutes, needsSeen, hideAgentIntroducedPref]);
  const choose = useCallback((f: AgentFilter) => {
    storeValue("persona.agentFilter", f);
    setFilter(f);
    if (f !== "unread") setShowHiddenAgentIntroduced(false);
    const hideNext = f === "unread" ? filterInputs.current.hideAgentIntroducedPref : false;
    setKept(matchingKeys(filterInputs.current.live, f, filterInputs.current.mutes, hideNext));
    releaseAllSeen(filterInputs.current.needsSeen);
    hover(null);
  }, [hover]);
  useReleaseSeenOnScope(dimFilters.machines.join("\u0000"), scope.id, (machineChanged) => {
    if (machineChanged) setKept(new Set());
    releaseAllSeen(filterInputs.current.needsSeen);
  });
  const clearSectionSeen = useCallback((keys: string[]) => {
    releaseSeen(keys);
    setKept((cur) => removeKept(cur, keys));
    hover(null);
  }, [hover]);
  const [rowMenu, setRowMenu] = useState<{ s: Session; anchor: HTMLElement; at?: MenuAt; readSource?: () => Session | undefined } | null>(null);
  const [spaceMenu, setSpaceMenu] = useState<{ sp: Space; anchor: HTMLElement; at?: MenuAt; fold?: MenuNode["fold"] } | null>(null);
  const [nodeMenu, setNodeMenu] = useState<{ node: MenuNode; at: MenuAt; header?: string } | null>(null);
  const [renaming, setRenaming] = useState<Session | null>(null);
  const [renamingSpace, setRenamingSpace] = useState<Session | null>(null);
  const [deleting, setDeleting] = useState<Session | null>(null);
  const archives = useStore((s) => s.features.includes(AGENT_ARCHIVES_FEATURE));
  const [confirmSeen, setConfirmSeen] = useState<{ list: Session[]; release?: Session[] } | null>(null);
  // stable, like `go`: every row gets it, and a new one each render would re-render them all (SessionRow's memo)
  const onRowMenu = useCallback<RowMenuFn>((s, anchor, at, readSource) => setRowMenu((m) => (!at && m?.anchor === anchor ? null : { s, anchor, at, readSource })), []);
  // stable too: TabRow builds the menu of a tab with several panes on onNodeMenu, and that menu is its lead row's onMenu
  const spaceClose = useStore((s) => s.features.includes(SPACE_CLOSE_FEATURE));
  const onSpaceMenu = useCallback<SpaceMenuFn>((sp, anchor, at, fold) => setSpaceMenu((m) => (!at && m?.anchor === anchor ? null : { sp, anchor, at, fold })), []);
  const onNodeMenu = useCallback<NodeMenuFn>((node, at, header, toggle) => setNodeMenu((m) => (toggle && m?.at.anchor && m.at.anchor === at.anchor ? null : { node, at, header })), []);
  const [recentFolded, toggleRecent] = useFolded("recent", true, { holds: holdsRow(recent, activeKey), scope: AGENTS_FOLD });
  const [idleFolded, toggleIdle] = useFolded("idle-spaces", true, { scope: AGENTS_FOLD });
  const [pinnedFolded, togglePinned] = useFolded("agents-pinned", false, { holds: holdsRow(pinnedAgents, activeKey), scope: AGENTS_FOLD });
  const [launchesFolded, toggleLaunches] = useFolded("agents-launching", false, { holds: launches.some((l) => activeKey === `s:${l.machineId}/${l.id}`), scope: AGENTS_FOLD });
  const [showAllRecent, setShowAllRecent] = useState(false);
  const recentShown = showAllRecent ? recent : firstAndCurrent(recent, 8, (s) => rowKey(s) === activeKey);
  const recentState = worstTreeState(recent.map(agentTreeState));
  const recentRows = (
    <>
      <WindowedRows items={recentShown} holds={(s) => rowKey(s) === activeKey} render={(s) => (
        <SessionRow key={s.session_id} s={s} k={`s:${s.machine_id}/${s.session_id}`} reg={reg} hover={hover} active={activeKey === `s:${s.machine_id}/${s.session_id}`} to={{ name: "session", mid: s.machine_id, sid: s.session_id }} go={go} onMenu={onRowMenu} />
      )} />
      {recent.length > 8 && (
        <button type="button" onClick={() => setShowAllRecent((x) => !x)} className="relative z-10 w-full rounded-[7px] px-2 py-1 text-left text-[12px] text-ink-3 hover:text-ink-2 [@media(pointer:coarse)]:min-h-11">
          {showAllRecent ? t("sidebar.show_less") : t("sidebar.show_more", { count: recent.length - recentShown.length })}
        </button>
      )}
    </>
  );
  const [linkTargetSession, setLinkTargetSession] = useState<Session | undefined>();
  const [linkTargetSpace, setLinkTargetSpace] = useState<LinkTargetSpace | undefined>();
  const closeLinkSession = useCallback(() => setLinkTargetSession(undefined), []);
  const closeLinkSpace = useCallback(() => setLinkTargetSpace(undefined), []);
  const closeMarkSeen = useCallback(() => setConfirmSeen(null), []);
  const clearKept = useCallback(() => setKept(new Set()), []);

  // With no stored membership a new tab derives the current busy layout. Once membership exists, ordinary working does
  // not pull an Idle workspace out of its section. Attention still does: needs-you, unread, replies, Just finished and
  // background waits, as does opening a row. Quieting an already active workspace leaves its membership alone.
  const retainedActive = useRef<{ value: ReadonlySet<string> | undefined } | undefined>(undefined);
  if (retainedActive.current === undefined) retainedActive.current = { value: retainedActiveSpaces() };
  const storedActive = retainedActive.current.value;
  const busy = (sp: Space) => sp.sessions.some((s) => {
    const selected = activeKey === `s:${s.machine_id}/${s.session_id}`;
    if (storedActive === undefined) return !isQuiet(s, mutes, heldOrder) || selected;
    const state = stateOf(s);
    return selected || (!isQuiet(s, mutes, heldOrder) && (state !== "working" || backgroundWaiting(s)));
  });
  // pinned spaces lead; under a quick filter nothing folds into "Idle spaces"
  const arrangedSpaces = arrangeSpaces(spaces, { pins, mutes, filtered, busy, retainedActive: storedActive });
  // A temporary filter or another grouping is not a presentation of this list and must not replace its membership.
  useLayoutEffect(() => {
    if (!loaded || filtered || shownGrouping !== "space") return;
    const keys = arrangedSpaces.active.map((sp) => sp.key);
    retainedActive.current = { value: new Set(keys) };
    try {
      const value = JSON.stringify(keys);
      if (sessionStorage.getItem(ACTIVE_SPACES_KEY) !== value) sessionStorage.setItem(ACTIVE_SPACES_KEY, value);
    } catch { /* A blocked or full store still keeps this mount's in-memory placement. */ }
  }, [arrangedSpaces, filtered, shownGrouping, loaded]);
  const { active, idle } = arrangedSpaces;
  // `held`: the pointer over the list or focus in it (#11801): busy and idle keep their members while it lasts
  const tree = { machines, reg, hover, activeKey, go, mutes, onSpaceMenu, onRowMenu, onNodeMenu, onNavigate, held: engaged, stale: Boolean(snapshot) };

  // the list menu, the paged list's too (agentListItems): the Filter and Collapse all / Expand all first
  const filterMenu = useAgentFilterMenu();
  const listButton = useRef<HTMLButtonElement>(null);
  const foldItem = useGroupFoldItem({ groups: groupsRef, onAction: () => hover(null), block: foldable ? { folded, toggle: toggleBlock } : undefined, flat: chatList });
  const listItems = [
    agentFilterItem(dimFilters, () => filterMenu.openAt(listButton.current)),
    ...(foldItem ? [foldItem] : []),
    ...agentListItems({
      archives, hover, onNavigate,
      display: { value: displayValue, sort, rowStyle },
      emptyWorkspaces: shownGrouping === "repo" && !chatList ? { show: showEmptyWorkspaces, onToggle: toggleShowEmptyWorkspacesPref } : undefined,
    }),
  ];

  return (
    <div data-sidebar-agents ref={groupsRef}>
    <SidebarGroup className="mt-3" heading={
      <div data-sidebar-agents-controls className="pb-1">
      {/* the sidebar's top-level heading box (#10637): its controls never make it taller than Pages' or Persona chats' */}
      <div className={cx("group/sec relative flex sidebar-heading items-center gap-1 px-2", TITLE_ROW_TOUCH)}>
        {foldable ? (
          <button type="button" aria-expanded={!folded} onClick={toggleBlock} className={`touch-hit relative z-10 flex min-w-0 flex-1 items-center gap-1 whitespace-nowrap text-left ${SECTION_TITLE}`}>
            <span className="min-w-0 truncate">Agents</span>
            <Icon name="chevron" size={10} stroke={2.4} className="shrink-0 transition-transform" style={{ ...sidebarFoldMotion(!folded), transform: folded ? "rotate(-90deg)" : "none" }} />
          </button>
        ) : (
          <span className={AGENTS_TITLE}>Agents</span>
        )}
        {folded && <SessionTally sessions={live} folded />}
        {!folded && <PinnedAgentsButton onNavigate={onNavigate} />}
        {!folded && <AgentTreeButton active={activeKey === "agent-tree"} go={go} />}
        {!folded && <GroupingBar groupings={availableGroupings} selection={shownGrouping} onChoose={chooseGroupingOutOfChatList} />}
        {/* Filter and fold all are rows of the ⋯ (2026-12-02), which carries the filters' count (#6589) */}
        <ListMenuButton buttonRef={listButton} open={Boolean(listMenu.anchor || filterMenu.anchor)} onClick={listMenuClick(listMenu, filterMenu)} filter={{ filters: dimFilters, chatList }} />
        {add && !snapshot && <AgentsAdd onNewAgent={onNewAgent} onNavigate={onNavigate} className={TITLE_ICON_TOUCH} />}
      </div>
      <Collapse open={!folded} sidebarFold>
        <FilterBar selection={filter} counts={filterTotals} onChoose={choose} />
      </Collapse>
      </div>
    }>
      {listMenu.anchor && <Menu anchor={listMenu.anchor} onClose={listMenu.close} align="right" items={listItems} />}
      <AgentFilterMenuHost menu={filterMenu} filters={dimFilters} onChange={setDimFilters} facets={facets} chatList={chatList} onToggleChatList={toggleChatList} />
      <FoldScope.Provider value={AGENTS_FOLD}>
      <Collapse open={!folded} sidebarFold unclipped>
      <div inert={folded || undefined} className={snapshot && !loadingPreview ? "opacity-80" : undefined}>
      {snapshot && !loadingPreview && <SnapshotNote at={snapshot.at} offline={hubUnreachable} />}
      {/* what filters the list, only while something does: the chips and Reset, Search as Code's plan bar */}
      <AgentFilterChips filters={dimFilters} onChange={setDimFilters} facets={facets} plan={searchPlan} />
      {filter === "unread" && legacyAgentIntroducedUnread > 0 && <Suspense fallback={null}><AgentIntroducedUnreadControl count={legacyAgentIntroducedUnread} showing={showHiddenAgentIntroduced} onToggleShowing={() => setShowHiddenAgentIntroduced((v) => !v)} /></Suspense>}
      {/* "herdr is not running on <computer>" with "Start" (#1916): before a message to an agent there fails */}
      {/* a GitHub star, once this browser started enough Agents and nothing waits (#5761) */}
      {!folded && <HerdrNotices />}

      {unreadShown.length > 0 && !snapshot && (
        <button type="button" onClick={() => setConfirmSeen({ list: unreadShown, release: shown })} className="relative z-10 mt-1 flex w-full items-center gap-2 rounded-[7px] px-2 sidebar-row text-left transition-[background-color,transform] duration-100 hover:bg-hover active:scale-[0.98] [@media(pointer:coarse)]:min-h-11">
          <span className="flex size-3.5 shrink-0 items-center justify-center text-green"><Icon name="check" size={13} stroke={2.4} /></span>
          <span className="min-w-0 flex-1 truncate text-[13px] text-ink">{markAllSeenLabel()}</span>
          <span className="shrink-0 text-[11px] whitespace-nowrap text-ink-3 tabular-nums">{stateCount("unread", unreadShown.length)}</span>
        </button>
      )}

      {todosFailed && <TodosUnread />}

      {!listNote && filtered && shown.length === 0 && pinnedAgents.length === 0 && !visibleShellTrees && (
        <div className="mt-2 flex items-center gap-2 px-2 py-1.5 text-[12px] text-ink-3">
          <span className="min-w-0 flex-1 truncate">{filter !== "all" ? t("sidebar.filter_empty", { filter: AGENT_FILTERS.find((f) => f.key === filter)!.label }) : t("sidebar.no_match")}</span>
          <button type="button" onClick={() => { choose("all"); setDimFilters(DEFAULT_DIMENSION_FILTERS); }} className="touch-hit relative z-10 shrink-0 whitespace-nowrap rounded-control px-1.5 py-0.5 text-[12px] font-medium text-accent-ink hover:bg-hover">{t("sidebar.show_all")}</button>
        </div>
      )}

      {pinnedAgents.length > 0 && (
        <Section title={<span className="flex items-center gap-1"><Icon name="pin" size={10} stroke={2.2} />{t("sidebar.pinned_section")}</span>} folded={pinnedFolded} onToggle={togglePinned} right={<SessionTally sessions={pinnedAgents} folded={pinnedFolded} />}>
          {/* the rows on one rounded fill, no frame and no rules between them, as the phone's groups */}
          <InGroupFill.Provider value={rowStyle !== "cards"}>
          <div className={groupFill(rowStyle)}>
          {pinnedAgents.map((s) => {
            const key = `s:${s.machine_id}/${s.session_id}`;
            if (chatList) {
              return <AgentChatListRow key={key} s={s} k={key} reg={reg} hover={hover} active={activeKey === key} to={{ name: "session", mid: s.machine_id, sid: s.session_id }} go={go} pinned mutes={mutes} filters={dimFilters} ctx={evalCtx} onMenu={onRowMenu} />;
            }
            return <SessionRow key={key} s={s} k={key} reg={reg} hover={hover} active={activeKey === key} to={{ name: "session", mid: s.machine_id, sid: s.session_id }} go={go} onMenu={onRowMenu} />;
          })}
          </div>
          </InGroupFill.Provider>
        </Section>
      )}

      {launches.length > 0 && <Section title={t("sidebar.launching")} folded={launchesFolded} onToggle={toggleLaunches} right={<GroupCount n={launches.length} label={t("sidebar.launching_count", { count: launches.length })} />}>
        {launches.map((launch) => <NavRow key={launch.id} k={`s:${launch.machineId}/${launch.id}`} reg={reg} hover={hover} active={activeKey === `s:${launch.machineId}/${launch.id}`} to={{ name: "session", mid: launch.machineId, sid: launch.id }} go={go} icon={launch.phase === "failed" ? "retry" : "agent"} agent={launch.phase === "failed" ? undefined : launchDisplayEngine(launch)} label={launch.text || baseName(launch.cwd) || t("sidebar.launch_untitled")} hint={launch.phase === "failed" ? t("sidebar.launch_failed") : t("sidebar.launch_background")} />)}
      </Section>}

      {loadingPreview ? <>
        {listNote}
        <div data-agents-preview className="mt-1 flex flex-col gap-px">
          <WindowedRows items={previewListed} holds={(s) => rowKey(s) === activeKey} render={(s) => (
            <SessionRow key={s.session_id} s={s} k={`s:${s.machine_id}/${s.session_id}`} reg={reg} hover={hover} active={activeKey === `s:${s.machine_id}/${s.session_id}`} to={{ name: "session", mid: s.machine_id, sid: s.session_id }} go={go} onMenu={onRowMenu} />
          )} />
        </div>
      </> : listNote ?? (chatList ? (
        <div className="mt-1 flex flex-col gap-1" data-testid="agent-chatlist-section">
          <WindowedRows items={chatListUnpinned} holds={(s) => rowKey(s) === activeKey} render={(s) => {
            const key = `s:${s.machine_id}/${s.session_id}`;
            return <AgentChatListRow key={key} s={s} k={key} reg={reg} hover={hover} active={activeKey === key} to={{ name: "session", mid: s.machine_id, sid: s.session_id }} go={go} pinned={false} mutes={mutes} filters={dimFilters} ctx={evalCtx} onMenu={onRowMenu} />;
          }} />
        </div>
      ) : shownGrouping === "space" ? <>
      {active.map((sp) => {
        const matched = visibleShellTrees?.[sp.machineId]?.filter((ts) => ts.label === sp.name);
        const online = machines.find((m) => m.id === sp.machineId)?.online !== false;
        return <SpaceSection key={sp.key} sp={sp} machineName={machines.length > 1 ? machineWithHub(sp.machineId, machines) : undefined} shells={matched?.length ? matched : undefined} online={online} reg={reg} hover={hover} activeKey={activeKey} go={go} pinned={isSpacePinned(sp.machineId, sp.name, pins)} muted={isSpaceMuted(sp, mutes)} onMenu={onSpaceMenu} onRowMenu={onRowMenu} onNodeMenu={onNodeMenu} onNavigate={onNavigate} />;
      })}
      {visibleShellTrees && machines.flatMap((m) =>
        (visibleShellTrees[m.id] ?? [])
          .filter((ts) => !active.some((sp) => sp.machineId === m.id && sp.name === ts.label))
          .map((ts) => (
            <ShellSpaceSection
              key={`shell:${m.id}/${ts.host}:${ts.id}`}
              mid={m.id}
              online={m.online}
              sp={ts}
              machineName={machines.length > 1 ? machineWithHub(m.id, machines) : undefined}
              reg={reg}
              hover={hover}
              activeKey={activeKey}
              go={go}
              onNodeMenu={onNodeMenu}
            />
          )),
      )}

      {idle.length > 0 && (
        <Section title={t("sidebar.idle_spaces", { count: idle.length })} folded={idleFolded} onToggle={toggleIdle}>
          <WindowedRows items={idle.flatMap((sp) => sp.sessions.map((s) => ({ sp, s })))} holds={({ s }) => rowKey(s) === activeKey} render={({ sp, s }) => {
            const fallback = sp.sessions.length > 1 && tabLabel(s);
            return <SessionRow key={s.session_id} s={s} k={`s:${s.machine_id}/${s.session_id}`} reg={reg} hover={hover} active={activeKey === `s:${s.machine_id}/${s.session_id}`} to={{ name: "session", mid: s.machine_id, sid: s.session_id }} go={go} tabFallback={fallback ? `${sp.name} › ${fallback}` : undefined} onMenu={onRowMenu} />;
          }} />
        </Section>
      )}

      {loose.length > 0 && <LooseSection sessions={loose} reg={reg} hover={hover} activeKey={activeKey} go={go} onRowMenu={onRowMenu} />}

      </> : shownGrouping === "machine" ? machineTree.map((m) => (
        <MachineSection key={m.key} m={m} shells={visibleShellTrees?.[m.machine.id]} {...tree} />
      )) : shownGrouping === "repo" ? (
        repoMachines.map((m) => (
          <RepoMachineSection key={m.key} m={m} flat={repoMachines.length <= 1} machines={machines} reg={reg} hover={hover} activeKey={activeKey} go={go} onRowMenu={onRowMenu} {...workspaceActions} />
        ))
      ) : todoTreePending ? null : todoTree ? (
        <TodoTreeView tree={todoTree} showHost={mixedHosts} reg={reg} hover={hover} activeKey={activeKey} go={go} onRowMenu={onRowMenu} onNavigate={onNavigate} after={recent.length > 0 && (
          // "By to-do" draws "Recent (not running)" as a row like its to-dos' and groups' (#6458); its name says what it
          // holds, so no ⓘ, and like under the other groupings it is listed only with something in it (#6447, the owner)
          <GroupBranch branch="recent" name={t("sidebar.recent")} icon="history" n={recent.length} state={recentState} label={agentGroupLabel(recent, recentState)} folded={recentFolded} onToggle={toggleRecent}>
            {recentRows}
          </GroupBranch>
        )} />
      ) : groups.map((group) => (
        <AgentSection key={group.key} group={group} byTodo={shownGrouping === "todo"} showHost={mixedHosts} reg={reg} hover={hover} activeKey={activeKey} go={go} onRowMenu={onRowMenu} onNavigate={onNavigate} onClearSeen={clearSectionSeen} />
      )))}

      {recent.length > 0 && !todoTree && (
        <Section title={t("sidebar.recent")} folded={recentFolded} onToggle={toggleRecent} right={<GroupCount n={recent.length} label={t("sidebar.agent_count", { count: recent.length })} />}>
          {recentRows}
        </Section>
      )}
      </div>
      </Collapse>
      </FoldScope.Provider>
    </SidebarGroup>
      {/* the row's ⋯ (and its right click): pin, rename, mute, the todo it hangs on, close, delete — a long press on iOS
          Safari sends no contextmenu, so nothing lives only there */}
      {/* the last list (snapshot): every ⋯ says it waits for the hub; nothing it shows can be changed yet */}
      {snapshot && (rowMenu || spaceMenu || nodeMenu) && (
        <SnapshotMenu
          at={nodeMenu?.at ?? (rowMenu ? rowMenu.at ?? { anchor: rowMenu.anchor } : spaceMenu ? spaceMenu.at ?? { anchor: spaceMenu.anchor } : {})}
          onClose={() => { setRowMenu(null); setSpaceMenu(null); setNodeMenu(null); }}
        />
      )}
      {rowMenu && !snapshot && <AgentRowMenu s={rowMenu.s} readSource={rowMenu.readSource} anchor={rowMenu.anchor} at={rowMenu.at} onClose={() => setRowMenu(null)} onRename={setRenaming} onDelete={setDeleting} onLinkTodo={setLinkTargetSession} />}
      {spaceMenu && !snapshot && (
        <SpaceMenu
          sp={spaceMenu.sp}
          anchor={spaceMenu.anchor}
          at={spaceMenu.at}
          fold={spaceMenu.fold}
          // Close Space… (#19207) on a space's own ⋯: By project's and, as on the iPhone, By machine's
          byProject={spaceClose && (shownGrouping === "space" || shownGrouping === "machine")}
          onClose={() => setSpaceMenu(null)}
          onRename={setRenamingSpace}
          onMarkSeen={(list, release) => setConfirmSeen({ list, release })}
          onLinkTodo={(sp) => setLinkTargetSpace({ machineId: sp.machineId, space: sp.name })}
        />
      )}
      {nodeMenu && !snapshot && <NodeMenu node={nodeMenu.node} at={nodeMenu.at} header={nodeMenu.header} onClose={() => setNodeMenu(null)} changed={() => { void refresh().catch(() => {}); void refreshPanes(); }} />}
      {renaming && <RenameDialog open session={renaming} onClose={() => setRenaming(null)} />}
      {renamingSpace && <RenameSpaceDialog open session={renamingSpace} onClose={() => setRenamingSpace(null)} />}
      {deleting && <DeleteSessionDialog open session={deleting} machineName={machineWithHub(deleting.machine_id, machines)} onClose={() => setDeleting(null)} />}
      <MarkSeenDialog list={confirmSeen?.list ?? null} release={confirmSeen?.release} onClose={closeMarkSeen} onDone={clearKept} />
      <LinkTodoDialog open={Boolean(linkTargetSession)} session={linkTargetSession} onClose={closeLinkSession} />
      <LinkTodoDialog open={Boolean(linkTargetSpace)} space={linkTargetSpace} onClose={closeLinkSpace} />
    </div>
  );
}

/** How Agents are grouped (#2812): a button on the Agents title row naming the grouping ("By to-do"), its menu the
 *  groupings as a radio set. It took a row of five segments under the title before; the choice changes seldom, the
 *  list under it daily. With one grouping offered there is nothing to choose and no button. */
/** The Agents title row's grouping button. */
const TITLE_PILL = "touch-hit relative z-10 flex h-5 shrink-0 items-center gap-0.5 whitespace-nowrap rounded-[5px] px-1.5 text-[11px] font-medium text-ink-2 hover:bg-hover hover:text-ink";

const GroupingBar = memo(function GroupingBar({ groupings, selection, onChoose }: { groupings: readonly { key: AgentGrouping; label: string; short: string }[]; selection: AgentGrouping; onChoose: (g: AgentGrouping) => void }) {
  const menu = useMenu();
  const current = groupings.find((g) => g.key === selection);
  if (groupings.length < 2 || !current) return null;
  const items: MenuItem[] = groupings.map((g) => ({ key: g.key, label: g.label, radio: true, checked: g.key === selection, onSelect: () => onChoose(g.key) }));
  return (
    <>
      <button
        type="button"
        aria-haspopup="menu"
        aria-expanded={Boolean(menu.anchor)}
        aria-label={`${t("sidebar.grouping_header")}: ${current.label}`}
        title={t("sidebar.grouping_header")}
        onClick={menu.open}
        className={cx(TITLE_PILL, menu.anchor ? "bg-hover" : "bg-field")}
      >
        {current.label}
        <Icon name="chevron" size={10} stroke={2.4} className="shrink-0" />
      </button>
      {menu.anchor && <Menu anchor={menu.anchor} onClose={menu.close} align="right" width={180} header={t("sidebar.grouping_header")} items={items} />}
    </>
  );
});

/** The chips' line fades out at its end, so one cut by the sidebar's edge reads as more to scroll to; the room after the
 *  last chip keeps a line that fits clear of the fade. */
const CHIPS_FADE = { maskImage: "linear-gradient(to right, #000 calc(100% - 16px), transparent)" };

/** Quick filters describe the visible inventory; an empty Lark filter is never offered. One segmented control (the
 *  design system's track and sliding thumb; the owner, 2026-12-02: chips read as loose and the chosen one did not stand
 *  out); the pinned Agents are a button on the title row (PinnedAgentsButton), not a filter. */
const FilterBar = memo(function FilterBar({ selection, counts, onChoose }: { selection: AgentFilter; counts: FilterCounts; onChoose: (f: AgentFilter) => void }) {
  const keys = shownFilters(selection, counts);
  const format = useBotmuxMode();
  const shown = useBotmuxShown();
  const editable = useAgentsDisplayEditable();
  const botmuxMode = shown !== true ? "hide" : format;
  const showBotmuxChip = counts.feishu > 0 || shown === false;
  if (keys.length < 2 && !showBotmuxChip) return null;
  return (
    // one line that scrolls sideways, as the phone's chips do, never a second row under the title
    <div className="scrollbar-none mt-1.5 flex gap-0.5 overflow-x-auto px-1" style={CHIPS_FADE}>
      {keys.length > 1 && <SegmentedTrack role="radiogroup" label={t("sidebar.quick_filters")} className="inline-flex shrink-0 items-center gap-0.5 rounded-full p-0.5" thumbClassName="rounded-full">
      {keys.map((k) => {
        const f = AGENT_FILTERS.find((x) => x.key === k)!;
        const on = k === selection;
        const n = k === "all" ? undefined : counts[k];
        return (
          <button
            key={k}
            type="button"
            role="radio"
            aria-checked={on}
            data-selected={on}
            aria-label={n === undefined ? f.label : `${f.label} ${n}`}
            title={f.label}
            onClick={() => onChoose(k)}
            className={cx(
              "touch-hit relative z-[1] flex h-6 items-center gap-1 whitespace-nowrap rounded-full px-[7px] text-[11.5px] transition-colors duration-150",
              on ? "font-medium text-ink" : "text-ink-2 hover:text-ink",
            )}
          >
            {f.state && <StatusMark state={f.state} size="sm" waiting={k === "bg_waiting"} />}
            {/* a state's chip is its mark and count until chosen, so every chip fits the line; its name is the tooltip */}
            {(on || !f.state) && f.label}
            {n !== undefined && <span className={cx("tabular-nums", on ? "text-ink-2" : "text-ink-3")}>{n}</span>}
          </button>
        );
      })}
      </SegmentedTrack>}
      {showBotmuxChip && <Suspense fallback={null}><BotmuxModeChip mode={botmuxMode} disabled={!editable} /></Suspense>}
      <span aria-hidden className="w-4 shrink-0" />
    </div>
  );
});

// Every group in the sidebar is one of these: its title folds it, and the fold is kept in this browser (useFolded).
function AgentSection({ group, byTodo, showHost, reg, hover, activeKey, go, onRowMenu, onNavigate, onClearSeen }: { group: AgentGroup; byTodo?: boolean; showHost?: boolean; reg: RegFn; hover: (k: string | null) => void; activeKey: string; go: GoFn; onRowMenu: RowMenuFn; onNavigate?: () => void; onClearSeen?: (keys: string[]) => void }) {
  const [folded, toggle] = useFolded(group.key, group.folded, { follow: true, holds: holdsRow(group.sessions, activeKey) });
  const row = (s: Session) => {
    const key = `s:${s.machine_id}/${s.session_id}`;
    return <SessionRow key={key} s={s} k={key} reg={reg} hover={hover} active={activeKey === key} to={{ name: "session", mid: s.machine_id, sid: s.session_id }} go={go} host={showHost && sessionHost(s) !== "herdr" ? engineName(sessionHost(s)) : undefined} showTodoTag={!byTodo} onMenu={onRowMenu} />;
  };

  const statusInfo = group.todoStatus ? TODO_STATUS_INFO[group.todoStatus as TodoStatus] : undefined;
  const statusTone = statusInfo ? TODO_TONE_CLASS[statusInfo.tone] : "text-ink-3";

  const titleNode = group.todoId ? (
    <span className="flex min-w-0 items-center gap-1.5">
      <Icon name="todo" size={12} stroke={2} className="shrink-0 text-ink-3" />
      <span
        onClick={(e) => {
          e.stopPropagation();
          openTodoFromTag(group.todoId!, navigate, onNavigate);
        }}
        className="truncate normal-case tracking-normal hover:underline hover:text-ink cursor-pointer"
      >
        {group.name}
      </span>
    </span>
  ) : (
    <span className="flex min-w-0 items-center gap-1.5">
      {group.state && <span aria-hidden><StatusMark state={group.state} size="sm" waiting={group.waiting} /></span>}
      <span className="truncate">{group.name}</span>
    </span>
  );

  const heldRows = group.heldSeen ?? [];
  const counted = group.state === "needs_you" ? group.sessions.filter((s) => s.view ? s.view.counted : true).length : Math.max(0, group.sessions.length - heldRows.length);
  const countNode = <GroupCount n={counted} label={t("sidebar.agent_count", { count: counted })} />;
  const rightNode = group.todoStatus ? (
    <span className={cx("text-[11px] font-semibold tracking-normal normal-case", statusTone)}>
      {statusInfo?.label}
    </span>
  ) : heldRows.length > 0 && onClearSeen ? (
    <span className="flex shrink-0 items-center gap-1.5">
      <Suspense fallback={null}><ClearSeenButton count={heldRows.length} onClear={() => onClearSeen(heldRows.map(agentKey))} /></Suspense>
      {countNode}
    </span>
  ) : countNode;

  return (
    <Section title={titleNode} folded={folded} onToggle={toggle} right={rightNode}>
      <WindowedRows items={group.sessions} holds={(s) => rowKey(s) === activeKey} render={row} />
    </Section>
  );
}

// A section's "+" (a new conversation, a new agent): quiet, next to the section's title.
/** A small button at the end of a section's heading: "+" (add), or another page of the section (`icon`). */
/** A section title's own action as an icon (New chat on Persona chats, New group…); `active`: the page it opens is open. */
