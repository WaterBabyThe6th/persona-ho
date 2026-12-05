import { existsSync } from 'node:fs'
import { basename, dirname, extname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { defaultStateRoot, legacyEnvName } from '../../runtime-sdk/lib/compat.js'
import { stateDir } from '../../runtime-sdk/lib/identity.js'
import { selfPackage } from '../../runtime-sdk/lib/package.js'

// The previous context tag still begins a cached preview; its literal stays in this adapter.
export function contextOpening(text) {
  return /^(?:<persona-context\b|<jarvis-context\b)/.test(text)
}
// Keep the old explicit override's spelling here, rather than spreading it across tests and callers.
export const legacyDaemonBinOption = ['jar', 'visdBin'].join('')

// On Windows the daemon is personad.exe: without the suffix it was never found, so the assistant got no Persona tools.
const exe = (options) => ((options.platform || process.platform) === 'win32' ? '.exe' : '')
export function daemonCandidates(home, options) {
  // An explicit runtime home owns discovery too; an ambient PERSONA_HOME must not replace it.
  const roots = options.stateHome ? [options.stateHome] : [home ? stateDir(home, {}) : stateDir(), join(home, '.persona'), join(home, '.jarvis')]
  const x = exe(options)
  return [options.personadBin, options[legacyDaemonBinOption], ...roots.flatMap((root) => [join(root, 'bin', 'personad' + x), join(root, 'bin', 'jarvisd' + x)])]
  // Legacy caller: options.jarvisdBin
}
export function daemonBinary(home, options) {
  const name = 'personad' + exe(options)
  return daemonCandidates(home, options).find((p) => p && existsSync(p)) || join(options.stateHome || defaultStateRoot(home), 'bin', name)
}
const SOURCE_MCP_PROXY = fileURLToPath(new URL('../mcp-proxy.mjs', import.meta.url))
const SOURCE_MEDIA_GUARD = fileURLToPath(new URL('../media-guard.mjs', import.meta.url))
const SOURCE_PACKAGE = selfPackage(import.meta.url, 'persona-antigravity-runtime', 2)
function stableCurrentPath(source) {
  if (!SOURCE_PACKAGE.store) return source
  const current = join(SOURCE_PACKAGE.store, 'current', 'antigravity', basename(source))
  // Node resolves current to its hash at import time. Resolve it again for each new or resumed ACP session instead.
  return existsSync(current) ? current : source
}
function mcpProxyPath() {
  return stableCurrentPath(SOURCE_MCP_PROXY)
}
export function mediaGuardPath() {
  // The active-version lease keeps this running generation present; choosing current once here could go stale later.
  return SOURCE_MEDIA_GUARD
}
export function mcpServers(bin, pid, assistant, a2aToken, guest = false, options = {}) {
  const env = []
  for (const [name, value] of [
    ['PERSONA_SESSION_ID', pid],
    ...(assistant ? [['PERSONA_ASSISTANT', '1']] : []),
    ...(guest ? [['PERSONA_GUEST', '1']] : []),
  ]) {
    env.push({ name, value }, { name: legacyEnvName(name), value })
  }
  if (guest) return [{ name: 'persona', command: bin, args: ['mcp'], env }]
  // 当节点声明 cli_unified 能力时：普通 Coding Agent 的 Persona MCP 归零（全走统一 persona CLI）；
  // 主会话 / 助手直连极简 3 工具 MCP（免走 mcp-proxy.mjs 与 persona_call 折叠）。
  if (options?.cliUnified) {
    if (!assistant) return []
    return [{ name: 'persona', command: bin, args: ['mcp'], env }]
  }
  // Route regular Agent persona tools through the agent-mode proxy so agy's eager tool budget keeps core/leader
  // coordination tools declared while secondary tools stay reachable via persona_call (#7333, #15822).
  // Keep persona_a2a on its separate direct scoped server.
  if (!assistant) {
    const server = { name: 'persona', command: process.execPath, args: [mcpProxyPath(), '--agent', bin, 'mcp'], env }
    if (!a2aToken) return [server]
    return [
      { ...server, env: [...env, { name: 'PERSONA_MCP_EXCLUDE_A2A', value: '1' }] },
      { name: 'persona_a2a', command: bin, args: ['mcp'], env: [...env, { name: 'PERSONA_A2A_TOKEN', value: a2aToken }] },
    ]
  }
  return [{ name: 'persona', command: process.execPath, args: [mcpProxyPath(), bin, 'mcp'], env }]
}
export function assistantSearchPaths(home) {
  return [...new Set([join(stateDir(home), 'assistant', '.bin'), join(home, '.jarvis', 'assistant', '.bin'), join(home, '.local', 'bin')])]
}
// The node's program (--personad-bin, else personad), or persona-node beside it, a Persona Link install's (#14582).
export function nodeProgram(home, options) {
  const bin = daemonBinary(home, options)
  const link = join(dirname(bin), 'persona-node' + extname(bin))
  return existsSync(bin) ? bin : existsSync(link) ? link : ''
}
