import test from 'node:test'
import assert from 'node:assert/strict'

for (const mode of ['valid', 'role-only', 'late-error', 'truncated']) {
  test('Web smoke fixture ' + mode, async t => {
    const prior = {base: process.env.STAGING_BASE, key: process.env.STAGING_KEY}
    t.after(() => {
      for (const [name, value] of Object.entries({STAGING_BASE:prior.base, STAGING_KEY:prior.key})) {
        if (value === undefined) delete process.env[name]
        else process.env[name] = value
      }
    })
    process.env.STAGING_BASE = 'https://fixture.invalid/v1'
    process.env.STAGING_KEY = 'fixture'
    let streams = 0
    t.mock.method(globalThis, 'fetch', async (url, opts) => {
      assert.equal(opts.headers['X-ChatGPT-Web-Models'], 'true')
      assert.equal(opts.headers['X-ChatGPT-Web-Transport'], 'true')
      if (!opts.headers.Authorization) return new Response(null, {status:401})
      if (url.endsWith('/models')) return Response.json({data:[{id:'fixture'}]})
      if (!JSON.parse(opts.body).stream) return Response.json({choices:[{message:{content:'ok'}}]})
      streams++
      const role = 'data: {"choices":[{"delta":{"role":"assistant"}}]}\r\n\r\n'
      const text = 'data: {"choices":[{"delta":{"content":"OK"}}]}\n\n'
      const end = 'data: [DONE]\n\n'
      return new Response(new ReadableStream({
        start(c) {
          for (const part of [role, ...(mode === 'role-only' ? [] : [text.slice(0,8), text.slice(8)]), end, mode === 'late-error' ? 'data: {"error":{}}\n\n' : '']) {
            if (mode !== 'truncated' || part !== end) c.enqueue(new TextEncoder().encode(part))
          }
          c.close()
        }
      }), {headers:{'Content-Type':'text/event-stream'}})
    })
    const run = import('./open-webui-smoke.mjs?' + mode)
    if (mode === 'valid') {
      await run
      assert.equal(streams, 2)
    } else {
      await assert.rejects(run, {name:'AssertionError'})
      assert.equal(streams, 1)
    }
  })
}
