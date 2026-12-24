import test from "node:test"
import assert from "node:assert/strict"
import {execFileSync} from "node:child_process"
import {fileURLToPath} from "node:url"
import sparticuz from "@sparticuz/chromium"
import {chromium} from "playwright-core"

test("production browser probe expression on isolated Chromium fixtures",async()=>{
  const go=process.env.GO_BINARY||"go"
  const backend=fileURLToPath(new URL("../../backend/",import.meta.url))
  const output=execFileSync(go,["test","-count=1","-run","^TestDotUIProbeFixtureExpression$","-v","./internal/pkg/chatgptbrowseragent"],{cwd:backend,encoding:"utf8"})
  const line=output.split("\n").find(x=>x.startsWith("DOT_UI_EXPR_BASE64:"))
  assert.ok(line)
  const expression=Buffer.from(line.slice("DOT_UI_EXPR_BASE64:".length),"base64").toString("utf8")
  const browser=await chromium.launch({executablePath:await sparticuz.executablePath(),args:[...sparticuz.args,"--disable-background-networking"],headless:true})
  const url="https://chatgpt.com/dots/owner~dot"
  // No real navigation goes to ChatGPT: every request is intercepted and
  // either fulfilled with generated HTML, or aborted. Fresh context only.
  const context=await browser.newContext({serviceWorkers:"block"})
  let html=""
  await context.route("**/*",route=>route.request().url()===url||route.request().url()==="https://fixture.invalid/mismatch"
    ?route.fulfill({status:200,contentType:"text/html",body:html})
    :route.abort())
  const page=await context.newPage()
  const composer='<div contenteditable="true" role="textbox" aria-label="Message" style="min-height:20px">TEXT</div>'
  try {
    for(const [name,markup,available,draft,blocked] of [
      ["empty",composer.replace("TEXT",""),true,false,false],
      ["draft",composer.replace("TEXT","synthetic private draft"),true,true,false],
      ["ambiguous",composer+composer,false,false,false],
      ["hidden",'<div style="display:none">'+composer+"</div>",false,false,false],
      ["transparent",'<div style="opacity:0">'+composer+"</div>",false,false,false],
      ["zero area",composer.replace('min-height:20px','width:0;height:0;min-height:0;overflow:hidden'),false,false,false],
      ["content hidden",'<div style="content-visibility:hidden">'+composer+"</div>",false,false,false],
      ["inert",'<div inert>'+composer+"</div>",false,false,false],
      ["aria disabled",'<div aria-disabled="true">'+composer+"</div>",false,false,false],
      ["dialog",composer+'<div role="dialog">synthetic approval</div>',true,true,true],
      ["login",'<a data-testid="login-button" href="/auth/login">sign in</a>',false,false,true],
    ]){
      html="<!doctype html><body>"+markup+"</body>"
      await page.goto(url)
      const found=await page.evaluate(expression)
      assert.deepEqual(found,{same:true,ready:true,available,draft,blocked},name)
      assert.equal(JSON.stringify(found).includes("synthetic private draft"),false)
    }
    await page.goto("https://fixture.invalid/mismatch")
    assert.deepEqual(await page.evaluate(expression),{same:false})
  } finally {await context.close();await browser.close()}
})

test("owner diagnostic observes only candidate buckets, never DOM contents or attribute values",async()=>{
  const go=process.env.GO_BINARY||"go"
  const backend=fileURLToPath(new URL("../../backend/",import.meta.url))
  const output=execFileSync(go,["test","-count=1","-run","^TestDotUIEvidenceFixtureExpression$","-v","./internal/pkg/chatgptbrowseragent"],{cwd:backend,encoding:"utf8"})
  const line=output.split("\n").find(x=>x.startsWith("DOT_UI_EVIDENCE_EXPR_BASE64:"))
  assert.ok(line)
  const expression=Buffer.from(line.slice("DOT_UI_EVIDENCE_EXPR_BASE64:".length),"base64").toString("utf8")
  const browser=await chromium.launch({executablePath:await sparticuz.executablePath(),args:[...sparticuz.args,"--disable-background-networking"],headless:true})
  const url="https://chatgpt.com/dots/owner~dot"
  const context=await browser.newContext({serviceWorkers:"block"})
  let html=""
  await context.route("**/*",route=>route.request().url()===url?route.fulfill({status:200,contentType:"text/html",body:html}):route.abort())
  const page=await context.newPage()
  const composer='<div contenteditable="true" role="textbox" aria-label="Message" style="min-height:20px">PRIVATE_DRAFT</div>'
  try{
    html=`<!doctype html><body><main data-room-id="PRIVATE_ROOM">${composer}<div role="log"><p data-message-id="PRIVATE_MESSAGE" data-message-author-role="PRIVATE_ROLE">PRIVATE_HISTORY</p><p data-message-id="PRIVATE_2" data-message-author-role="PRIVATE_ROLE">PRIVATE_HISTORY_2</p><p data-message-id="PRIVATE_3">PRIVATE_HISTORY_3</p><a href="?message_id=PRIVATE_LINK">link</a></div><button aria-label="Send" disabled>Send</button><input type="file" style="display:none"><div style="display:none" data-room-id="HIDDEN_PRIVATE_ROOM">hidden</div></main></body>`
    await page.goto(url)
    const result=await page.evaluate(expression)
    assert.deepEqual(result.ui_evidence,{version:1,composer_room_markers:1,composer_room_id_markers:1,composer_conversation_id_markers:0,composer_thread_id_markers:0,visible_room_markers:1,visible_message_markers:2,visible_message_role_markers:2,visible_log_regions:1,visible_message_link_candidates:1,visible_send_controls:1,enabled_send_controls:0,file_input_candidates:1})
    assert.equal(JSON.stringify(result).includes("PRIVATE_"),false)
    html=`<!doctype html><body>${composer}<div role="dialog">PRIVATE_APPROVAL</div></body>`
    await page.goto(url)
    assert.equal((await page.evaluate(expression)).ui_evidence,undefined)
    html=`<!doctype html><body>${composer}${composer}</body>`
    await page.goto(url)
    assert.equal((await page.evaluate(expression)).ui_evidence,undefined)
  }finally{await context.close();await browser.close()}
})

test("Chromium confirms closing only the disposable CDP target",async()=>{
  const browser=await chromium.launch({executablePath:await sparticuz.executablePath(),args:[...sparticuz.args,"--disable-background-networking"],headless:true})
  try{
    const context=await browser.newContext({serviceWorkers:"block"})
    await context.route("**/*",route=>route.abort())
    const kept=await context.newPage()
    const cdp=await browser.newBrowserCDPSession()
    const created=await cdp.send("Target.createTarget",{url:"about:blank",background:true})
    assert.ok(created.targetId)
    const closed=await cdp.send("Target.closeTarget",{targetId:created.targetId})
    assert.equal(closed.success,true)
    assert.equal(kept.isClosed(),false)
    let remaining=true
    for(let i=0;i<60&&remaining;i++){
      const targets=await cdp.send("Target.getTargets")
      remaining=targets.targetInfos.some(t=>t.targetId===created.targetId)
      if(remaining)await new Promise(r=>setTimeout(r,50))
    }
    assert.equal(remaining,false)
    await context.close()
  } finally {await browser.close()}
})
