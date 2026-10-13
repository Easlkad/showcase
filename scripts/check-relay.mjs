// Browser check of the relay demo (local stack, edge on :8084) with
// Chrome's DevTools protocol and Node's stdlib only: no overflow at 400 px
// and on desktop, no console or CSP errors, no endpoint or secret controls,
// one event reaches all five receivers with the expected outcomes, the
// idempotent repeat returns the same event and a dead delivery can be
// resent. Screenshots go to .artifacts/.
import {spawn} from 'node:child_process';
import {mkdtemp, readFile, writeFile, mkdir} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import assert from 'node:assert/strict';

const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
const profile = await mkdtemp(join(tmpdir(), 'showcase-relay-'));
const chrome = process.env.CHROME_BIN || 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const browser = spawn(chrome, ['--headless=new','--disable-gpu','--disable-background-networking','--no-first-run','--no-default-browser-check','--remote-debugging-port=0',`--user-data-dir=${profile}`], {windowsHide:true,stdio:'ignore'});
const base = process.env.RELAY_URL || 'http://localhost:8084';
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
    const end=Date.now()+timeout;while(Date.now()<end){if(await evaluate(expression))return;await sleep(200);}throw new Error(`Timed out: ${expression}`);
  };
  const width=async w=>send('Emulation.setDeviceMetricsOverride',{width:w,height:900,deviceScaleFactor:1,mobile:false});
  const go=async(url,ready='typeof htmx!=="undefined"')=>{await send('Page.navigate',{url});await until(`document.readyState==="complete" && ${ready}`);};
  const noOverflow=async what=>assert(await evaluate('document.documentElement.scrollWidth<=document.documentElement.clientWidth'),`${what} overflows`);
  const screenshot=async name=>{
    const metrics=await send('Page.getLayoutMetrics');
    const shot=await send('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width:metrics.cssContentSize.width,height:metrics.cssContentSize.height,scale:1}});
    await writeFile(join('.artifacts',name),Buffer.from(shot.data,'base64'));
  };
  const has=async text=>evaluate(`document.body.innerText.includes(${JSON.stringify(text)})`);
  // lane returns an expression for the event page card of one receiver.
  const lane=name=>`[...document.querySelectorAll("article.lane")].find(a=>a.querySelector("h2").innerText.startsWith(${JSON.stringify(name)}))`;
  const laneState=name=>`${lane(name)}?.querySelector("header .badge").innerText`;
  await mkdir('.artifacts',{recursive:true});
  await send('Page.enable');await send('Runtime.enable');await send('Log.enable');

  // Home at phone width: fixed receivers, no endpoint or secret controls.
  await width(400);
  await go(base+'/');
  assert(await has('Webhook delivery you can watch fail'),'no demo intro');
  for (const name of ['Healthy','Flaky','Slow','Outage','Wrong secret']) assert(await has(name),`receiver ${name} missing`);
  assert.equal(await evaluate('document.querySelectorAll("form[action^=\\"/endpoints\\"], input[name=url], textarea").length'),0,'endpoint or payload controls in the demo');
  assert(!(await evaluate('document.body.innerHTML.includes("whsec_")')),'a secret is shown');
  assert(await evaluate(`[...document.querySelectorAll("a")].some(a=>a.href.startsWith(${JSON.stringify(siteURL)}))`),'no link back to the lab');
  await noOverflow('home at 400px');
  await screenshot('relay-home-400.png');

  // One event, five deliveries.
  await evaluate('document.querySelector("form.send button").click()');
  await until('location.pathname.startsWith("/events/evt_") && document.querySelectorAll("article.lane").length===5');
  assert.equal(await evaluate('location.search'),'','the one-time notice stayed in the URL');
  assert(await has('to 5 endpoints'),'no publish notice');
  const eventURL=await evaluate('location.href');
  await until(`${laneState('Healthy')}==="succeeded"`,10000);
  await until(`${laneState('Wrong secret')}==="dead"`,10000);
  await screenshot('relay-event-live-400.png');
  await until(`${laneState('Outage')}==="succeeded" && ${laneState('Slow')}==="succeeded"`,40000);
  await until('!document.querySelector("#live[hx-get]")',60000);
  assert(await evaluate(`${laneState('Flaky')}==="succeeded" || ${laneState('Flaky')}==="dead"`),'flaky did not finish');
  const laneText=name=>evaluate(`${lane(name)}.innerText`);
  assert.match(await laneText('Slow'),/timeout after 3/,'slow lane shows no timeout');
  assert.match(await laneText('Slow'),/duplicate/,'slow lane shows no duplicate');
  assert.match(await laneText('Outage'),/HTTP 503[\s\S]*HTTP 200/,'outage lane does not recover');
  assert.match(await laneText('Wrong secret'),/HTTP 401/,'wrong secret lane is not rejected');
  await noOverflow('event at 400px');
  await screenshot('relay-event-400.png');

  // Desktop.
  await width(1200);
  await go(eventURL);
  await noOverflow('event at 1200px');
  await screenshot('relay-event-desktop.png');

  // Repeating the request with its idempotency key returns the same event.
  await evaluate('document.querySelector("form.again button").click()');
  await until(`document.body.innerText.includes("idempotency key matched")`);
  assert.equal(await evaluate('location.href'),eventURL,'the repeat landed somewhere else');

  // A dead delivery can be resent; the wrong secret makes it fail again.
  await go(await evaluate(`${lane('Wrong secret')}.querySelector("a[href^=\\"/deliveries/\\"]").href`));
  await evaluate('[...document.querySelectorAll("button")].find(b=>b.innerText==="Resend").click()');
  await until('document.body.innerText.includes("fresh retry budget")');
  await until('document.body.innerText.includes("Manual resend") && document.querySelectorAll(".timeline li[data-outcome=dead]").length===2',15000);
  await screenshot('relay-delivery-desktop.png');

  await go(base+'/');
  await noOverflow('home at 1200px');
  await screenshot('relay-home-desktop.png');

  // The site's card links to the demo.
  await go(siteURL+'/projects/relay','true');
  assert(await evaluate(`[...document.querySelectorAll("a")].some(a=>a.href.startsWith(${JSON.stringify(base)}))`),'site does not link the demo');

  assert.deepEqual(errors,[],'browser errors');
  console.log('PASS: relay demo in the browser (400 px and desktop, five receivers, idempotent repeat, resend, no errors)');
} finally {
  try { ws?.close(); } catch {}
  browser.kill();
}
