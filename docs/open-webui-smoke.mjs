// Run only against an authorized staging connection. Never print keys or response bodies.
import assert from 'node:assert/strict'
const base = new URL(process.env.STAGING_BASE)
assert.equal(base.protocol, 'https:')
assert.ok(process.env.STAGING_KEY && !base.username && !base.password)
const headers = {Authorization: 'Bearer '+process.env.STAGING_KEY, 'Content-Type':'application/json'}
async function call(path, body, signal, auth=headers) {
  return fetch(base.href.replace(/\/$/,'')+path, {
    headers:auth, redirect:'error', method:body?'POST':'GET',
    body:body && JSON.stringify(body), signal:signal || AbortSignal.timeout(60000)
  })
}
const catalog = await call('/models')
assert.equal(catalog.status,200)
const model = (await catalog.json()).data[0]?.id
assert.ok(model)
const input = {model, messages:[{role:'user',content:'Reply with OK'}]}
const unary = await call('/chat/completions',input)
assert.equal(unary.status,200)
assert.ok((await unary.json()).choices[0].message.content)
const denied = await call('/models',undefined,undefined,{})
assert.ok([401,403].includes(denied.status))
for (const cancel of [false,true]) {
  const controller = new AbortController()
  const res = await call('/chat/completions',{...input,stream:true},AbortSignal.any([controller.signal,AbortSignal.timeout(60000)]))
  assert.equal(res.status,200)
  assert.match(res.headers.get('content-type'),/^text\/event-stream/)
  let seen = ''
  for await (const chunk of res.body.pipeThrough(new TextDecoderStream())) {
    seen += chunk
    if (cancel && seen.includes('data:')) {
      controller.abort()
      break
    }
  }
  assert.ok(cancel ? controller.signal.aborted : seen.includes('data: [DONE]') && seen.includes('"delta"'))
}
console.log('Catalog, unary, denied request, SSE and client abort verified. Check upstream cancellation and account IDs separately.')
