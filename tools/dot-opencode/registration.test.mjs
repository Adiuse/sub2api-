// SDK package is real; registration context and upstream are synthetic.
import test from "node:test"
import assert from "node:assert/strict"
import plugin from "./index.ts"
test("unconfigured registration is disabled; configured tool names use pinned gateway",async()=>{
  delete process.env.SUB2API_DOT_GATEWAY_URL
  delete process.env.SUB2API_DOT_GATEWAY_TOKEN
  delete process.env.SUB2API_DOT_CONNECTIONS
  let added=[],disposed=false
  const ctx={tool:{transform:async f=>{
    f({namespace:n=>assert.equal(n.name,"sub2api_dot"),add:t=>added.push(t)})
    return {dispose:async()=>{disposed=true}}
  }}}
  await plugin.setup(ctx)
  assert.deepEqual(added,[])
  process.env.SUB2API_DOT_GATEWAY_URL="http://127.0.0.1:35438/v1/sub2api/dot"
  process.env.SUB2API_DOT_GATEWAY_TOKEN="synthetic-test"
  const cleanup=await plugin.setup(ctx)
  assert.deepEqual(added.map(t=>t.name),["connections","targets","probe"])
  assert.ok(added.every(t=>t.input.additionalProperties===false))
  cleanup()
  assert.equal(disposed,true)
})
