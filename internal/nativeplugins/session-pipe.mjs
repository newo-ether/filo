// The worker and the selected native profile share one private installation key.
// Handshake and framing match the current-user pipe in Agora Desktop.
import { createHash, createHmac, randomBytes, timingSafeEqual } from 'node:crypto'
import { createServer } from 'node:net'
import { dirname, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import { readFileSync, unlinkSync, writeFileSync } from 'node:fs'

function serve(socket, checkKey, dispatch) {
  let bytes = Buffer.alloc(0)
  let stage = 'proof'
  const key = checkKey()
  if (!key) return socket.destroy()
  const challenge = randomBytes(32)
  const proof = role => createHmac('sha256', key).update(Buffer.of(role)).update(challenge).digest()
  socket.setTimeout(5000, () => socket.destroy())
  socket.on('error', () => socket.destroy())
  socket.write(challenge)
  socket.on('data', data => {
    try {
      if (stage === 'sent' || bytes.length + data.length > 1048612) return socket.destroy()
      bytes = Buffer.concat([bytes, data])
      if (stage === 'proof') {
        if (bytes.length < 32) return
        if (!timingSafeEqual(proof(1), bytes.subarray(0, 32))) return socket.destroy()
        bytes = bytes.subarray(32)
        socket.write(proof(2))
        stage = 'request'
      }
      if (bytes.length < 4) return
      const length = bytes.readUInt32LE()
      if (!length || length > 1048576 || bytes.length > length + 4) return socket.destroy()
      if (bytes.length < length + 4) return
      if (!checkKey()) return socket.destroy()
      stage = 'sent'
      socket.setTimeout(90000)
      const request = JSON.parse(bytes.toString('utf8', 4))
      bytes = null
      void Promise.resolve().then(() => dispatch(request)).then(answer => {
        if (!socket.destroyed && checkKey()) reply(answer)
        else socket.destroy()
      }).catch(() => reply({ refused: true }))
    } catch { socket.destroy() }
  })
  function reply(value) {
    if (socket.destroyed) return
    try {
      const data = Buffer.from(JSON.stringify(value))
      if (!data.length || data.length > 8388608) return socket.destroy()
      const header = Buffer.alloc(4)
      header.writeUInt32LE(data.length)
      socket.end(Buffer.concat([header, data]))
    } catch { socket.destroy() }
  }
}

export function registerPipe(source, store, dispatch, directory) {
  if (process.platform !== 'win32') return
  const dir = directory ?? dirname(fileURLToPath(import.meta.url))
  const keyPath = join(dir, source + '.key')
  const tag = randomBytes(12).toString('hex')
  const id = source + '-' + process.pid + '-' + tag
  const record = join(dir, id + '.host')
  const digest = x => createHash('sha256').update(x).digest('hex')
  let initial
  const checkKey = () => {
    try {
      const loaded = readFileSync(keyPath)
      if (loaded.length === 32 && (!initial || timingSafeEqual(loaded, initial))) return loaded
    } catch { /* An uninstalled integration leaves the native client alone. */ }
  }
  initial = checkKey()
  if (!initial) return
  const storeId = digest(store)
  const clients = new Set()
  let closed = false
  const pipe = createServer(socket => {
    if (closed || clients.size >= 24) return socket.destroy()
    clients.add(socket)
    socket.once('close', () => clients.delete(socket))
    serve(socket, checkKey, request => {
      if (request.storeId !== storeId) throw new Error('Host profile changed')
      return dispatch(request)
    })
  })
  function close() {
    if (closed) return
    closed = true
    for (const c of clients) c.destroy()
    pipe.close()
    try { unlinkSync(record) } catch { /* Stale records are ignored by the reader. */ }
    process.off('exit', close)
  }
  pipe.on('error', close)
  pipe.unref()
  pipe.listen('\\\\.\\pipe\\filo-' + id + '-' + digest(initial), () => {
    if (closed) return
    try {
      writeFileSync(record, JSON.stringify({ storeId }), { flag: 'wx', mode: 0o600 })
      process.once('exit', close)
    } catch { close() }
  })
  close.live = () => !closed && !!checkKey()
  return close
}
