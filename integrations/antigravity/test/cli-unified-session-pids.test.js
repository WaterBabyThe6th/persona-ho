import test from 'node:test'
import assert from 'node:assert/strict'
import { mkdtempSync, mkdirSync, readFileSync, rmSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { mcpServers } from '../lib/compat.js'
import { createRuntime } from '../../runtime-sdk/index.js'
import { startFakeNode, until } from '../../runtime-sdk/testing/fake-node.js'
import { toAgyId } from '../lib/map.js'
import { createAgyRuntime } from '../lib/runtime.js'

const fakeAcp = fileURLToPath(new URL('./fake-acp-policy.mjs', import.meta.url))

test('mcpServers with cliUnified=true drops Coding Agent MCP to 0 and bypasses mcp-proxy for Assistant', () => {
  const bin = '/opt/persona/bin/personad'
  // 1. Coding Agent: 0 Persona MCP servers
  assert.deepEqual(mcpServers(bin, 'agy-dev-1', false, 'agy:tok', false, { cliUnified: true }), [])
  // 2. Assistant: direct personad mcp without mcp-proxy.mjs
  const asst = mcpServers(bin, 'agy-main-1', true, undefined, false, { cliUnified: true })
  assert.equal(asst.length, 1)
  assert.equal(asst[0].name, 'persona')
  assert.equal(asst[0].command, bin)
  assert.deepEqual(asst[0].args, ['mcp'])
  // 3. Guest: keeps direct personad mcp
  const guest = mcpServers(bin, 'agy-guest-1', true, undefined, true, { cliUnified: true })
  assert.equal(guest.length, 1)
  assert.equal(guest[0].name, 'persona')
  assert.equal(guest[0].command, bin)
  assert.deepEqual(guest[0].args, ['mcp'])
  // 4. Legacy node (cliUnified=false): retains proxy + persona_a2a
  const legacyAgent = mcpServers(bin, 'agy-dev-1', false, 'agy:tok', false, { cliUnified: false })
  assert.equal(legacyAgent.length, 2)
  assert.equal(legacyAgent[0].name, 'persona')
  assert.equal(legacyAgent[1].name, 'persona_a2a')
})

test('runtime-sdk advertises caps.session_pid_attest and reports runtime.session_pids', async () => {
  const events = []
  let helloCaps = null
  const { EventEmitter } = await import('node:events')
  const { PassThrough } = await import('node:stream')

  class FakeSocket extends EventEmitter {
    constructor(input, output) {
      super()
      this._in = input
      this._out = output
      input.on('data', (chunk) => this.emit('data', chunk))
      input.on('end', () => this.emit('end'))
    }
    setEncoding(enc) { this._in.setEncoding(enc) }
    write(data) { return this._out.write(data) }
    end() { this._out.end(); this.emit('close') }
    destroy() { this._out.end(); this.emit('close') }
  }

  const c2s = new PassThrough()
  const s2c = new PassThrough()
  let buf = ''
  c2s.on('data', (chunk) => {
    buf += chunk.toString()
    for (let nl = buf.indexOf('\n'); nl >= 0; nl = buf.indexOf('\n')) {
      const msg = JSON.parse(buf.slice(0, nl))
      buf = buf.slice(nl + 1)
      if (msg.method === 'runtime.hello') {
        helloCaps = msg.params.caps
        s2c.write(JSON.stringify({ id: msg.id, result: { protocol: 1, hub: true, features: ['assistant_pids', 'session_pids', 'cli_unified'] } }) + '\n')
      } else if (msg.event) {
        events.push(msg)
      }
    }
  })

  const rt = createRuntime(
    {
      listSessions: async () => [],
      items: async () => ({ items: [], to_seq: 0 }),
      start: async () => ({ session: { session_id: 's1' } }),
      send: async () => ({ ok: true }),
    },
    {
      runtime: 'agy',
      assistant: true,
      sessionPidAttest: true,
      refreshMs: 0,
      connect: () => {
        const sock = new FakeSocket(s2c, c2s)
        queueMicrotask(() => sock.emit('connect'))
        return sock
      },
    },
  )

  rt.start()
  for (let i = 0; i < 50 && !rt.ready; i++) {
    await new Promise((r) => setTimeout(r, 10))
  }
  assert.equal(rt.ready, true)
  assert.equal(helloCaps?.session_pid_attest, true)
  assert.equal(rt.nodeHas('cli_unified'), true)
  assert.equal(rt.nodeHas('session_pids'), true)

  assert.equal(rt.sessionPid('agy-agent-1', 4242, 'agent'), true)
  assert.equal(rt.sessionPid('agy-main-1', 4243, 'assistant'), true)
  await new Promise((r) => setTimeout(r, 20))
  const last = [...events].reverse().find((e) => e.event === 'runtime.session_pids')
  assert.deepEqual(last?.params?.sessions, {
    'agy-agent-1': { pid: 4242, role: 'agent' },
    'agy-main-1': { pid: 4243, role: 'assistant' },
  })

  // Clearing PID removes entry
  assert.equal(rt.sessionPid('agy-agent-1', 0), true)
  await new Promise((r) => setTimeout(r, 20))
  const afterClear = [...events].reverse().find((e) => e.event === 'runtime.session_pids')
  assert.deepEqual(afterClear?.params?.sessions, {
    'agy-main-1': { pid: 4243, role: 'assistant' },
  })
  rt.stop()
})

test('createAgyRuntime runs 1:1 dedicated agent workers on session_pids nodes with close and idle reaping', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-dedicated-agent-'))
  const binary = join(home, 'agy')
  const record = join(home, 'requests.jsonl')
  mkdirSync(join(home, '.persona', 'assistant'), { recursive: true })
  writeFileSync(record, '')
  writeFileSync(binary, `#!/bin/sh\nexec '${process.execPath}' '${fakeAcp}' --record '${record}' "$@"\n`, { mode: 0o700 })

  const node = await startFakeNode(t, { features: ['assistant_pids', 'session_pids', 'cli_unified'] })
  const runtime = createAgyRuntime({
    home,
    agyBin: binary,
    personadBin: binary,
    socketPath: node.path,
    log: () => {},
    coldStartGateMs: 0,
    agentAcpIdleMs: 120,
    agentAcpMaxIdle: 4,
  })
  t.after(async () => { await runtime.stop(); rmSync(home, { recursive: true, force: true }) })
  await runtime.start()
  await node.ready

  const calls = () => readFileSync(record, 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse)
  const sessionPids = () => node.last('runtime.session_pids')?.sessions ?? {}
  const request = (method, session) => calls().findLast((entry) => entry.method === method && entry.params?.sessionId === toAgyId(session))

  const agentA = (await node.peer.call('session.start', { cwd: home })).session.session_id
  const agentB = (await node.peer.call('session.start', { cwd: home })).session.session_id

  await until('both dedicated agent PIDs reported', () => sessionPids()[agentA]?.pid && sessionPids()[agentB]?.pid)
  const pidA = sessionPids()[agentA].pid
  const pidB = sessionPids()[agentB].pid
  assert.notEqual(pidA, pidB, 'two Coding Agents must NOT share an agy acp worker')
  assert.equal(sessionPids()[agentA].role, 'agent')
  assert.equal(sessionPids()[agentB].role, 'agent')
  // Coding Agents under cli_unified receive 0 Persona MCP servers
  assert.deepEqual(request('session/resume', agentA)?.params?.mcpServers ?? [], [])
  assert.deepEqual(request('session/resume', agentB)?.params?.mcpServers ?? [], [])

  // Closing agentA immediately retires its worker and removes its session_pids entry
  await node.peer.call('session.close', { session_id: agentA })
  await until('agentA retired on close', () => !sessionPids()[agentA])

  // Idle timeout reaps agentB automatically without zombie leaks
  await until('agentB reaped after idle timeout', () => !sessionPids()[agentB], 3000)
})

test('makeAcp prepends personad bin dir ahead of params.env.PATH on cli_unified nodes', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-path-unified-'))
  const binDir = join(home, 'custom-bin')
  mkdirSync(binDir, { recursive: true })
  const binary = join(binDir, 'agy')
  const personad = join(binDir, 'personad')
  const record = join(home, 'requests.jsonl')
  const envLog = join(home, 'env-path.log')
  mkdirSync(join(home, '.persona', 'assistant'), { recursive: true })
  writeFileSync(record, '')
  writeFileSync(envLog, '')
  writeFileSync(personad, '#!/bin/sh\nexit 0\n', { mode: 0o700 })
  writeFileSync(binary, `#!/bin/sh\nprintf '%s\\n' "$PATH" >> '${envLog}'\nexec '${process.execPath}' '${fakeAcp}' --record '${record}' "$@"\n`, { mode: 0o700 })

  const node = await startFakeNode(t, { features: ['assistant_pids', 'session_pids', 'cli_unified'] })
  const runtime = createAgyRuntime({
    home,
    agyBin: binary,
    personadBin: personad,
    socketPath: node.path,
    log: () => {},
    coldStartGateMs: 0,
  })
  t.after(async () => { await runtime.stop(); rmSync(home, { recursive: true, force: true }) })
  await runtime.start()
  await node.ready

  const started = await node.peer.call('session.start', {
    cwd: home,
    env: { PATH: '/usr/bin:/bin' },
  })
  assert.ok(started.session.session_id)

  const recordedPaths = readFileSync(envLog, 'utf8').trim().split('\n').filter(Boolean)
  assert.ok(recordedPaths.length > 0, 'worker should have recorded PATH')
  assert.equal(recordedPaths.at(-1).split(':')[0], binDir, `binDir ${binDir} must be prepended ahead of params.env.PATH, got ${recordedPaths.at(-1)}`)
})

test('legacy node without session_pids binds started Coding Agent to shared acpPool', async (t) => {
  const home = mkdtempSync(join(tmpdir(), 'agy-legacy-pool-'))
  const binary = join(home, 'agy')
  const record = join(home, 'requests.jsonl')
  mkdirSync(join(home, '.persona', 'assistant'), { recursive: true })
  writeFileSync(record, '')
  writeFileSync(binary, `#!/bin/sh\nexec '${process.execPath}' '${fakeAcp}' --record '${record}' "$@"\n`, { mode: 0o700 })

  const node = await startFakeNode(t, { features: ['assistant_pids'] })
  const runtime = createAgyRuntime({
    home,
    agyBin: binary,
    personadBin: binary,
    socketPath: node.path,
    log: () => {},
    coldStartGateMs: 0,
  })
  t.after(async () => { await runtime.stop(); rmSync(home, { recursive: true, force: true }) })
  await runtime.start()
  await node.ready

  const started = await node.peer.call('session.start', { cwd: home })
  const sid = started.session.session_id
  assert.ok(sid)

  await node.peer.call('session.send', { session_id: sid, text: 'hello legacy pool' })
  const calls = readFileSync(record, 'utf8').trim().split('\n').filter(Boolean).map(JSON.parse)
  assert.ok(calls.some((c) => c.method === 'session/prompt' && c.params?.sessionId === toAgyId(sid)), 'legacy shared-pool send must reach bound pool')
})
