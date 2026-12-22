import test from "node:test"
import assert from "node:assert/strict"
import { createServer } from "node:http"
import { once } from "node:events"
import { localDotClient } from "./client.mjs"
const input = {account_id:"1",dot_id:"synthetic-owner~synthetic-dot",room_id:"synthetic-room",request_id:"request1",text:"synthetic"}
test("bounded local HTTP request and no hidden retry",async()=>{
  let sends=0
  const server=createServer(async(req,res)=>{
    assert.equal(req.headers.authorization,"Bearer synthetic-test")
    const chunks=[]
    for await(const c of req)chunks.push(c)
    assert.equal(JSON.parse(Buffer.concat(chunks).toString()).request_id,input.request_id)
    if(req.url==="/dot/submit"){sends++;res.destroy();return}
    res.setHeader("content-type","application/json")
    res.end(JSON.stringify({request_id:input.request_id,state:"accepted",message_id:"synthetic-message",ignored:"never expose"}))
  })
  server.listen(0,"127.0.0.1");await once(server,"listening")
  try {
    const call=localDotClient({baseURL:"http://127.0.0.1:"+server.address().port+"/dot",gatewayToken:"synthetic-test"})
    assert.equal((await call("submit",input)).error,"delivery_uncertain_do_not_resend")
    assert.equal(sends,1)
    const{text,...status}=input
    assert.deepEqual(await call("status",status),{request_id:"request1",state:"accepted",message_id:"synthetic-message"})
  } finally {server.closeAllConnections();server.close()}
})
test("reject non-gateway host / bad request / forged receipt",async()=>{
  for(const baseURL of ["https://chatgpt.com","https://api.openai.com","http://example.com","https://user:pass@example.com","https://example.com?url=x"]){
    assert.throws(()=>localDotClient({baseURL,gatewayToken:"synthetic-test"}))
  }
  const call=localDotClient({baseURL:"https://gateway.example.test/dot",gatewayToken:"synthetic-test",fetchImpl:async()=>new Response(JSON.stringify({request_id:"other",state:"completed",message_id:"m",evidence_ref:"e"}))})
  await assert.rejects(call("submit",{...input,approved:"yes"}))
  assert.equal((await call("submit",input)).error,"invalid_response_do_not_resend")
})
