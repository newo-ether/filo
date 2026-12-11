package claude

const desktopToolsFixtureScript = `
const toolHost='local_50000000-0000-4000-8000-000000000005'
const toolPrefix='mcp__ccd_session_mgmt__'
function toolsFixture(options={}) {
  let command, serial=0
  const f=fixture({surfaces:options.surfaces??['desktop'],response:(action,body,response)=>
    action==='pull' && command ? {...response,commands:[command]} : response})
  const toolCalls=[]
  f.$.tool={list:async()=>[],call:async input=>{
    toolCalls.push(input)
    return options.call ? options.call(input,toolCalls.length) : {text:'{}'}
  }}
  return {...f,issue:value=>{
    command=value?{operation:'desktop-tool',...value}:value
    command.id=('t'+(++serial)).padEnd(43,'t')
    return command
  },calls:()=>toolCalls,results:()=>f.requests.filter(r=>r.action==='result').map(r=>r.body.result)}
}
async function toolRun(f,value){f.issue(value);await f.timers.at(-1).fn();await settle();return f.results().at(-1)}
// A plain cross-session send carries the exact whitelisted arguments.
{
  const f=toolsFixture({call:input=>({text:'Message delivered to session '+input.session_id})})
  await f.call('session.start');await settle()
  const result=await toolRun(f,{hostSessionId:toolHost,tool:toolPrefix+'send_message',message:'reply OK only'})
  assert.deepEqual(f.calls(),[{tool:toolPrefix+'send_message',session_id:toolHost,message:'reply OK only'}])
  assert.equal(result.ok,true)
  assert.deepEqual(result.tool,{status:'matched'})
}
// list_sessions and the other read tools pass their bounded text through.
{
  const f=toolsFixture({call:()=>({text:'[{"sessionId":"'+toolHost+'"}]'})})
  await f.call('session.start');await settle()
  const result=await toolRun(f,{tool:toolPrefix+'list_sessions'})
  assert.deepEqual(f.calls(),[{tool:toolPrefix+'list_sessions'}])
  assert.deepEqual(result.tool,{status:'matched',text:'[{"sessionId":"'+toolHost+'"}]'})
  const read=await toolRun(f,{hostSessionId:toolHost,tool:toolPrefix+'get_session'})
  assert.deepEqual(f.calls().at(-1),{tool:toolPrefix+'get_session',session_id:toolHost})
  assert.equal(read.tool.text,'[{"sessionId":"'+toolHost+'"}]')
}
// The execution whitelist is narrower than discovery: start, delete and model
// selection never reach the native tool surface.
{
  const f=toolsFixture()
  await f.call('session.start');await settle()
  for (const name of ['start_session','delete_session','set_session_model','set_session_effort','remove_session']) {
    const result=await toolRun(f,{hostSessionId:toolHost,tool:toolPrefix+name,...(name==='send_message'?{message:'x'}:{})})
    assert.deepEqual(result.tool,{status:'invalid',reason:'command-shape'},name)
    assert.equal(result.ok,false,name)
  }
  assert.equal(f.calls().length,0,'a non-whitelisted tool reached the native surface')
}
// Host identities and argument shapes are refused before any native call.
{
  const f=toolsFixture()
  await f.call('session.start');await settle()
  for (const [label,value] of [
    ['engine-domain',{hostSessionId:sessionA,tool:toolPrefix+'send_message',message:'x'}],
    ['missing-host',{tool:toolPrefix+'send_message',message:'x'}],
    ['listing-with-host',{hostSessionId:toolHost,tool:toolPrefix+'list_sessions'}],
    ['empty-message',{hostSessionId:toolHost,tool:toolPrefix+'send_message',message:''}],
    ['huge-message',{hostSessionId:toolHost,tool:toolPrefix+'send_message',message:'x'.repeat(24*1024+1)}],
    ['blank-title',{hostSessionId:toolHost,tool:toolPrefix+'set_session_title',title:'  '}],
    ['padded-title',{hostSessionId:toolHost,tool:toolPrefix+'set_session_title',title:' x '}],
    ['long-title',{hostSessionId:toolHost,tool:toolPrefix+'set_session_title',title:'x'.repeat(201)}],
    ['stop-with-message',{hostSessionId:toolHost,tool:toolPrefix+'stop_session',message:'x'}],
    ['extra-key',{hostSessionId:toolHost,tool:toolPrefix+'list_sessions',consent:true}],
  ]) {
    const result=await toolRun(f,value)
    assert.equal(result.ok,false,label)
    assert.equal(result.tool.status,'invalid',label)
    assert.notEqual(result.tool.reason,undefined,label)
  }
  assert.equal(f.calls().length,0,'an invalid tool command reached the native surface')
}
// A well-formed host identity passes the Mod's format fence; roster membership
// and the native tool own whether that session exists.
{
  const f=toolsFixture({call:()=>({text:'Message delivered'})})
  await f.call('session.start');await settle()
  const fabricated='local_'+sessionA
  const result=await toolRun(f,{hostSessionId:fabricated,tool:toolPrefix+'send_message',message:'x'})
  assert.equal(result.ok,true)
  assert.deepEqual(f.calls(),[{tool:toolPrefix+'send_message',session_id:fabricated,message:'x'}])
}
// Rename and archive apply only after one exact native readback.
for (const [name,title,patch,expect] of [
  ['title',{tool:toolPrefix+'set_session_title',title:'Renamed'},()=>({title:'Renamed'}),'applied'],
  ['stale-title',{tool:toolPrefix+'set_session_title',title:'Renamed'},()=>({title:'Old'}),'unknown'],
  ['archive',{tool:toolPrefix+'archive_session'},()=>({isArchived:true}),'applied'],
  ['stale-archive',{tool:toolPrefix+'archive_session'},()=>({isArchived:false}),'unknown'],
  ['unarchive',{tool:toolPrefix+'unarchive_session'},()=>({isArchived:false}),'applied'],
]) {
  const f=toolsFixture({call:input=>{
    if (input.tool===toolPrefix+'get_session') return {text:JSON.stringify({sessionId:toolHost,...patch()})}
    return {text:'acknowledged'}
  }})
  await f.call('session.start');await settle()
  const result=await toolRun(f,{hostSessionId:toolHost,...title})
  assert.equal(result.tool.status,expect,name)
  assert.equal(result.ok,expect==='applied',name)
  assert.deepEqual(f.calls().map(c=>c.tool),[title.tool,toolPrefix+'get_session'],name)
  if (expect==='applied' && title.tool===toolPrefix+'set_session_title') assert.equal(result.tool.title,'Renamed',name)
}
// A native refusal or a foreign readback identity never becomes an outcome.
{
  const f=toolsFixture({call:input=>input.tool===toolPrefix+'send_message'?{isError:true,text:'no'}:{text:'{}'}})
  await f.call('session.start');await settle()
  const refused=await toolRun(f,{hostSessionId:toolHost,tool:toolPrefix+'send_message',message:'x'})
  assert.equal(refused.ok,false)
  assert.deepEqual(refused.tool,{status:'refused'})
  const deny=toolsFixture({call:()=>({deny:'private refusal'})})
  await deny.call('session.start');await settle()
  assert.equal((await toolRun(deny,{hostSessionId:toolHost,tool:toolPrefix+'stop_session'})).tool.status,'refused')
  const foreign=toolsFixture({call:()=>({text:JSON.stringify({sessionId:sessionB})})})
  await foreign.call('session.start');await settle()
  const foreignResult=await toolRun(foreign,{hostSessionId:toolHost,tool:toolPrefix+'archive_session'})
  assert.equal(foreignResult.tool.status,'invalid')
}
// A hung physical call times out once, blocks a second command, and never
// replays or revives a late result.
{
  const slow=toolsFixture({call:()=>new Promise(()=>{})})
  const slowCalls=[]
  let expire,physical
  const after=slow.$.clock.after
  slow.$.clock.after=(ms,fn)=>{if(ms===15000)expire=fn;return after(ms,fn)}
  slow.$.tool.call=input=>{slowCalls.push(input);return new Promise(resolve=>{physical=resolve})}
  await slow.call('session.start');await settle()
  slow.issue({tool:toolPrefix+'list_sessions'})
  const running=slow.timers.at(-1).fn();await settle()
  assert.equal(slowCalls.length,1)
  expire();await running;await settle()
  assert.deepEqual(slow.results().at(-1).tool,{status:'timeout'})
  const second=await toolRun(slow,{tool:toolPrefix+'list_sessions'})
  assert.deepEqual(second.tool,{status:'busy'},'a hung physical call released its slot')
  assert.equal(slowCalls.length,1,'busy or timeout multiplied physical tool calls')
  physical({text:'late'})
  await settle()
  assert.equal(slow.results().length,2,'late physical result revived a timed-out command')
  const mutation=toolsFixture({call:()=>new Promise(()=>{})})
  let expireMutation,physicalMutation
  const afterMutation=mutation.$.clock.after
  mutation.$.clock.after=(ms,fn)=>{if(ms===15000)expireMutation=fn;return afterMutation(ms,fn)}
  mutation.$.tool.call=()=>new Promise(resolve=>{physicalMutation=resolve})
  await mutation.call('session.start');await settle()
  mutation.issue({hostSessionId:toolHost,tool:toolPrefix+'send_message',message:'x'})
  const mutationRunning=mutation.timers.at(-1).fn();await settle()
  expireMutation();await mutationRunning;await settle()
  assert.deepEqual(mutation.results().at(-1).tool,{status:'unknown'},'a mutation timeout must never claim refusal')
}
// Lifecycle changes across a physical call discard its result.
for (const change of ['session','surface','generation']) {
  const f=toolsFixture({call:()=>new Promise(()=>{})})
  let physical
  f.$.tool.call=()=>new Promise(resolve=>{physical=resolve})
  await f.call('session.start');await settle()
  f.issue({hostSessionId:toolHost,tool:toolPrefix+'send_message',message:'x'})
  const running=f.timers.at(-1).fn();await settle()
  if(change==='session')f.setID(sessionB)
  if(change==='surface')f.setSurfaces(['desktop','terminal'])
  if(change==='generation')await f.call('session.end',{sessionId:sessionA,reason:'resume'})
  physical({text:'Message delivered'});await running;await settle()
  assert.equal(f.results().length,0,'stale tool result crossed '+change)
}
// A terminal registration never executes a Desktop catalog command.
{
  const f=toolsFixture({surfaces:['terminal']})
  await f.call('session.start');await settle()
  f.issue({hostSessionId:toolHost,tool:toolPrefix+'list_sessions'})
  await f.timers.at(-1).fn();await settle()
  assert.equal(f.calls().length,0)
  assert.equal(f.results().length,0)
}
console.log('Desktop catalog tool fixtures passed')
`
