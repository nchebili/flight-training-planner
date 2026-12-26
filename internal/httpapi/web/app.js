"use strict";

const $ = id => document.getElementById(id);
const el = (tag, text, cls) => {
  const node = document.createElement(tag);
  if (text != null) node.textContent = text;
  if (cls) node.className = cls;
  return node;
};
const btn = (text, action, cls = "secondary") => {
  const button = el("button", text, cls);
  button.type = "button";
  button.addEventListener("click", () => perform(action));
  return button;
};
let state, plan, etag, editing, originalTopic, working = false;
const days = ["Sun", "Mon", "Tue", "Wed", "Thu", "Fri", "Sat"];
const prefs = ["dailyMaxMinutes", "blockMinutes", "minBlockMinutes", "bufferMinutes", "horizonDays"];
const minutes = (start, end) => Math.round((new Date(end) - new Date(start)) / 60000);
function duration(n) {
  return n >= 60 ? Math.floor(n / 60) + "h " + (n % 60 ? n % 60 + "m" : "") : n + "m";
}
function format(date, options) {
  return new Intl.DateTimeFormat(undefined, {...options, timeZone: state.preferences.timezone}).format(new Date(date));
}
function notice(text, error = false) {
  $("status").textContent = text;
  $("status").classList.toggle("error", error);
}
async function api(path, method = "GET", value, headers = {}) {
  const response = await fetch(path, {
    method, headers: {...headers, ...(value === undefined ? {} : {"Content-Type": "application/json"})},
    body: value === undefined ? undefined : JSON.stringify(value), cache: "no-store"
  });
  const result = await response.json();
  if (!response.ok) throw new Error(result.error || "Request failed.");
  return {result, tag: response.headers.get("ETag")};
}
async function load() {
  const current = await api("/api/dashboard");
  state = current.result.state;
  // A valid empty API state may serialize slices as null.
  state.topics ??= [];
  state.log ??= [];
  state.busy ??= [];
  etag = current.tag;
  plan = current.result.plan;
  render();
}
async function perform(action) {
  if (working) return;
  working = true;
  try {
    notice("");
    await action();
  } catch (error) {
    notice(error.message || "Couldn't update planner.", true);
  } finally {
    working = false;
  }
}
async function replace(next, message) {
  await api("/api/state", "PUT", next, {"If-Match": etag});
  await load();
  notice(message);
}
async function post(path, value, message) {
  await api(path, "POST", value);
  await load();
  notice(message);
}
function submit(id, action) {
  $(id).addEventListener("submit", event => {
    event.preventDefault();
    perform(action);
  });
}
function topicTitle(id) {
  return state.topics.find(t => t.id === id)?.title ?? id;
}
function studied(t) {
  return (state.log || []).filter(l => l.topicId === t.id).reduce((sum, l) => sum + l.minutes, 0);
}
function render() {
  const total = state.topics.reduce((sum, t) => sum + t.minutes, 0);
  const done = state.topics.reduce((sum, t) => sum + Math.min(t.minutes, studied(t)), 0);
  const pct = total === 0 ? 0 : Math.round(100 * done / total);
  $("progress").textContent = pct + "%";
  $("meter").value = pct;
  $("remaining").textContent = duration(total - done);
  $("scheduled").textContent = duration(plan.sessions.reduce((sum, s) => sum + minutes(s.start, s.end), 0));
  $("horizon").textContent = "Next " + state.preferences.horizonDays + " days";
  $("zone").textContent = "All times in " + plan.timezone;
  $("sample").hidden = state.topics.length !== 0;
  const list = $("sessions");
  list.replaceChildren();
  let lastDay = "";
  for (const session of plan.sessions) {
    const day = format(session.start, {weekday:"long", month:"short", day:"numeric"});
    if (day !== lastDay) list.append(el("h3", day, "day"));
    lastDay = day;
    const row = el("div", null, "session");
    const info = el("div");
    info.append(el("strong", topicTitle(session.topicId)));
    const timeOptions = {hour:"numeric", minute:"2-digit"};
    const endDay = format(session.end, {weekday:"long", month:"short", day:"numeric"});
    info.append(el("span", format(session.start,timeOptions) + " – " + (day === endDay ? "" : endDay + " ") + format(session.end,timeOptions) + " · " + minutes(session.start,session.end) + " min" + (session.late ? " · after target date" : ""), "meta"));
    const actions = el("div", null, "actions");
    actions.append(btn("Move", async () => {
      const {id, topicId, start, end} = session;
      await post("/api/deferrals", {sessionId:id, topicId, start, end, reason: new Date(start) < new Date() ? "missed" : "reschedule"}, "Study block moved; the remaining work has been replanned.");
    }));
    row.append(info, actions);
    list.append(row);
  }
  renderDeferrals();
  if (!plan.sessions.length) list.append(el("p", state.topics.length ? "No study sessions fit the current availability." : "Add your first study topic to get started.", "empty"));
  $("backlog-count").textContent = plan.unscheduled.length;
  $("backlog").replaceChildren(...plan.unscheduled.map(t => el("p", topicTitle(t.topicId) + " · " + duration(t.minutes) + " — " + t.reason)));
  if (!plan.unscheduled.length) $("backlog").append(el("p", "Nothing waiting for time."));
  renderTopics();
  renderSettings();
  renderBusy();
}
function renderDeferrals() {
  const upcoming = (state.deferrals || []).filter(d => new Date(d.end) > new Date(plan.generatedAt));
  $("deferred-count").textContent = upcoming.length;
  $("deferred-detail").hidden = !upcoming.length;
  const list = $("deferred");
  list.replaceChildren();
  const options = {weekday:"short", month:"short", day:"numeric", hour:"numeric", minute:"2-digit"};
  for (const d of upcoming) {
    const item = el("div", null, "item"), info = el("div");
    info.append(el("strong", topicTitle(d.topicId)), el("span", format(d.start, options) + " – " + format(d.end, options), "meta"));
    item.append(info, btn("Restore time", async () => {
      await api("/api/deferrals/" + encodeURIComponent(d.sessionId), "DELETE");
      await load();
      notice("Study time restored; the plan has been recalculated.");
    }));
    list.append(item);
  }
}
function renderTopics() {
  const list = $("topics");
  list.replaceChildren();
  for (const topic of state.topics) {
    const item = el("div", null, "item"), info = el("div");
    const count = Math.min(topic.minutes, studied(topic));
    info.append(el("strong", topic.title), el("span", duration(count) + " / " + duration(topic.minutes) + (topic.targetDate ? " · due " + topic.targetDate : ""), "meta"));
    const bar = el("progress");
    bar.max = topic.minutes; bar.value = count; bar.setAttribute("aria-label", topic.title + " progress");
    info.append(bar);
    const actions = el("div",null,"actions");
    actions.append(btn("Edit", () => beginEdit(topic)));
    const referenced = (state.log || []).some(l => l.topicId === topic.id) ||
      (state.deferrals || []).some(l => l.topicId === topic.id) ||
      state.topics.some(t => (t.prerequisites || []).includes(topic.id));
    if (!referenced) actions.append(btn("Remove", async () => {
      if (!confirm("Remove this topic?")) return;
      await replace({...state, topics: state.topics.filter(t => t.id !== topic.id)}, "Topic removed.");
      if (editing === topic.id) resetTopic();
    }, "secondary danger"));
    item.append(info,actions); list.append(item);
  }
  if (!state.topics.length) list.append(el("p", "No topics yet.", "empty"));
  const selected = $("log-topic").value;
  $("log-topic").replaceChildren(...state.topics.map(t => new Option(t.title,t.id)));
  if (state.topics.some(t => t.id === selected)) $("log-topic").value=selected;
  $("log-form").hidden = !state.topics.length;
  const priorSelection = [...$("prereqs").selectedOptions].map(o=>o.value);
  $("prereqs").replaceChildren(...state.topics.filter(t => t.id !== editing).map(t => new Option(t.title,t.id,false,priorSelection.includes(t.id))));
}
function beginEdit(topic) {
  editing = topic.id;
  originalTopic = JSON.stringify(topic);
  $("topic-heading").textContent = "Edit topic";
  $("title").value=topic.title; $("estimate").value=topic.minutes; $("priority").value=topic.priority;
  $("target").value=topic.targetDate || "";
  $("prereqs").replaceChildren(...state.topics.filter(t => t.id !== topic.id).map(t=>new Option(t.title,t.id,false,(topic.prerequisites || []).includes(t.id))));
  $("cancel-edit").hidden=false;
  $("title").focus();
}
function resetTopic() {
  editing=undefined; originalTopic=undefined; $("topic-form").reset();
  $("topic-heading").textContent="Add a topic"; $("cancel-edit").hidden=true;
  renderTopics();
}
function asTime(n) {
  if (n === 1440) return "24:00";
  return String(Math.floor(n/60)).padStart(2,"0")+":"+String(n%60).padStart(2,"0");
}
function fromTime(time) {
  if (!/^(?:[01]\d|2[0-3]):[0-5]\d$|^24:00$/.test(time)) throw new Error("Enter study times in 24-hour HH:MM format.");
  const [h,m] = time.split(":").map(Number);
  return h*60+m;
}
function addWindow(w={weekday:1,startMinute:1080,endMinute:1200}) {
  const row=el("div",null,"window");
  const day=el("select"); day.setAttribute("aria-label","Weekday");
  day.replaceChildren(...days.map((label,i)=>new Option(label,i,false,i===w.weekday)));
  const start=el("input"),end=el("input");
  for (const [input,label,value] of [[start,"Study start",w.startMinute],[end,"Study end",w.endMinute]]) {
    input.required=true;input.placeholder="HH:MM"; input.setAttribute("aria-label",label); input.value=asTime(value);
  }
  const remove = btn("×",()=>row.remove());
  remove.setAttribute("aria-label","Remove study window");
  row.append(day,start,end,remove);
  $("windows").append(row);
}
function renderSettings() {
  const p=state.preferences;
  $("timezone").value=p.timezone;
  for(const key of prefs) $(key).value=p[key];
  $("windows").replaceChildren();
  for(const w of p.windows || []) addWindow(w);
}
function renderBusy() {
  $("device-zone").textContent="Manual dates are entered in your device timezone: " + Intl.DateTimeFormat().resolvedOptions().timeZone + ".";
  const list=$("busy"); list.replaceChildren();
  for (const [i,b] of (state.busy || []).entries()) {
    if(new Date(b.end)<new Date()) continue;
    const item=el("div",null,"item");
    const info=el("div");
    info.append(el("strong",b.source || "Busy"),el("small",format(b.start,{month:"short",day:"numeric",hour:"numeric",minute:"2-digit"})+" – "+format(b.end,{month:"short",day:"numeric",hour:"numeric",minute:"2-digit"})));
    item.append(info);
    if(!b.source || b.source==="manual") item.append(btn("Remove",()=>replace({...state,busy:state.busy.filter((_,index)=>index!==i)},"Busy interval removed.")));
    list.append(item);
  }
  if(!list.children.length) list.append(el("p","No current busy intervals.","empty"));
}
$("refresh").addEventListener("click",()=>perform(async()=>{await load();notice("Plan refreshed.");}));
$("cancel-edit").addEventListener("click",()=>resetTopic());
$("add-window").addEventListener("click",()=>addWindow());
$("sample").addEventListener("click",()=>perform(async()=>{
  if(state.topics.length) return;
  await replace({...state,topics:[
    {id:crypto.randomUUID(),title:"Weather theory",minutes:120,priority:2},
    {id:crypto.randomUUID(),title:"Airspace review",minutes:90,priority:1},
    {id:crypto.randomUUID(),title:"Navigation practice",minutes:150,priority:1}
  ]},"Added fictional sample syllabus.");
}));
submit("topic-form",async()=>{
  if (editing && JSON.stringify(state.topics.find(t => t.id === editing)) !== originalTopic) {
    throw new Error("This topic changed or was removed in another tab. Cancel editing and reopen the latest topic before saving.");
  }
  const t={id:editing||crypto.randomUUID(),title:$("title").value.trim(),minutes:Number($("estimate").value),priority:Number($("priority").value),targetDate:$("target").value,prerequisites:[...$("prereqs").selectedOptions].map(o=>o.value)};
  const topics=editing?state.topics.map(old=>old.id===editing?t:old):[...state.topics,t];
  await replace({...state,topics},"Topic saved."); resetTopic();
});
submit("log-form",()=>post("/api/log",{id:crypto.randomUUID(),topicId:$("log-topic").value,minutes:Number($("log-minutes").value),studiedAt:new Date().toISOString()},"Study time logged."));
submit("settings-form",async()=>{
  const p={...state.preferences,timezone:$("timezone").value.trim()};
  for(const key of prefs) p[key]=Number($(key).value);
  p.windows=[...$("windows").children].map(row=>({weekday:Number(row.children[0].value),startMinute:fromTime(row.children[1].value),endMinute:fromTime(row.children[2].value)}));
  await replace({...state,preferences:p},"Availability updated. Re-import calendar snapshots if you changed the planning horizon or timezone.");
});
submit("busy-form",async()=>{
  const start=new Date($("busy-start").value),end=new Date($("busy-end").value);
  if(!(end>start)) throw new Error("Busy interval must end after it starts.");
  await replace({...state,busy:[...(state.busy||[]),{start:start.toISOString(),end:end.toISOString(),source:"manual"}]},"Busy time added.");
  $("busy-form").reset();
});
submit("ics-form",async()=>{
  const file=$("ics").files[0];
  if(!file || file.size>8*1024*1024) throw new Error("Choose an .ics file smaller than 8 MiB.");
  await post("/api/calendar/ics",{ics:await file.text()},"Calendar busy times imported.");
  $("ics-form").reset();
});
submit("google-form",async()=>{
  const token=$("token").value;
  $("token").value="";
  await post("/api/calendar/google",{accessToken:token,calendarIds:$("calendar-ids").value.split(",").map(x=>x.trim()).filter(Boolean)},"Google Calendar busy times updated.");
});
perform(load);
