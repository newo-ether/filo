package claude

const mutationModFixtureScript = `
for (const surface of ['terminal','desktop']) {
  let command
  const sent=[]
  const mutation=fixture({surfaces:[surface],response:(action,body,response)=>
    action==='pull' && command ? {...response,commands:[command]} : response})
  mutation.$.prompt={submit:async value=>{sent.push(value);return {text:value.text,origin:{kind:'plugin'}}}}
  await mutation.call('session.start')
  await settle()
  await mutation.call('turn.start',{turnId:'initial-turn'})
  await mutation.call('turn.complete',{turnId:'initial-turn'})
  command={id:'s'.repeat(43),operation:'send',text:'unique input'}
  await mutation.timers.at(-1).fn()
  assert.deepEqual(sent,[{text:'unique input',asUser:true,wait:false}])
  assert.equal(mutation.requests.findLast(r=>r.action==='result').body.result.ok,true)
  await mutation.call('turn.start',{turnId:'sent-turn',text:'prefix unique input suffix'})
  await mutation.timers.at(-1).fn()
  assert(!mutation.requests.filter(r=>r.action==='push').flatMap(r=>r.body.events).some(e=>e.observedCommand===command.id),'substring observed an input')
  await mutation.call('session.append',{uuid:rowID,message:{type:'user',content:[{type:'text',text:'unique input'}]}})
  await mutation.timers.at(-1).fn()
  assert(mutation.requests.findLast(r=>r.action==='push').body.events.some(e=>e.uuid===rowID&&e.observedCommand===command.id))
  assert.equal(sent.length,1,'input replayed')
  // An input for the running turn travels through the native prompt queue,
  // exactly like typing into the terminal, and is absorbed into that turn.
  command={id:'i'.repeat(43),operation:'send',turnId:'sent-turn',text:'running input'}
  await mutation.timers.at(-1).fn()
  assert.equal(mutation.requests.findLast(r=>r.action==='result').body.result.ok,true)
  assert.deepEqual(sent.at(-1),{text:'running input',asUser:true,wait:false})
  const nativeResult={ref:42,text:'native output',isReadOnly:true}
  const callNext=async()=>nativeResult
  const toolResult=await mutation.hooks.get('tool.call')(mutation.$,{tool:'Read',tool_use_id:'parallel-a'},callNext)
  assert.equal(toolResult,nativeResult,'tool.call hook did not return the native result object unchanged')
  assert.equal(toolResult.context,undefined,'tool result context attachment survived')
  await settle()
  await mutation.timers.at(-1).fn()
  const events=mutation.requests.filter(r=>r.action==='push').flatMap(r=>r.body.events)
  assert(events.some(e=>e.kind==='input'&&e.inputState==='absorbed'&&e.observedCommand===command.id&&e.turnId==='sent-turn'&&e.text==='running input'),'mid-turn submission was not absorbed into the running turn')
  command={id:'m'.repeat(43),operation:'settings',settings:{model:'sonnet',effort:'low'}}
  await mutation.timers.at(-1).fn()
  async function selectedStep(event, expected, actual=expected, evidence=true) {
    let calls=0
    const next=async function* (input) {
      calls++
      assert.deepEqual(input,expected)
      const result={turnId:event.turnId,index:event.index,answer:'',toolUses:[],stopReason:'end_turn',usage:{model:actual.model}}
      if(evidence) next.trace=[{plugin:'engine',tier:'core',event:'turn.step',outcome:'returned',received:actual,returned:result}]
      return result
    }
    next.trace=[]
    const stream=mutation.hooks.get('turn.step')(mutation.$,event,next)
    await stream.next()
    assert.equal(calls,1)
  }
  const active={turnId:'sent-turn',index:0,model:'original',effort:'high'}
  await selectedStep(active,active)
  await mutation.call('turn.complete',{turnId:'sent-turn'})
  await mutation.call('turn.start',{turnId:'next-settings-turn'})
  const next={turnId:'next-settings-turn',index:0,model:'original',effort:'high'}
  await selectedStep(next,{...next,model:'sonnet',effort:'low'},next,false)
  await mutation.timers.at(-1).fn()
  assert(!mutation.requests.findLast(r=>r.action==='push').body.events.some(e=>e.kind==='request'&&e.observedCommand===command.id),'proposed override confirmed without engine evidence')
  await selectedStep(next,{...next,model:'sonnet',effort:'low'},{...next,model:'downstream-model',effort:'max'})
  await mutation.timers.at(-1).fn()
  assert(mutation.requests.findLast(r=>r.action==='push').body.events.some(e=>e.kind==='request'&&e.model==='downstream-model'&&e.effort==='max'),'downstream rewrite was hidden')
  await selectedStep(next,{...next,model:'sonnet',effort:'low'})
  const child={...next,turnId:'child-turn',agentId:'child'}
  await selectedStep(child,child)
  await mutation.timers.at(-1).fn()
  assert(mutation.requests.findLast(r=>r.action==='push').body.events.some(e=>e.kind==='request'&&e.observedCommand===command.id&&e.model==='sonnet'&&e.effort==='low'))
  command=undefined
  await mutation.call('session.end',{sessionId:sessionA,reason:'clear'})
  mutation.setID(sessionB)
  await mutation.timers.at(-1).fn()
  await mutation.call('turn.start',{turnId:'replacement'})
  const replacement={turnId:'replacement',index:0,model:'original',effort:'high'}
  await selectedStep(replacement,replacement)
}
// The engine may end the running turn and start the queued prompt as its own
// turn before prompt.submit resolves; the later outcome carries the new turn.
for (const surface of ['terminal','desktop']) {
  let command
  let release
  const sent=[]
  const deferred=fixture({surfaces:[surface],response:(action,body,response)=>
    action==='pull' && command ? {...response,commands:[command]} : response})
  deferred.$.prompt={submit:async value=>{sent.push(value);await new Promise(resolve=>{release=resolve});return {text:value.text,origin:{kind:'plugin'}}}}
  await deferred.call('session.start')
  await settle()
  await deferred.call('turn.start',{turnId:'running-turn'})
  command={id:'d'.repeat(43),operation:'send',turnId:'running-turn',text:'queued turn input'}
  const pump=deferred.timers.at(-1).fn()
  await new Promise(resolve=>setTimeout(resolve,320))
  await pump
  assert.equal(deferred.requests.findLast(r=>r.action==='result').body.result.ok,true,'a queued submission blocked the command result')
  assert.equal(sent.length,1)
  await deferred.call('turn.complete',{turnId:'running-turn'})
  await deferred.call('turn.start',{turnId:'queued-turn',text:'queued turn input'})
  await settle()
  release()
  await settle()
  await deferred.timers.at(-1).fn()
  const events=deferred.requests.filter(r=>r.action==='push').flatMap(r=>r.body.events)
  assert(events.some(e=>e.kind==='input'&&e.inputState==='observed'&&e.observedCommand===command.id&&e.turnId==='queued-turn'&&e.text==='queued turn input'),'new-turn submission was not observed with the new turn id')
}
// An engine drop is an immediate refusal: the command result carries it and
// no input event is invented.
for (const surface of ['terminal','desktop']) {
  let command
  const dropped=fixture({surfaces:[surface],response:(action,body,response)=>
    action==='pull' && command ? {...response,commands:[command]} : response})
  const sent=[]
  dropped.$.prompt={submit:async value=>{sent.push(value);return {drop:'engine-discarded'}}}
  await dropped.call('session.start')
  await settle()
  await dropped.call('turn.start',{turnId:'drop-turn'})
  command={id:'p'.repeat(43),operation:'send',turnId:'drop-turn',text:'dropped input'}
  await dropped.timers.at(-1).fn()
  assert.equal(dropped.requests.findLast(r=>r.action==='result').body.result.ok,false,'dropped submission reported success')
  await settle()
  await dropped.timers.at(-1).fn()
  assert(!dropped.requests.filter(r=>r.action==='push').flatMap(r=>r.body.events)
    .some(e=>e.kind==='input'&&e.observedCommand===command.id),'dropped submission fabricated an input event')
}
// A submission the engine never dequeues stays queued: the command result is
// still ok and the pump keeps moving.
for (const surface of ['terminal','desktop']) {
  let command
  const stuck=fixture({surfaces:[surface],response:(action,body,response)=>
    action==='pull' && command ? {...response,commands:[command]} : response})
  const sent=[]
  stuck.$.prompt={submit:async value=>{sent.push(value);return new Promise(()=>{})}}
  await stuck.call('session.start')
  await settle()
  await stuck.call('turn.start',{turnId:'stuck-turn'})
  command={id:'k'.repeat(43),operation:'send',turnId:'stuck-turn',text:'queued forever'}
  const pump=stuck.timers.at(-1).fn()
  await new Promise(resolve=>setTimeout(resolve,320))
  await pump
  assert.equal(stuck.requests.findLast(r=>r.action==='result').body.result.ok,true,'an unresolved submission held the command result')
  assert.equal(sent.length,1)
  command=undefined
  await stuck.call('turn.complete',{turnId:'stuck-turn'})
  await stuck.call('turn.start',{turnId:'after-stuck-turn'})
  await settle()
  await stuck.timers.at(-1).fn()
  const events=stuck.requests.filter(r=>r.action==='push').flatMap(r=>r.body.events)
  assert(events.some(e=>e.kind==='start'&&e.turnId==='after-stuck-turn'),'the pump stayed stuck behind an unresolved prompt.submit')
  assert(!events.some(e=>e.kind==='input'&&e.observedCommand==='k'.repeat(43)),'an unresolved submission fabricated an input event')
}
for (const surface of ['terminal', 'desktop']) {
  let command
  const immediate=fixture({surfaces:[surface],response:(action,body,response)=>
    action==='pull' && command ? {...response,commands:[command]} : response})
  await immediate.call('session.start')
  await settle()
  command={id:'q'.repeat(43),operation:'settings',settings:{effort:'low'}}
  await immediate.timers.at(-1).fn()
  command=undefined
  const nativeID=immediate.$.session.id
  let finishIdentity
  const pendingIdentity=new Promise(resolve=>{finishIdentity=resolve})
  immediate.$.session.id=async()=>{await pendingIdentity;return nativeID()}
  await immediate.call('turn.start',{turnId:'immediate-next-turn'})
  const event={turnId:'immediate-next-turn',index:0,model:'native-model',effort:'high'}
  const stream=immediate.hooks.get('turn.step')(immediate.$,event,async function* (request) {
    assert.equal(request.effort,'low','async start observation lost next-turn effort on '+surface)
    return {turnId:event.turnId,index:0,answer:'',toolUses:[],stopReason:'end_turn',usage:{}}
  })
  try {
    await stream.next()
    immediate.$.session.id=nativeID
    for (const foreign of [{...event,agentId:'child'}, {...event,turnId:'stale-turn'}]) {
      const unchanged=immediate.hooks.get('turn.step')(immediate.$,foreign,async function* (request) {
        assert.equal(request,foreign,'first-turn fix rewrote a child or stale request')
      })
      await unchanged.next()
    }
    command={id:'w'.repeat(43),operation:'settings',settings:{effort:'medium'}}
    await immediate.timers.at(-1).fn()
    command=undefined
    const current=immediate.hooks.get('turn.step')(immediate.$,event,async function* (request) {
      assert.equal(request,event,'settings received during async start changed the current turn')
    })
    await current.next()
  } finally {
    finishIdentity()
    immediate.$.session.id=nativeID
    await settle()
  }
  await immediate.call('turn.complete',{turnId:event.turnId})
  await immediate.call('turn.start',{turnId:'following-turn'})
  const following={...event,turnId:'following-turn'}
  const selected=immediate.hooks.get('turn.step')(immediate.$,following,async function* (request) {
    assert.equal(request.effort,'medium','settings during async start were lost on the following turn')
  })
  await selected.next()
}
for (const mode of ['normal', 'immediate', 'new-setting', 'identity-error', 'foreign-session', 'foreign-roster']) {
  let command
  const fast=fixture({response:(action,body,response)=>
    action==='pull' && command ? {...response,commands:[command]} : response})
  const requested={id:'f'.repeat(43),operation:'settings',settings:{effort:'low'}}
  await fast.call('session.start')
  await settle()
  command=requested
  await fast.timers.at(-1).fn()
  command=undefined
  const event={turnId:'fast-settings-turn',index:0,model:'native-model',effort:'high'}
  await fast.call('turn.start',{turnId:event.turnId})
  await settle()
  let releaseIdentity
  const identityGate=new Promise(resolve=>{releaseIdentity=resolve})
  const readSurfaces=fast.$.session.surfaces
  fast.$.session.surfaces=async()=>{await identityGate;return readSurfaces()}
  const result={turnId:event.turnId,index:0,answer:'',toolUses:[],stopReason:'end_turn',usage:{}}
  const step=async function* (request) {
    assert.equal(request.effort,'low')
    step.trace=[{plugin:'engine',tier:'core',event:'turn.step',outcome:'returned',received:request,returned:result}]
    return result
  }
  await fast.hooks.get('turn.step')(fast.$,event,step).next()
  if (mode==='normal') {releaseIdentity();await settle()}
  if (mode==='new-setting') {
    fast.$.session.surfaces=readSurfaces
    command={id:'g'.repeat(43),operation:'settings',settings:{effort:'max'}}
    await fast.timers.at(-1).fn()
    command=undefined
  }
  if (mode==='identity-error') fast.$.session.surfaces=async()=>{throw new Error('temporarily unavailable')}
  if (mode==='foreign-session') fast.setID(sessionB)
  if (mode==='foreign-roster') fast.setSurfaces(['terminal','desktop'])
  await fast.call('turn.complete',{turnId:event.turnId})
  releaseIdentity()
  await settle()
  fast.$.session.surfaces=readSurfaces
  await fast.timers.at(-1).fn()
  const events=fast.requests.filter(r=>r.action==='push').flatMap(r=>r.body.events)
    .filter(e=>e.turnId===event.turnId && (e.kind==='request'||e.kind==='complete'))
  if (mode.startsWith('foreign-')) assert(!events.some(e=>e.kind==='request'),mode)
  else if (mode==='identity-error') assert.deepEqual(events.map(e=>e.kind),['complete'],mode)
  else {
    assert.deepEqual(events.map(e=>e.kind),['request','complete'],mode)
    assert.equal(events[0].effort,'low',mode)
    assert.equal(events[0].observedCommand,mode==='new-setting' ? undefined : requested.id,mode)
  }
}
console.log('official Mod input and next-request settings fixtures passed')
`
