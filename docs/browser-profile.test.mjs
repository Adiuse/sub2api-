import test from 'node:test'
import assert from 'node:assert/strict'
import { execFileSync } from 'node:child_process'
import { launchCommand, validLaunch } from '../frontend/src/components/admin/account/browserLaunch.ts'

const native = { browser: 'chrome', user_agent: '', locale: '', timezone: '', proxy: '' }
const origin = 'https://gateway.invalid'
test('native defaults, persisted snapshot and profile isolation', () => {
  const work = { ...native, locale: 'en-US', timezone: 'Asia/Tehran', user_agent: "Example's $HOME", proxy: 'socks5://localhost:9000' }
  const restart = JSON.parse(JSON.stringify(work))
  const cmd = launchCommand(origin, 'work', restart, false)
  assert.equal(launchCommand(origin, 'work', work, true), cmd + ' --pairing-code-prompt')
  const argv = execFileSync('sh', ['-c', cmd.replace('./chatgpt-browser-agent', "printf '%s\\n'")], {encoding:'utf8'}).trim().split('\n')
  assert.deepEqual(argv, ['--gateway-url',origin,'--browser','chrome','--profile','work','--user-agent',work.user_agent,'--locale',work.locale,'--timezone',work.timezone,'--browser-proxy',work.proxy])
  assert.equal(launchCommand(origin,'other',native,false), "./chatgpt-browser-agent --gateway-url 'https://gateway.invalid' --browser chrome --profile other")
})
test('invalid input never produces a command', () => {
  for (const patch of [{browser:'current'}, {locale:'?!!'}, {timezone:'Nowhere/Test'}, {user_agent:'x\ny'}, {user_agent:'a'.repeat(513)}, ...['http://a:secret@host:80','http://host:65536','socks5://host:0','http://a:80/path','ftp://a:90'].map(proxy=>({proxy}))]) {
    assert.equal(launchCommand(origin, 'work', {...native,...patch}, true), '')
  }
  assert.equal(validLaunch('../work', native),false)
  assert.ok(validLaunch('work',{...native,proxy:'http://localhost:8080'}))
})
