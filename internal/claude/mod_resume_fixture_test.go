package claude

const resumeModFixtureScript = `
for (const surface of ['terminal','desktop']) {
  for (const [reason,source] of [['clear','clear'],['resume','resume'],['resume','fork']]) {
    const resumed=fixture({surfaces:[surface]})
    await resumed.call('session.start');await settle()
    const oldNonce=resumed.requests.find(r=>r.action==='register') && resumed.requests.find(r=>r.action==='push').body.nonce
    await resumed.call('turn.start',{turnId:'old-native-turn'});await settle()
    await resumed.call('session.append',{uuid:rowID,message:{type:'user',content:[{type:'text',text:'old queued row'}]}})
    await resumed.call('session.end',{sessionId:sessionA,reason})
    assert.equal(resumed.requests.at(-1).action,'revoke')
    assert.equal(resumed.timers.at(-1).cancelled,false,'continuing process lost its observer timer')
    let boundary=resumed.requests.length
    await resumed.timers.at(-1).fn()
    assert.equal(resumed.requests.length,boundary,'ending ID re-registered before native transition')
    resumed.setID(sessionB)
    await resumed.call('classic.SessionStart',{session_id:sessionB,source,
      session_title:'Resumed native title',transcript_path:'/fixture/'+sessionB+'.jsonl'})
    await settle();await resumed.timers.at(-1).fn();await settle();await resumed.timers.at(-1).fn()
    let changed=resumed.requests.slice(boundary)
    assert.equal(changed.find(r=>r.action==='register').body.sessionId,sessionB)
    assert.notEqual(changed.find(r=>r.action==='push').body.nonce,oldNonce)
    const events=changed.filter(r=>r.action==='push').flatMap(r=>r.body.events)
    assert(events.some(e=>e.kind==='busy'),'resume invented an idle native state')
    assert(events.some(e=>e.kind==='title'&&e.title==='Resumed native title'))
    assert(events.some(e=>e.kind==='metadata'&&e.transcriptPath==='/fixture/'+sessionB+'.jsonl'))
    assert.equal(events.some(e=>e.kind==='row'||e.turnId==='old-native-turn'),false,'revoked conversation leaked across resume')
    // Return to the original ID without another per-process session.start hook.
    await resumed.call('session.end',{sessionId:sessionB,reason:'resume'})
    resumed.setID(sessionA)
    boundary=resumed.requests.length
    await resumed.call('classic.SessionStart',{session_id:sessionA,source:'resume',session_title:'Returned title'})
    await settle();await resumed.timers.at(-1).fn();await settle();await resumed.timers.at(-1).fn()
    changed=resumed.requests.slice(boundary)
    assert.equal(changed.find(r=>r.action==='register').body.sessionId,sessionA)
    assert.notEqual(changed.find(r=>r.action==='push').body.nonce,oldNonce,'resumed ID reused revoked authority')
    assert(changed.filter(r=>r.action==='push').flatMap(r=>r.body.events).some(e=>e.kind==='title'&&e.title==='Returned title'))
    const registrations=resumed.requests.filter(r=>r.action==='register')
    assert.equal(new Set(registrations.map(r=>r.body.instance)).size,1,'resume changed native observer')
    for(const r of registrations)
      assert.deepEqual(Object.keys(r.body).sort(),['cwd','headless','instance','origin','sessionId','version'],'old worker rejects unknown JSON fields')
    assert(resumed.requests.every(r=>r.action==='register' || r.generation===undefined))
    if(surface==='terminal'){
      assert.equal(registrations.length,3)
      const generations=registrations.map(r=>Number(r.generation))
      assert(generations.every((n,i)=>Number.isSafeInteger(n)&&n>(generations[i-1]??0)))
    }else assert(registrations.every(r=>r.generation===undefined))
    assertEnvelopes(resumed)
  }
}
for(const status of [400,409]){
  const rejected=fixture()
  const stamps=[]
  rejected.$.http.fetch=async (url,req)=>{
    stamps.push(req.headers['X-Filo-Terminal-Generation'])
    return {ok:false,status,text:'{}'}
  }
  await rejected.call('session.start');await settle()
  assert.equal(stamps.length,1,'registration rejection retried without waiting')
  await rejected.timers.at(-1).fn();await settle()
  assert.equal(stamps.length,2)
  assert(Number(stamps[0])>0 && Number(stamps[1])>Number(stamps[0]),'registration rejection downgraded to legacy')
}
console.log('native clear/resume/branch observer bindings passed')
`
