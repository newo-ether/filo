// OpenCode's TUI owns a single route. The shared server can also see old
// conversations so it may never be used to enumerate terminal windows.
import { Plugin } from '@opencode/plugin/tui'
import { join } from 'node:path'
import { registerPipe } from './session-pipe.mjs'

export default Plugin.define({
  id: 'filo-terminal',
  setup(ctx) {
    if (process.platform !== 'win32' || !process.env.LOCALAPPDATA) return
    const dir = join(process.env.LOCALAPPDATA, 'Filo', 'providers')
    const current = () => {
      const route = ctx.ui.router.current()
      return route?.type === 'session' ? route.sessionID : undefined
    }
    let active, close, generation = 0
    function sync() {
      let id
      try { id = current() } catch { /* during route teardown */ }
      if (id === active) return
      close?.()
      close = undefined
      active = id
      const revision = ++generation
      if (!id) return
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
    case 'message': return api.message.list(cursor ? { sessionID, cursor } : { sessionID, order: 'desc', limit: 50 })
    case 'model': return api.model.list({ location: ctx.location })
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
