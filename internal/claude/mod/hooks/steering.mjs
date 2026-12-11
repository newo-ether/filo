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
