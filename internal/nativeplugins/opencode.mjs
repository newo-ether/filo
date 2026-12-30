// OpenCode's TUI owns a single route. The shared server can also see old
// conversations so it may never be used to enumerate terminal windows.
import { Plugin } from '@opencode/plugin/tui'
import { providerDirectory, registerPipe } from './session-pipe.mjs'

export default Plugin.define({
  id: 'filo-terminal',
  setup(ctx) {
    const dir = providerDirectory()
    if (!dir) return
    const current = () => {
      const route = ctx.ui.router.current()
      return route?.type === 'session' ? route.sessionID : undefined
    }
    let active, close, generation = 0
    let remaining = 0, delay = 4
    function sync() {
      let id
      try { id = current() } catch { /* during route teardown */ }
      // Use the existing 250 ms timer. A failed bind or a rotated key
      // must recover even if the user stays on this route without typing.
      if (id === active) {
        if (!id || --remaining > 0) return
        if (close && close.live?.() !== false) {
          remaining = 8
          delay = 4
          return
        }
      } else {
        delay = 4
      }
      close?.()
      close = undefined
      active = id
      const revision = ++generation
      if (!id) return
      remaining = delay
      delay = Math.min(delay * 2, 32)
      try {
        close = registerPipe('opencode', id, async ({ op, request }) => {
          if (generation !== revision || current() !== id) throw new Error('Terminal moved')
          if (op === 'info') return { version: 1, sessionId: id }
          if (op !== 'session' || request.sessionID !== id) throw new Error('Wrong terminal')
          const data = await execute(ctx, id, request)
          if (generation !== revision || current() !== id) throw new Error('Terminal moved')
          return data ?? {}
        }, dir)
      } catch { /* Never interfere with native input or startup. */ }
    }
    sync()
    const timer = setInterval(sync, 250)
    timer.unref?.()
    return () => {
      clearInterval(timer)
      generation++
      close?.()
    }
  }
})

// Keep the request vocabulary closed. The worker cannot provide a URL,
// a client method, a workspace path or a different session.
async function execute(ctx, sessionID, { operation, input, cursor, item }) {
  const api = ctx.client
  const session = api.session
  const ref = { sessionID }
  switch (operation) {
    case 'get': return { data: await session.get(ref) }
    case 'message': return api.message.list(cursor ? { sessionID, cursor } : { sessionID, order: 'desc', limit: input?.limit === 1 ? 1 : 50 })
    case 'model': {
      // Model settings can include credentials. Only publish selection fields.
      const models = await api.model.list({ location: ctx.location })
      return { data: models.data.map(({ id, providerID, name, type, status, enabled, variants, limit }) =>
        ({ id, providerID, name, type, status, enabled, variants: variants?.map(({ id }) => ({ id })),
          limit: { context: limit?.context } })) }
    }
    case 'inbox': return { data: await session.inbox.list(ref) }
    case 'permission': return { data: await api.permission.list(ref) }
    case 'form': return { data: await session.form.list(ref) }
    case 'send': {
      const { text, delivery, metadata } = input
      return { data: await session.prompt({ sessionID, text, delivery, metadata }) }
    }
    case 'select': return session.switchModel({ sessionID, model: input.model })
    case 'rename': return session.update({ sessionID, title: input.title })
    case 'compact': return { data: await session.compact(ref) }
    case 'stop': return session.interrupt(ref)
    case 'answer': return session.form.reply({ sessionID, formID: item, answer: input.answer })
    case 'decide':
      if (input.decision === 'once' || input.decision === 'reject') {
        return api.permission.reply({ sessionID, requestID: item, decision: input.decision })
      }
  }
  throw new Error('Unsupported request')
}
