// Run only after the account owner configures the existing Browser Agent and
// their own gateway. Does NOT send messages, read history or use OpenAI keys.
import {pinnedDotUIConnections} from "./client.mjs"
const connection=process.argv[2], dot_id=process.argv[3]
const audit=process.argv[4]==="--audit"
const diagnose=process.argv[4]==="--diagnose"
if(!connection||!dot_id||process.argv.length!==(diagnose||audit?5:4)){
  console.error("Set the gateway URL/API key(s) in your environment; pass a connection alias and one configured Dot ID [--diagnose|--audit].")
  process.exitCode=2
}else{
  try{
    const con=pinnedDotUIConnections()
    if(!con)throw new Error("not configured")
    const targets=await con.call("targets",{connection})
    if(targets.error||!targets.dot_ids?.includes(dot_id))throw new Error("configured_target_unavailable")

    const probe=await con.call("probe",{connection,dot_id,...(diagnose||audit?{include_ui_evidence:true}:{})})
    if(probe.error||!probe.page_ready)throw new Error(["not_authorized","rate_limited","timeout","invalid_response","unavailable","dot_ui_interaction_required","dot_binding_unavailable"].includes(probe.error)?probe.error:"unavailable")
    if(audit){
      // A real probe can establish page readiness, not end-to-end messaging.
      // Keep every unimplemented criterion explicitly red, never turn a fixture
      // or a successful navigation into a pass for an upstream operation.
      const checks = [
        [1,"discover_dot","FAIL","configured destination only"],
        [2,"verify_dot_owner_room","EVIDENCE GAP","paired account and page verified by gateway; room unverified"],
        [3,"send_ui","FAIL","not implemented"],
        [4,"send_direct","FAIL","authorized upstream contract unverified"],
        [5,"multipart_reply","FAIL","no live feed adapter"],
        [6,"paginated_history","FAIL","no live feed adapter"],
        [7,"opencode_bidirectional","FAIL","read-only routes only"],
        [8,"async_websocket_events","FAIL","no upstream subscription"],
        [9,"recover_missing_messages","FAIL","no live feed adapter"],
        [10,"dedup","EVIDENCE GAP","internal journal only"],
        [11,"long_running_tasks","FAIL","no live task dispatch"],
        [12,"task_status","FAIL","no live task status"],
        [13,"task_results","FAIL","no live task results"],
        [14,"files","FAIL","no live file transfer"],
        [15,"explicit_approval","FAIL","no live approval transport"],
        [16,"errors_timeout_rate_limits","EVIDENCE GAP","probe transport only"]
      ].map(([id,requirement,status,evidence])=>({id,requirement,status,evidence}))
      console.log(JSON.stringify({schema:"dot-connector-acceptance-v1",page_ready:true,room_verified:false,delivery_verified:false,ui_evidence:probe.ui_evidence,checks},null,2))
      process.exitCode=3
    }else if(diagnose){
      // Suitable for sharing with developer: never print a Dot/account ID,
      // URL, token, draft presence, message content or HTML.
      console.log(JSON.stringify({schema:"dot-ui-candidate-buckets-v1",ui_evidence:probe.ui_evidence,room_verified:false,delivery_verified:false,acceptance:"candidate_diagnostic_only"},null,2))
    }else console.log(JSON.stringify({account_id:targets.account_id,...probe,acceptance:"page_only_not_room_or_delivery"},null,2))
  }catch(err){
    const reason=["configured_target_unavailable","not_authorized","rate_limited","timeout","invalid_response","unavailable","dot_ui_interaction_required","dot_binding_unavailable","not configured"].includes(err?.message)?err.message:"configuration_error"
    console.error("Dot read-only smoke failed: "+reason+". Check gateway grants, active pairing, configuration, version and cooldown.")
    process.exitCode=1
  }
}
