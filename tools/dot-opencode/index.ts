// OpenCode v2 local tools, not an OpenAI custom MCP server or model provider.
// Register only when an operator configures a reviewed authenticated gateway.
import { Plugin } from "@opencode/plugin"
import { localDotClient } from "./client.mjs"

export default Plugin.define({
  id: "sub2api-dot",
  async setup(ctx) {
    const baseURL = process.env.SUB2API_DOT_GATEWAY_URL
    const gatewayToken = process.env.SUB2API_DOT_GATEWAY_TOKEN
    if (!baseURL || !gatewayToken) return
    const call = localDotClient({baseURL,gatewayToken})
    const reg = await ctx.tool.transform(editor => {
      editor.namespace({name:"sub2api_dot",description:"Explicitly authorized Dot jobs on the pinned gateway"})
      for (const op of ["submit","status","refresh"] as const) {
        const properties = {
          account_id:{type:"string"}, dot_id:{type:"string"}, room_id:{type:"string"}, request_id:{type:"string"},
          ...(op==="submit"?{text:{type:"string"}}:{})
        }
        editor.add({
          name:op,
          description:op==="submit"
            ?"Submit an explicitly owner-authorized message with at most one local dispatch attempt. Preserve the request_id. On any uncertain outcome, NEVER resend, use status/refresh."
            :op==="refresh"?"One read-only reconciliation of an existing Dot job. Never submits a message."
            :"Read the persisted state of an existing Dot job, not a completion heuristic.",
          input:{type:"object",properties,required:Object.keys(properties),additionalProperties:false},
          options:{namespace:"sub2api_dot",codemode:false},
          execute:async(input,context)=>({content:JSON.stringify(await call(op,input,context.signal))})
        })
      }
    })
    return ()=>{void reg.dispose()}
  }
})
