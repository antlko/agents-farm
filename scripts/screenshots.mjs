#!/usr/bin/env node
// Takes the pictures of the dashboard for the README and the docs: retina PNGs (device scale factor 2,
// 1440 px wide, light theme) of the key pages of the DEMO farm (scripts/demo.sh up).
//
//   node scripts/screenshots.mjs [--out docs/images] [--only name,name] [--url URL --email E --password P]
//
// No dependencies: Node 24 has WebSocket and fetch; a locally installed Google Chrome (or Chromium,
// Edge, Brave) is driven headless through the DevTools protocol. Without a browser it says so and stops.
// The address and the login come from scripts/demo.sh (its registered folder) unless given.
import { spawn } from 'node:child_process'
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs'
import { tmpdir } from 'node:os'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const here = dirname(fileURLToPath(import.meta.url))
const args = process.argv.slice(2)
const opt = (name, def) => {
  const i = args.indexOf('--' + name)
  return i >= 0 ? args[i + 1] : def
}
const OUT = resolve(opt('out', join(here, '..', 'docs', 'images')))
const ONLY = opt('only', '') ? opt('only', '').split(',') : null
const WIDTH = 1440
const SCALE = 2

// ---------------------------------------------------------------- where the demo farm is
function demoInfo() {
  for (const p of ['/tmp/farm-demo.current']) {
    if (!existsSync(p)) continue
    const root = readFileSync(p, 'utf8').trim()
    const f = join(root, 'info.env')
    if (!existsSync(f)) continue
    const o = {}
    for (const line of readFileSync(f, 'utf8').split('\n')) {
      const m = line.match(/^([A-Z0-9_]+)=(.*)$/)
      if (m) o[m[1]] = m[2]
    }
    return o
  }
  return {}
}
const info = demoInfo()
const URL_ = opt('url', info.URL)
const EMAIL = opt('email', info.EMAIL)
const PASSWORD = opt('password', info.PASSWORD)
if (!URL_ || !EMAIL || !PASSWORD) {
  console.error('No demo farm found. Start one with: scripts/demo.sh up   (or pass --url, --email and --password)')
  process.exit(2)
}

// ---------------------------------------------------------------- a browser
function findChrome() {
  const candidates = [
    process.env.CHROME,
    '/Applications/Google Chrome.app/Contents/MacOS/Google Chrome',
    '/Applications/Chromium.app/Contents/MacOS/Chromium',
    '/Applications/Microsoft Edge.app/Contents/MacOS/Microsoft Edge',
    '/Applications/Brave Browser.app/Contents/MacOS/Brave Browser',
    '/usr/bin/google-chrome',
    '/usr/bin/google-chrome-stable',
    '/usr/bin/chromium',
    '/usr/bin/chromium-browser',
    '/usr/bin/microsoft-edge',
  ].filter(Boolean)
  return candidates.find((c) => existsSync(c))
}
const chrome = findChrome()
if (!chrome) {
  console.error('Google Chrome (or Chromium, Edge, Brave) was not found. Install Chrome, or set CHROME=/path/to/browser, and run again.')
  process.exit(2)
}

const profile = mkdtempSync(join(tmpdir(), 'farm-shots-'))
const proc = spawn(
  chrome,
  [
    '--headless=new', '--remote-debugging-port=0', `--user-data-dir=${profile}`, '--no-first-run', '--no-default-browser-check',
    '--hide-scrollbars', '--disable-gpu', '--disable-extensions', '--disable-background-networking', '--font-render-hinting=none',
    '--force-color-profile=srgb', '--lang=en-US', 'about:blank',
  ],
  { stdio: 'ignore' },
)
const cleanup = () => {
  try { proc.kill('SIGKILL') } catch { /* gone */ }
  try { rmSync(profile, { recursive: true, force: true }) } catch { /* gone */ }
}
process.on('exit', cleanup)
process.on('SIGINT', () => process.exit(130))

async function devtoolsPort() {
  const f = join(profile, 'DevToolsActivePort')
  for (let i = 0; i < 100; i++) {
    if (existsSync(f)) {
      const line = readFileSync(f, 'utf8').split('\n')[0]
      if (line) return Number(line)
    }
    await sleep(100)
  }
  throw new Error('the browser did not start')
}
const sleep = (ms) => new Promise((r) => setTimeout(r, ms))

class Page {
  constructor(ws) {
    this.ws = ws
    this.id = 0
    this.pending = new Map()
    this.inflight = new Set()
    this.lastNet = Date.now()
    ws.addEventListener('message', (e) => {
      const m = JSON.parse(e.data)
      if (m.id && this.pending.has(m.id)) {
        const { res, rej } = this.pending.get(m.id)
        this.pending.delete(m.id)
        m.error ? rej(new Error(m.error.message)) : res(m.result)
      } else if (m.method === 'Network.requestWillBeSent') {
        this.inflight.add(m.params.requestId)
        this.lastNet = Date.now()
      } else if (m.method === 'Network.loadingFinished' || m.method === 'Network.loadingFailed') {
        this.inflight.delete(m.params.requestId)
        this.lastNet = Date.now()
      }
    })
  }
  send(method, params = {}) {
    const id = ++this.id
    this.ws.send(JSON.stringify({ id, method, params }))
    return new Promise((res, rej) => this.pending.set(id, { res, rej }))
  }
  async eval(expr) {
    const r = await this.send('Runtime.evaluate', { expression: expr, awaitPromise: true, returnByValue: true })
    if (r.exceptionDetails) throw new Error('page error: ' + (r.exceptionDetails.exception?.description || r.exceptionDetails.text))
    return r.result.value
  }
  // wait until the expression is truthy
  async waitFor(expr, what, timeout = 30000) {
    const end = Date.now() + timeout
    for (;;) {
      try { if (await this.eval(expr)) return } catch { /* the page is loading */ }
      if (Date.now() > end) throw new Error('timed out waiting for ' + what)
      await sleep(150)
    }
  }
  // no request for a moment, fonts loaded
  async settle(quiet = 700) {
    const end = Date.now() + 20000
    for (;;) {
      if (this.inflight.size === 0 && Date.now() - this.lastNet > quiet) break
      if (Date.now() > end) break
      await sleep(100)
    }
    await this.eval('document.fonts.ready.then(() => true)')
  }
}

async function openPage() {
  const port = await devtoolsPort()
  const t = await (await fetch(`http://127.0.0.1:${port}/json/new?about:blank`, { method: 'PUT' })).json()
  const ws = new WebSocket(t.webSocketDebuggerUrl)
  await new Promise((res, rej) => { ws.onopen = res; ws.onerror = () => rej(new Error('cannot connect to the browser')) })
  const page = new Page(ws)
  await page.send('Page.enable')
  await page.send('Runtime.enable')
  await page.send('Network.enable')
  return page
}

async function setViewport(page, width, height, mobile = false) {
  await page.send('Emulation.setDeviceMetricsOverride', { width, height, deviceScaleFactor: SCALE, mobile, screenWidth: width, screenHeight: height })
}

// ---------------------------------------------------------------- what to hide, what to rename
// Neutral names: nothing of this computer or of the person who runs the demo may be in a picture.
const MASKS = [] // [from, to] pairs, filled after login (the host name of the machine, the home folder)

const CLEAN = `(() => {
  // toasts, banners that say "Connecting", focus rings from the login
  document.querySelectorAll('[role="status"], [role="alert"]').forEach((e) => {
    if (/saved|copied|connect|reconnect|error|failed to/i.test(e.textContent || '') && e.closest('[class*="toast" i]')) e.remove()
  })
  document.activeElement && document.activeElement.blur && document.activeElement.blur()
  return true
})()`

async function applyMasks(page) {
  await page.eval(`(() => {
    const pairs = ${JSON.stringify(MASKS)}
    if (!pairs.length) return
    const w = document.createTreeWalker(document.body, NodeFilter.SHOW_TEXT)
    let n
    while ((n = w.nextNode())) {
      let t = n.nodeValue
      for (const [a, b] of pairs) if (t.includes(a)) t = t.split(a).join(b)
      if (t !== n.nodeValue) n.nodeValue = t
    }
  })()`)
}

// click the first visible control whose text starts with `text`
async function clickText(page, text, sel = 'button, a, [role=tab], [role=option], summary, label') {
  const ok = await page.eval(`(() => {
    const want = ${JSON.stringify(text)}
    const els = [...document.querySelectorAll(${JSON.stringify(sel)})].filter((e) => e.offsetParent !== null)
    const el = els.find((e) => (e.innerText || '').trim().startsWith(want))
    if (!el) return false
    el.scrollIntoView({block: 'center'})
    el.click()
    return true
  })()`)
  if (!ok) throw new Error('no control with the text "' + text + '"')
  await sleep(400)
}
// set the value of a text field the way a person typing would (React listens to the input event)
async function typeInto(page, selector, text) {
  await page.eval(`(() => {
    const e = document.querySelector(${JSON.stringify(selector)})
    const set = Object.getOwnPropertyDescriptor(Object.getPrototypeOf(e), 'value').set
    set.call(e, ${JSON.stringify(text)})
    e.dispatchEvent(new Event('input', {bubbles: true}))
    e.scrollIntoView({block: 'center'})
  })()`)
  await sleep(300)
}

// ---------------------------------------------------------------- taking a picture
mkdirSync(OUT, { recursive: true })
const results = []

async function shot(page, name, { path, ready, height = null, full = true, before = null, after = null, width = WIDTH, mobile = false, maxHeight = 2600, minHeight = 900, clip = null, heightAbove = null }) {
  if (ONLY && !ONLY.includes(name)) return
  process.stdout.write(`  ${name} ... `)
  await setViewport(page, width, minHeight, mobile)
  if (path) {
    await page.send('Page.navigate', { url: URL_ + path })
    await sleep(300)
  }
  await page.waitFor(`document.readyState === 'complete' && !!document.querySelector('#root > *')`, 'the page')
  if (ready) await page.waitFor(ready, `the page "${name}" to show its data`, 45000)
  if (before) await before(page)
  await page.settle()
  await applyMasks(page)
  await page.eval(CLEAN)
  // no spinners, no empty states, no errors may be in a picture
  const bad = await page.eval(`(() => {
    const t = document.body.innerText
    const spin = document.querySelectorAll('[aria-busy="true"], [class*="spinner" i], [class*="skeleton" i]').length
    const m = t.match(/^\\s*Loading(\\.\\.\\.|…)?\\s*$|Could not load|Something went wrong|Nothing here yet|No tasks yet|No workers|No projects|Not found/im)
    return (spin ? 'spinner; ' : '') + (m ? 'text "' + m[0] + '"' : '')
  })()`)
  if (bad) console.log(`WARNING: ${bad}`)
  let h = height
  if (!h && full) {
    h = await page.eval(`Math.ceil(Math.max(document.documentElement.scrollHeight, document.body.scrollHeight))`)
    h = Math.min(Math.max(h, minHeight), maxHeight)
  }
  if (heightAbove) { // end the picture above the heading with this text
    const top = await page.eval(`(() => { const e = [...document.querySelectorAll('h1, h2, h3, h4, div, span')].find((x) => x.childNodes[0] && x.childNodes[0].nodeType === 3 && x.childNodes[0].nodeValue.trim().startsWith(${JSON.stringify(heightAbove)}) && x.getBoundingClientRect().top + window.scrollY > 300); return e ? Math.round(e.getBoundingClientRect().top + window.scrollY) : 0 })()`)
    if (top > 300) h = top - 30
  }
  h = h || minHeight
  await setViewport(page, width, h, mobile)
  await sleep(250)
  await page.eval('window.scrollTo(0, 0)')
  if (after) await after(page)
  const params = { format: 'png', captureBeyondViewport: false }
  if (clip) params.clip = { ...clip, scale: 1 }
  const { data } = await page.send('Page.captureScreenshot', params)
  const file = join(OUT, name + '.png')
  writeFileSync(file, Buffer.from(data, 'base64'))
  const kb = Math.round(statSync(file).size / 1024)
  results.push({ name, kb })
  console.log(`${width}x${h} @${SCALE}x, ${kb} KB${bad ? '  (see warning)' : ''}`)
}

// ---------------------------------------------------------------- the pages
async function main() {
  const page = await openPage()
  await setViewport(page, WIDTH, 900)
  await page.send('Page.navigate', { url: URL_ + '/login' })
  await page.waitFor(`document.readyState === 'complete'`, 'the login page')
  const login = await page.eval(`fetch('/api/login', {method: 'POST', headers: {'Content-Type': 'application/json'}, body: JSON.stringify({email: ${JSON.stringify(EMAIL)}, password: ${JSON.stringify(PASSWORD)}})}).then((r) => r.status)`)
  if (login !== 200 && login !== 204) throw new Error('login failed: HTTP ' + login)

  if (opt('path', '')) { // one page by hand: --path /tasks/1 --name probe [--width 1440]
    await shot(page, opt('name', 'probe'), { path: opt('path'), ready: `document.body.innerText.length > 200`, width: Number(opt('width', WIDTH)), mobile: Number(opt('width', WIDTH)) < 600 })
    return
  }
  const api = async (path) => JSON.parse(await page.eval(`fetch(${JSON.stringify(path)}).then((r) => r.text())`))
  const list = async (path) => {
    const j = await api(path)
    return Array.isArray(j) ? j : j.items || []
  }
  const tasks = await list('/api/tasks?limit=100')
  const byTitle = (re) => tasks.find((t) => re.test(t.title || t.description || ''))
  const need = (t, what) => {
    if (!t) throw new Error('the demo farm has no task: ' + what)
    return t
  }
  const workers = await list('/api/workers')
  const llm = await api('/api/llm-nodes')
  // names that belong to this computer
  for (const w of workers) {
    for (const k of ['hostname', 'host', 'machine']) if (w[k] && typeof w[k] === 'string') MASKS.push([w[k], 'build-host-' + w.id])
  }

  // the farm's own address and the model host's address are those of this computer: show neutral names
  MASKS.push([new URL(URL_).host, 'farm.acme.internal'])
  if (info.TAG) MASKS.push([info.TAG, '0.6.0'])
  if (info.SPORT) MASKS.push(['127.0.0.1:' + info.SPORT, 'gpu-box.acme.internal:8791'])
  const tShip = need(byTitle(/free shipping/i), 'free shipping')
  const tCoupon = need(byTitle(/bad coupon/i), 'bad coupon')
  const tCache = need(byTitle(/search/i), 'speed up product search')
  const tRenumber = need(byTitle(/restart invoice/i), 'restart invoice numbers')
  const tResearch = need(byTitle(/uptime bar/i), 'uptime bar')
  const nodeId = Array.isArray(llm) ? llm[0]?.id : llm.items?.[0]?.id

  const pipes = await list('/api/pipelines')
  const planned = need(pipes.find((p) => p.name === 'Planned feature'), 'pipeline Planned feature')
  const w1 = need(workers.find((w) => w.name === 'ci-runner-01'), 'worker ci-runner-01')
  const hasText = (t) => `document.body.innerText.includes(${JSON.stringify(t)})`
  const longPage = `document.body.innerText.length > 800`

  console.log(`Pictures of ${URL_} into ${OUT}`)
  await shot(page, 'control-room', { path: '/', ready: hasText('Free shipping') })
  await shot(page, 'task-review', { path: '/tasks/' + tCoupon.id, ready: hasText('Create PR'), before: async (p) => { await clickText(p, 'Code changes') }, maxHeight: 1720 })
  await shot(page, 'task-live-log', { path: '/tasks/' + tCache.id, ready: hasText('Live'), before: async (p) => { await clickText(p, 'Log') ; await sleep(800) }, after: async (p) => { await p.eval(`document.querySelectorAll('*').forEach((e) => { if (e.scrollHeight > e.clientHeight + 40 && /auto|scroll/.test(getComputedStyle(e).overflowY)) e.scrollTop = e.scrollHeight })`); await sleep(300) } })
  await shot(page, 'task-completed', { path: '/tasks/' + tShip.id, ready: hasText('Open the pull request') })
  await shot(page, 'task-details', { path: '/tasks/' + tShip.id, ready: hasText('Open the pull request'), before: async (p) => { await clickText(p, 'Details', '[role=tab], button, a') }, heightAbove: 'Timeline' })
  await shot(page, 'task-failed', { path: '/tasks/' + tRenumber.id, ready: hasText('failed 3 times') })
  await shot(page, 'task-report', { path: '/tasks/' + tResearch.id, ready: hasText('Report'), minHeight: 760 })
  await shot(page, 'model-machine', { path: '/llm-nodes/' + nodeId, ready: hasText('Install to worker'), before: async (p) => { await p.eval(`(() => { const b = document.querySelector('button[aria-label*="ismiss" i], button[aria-label*="lose" i]'); if (b) b.click() })()`); await sleep(300) } })
  await shot(page, 'pipeline-editor', { path: '/pipelines/' + planned.id, ready: hasText('mac-studio') })
  await shot(page, 'worker', { path: '/workers/' + w1.id, ready: hasText('Capacity') })
  await shot(page, 'faq', { path: '/faq', ready: hasText('The server decides, the worker does the work'), height: 1450 })
  await shot(page, 'new-task', {
    path: '/tasks/new', ready: hasText('Storefront'),
    before: async (p) => {
      await clickText(p, 'Storefront')
      await typeInto(p, 'textarea', 'Add a wishlist: customers can save a product and list their saved products. Keep it in memory for now, same as the cart.')
      await clickText(p, 'Plan', '[role=button], button, li, div[class*="step" i]')
    },
  })
  await shot(page, 'mobile', { path: '/', ready: hasText('Free shipping'), width: 390, mobile: true, height: 1500 })

  console.log('\nTotal: ' + (results.reduce((a, r) => a + r.kb, 0) / 1024).toFixed(1) + ' MB in ' + results.length + ' files')
}

main()
  .then(() => process.exit(0))
  .catch((e) => {
    console.error('\nFAILED: ' + e.message)
    process.exit(1)
  })
