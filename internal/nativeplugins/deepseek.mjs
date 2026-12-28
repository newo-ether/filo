// A Cordis host plugin. It shares the native session controller and never
// launches a second harness, reads login cookies or edits session storage.
import { resolve } from 'node:path'
import { randomUUID } from 'node:crypto'
import { registerPipe } from './session-pipe.mjs'

export const name = 'filo-sessions'
export const inject = ['sessionController', 'modelController', 'permissionPresets', 'commands', 'agents']

const events = new Set(['turn/start', 'turn/end', 'turn/error', 'tool/call', 'tool/result',
  'assistant/message', 'user/message', 'compaction/start', 'compaction/end', 'compaction/failed'])
function pageView(page) {
  // Keep the native pagination boundary even when the first record is an
  // internal input. Never transmit system prompts, tool definitions or traces.
  const before = page.records[0]?.event?.seq
  const records = []
  for (const record of page.records) {
    const e = record.event
    if (record.type !== 'event' || !events.has(e.type)) continue
    const data = e.data
    if (e.type === 'user/message' && data.source?.kind !== 'user') continue
    if (e.type === 'assistant/message') {
      const message = data.message
      const content = message.content.map(p => p.type === 'text' ? { type: 'text', text: p.text } : { type: p.type })
      records.push({ type: 'event', event: { type: e.type, seq: e.seq, time: e.time,
        data: { turn: data.turn, message: { id: message.id, role: message.role, content } } } })
      continue
    }
    records.push({ type: 'event', event: { type: e.type, seq: e.seq, time: e.time, data } })
  }
  return { before, cursor: page.cursor, hasMore: page.hasMore, records }
}

function bindQuestions(ctx, pending, viewers, live) {
  const listen = event => async (request, next) => {
    const session = request.agent?.session?.id
    if (!session || request.signal?.aborted || !live()) return next()
    const id = randomUUID()
    const approval = event === 'approval/request'
    const questions = request.questions ?? []
    if (!approval && (!questions.length || questions.some(q => q.multiSelect || q.intent || q.secret || q.isSecret || q.sensitive))) return next()
    const detail = approval ? [request.toolName, request.reason].filter(Boolean).join('\n') : ''
    if (approval && !detail) return next()
    let accept
    const result = new Promise(resolve => { accept = resolve })
    const view = { id, session, approval, detail,
      ...(approval && typeof request.callId === 'string' && typeof request.toolName === 'string'
        ? { callId: request.callId, toolName: request.toolName } : {}),
      questions: questions.map(({ id, header, question, detail, options }) =>
        ({ id, header, question: [question, detail].filter(Boolean).join('\n'), options })) }
    const released = Promise.withResolvers()
    const forget = () => {
      pending.delete(id)
      released.resolve()
    }
    request.signal?.addEventListener('abort', forget, { once: true })
    pending.set(id, { view, accept, release: forget })
    // The native answerer always stays active. A disconnected phone or
    // unloading the plugin must not block, cancel or silently answer a request.
    // Some hosts have no local answerer until a browser connects. Defer the
    // native no-provider outcome only while Remote is actually watching.
    const whileWatched = async () => {
      while (live() && pending.has(id) && Date.now() < (viewers.get(session) ?? 0)) {
        let timer
        await Promise.race([released.promise, new Promise(r => { timer = setTimeout(r, 1000) })])
        clearTimeout(timer)
      }
    }
    const local = async () => {
      try {
        const value = await next()
        if (approval && value === 'unavailable') await whileWatched()
        return value
      } catch (e) {
        if (!approval && e?.code === 'NO_PROVIDER') await whileWatched()
        throw e
      }
    }
    try { return await Promise.race([local(), result]) }
    finally {
      forget()
      request.signal?.removeEventListener('abort', forget)
    }
  }
  return ['approval/request', 'user-questions/request'].map(event =>
    ctx.on(event, listen(event), { prepend: true }))
}

function answer(pending, request) {
  const item = pending.get(request.id)
  if (!item || item.view.session !== request.sessionId) return { accepted: false }
  let result
  if (item.view.approval) {
    const value = request.answers.decision
    if (!Array.isArray(value) || value.length !== 1 || !['allow-once', 'deny'].includes(value[0])) return { accepted: false }
    result = value[0] === 'allow-once' ? 'allowed-once' : 'rejected'
  } else {
    const answers = []
    for (const q of item.view.questions) {
      const v = request.answers[q.id]
      if (!Array.isArray(v) || v.length !== 1 || typeof v[0] !== 'string') return { accepted: false }
      const selected = q.options?.some(o => o.label === v[0])
      answers.push(selected ? { id: q.id, selected: v } : { id: q.id, selected: [], custom: v[0] })
    }
    result = { answers }
  }
  pending.delete(request.id)
  item.accept(result)
  return { accepted: true }
}

// Read the same occupancy as the native context meter. This projection is
// intentionally absent from list summaries. tokenUsage is cumulative billing.
async function contextMeter(api, sessionId, signal) {
  if (typeof api.projections !== 'function') return
  try {
    const read = AbortSignal.any([signal, AbortSignal.timeout(2000)])
    const snapshot = await api.projections({ sessionId }, read)
    const pressure = snapshot?.values?.contextPressure
    const tokens = pressure?.projectedTokens ?? pressure?.pressureTokens
    const window = pressure?.contextWindow
    const hasCount = Number.isSafeInteger(tokens) && tokens >= 0
    const hasWindow = Number.isSafeInteger(window) && window > 0
    if (hasCount || hasWindow) return { ...(hasCount && { tokens }), ...(hasWindow && { window }) }
  } catch { /* older stores and hosts may not have this optional projection */ }
}

function listView(items, pending) {
  return { items: items.map(s => {
    const v = s.projections?.values ?? {}
    const inbox = v.inbox ?? {}
    const queue = [...(inbox['next-turn'] ?? []), ...(inbox['next-step'] ?? [])]
      .filter(item => item.source?.kind === 'user')
    const question = Array.from(pending.values()).find(p => p.view.session === s.sessionId)?.view
    return { sessionId: s.sessionId, updatedAt: s.updatedAt, cwd: s.cwd, parentSessionId: s.parentSessionId,
      blank: s.blank === true && v.sessionListMetadata?.lastPromptAt == null,
      running: s.running, agentAvailable: s.agentAvailable, queue, question,
      projections: { values: { title: v.title, permissions: v.permissions, modelSelection: v.modelSelection } } }
  }) }
}

// Restrict choices to the presets for which Remote has explicit semantics
// and warnings. A plugin can register or withdraw Auto during the session.
function permissionCatalog(service) {
  const allowed = ['read-only', 'workspace-write', 'danger-full-access', 'auto']
  try {
    const data = service?.catalog?.()
    const modes = data?.options?.map(option => option.value) ?? service?.names
    const available = Array.isArray(modes) ? modes : ['workspace-write', 'danger-full-access']
    return { modes: allowed.filter(name => available.includes(name)), default: data?.defaultPreset }
  } catch { return { modes: [] } }
}

export function apply(ctx) {
  const pending = new Map()
  const compacting = new Set()
  const viewers = new Map()
  const profile = ctx.profileContext
  // Both native interfaces use the same session store. Never offer SDK or headless profiles.
  if (!profile?.home || !['desktop', 'web'].includes(profile.name)) return
  const source = 'deepseek-desktop'
  if (source === 'deepseek-service' && profile.name !== 'web') return
  const path = resolve(profile.home)
  const store = process.platform === 'win32' ? path.toLowerCase() : path
  ctx.effect(() => {
    const close = registerPipe(source, store, async ({ op, request = {} }) => {
      const api = ctx.sessionController
      const signal = AbortSignal.timeout(30000)
      switch (op) {
        case 'info': return { version: 1, profile: profile.name, permissionCatalog: permissionCatalog(ctx.permissionPresets) }
        case 'session/list': {
          const { items } = await api.list({}, signal)
          const data = listView(items, pending)
          for (const s of data.items) s.compacting = compacting.has(s.sessionId)
          return data
        }
        case 'session/page': {
          // events is shared across 0.3 and 0.4. The page alias was removed in 0.4.
          const page = pageView(await api.events(request, signal))
          const now = Date.now()
          for (const [id, until] of viewers) if (until <= now) viewers.delete(id)
          if (!request.beforeSeq) {
            const id = request.address.sessionId
            viewers.set(id, now + 12000)
            page.context = await contextMeter(api, id, signal)
          }
          return page
        }
        case 'session/prompt': return api.prompt(request, signal)
        case 'session/create': return api.create({})
        case 'session/selectModel': return api.selectModel(request)
        case 'session/rename': return api.rename(request)
        case 'session/cancel': {
          const page = await api.events({ address: { kind: 'session', sessionId: request.sessionId }, maxMessages: 8 }, signal)
          const last = page.records.map(record => record.event).findLast(e => e?.data?.turn)
          if (!last || last.type === 'turn/end' || last.data.turn !== request.turn) return { accepted: false }
          return api.cancel({ sessionId: request.sessionId })
        }
        case 'models/catalog': {
          const { groups, default: preset } = await ctx.modelController.catalog()
          return { groups, default: preset }
        }
        case 'answer': return answer(pending, request)
        case 'permission':
        case 'compact': {
          const id = request.sessionId
          const agent = (await api.resolveAgent(id)).agent
          if (!agent || agent.session.id !== id) return { accepted: false }
          if (op === 'permission') {
            const presets = ctx.permissionPresets
            if (!permissionCatalog(presets).modes.includes(request.preset)) return { accepted: false }
            await presets.set(agent.session, request.preset)
            return { accepted: typeof presets.current !== 'function' || presets.current(agent.session) === request.preset }
          }
          if (compacting.has(id)) return { accepted: false }
          compacting.add(id)
          try {
            const result = await ctx.commands.execute(agent, '/compact', [], AbortSignal.timeout(80000))
            return { accepted: result?.result.kind === 'success' }
          } finally { compacting.delete(id) }
        }
        default: return { refused: true }
      }
    })
    // Without a registered pipe, leave native questions and approval handling untouched.
    if (!close) return () => {}
    const listeners = bindQuestions(ctx, pending, viewers, close.live)
    return () => {
      for (const off of listeners) if (typeof off === 'function') off()
      for (const p of pending.values()) p.release()
      viewers.clear()
      close()
    }
  })
}
