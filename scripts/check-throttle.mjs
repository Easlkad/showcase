// Browser check of the throttle demo (local stack, edge on :8085) with
// Chrome's DevTools protocol and Node's stdlib only: no overflow at 400 px
// and on desktop, no console or CSP errors, a burst passes all five
// limiters, the window edge scenario lets the fixed window through twice
// while the others hold, the steady stream and the settings work, and the
// page shows its own rate limit budget. Screenshots go to .artifacts/.
// SKIP_SITE=1 skips the showcase site link check (demo run on its own).
import {spawn} from 'node:child_process';
import {mkdtemp, readFile, writeFile, mkdir} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import assert from 'node:assert/strict';

const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
const profile = await mkdtemp(join(tmpdir(), 'showcase-throttle-'));
const chrome = process.env.CHROME_BIN || 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const browser = spawn(chrome, ['--headless=new','--disable-gpu','--disable-background-networking','--no-first-run','--no-default-browser-check','--remote-debugging-port=0',`--user-data-dir=${profile}`], {windowsHide:true,stdio:'ignore'});
const base = process.env.THROTTLE_URL || 'http://localhost:8085';
const siteURL = process.env.SITE_URL || 'http://localhost:8080';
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
    if(msg.method==='Log.entryAdded'&&msg.params.entry.level==='error') errors.push(msg.params.entry.text+' '+(msg.params.entry.url||''));
  });
  const send=(method,params={})=>new Promise((resolve,reject)=>{const id=++seq;pending.set(id,{resolve,reject});ws.send(JSON.stringify({id,method,params}));});
  const evaluate=async expression=>{
    const result=await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});
    if(result.exceptionDetails) throw new Error(JSON.stringify(result.exceptionDetails));
    return result.result.value;
  };
  const until=async(expression,timeout=15000)=>{
    const end=Date.now()+timeout;while(Date.now()<end){if(await evaluate(expression))return;await sleep(200);}
    throw new Error(`Timed out: ${expression}\n${await evaluate('document.querySelector(".lanes").innerText')}`);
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
  const tally=key=>`document.querySelector('.lane[data-key="${key}"] [data-field=tally]').innerText`;

  const allTallies=async()=>{const out={};for(const k of ["token","leaky","fixed","log","counter"])out[k]=await evaluate(tally(k));return out;};
  const click=selector=>evaluate(`document.querySelector(${JSON.stringify(selector)}).click()`);
  const live='document.querySelector("[data-field=tally]").innerText!==""';
  await mkdir('.artifacts',{recursive:true});
  await send('Page.enable');await send('Runtime.enable');await send('Log.enable');

  // Phone width: five lanes, the default rule, no overflow.
  await width(400);
  await go(base+'/',live);
  assert(await has('Five rate limiters, the same traffic'),'no demo intro');
  for (const name of ['Token bucket','Leaky bucket','Fixed window','Sliding window log','Sliding window counter']) assert(await has(name),`lane ${name} missing`);
  assert(await has('10 requests per 10s'),'default rule missing');
  await until('document.getElementById("self-left").innerText.includes("budget")',5000);
  if (!process.env.SKIP_SITE) assert(await evaluate(`[...document.querySelectorAll("a")].some(a=>a.href.startsWith(${JSON.stringify(siteURL)}))`),'no link back to the lab');

  // A burst of ten: every limiter lets all ten through; the leaky bucket
  // queues nine of them. One more is denied everywhere.
  await click('form[action="/send"] input[value=burst] ~ button');
  await until(`${tally('token')}==="10 allowed · 0 denied" && ${tally('counter')}==="10 allowed · 0 denied"`);
  await click('form[action="/send"] input[value=one] ~ button');
  await until(`${tally('log')}==="10 allowed · 1 denied" && ${tally('token')}==="10 allowed · 1 denied"`);
  assert(await has('next passes in'),'no retry time when full');
  await noOverflow('page at 400px');
  await screenshot('throttle-burst-400.png');

  // Window edge: reset, then ten just before a boundary and ten just after.
  await click('form[action="/config"] button[formaction="/reset"]');
  await until(`${tally('token')}==="0 allowed · 0 denied"`);
  await click('#edge');
  await until('document.getElementById("edge").disabled',5000);
  await until(`${tally('fixed')}==="20 allowed · 0 denied"`,15000);
  const edge=await allTallies();
  assert.deepEqual(edge,{token:'10 allowed · 10 denied',leaky:'10 allowed · 10 denied',fixed:'20 allowed · 0 denied',log:'10 allowed · 10 denied',counter:'10 allowed · 10 denied'},'edge scenario');
  await until('!document.getElementById("edge").disabled',3000);

  // Desktop: the edge picture.
  await width(1200);
  await sleep(500);
  await noOverflow('page at 1200px');
  await screenshot('throttle-edge-desktop.png');

  // A steady stream at twice the limit rate, then off.
  await click('.stream .chip[value="200"]');
  await until('document.querySelector(\'.stream .chip[value="200"]\').getAttribute("aria-pressed")==="true"',5000);
  await sleep(3000);
  await click('.stream .chip[value="0"]');
  await until('document.querySelector(\'.stream .chip[value="0"]\').getAttribute("aria-pressed")==="true"',5000);
  const streamed=await allTallies();
  assert.notDeepEqual(streamed,edge,'the stream sent nothing');
  await screenshot('throttle-stream-desktop.png');

  // Settings: 5 per 2 s; everything starts over.
  await evaluate('document.querySelector("select[name=limit]").value="5"; document.querySelector("select[name=window]").value="2"');
  await click('form[action="/config"] button:not([formaction])');
  await until(`document.getElementById("rule").innerText==="5 requests per 2s" && ${tally('fixed')}==="0 allowed · 0 denied"`);
  await click('form[action="/send"] input[value=burst] ~ button');
  await until(`${tally('fixed')}==="5 allowed · 0 denied"`);

  // A reload keeps the session.
  await go(base+'/',live);
  assert(await has('5 requests per 2s'),'the session was lost on reload');
  await noOverflow('page after reload');

  // The site's project page links to the demo.
  if (!process.env.SKIP_SITE) {
    await go(siteURL+'/projects/throttle');
    assert(await evaluate(`[...document.querySelectorAll("a")].some(a=>a.href.startsWith(${JSON.stringify(base)}))`),'site does not link the demo');
  }

  assert.deepEqual(errors,[],'browser errors');
  console.log('PASS: throttle demo in the browser (400 px and desktop, burst, window edge, stream, settings, no errors)');
} finally {
  try { ws?.close(); } catch {}
  browser.kill();
}
