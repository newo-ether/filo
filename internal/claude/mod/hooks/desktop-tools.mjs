// Fixed Desktop catalog tools: discovery of the ccd_session_mgmt surface and
// the whitelisted cross-session execution. The caller retains registration and
// surface checks. The execution whitelist is narrower than discovery: start,
// delete and model selection are never dispatched from the gateway.
const TOOL_PREFIX = 'mcp__ccd_session_mgmt__'
const DESKTOP_TOOL_NAMES = new Set([
  'list_sessions', 'get_session', 'list_events', 'set_session_title', 'archive_session', 'unarchive_session',
  'send_message', 'stop_session', 'set_session_model', 'set_session_effort', 'start_session', 'delete_session',
].map(name => TOOL_PREFIX + name))
const CATALOG_TOOLS = new Set([
  'list_sessions', 'get_session', 'list_events', 'set_session_title', 'archive_session', 'unarchive_session',
  'send_message', 'stop_session',
].map(name => TOOL_PREFIX + name))
const READ_TOOLS = new Set([TOOL_PREFIX + 'list_sessions', TOOL_PREFIX + 'get_session', TOOL_PREFIX + 'list_events'])
const TOOL_UUID = /^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$/i
const TOOL_DEADLINE_MS = 15000
const TOOL_TEXT_MAX_BYTES = 64 * 1024
const MAX_MESSAGE_BYTES = 24 * 1024

function isHostSession(value) {
  return typeof value === 'string' && value.startsWith('local_') && TOOL_UUID.test(value.slice(6))
}

function toolRefused(result) {
  return result?.isError === true || typeof result?.deny === 'string'
}

function toolInvalid(reason) {
  return { status: 'invalid', reason }
}

export async function observeDesktopTools($, state, current, deps) {
  if (state.bindingOrigin !== 'desktop' || state.discoveryAttempt === current || state.discoveryPending) return
  state.discoveryAttempt = current
  let timer, status = 'unavailable', tools = []
  try {
    const deadline = new Promise((resolve, reject) => {
      timer = $.clock.after(deps.timeoutMs, () => reject(new Error('discovery timeout')))
    })
    state.discoveryPending = true
    let read
    try { read = $.tool.list() } catch (error) { state.discoveryPending = false; throw error }
    // A timed-out physical read remains the only read, even across registrations.
    const rows = await Promise.race([deadline, Promise.resolve(read).then(
      value => { state.discoveryPending = false; return value },
      error => { state.discoveryPending = false; throw error },
    )])
    status = 'invalid'
    if (Array.isArray(rows) && rows.length <= 512 && rows.every(row => row && typeof row.name === 'string' &&
        row.name.length <= 256 && typeof row.mcp === 'boolean')) {
      tools = rows.filter(row => row.mcp && DESKTOP_TOOL_NAMES.has(row.name)).map(row => row.name).sort()
      if (new Set(tools).size === tools.length) status = 'unverified'
      else tools = []
    }
  } catch (error) {
    if (error instanceof TypeError) return // Older hosts may lack the list method.
    if (String(error) === 'Error: discovery timeout') status = 'timeout'
  } finally {
    try { timer?.cancel() } catch {}
  }
  // Names and caller-supplied tool arguments cannot establish SDK provenance.
  // deps.matches is a zero-argument closure bound by the caller: the native
  // validator rejects handing $ to a function resolved from a data object.
  if (await deps.matches())
    deps.enqueue(state, { kind: 'discovery', discovery: { status, tools } })
}

function validateCommand(command) {
  if (!command || typeof command !== 'object' || Array.isArray(command) || command.operation !== 'desktop-tool' ||
      !CATALOG_TOOLS.has(command.tool))
    return toolInvalid('command-shape')
  const allowed = new Set(['id', 'operation', 'hostSessionId', 'tool', 'message', 'title'])
  if (Object.keys(command).some(key => !allowed.has(key))) return toolInvalid('command-shape')
  const listing = command.tool === TOOL_PREFIX + 'list_sessions'
  if (listing ? command.hostSessionId !== undefined : !isHostSession(command.hostSessionId))
    return toolInvalid(listing ? 'command-shape' : 'host-mismatch')
  if (command.tool === TOOL_PREFIX + 'send_message') {
    if (typeof command.message !== 'string' || !command.message.length ||
        new TextEncoder().encode(command.message).length > MAX_MESSAGE_BYTES) return toolInvalid('message-shape')
    if (command.title !== undefined) return toolInvalid('command-shape')
  }
  if (command.tool === TOOL_PREFIX + 'set_session_title') {
    const title = command.title
    if (typeof title !== 'string' || !title.trim() || title !== title.trim() || title.length > 200)
      return toolInvalid('title-shape')
    if (command.message !== undefined) return toolInvalid('command-shape')
  }
  if (command.tool !== TOOL_PREFIX + 'send_message' && command.tool !== TOOL_PREFIX + 'set_session_title' &&
      (command.message !== undefined || command.title !== undefined)) return toolInvalid('command-shape')
  return undefined
}

async function getHostSession($, hostID) {
  const result = await $.tool.call({ tool: TOOL_PREFIX + 'get_session', session_id: hostID })
  if (toolRefused(result)) return { refused: true }
  if (!result || typeof result !== 'object' || Array.isArray(result) || typeof result.text !== 'string')
    return toolInvalid('result-shape')
  let value
  try { value = JSON.parse(result.text) } catch { return toolInvalid('text-json') }
  if (!value || typeof value !== 'object' || Array.isArray(value) || value.sessionId !== hostID)
    return toolInvalid('host-mismatch')
  return { session: value }
}

async function runTool($, state, command, matches, active) {
  const tool = command.tool
  const args = { tool }
  if (tool !== TOOL_PREFIX + 'list_sessions') args.session_id = command.hostSessionId
  if (tool === TOOL_PREFIX + 'send_message') args.message = command.message
  if (tool === TOOL_PREFIX + 'set_session_title') args.title = command.title
  if (!active()) return { status: 'unknown' }
  const result = await $.tool.call(args)
  if (!active()) return { status: 'unknown' }
  if (toolRefused(result)) return { status: 'refused' }
  if (READ_TOOLS.has(tool)) {
    if (!result || typeof result !== 'object' || Array.isArray(result) || typeof result.text !== 'string')
      return toolInvalid('result-shape')
    if (new TextEncoder().encode(result.text).length > TOOL_TEXT_MAX_BYTES) return toolInvalid('text-too-large')
    return { status: 'matched', text: result.text }
  }
  if (tool === TOOL_PREFIX + 'send_message' || tool === TOOL_PREFIX + 'stop_session') {
    // The native acknowledgement is the delivery evidence; its text is not parsed.
    return { status: 'matched' }
  }
  // Rename and archive outcomes require one exact native readback; an applied
  // mutation is never inferred from an acknowledgement alone.
  if (!active() || !await matches() || !active()) return { status: 'unknown' }
  const verified = await getHostSession($, command.hostSessionId)
  if (!active() || !await matches() || !active()) return { status: 'unknown' }
  if (verified.status === 'invalid') return verified
  if (verified.refused) return { status: 'refused' }
  if (tool === TOOL_PREFIX + 'set_session_title') {
    if (verified.session.title === command.title) return { status: 'applied', title: command.title }
    return { status: 'unknown' }
  }
  const archived = tool === TOOL_PREFIX + 'archive_session'
  if (verified.session.isArchived === archived) return { status: 'applied' }
  return { status: 'unknown' }
}

export async function executeDesktopTool($, state, command, matches) {
  const validation = validateCommand(command)
  if (validation) return validation
  // The native validator forbids reading $.tool as a value, so a host without
  // the tool API surfaces through runTool's native-failure path instead.
  if (state.catalogPhysical) return { status: 'busy' }
  let timer, expired = false
  const slot = {}
  state.catalogPhysical = slot
  try {
    const deadline = new Promise(resolve => {
      timer = $.clock.after(TOOL_DEADLINE_MS, () => {
        expired = true
        resolve(READ_TOOLS.has(command.tool) ? { status: 'timeout' } : { status: 'unknown' })
      })
    })
    // A timeout cannot cancel native permission handling or the physical call.
    const physical = Promise.resolve().then(() => runTool($, state, command, matches, () => !expired)).catch(() => (
      READ_TOOLS.has(command.tool) ? { status: 'unavailable', reason: 'native-failure' } : { status: 'unknown' }
    )).finally(() => {
      if (state.catalogPhysical === slot) state.catalogPhysical = undefined
    })
    return await Promise.race([deadline, physical])
  } finally {
    try { timer?.cancel() } catch {}
  }
}