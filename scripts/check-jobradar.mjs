// Browser check of the jobradar demo (local stack, edge on :8083) with
// Chrome's DevTools protocol and Node's stdlib only: no overflow at 400 px,
// no console or CSP errors, the htmx search works, no write controls, and
// the tailored job shows its changes, PDF and cover letter. Screenshots go
// to .artifacts/.
import {spawn} from 'node:child_process';
import {mkdtemp, readFile, writeFile, mkdir} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import assert from 'node:assert/strict';

const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
const profile = await mkdtemp(join(tmpdir(), 'showcase-jobradar-'));
const chrome = process.env.CHROME_BIN || 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const browser = spawn(chrome, ['--headless=new','--disable-gpu','--disable-background-networking','--no-first-run','--no-default-browser-check','--remote-debugging-port=0',`--user-data-dir=${profile}`], {windowsHide:true,stdio:'ignore'});
const base = process.env.JOBRADAR_URL || 'http://localhost:8083';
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
  const pending=new Map(), requests=[], errors=[];
  ws.addEventListener('message',event=>{
    const msg=JSON.parse(event.data);
    if(msg.id){const item=pending.get(msg.id);if(item){pending.delete(msg.id);msg.error?item.reject(new Error(JSON.stringify(msg.error))):item.resolve(msg.result);}}
    if(msg.method==='Network.requestWillBeSent') requests.push(msg.params.request.url);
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
    const end=Date.now()+timeout;while(Date.now()<end){if(await evaluate(expression))return;await sleep(150);}throw new Error(`Timed out: ${expression}`);
  };
  const width=async w=>send('Emulation.setDeviceMetricsOverride',{width:w,height:900,deviceScaleFactor:1,mobile:false});
  const go=async(url,ready='typeof htmx!=="undefined"')=>{await send('Page.navigate',{url});await until(`document.readyState==="complete" && ${ready}`);};
  const noOverflow=async what=>assert(await evaluate('document.documentElement.scrollWidth<=document.documentElement.clientWidth'),`${what} overflows`);
  const screenshot=async name=>{
    const metrics=await send('Page.getLayoutMetrics');
    const shot=await send('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width:metrics.cssContentSize.width,height:metrics.cssContentSize.height,scale:1}});
    await writeFile(join('.artifacts',name),Buffer.from(shot.data,'base64'));
  };
  await mkdir('.artifacts',{recursive:true});
  await send('Page.enable');await send('Runtime.enable');await send('Network.enable');await send('Log.enable');

  // List at phone width.
  await width(400);
  await go(base+'/');
  assert(await evaluate('document.querySelector(".notice")?.textContent.includes("Read-only demo")'),'no demo notice');
  assert(await evaluate(`[...document.querySelectorAll(".notice a")].some(a=>a.href.startsWith(${JSON.stringify(siteURL)}))`),'notice does not link back to the lab');
  assert.equal(await evaluate('document.querySelectorAll("select.status, form[method=post]:not([action^=\\"https://www.overleaf.com\\"])").length'),0,'write controls on the list');
  assert(await evaluate('document.querySelectorAll(".jobs tbody tr").length')>=8,'too few applicable jobs listed');
  assert(await evaluate('document.querySelectorAll(".status-badge").length')>0,'no status badges');
  await noOverflow('list at 400px');
  await screenshot('jobradar-list-400.png');

  // htmx search narrows the list without a reload.
  const before=requests.length;
  await evaluate('(()=>{const q=document.querySelector("#q");q.value="Parcelwise";q.dispatchEvent(new Event("input",{bubbles:true}));})()');
  await until('document.querySelectorAll(".jobs tbody tr").length===1');
  assert(requests.slice(before).some(u=>u.includes('q=Parcelwise')),'search did not go through htmx');

  // Tailored job.
  const tailored=await evaluate('[...document.querySelectorAll(".notice a")].find(a=>a.href.includes("#tailor")).href');
  await go(tailored);
  for (const text of ['What changed','Cover letter (draft)','Download PDF','Fit with your CV','Can I apply from Türkiye?']) {
    assert(await evaluate(`document.body.innerText.includes(${JSON.stringify(text)})`),`tailored page lacks ${text}`);
  }
  assert.equal(await evaluate('document.querySelectorAll("form.notes, .status-buttons, [hx-post]").length'),0,'write controls on the job page');
  await noOverflow('tailored job at 400px');
  await screenshot('jobradar-job-400.png');
  const pdf=await evaluate('fetch(document.querySelector("a[href$=\\"cv.pdf\\"]").href).then(async r=>r.status+" "+r.headers.get("content-type"))');
  assert.equal(pdf,'200 application/pdf');

  // Desktop.
  await width(1200);
  await go(base+'/');
  await noOverflow('list at 1200px');
  await screenshot('jobradar-list-desktop.png');
  await go(tailored);
  await screenshot('jobradar-job-desktop.png');

  // The site's card links to the demo.
  await go(siteURL+'/projects/jobradar','true');
  assert(await evaluate(`[...document.querySelectorAll("a")].some(a=>a.href.startsWith(${JSON.stringify(base)}))`),'site does not link the demo');

  assert.deepEqual(errors,[],'browser errors');
  console.log('PASS: jobradar demo in the browser (400 px and desktop, htmx search, tailored job, PDF, no errors)');
} finally {
  try { ws?.close(); } catch {}
  browser.kill();
}
