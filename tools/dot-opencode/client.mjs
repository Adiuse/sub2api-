// Local gateway client. This never contacts ChatGPT or uses browser tokens.
// It deliberately does not retry POST, even on timeout or a lost response.
const operations = new Set(["submit", "status", "refresh"])
const states = new Set(["intent", "unknown", "rejected", "accepted", "completed", "failed"])
const dotPattern = /^[A-Za-z0-9][A-Za-z0-9_-]{0,63}~[A-Za-z0-9][A-Za-z0-9_-]{0,63}$/
const idPattern = /^[A-Za-z0-9_.:@-]{1,128}$/
function validateBase(value) {
  const url = new URL(value)
  if (url.username || url.password || url.search || url.hash ||
      !(url.protocol === "https:" || (url.protocol === "http:" && ["localhost", "127.0.0.1", "[::1]"].includes(url.hostname))) ||
      url.hostname === "chatgpt.com" || url.hostname.endsWith(".chatgpt.com") ||
      url.hostname === "openai.com" || url.hostname.endsWith(".openai.com")) {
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
        typeof input.account_id !== "string" || !/^[1-9][0-9]{0,18}$/.test(input.account_id) ||
        typeof input.dot_id !== "string" || dotPattern.exec(input.dot_id)?.[0] !== input.dot_id ||
        !["room_id","request_id"].every(k => typeof input[k] === "string" && idPattern.test(input[k])) ||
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
    if (![200,202].includes(response.status)) return { request_id: input.request_id, error: response.status === 403 || response.status === 404 ? "not_authorized_or_not_found" : response.status === 409 ? "conflict" : op === "submit" ? "delivery_uncertain_do_not_resend" : "unavailable" }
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
      const out = JSON.parse(raw)
      if (!out || out.request_id !== input.request_id || !states.has(out.state) ||
          ["message_id","task_id","evidence_ref"].some(k => out[k] !== undefined && (typeof out[k] !== "string" || !idPattern.test(out[k]))) ||
          (["accepted","completed","failed"].includes(out.state) && !out.message_id) ||
          (["completed","failed"].includes(out.state) && !out.evidence_ref) ||
          (response.status === 202 && out.error !== "delivery_uncertain_do_not_resend") ||
          (response.status === 200 && out.error !== undefined)) throw new Error("Invalid response")
      return {request_id:out.request_id,state:out.state,...(out.message_id ? {message_id:out.message_id}:{}),...(out.task_id ? {task_id:out.task_id}:{}),...(out.evidence_ref ? {evidence_ref:out.evidence_ref}:{}),...(response.status===202 ? {error:"delivery_uncertain_do_not_resend"}:{})}
    } catch {
      return { request_id: input.request_id, error: "invalid_response_do_not_resend" }
    } finally { reader.releaseLock() }
  }
}
