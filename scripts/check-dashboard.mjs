// Browser verification using Chrome's DevTools protocol and Node's stdlib only.
import {spawn} from 'node:child_process';
import {mkdtemp, readFile, writeFile, mkdir} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import assert from 'node:assert/strict';

const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
const profile = await mkdtemp(join(tmpdir(), 'showcase-dashboard-'));
const chrome = process.env.CHROME_BIN || 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const browser = spawn(chrome, ['--headless=new','--disable-gpu','--disable-background-networking','--no-first-run','--no-default-browser-check','--remote-debugging-port=0',`--user-data-dir=${profile}`], {windowsHide:true,stdio:'ignore'});
const base = process.env.DASHBOARD_URL || 'http://localhost:8082';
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
  const screenshot=async name=>{
    const metrics=await send('Page.getLayoutMetrics');
    const shot=await send('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width:metrics.cssContentSize.width,height:metrics.cssContentSize.height,scale:1}});
    await writeFile(join('.artifacts',name),Buffer.from(shot.data,'base64'));
  };
  await mkdir('.artifacts',{recursive:true});
  await send('Page.enable');await send('Runtime.enable');await send('Network.enable');await send('Log.enable');
  await send('Emulation.setDeviceMetricsOverride',{width:400,height:900,deviceScaleFactor:1,mobile:false});
  await send('Page.navigate',{url:base});
  await until('document.querySelectorAll(".queue-count").length===5 && typeof htmx!=="undefined"');
  assert(await evaluate('document.documentElement.scrollWidth<=document.documentElement.clientWidth'),'400px page overflow');
  assert.equal(await evaluate('document.querySelectorAll(".worker-card").length'),2);
  assert(await evaluate('document.querySelectorAll(".jobs-table tbody tr").length<=15'));
  assert(await evaluate('parseFloat(getComputedStyle(document.querySelector("button")).borderRadius)>0'),'unstyled browser button');
  const before=requests.filter(url=>url.endsWith('/live')).length;
  await sleep(4700);
  assert(requests.filter(url=>url.endsWith('/live')).length>=before+2,'htmx did not poll every two seconds');
  // Record process crash, worker return and all six timeline events in the UI.
  await until('!document.querySelector("button").disabled',45000);
  await evaluate('document.querySelector("button").click()');
  await until('document.querySelector(".crash-history") && document.querySelector("[data-worker=demo-1] .badge").textContent==="crashed"');
  await screenshot('conveyor-crashed-400.png');
  await until('document.querySelectorAll(".timeline .done").length===6',45000);
  assert(await evaluate('document.querySelector("[data-worker=demo-1] .worker-returned")!==null'),'worker return not shown');
  assert(await evaluate('document.querySelector("[data-worker=impact-1] .badge").textContent==="running"'),'impact worker was affected');
  assert(await evaluate('document.documentElement.scrollWidth<=400'),'timeline overflows on mobile');
  assert.equal(await evaluate('document.querySelectorAll(".timeline time").length'),6);
  await screenshot('conveyor-recovered-400.png');
  const detail=await evaluate('document.querySelector(".crash-history h2 a").getAttribute("href")');
  await send('Page.navigate',{url:base+detail});
  await until('document.querySelector(".job-detail")!==null');
  assert(await evaluate('document.documentElement.scrollWidth<=400'),'detail page overflows on mobile');
  await sleep(2500);
  assert(await evaluate('document.querySelector(".job-detail")!==null'),'job detail lost after htmx poll');
  assert(requests.some(url=>url.endsWith(detail+'/live')),'job detail did not poll its own fragment');
  await screenshot('conveyor-detail-400.png');
  await send('Page.navigate',{url:base});
  await until('document.querySelector("#live")!==null');
  await send('Emulation.setDeviceMetricsOverride',{width:1100,height:900,deviceScaleFactor:1,mobile:false});
  await screenshot('conveyor-desktop.png');
  // Disable scripts through DevTools: noscript meta refresh must take over.
  await send('Emulation.setScriptExecutionDisabled',{value:true});
  const pageLoadsBefore=requests.filter(url=>url===base+'/').length;
  await send('Page.navigate',{url:base+'/'});
  await sleep(5300);
  assert(requests.filter(url=>url===base+'/').length>=pageLoadsBefore+2,'noscript meta refresh did not reload');
  assert.deepEqual(errors,[],'browser errors');
  console.log('PASS: 400px overflow, shared styled controls, 2s htmx polling, real crash/recovery timeline, impact worker isolation, noscript refresh');
  await send('Browser.close').catch(()=>{});
} finally {
  ws?.close();
  browser.kill();
}
