// Browser check of pulse's status page (local stack, edge on :8088) with
// Chrome's DevTools protocol and Node's stdlib only: no overflow at 400 px
// and on desktop, no console or CSP errors, every demo has a row that is up
// through the gateway and directly, and breaking the canary plays the whole
// cycle on the page: the incident opens, relay delivers its signed
// notification, the canary heals, the incident resolves and that is
// delivered too. Screenshots go to .artifacts/. The canary shares the
// gateway's cooldown (60 s): after check-gateway.mjs, this waits it out.
// SKIP_SITE=1 skips the showcase site link check.
import {spawn} from 'node:child_process';
import {mkdtemp, readFile, writeFile, mkdir} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import assert from 'node:assert/strict';

const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
const profile = await mkdtemp(join(tmpdir(), 'showcase-pulse-'));
const chrome = process.env.CHROME_BIN || 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const browser = spawn(chrome, ['--headless=new','--disable-gpu','--disable-background-networking','--no-first-run','--no-default-browser-check','--remote-debugging-port=0',`--user-data-dir=${profile}`], {windowsHide:true,stdio:'ignore'});
const base = process.env.PULSE_URL || 'http://localhost:8088';
const siteURL = process.env.SITE_URL || 'http://localhost:8080';
const relayURL = process.env.RELAY_URL || 'http://localhost:8084';
// settle's ledger nodes are TCP checks of their own and rush's virtual buyers a
// check of their own, with no direct row.
const demos = ['Site','impact','conveyor','jobradar','relay','throttle','quorum','settle','settle ledger 1','settle ledger 2','settle ledger 3','rush','rush virtual buyers','gateway'];
const direct = title => !title.startsWith('settle ledger') && title !== 'rush virtual buyers';
let ws;
try {
  let port;
  for (let i=0;i<100;i++) {
    try { port=Number((await readFile(join(profile,'DevToolsActivePort'),'utf8')).split('\n')[0]);break; } catch { await sleep(100); }
  }
  assert(port,'Chrome did not expose DevTools');
  const target = await fetch(`http://127.0.0.1:${port}/json/new?about:blank`,{method:'PUT'}).then(r=>r.json());
  ws = new WebSocket(target.webSocketDebuggerUrl);
  await new Promise((resolve,reject)=>{ws.addEventListener('open',resolve,{once:true});ws.addEventListener('error',reject,{once:true});});
  let seq=0;
  const pending=new Map(), errors=[];
  ws.addEventListener('message',event=>{
    const msg=JSON.parse(event.data);
    if(msg.id){const item=pending.get(msg.id);if(item){pending.delete(msg.id);msg.error?item.reject(new Error(JSON.stringify(msg.error))):item.resolve(msg.result);}}
    if(msg.method==='Runtime.exceptionThrown') errors.push(msg.params.exceptionDetails.text);
    if(msg.method==='Runtime.consoleAPICalled'&&msg.params.type==='error') errors.push(JSON.stringify(msg.params.args.map(a=>a.value)));
    // A break within the cooldown answers 429 on purpose; the browser logs it.
    if(msg.method==='Log.entryAdded'&&msg.params.entry.level==='error'&&!/status of 429/.test(msg.params.entry.text)) errors.push(msg.params.entry.text+' '+(msg.params.entry.url||''));
  });
  const send=(method,params={})=>new Promise((resolve,reject)=>{const id=++seq;pending.set(id,{resolve,reject});ws.send(JSON.stringify({id,method,params}));});
  const evaluate=async expression=>{
    const result=await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});
    if(result.exceptionDetails) throw new Error(JSON.stringify(result.exceptionDetails));
    return result.result.value;
  };
  const until=async(expression,timeout=15000)=>{
    const end=Date.now()+timeout;while(Date.now()<end){if(await evaluate(expression))return;await sleep(250);}
    throw new Error(`Timed out: ${expression}\n${await evaluate('document.querySelector("main").innerText')}`);
  };
  const width=async w=>send('Emulation.setDeviceMetricsOverride',{width:w,height:900,deviceScaleFactor:1,mobile:false});
  const go=async(url,ready='true')=>{await send('Page.navigate',{url});await until(`document.readyState==="complete" && ${ready}`);};
  const noOverflow=async what=>assert(await evaluate('document.documentElement.scrollWidth<=document.documentElement.clientWidth'),`${what} overflows`);
  const screenshot=async name=>{
    const metrics=await send('Page.getLayoutMetrics');
    const shot=await send('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width:metrics.cssContentSize.width,height:metrics.cssContentSize.height,scale:1}});
    await writeFile(join('.artifacts',name),Buffer.from(shot.data,'base64'));
  };
  const has=async text=>evaluate(`document.body.innerText.includes(${JSON.stringify(text)})`);
  const canary=text=>`(document.getElementById("canary")?.innerText||"").includes(${JSON.stringify(text)})`;
  const count=(text)=>`(document.getElementById("canary")?.innerText||"").split(${JSON.stringify(text)}).length-1`;
  await mkdir('.artifacts',{recursive:true});
  await send('Page.enable');await send('Runtime.enable');await send('Log.enable');

  // Phone width: every demo has a row, up through the gateway and directly.
  await width(400);
  await go(base+'/','document.querySelectorAll(".row").length>0');
  assert(await has('Is every demo up?'),'no intro');
  const rows=await evaluate('[...document.querySelectorAll(".row")].map(r=>({title:r.querySelector("h3").innerText,status:r.querySelector(".badge").innerText,direct:r.querySelector(".direct")?.innerText||"",bars:r.querySelectorAll(".bars span").length}))');
  assert.deepEqual(rows.map(r=>r.title),demos,'rows');
  for (const r of rows) {
    assert.equal(r.status,'Operational',`${r.title} is ${r.status}`);
    if (direct(r.title)) assert(r.direct.startsWith('Directly, past the gateway: Operational'),`${r.title}: ${r.direct}`);
    assert.equal(r.bars,90,`${r.title} bars`);
  }
  assert(await has('All demos operational'),'overall status');
  // Only the last 30 days of bars show at this width.
  assert.equal(await evaluate('[...document.querySelectorAll(".row:first-child .bars span")].filter(s=>s.offsetWidth>0).length'),30,'30 bars at 400 px');
  if (!process.env.SKIP_SITE) assert(await evaluate(`[...document.querySelectorAll("a")].some(a=>a.href===${JSON.stringify(siteURL+'/projects/pulse')})`),'no link to the project page');
  await noOverflow('400 px');

  // Break the canary (after any cooldown left by an earlier run) and watch
  // the cycle play out without reloading.
  await until('!document.querySelector("form.break button").disabled',70000);
  // An earlier run's incident may still be shown; wait for a new one.
  const latest='(document.querySelector("#canary h4")?.innerText||"")';
  const before=await evaluate(latest);
  await evaluate('document.querySelector("form.break button").click()');
  await until('document.querySelector("form.break [data-msg]").innerText.startsWith("Broken.")',5000);
  await until('/^Break again in \\d+ s$/.test(document.querySelector("form.break button").innerText)',3000);
  const reloads=await evaluate('performance.getEntriesByType("navigation").length');
  await until(`${latest}!=="" && ${latest}!==${JSON.stringify(before)}`,30000);
  // 502 while the gateway still tries the canary, 503 once its breaker is open.
  await until(String.raw`/Opened Down: 2 checks in a row failed \(status 50[23]\)\./.test(document.getElementById("canary").innerText)`,5000);
  await until(canary('Delivered by relay, signature valid'),30000);
  await noOverflow('400 px, canary down');
  await screenshot('pulse-400-down.png');
  await until(canary('Resolved: 2 checks in a row passed.'),60000);
  await until(`${count('Delivered by relay, signature valid')}===2`,30000);
  assert(await evaluate(canary('Operational')),'canary not back up');
  assert.equal(await evaluate('performance.getEntriesByType("navigation").length'),reloads,'the page reloaded');
  const ticks=await evaluate('[...document.querySelectorAll("#canary .tick")].map(t=>t.className)');
  assert(ticks.some(c=>c.includes('fail'))&&ticks.at(-1).includes('ok'),`canary ticks: ${ticks}`);
  // Each delivered note links to its event on relay's page.
  const links=await evaluate(`[...document.querySelectorAll('#canary a[href^="${relayURL}/events/evt_"]')].map(a=>a.href)`);
  assert.equal(links.length,2,'relay event links');
  for (const link of links) assert.equal((await fetch(link)).status,200,link);
  await noOverflow('400 px, resolved');
  await screenshot('pulse-400.png');

  await width(1280);
  await sleep(300);
  await noOverflow('desktop');
  assert.equal(await evaluate('[...document.querySelectorAll(".row:first-child .bars span")].filter(s=>s.offsetWidth>0).length'),90,'90 bars on desktop');
  await screenshot('pulse-desktop.png');

  // The site's project page links to the status page.
  if (!process.env.SKIP_SITE) {
    await go(siteURL+'/projects/pulse');
    assert(await evaluate(`[...document.querySelectorAll("a")].some(a=>a.href.startsWith(${JSON.stringify(base)}))`),'site does not link the status page');
  }

  assert.deepEqual(errors,[],'browser errors');
  console.log('PASS: pulse status page in the browser (400 px and desktop, every demo up both ways, canary incident opened, delivered, resolved, no errors)');
} finally {
  ws?.close();
  browser.kill();
}
