// Active input through the native prompt queue. This is the same path the
// terminal uses when the user types while Claude works: the engine absorbs the
// prompt at the next step boundary of the running turn, or starts it as the
// next turn when the running turn has no further step.
// Evidence (2.1.341): prompt.submit({wait:false}) resolves when the engine
// dequeues the prompt; a mid-turn absorption keeps the running turn identity.
const EARLY_REFUSAL_MS = 250

export function submitActive($, state, command, emit) {
  const turnId = state.nativeStart?.turnId ?? state.activeTurn
  const binding = state.binding, stamp = state.generation
  let queuedEarly = false
  const outcome = Promise.resolve()
    .then(() => $.prompt.submit({ text: command.text, asUser: true, wait: false }))
    .then(result => {
      if (result?.drop !== undefined) return { inputState: 'rejected', turnId }
      const current = state.nativeStart?.turnId
      // A different running turn means the engine started this prompt as its own turn.
      return current && current !== turnId ? { inputState: 'observed', turnId: current } :
        { inputState: 'absorbed', turnId }
    }, () => ({ inputState: 'rejected', turnId }))
  void outcome.then(settled => {
    // An immediate refusal travels solely through the command result; only a
    // rejection arriving after the prompt was reported as queued settles that
    // queued receipt with an input event.
    if (settled.inputState === 'rejected' && !queuedEarly) return
    if (state.binding !== binding || state.generation !== stamp || state.terminal ||
        typeof settled.turnId !== 'string' || !/^[A-Za-z0-9_-]{1,256}$/.test(settled.turnId)) return
    emit(state, { kind: 'input', observedCommand: command.id, text: command.text, ...settled })
  }).catch(() => {})
  let timer
  const early = new Promise(resolve => {
    timer = $.clock.after(EARLY_REFUSAL_MS, () => { queuedEarly = true; resolve(undefined) })
  })
  // The native queue may hold the prompt until the running turn ends; the
  // control pump must not wait for it. Only an immediate refusal is reported
  // as a refused command; any later outcome arrives as an input event.
  return Promise.race([early, outcome]).then(settled => settled?.inputState !== 'rejected')
    .finally(() => { try { timer?.cancel() } catch {} })
}

// The native permission dialog remains usable. Its AbortSignal wins over a
// late remote choice. No remembered rules, tool rewrites or session grants.
function approvalDetails(e) {
  if (e.agent_id || !['default', 'acceptEdits'].includes(e.permission_mode)) return
  const tool = e.tool_name, args = e.tool_input
  if (!args || typeof args !== 'object' || Array.isArray(args)) return
  let kind, summary
  if (tool === 'Bash' || tool === 'PowerShell') {
    if (typeof args.command !== 'string' || !args.command.trim()) return
    kind = 'commandExecution'
    const { command, ...flags } = args
    summary = tool + '\n' + command
    if (Object.keys(flags).length) summary += '\n' + JSON.stringify(flags, null, 2)
  } else if (tool === 'Write' || tool === 'Edit') {
    if (typeof args.file_path !== 'string' || !args.file_path.trim()) return
    kind = 'fileChange'
    summary = tool + '\n' + JSON.stringify(args, null, 2)
  } else return
  if (new TextEncoder().encode(summary).length > 24000) return
  return kind === 'commandExecution'
    ? { kind, summary, commandBytes: new TextEncoder().encode(args.command).length }
    : { kind, summary }
}

export function registerApprovals(on, state) {
  const open = new Map()
  state.cancelApprovals = () => { for (const p of open.values()) p.cancel() }
  state.currentApproval = () => open.values().next().value?.card
  state.answerApproval = command => {
    const item = open.values().next().value
    if (!item || item.card.id !== command.requestId || item.card.turnId !== command.turnId ||
        !['allow-once', 'deny'].includes(command.decision)) return false
    return item.finish(command.decision)
  }
  on('classic.PermissionRequest', async ($, e, next) => {
    // Give native settings and all downstream hooks their normal priority.
    const current = state.binding, turnId = state.activeTurn
    const native = await next(e)
    try {
      const signal = next.signal
      if (!current || current.headless || !turnId || !signal || signal.aborted ||
          native && Object.keys(native).length || e.session_id !== current.sessionId ||
          current !== state.binding || turnId !== state.activeTurn || open.size >= 8) return native
      const details = approvalDetails(e)
      if (!details) return native
      const card = { ...details, id: crypto.randomUUID(), turnId }
      return await new Promise(resolve => {
        let timer
        const cancel = () => finish()
        const finish = choice => {
          if (!open.delete(card.id)) return false
          try { timer?.cancel() } catch {}
          try { signal.removeEventListener('abort', cancel) } catch {}
          if (!choice || signal.aborted || current !== state.binding || turnId !== state.activeTurn) {
            resolve(native)
            return false
          }
          resolve({ decision: { behavior: choice === 'allow-once' ? 'allow' : 'deny' } })
          return true
        }
        open.set(card.id, { card, cancel, finish })
        try {
          signal.addEventListener('abort', cancel, { once: true })
          // Keep a margin under Claude's 40 second classic hook budget.
          timer = $.clock.after(34000, cancel)
          if (signal.aborted) cancel()
        } catch { cancel() }
      })
    } catch { return native }
  }).catch(async ($, e, next) => next(e))
}
