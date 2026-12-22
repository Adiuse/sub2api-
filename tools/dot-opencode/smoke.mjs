// Run only after the account owner configures the existing Browser Agent and
// their own gateway. Does NOT send messages, read history or use OpenAI keys.
import {pinnedDotUIConnections} from "./client.mjs"
const connection=process.argv[2], dot_id=process.argv[3]
const diagnose=process.argv[4]==="--diagnose"
if(!connection||!dot_id||process.argv.length!==(diagnose?5:4)){
  console.error("Set the gateway URL/API key(s) in your environment; pass a connection alias and one configured Dot ID [--diagnose].")
  process.exitCode=2
}else{
  try{
    const con=pinnedDotUIConnections()
    if(!con)throw new Error("not configured")
    const targets=await con.call("targets",{connection})
    if(targets.error||!targets.dot_ids?.includes(dot_id))throw new Error("configured target unavailable")
    const probe=await con.call("probe",{connection,dot_id,...(diagnose?{include_ui_evidence:true}:{})})
    if(probe.error||!probe.page_ready)throw new Error("Browser Agent UI probe unavailable")
    if(diagnose){
      // Suitable for sharing with developer: never print a Dot/account ID,
      // URL, token, draft presence, message content or HTML.
      console.log(JSON.stringify({schema:"dot-ui-candidate-buckets-v1",ui_evidence:probe.ui_evidence,room_verified:false,delivery_verified:false,acceptance:"candidate_diagnostic_only"},null,2))
    }else console.log(JSON.stringify({account_id:targets.account_id,...probe,acceptance:"page_only_not_room_or_delivery"},null,2))
  }catch{
    console.error("Dot read-only smoke failed. Check gateway grants, active pairing, configuration, version and cooldown.")
    process.exitCode=1
  }
}
