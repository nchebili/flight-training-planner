import assert from "node:assert/strict";
import {execFileSync, spawn} from "node:child_process";
import {mkdtemp, readFile, rm} from "node:fs/promises";
import {createServer} from "node:net";
import {tmpdir} from "node:os";
import {join} from "node:path";
import {once} from "node:events";
import test from "node:test";
import {JSDOM} from "jsdom";

// Exercise the actual shipped client script against a temporary Go server.
// A DOM emulator verifies form handling and rendered text, not visual layout.
async function waitFor(predicate, description) {
  const deadline = Date.now() + 8000;
  do {
    if (await predicate()) return;
    await new Promise(resolve => setTimeout(resolve, 30));
  } while (Date.now() < deadline);
  assert.fail("Timed out: " + description);
}

async function freePort() {
  const socket = createServer();
  socket.listen(0, "127.0.0.1");
  await once(socket,"listening");
  const port = socket.address().port;
  await new Promise(resolve=>socket.close(resolve));
  return port;
}

test("dashboard edits topics, replans, and preserves actual progress", {timeout:120000}, async t=>{
  const dir=await mkdtemp(join(tmpdir(),"flight-planner-test-"));
  t.after(()=>rm(dir,{recursive:true,force:true}));
  const binary=join(dir,process.platform==="win32"?"planner.exe":"planner");
  execFileSync("go",["build","-o",binary,"./cmd/server"],{stdio:"inherit",timeout:90000});
  const base="http://127.0.0.1:"+await freePort();
  const server=spawn(binary,[],{
    env:{...process.env,PLANNER_STATE:join(dir,"planner.json"),PLANNER_ADDR:base.slice(7),PLANNER_TEMPORAL:"0"},
    stdio:"ignore"
  });
  t.after(async()=>{
    if(server.exitCode===null && server.signalCode===null){server.kill();await once(server,"exit");}
  });
  await waitFor(async()=>{try{return (await fetch(base+"/health")).ok;}catch{return false;}},"server health");
  const markup=await (await fetch(base+"/")).text();
  const source=await (await fetch(base+"/assets/app.js")).text();
  const dom=new JSDOM(markup,{url:base,runScripts:"outside-only"});
  t.after(()=>dom.window.close());
  const {window}=dom;
  window.fetch=(path,options)=>fetch(new URL(path,base),options);
  window.confirm=()=>true;
  window.eval(source);
  const $=id=>window.document.getElementById(id);
  const submit=id=>$(id).dispatchEvent(new window.Event("submit",{bubbles:true,cancelable:true}));
  const state=async()=>await (await fetch(base+"/api/state")).json();
  await waitFor(()=>$("progress").textContent==="0%","initial dashboard");

  // Add a topic through its form, without bypassing the browser client.
  $("title").value="Navigation basics";
  $("estimate").value="90";
  submit("topic-form");
  await waitFor(()=>$("status").textContent==="Topic saved.","topic save");
  const topic=(await state()).topics[0];
  assert.equal(topic.title,"Navigation basics");
  assert.match($("topics").textContent,/Navigation basics/);
  // The API accepts study availability in planner timezone.
  $("timezone").value="America/New_York";
  submit("settings-form");
  await waitFor(()=>$("status").textContent.startsWith("Availability updated."),"save timezone");
  assert.equal((await state()).preferences.timezone,"America/New_York");
  assert.match($("zone").textContent,/America\/New_York/);

  // Move an actual upcoming session through the DOM and service endpoint.
  await waitFor(()=>$("sessions").querySelector("button"),"scheduled session");
  const before=await (await fetch(base+"/api/plan")).json();
  $("sessions").querySelector("button").click();
  await waitFor(()=>$("status").textContent.startsWith("Study block moved"),"move study block");
  const deferred=(await state()).deferrals;
  assert.equal(deferred[0].sessionId,before.sessions[0].id);
  assert.equal($("deferred-detail").hidden,false);
  assert.equal($("deferred-count").textContent,"1");
  $("deferred").querySelector("button").click();
  await waitFor(()=>$("status").textContent.startsWith("Study time restored"),"restore moved study block");
  assert.equal($("deferred-detail").hidden,true);
  assert.equal((await state()).deferrals?.length || 0,0);

  // Log time and ensure rendered progress and persistence reflect it.
  $("log-topic").value=topic.id;
  $("log-minutes").value="30";
  submit("log-form");
  await waitFor(()=>$("status").textContent==="Study time logged.","study log");
  assert.equal($("progress").textContent,"33%");
  assert.equal((await state()).log[0].minutes,30);

  // Import an example calendar through the same API used by the file form.
  // jsdom's File has no text() on some versions, so use a text fixture.
  const day=new Date(Date.now()+86400000).toISOString().slice(0,10).replaceAll("-","");
  Object.defineProperty($("ics"),"files",{configurable:true,value:[{
    size:150,text:async()=>`BEGIN:VCALENDAR\r\nVERSION:2.0\r\nPRODID:-//Test//EN\r\nBEGIN:VEVENT\r\nUID:work\r\nDTSTAMP:20261224T120000Z\r\nDTSTART:${day}T170000Z\r\nDTEND:${day}T190000Z\r\nSUMMARY:Private calendar title\r\nEND:VEVENT\r\nEND:VCALENDAR\r\n`
  }]});
  submit("ics-form");
  await waitFor(()=>$("status").textContent==="Calendar busy times imported.","calendar import");
  const imported=await state();
  assert.equal(imported.log[0].minutes,30);
  assert.equal(imported.busy[0].source,"ics-import");
  assert.ok(!JSON.stringify(imported).includes("Private calendar title"));

  // Check that reload initializes from the persisted state instead of zero.
  const second=new JSDOM(markup,{url:base,runScripts:"outside-only"});
  t.after(()=>second.window.close());
  second.window.fetch=(path, options)=>fetch(new URL(path,base),options);
  second.window.eval(source);
  await waitFor(()=>second.window.document.getElementById("progress").textContent==="33%","dashboard reload");
  assert.match(await readFile(join(dir,"planner.json"),"utf8"),/Navigation basics/);

  // Two tabs editing the same topic: refreshing shouldn't make an old
  // unsaved draft eligible to overwrite the newly saved title.
  const secondDoc=second.window.document;
  $("topics").querySelector("button").click();
  $("title").value="My outdated draft";
  secondDoc.getElementById("topics").querySelector("button").click();
  await Promise.resolve();
  secondDoc.getElementById("title").value="Updated by other tab";
  secondDoc.getElementById("topic-form").dispatchEvent(new second.window.Event("submit",{bubbles:true,cancelable:true}));
  await waitFor(()=>secondDoc.getElementById("status").textContent==="Topic saved.","second tab save");
  $("refresh").click();
  await waitFor(()=>$("status").textContent==="Plan refreshed.","refresh during edit");
  assert.equal($("title").value,"My outdated draft");
  submit("topic-form");
  await waitFor(()=>$("status").textContent.includes("changed or was removed"),"stale topic draft rejected");
  assert.equal((await state()).topics[0].title,"Updated by other tab");
  $("cancel-edit").click();
  $("topics").querySelector("button").click();
  await Promise.resolve();
  $("title").value="Reviewed updated topic";
  submit("topic-form");
  await waitFor(()=>$("status").textContent==="Topic saved.","edit after reopening");
  assert.equal((await state()).topics[0].title,"Reviewed updated topic");
  assert.equal((await state()).log[0].minutes,30);
});
