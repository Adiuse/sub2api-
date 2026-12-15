// Run only against an authorized staging connection. Never print keys or response bodies.
import assert from 'node:assert/strict'
const base = new URL(process.env.STAGING_BASE)
assert.equal(base.protocol, 'https:')
assert.ok(process.env.STAGING_KEY && !base.username && !base.password)
const headers = {Authorization: 'Bearer '+process.env.STAGING_KEY, 'Content-Type':'application/json'}
async function call(path, body, signal, auth=headers) {
  return fetch(base.href.replace(/\/$/,'')+path, {
    headers:{...auth, 'X-ChatGPT-Web-Models':'true', 'X-ChatGPT-Web-Transport':'true'}, redirect:'error', method:body?'POST':'GET',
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
if (process.env.STAGING_MEDIA_V2 === 'true') {
  const marker = crypto.randomUUID()
  const file = 'data:text/plain;base64,' + btoa(marker)
  const prompt = 'Return the UUID in the attachment exactly.'
  const chat = await call('/chat/completions', {model, messages:[{role:'user', content:[
    {type:'text', text:prompt}, {type:'file', file:{filename:'note.txt', file_data:file}}
  ]}]})
  assert.equal(chat.status,200)
  assert.ok((await chat.json()).choices[0].message.content.includes(marker))
  const second = crypto.randomUUID()
  const response = await call('/responses', {model, input:[{role:'user',content:[
    {type:'input_text',text:prompt}, {type:'input_file',filename:'note.txt',file_data:'data:text/plain;base64,'+btoa(second)}
  ]}]})
  assert.equal(response.status,200)
  assert.ok((await response.json()).output.some(item => item.content?.some(part => part.text?.includes(second))))
  const bad = await call('/chat/completions', {model, messages:[{role:'user',content:[
    {type:'text',text:prompt}, {type:'image_url',image_url:{url:'data:image/png;base64,QQ=='}}
  ]}]})
  assert.equal(bad.status,400)
}
const denied = await call('/models',undefined,undefined,{})
assert.ok([401,403].includes(denied.status))
for (const cancel of [false,true]) {
  const controller = new AbortController()
  const res = await call('/chat/completions',{...input,stream:true},AbortSignal.any([controller.signal,AbortSignal.timeout(60000)]))
  assert.equal(res.status,200)
  assert.match(res.headers.get('content-type'),/^text\/event-stream/)
  let pending = ''
  let textSeen = false
  let done = false
  for await (const chunk of res.body.pipeThrough(new TextDecoderStream())) {
    pending += chunk
    const frames = pending.split(/\r?\n\r?\n/)
    pending = frames.pop()
    for (const frame of frames) {
      const data = frame.split(/\r?\n/).filter(line => line.startsWith('data:')).map(line => line.slice(5).trimStart()).join('\n')
      if (!data) continue
      assert.ok(!done, 'Unexpected data after terminal marker')
      if (data === '[DONE]') {
        assert.ok(textSeen && !cancel, 'Premature stream termination')
        done = true
        continue
      }
      let event
      try { event = JSON.parse(data) } catch { throw new Error('Malformed streaming event') }
      assert.ok(event && !event.error, 'Gateway streaming error')
      const content = event.choices?.[0]?.delta?.content
      if (typeof content === 'string' && content.length) textSeen = true
    }
    if (cancel && textSeen) {
      controller.abort()
      break
    }
  }
  assert.ok(cancel ? controller.signal.aborted : done && !pending.trim())
}
console.log('Web headers, catalog, unary, denied request, SSE and client abort verified. Check upstream cancellation and account IDs separately.')
