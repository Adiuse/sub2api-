// OpenCode v2 local tools, not an OpenAI custom MCP server or model provider.
// Register only concrete mounted read-only operations; do not advertise the
// dormant submit/status/refresh protocol as operational.
import { Plugin } from "@opencode/plugin"
import { pinnedDotUIConnections } from "./client.mjs"

export default Plugin.define({
  id: "sub2api-dot",
  async setup(ctx) {
    const connections=pinnedDotUIConnections()
    if(!connections)return
    const reg = await ctx.tool.transform(editor => {
      editor.namespace({name:"sub2api_dot",description:"Read-only Dot destinations in the owner-pinned Browser Agent"})
      editor.add({
        name:"connections",
        description:"List locally configured connection aliases; explicitly select one, never rotate accounts or retry a different connection.",
        input:{type:"object",properties:{},required:[],additionalProperties:false},
        options:{namespace:"sub2api_dot",codemode:false},
        execute:async(input)=>({content:JSON.stringify(input!==null&&typeof input==="object"&&!Array.isArray(input)&&Object.keys(input).length===0?{connections:connections.aliases()}:{error:"invalid_request"})})
      })
      editor.add({
        name:"targets",
        description:"List operator-configured Dot destinations for the selected connection's pinned Browser Agent. This is not upstream room discovery.",
        input:{type:"object",properties:{connection:{type:"string"}},required:["connection"],additionalProperties:false},
        options:{namespace:"sub2api_dot",codemode:false},
        execute:async(input,context)=>({content:JSON.stringify(await connections.call("targets",input,context.signal))})
      })
      editor.add({
        name:"probe",
        description:"Inspect one configured Dot page on the selected already-paired Browser Agent. Returns visible composer availability and a manual handoff URL; never verifies the room, sends, or reads replies. User must select the conversation and send in ChatGPT.",
        input:{type:"object",properties:{connection:{type:"string"},dot_id:{type:"string"}},required:["connection","dot_id"],additionalProperties:false},
        options:{namespace:"sub2api_dot",codemode:false},
        execute:async(input,context)=>({content:JSON.stringify(await connections.call("probe",input,context.signal))})
      })
    })
    return ()=>{void reg.dispose()}
  }
})
