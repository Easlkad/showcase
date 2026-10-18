// Browser check of the quorum demo (local stack, edge on :8086) with
// Chrome's DevTools protocol and Node's stdlib only: no overflow at 400 px
// and on desktop, no console or CSP errors, messages animate between the
// nodes, a write reaches every replica and reads back, killing the leader
// elects another and the killed node comes back and catches up, and cutting
// a node off drops its messages until it heals. Screenshots go to
// .artifacts/. SKIP_SITE=1 skips the showcase site link check.
import {spawn} from 'node:child_process';
import {mkdtemp, readFile, writeFile, mkdir} from 'node:fs/promises';
import {tmpdir} from 'node:os';
import {join} from 'node:path';
import assert from 'node:assert/strict';

const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
const profile = await mkdtemp(join(tmpdir(), 'showcase-quorum-'));
const chrome = process.env.CHROME_BIN || 'C:/Program Files/Google/Chrome/Application/chrome.exe';
const browser = spawn(chrome, ['--headless=new','--disable-gpu','--disable-background-networking','--no-first-run','--no-default-browser-check','--remote-debugging-port=0',`--user-data-dir=${profile}`], {windowsHide:true,stdio:'ignore'});
const base = process.env.QUORUM_URL || 'http://localhost:8086';
const siteURL = process.env.SITE_URL || 'http://localhost:8080';
const out = process.env.ARTIFACTS || '.artifacts';
let ws;
try {
  await mkdir(out, {recursive:true});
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
  await send('Runtime.enable'); await send('Log.enable'); await send('Page.enable');
  const evaluate=async expression=>{
    const result=await send('Runtime.evaluate',{expression,returnByValue:true,awaitPromise:true});
    if(result.exceptionDetails) throw new Error(JSON.stringify(result.exceptionDetails));
    return result.result.value;
  };
  const until=async(expression,timeout=15000)=>{
    const end=Date.now()+timeout;while(Date.now()<end){if(await evaluate(expression))return;await sleep(150);}
    throw new Error(`Timed out: ${expression}\n${await evaluate('document.querySelector("#events").innerText')}`);
  };
  const width=async w=>send('Emulation.setDeviceMetricsOverride',{width:w,height:900,deviceScaleFactor:1,mobile:false});
  const go=async(url,ready='true')=>{await send('Page.navigate',{url});await until(`document.readyState==="complete" && ${ready}`);};
  const noOverflow=async what=>assert(await evaluate('document.documentElement.scrollWidth<=document.documentElement.clientWidth'),`${what} overflows`);
  const screenshot=async name=>{
    const metrics=await send('Page.getLayoutMetrics');
    const shot=await send('Page.captureScreenshot',{format:'png',captureBeyondViewport:true,clip:{x:0,y:0,width:metrics.cssContentSize.width,height:metrics.cssContentSize.height,scale:1}});
    await writeFile(join(out,name),Buffer.from(shot.data,'base64'));
  };
  const click=async sel=>evaluate(`document.querySelector(${JSON.stringify(sel)}).click()`);
  const leader='(document.querySelector(\'.vertex[data-role="leader"]\')||{dataset:{}}).dataset.node';
  const stable=`${leader} && [...document.querySelectorAll('.vertex')].every(v=>v.dataset.role==="leader"||v.dataset.role==="follower")`;
  const cell=(node,key)=>`document.querySelector('.node[data-node="${node}"] tr[data-key="${key}"] td').innerText`;

  // Mobile first: a leader, followers, no overflow.
  await width(400);
  await go(base+'/', stable);
  await until('document.querySelectorAll(".flight").length>0', 5000);
  await noOverflow('page at 400px');
  await screenshot('quorum-400.png');

  await width(1200);
  await sleep(600);
  await noOverflow('page at 1200px');
  await screenshot('quorum-desktop.png');

  // A write reaches every replica; a read returns it.
  const value='blue '+Date.now()%100000;
  await evaluate(`document.querySelector('#kv select').value="apple"; document.querySelector('#kv input').value=${JSON.stringify(value)}`);
  await click('#kv button:not([formaction])');
  await until(`document.getElementById("result").innerText.includes("committed")`);
  for (const n of [1,2,3]) await until(`${cell(n,'apple')}===${JSON.stringify(value)}`, 5000);
  await click('#kv button[formaction="/read"]');
  await until(`document.getElementById("result").innerText.includes('apple = "${value}"')`);

  // Bad input is refused before and after the browser.
  const bad=(await fetch(base+"/write",{method:"POST",headers:{Accept:"application/json","Content-Type":"application/x-www-form-urlencoded"},body:"key=apple&value=%3Cb%3E"})).status;
  assert.equal(bad,400,'an invalid value was accepted');

  // Kill the leader: another takes over, the dead one returns and catches up.
  const old=await evaluate(leader);
  const killedAt=await evaluate('document.querySelector("#events").children.length');
  await click(`.node[data-node="${old}"] form[action="/kill"] button`);
  await until(`document.getElementById("notice").innerText.includes("killed")`);
  await until(`document.querySelector('.vertex[data-node="${old}"]').dataset.role==="down"`, 5000);
  await until(`${leader} && ${leader}!=="${old}"`, 10000);
  assert(await evaluate('[...document.querySelectorAll("[data-chaos]")].every(b=>b.disabled)'),'chaos buttons not resting after a kill');
  assert(await evaluate('!document.getElementById("cooldown").hidden'),'cooldown not shown');
  await until(`document.querySelector('.node[data-node="${old}"] [data-field=process]').innerText.includes("restarts it in")`, 3000);
  await screenshot('quorum-killed.png');
  await until(`document.querySelector("#events").innerText.includes("node ${old} follows node")`, 25000);
  for (const n of [1,2,3]) await until(`${cell(n,'apple')}===${JSON.stringify(value)}`, 5000);
  await screenshot('quorum-recovered.png');

  // Cut a follower off once the buttons are back: its messages drop.
  await until('[...document.querySelectorAll("[data-chaos]")].every(b=>!b.disabled)', 35000);
  const lead=await evaluate(leader);
  const victim=[1,2,3].map(String).find(n=>n!==lead);
  await click(`.node[data-node="${victim}"] form[action="/isolate"] button`);
  await until(`document.querySelector('.vertex[data-node="${victim}"]').dataset.role==="cut off"`, 5000);
  await until('document.querySelectorAll(".flight.dropped").length>0', 5000);
  await screenshot('quorum-cut.png');
  await until(`document.querySelector("#events").innerText.includes("node ${victim} can reach its peers again")`, 25000);

  // The site's project page links to the demo.
  if (!process.env.SKIP_SITE) {
    await go(siteURL+'/projects/quorum');
    assert(await evaluate(`[...document.querySelectorAll("a")].some(a=>a.href.startsWith(${JSON.stringify(base)}))`),'site does not link the demo');
  }

  assert.deepEqual(errors,[],'browser errors');
  console.log('PASS: quorum demo in the browser (400 px and desktop, write/read, kill the leader, cut off, no errors)');
} finally {
  try { ws?.close(); } catch {}
  browser.kill();
}
