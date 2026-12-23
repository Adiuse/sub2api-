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
    res.end(JSON.stringify({request_id:input.request_id,state:"accepted",message_id:"synthetic-message"}))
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
  for(const baseURL of ["https://chatgpt.com","https://chatgpt.com.","https://api.openai.com","https://api.openai.com.","http://example.com","https://user:pass@example.com","https://example.com?url=x"]){
    assert.throws(()=>localDotClient({baseURL,gatewayToken:"synthetic-test"}))
  }
  const call=localDotClient({baseURL:"https://gateway.example.test/dot",gatewayToken:"synthetic-test",fetchImpl:async()=>new Response(JSON.stringify({request_id:"other",state:"completed",message_id:"m",evidence_ref:"e"}))})
  await assert.rejects(call("submit",{...input,approved:"yes"}))
  assert.equal((await call("submit",input)).error,"invalid_response_do_not_resend")
})

test("concrete UI client routes only pinned read operations and rejects fabricated evidence",async()=>{
  const {pinnedDotUIClient}=await import("./client.mjs")
  const requests=[]
  let fake=false
  const call=pinnedDotUIClient({baseURL:"http://127.0.0.1:34788/v1/sub2api/dot",gatewayToken:"fixture",
    fetchImpl:async(url,init)=>{
      requests.push({url,init})
      if(url.endsWith("/targets"))return Response.json({account_id:"42",dot_ids:["owner~dot"],source:"operator_configured",room_verified:false})
      return Response.json({dot_id:"owner~dot",page_ready:true,composer_available:true,draft_present:false,room_verified:false,delivery_verified:fake})
    }})
  assert.deepEqual(await call("targets",{}),{account_id:"42",dot_ids:["owner~dot"],source:"operator_configured",room_verified:false})
  const probe=await call("probe",{dot_id:"owner~dot"})
  assert.equal(probe.manual_handoff_url,"https://chatgpt.com/dots/owner~dot")
  assert.equal(probe.manual_action_required,true)
  assert.equal(probe.delivery_verified,false)
  assert.equal(requests[0].init.method,"GET")
  assert.equal(requests[1].init.method,"POST")
  assert.equal(requests[1].init.redirect,"error")
  assert.equal(requests[1].init.headers.authorization,"Bearer fixture")
  assert.equal(requests[1].init.body,'{"dot_id":"owner~dot"}')
  for(const [op,input] of [["submit",{dot_id:"owner~dot"}],["probe",{dot_id:"owner~dot",room_id:"fake"}],["probe",{dot_id:"owner~dot\n"}],["targets",{account_id:"42"}]]){
    await assert.rejects(call(op,input),/Invalid read-only/)
  }
  assert.equal(requests.length,2)
  fake=true
  assert.deepEqual(await call("probe",{dot_id:"owner~dot"}),{error:"invalid_response"})
  assert.throws(()=>pinnedDotUIClient({baseURL:"https://chatgpt.com/v1/sub2api/dot",gatewayToken:"fixture"}))
  assert.throws(()=>pinnedDotUIClient({baseURL:"https://gateway.invalid/dot",gatewayToken:"fixture"}))
})

test("multiple explicit connection aliases never fall back or expose credentials",async()=>{
  const {pinnedDotUIConnections}=await import("./client.mjs")
  const env={SUB2API_DOT_GATEWAY_URL:"http://127.0.0.1:34788/v1/sub2api/dot",SUB2API_DOT_CONNECTIONS:"first:SUB2API_DOT_KEY_FIRST,second:SUB2API_DOT_KEY_SECOND",SUB2API_DOT_KEY_FIRST:"fixture-one",SUB2API_DOT_KEY_SECOND:"fixture-two"}
  const observed=[]
  const con=pinnedDotUIConnections(env,async(url,init)=>{
    observed.push(init.headers.authorization)
    if(init.headers.authorization==="Bearer fixture-one") return Response.json({error:"offline"},{status:503})
    return Response.json({account_id:"42",dot_ids:["owner~dot"],source:"operator_configured",room_verified:false})
  })
  assert.deepEqual(con.aliases(),["first","second"])
  assert.deepEqual(await con.call("targets",{connection:"first"}),{connection:"first",error:"unavailable"})
  assert.deepEqual(observed,["Bearer fixture-one"])
  const out=await con.call("targets",{connection:"second"})
  assert.equal(out.connection,"second")
  assert.equal(out.account_id,"42")
  assert.deepEqual(observed,["Bearer fixture-one","Bearer fixture-two"])
  assert.ok(!JSON.stringify(out).includes("fixture-two"))
  await assert.rejects(con.call("targets",{connection:"unknown"}))
  await assert.rejects(con.call("targets",{}))
  assert.equal(observed.length,2)
  assert.throws(()=>pinnedDotUIConnections({...env,SUB2API_DOT_GATEWAY_TOKEN:"ambiguous"}))
  assert.throws(()=>pinnedDotUIConnections({...env,SUB2API_DOT_CONNECTIONS:"first:PATH"}))
  assert.throws(()=>pinnedDotUIConnections({...env,SUB2API_DOT_KEY_SECOND:env.SUB2API_DOT_KEY_FIRST}))
  assert.throws(()=>pinnedDotUIConnections({...env,SUB2API_DOT_CONNECTIONS:"first:SUB2API_DOT_KEY_FIRST,first:SUB2API_DOT_KEY_SECOND"}))
})

test("read-only mounted client uses real loopback HTTP and does not follow redirects",async()=>{
  const {pinnedDotUIClient}=await import("./client.mjs")
  let redirected=0,probes=0
  const server=createServer(async(req,res)=>{
    assert.equal(req.headers.authorization,"Bearer fixture-key")
    if(req.url==="/v1/sub2api/dot/targets"&&req.method==="GET"){
      res.setHeader("content-type","application/json")
      return res.end(JSON.stringify({account_id:"42",dot_ids:["owner~dot"],source:"operator_configured",room_verified:false}))
    }
    if(req.url==="/v1/sub2api/dot/probe"&&req.method==="POST"){
      probes++
      const chunks=[]
      for await(const c of req)chunks.push(c)
      assert.deepEqual(JSON.parse(Buffer.concat(chunks).toString()),{dot_id:"owner~dot"})
      res.writeHead(307,{location:"/unintended"});return res.end()
    }
    redirected++
    res.writeHead(500);res.end()
  })
  server.listen(0,"127.0.0.1");await once(server,"listening")
  try{
    const call=pinnedDotUIClient({baseURL:"http://127.0.0.1:"+server.address().port+"/v1/sub2api/dot",gatewayToken:"fixture-key"})
    assert.deepEqual((await call("targets",{})).dot_ids,["owner~dot"])
    assert.deepEqual(await call("probe",{dot_id:"owner~dot"}),{error:"unavailable"})
    assert.equal(probes,1)
    assert.equal(redirected,0)
  }finally{server.closeAllConnections();server.close()}
})

test("owner diagnostic returns only bucketed selector candidates; rejects forged or private payloads",async()=>{
  const {pinnedDotUIClient}=await import("./client.mjs")
  const evidence={version:1,composer_room_markers:1,composer_room_id_markers:1,composer_conversation_id_markers:0,composer_thread_id_markers:0,visible_room_markers:1,visible_message_markers:2,visible_message_role_markers:2,visible_log_regions:1,visible_message_link_candidates:0,visible_send_controls:1,enabled_send_controls:0,file_input_candidates:1}
  let mode="valid"
  const call=pinnedDotUIClient({baseURL:"http://127.0.0.1:34788/v1/sub2api/dot",gatewayToken:"fixture",fetchImpl:async(_url,init)=>{
    assert.deepEqual(JSON.parse(init.body),{dot_id:"owner~dot",include_ui_evidence:true})
    const base={dot_id:"owner~dot",page_ready:true,composer_available:true,draft_present:false,room_verified:false,delivery_verified:false}
    if(mode==="old")return Response.json(base)
    if(mode==="forged")return Response.json({...base,room_verified:true,ui_evidence:evidence})
    if(mode==="extra")return Response.json({...base,ui_evidence:{...evidence,room_id:"synthetic-private"}})
    if(mode==="invalid")return Response.json({...base,ui_evidence:{...evidence,visible_send_controls:0,enabled_send_controls:1}})
    return Response.json({...base,ui_evidence:evidence})
  }})
  const request={dot_id:"owner~dot",include_ui_evidence:true}
  assert.deepEqual((await call("probe",request)).ui_evidence,evidence)
  for(const candidate of ["old","forged","extra","invalid"]){
    mode=candidate;assert.deepEqual(await call("probe",request),{error:"invalid_response"})
  }
  await assert.rejects(call("probe",{dot_id:"owner~dot",include_ui_evidence:false}))
  await assert.rejects(call("probe",{dot_id:"owner~dot",include_ui_evidence:true,selector:"private"}))
})

test("owner smoke --diagnose prints only shareable candidate buckets",async()=>{
  const {spawn}=await import("node:child_process")
  const {fileURLToPath}=await import("node:url")
  const evidence={version:1,composer_room_markers:1,composer_room_id_markers:1,composer_conversation_id_markers:0,composer_thread_id_markers:0,visible_room_markers:1,visible_message_markers:2,visible_message_role_markers:2,visible_log_regions:1,visible_message_link_candidates:0,visible_send_controls:1,enabled_send_controls:0,file_input_candidates:1}
  const dot="synthetic-owner~synthetic-dot",key="SYNTHETIC_SECRET",account="314159"
  const server=createServer(async(req,res)=>{
    assert.equal(req.headers.authorization,"Bearer "+key)
    res.setHeader("content-type","application/json")
    if(req.url.endsWith("/targets"))return res.end(JSON.stringify({account_id:account,dot_ids:[dot],source:"operator_configured",room_verified:false}))
    const chunks=[]
    for await(const c of req)chunks.push(c)
    assert.deepEqual(JSON.parse(Buffer.concat(chunks).toString()),{dot_id:dot,include_ui_evidence:true})
    res.end(JSON.stringify({dot_id:dot,page_ready:true,composer_available:true,draft_present:true,room_verified:false,delivery_verified:false,ui_evidence:evidence}))
  })
  server.listen(0,"127.0.0.1");await once(server,"listening")
  try{
    const child=spawn(process.execPath,[fileURLToPath(new URL("./smoke.mjs",import.meta.url)),"default",dot,"--diagnose"],{env:{SUB2API_DOT_GATEWAY_URL:"http://127.0.0.1:"+server.address().port+"/v1/sub2api/dot",SUB2API_DOT_GATEWAY_TOKEN:key},stdio:["ignore","pipe","pipe"]})
    let stdout="",stderr=""
    child.stdout.on("data",c=>stdout+=c);child.stderr.on("data",c=>stderr+=c)
    const [exit]=await once(child,"close")
    assert.equal(exit,0,stderr)
    assert.deepEqual(JSON.parse(stdout),{schema:"dot-ui-candidate-buckets-v1",ui_evidence:evidence,room_verified:false,delivery_verified:false,acceptance:"candidate_diagnostic_only"})
    for(const sensitive of [dot,key,account,"draft_present","http://","https://"])assert.equal((stdout+stderr).includes(sensitive),false)
    const audit=spawn(process.execPath,[fileURLToPath(new URL("./smoke.mjs",import.meta.url)),"default",dot,"--audit"],{env:{SUB2API_DOT_GATEWAY_URL:"http://127.0.0.1:"+server.address().port+"/v1/sub2api/dot",SUB2API_DOT_GATEWAY_TOKEN:key},stdio:["ignore","pipe","pipe"]})
    let auditOutput=""
    audit.stdout.on("data",c=>auditOutput+=c)
    const [auditExit]=await once(audit,"close")
    const report=JSON.parse(auditOutput)
    assert.equal(auditExit,3)
    assert.equal(report.checks.length,16)
    assert.ok(report.checks.every(c=>c.status!=="PASS"))
    assert.equal(report.delivery_verified,false)
    for(const sensitive of [dot,key,account,"draft_present","http://","https://"])assert.equal(auditOutput.includes(sensitive),false)
  }finally{server.closeAllConnections();server.close()}
})

test("probe errors preserve cooldown and timeout without retry or raw body",async()=>{
 const {pinnedDotUIClient}=await import("./client.mjs")
 let calls=0,status=429,body="DO_NOT_RETURN_UPSTREAM_PRIVATE"
 const call=pinnedDotUIClient({baseURL:"http://127.0.0.1:34788/v1/sub2api/dot",gatewayToken:"fixture",fetchImpl:async()=>{
   calls++
   return Response.json({error:body},{status})
 }})
 assert.deepEqual(await call("probe",{dot_id:"owner~dot"}),{error:"rate_limited"})
 status=504
 assert.deepEqual(await call("probe",{dot_id:"owner~dot"}),{error:"timeout"})
 status=409;body="dot_ui_interaction_required"
 assert.deepEqual(await call("probe",{dot_id:"owner~dot"}),{error:"dot_ui_interaction_required"})
 body="DO_NOT_RETURN_UPSTREAM_PRIVATE"
 assert.deepEqual(await call("probe",{dot_id:"owner~dot"}),{error:"unavailable"})
 assert.equal(calls,4)
})

test("job response cannot turn uncertain or uncorrelated metadata into a receipt",async()=>{
  let body,status=200,calls=0
  const call=localDotClient({baseURL:"https://gateway.example.test/dot",gatewayToken:"fixture",fetchImpl:async()=>{calls++;return Response.json(body,{status})}})
  for(const bad of [{account_id:"9223372036854775808"},{request_id:"request1\n"},{room_id:"synthetic-room\n"}]){
    await assert.rejects(call("submit",{...input,...bad}),/Invalid Dot request/)
  }
  assert.equal(calls,0)
  for(const out of [
    {state:"accepted",message_id:"m\n"},
    {state:"accepted",message_id:"m",evidence_ref:"not-terminal"},
    {state:"rejected",message_id:"m"},
    {state:"unknown",task_id:"task"},
    {state:"intent"},
    {state:"unknown"},
  ]){
    body={request_id:input.request_id,...out}
    assert.equal((await call("submit",input)).error,"invalid_response_do_not_resend")
  }
  status=202
  body={request_id:input.request_id,state:"accepted",message_id:"m",error:"delivery_uncertain_do_not_resend"}
  assert.equal((await call("submit",input)).error,"invalid_response_do_not_resend")
  body={request_id:input.request_id,state:"unknown",error:"delivery_uncertain_do_not_resend"}
  assert.deepEqual(await call("submit",input),body)
  const {text,...read}=input
  assert.equal((await call("status",read)).error,"invalid_response_do_not_resend")
})


test("strict response JSON rejects duplicate or case-aliased evidence and extra job fields",async()=>{
  let raw
  const call=localDotClient({baseURL:"https://gateway.example.test/dot",gatewayToken:"fixture",fetchImpl:async()=>new Response(raw)})
  for(const payload of [
    '{"request_id":"request1","state":"rejected","state":"accepted","message_id":"m"}',
    '{"request_id":"request1","state":"accepted","message_id":"wrong","message_id":"m"}',
    '{"request_id":"request1","State":"rejected","state":"accepted","message_id":"m"}',
    '{"request_id":"request1","state":"accepted","message_id":"m","extra":"untrusted"}'
  ]){
    raw=payload
    assert.equal((await call("submit",input)).error,"invalid_response_do_not_resend")
  }
  const {pinnedDotUIClient}=await import("./client.mjs")
  const probe=pinnedDotUIClient({baseURL:"https://gateway.example.test/v1/sub2api/dot",gatewayToken:"fixture",fetchImpl:async()=>new Response(raw)})
  raw='{"dot_id":"owner~dot","page_ready":true,"composer_available":true,"draft_present":false,"room_verified":true,"room_verified":false,"delivery_verified":false}'
  assert.deepEqual(await probe("probe",{dot_id:"owner~dot"}),{error:"invalid_response"})
  raw='{"dot_id":"owner~dot","page_ready":true,"composer_available":true,"draft_present":false,"room_verified":false,"delivery_verified":false}'
  assert.equal((await probe("probe",{dot_id:"owner~dot"})).page_ready,true)
})

test("job read holds and timeouts are explicit without retrying a submission",async()=>{
  let status=429,calls=0
  const call=localDotClient({baseURL:"https://gateway.example.test/dot",gatewayToken:"fixture",fetchImpl:async()=>{calls++;return Response.json({error:"private raw body"},{status})}})
  const {text,...read}=input
  assert.equal((await call("refresh",read)).error,"rate_limited")
  assert.equal((await call("submit",input)).error,"delivery_uncertain_do_not_resend")
  status=504
  assert.equal((await call("status",read)).error,"timeout")
  assert.equal(calls,3)
})
