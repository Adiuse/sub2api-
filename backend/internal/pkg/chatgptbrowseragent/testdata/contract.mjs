// Run with node --test contract.mjs. No network or browser session is used.
import test from 'node:test'
import assert from 'node:assert/strict'
import { readFileSync } from 'node:fs'
import { runInNewContext } from 'node:vm'

const source = readFileSync(new URL('../agent.go', import.meta.url), 'utf8')
const script = source.split('return `(async () => {')[1].split('})()`')[0]
const fixtures = {
  'identity.session.read': {user: {id: 'fixture'}, accessToken: 'private-value'},
  'identity.profile.read': {id: 'fixture', session: 'private-value'},
  'models.list': {models: [{slug: 'example'}]},
  'conversation.create_stream': 'data: {"message":{"author":{"role":"assistant"},"content":{"parts":["OK"]}}}\n\ndata: [DONE]\n\n'
}

async function execute(operation, body, status = 200) {
  const events = []
  const input = {operation_id: operation, request_id: 'test', method: 'GET', path: '/fixture'}
  const expression = '(async () => {' + script
    .replace('` + quotedInput + `', () => JSON.stringify(JSON.stringify(input)))
    .replace('` + bindingName + `', '__sub2apiAgentEmit') + '})()'
  const context = {
    Headers, AbortController, TextDecoder,
    __sub2apiAgentEmit: raw => events.push(JSON.parse(raw)),
    fetch: async (path, options) => {
      assert.equal(path, input.path)
      assert.equal(options.mode, 'same-origin')
      assert.equal(options.redirect, 'error')
      return new Response(body, {status, headers: {'set-cookie': 'private-value'}})
    }
  }
  await runInNewContext(expression, context)
  assert.equal(context.__sub2apiAgentRequests.size, 0)
  assert.ok(!JSON.stringify(events).includes('private-value'))
  return events
}

for (const [operation, fixture] of Object.entries(fixtures)) {
  test(operation, async () => {
    const body = typeof fixture === 'string' ? fixture : JSON.stringify(fixture)
    const events = await execute(operation, body)
    assert.equal(events.at(-1).type, 'done')
    const data = events.map(event => event.data || '').join('')
    if (operation.startsWith('identity.')) {
      assert.deepEqual(JSON.parse(data), {id: 'fixture', email: '', name: ''})
    } else {
      assert.equal(data, body)
    }
  })
}

test('reject changed session envelope and preserve 403 status', async () => {
  for (const status of [200, 403]) {
    const events = await execute('identity.session.read', '{"account":{"id":"other"}}', status)
    assert.equal(events[0].status, status)
    assert.equal(events.at(-1).error, 'unsupported_upstream_version')
  }
})

test('reject excess raw identity and model bytes before emission', async () => {
  for (const [id, limit] of [['identity.profile.read', 65536], ['models.list', 4194304]]) {
    const events = await execute(id, 'x'.repeat(limit + 1))
    assert.equal(events.at(-1).error, 'response_too_large')
    assert.ok(!events.some(event => event.type === 'chunk'))
  }
})

test('reject response crossing the stream limit across reads', async () => {
  const block = new Uint8Array(1024 * 1024).fill(97)
  let reads = 0
  const body = new ReadableStream({
    pull(controller) {
      if (++reads <= 32) controller.enqueue(block)
      else if (reads === 33) controller.enqueue(new Uint8Array([98]))
      else controller.close()
    }
  })
  const events = await execute('conversation.create_stream', body)
  assert.equal(events.at(-1).error, 'response_too_large')
  const count = events.reduce((n, event) => n + (event.data?.length ?? 0), 0)
  assert.equal(count, 32 * 1024 * 1024)
})

test('login and challenge responses preserve HTTP status without emitting private HTML', async () => {
  for (const status of [401, 403]) {
    const events = await execute('identity.profile.read', '<html>private-value</html>', status)
    assert.equal(events[0].status, status)
    assert.ok(!events.some(event => event.type === 'chunk'))
  }
})

async function mediaFixture(mode) {
  const events = [], calls = []
  const input = {
    operation_id: 'conversation.create_stream', request_id: 'm', method: 'POST', path: '/backend-api/f/conversation',
    body_base64: btoa(JSON.stringify({messages:[{metadata:{}, content:{parts:['hi']}}]})),
    media: {files:[{name:'a.png',width:2,height:2,manifest:{MIME:'image/png'},data:btoa('abc')}],
      parts:[{index:-1,text:'hi'},{index:0}]}
  }
  const expression = '(async () => {' + script
    .replace('` + quotedInput + `', () => JSON.stringify(JSON.stringify(input)))
    .replace('` + bindingName + `', '__sub2apiAgentEmit') + '})()'
  const context = {
    Headers, AbortController, TextDecoder, atob, URL, setTimeout, clearTimeout,
    __sub2apiAgentEmit: raw => events.push(JSON.parse(raw)),
    fetch: async (path, opts) => {
      calls.push({path, opts})
      if (calls.length === 1) {
        if (mode === 'challenge') return new Response('private-value', {status:403})
        const host = mode === 'wrong-host' ? 'wrong.invalid' : 'safe.blob.core.windows.net'
        return Response.json({file_id:'file-123',upload_url:'https://'+host+'/upload?'+(mode === 'unsigned' ? 'x=1' : 'sig=private-value')})
      }
      if (calls.length === 2) return new Response(null, {status:201})
      if (calls.length === 3) return Response.json({status:mode === 'pending' ? 'pending' : 'ready',file_id:mode === 'wrong-id' ? 'other' : 'file-123'})
      if (path === '/backend-api/files/file-123') return Response.json({status:'processed'})
      return new Response('data: [DONE]\n\n', {headers:{'content-type':'text/event-stream'}})
    }
  }
  await runInNewContext(expression, context)
  assert.equal(context.__sub2apiAgentRequests.size, 0)
  assert.ok(!JSON.stringify(events).includes('private-value'))
  return {events,calls}
}

for (const mode of ['ready','pending','unsigned','wrong-host','wrong-id','challenge']) {
  test('media v2 '+mode, async () => {
    const {events,calls} = await mediaFixture(mode)
    assert.equal(calls[0].path,'/backend-api/files')
    if (mode === 'challenge' || mode === 'unsigned' || mode === 'wrong-host') {
      assert.equal(calls.length,1)
      if (mode === 'challenge') assert.equal(events[0].status,403)
      assert.equal(events.at(-1).type,'error')
      return
    }
    const put = calls[1].opts
    assert.equal(put.credentials,'omit')
    assert.equal(put.referrerPolicy,'no-referrer')
    assert.equal(put.redirect,'error')
    assert.deepEqual(Object.keys(put.headers).sort(),['Content-Type','x-ms-blob-type'])
    assert.equal(calls[2].path,'/backend-api/files/file-123/uploaded')
    if (mode === 'wrong-id') {
      assert.equal(calls.length,3)
      assert.equal(events.at(-1).type,'error')
      return
    }
    if (mode === 'pending') assert.equal(calls[3].path,'/backend-api/files/file-123')
    assert.equal(calls.at(-1).path,'/backend-api/f/conversation')
    const last = JSON.parse(calls.at(-1).opts.body).messages[0]
    assert.equal(last.content.parts[0],'hi')
    assert.equal(last.content.parts[1].asset_pointer,'file-service://file-123')
    assert.equal(last.metadata.attachments[0].id,'file-123')
    assert.equal(events.at(-1).type,'done')
  })
}
