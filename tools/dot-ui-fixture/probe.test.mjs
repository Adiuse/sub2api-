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
