package service

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Exercise the installed plugin's route and timer logic without an OpenCode profile or service.
func TestOpenCodePluginRecoversTheSameRouteWithoutInput(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("requires Node.js")
	}
	src, err := os.ReadFile("../nativeplugins/opencode.mjs")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	for name, body := range map[string]string{
		"opencode.mjs": strings.Replace(string(src), "import { Plugin } from '@opencode/plugin/tui'", "const Plugin = { define: x => x }", 1),
		"session-pipe.mjs": `
export const providerDirectory = () => 'fixture'
export const registerPipe = (...args) => globalThis.register(...args)
`,
		"test.mjs": `
import plugin from './opencode.mjs'
import assert from 'node:assert/strict'
let route, tick, attempts = 0, ready = false, key = 0, active, timers = 0, legacy = false
globalThis.setInterval = (f, ms) => {
  assert.equal(ms, 250)
  assert.equal(++timers, 1)
  tick = f
  return f
}
globalThis.clearInterval = f => { assert.equal(f, tick); timers-- }
function advance(n) { while (n-- > 0) tick() }
globalThis.register = (source, id, rpc) => {
  assert.equal(source, 'opencode')
  assert.equal(active, undefined)
  attempts++
  if (!ready) {
    if (attempts === 2) throw Error('transient startup failure')
    return
  }
  const original = key
  active = { id, rpc }
  const close = () => { active = undefined }
  if (!legacy) close.live = () => original === key
  return close
}
const dispose = plugin.setup({ ui: { router: { current: () => route } } })
advance(40)
route = { type: 'session' }
advance(40)
assert.equal(attempts, 0)
route = { type: 'session', sessionID: 'new' }
advance(1)
assert.equal(attempts, 1)
advance(39)
assert.equal(attempts, 4, 'attempts at 0, 1, 3 and 7 seconds')
ready = true
advance(40)
assert.equal((await active.rpc({ op: 'info' })).sessionId, 'new')
const healthy = active
advance(80)
assert.equal(active, healthy)
key++
advance(40)
assert.notEqual(active, healthy)
await assert.rejects(healthy.rpc({ op: 'info' }))
const previous = active
route = { type: 'session', sessionID: 'resumed' }
advance(1)
assert.equal(active.id, 'resumed')
await assert.rejects(previous.rpc({ op: 'info' }))
route = { type: 'home' }
advance(1)
assert.equal(active, undefined)
ready = false
route = { type: 'session', sessionID: 'pending' }
advance(8)
ready = true
legacy = true
route = { type: 'session', sessionID: 'resumed' }
advance(1)
assert.equal(active.id, 'resumed')
const last = active
advance(40)
assert.equal(active, last)
dispose()
assert.equal(timers, 0)
assert.equal(active, undefined)
await assert.rejects(last.rpc({ op: 'info' }))
`,
	} {
		if err = os.WriteFile(filepath.Join(dir, name), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, node, "test.mjs")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "NODE_OPTIONS=")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, output)
	}
}
