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
  assert.deepEqual(sent,[{text:'unique input',asUser:true}])
  assert.equal(mutation.requests.findLast(r=>r.action==='result').body.result.ok,true)
  await mutation.call('turn.start',{turnId:'sent-turn',text:'prefix unique input suffix'})
  await mutation.timers.at(-1).fn()
  assert(!mutation.requests.filter(r=>r.action==='push').flatMap(r=>r.body.events).some(e=>e.observedCommand===command.id),'substring observed an input')
  await mutation.call('session.append',{uuid:rowID,message:{type:'user',content:[{type:'text',text:'unique input'}]}})
  await mutation.timers.at(-1).fn()
  assert(mutation.requests.findLast(r=>r.action==='push').body.events.some(e=>e.uuid===rowID&&e.observedCommand===command.id))
  assert.equal(sent.length,1,'input replayed')
  command={id:'i'.repeat(43),operation:'send',turnId:'sent-turn',text:'running input'}
  await mutation.timers.at(-1).fn()
  assert.equal(mutation.requests.findLast(r=>r.action==='result').body.result.ok,true)
  assert.equal(sent.length,1,'active input used a prompt or append fallback')
  const toolStep=async function* () {
    yield {kind:'tool',index:0,id:'parallel-a',name:'Read'}
    yield {kind:'tool',index:1,id:'parallel-b',name:'Read'}
    return {usage:{}}
  }
  toolStep.trace=[]
  const toolStream=mutation.hooks.get('turn.step')(mutation.$,{turnId:'sent-turn',index:0,model:'native'},toolStep)
  await toolStream.next();await toolStream.next();await toolStream.next()
  const nativeResult={ref:42,text:'native output',isReadOnly:true}
  const callNext=async()=>nativeResult
  callNext.origin={plugin:'engine'};callNext.signal={aborted:false}
  const first=await mutation.hooks.get('tool.call')(mutation.$,{tool:'Read',tool_use_id:'parallel-a'},callNext)
  const second=await mutation.hooks.get('tool.call')(mutation.$,{tool:'Read',tool_use_id:'parallel-b'},callNext)
  assert.equal(first.ref,42);assert.equal(first.text,'native output');assert.equal(first.isReadOnly,true)
  assert.equal(first.context.length,1);assert(first.context[0].includes(command.id));assert(first.context[0].endsWith('running input'))
  assert.equal(second, nativeResult,'parallel tool result duplicated or mutated the input')
  mutation.$.session.messages=async()=>[{role:'user',content:[{type:'tool_result',tool_use_id:'parallel-a',content:'1\tnative output\n\n<system-reminder>\ntool.call hook additional context: '+first.context[0]+'\n</system-reminder>'}]}]
  const requestEvent={turnId:'sent-turn',index:1,model:'native',effort:'high'}
  const requestResult={turnId:'sent-turn',index:1,answer:'',toolUses:[],stopReason:'end_turn',usage:{}}
  const requestNext=async function* () { return requestResult }
  requestNext.trace=[{plugin:'engine',tier:'core',event:'turn.step',outcome:'returned',received:requestEvent,returned:requestResult}]
  await mutation.hooks.get('turn.step')(mutation.$,requestEvent,requestNext).next()
  await settle();await mutation.timers.at(-1).fn()
  let events=mutation.requests.filter(r=>r.action==='push').flatMap(r=>r.body.events)
  assert(events.some(e=>e.kind==='input'&&e.inputState==='observed'&&e.observedCommand===command.id&&e.turnId==='sent-turn'&&e.toolUseId==='parallel-a'&&e.text==='running input'),'exact request readback was not observed')
  command={id:'x'.repeat(43),operation:'send',turnId:'sent-turn',text:'expired input'}
  await mutation.timers.at(-1).fn()
  await mutation.call('turn.complete',{turnId:'sent-turn'})
  await mutation.timers.at(-1).fn()
  events=mutation.requests.filter(r=>r.action==='push').flatMap(r=>r.body.events)
  assert(events.some(e=>e.kind==='input'&&e.inputState==='rejected'&&e.observedCommand===command.id&&e.turnId==='sent-turn'),'target completion did not reject undelivered context')
  assert.equal(sent.length,1,'expired input replayed as a new prompt')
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
for (const surface of ['terminal','desktop']) {
  let command
  const late=fixture({surfaces:[surface],response:(action,body,response)=>
    action==='pull' && command ? {...response,commands:[command]} : response})
  await late.call('session.start')
  await late.call('turn.start',{turnId:'late-registration-turn'})
  const firstStep=async function* () {
    // Registration finishes only after turn.step captured its original binding.
    await settle()
    yield {kind:'tool',index:0,id:'late-tool',name:'Read'}
    return {usage:{}}
  }
  firstStep.trace=[]
  const stream=late.hooks.get('turn.step')(late.$,{turnId:'late-registration-turn',index:0,model:'native'},firstStep)
  await stream.next();await stream.next()
  command={id:'l'.repeat(43),operation:'send',turnId:'late-registration-turn',text:'late registration input'}
  await late.timers.at(-1).fn()
  assert.equal(late.requests.findLast(r=>r.action==='result').body.result.ok,true)
  const next=async()=>({ref:17,text:'native'})
  next.origin={plugin:'engine'};next.signal={aborted:false}
  const result=await late.hooks.get('tool.call')(late.$,{tool:'Read',tool_use_id:'late-tool'},next)
  assert.equal(result.context?.length,1,'late registration lost the native tool-to-turn association on '+surface)
  assert(result.context[0].endsWith('late registration input'))
  command=undefined
}
for (const [surface,mode] of ['terminal','desktop'].flatMap(surface=>['child','abort','origin','deny','missing-ref','wrong-turn'].map(mode=>[surface,mode]))) {
  let command
  const refused=fixture({surfaces:[surface],response:(action,body,response)=>
    action==='pull' && command ? {...response,commands:[command]} : response})
  await refused.call('session.start');await settle()
  await refused.call('turn.start',{turnId:'guard-turn'})
  command={id:'v'.repeat(43),operation:'send',turnId:'guard-turn',text:'guarded input'}
  await refused.timers.at(-1).fn()
  const step=async function* () { yield {kind:'tool',index:0,id:'guarded-tool',name:'Read'};return {usage:{}} }
  step.trace=[]
  const stream=refused.hooks.get('turn.step')(refused.$,{turnId:mode==='wrong-turn'?'other-turn':'guard-turn',index:0,model:'native'},step)
  await stream.next();await stream.next()
  const next=async()=>({ref:mode==='missing-ref'?null:7,text:'native',deny:mode==='deny'?'refused':undefined})
  next.origin={plugin:mode==='origin'?'other':'engine'};next.signal={aborted:mode==='abort'}
  const result=await refused.hooks.get('tool.call')(refused.$,{tool:'Read',tool_use_id:'guarded-tool',agentId:mode==='child'?'child':undefined},next)
  assert.equal(result.context,undefined,mode+' bypassed exact-turn attachment guards')
  await refused.call('turn.complete',{turnId:'guard-turn'});await refused.timers.at(-1).fn()
  assert(refused.requests.filter(r=>r.action==='push').flatMap(r=>r.body.events).some(e=>e.kind==='input'&&e.inputState==='rejected'&&e.observedCommand===command.id),mode+' did not settle expiry')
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
for (const [surface,mode] of ['terminal','desktop'].flatMap(surface=>
  ['missing-engine-evidence','read-start-failure','missing-readback','stripped-context','legacy-readback','completion-during-readback'].map(mode=>[surface,mode]))) {
  let command
  const unknown=fixture({surfaces:[surface],response:(action,body,response)=>
    action==='pull' && command ? {...response,commands:[command]} : response})
  await unknown.call('session.start');await settle()
  await unknown.call('turn.start',{turnId:'uncertain-turn'})
  command={id:'u'.repeat(43),operation:'send',turnId:'uncertain-turn',text:'uncertain delivery'}
  await unknown.timers.at(-1).fn()
  const toolStep=async function* () { yield {kind:'tool',index:0,id:'uncertain-tool',name:'Read'};return {usage:{}} }
  toolStep.trace=[]
  await unknown.hooks.get('turn.step')(unknown.$,{turnId:'uncertain-turn',index:0,model:'native'},toolStep).next()
  const callNext=async()=>({ref:9,text:'native'})
  callNext.origin={plugin:'engine'};callNext.signal={aborted:false}
  const attached=await unknown.hooks.get('tool.call')(unknown.$,{tool:'Read',tool_use_id:'uncertain-tool'},callNext)
  assert.equal(attached.context.length,1)
  let releaseRead
  if(mode==='read-start-failure') unknown.$.session.messages=()=>{throw new Error('native read unavailable')}
  else if(mode==='missing-engine-evidence'||mode==='missing-readback') unknown.$.session.messages=async()=>[]
  else if(mode==='stripped-context') unknown.$.session.messages=async()=>[
    {role:'user',content:[{type:'tool_result',tool_use_id:'uncertain-tool',content:'native output without context'}]}]
  else if(mode==='legacy-readback') unknown.$.session.messages=async options=>{
    if(options.last) throw new Error('$.session.messages takes { agentId, as } or nothing (not last)')
    return [{role:'user',content:[{type:'tool_result',tool_use_id:'uncertain-tool',content:'<system-reminder>\ntool.call hook additional context: '+attached.context[0]+'\n</system-reminder>'}]}]
  }
  else if(mode==='completion-during-readback') {
    const gate=new Promise(resolve=>{releaseRead=resolve})
    unknown.$.session.messages=async()=>{await gate;return [
      {role:'user',content:[{type:'tool_result',tool_use_id:'uncertain-tool',content:'<system-reminder>\ntool.call hook additional context: '+attached.context[0]+'\n</system-reminder>'}]}]}
  }
  const event={turnId:'uncertain-turn',index:1,model:'native'}
  const result={turnId:event.turnId,index:1,answer:'',toolUses:[],stopReason:'end_turn',usage:{}}
  const next=async function* () { return result }
  next.trace=mode==='missing-engine-evidence' ? [] :
    [{plugin:'engine',tier:'core',event:'turn.step',outcome:'returned',received:event,returned:result}]
  await unknown.hooks.get('turn.step')(unknown.$,event,next).next()
  if(mode==='completion-during-readback') {
    await unknown.call('turn.complete',{turnId:event.turnId});await settle()
    releaseRead();await settle()
  } else {
    await settle();await unknown.call('turn.complete',{turnId:event.turnId});await settle()
  }
  await unknown.timers.at(-1).fn()
  const deliveries=unknown.requests.filter(r=>r.action==='push').flatMap(r=>r.body.events)
    .filter(e=>e.kind==='input'&&e.observedCommand===command.id)
  if(mode==='completion-during-readback'||mode==='legacy-readback')
    assert(deliveries.some(e=>e.inputState==='observed'&&e.turnId===event.turnId&&e.toolUseId==='uncertain-tool'),mode+' lost settled delivery evidence')
  else assert.deepEqual(deliveries,[],mode+' fabricated a terminal delivery outcome')
}
console.log('official Mod input and next-request settings fixtures passed')
`
