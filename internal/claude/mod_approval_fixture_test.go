package claude

const approvalModFixtureScript = `
{
  let hook, timeout, cancelled=0
  const binding={sessionId:sessionA}
  const state={binding,activeTurn:'turn-1'}
  registerApprovals((name,fn)=>{
    assert.equal(name,'classic.PermissionRequest')
    hook=fn
    return {catch(handler){assert.equal(typeof handler,'function')}}
  },state)
  const $={clock:{after(ms,fn){assert.ok(ms<40000);timeout=fn;return {cancel(){cancelled++}}}}}
  const e={session_id:sessionA,permission_mode:'default',tool_name:'Bash',tool_input:{command:'pwd'}}
  function request(event=e,downstream={}) {
    const ctl=new AbortController()
    const next=Object.assign(async()=>downstream,{signal:ctl.signal})
    return {ctl,result:hook($,event,next)}
  }
  function choice(decision='allow-once') {
    const {id,turnId}=state.currentApproval()
    return {requestId:id,turnId,decision}
  }
  for (const patch of [{agent_id:'child'},{permission_mode:'dontAsk'},{session_id:sessionB},{tool_name:'AskUserQuestion'},
        {tool_input:{command:'x'.repeat(24001)}}]) {
    assert.deepEqual(await request({...e,...patch}).result,{})
    assert.equal(state.currentApproval(),undefined)
  }
  const denied={decision:{behavior:'deny'}}
  assert.equal(await request(e,denied).result,denied)
  const first=request()
  const second=request({...e,tool_name:'Edit',tool_input:{file_path:'a',old_string:'b',new_string:'c'}})
  await settle()
  assert.equal(state.currentApproval().kind,'commandExecution')
  const old=choice()
  assert.equal(state.answerApproval({...old,turnId:'other'}),false)
  assert.equal(state.answerApproval(choice('always')),false)
  first.ctl.abort()
  assert.deepEqual(await first.result,{})
  assert.equal(state.answerApproval(old),false)
  assert.equal(state.currentApproval().kind,'fileChange')
  assert.equal(state.answerApproval(choice()),true)
  assert.deepEqual(await second.result,{decision:{behavior:'allow'}})
  assert.equal(state.currentApproval(),undefined)
  const third=request()
  await settle()
  assert.equal(state.answerApproval(choice('deny')),true)
  assert.deepEqual(await third.result,denied)
  for (const reason of ['timeout','revoke','turn']) {
    const pending=request();await settle()
    const current=choice()
    if (reason==='timeout') timeout()
    if (reason==='revoke') state.cancelApprovals()
    if (reason==='turn') state.activeTurn='turn-2'
    assert.equal(state.answerApproval(current),false)
    assert.deepEqual(await pending.result,{})
  }
  assert.equal(cancelled,6)
}
`
