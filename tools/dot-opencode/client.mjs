// Local gateway client. This never contacts ChatGPT or uses browser tokens.
// It deliberately does not retry POST, even on timeout or a lost response.
const operations = new Set(["submit", "status", "refresh"])
const states = new Set(["intent", "unknown", "rejected", "accepted", "completed", "failed"])
const dotPattern = /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}~[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/
const idPattern = /^[A-Za-z0-9_.:@-]{1,128}$/
const exactID = value => typeof value === "string" && idPattern.exec(value)?.[0] === value
const exactAccount = value => typeof value === "string" && /^[1-9][0-9]{0,18}$/.exec(value)?.[0] === value && BigInt(value) <= 9223372036854775807n
// JSON.parse normalizes duplicate object keys (including escaped aliases).
// Check exact tokens before trusting any receipt or read-only evidence. The
// caller already enforces a response byte limit, and this traversal is bounded.
function parseStrictResponse(raw) {
  const out=JSON.parse(raw)
  let i=0
  const space=()=>{ while(i<raw.length && /\s/.test(raw[i])) i++ }
  const readString=()=>{
    const start=i++
    while(i<raw.length) {
      if(raw[i]==="\\") {i+=2;continue}
      if(raw[i++]==='"') return JSON.parse(raw.slice(start,i))
    }
    throw new Error("Invalid JSON")
  }
  const item=depth=>{
    if(depth>32)throw new Error("Excessive JSON depth")
    space()
    if(raw[i]==="{"){
      i++;space();const keys=new Set()
      while(raw[i]!=="}"){
        if(raw[i]!=='"')throw new Error("Invalid key")
        const key=readString().toUpperCase()
        if(keys.has(key))throw new Error("Duplicate JSON key")
        keys.add(key);space();i++;item(depth+1);space()
        if(raw[i]===","){i++;space()}else break
      }
      i++
    }else if(raw[i]==="["){
      i++;space()
      while(raw[i]!=="]"){
        item(depth+1);space()
        if(raw[i]===","){i++;space()}else break
      }
      i++
    }else if(raw[i]==='"'){readString()}
    else {while(i<raw.length&&!/[\s,}\]]/.test(raw[i]))i++}
  }
  if(!out||typeof out!=="object"||Array.isArray(out))throw new Error("Expected object")
  item(0);space()
  if(i!==raw.length)throw new Error("Trailing JSON")
  return out
}
function validateBase(value) {
  const url = new URL(value)
  const hostname = url.hostname.replace(/\.+$/, "")
  if (url.username || url.password || url.search || url.hash ||
      !(url.protocol === "https:" || (url.protocol === "http:" && ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname))) ||
      hostname === "chatgpt.com" || hostname.endsWith(".chatgpt.com") ||
      hostname === "openai.com" || hostname.endsWith(".openai.com")) {
    throw new Error("Dot gateway requires its own HTTPS or loopback URL")
  }
  return url.href.replace(/\/$/, "")
}
export function localDotClient({ baseURL, gatewayToken, fetchImpl = globalThis.fetch }) {
  const base = validateBase(baseURL)
  if (typeof gatewayToken !== "string" || !gatewayToken || /[\s\x00-\x1f]/.test(gatewayToken)) throw new Error("Gateway authentication is not configured")
  return async (op, input, signal) => {
    if (!operations.has(op)) throw new Error("Unsupported Dot operation")
    if (!input || Object.keys(input).some(k => !["account_id","dot_id","room_id","request_id","text"].includes(k)) ||
        !exactAccount(input.account_id) ||
        typeof input.dot_id !== "string" || dotPattern.exec(input.dot_id)?.[0] !== input.dot_id ||
        !["room_id","request_id"].every(k => exactID(input[k])) ||
        (op === "submit" ? typeof input.text !== "string" || !input.text || new TextEncoder().encode(input.text).length > 65536 : input.text !== undefined)) {
      throw new Error("Invalid Dot request")
    }
    const boundedSignal = AbortSignal.timeout(45000)
    let response
    try {
      response = await fetchImpl(base + "/" + op, {
        method: "POST",
        headers: { "content-type": "application/json", authorization: "Bearer " + gatewayToken },
        body: JSON.stringify(input),
        signal: signal ? AbortSignal.any([signal, boundedSignal]) : boundedSignal,
        redirect: "error", cache: "no-store",
      })
    } catch {
      return { request_id: input.request_id, error: op === "submit" ? "delivery_uncertain_do_not_resend" : "unavailable" }
    }
    // Never pass a gateway error body, HTML, headers or secret through to a model.
    if (![200,202].includes(response.status)) { await response.body?.cancel().catch(()=>{}); return { request_id: input.request_id, error: response.status === 403 || response.status === 404 ? "not_authorized_or_not_found" : response.status === 409 ? "conflict" : op === "submit" ? "delivery_uncertain_do_not_resend" : response.status === 429 ? "rate_limited" : response.status === 504 ? "timeout" : "unavailable" } }
    const reader = response.body?.getReader()
    if (!reader) return { request_id: input.request_id, error: "invalid_response_do_not_resend" }
    let raw = "", size = 0
    const decoder = new TextDecoder("utf-8",{fatal:true})
    try {
      for (;;) {
        const {done,value} = await reader.read()
        if (done) break
        size += value.byteLength
        if (size > 16384) { await reader.cancel(); throw new Error("Oversized response") }
        raw += decoder.decode(value,{stream:true})
      }
      raw += decoder.decode()
      const out = parseStrictResponse(raw)
      if (!out || Object.keys(out).some(k=>!["request_id","state","message_id","task_id","evidence_ref","error"].includes(k)) || out.request_id !== input.request_id || !states.has(out.state) ||
          ["message_id","task_id","evidence_ref"].some(k => out[k] !== undefined && !exactID(out[k])) ||
          (["accepted","completed","failed"].includes(out.state) !== (out.message_id !== undefined)) ||
          (["completed","failed"].includes(out.state) !== (out.evidence_ref !== undefined)) ||
          (out.task_id !== undefined && out.message_id === undefined) ||
          (response.status === 202 && (op !== "submit" || !["intent","unknown"].includes(out.state) || out.error !== "delivery_uncertain_do_not_resend")) ||
          (response.status === 200 && (out.error !== undefined || (op === "submit" && ["intent","unknown"].includes(out.state))))) throw new Error("Invalid response")
      return {request_id:out.request_id,state:out.state,...(out.message_id ? {message_id:out.message_id}:{}),...(out.task_id ? {task_id:out.task_id}:{}),...(out.evidence_ref ? {evidence_ref:out.evidence_ref}:{}),...(response.status===202 ? {error:"delivery_uncertain_do_not_resend"}:{})}
    } catch {
      return { request_id: input.request_id, error: "invalid_response_do_not_resend" }
    } finally { reader.releaseLock() }
  }
}

// Concrete, mounted read-only API. Unlike the dormant job protocol above,
// this never claims room identity or message delivery from a visible page.
export function pinnedDotUIClient({baseURL,gatewayToken,fetchImpl=globalThis.fetch}) {
  const base=validateBase(baseURL)
  if (new URL(base).pathname !== "/v1/sub2api/dot") throw new Error("Expected the mounted /v1/sub2api/dot gateway URL")
  if (typeof gatewayToken !== "string" || !gatewayToken || /[\s\x00-\x1f]/.test(gatewayToken)) throw new Error("Gateway API key is not configured")
  return async (op,input,signal) => {
    if (!input || typeof input !== "object" || Array.isArray(input) ||
        (op === "targets" ? Object.keys(input).length !== 0 :
         op !== "probe" || (Object.keys(input).length !== 1 && (Object.keys(input).length !== 2 || input.include_ui_evidence !== true)) ||
         Object.keys(input).some(k=>k!=="dot_id"&&k!=="include_ui_evidence") ||
         (Object.hasOwn(input,"include_ui_evidence") && input.include_ui_evidence!==true) || typeof input.dot_id !== "string" || dotPattern.exec(input.dot_id)?.[0] !== input.dot_id)) {
      throw new Error("Invalid read-only Dot operation")
    }
    const bounded=AbortSignal.timeout(45000)
    let response
    try {
      response=await fetchImpl(base+"/"+op,{
        method:op==="targets"?"GET":"POST",
        headers:{authorization:"Bearer "+gatewayToken,...(op==="probe"?{"content-type":"application/json"}:{})},
        ...(op==="probe"?{body:JSON.stringify(input)}:{}),
        signal:signal?AbortSignal.any([signal,bounded]):bounded,
        redirect:"error",cache:"no-store"
      })
    } catch { return {error:"unavailable"} }
    if(response.status!==200) {
      // Only honor one of two exact, bounded gateway-generated 409 codes.
      // Never return arbitrary text, HTML, duplicate keys or upstream data.
      if(response.status===409 && response.body) {
        const reader=response.body.getReader()
        let raw="",bytes=0
        try {
          const decoder=new TextDecoder("utf-8",{fatal:true})
          for(;;){
            const {done,value}=await reader.read()
            if(done)break
            bytes+=value.byteLength
            if(bytes>256){await reader.cancel();throw new Error("Oversized error")}
            raw+=decoder.decode(value,{stream:true})
          }
          raw+=decoder.decode()
          for(const code of ["dot_ui_interaction_required","dot_binding_unavailable"]){
            if(raw.trim()===JSON.stringify({error:code}))return {error:code}
          }
        } catch {} finally {reader.releaseLock()}
      }else await response.body?.cancel().catch(()=>{})
      return {error:response.status===403||response.status===401?"not_authorized":response.status===429?"rate_limited":response.status===504?"timeout":"unavailable"}
    }
    const reader=response.body?.getReader()
    if(!reader) return {error:"invalid_response"}
    const decoder=new TextDecoder("utf-8",{fatal:true})
    let raw="", size=0
    try {
      for(;;){
        const {done,value}=await reader.read()
        if(done)break
        size+=value.byteLength
        if(size>4096){await reader.cancel();throw new Error("Oversized response")}
        raw+=decoder.decode(value,{stream:true})
      }
      raw+=decoder.decode()
      const out=parseStrictResponse(raw)
      if(!out||typeof out!=="object"||Array.isArray(out)||out.room_verified!==false)throw new Error("Invalid response")
      if(op==="targets"){
        if(Object.keys(out).length!==4||!exactAccount(out.account_id)||
          out.source!=="operator_configured"||!Array.isArray(out.dot_ids)||out.dot_ids.length<1||out.dot_ids.length>16||
          new Set(out.dot_ids).size!==out.dot_ids.length||
          out.dot_ids.some(id=>typeof id!=="string"||dotPattern.exec(id)?.[0]!==id))throw new Error("Invalid target list")
        return {account_id:out.account_id,dot_ids:out.dot_ids,source:"operator_configured",room_verified:false}
      }
      const wantEvidence=input.include_ui_evidence===true
      if(Object.keys(out).length!==(wantEvidence?7:6)||out.dot_id!==input.dot_id||out.page_ready!==true||out.composer_available!==true||
        typeof out.draft_present!=="boolean"||out.delivery_verified!==false)throw new Error("Invalid probe")
      let ui_evidence
      if(wantEvidence){
        const e=out.ui_evidence
        const keys=["version","composer_room_markers","composer_room_id_markers","composer_conversation_id_markers","composer_thread_id_markers","visible_room_markers","visible_message_markers","visible_message_role_markers","visible_log_regions","visible_message_link_candidates","visible_send_controls","enabled_send_controls","file_input_candidates"]
        if(!e||typeof e!=="object"||Array.isArray(e)||Object.keys(e).length!==keys.length||
          e.version!==1||keys.some(k=>!Number.isInteger(e[k])||e[k]<0||e[k]>2)||
          e.enabled_send_controls>e.visible_send_controls||e.composer_room_markers>e.visible_room_markers||
          [e.composer_room_id_markers,e.composer_conversation_id_markers,e.composer_thread_id_markers].some(n=>n>e.composer_room_markers)||
          (e.composer_room_id_markers+e.composer_conversation_id_markers+e.composer_thread_id_markers<e.composer_room_markers))throw new Error("Invalid redacted UI evidence")
        ui_evidence=Object.fromEntries(keys.map(k=>[k,e[k]]))
      }
      return {dot_id:out.dot_id,page_ready:true,composer_available:true,draft_present:out.draft_present,room_verified:false,delivery_verified:false,
        manual_handoff_url:"https://chatgpt.com/dots/"+out.dot_id,manual_action_required:true,...(wantEvidence?{ui_evidence}:{})}
    } catch { return {error:"invalid_response"} }
    finally { reader.releaseLock() }
  }
}

// A connection is chosen explicitly, never scheduled across credentials.
// Alias configuration contains environment variable NAMES, not tokens.
// Tokens stay in the local OpenCode process, never in model tool arguments.
export function pinnedDotUIConnections(env=process.env,fetchImpl=globalThis.fetch) {
  const baseURL=env.SUB2API_DOT_GATEWAY_URL
  if(!baseURL)return
  const config=env.SUB2API_DOT_CONNECTIONS
  const clients=new Map()
  if(config){
    if(config.length>4096||env.SUB2API_DOT_GATEWAY_TOKEN)throw new Error("Ambiguous Dot connection configuration")
    const entries=config.split(",")
    const seen=new Set(), credentials=new Set()
    if(entries.length>16)throw new Error("Too many explicit Dot connections")
    for(const entry of entries){
      const parts=entry.split(":")
      const [alias,tokenName]=parts
      if(parts.length!==2||/^[a-z][a-z0-9_-]{0,31}$/.exec(alias)?.[0]!==alias||
         /^SUB2API_DOT_KEY_[A-Z0-9_]{1,48}$/.exec(tokenName)?.[0]!==tokenName||
         clients.has(alias)||seen.has(tokenName)||!env[tokenName]||credentials.has(env[tokenName]))throw new Error("Invalid Dot connection configuration")
      seen.add(tokenName)
      credentials.add(env[tokenName])
      clients.set(alias,pinnedDotUIClient({baseURL,gatewayToken:env[tokenName],fetchImpl}))
    }
  }else if(env.SUB2API_DOT_GATEWAY_TOKEN){
    clients.set("default",pinnedDotUIClient({baseURL,gatewayToken:env.SUB2API_DOT_GATEWAY_TOKEN,fetchImpl}))
  }else return
  return {
    aliases:()=>[...clients.keys()],
    call:async(op,input,signal)=>{
      if(!input||typeof input!=="object"||Array.isArray(input)||typeof input.connection!=="string"||!clients.has(input.connection))throw new Error("Choose an explicitly configured Dot connection")
      const {connection,...payload}=input
      const result=await clients.get(connection)(op,payload,signal)
      return {...result,connection}
    }
  }
}
