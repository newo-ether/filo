package service

import (
	"encoding/json"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/newo-ether/filo/internal/protocol"
)

func TestNativeMeterKeepsMeasuredZeroAndOnlyReportsKnownFields(t *testing.T) {
	for _, n := range []float64{0, 8000, 16385, -1, 1.5, math.NaN(), math.Inf(1), 1 << 31} {
		for _, window := range []float64{16384, .8, -1, math.Inf(1), 1 << 31} {
			r := &protocol.Runtime{}
			c := &nativeContext{Tokens: &n, Window: window}
			c.apply(r)
			valid := window == 16384 && (n == 0 || n == 8000 || n == 16385)
			if valid && (r.ContextTokens == nil || *r.ContextTokens != n || *r.ContextWindow != window) ||
				!valid && (r.ContextTokens != nil || r.ContextWindow != nil) {
				t.Errorf("unexpected meter for %v/%v", n, window)
			}
		}
	}
	var missing *nativeContext
	r := &protocol.Runtime{}
	missing.apply(r)
	(&nativeContext{Window: 500}).apply(r)
	if r.ContextTokens != nil || r.ContextWindow == nil || *r.ContextWindow != 500 {
		t.Fatal("missing usage reported as zero or actual window lost")
	}
	r = &protocol.Runtime{}
	n := 0.0
	(&nativeContext{Tokens: &n}).apply(r)
	if r.ContextTokens == nil || *r.ContextTokens != 0 || r.ContextWindow != nil {
		t.Fatal("unknown limit or measured zero lost")
	}
}

func TestHarnessBlankIsCatalogOnly(t *testing.T) {
	var items []harnessSession
	if err := json.Unmarshal([]byte(`[{"sessionId":"a","blank":true,"cwd":"work"},{"sessionId":"b","blank":false,"projections":{"values":{"title":"New Chat"}}},{"sessionId":"c","blank":true,"running":true},{"sessionId":"d","blank":true,"compacting":true},{"sessionId":"e","blank":true,"queue":[{}]},{"sessionId":"f","blank":true,"question":{"id":"q"}},{"sessionId":"g","blank":true},{"sessionId":"h","parentSessionId":"g"},{"sessionId":"i"}]`), &items); err != nil {
		t.Fatal(err)
	}
	page, err := harnessCatalog(items, "", false)
	if err != nil || len(page.Sessions) != 8 || page.Sessions[0].ID != "b" || page.Sessions[0].Title != "New Chat" || len(page.Statuses) != 1 || items[0].session().ID != "a" {
		t.Fatal("blank filtering changed owner or content", err)
	}
	live, err := harnessCatalog([]harnessSession{{SessionID: "tui", Blank: true, AgentAvailable: true}}, "", true)
	if err != nil || len(live.Sessions) != 1 || live.Sessions[0].ID != "tui" {
		t.Fatal("live prompt was dropped", err)
	}
	items[0].Blank = false
	page, err = harnessCatalog(items, "", false)
	if err != nil || len(page.Sessions) != 9 || page.Sessions[0].ID != "a" {
		t.Fatal("first message did not restore row")
	}
}

func TestDeepSeekPluginReadsPassiveMeterForHeadOnly(t *testing.T) {
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("requires Node.js")
	}
	dir := t.TempDir()
	src, err := os.ReadFile("../nativeplugins/deepseek.mjs")
	if err != nil {
		t.Fatal(err)
	}
	for name, data := range map[string]string{
		"deepseek.mjs":     string(src),
		"session-pipe.mjs": `export function registerPipe(_,store,call){globalThis.rpc=call}`,
		"test.mjs": `
import {apply} from './deepseek.mjs'
import assert from 'node:assert/strict'
const values={title:'New Chat',tokenUsage:{uncachedInputTokens:999999}}
const api={events:async()=>({records:[]}),list:async()=>({items:[
 {sessionId:'x',blank:true,projections:{values}},
 {sessionId:'y',blank:true,projections:{values:{sessionListMetadata:{lastPromptAt:3}}}}
]})}
const choices=['read-only','workspace-write','danger-full-access','unrecognized']
let active='workspace-write'
const permissionPresets={
 catalog:()=>({options:choices.map(value=>({value})),defaultPreset:'workspace-write'}),
 current:()=>active,set:(_session,value)=>{active=value}
}
api.resolveAgent=async id=>({agent:{session:{id}}})
apply({sessionController:api,permissionPresets,profileContext:{name:'web',home:'.'},effect:f=>f()})
assert.deepEqual((await rpc({op:'info'})).permissionCatalog,{modes:choices.slice(0,3),default:'workspace-write'})
const choose=async preset=>(await rpc({op:'permission',request:{sessionId:'y',preset}})).accepted
assert.equal(await choose('auto'),false)
assert.equal(await choose('guardian'),false)
assert.equal(await choose('read-only'),true)
assert.equal(active,'read-only')
choices.push('auto')
assert.equal(await choose('auto'),true)
assert.equal(await choose('workspace-write'),true)
const rows=(await rpc({op:'session/list'})).items
assert.equal(rows[0].blank,true)
assert.equal(rows[1].blank,false)
const read=async beforeSeq=>rpc({op:'session/page',request:{address:{sessionId:'y'},beforeSeq}})
assert.equal((await read()).context,undefined)
let calls=0
const contextPressure={contextWindow:16000, pressureTokens:1000,projectedTokens:450}
api.projections=async ({sessionId})=>{
 calls++
 assert.equal(sessionId,'y')
 return {values:{contextPressure,secret:'omit'}}
}
assert.equal((await read(10)).context,undefined)
assert.equal(calls,0)
const page=await read()
assert.deepEqual(page.context,{tokens:450,window:16000})
assert.ok(!JSON.stringify(page).includes('omit'))
delete contextPressure.projectedTokens
assert.equal((await read()).context.tokens,1000)
contextPressure.projectedTokens=0
assert.equal((await read()).context.tokens,0)
delete contextPressure.contextWindow
assert.deepEqual((await read()).context,{tokens:0})
delete contextPressure.projectedTokens
delete contextPressure.pressureTokens
assert.equal((await read()).context,undefined)
contextPressure.contextWindow=1048576
assert.deepEqual((await read()).context,{window:1048576})
api.projections=async()=>{throw Error('unavailable')}
assert.deepEqual((await read()).records,[])
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(node, filepath.Join(dir, "test.mjs"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("plugin fixture: %v %s", err, out)
	}
}
