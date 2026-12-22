// Run only after the account owner configures the existing Browser Agent and
// their own gateway. Does NOT send messages, read history or use OpenAI keys.
import {pinnedDotUIConnections} from "./client.mjs"
const connection=process.argv[2], dot_id=process.argv[3]
if(!connection||!dot_id||process.argv.length!==4){
  console.error("Set the gateway URL/API key(s) in your environment; pass a connection alias and one configured Dot ID.")
  process.exitCode=2
}else{
  try{
    const con=pinnedDotUIConnections()
    if(!con)throw new Error("not configured")
    const targets=await con.call("targets",{connection})
    if(targets.error||!targets.dot_ids?.includes(dot_id))throw new Error("configured target unavailable")
    const probe=await con.call("probe",{connection,dot_id})
    if(probe.error||!probe.page_ready)throw new Error("Browser Agent UI probe unavailable")
    console.log(JSON.stringify({account_id:targets.account_id,...probe,acceptance:"page_only_not_room_or_delivery"},null,2))
  }catch{
    console.error("Dot read-only smoke failed. Check gateway grants, active pairing, configuration and cooldown.")
    process.exitCode=1
  }
}
