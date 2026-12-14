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
