// REST client and visual helpers for Agent Masks and Managed Agent Skills.
import { api, enc } from "./api";
import { itemHeaders } from "./manager-choice";
import { supportsIcon, type IconName } from "../ui/icons";

export interface AgentSkill {
  id: string;
  name: string;
  description: string;
  content: string;
  tags: string[];
  source: string; // "managed" | "filesystem" | "imported"
  created_at: string;
  updated_at: string;
}

export interface AgentSkillInput {
  id?: string;
  name: string;
  description: string;
  content: string;
  tags: string[];
  source: string;
}

export interface AgentMask {
  id: string;
  name: string;
  description: string;
  icon: string;
  color: string;
  launcher: string;
  model: string;
  effort: string;
  permission_mode: string;
  readonly: boolean;
  skills: string[];
  plugins: string[];
  system_prompt: string;
  created_at: string;
  updated_at: string;
}

export interface AgentMaskInput {
  id?: string;
  name: string;
  description: string;
  icon: string;
  color: string;
  launcher: string;
  model: string;
  effort: string;
  permission_mode: string;
  readonly: boolean;
  skills: string[];
  plugins: string[];
  system_prompt: string;
}

export interface AgentMasksRequestOptions {
  signal?: AbortSignal;
  manager?: string;
}

export const MASK_ICON_PRESETS: readonly IconName[] = [
  "spark",
  "shield",
  "code",
  "terminal",
  "search",
  "book",
  "tool",
  "layers",
] as const;

export const MASK_COLOR_PRESETS = [
  "blue",
  "purple",
  "green",
  "orange",
  "red",
  "teal",
  "slate",
] as const;

export type MaskColor = (typeof MASK_COLOR_PRESETS)[number];

/** Resolve a mask's icon string to a valid design-system IconName. */
export function maskIconName(icon: string | undefined): IconName {
  return icon && supportsIcon(icon) ? (icon as IconName) : "spark";
}

/** Semantic CSS token classes for a mask's color preset (works in light and dark themes). */
export function maskColorClasses(color: string | undefined): { dot: string; badge: string; border: string } {
  switch (color) {
    case "purple":
      return { dot: "bg-ai", badge: "bg-ai-tint text-ai", border: "shadow-[0_0_0_1.5px_var(--ai)]" };
    case "green":
      return { dot: "bg-green", badge: "bg-green-tint text-green", border: "shadow-[0_0_0_1.5px_var(--green)]" };
    case "orange":
      return { dot: "bg-orange", badge: "bg-orange-tint text-orange", border: "shadow-[0_0_0_1.5px_var(--orange)]" };
    case "red":
      return { dot: "bg-red", badge: "bg-red-tint text-red", border: "shadow-[0_0_0_1.5px_var(--red)]" };
    case "teal":
      return { dot: "bg-source-desktop", badge: "bg-inset text-source-desktop shadow-hairline", border: "shadow-[0_0_0_1.5px_var(--source-desktop)]" };
    case "slate":
      return { dot: "bg-ink-2", badge: "bg-inset text-ink-2 shadow-hairline", border: "shadow-[0_0_0_1.5px_var(--ink-2)]" };
    case "blue":
    default:
      return { dot: "bg-accent", badge: "bg-accent-tint text-accent-ink", border: "shadow-[0_0_0_1.5px_var(--accent)]" };
  }
}

function requestOptions(opts?: AgentMasksRequestOptions) {
  const headers = opts?.manager ? itemHeaders(opts.manager) : undefined;
  return {
    ...(headers ? { headers } : {}),
    ...(opts?.signal ? { signal: opts.signal } : {}),
  };
}

export async function listAgentSkills(opts?: AgentMasksRequestOptions): Promise<AgentSkill[]> {
  const res = await api<{ skills?: AgentSkill[] | null }>("/agent-skills", requestOptions(opts));
  return Array.isArray(res?.skills) ? res.skills : [];
}

export async function getAgentSkill(id: string, opts?: AgentMasksRequestOptions): Promise<AgentSkill> {
  const res = await api<{ skill: AgentSkill }>(`/agent-skills/${enc(id)}`, requestOptions(opts));
  return res.skill;
}

export async function createAgentSkill(input: AgentSkillInput, opts?: AgentMasksRequestOptions): Promise<AgentSkill> {
  const body = {
    ...(input.id?.trim() ? { id: input.id.trim() } : {}),
    name: input.name,
    description: input.description,
    content: input.content,
    tags: input.tags,
    source: input.source,
  };
  const res = await api<{ skill: AgentSkill }>("/agent-skills", {
    method: "POST",
    json: body,
    ...requestOptions(opts),
  });
  return res.skill;
}

export async function updateAgentSkill(
  id: string,
  input: Omit<AgentSkillInput, "id">,
  opts?: AgentMasksRequestOptions,
): Promise<AgentSkill> {
  const body = {
    name: input.name,
    description: input.description,
    content: input.content,
    tags: input.tags,
    source: input.source,
  };
  const res = await api<{ skill: AgentSkill }>(`/agent-skills/${enc(id)}`, {
    method: "PUT",
    json: body,
    ...requestOptions(opts),
  });
  return res.skill;
}

export async function deleteAgentSkill(id: string, opts?: AgentMasksRequestOptions): Promise<{ ok: true; id: string }> {
  return api<{ ok: true; id: string }>(`/agent-skills/${enc(id)}`, {
    method: "DELETE",
    ...requestOptions(opts),
  });
}

export async function listAgentMasks(opts?: AgentMasksRequestOptions): Promise<AgentMask[]> {
  const res = await api<{ masks?: AgentMask[] | null }>("/agent-masks", requestOptions(opts));
  return Array.isArray(res?.masks) ? res.masks : [];
}

export async function getAgentMask(id: string, opts?: AgentMasksRequestOptions): Promise<AgentMask> {
  const res = await api<{ mask: AgentMask }>(`/agent-masks/${enc(id)}`, requestOptions(opts));
  return res.mask;
}

export async function createAgentMask(input: AgentMaskInput, opts?: AgentMasksRequestOptions): Promise<AgentMask> {
  const body = {
    ...(input.id?.trim() ? { id: input.id.trim() } : {}),
    name: input.name,
    description: input.description,
    icon: input.icon,
    color: input.color,
    launcher: input.launcher,
    model: input.model,
    effort: input.effort,
    permission_mode: input.permission_mode,
    readonly: input.readonly,
    skills: input.skills,
    plugins: input.plugins,
    system_prompt: input.system_prompt,
  };
  const res = await api<{ mask: AgentMask }>("/agent-masks", {
    method: "POST",
    json: body,
    ...requestOptions(opts),
  });
  return res.mask;
}

export async function updateAgentMask(
  id: string,
  input: Omit<AgentMaskInput, "id">,
  opts?: AgentMasksRequestOptions,
): Promise<AgentMask> {
  const body = {
    name: input.name,
    description: input.description,
    icon: input.icon,
    color: input.color,
    launcher: input.launcher,
    model: input.model,
    effort: input.effort,
    permission_mode: input.permission_mode,
    readonly: input.readonly,
    skills: input.skills,
    plugins: input.plugins,
    system_prompt: input.system_prompt,
  };
  const res = await api<{ mask: AgentMask }>(`/agent-masks/${enc(id)}`, {
    method: "PUT",
    json: body,
    ...requestOptions(opts),
  });
  return res.mask;
}

export async function deleteAgentMask(id: string, opts?: AgentMasksRequestOptions): Promise<{ ok: true; id: string }> {
  return api<{ ok: true; id: string }>(`/agent-masks/${enc(id)}`, {
    method: "DELETE",
    ...requestOptions(opts),
  });
}
