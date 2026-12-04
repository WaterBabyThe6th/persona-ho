import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../../i18n";
import { directionTitle, groupsByDirection } from "../../../lib/direction-tree";
import { sameManager } from "../../../lib/manager-choice";
import { hasRequestPieces } from "../../../lib/request-pieces";
import { refreshTodos, useStore } from "../../../lib/store";
import { orderWaitGroups } from "../../../lib/task-wait";
import { foldGoalTasks } from "../../../lib/todo-goal-fold";
import {
  buildChildrenByParent,
  DEFAULT_STALE_HOURS,
  hiddenWaiting,
  isTodoKindFilter,
  isTodoListFilter,
  isTodoListSort,
  listFilterCounts,
  matchesKindFilter,
  matchesListFilter,
  parseStaleHours,
  sortTodosForList,
  sortTriageGroups,
  TODO_STALE_HOURS_KEY,
  type StaleContext,
  type TodoKindFilter,
  type TodoListFilter,
  type TodoListSort,
} from "../../../lib/todo-list-filter";
import { resolveDirectionSections } from "../../../lib/todo-reorganize";
import { findSelectedBlocker, matchesSharedBlocker, parseSharedBlockers } from "../../../lib/todo-shared-blockers";
import { sectionStartsFoldedV2 } from "../../../lib/todo-slim-row";
import {
  countsAsOpen,
  FOLDED_SECTIONS,
  sectionStartsFolded,
  TRIAGE_SECTIONS,
  triageTodos,
  type TriageGroup,
  type TriageSection,
} from "../../../lib/todo-triage";
import { responsibleOf, sortTodos, type SessionLookup, type Todo } from "../../../lib/todos";
import type { Interaction } from "../../../lib/types";
import { toast } from "../../../ui/atoms";
import { scrollBehavior } from "../../../ui/stream/motion";
import { consumeBoardDirectionGroups, consumeBoardStatusGroups, isBoardOpen } from "../board-consumer";
import { categoryLabel, groupTodoCategories, type TodoCategory, type TodoCategorySettings } from "../categories/todo-categories";
import { loadOlderClosed } from "../closed-history";
import { drawnFromView, openAsDrawn } from "../model/view-triage";
import { pref, setPref, useTodoPreference } from "../preferences";
import { consumeBoardProjectGroups, groupTodosByProject, type TodoProjectGroup } from "../project-groups";

import type { useTodoProjection } from "../useTodoProjection";
import { filterLabel, kindFilterLabel, sectionSize } from "./list-labels";
import type { ClosedHistory, TodoGrouping } from "./list-types";
import { DONE_UNCATEGORIZED_ID, GROUPING_KEY } from "./list-types";
import type { TodoRowView } from "./todo-row-view";
import { todoRowViews } from "./todo-row-view";

/** The list's filter by due date and its order inside each section (#3740), kept per browser like the view. */
const FILTER_KEY = "persona.todos.filter";
const SORT_KEY = "persona.todos.sort";
const NO_CATEGORIES: readonly TodoCategory[] = [];

type CompletedDirectionBucket = {
  id: string;
  label: string;
  uncategorized: boolean;
  todos: Todo[];
  count: number;
};

/** The grouping saved in this browser; status for none or an unknown one. */
function todoGrouping(saved: string | null): TodoGrouping {
  return saved === "folder" || saved === "direction" || saved === "request" || saved === "category" ? saved : "status";
}

export function useTodoList({
  todos, todosLoaded, todosV2, selectedId, repositoryManager, lookup, interactions, projection, only, categorySettings,
}: {
  todos: Todo[];
  todosLoaded: boolean;
  todosV2: boolean;
  selectedId?: string;
  repositoryManager: string;
  lookup: SessionLookup;
  interactions: Interaction[];
  projection: ReturnType<typeof useTodoProjection>;
  /** Just these to-dos (another page sent the list to them, lib/todo-only.ts). */
  only?: ReadonlySet<string>;
  categorySettings?: TodoCategorySettings;
}) {
  const {
    tick, restored, restoreTodo, superseded, foldChildren, todosById, windowTodos, historyTodos,
    sectionOf, serverBoard, projectedNeeds, needs, projectName, directionTree, leaderTitles,
    directionLabel, resolveDirection, fromView,
  } = projection;
  const [search, setSearch] = useState("");
  const [retrying, setRetrying] = useState(false);
  const [showDone, setShowDone] = useState(false);
  const [doneDirectionFilter, setDoneDirectionFilter] = useTodoPreference(`persona.todos.doneDirection:${repositoryManager}`, (value) => value);
  const [doneDirectionOpen, setDoneDirectionOpen] = useTodoPreference(`persona.todos.doneDirectionOpen:${repositoryManager}`, (value) => value === "1" ? "1" : "0");
  const [doneScrollSeq, setDoneScrollSeq] = useState(0);
  const doneFoldRef = useRef<HTMLDivElement>(null);
  const [showCancelled, setShowCancelled] = useState(false);

  // A sessions push builds a new lookup: what it leaves in the same order stays the same list (and the same groups,
  // the same row views below), so the rows and sections it did not touch skip their render.
  const views = useSteady(
    useMemo(
      () => todoRowViews(todos, lookup, interactions, sectionOf, needs, todosV2 ? projectName : undefined, resolveDirection, !!serverBoard),
      [todos, lookup, interactions, sectionOf, needs, todosV2, projectName, resolveDirection, serverBoard],
    ),
    steadyViews,
  );

  // The filter by due date (and stale under todos_v2) and the order inside each section (#3740): this browser's, in both groupings
  const [rawListFilter, setListFilter] = useState<TodoListFilter>(() => {
    const v = pref(FILTER_KEY);
    return isTodoListFilter(v) ? v : "all";
  });
  const listFilter: TodoListFilter = !todosV2 && rawListFilter === "stale" ? "all" : rawListFilter;
  const [listSort, setListSort] = useState<TodoListSort>(() => {
    const v = pref(SORT_KEY);
    return isTodoListSort(v) ? v : "recent";
  });
  const childrenByParent = useMemo(() => (todosV2 ? buildChildrenByParent(todos) : undefined), [todosV2, todos]);
  const staleHours = todosV2 ? parseStaleHours(pref(TODO_STALE_HOURS_KEY)) : DEFAULT_STALE_HOURS;
  const staleContext = useMemo<StaleContext | undefined>(
    () =>
      todosV2
        ? {
            hours: staleHours,
            lookup,
            restored,
            sectionOf,
            childrenByParent,
          }
        : undefined,
    [todosV2, staleHours, lookup, restored, sectionOf, childrenByParent],
  );
  // Lightweight All / To-dos / Tasks filter gated behind todos_v2 (#14642); turning todos_v2 off reverts immediately.
  const [kindFilter, setKindFilter] = useTodoPreference<TodoKindFilter>("persona.todos.kindFilter", (value) => isTodoKindFilter(value) ? value : "all");
  const effectiveKindFilter: TodoKindFilter = todosV2 ? kindFilter : "all";
  const categories = categorySettings?.categories ?? NO_CATEGORIES;
  const [storedCategory, setCategoryFilter] = useTodoPreference(`persona.todos.category:${repositoryManager}`, (value) => value);
  const categoryFilter = categories.length && (storedCategory === "" || categories.some(({ id }) => id === storedCategory)) ? storedCategory : null;
  const matchesCategory = useCallback((todo: Todo) => {
    if (categoryFilter === null) return true;
    if (categoryFilter === "") return !categories.some(({ id }) => id === todo.category_id);
    return todo.category_id === categoryFilter;
  }, [categoryFilter, categories]);
  // Shared blockers summary strip gated behind todos_v2 (#14728, #17938, #18345).
  const rawSharedBlockers = useStore((s) => s.sharedBlockers);
  const visibleTodoIds = useMemo(() => new Set(todos.map((td) => td.id)), [todos]);
  const needsYouIdSet = useMemo(() => new Set(needs.keys()), [needs]);
  const sharedBlockers = useMemo(
    () => (todosV2 ? parseSharedBlockers(rawSharedBlockers, visibleTodoIds, todosById, needsYouIdSet) : []),
    [todosV2, rawSharedBlockers, visibleTodoIds, todosById, needsYouIdSet],
  );
  const closedCursors = useStore((s) => s.closedCursors);
  const closedLoading = useStore((s) => s.closedLoading);
  const closedError = useStore((s) => s.closedError);
  const hasOlderClosed = useMemo(
    () => Object.entries(closedCursors).some(([manager, cursor]) => cursor.has_more && sameManager(manager, repositoryManager)),
    [closedCursors, repositoryManager],
  );
  const closedHistory = useMemo<ClosedHistory>(() => ({
    hasMore: hasOlderClosed,
    loading: closedLoading,
    error: closedError,
    onLoad: () => { void loadOlderClosed(repositoryManager); },
  }), [hasOlderClosed, closedLoading, closedError, repositoryManager]);
  const [selectedBlockerKey, setSelectedBlockerKey] = useTodoPreference(`persona.todos.sharedBlocker:${repositoryManager}`, (value) => value);
  const activeBlocker = useMemo(
    () => (todosV2 ? findSelectedBlocker(selectedBlockerKey, sharedBlockers) : undefined),
    [todosV2, selectedBlockerKey, sharedBlockers],
  );

  const chooseFilter = (f: TodoListFilter) => {
    setPref(FILTER_KEY, f);
    setListFilter(f);
  };
  const chooseSort = (s: TodoListSort) => {
    setPref(SORT_KEY, s);
    setListSort(s);
  };
  const inFilter = (td: Todo) =>
    (!only || only.has(td.id)) &&
    matchesListFilter(td, listFilter, tick, undefined, staleContext) &&
    matchesKindFilter(td, effectiveKindFilter) &&
    matchesCategory(td) &&
    matchesSharedBlocker(td, activeBlocker);
  // Filter by search query (including PR numbers, direction/project names, repo names/aliases, and blocker/wait targets)
  const matchesSearch = (td: Todo) => {
    const q = search.trim().toLowerCase();
    if (!q) return true;
    if (
      td.title.toLowerCase().includes(q) ||
      (td.notes ?? "").toLowerCase().includes(q) ||
      (responsibleOf(td)?.name.toLowerCase().includes(q) ?? false)
    ) {
      return true;
    }
    const qPrDigits = /^#?(\d+)$/.exec(q)?.[1];
    const matchText = (value?: string | null) => {
      if (!value) return false;
      const lower = value.toLowerCase();
      if (lower.includes(q)) return true;
      if (qPrDigits) {
        return new RegExp(`(?:#|!|\\/(?:pull|merge_requests)\\/)${qPrDigits}\\b`, "i").test(lower);
      }
      return false;
    };
    if (
      matchText(td.pr_url) ||
      matchText(td.pr_status?.url) ||
      matchText(td.pr_status?.title) ||
      matchText(td.repo_gate?.blocking_pr) ||
      matchText(td.repo_gate?.blocking_repo) ||
      matchText(td.effective_direction_name) ||
      matchText(td.direction_id ? directionLabel(td.direction_id) : undefined) ||
      matchText(resolveDirection?.(td)?.label) ||
      matchText(td.project) ||
      matchText(td.project ? projectName(td.project) : undefined) ||
      matchText(td.wait?.waiting_on) ||
      matchText(td.wait?.reason) ||
      matchText(td.wait?.handoff_todo_id ? todosById.get(td.wait.handoff_todo_id)?.title : undefined)
    ) {
      return true;
    }
    if (td.other_prs?.some((pr) => matchText(pr.url) || matchText(pr.title))) return true;
    if (
      td.active_blockers?.some(
        (b) =>
          matchText(b.target_title) ||
          matchText(b.target_ref) ||
          matchText(todosById.get(b.target_ref)?.title),
      )
    ) {
      return true;
    }
    if (td.prerequisite_blockers?.some((id) => matchText(id) || matchText(todosById.get(id)?.title))) {
      return true;
    }
    if (td.spaces?.some((sp) => matchText(sp.space) || matchText(sp.machine_id))) return true;
    const repos = (td as Todo & { repositories?: readonly { repo_id?: string; directory_alias?: string; name?: string; full_name?: string; source_snapshot?: { identity?: { full_name?: string; name?: string; owner?: string; canonical_url?: string } } }[] }).repositories;
    if (
      Array.isArray(repos) &&
      repos.some(
        (r) =>
          matchText(r.repo_id) ||
          matchText(r.directory_alias) ||
          matchText(r.name) ||
          matchText(r.full_name) ||
          matchText(r.source_snapshot?.identity?.full_name) ||
          matchText(r.source_snapshot?.identity?.name) ||
          matchText(r.source_snapshot?.identity?.owner) ||
          matchText(r.source_snapshot?.identity?.canonical_url),
      )
    ) {
      return true;
    }
    return false;
  };
  // a search and the filter narrow the to-dos first; the sections (or the folders) place what is left
  const filterTodo = (t: Todo) => matchesSearch(t) && inFilter(t);

  const hasSearch = search.trim() !== "";
  const hasNonSearchFilter = listFilter !== "all" || effectiveKindFilter !== "all" || categoryFilter !== null || Boolean(activeBlocker) || Boolean(only);
  const hasAnyFilter = hasSearch || hasNonSearchFilter;
  // Under todos_v2 === true with server `board` (#15800), thinly consume `board.status_groups` & `board.counts`
  // directly without re-running client triage, wait-group ordering, or goal-folding heuristics.
  const boardStatus = useMemo(
    () => (serverBoard ? consumeBoardStatusGroups(windowTodos, serverBoard, hasAnyFilter ? filterTodo : undefined, historyTodos, sectionOf) : undefined),
    [serverBoard, windowTodos, historyTodos, sectionOf, hasAnyFilter, search, listFilter, effectiveKindFilter, matchesCategory, activeBlocker, tick, staleContext, only],
  );
  const triaged = useMemo(
    () => {
      if (boardStatus) return boardStatus.goalFold.triaged;
      const r = orderWaitGroups(triageTodos(todos.filter(filterTodo), lookup, Date.now(), restored, { superseded }), Date.now());
      return fromView ? drawnFromView(r, Date.now(), restored) : r;
    },
    [boardStatus, todos, lookup, restored, search, listFilter, effectiveKindFilter, matchesCategory, activeBlocker, superseded, tick, fromView, staleContext, only],
  );
  // Under todos_v2 (#14661), fold non-urgent `part_of` child tasks under their top-level parent goal while surfacing
  // `needs_you` / active-ask child blockers in `waiting`; when server `board` is present, reuse its folding directly.
  const goalFold = useMemo(
    () => (boardStatus ? boardStatus.goalFold : foldChildren ? foldGoalTasks(triaged) : undefined),
    [boardStatus, foldChildren, triaged],
  );
  const displayTriaged = goalFold ? goalFold.triaged : triaged;
  const statusSectionOrder = boardStatus ? boardStatus.sectionOrder : TRIAGE_SECTIONS;
  // The legacy header follows the filter but ignores search. The v2 attention total is for the whole board.
  const triageAll = useMemo(
    () => {
      if (serverBoard || !hasSearch) return triaged;
      const r = orderWaitGroups(triageTodos(todos.filter(inFilter), lookup, Date.now(), restored, { superseded }), Date.now());
      return fromView ? drawnFromView(r, Date.now(), restored) : r;
    },
    [serverBoard, todos, lookup, restored, hasSearch, listFilter, effectiveKindFilter, matchesCategory, activeBlocker, superseded, triaged, tick, fromView, staleContext, only],
  );
  const headerNeedsYouCount = serverBoard?.counts.needs_you ?? sectionSize(triageAll, "waiting");
  // Where the status sections place each to-do the search and the filter leave: its row's section (a merged row takes
  // its most urgent member's), and whether it counts as open (countsAsOpen, the header's Not done, its own reading).
  // Folders and directions share this placement and one number for it; cancelled stays out of both open and Done (#5732).
  const placed = useMemo(() => {
    const row = new Map<string, TriageSection>();
    const open = new Set<string>();
    if (boardStatus) {
      for (const sec of statusSectionOrder) {
        for (const g of boardStatus.goalFold.triaged.sections[sec]) {
          for (const m of g.members) {
            row.set(m.id, sec);
            if (isBoardOpen(sec)) open.add(m.id);
          }
        }
      }
      for (const summary of boardStatus.goalFold.goals.values()) {
        for (const child of summary.children) {
          if (!row.has(child.todo.id)) row.set(child.todo.id, child.section);
          if (isBoardOpen(child.section)) open.add(child.todo.id);
        }
      }
      return { row, open };
    }
    for (const sec of TRIAGE_SECTIONS)
      for (const g of triaged.sections[sec])
        for (const m of g.members) {
          row.set(m.id, sec);
          if ((fromView ? openAsDrawn : countsAsOpen)(m, g.triage.get(m.id)!)) open.add(m.id);
        }
    return { row, open };
  }, [boardStatus, statusSectionOrder, triaged, fromView]);

  const filteredUncompleted = useSteady(
    useMemo(() => sortTodos(todos.filter((td) => {
      const sec = placed.row.get(td.id);
      return placed.row.has(td.id) && sec !== "done" && sec !== "cancelled";
    }), lookup), [todos, placed, lookup]),
    sameList,
  );
  const filteredCompleted = useSteady(
    useMemo(() => sortTodos(todos.filter((td) => placed.row.get(td.id) === "done"), lookup), [todos, placed, lookup]),
    sameList,
  );
  const filteredCancelled = useSteady(
    useMemo(() => sortTodos(todos.filter((td) => placed.row.get(td.id) === "cancelled"), lookup), [todos, placed, lookup]),
    sameList,
  );
  const cancelledCount = boardStatus?.goalFold.triaged.cancelled ?? filteredCancelled.length;
  const projectGroups = useSteady(
    // a folder holding a to-do in Needs you says so, a failed start waiting on the owner too (audit item 13)
    useMemo(() => {
      const grouped = serverBoard?.project_groups
        ? consumeBoardProjectGroups(serverBoard.project_groups, filteredUncompleted, sectionOf)
        : groupTodosByProject(filteredUncompleted, lookup, Date.now(), projectName, (td) => sectionOf.get(td.id) === "waiting", !todosV2);
      if (!todosV2 || listSort === "recent") return grouped;
      return grouped.map((g) => ({ ...g, todos: sortTodosForList(g.todos, listSort) }));
    }, [filteredUncompleted, lookup, projectName, sectionOf, serverBoard, todosV2, listSort]),
    steadyGroups,
  );
  // The list by status sections (#3156, docs/assistant/todo-status-sop.md), or by folder as before
  const [chosenGrouping, setGrouping] = useState<TodoGrouping>(() => todoGrouping(pref(GROUPING_KEY)));
  // "Pinned" (#4352): the hub's direction tree, offered while there is a leader; else the list goes by status and the
  // choice is kept for when there is one. Before the first read lands (undefined) a saved 常驻 choice stays and the list
  // shows its loading state, as the sidebar's Agents block does, rather than flashing the status grouping.
  const hasTreeDirections = groupsByDirection(directionTree);
  const hasBoardDirections = Boolean(serverBoard && serverBoard.direction_groups.length > 0);
  const byDirection = hasTreeDirections || hasBoardDirections;
  const directionPending = chosenGrouping === "direction" && directionTree === undefined && !hasBoardDirections;
  // "By request" is offered while some request is in pieces; else the list goes by status and the choice is kept, as
  // for Pinned. Until the to-dos are read a saved choice stays.
  const byRequest = useMemo(() => hasRequestPieces(todos), [todos]);
  const requestGone = chosenGrouping === "request" && todosLoaded && !byRequest;
  const categoryGone = chosenGrouping === "category" && categories.length === 0;
  const grouping: TodoGrouping = (chosenGrouping === "direction" && !byDirection && !directionPending) || requestGone || categoryGone ? "status" : chosenGrouping;
  const byStatus = grouping === "status";
  const categoryGroups = useSteady(useMemo(() => grouping === "category"
    ? groupTodoCategories(sortTodosForList(filteredUncompleted, listSort), categories, placed.row)
    : [], [grouping, filteredUncompleted, listSort, categories, placed]), steadyGroups);
  const groupSections = grouping === "category" ? categoryGroups : projectGroups;
  // each section gets only its own rows' views, so one row's change re-renders that row's section alone
  const sectionViews = useSteady(
    useMemo((): ReadonlyMap<string, TodoRowView[]> => new Map(groupSections.map((g) => [g.key, g.todos.map((td) => views.get(td.id)!)])), [groupSections, views]),
    steadyLists,
  );
  // "By request": the requests graph takes the page's width, and the detail opens beside it only once a piece is picked
  const requestMode = grouping === "request";

  // The tree lists only open to-dos (server/internal/assistant/direction_tree.go, the same countsAsOpen rule), so a
  // direction holds the open ones it lists: one ticked here leaves at once, not when the tree's push comes.
  // Under todos_v2 (#15653), explicit `todo.direction_id` takes precedence over runtime supervision membership so
  // reorganizing updates the direction grouping immediately without interrupting running Agents.
  const directionSections = useMemo(() => {
    if (grouping !== "direction" || !byDirection) return [];
    let sections: ReturnType<typeof consumeBoardDirectionGroups>;
    if (serverBoard) {
      sections = consumeBoardDirectionGroups({
        todos: windowTodos,
        board: serverBoard,
        matchesFilter: hasAnyFilter ? filterTodo : undefined,
        resolveFallbackName: directionLabel,
        ungroupedLabel: t("todos.direction_uncategorized"),
      });
    } else {
      if (!hasTreeDirections) return [];
      const openTodos = filteredUncompleted.filter((td) => placed.open.has(td.id));
      sections = resolveDirectionSections({
        tree: directionTree,
        openTodos,
        todosV2,
        resolveDirectionName: (d) =>
          todosV2 && d.secretary
            ? t("todos.direction_uncategorized")
            : directionTitle(d, leaderTitles?.find((c) => c.session_id === d.id)?.title),
        resolveFallbackName: directionLabel,
      });
    }
    if (!todosV2 || listSort === "recent") return sections;
    return sections.map((sec) => ({ ...sec, todos: sortTodosForList(sec.todos, listSort) }));
  }, [grouping, byDirection, serverBoard, windowTodos, hasAnyFilter, search, listFilter, effectiveKindFilter, matchesCategory, activeBlocker, tick, staleContext, hasTreeDirections, directionTree, filteredUncompleted, placed, todosV2, leaderTitles, directionLabel, listSort, only]);
  // Group completed to-dos by effective direction under todos_v2 By-direction view (#17181).
  const completedDirectionBuckets = useMemo((): CompletedDirectionBucket[] => {
    if (!todosV2 || grouping !== "direction") return [];
    const buckets = new Map<string, CompletedDirectionBucket>();
    const serverCounts = new Map<string, number>();
    // The board counts the full history. A local search or filter can only count its loaded matches.
    for (const group of hasAnyFilter ? [] : serverBoard?.direction_groups ?? []) {
      const id = group.direction_id || DONE_UNCATEGORIZED_ID;
      const uncategorized = id === DONE_UNCATEGORIZED_ID;
      const nextCount = (serverCounts.get(id) ?? 0) + group.counts.done;
      serverCounts.set(id, nextCount);
      if (nextCount === 0) continue;
      const existing = buckets.get(id);
      if (existing) {
        existing.count = nextCount;
      } else {
        const label = uncategorized ? t("todos.direction_uncategorized") : group.label?.trim() || directionLabel(id) || id;
        buckets.set(id, { id, label, uncategorized, count: nextCount, todos: [] });
      }
    }
    for (const td of filteredCompleted) {
      const dir = resolveDirection?.(td);
      const id = dir?.id || DONE_UNCATEGORIZED_ID;
      const uncategorized = id === DONE_UNCATEGORIZED_ID;
      let bucket = buckets.get(id);
      if (!bucket) {
        bucket = {
          id,
          label: uncategorized ? t("todos.direction_uncategorized") : dir!.label,
          uncategorized,
          todos: [],
          count: 0,
        };
        buckets.set(id, bucket);
      }
      bucket.todos.push(td);
      bucket.count = Math.max(serverCounts.get(id) ?? 0, bucket.todos.length);
    }
    const activeOrder = new Map<string, number>();
    directionSections.forEach((sec, idx) => {
      if (!sec.d.secretary && !activeOrder.has(sec.d.id)) {
        activeOrder.set(sec.d.id, idx);
      }
    });
    return [...buckets.values()].sort((a, b) => {
      if (a.uncategorized !== b.uncategorized) return a.uncategorized ? 1 : -1;
      const rankA = activeOrder.get(a.id);
      const rankB = activeOrder.get(b.id);
      if (rankA !== undefined && rankB !== undefined) return rankA - rankB;
      if (rankA !== undefined) return -1;
      if (rankB !== undefined) return 1;
      return a.label.localeCompare(b.label);
    });
  }, [todosV2, grouping, filteredCompleted, resolveDirection, directionSections, hasAnyFilter, serverBoard, directionLabel]);

  const completedCountByDirection = useMemo(() => {
    const counts = new Map<string, number>();
    for (const bucket of completedDirectionBuckets) {
      counts.set(bucket.id, bucket.count);
    }
    return counts;
  }, [completedDirectionBuckets]);
  const completedCount = todosV2 && grouping === "direction"
    ? completedDirectionBuckets.reduce((total, bucket) => total + bucket.count, 0)
    : boardStatus?.goalFold.triaged.finished ?? filteredCompleted.length;
  const hasCompleted = completedCount > 0 || filteredCompleted.length > 0;

  const activeDoneDirection = useMemo(
    () =>
      todosV2 &&
      grouping === "direction" &&
      doneDirectionFilter !== null &&
      completedDirectionBuckets.some((b) => b.id === doneDirectionFilter)
        ? doneDirectionFilter
        : null,
    [todosV2, grouping, doneDirectionFilter, completedDirectionBuckets],
  );

  const directionDoneFold = todosV2 && grouping === "direction";
  const selectedInCompleted = Boolean(selectedId && filteredCompleted.some((td) => td.id === selectedId));
  const selectedInCancelled = Boolean(selectedId && filteredCancelled.some((td) => td.id === selectedId));
  const storedDoneOpen = directionDoneFold ? doneDirectionOpen === "1" : showDone;
  const doneOpen = storedDoneOpen || (hasSearch && filteredCompleted.length > 0) || selectedInCompleted;
  const cancelledOpen = showCancelled || (hasSearch && filteredCancelled.length > 0) || selectedInCancelled;
  const reviewDirectionCompleted = useCallback((directionKey: string) => {
    setDoneDirectionFilter(directionKey);
    setDoneDirectionOpen("1");
    if (closedHistory.hasMore && !closedHistory.loading) closedHistory.onLoad();
    setDoneScrollSeq((n) => n + 1);
  }, [setDoneDirectionFilter, setDoneDirectionOpen, closedHistory]);
  useEffect(() => {
    if (!selectedInCompleted || activeDoneDirection === null || !selectedId) return;
    const selectedBucket = completedDirectionBuckets.find((b) => b.id === activeDoneDirection);
    if (selectedBucket && !selectedBucket.todos.some((td) => td.id === selectedId)) {
      setDoneDirectionFilter(null);
    }
  }, [selectedInCompleted, activeDoneDirection, selectedId, completedDirectionBuckets, setDoneDirectionFilter]);

  useEffect(() => {
    if (doneScrollSeq === 0) return;
    doneFoldRef.current?.scrollIntoView?.({ behavior: scrollBehavior(), block: "nearest" });
  }, [doneScrollSeq]);

  // open to-dos no 常驻 section lists: the hub nests a child to-do under its parent Agent instead of listing it
  // (server/internal/assistant/direction_tree.go), so the page says how many and where to see them rather than hide them
  const directionUnlisted = useMemo(() => {
    if (grouping !== "direction" || !byDirection || serverBoard) return 0;
    const listed = new Set(directionSections.flatMap((g) => g.todos.map((td) => td.id)));
    return filteredUncompleted.filter((td) => placed.open.has(td.id) && !listed.has(td.id)).length;
  }, [grouping, byDirection, serverBoard, directionSections, filteredUncompleted, placed]);
  // What 常驻 shows below the directions besides Done: the to-dos outside Done that do not count as open (closed in the
  // last day, accepted, deployed, inactive), which the tree never lists, in their status sections, as Android does
  // (`DirectionTree.todoRows`), so a to-do ticked here moves to Just finished rather than out of the list.
  const directionRest = useMemo(() => {
    if (grouping !== "direction" || !byDirection) return [];
    if (serverBoard) {
      const shelved = sortTriageGroups(displayTriaged.sections.shelved, listSort);
      return shelved.length > 0 ? [{ sec: "shelved" as const, groups: shelved }] : [];
    }
    return TRIAGE_SECTIONS.filter((sec) => sec !== "done" && sec !== "cancelled")
      .map((sec) => ({
        sec,
        groups: sortTriageGroups(
          triaged.sections[sec].flatMap((g): TriageGroup[] => {
            const members = g.members.filter((m) => !placed.open.has(m.id));
            return members.length ? [{ ...g, lead: members[0], members }] : [];
          }),
          listSort,
        ),
      }))
      .filter((s) => s.groups.length > 0);
  }, [grouping, byDirection, serverBoard, displayTriaged, triaged, placed, listSort]);
  // what waits on the user that any active filter leaves out: the line over the list says how many (#3740, #18345)
  const hiddenWaitingCount = useMemo(
    () => {
      if (!hasNonSearchFilter) return 0;
      const searched = todos.filter(matchesSearch);
      const shown = (td: Todo) => inFilter(td);
      return projectedNeeds
        ? searched.filter((td) => projectedNeeds.has(td.id) && !shown(td)).length
        : hiddenWaiting(searched, shown, lookup, Date.now(), restored, superseded);
    },
    [todos, lookup, restored, search, listFilter, effectiveKindFilter, matchesCategory, superseded, tick, staleContext, projectedNeeds, activeBlocker, hasNonSearchFilter, only],
  );
  const activeFilterSummary = useMemo(
    () =>
      [
        effectiveKindFilter !== "all" ? kindFilterLabel(effectiveKindFilter) : "",
        listFilter !== "all" ? filterLabel(listFilter) : "",
        categoryFilter === null ? "" : categoryLabel(categoryFilter, categories),
        activeBlocker?.label ?? "",
        only ? t("todos.only_from_overview", { count: only.size }) : "",
      ]
        .filter(Boolean)
        .join(" · "),
    [effectiveKindFilter, listFilter, categoryFilter, categories, activeBlocker, only],
  );
  const clearAllFilters = useCallback(() => {
    chooseFilter("all");
    if (effectiveKindFilter !== "all") setKindFilter("all");
    if (categoryFilter !== null) setCategoryFilter(null);
    if (selectedBlockerKey !== null) setSelectedBlockerKey(null);
  }, [effectiveKindFilter, categoryFilter, selectedBlockerKey, setKindFilter, setCategoryFilter, setSelectedBlockerKey]);
  const clearSearchAndFilters = useCallback(() => {
    setSearch("");
    clearAllFilters();
  }, [clearAllFilters]);
  const globalNeedsYouTodos = useMemo(() => {
    const out: Todo[] = [];
    const seen = new Set<string>();
    for (const g of sortTriageGroups(displayTriaged.sections.waiting, listSort)) {
      if (seen.has(g.lead.id)) continue;
      seen.add(g.lead.id);
      out.push(g.lead);
    }
    return out;
  }, [displayTriaged.sections.waiting, listSort]);
  const jumpToNeedsYou = useCallback(() => {
    if (hasAnyFilter) clearSearchAndFilters();
    if (grouping !== "status") {
      setPref(GROUPING_KEY, "status");
      setGrouping("status");
    }
    try {
      localStorage.setItem("fold:todos-section:waiting", "0");
    } catch {
      // Ignore unavailable storage.
    }
    const reveal = () => {
      document.querySelector<HTMLElement>('[data-testid="todo-section"][data-section="waiting"]')
        ?.scrollIntoView?.({ behavior: scrollBehavior(), block: "start" });
    };
    if (typeof requestAnimationFrame === "function") requestAnimationFrame(reveal);
    else reveal();
  }, [hasAnyFilter, clearSearchAndFilters, grouping]);
  const filterCounts = useMemo(
    () => listFilterCounts(todos.filter((td) => matchesSearch(td) && matchesKindFilter(td, effectiveKindFilter) && matchesCategory(td)), tick, undefined, staleContext),
    [todos, search, effectiveKindFilter, matchesCategory, tick, staleContext],
  );
  const onRestore = useCallback(
    (id: string) => {
      restoreTodo(id);
      toast(t("todos.restored"), "ok");
    },
    [restoreTodo],
  );

  const retryTodos = async () => {
    if (retrying) return;
    setRetrying(true);
    try {
      await refreshTodos();
    } finally {
      setRetrying(false);
    }
  };

  const calendarTodos = useMemo(
    () => (todosV2 ? todos.filter((td) => matchesKindFilter(td, effectiveKindFilter) && matchesSearch(td)) : todos),
    [todosV2, todos, effectiveKindFilter, search, todosById, directionLabel, resolveDirection, projectName],
  );

  // The wide list opens its first visible row if the URL and local selection specify none.
  const defaultTodo = useCallback(() => {
    if (byStatus) {
      // the first row of an open section; none rather than one that would unfold a folded section (Shelved, Done)
      for (const sec of statusSectionOrder) if (!(todosV2 ? sectionStartsFoldedV2(sec) : sectionStartsFolded(sec, displayTriaged.sections[sec], tick)) && displayTriaged.sections[sec].length) return displayTriaged.sections[sec][0].lead;
      return undefined;
    }
    // by 常驻: the first row shown (a direction's, else an unfolded status section's below them), else history
    if (grouping === "direction") return directionSections[0]?.todos[0] ?? directionRest.find((s) => !FOLDED_SECTIONS.has(s.sec))?.groups[0].lead ?? filteredCompleted[0] ?? filteredCancelled[0];
    if (grouping === "category") return categoryGroups[0]?.todos[0] ?? filteredCompleted[0] ?? filteredCancelled[0];
    return filteredUncompleted[0] ?? filteredCompleted[0] ?? filteredCancelled[0];
  }, [byStatus, statusSectionOrder, todosV2, displayTriaged, tick, grouping, directionSections, directionRest, categoryGroups, filteredUncompleted, filteredCompleted, filteredCancelled]);

  const clearBlockerFor = useCallback((id: string) => {
    if (activeBlocker && !activeBlocker.todo_ids.includes(id)) {
      setSelectedBlockerKey(null);
      toast(t("todos.v2_shared_blocker_filter_cleared"), "ok");
    }
  }, [activeBlocker, setSelectedBlockerKey]);

  return {
    search, setSearch, listFilter, listSort, chooseFilter, chooseSort, filterCounts, effectiveKindFilter, setKindFilter,
    categories, categoryFilter, setCategoryFilter,
    grouping, chosenGrouping, setGrouping, byStatus, byDirection, byRequest, directionPending, requestMode,
    hasSearch, hasAnyFilter, hasNonSearchFilter, sharedBlockers, visibleTodoIds, activeBlocker, setSelectedBlockerKey, clearBlockerFor,
    clearAllFilters, clearSearchAndFilters, hiddenWaitingCount, activeFilterSummary,
    triageAll, headerNeedsYouCount, globalNeedsYouTodos, jumpToNeedsYou, displayTriaged, statusSectionOrder, boardStatus, views, goalFold, onRestore,
    filteredUncompleted, filteredCompleted, filteredCancelled, groupSections, sectionViews,
    directionSections, directionRest, directionUnlisted, completedCountByDirection, reviewDirectionCompleted,
    closedHistory, hasOlderClosed, hasCompleted, completedCount, cancelledCount, doneOpen, cancelledOpen,
    directionDoneFold, doneFoldRef, setDoneDirectionOpen, setShowDone, setShowCancelled,
    activeDoneDirection, completedDirectionBuckets, setDoneDirectionFilter,
    calendarTodos, defaultTodo, retryTodos, retrying,
  };
}

/** The last value while `steady` says the new one is the same, so memoized children see the same props. */
function useSteady<T>(value: T, steady: (prev: T, next: T) => T): T {
  const last = useRef(value);
  if (last.current !== value) last.current = steady(last.current, value);
  return last.current;
}

/** The same items in the same order. */
function sameItems<T>(a: readonly T[], b: readonly T[]): boolean {
  return a.length === b.length && a.every((x, i) => Object.is(x, b[i]));
}

const sameList = <T,>(prev: T[], next: T[]): T[] => (sameItems(prev, next) ? prev : next);

/** Two objects with the same fields, each the same value or object. */
function sameFields(a: object, b: object): boolean {
  const ka = Object.keys(a), kb = Object.keys(b);
  return ka.length === kb.length && ka.every((k) => Object.is((a as Record<string, unknown>)[k], (b as Record<string, unknown>)[k]));
}

/** Each group that has the same title, state and todos stays the last one; so does the list when they all do. */
function steadyGroups(prev: TodoProjectGroup[], next: TodoProjectGroup[]): TodoProjectGroup[] {
  const byKey = new Map(prev.map((g) => [g.key, g]));
  const out = next.map((g) => {
    const old = byKey.get(g.key);
    return old && old.name === g.name && old.state === g.state && old.folded === g.folded && old.area === g.area && old.unsorted === g.unsorted && sameItems(old.todos, g.todos) ? old : g;
  });
  return sameItems(prev, out) ? prev : out;
}

/** Each list that has the same items stays the last one; so does the map when they all do. */
function steadyLists<T>(prev: ReadonlyMap<string, T[]>, next: ReadonlyMap<string, T[]>): ReadonlyMap<string, T[]> {
  let same = prev.size === next.size;
  const out = new Map<string, T[]>();
  for (const [k, list] of next) {
    const old = prev.get(k);
    const kept = old && sameItems(old, list) ? old : list;
    if (kept !== old) same = false;
    out.set(k, kept);
  }
  return same ? prev : out;
}

/** Each todo's view that has the same fields stays the last one; so does the map when they all do. */
function steadyViews(prev: ReadonlyMap<string, TodoRowView>, next: ReadonlyMap<string, TodoRowView>): ReadonlyMap<string, TodoRowView> {
  let same = prev.size === next.size;
  const out = new Map<string, TodoRowView>();
  for (const [id, v] of next) {
    const old = prev.get(id);
    const kept = old && sameFields(old, v) ? old : v;
    if (kept !== old) same = false;
    out.set(id, kept);
  }
  return same ? prev : out;
}
