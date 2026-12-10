// Exact-turn active input delivery through native tool-result context.
const STEERING_READ_TIMEOUT_MS = 750

function contextText(command) {
  return 'User follow-up via Filo [' + command.id + ']:\n' + command.text
}

export function queueSteering(state, command, current, stamp) {
  if (state.activeInput && !state.activeInput.reported) return false
  state.activeInput = { id: command.id, text: command.text, turnId: command.turnId,
    current, stamp, expected: contextText(command), state: 'pending' }
  return true
}

function containsExactText(value, expected, budget = { remaining: 16384 }, depth = 0) {
  if (budget.remaining-- <= 0) return false
  if (typeof value === 'string') {
    if (value === expected) return true
    const marker = 'tool.call hook additional context: ' + expected
    let offset = value.indexOf(marker)
    while (offset >= 0) {
      const end = offset + marker.length
      if ((offset === 0 || value[offset - 1] === '\n') &&
          (end === value.length || value[end] === '\n')) return true
      offset = value.indexOf(marker, offset + 1)
    }
    return false
  }
  if (depth >= 32 || !value || typeof value !== 'object') return false
  for (const key in value) {
    if (budget.remaining <= 0) return false
    if (!Object.prototype.hasOwnProperty.call(value, key)) continue
    if (containsExactText(value[key], expected, budget, depth + 1)) return true
  }
  return false
}

async function messagePage($) {
  try {
    return await $.session.messages({ as: 'api', last: 12 })
  } catch (error) {
    // Older Desktop engines support only { agentId, as }. Select the same bounded
    // tail locally after that explicit version response; never retry a mutation.
    if (!String(error).includes('(not last)')) throw error
    const rows = await $.session.messages({ as: 'api' })
    return Array.isArray(rows) ? rows.slice(-12) : rows
  }
}

function readbackContains(rows, pending) {
  if (!Array.isArray(rows) || rows.length > 12) return false
  return rows.some(row => Array.isArray(row?.content) && row.content.some(block => block?.type === 'tool_result' &&
    block.tool_use_id === pending.toolUseId && containsExactText(block.content, pending.expected)))
}

function reportSteering(state, emit, pending, outcome) {
  if (state.activeInput !== pending || pending.reported) return
  pending.outcome = outcome
  if (emit(state, { kind: 'input', observedCommand: pending.id, text: pending.text,
    turnId: pending.turnId, toolUseId: pending.toolUseId, inputState: outcome })) pending.reported = true
}

export function flushSteering(state, emit) {
  const pending = state.activeInput
  if (pending?.outcome && !pending.reported) {
    const outcome = pending.outcome
    pending.outcome = undefined
    reportSteering(state, emit, pending, outcome)
  }
}

export function attachSteering(state, e, result, next) {
  const pending = state.activeInput
  if (!pending || pending.state !== 'pending' || e.agentId || next.signal?.aborted ||
      next.origin?.plugin !== 'engine' || state.binding !== pending.current || state.generation !== pending.stamp ||
      state.terminal || state.activeTurn !== pending.turnId ||
      state.toolBlocks.get(e.tool_use_id)?.turnId !== pending.turnId || !result?.ref || result.deny || result.isError ||
      result.context !== undefined && !Array.isArray(result.context)) return result
  pending.state = 'attached'
  pending.toolUseId = e.tool_use_id
  return { ...result, context: [...(result.context ?? []), pending.expected] }
}

export function beginSteeringRead($, state, e) {
  const pending = state.activeInput
  if (!pending || pending.state !== 'attached' || e.agentId || e.index <= 0 || e.turnId !== pending.turnId) return
  let before
  try {
    // Start the native read before downstream dispatch without holding up the model.
    before = Promise.resolve().then(() => messagePage($)).then(
      value => ({ value }), error => ({ error }))
  } catch {
    // A later request may already have consumed the attached context.
    pending.state = 'uncertain'
    return
  }
  pending.state = 'reading'
  return { pending, before, turnId: e.turnId, index: e.index }
}

async function boundedRead($, state, promise) {
  let timer
  try {
    const timeout = new Promise(resolve => {
      timer = $.clock.after(STEERING_READ_TIMEOUT_MS, () => resolve({ timeout: true }))
    })
    return await Promise.race([promise, timeout])
  } finally { try { timer?.cancel() } catch {} }
}

export async function settleSteeringRead($, state, read, trace, matches, emit) {
  if (!read) return
  const { pending } = read
  const engine = trace?.findLast(link => link.plugin === 'engine' && link.tier === 'core' &&
    link.event === 'turn.step' && ['returned', 'passed'].includes(link.outcome))
  const actual = engine?.received
  if (state.activeInput !== pending || pending.state !== 'reading') return
  if (actual?.turnId !== read.turnId || actual.index !== read.index || actual.agentId || !engine.returned?.usage) {
    // Dispatch without a complete engine receipt is unknown, never non-delivery.
    pending.state = 'uncertain'
    return
  }
  try {
    const before = await boundedRead($, state, read.before)
    if (before.error || before.timeout || !readbackContains(before.value, pending)) throw new Error('unconfirmed')
    const after = await boundedRead($, state, Promise.resolve().then(() => messagePage($)).then(
      value => ({ value }), error => ({ error })))
    if (after.error || after.timeout || !readbackContains(after.value, pending)) throw new Error('unconfirmed')
    if (!await matches() || state.activeInput !== pending) return
    reportSteering(state, emit, pending, 'observed')
  } catch {
    // A missing read after a settled request is unknown, not proof of rejection.
    if (state.activeInput === pending) pending.state = 'uncertain'
  }
}

export function expireSteering(state, turnId, emit) {
  const pending = state.activeInput
  if (!pending || pending.turnId !== turnId || pending.reported) return
  if (pending.state === 'pending' || pending.state === 'attached') {
    reportSteering(state, emit, pending, 'rejected')
    return
  }
  // Let an already-dispatched request finish its bounded readback after completion.
  pending.completed = true
}
