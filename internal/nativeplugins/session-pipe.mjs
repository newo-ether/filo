// The worker and the selected native profile share one private installation key.
// Handshake and framing match the current-user pipe in Agora Desktop.
import { createHash, createHmac, randomBytes, timingSafeEqual } from 'node:crypto'
import { createServer } from 'node:net'
import { dirname, isAbsolute, join } from 'node:path'
import { homedir } from 'node:os'
import { fileURLToPath } from 'node:url'
import { closeSync, constants, fstatSync, lstatSync, mkdirSync, openSync, readFileSync, readSync, unlinkSync, writeFileSync } from 'node:fs'

const linux = process.platform === 'linux'
const digest = x => createHash('sha256').update(x).digest('hex')

export function providerDirectory() {
  const xdg = process.env.XDG_DATA_HOME
  const base = linux
    ? (xdg && isAbsolute(xdg) ? xdg : join(homedir(), '.local', 'share'))
    : process.env.LOCALAPPDATA
  if (base && isAbsolute(base)) return join(base, 'Filo', 'providers')
}

function privateDir(dir) {
  try {
    const entry = lstatSync(dir)
    return entry.isDirectory() && entry.uid === process.geteuid() && !(entry.mode & 0o077)
  } catch { return false }
}

function endpoint(name) {
  if (!linux) return '\\\\.\\pipe\\' + name
  const uid = process.geteuid()
  let base = process.env.XDG_RUNTIME_DIR
  if (!base || !isAbsolute(base) || Buffer.byteLength(base) > 54 || !privateDir(base)) base = '/run/user/' + uid
  let dir
  try {
    lstatSync(base)
    if (!privateDir(base)) return
    dir = join(base, 'filo')
  } catch (error) {
    if (error.code !== 'ENOENT') return
    dir = '/tmp/filo-' + uid
  }
  try { mkdirSync(dir, { mode: 0o700 }) } catch (error) { if (error.code !== 'EEXIST') return }
  if (privateDir(dir)) return join(dir, digest(name).slice(0, 40) + '.sock')
}

function readKey(path) {
  if (!linux) return readFileSync(path)
  const fd = openSync(path, constants.O_RDONLY | constants.O_NOFOLLOW | constants.O_NONBLOCK)
  try {
    const st = fstatSync(fd)
    if (!st.isFile() || st.uid !== process.geteuid() || st.nlink !== 1 || (st.mode & 0o077) || st.size !== 32) return
    const data = Buffer.alloc(33)
    if (readSync(fd, data, 0, 33, 0) === 32) return data.subarray(0, 32)
  } finally { closeSync(fd) }
}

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
  if (!linux && process.platform !== 'win32') return
  const dir = directory ?? dirname(fileURLToPath(import.meta.url))
  if (linux && !privateDir(dir)) return
  const keyPath = join(dir, source + '.key')
  const tag = randomBytes(12).toString('hex')
  const id = source + '-' + process.pid + '-' + tag
  const record = join(dir, id + '.host')
  let initial
  const checkKey = () => {
    try {
      const loaded = readKey(keyPath)
      if (loaded?.length === 32 && (!initial || timingSafeEqual(loaded, initial))) return loaded
    } catch { /* An uninstalled integration leaves the native client alone. */ }
  }
  initial = checkKey()
  if (!initial) return
  const address = endpoint('filo-' + id + '-' + digest(initial))
  if (!address) return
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
  pipe.listen(address, () => {
    if (closed) return
    try {
      writeFileSync(record, JSON.stringify({ storeId }), { flag: 'wx', mode: 0o600 })
      process.once('exit', close)
    } catch { close() }
  })
  close.live = () => !closed && !!checkKey()
  return close
}
