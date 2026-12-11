package claude

const headlessModFixtureScript = `
// A background Desktop engine draws on no surface. It still registers headless
// so a phone prompt arrives as the user's own turn; the bridge verifies the
// engine against Desktop session records. Sources without claude-desktop
// never register an empty roster.
{
  const cliOnly=fixture({sources:['claude-code'],surfaces:[]})
  await cliOnly.call('session.start')
  await settle()
  assert.equal(cliOnly.requests.length,0,'empty roster without claude-desktop source must not register')
}
{
  let command
  const sent=[]
  const headless=fixture({sources:['claude-desktop','claude-code'],surfaces:[],response:(action,body,response)=>
    action==='pull' && command ? {...response,commands:[command]} : response})
  headless.$.prompt={submit:async value=>{sent.push(value);return {text:value.text,origin:{kind:'plugin'}}}}
  await headless.call('session.start')
  await settle()
  const registration=headless.requests.find(r=>r.action==='register')
  assert.equal(registration?.body.origin,'desktop')
  assert.equal(registration?.body.headless,true)
  command={id:'h'.repeat(43),operation:'send',text:'phone prompt'}
  await headless.timers.at(-1).fn()
  await settle()
  assert.deepEqual(sent,[{text:'phone prompt',asUser:true,wait:false}],'headless binding must deliver the prompt as native user input')
  assert.equal(headless.requests.findLast(r=>r.action==='result').body.result.ok,true)
  // Focus restores the tab: the mounted roster drops the stale headless flag
  // through a revoke, then re-registers so the engine may carry the anchor.
  headless.setSurfaces(['desktop'])
  await headless.timers.at(-1).fn()
  await settle()
  assert.equal(headless.requests.at(-1).action,'revoke','mounted roster must drop the stale headless flag')
  await headless.timers.at(-1).fn()
  await settle()
  const upgraded=headless.requests.findLast(r=>r.action==='register')
  assert.equal(upgraded?.body.origin,'desktop')
  assert.equal(upgraded?.body.headless,false,'focused re-registration must clear the headless flag')
  // Losing focus again flips back to a headless registration.
  headless.setSurfaces([])
  await headless.timers.at(-1).fn()
  await settle()
  assert.equal(headless.requests.at(-1).action,'revoke')
  await headless.timers.at(-1).fn()
  await settle()
  const downgraded=headless.requests.findLast(r=>r.action==='register')
  assert.equal(downgraded?.body.headless,true,'background re-registration must carry the headless flag')
}
`
