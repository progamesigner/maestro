import { readFileSync } from "node:fs";
import { test } from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";

// Load the real panel handlers without a desktop window.
const stubs = {
  "gpui-kit": "export class View {} export const div = () => chain, svg = () => chain, image = () => chain, PathBuilder = {stroke:()=>chain, fill:()=>chain};",
  "gpui-base": "export const v_flex = () => chain, h_flex = v_flex, InputState=0, Input={new:()=>chain}, TextareaState=0, Textarea={new:()=>chain}, ScrollHandle=0, Popover={new:id=>{trace?.push(['popover',id]);return chain;}};",
  herdr: "export let calls=[]; export let tree=null; export const kept={}; export const reset=t=>{calls=[];tree=t;for(const k in kept) delete kept[k];}; export const layout=()=>tree; export const shared=k=>kept[k]; export const setShared=(k,v)=>{kept[k]=v;}; export const spaces=()=>[]; export const run=(name,args)=>{calls.push([name,args?.id ?? args?.props?.view]);}; export const exec=0, appHome=0, checking=0, theme=0, panes=()=>[], terminalRows=0, props=0, nextCommand=0, window=0;",
};
const hooks = registerHooks({
  resolve(name, context, next) {
    if (!Object.hasOwn(stubs, name)) return next(name, context);
    const source = `
      export let trace;
      export function capture(events) { trace = events; }
      const chain = new Proxy({}, {get: (_,method) => (...args) => {
        trace?.push([method,args[0],args]);
        if (trace && method === "when" && args[0]) args[1](chain);
        return chain;
      }});
    ` + stubs[name];
    return {shortCircuit:true, url:"data:text/javascript," + encodeURIComponent(source)};
  },
});
const {default: Panel} = await import("../main.js");
const {capture,div} = await import("gpui-kit");
const base = await import("gpui-base");
const app = await import("herdr");
hooks.deregister();

const cx = {notify() {}, stop_propagation() {}};

function panel(type, status) {
  const p = new Panel();
  p.snap = {ensemble:{id:"abc"}, players:[{name:"docs",status,terminal:"t4"}], tasks:[]};
  p.posts = [];
  p.focusMode = {n:{type,player:"docs"}};
  p.act = commands => { p.commands = commands; };
  p.openTerminal = name => { p.opened = name; };
  return p;
}

test("Focus Enter revives an exited player and opens a live error terminal", () => {
  const gone = panel("error","gone");
  gone.focusAction("enter", cx);
  assert.deepEqual(gone.commands, [["revive","--ensemble","abc","--","docs"]]);
  assert.equal(gone.opened, undefined);
  const live = panel("error","error");
  live.focusAction("enter", cx);
  assert.equal(live.opened, "docs");
});

test("a closed stage card preserves the blocked card's terminal refresh", () => {
  const p = panel("blocked","blocked");
  p.preview = () => ["permission?"];
  p.terminalLines(p.snap.players[0]);
  Object.assign(p.snap, {leases:[], needs_you:[]});
  p.stageCard({}, p.snap.players[0]);
  assert.equal(p.previewing, true);
});

test("Escape cancels the Focus editor before leaving the queue", () => {
  const p = panel("post","working"), f = p.focusMode;
  let focused = false;
  p.handle = {is_focused: () => focused, focus: () => { focused = true; }};
  for (const name of ["focus","reply","title","goal","role","name","task","baton"]) p[name+"In"] = {blur() {}};
  p.composer = {blur() {}};
  f.edit = "r";
  p.onKey({key:"escape"}, cx);
  assert.equal(p.focusMode, f);
  assert.equal(f.edit, null);
  p.onKey({key:"escape"}, cx);
  assert.equal(p.focusMode, false);
});

test("Focus give, remove and add keep the ensemble and option delimiter", () => {
  const p = panel("idle","idle");
  p.snap.tasks = [{id:7,state:"open"}];
  p.focusAction("enter", cx);
  assert.deepEqual(p.commands, [["task","give","--ensemble","abc","--","7","docs"]]);
  p.focusIn = {value: () => "--urgent"};
  p.focusMode.edit = "t";
  p.submitFocus(cx);
  assert.deepEqual(p.commands, [["task","add","--ensemble","abc","--to","docs","--","--urgent"]]);
  const err = panel("error","error");
  err.focusAction("x", cx);
  assert.equal(err.commands, undefined);
  err.focusAction("remove", cx);
  assert.deepEqual(err.commands, [["remove","--ensemble","abc","--","docs"]]);
});

test("the first move outside a redrawn resolved item releases Focus", () => {
  const p = panel("error","gone"), f = p.focusMode;
  f.items = [f.n];
  f.hover = true;
  p.snap.needs_you = [];
  p.updateFocus(cx);
  assert.equal(f.resolved, true);
  const bounds = {width:300, height:100};
  p.releaseFocus({bounds, local_position:{x:10,y:10}}, cx);
  assert.equal(f.resolved, true);
  let timers = 0;
  p.releaseFocus({bounds, local_position:{x:10,y:101}}, {...cx, spawn: () => timers++});
  assert.equal(f.complete, true);
  assert.equal(timers, 1);
});

test("numbers answer only offered choices in Focus and on the strip", () => {
  const p = panel("post","working");
  const n = {type:"post", seq:10, from:"pm", options:["flag it","wait"], recommend:1};
  p.focusMode.n = n;
  p.snap.needs_you = [n];
  p.focusAction("3",cx);
  assert.equal(p.commands,undefined);
  p.focusAction("2",cx);
  assert.deepEqual(p.commands,[["answer","10","2","--ensemble","abc"]]);
  p.focusMode = false;
  p.full = true;
  p.handle = {is_focused:() => true};
  p.commands = undefined;
  p.showTab = tab => { p.tab = tab; };
  p.onKey({key:"2"},cx);
  assert.equal(p.commands,undefined);
  assert.equal(p.tab,"stage");
  p.stripHeld = "post:10";
  p.onKey({key:"1"},cx);
  assert.deepEqual(p.commands,[["answer","10","1","--ensemble","abc"]]);
});

test("Focus asks for a stalled task update without sending it, and offers Give", () => {
  const p = panel("stalled","working");
  p.focusMode.n.task = 4;
  p.snap.tasks = [{id:4,state:"claimed",owner:"docs"}];
  let draft;
  p.focusIn = {set_value: text => { draft=text; }, focus() {}};
  p.focusAction("enter",cx);
  assert.equal(draft,"@docs status on #4?");
  assert.equal(p.commands,undefined);
  p.focusAction("g",cx);
  assert.equal(p.focusMode.edit,"g");
});

test("s then a number snoozes instead of answering and cannot target a new instance", () => {
  const p = panel("post","working");
  const n = {type:"post",key:"post:4",seq:4,from:"pm",options:["a","b"],since_ms:7};
  p.focusMode.n = n;
  p.focusAction("s",cx);
  p.focusAction("1",cx);
  assert.deepEqual(p.commands,[["snooze","post:4","--for","15m","--ensemble","abc"]]);
  p.commands = undefined;
  p.focusMode.n = {type:"idle",key:"idle:docs",player:"docs",since_ms:9};
  p.focusAction("s",cx);
  p.focusMode.n.since_ms++;
  p.focusAction("3",cx);
  assert.equal(p.commands,undefined);
});

test("a deliberate snooze releases the frozen card and clears its selection", () => {
  const p = panel("idle","idle");
  p.focusMode = false;
  const n = {type:"idle",key:"idle:docs",player:"docs",since_ms:8};
  p.sel = {kind:"need",key:n.key};
  p.order = {needs:[n.key]};
  p.hovered = {needs:new Set([n.key])};
  p.act = (_,context,done) => done();
  p.snoozeKey(n,"s",cx);
  p.snoozeKey(n,"3",cx);
  assert.equal(p.order.needs,null);
  assert.equal(p.hovered.needs.size,0);
  assert.equal(p.sel,null);
});

test("sidebar numbers require a selected ask", () => {
  const p = panel("post","working");
  p.focusMode = false;
  p.handle = {is_focused:() => true};
  const item = {type:"post",seq:4,options:["a","b"]};
  p.snap.needs_you = [item];
  p.rendered = {needs:[{key:"post:4",item}]};
  p.sel = {kind:"player",key:"docs"};
  p.onKey({key:"1"},cx);
  assert.equal(p.commands,undefined);
  p.sel = {kind:"need",key:"post:4"};
  p.onKey({key:"1"},cx);
  assert.deepEqual(p.commands,[["answer","4","1","--ensemble","abc"]]);
});

test("a stale rendered selection cannot answer a resolved question", () => {
  const p = panel("post","working");
  p.focusMode = false;
  p.handle = {is_focused:() => true};
  p.snap.needs_you = [];
  p.rendered = {needs:[{key:"post:4",item:{type:"post",seq:4,options:["a","b"]}}]};
  p.sel = {kind:"need",key:"post:4"};
  p.onKey({key:"1"},cx);
  assert.equal(p.commands,undefined);
});

function rendered(draw) {
  const events = [];
  capture(events);
  base.capture(events);
  try { draw(); } finally { capture(); base.capture(); }
  return events;
}

test("recommended buttons are solid with an inverted badge", () => {
  const p = panel("post","working");
  p.answers = new Map();
  for (const where of ["card","strip","focus"]) {
    const events = rendered(() => p.options({solid:"ink",solid_foreground:"paper",raised:"plain"},
      {seq:1,options:["A","B"],recommend:1},where));
    assert.deepEqual(events.filter(([method])=>method==="bg").map(e=>e[1]),["paper","ink","plain"]);
  }
});

test("inline reply submits its own post even after selection moved", () => {
  const p = panel("post","working");
  const n = {seq:10,from:"pm"};
  const input = {value:()=>"ship it",set_value:value=>{input.cleared=value;}};
  p.replyFields = new Map([[n.seq,input]]);
  p.replyTo = {seq:11,from:"docs"};
  p.act = (commands,context,done) => { p.commands=commands; done(); };
  p.handle = {focus(){}};
  p.sendReply(cx,n,input);
  assert.deepEqual(p.commands,[["cue","--ensemble","abc","--","@pm ship it"]]);
  assert.equal(input.cleared,"");
  assert.equal(p.replyTo.seq,11);
});

test("a resolved inline reply releases its input and clears the keyboard alias", () => {
  const p = panel("post","working");
  const state = {release(){this.released=true;}};
  p.postsEnsemble = "abc";
  p.replyFields = new Map([[4,state]]);
  p.replyIn = state;
  p.replyTo = {seq:4};
  p.remember = p.announce = () => {};
  p.apply({ensemble:{id:"abc"},ensembles:[{id:"abc"}],posts:[],needs_you:[]});
  assert.equal(state.released,true);
  assert.equal(p.replyFields.size,0);
  assert.equal(p.replyIn,null);
  assert.equal(p.replyTo,null);
});

test("reply completion follows the question across snapshot object changes", () => {
  const p = panel("post","working"), n = {seq:4,from:"pm"};
  const state = {value:()=>"ship it",set_value(){}};
  p.replyFields = new Map([[n.seq,state]]);
  p.replyTo = {...n};
  p.sel = {kind:"need",key:"post:4"};
  let focused = false;
  p.handle = {focus(){focused=true;}};
  p.act = (_,context,done) => done();
  p.sendReply(cx,n,state);
  assert.equal(focused,true);
  assert.equal(p.sel,null);
});

test("an asynchronous reply never touches an input released by refresh", () => {
  const p = panel("post","working"), n = {seq:4,from:"pm"};
  const state = {value:()=>"ship it",set_value(){throw Error("released input");}};
  p.replyFields = new Map([[n.seq,state]]);
  let complete;
  p.act = (_,context,done) => {complete=done;};
  p.sendReply(cx,n,state);
  p.replyFields.delete(n.seq);
  assert.doesNotThrow(()=>complete());
});

test("reply completion cannot clear a draft after an ensemble switch", () => {
  const p = panel("post","working"), n = {seq:4,from:"pm"};
  let cleared = false, complete;
  const state = {value:()=>"ship it",set_value(){cleared=true;}};
  p.replyFields = new Map([[n.seq,state]]);
  p.act = (_,context,done) => {complete=done;};
  p.sendReply(cx,n,state);
  p.snap.ensemble.id = "other";
  complete();
  assert.equal(cleared,false);
});

function drawn(draw) {
  const events = [];
  capture(events); base.capture(events);
  try { draw(); } finally { capture(null); base.capture(null); }
  return events;
}

function click(events,id,context=cx) {
  const at = events.findIndex(([method,value]) => method === "id" && value === id);
  assert.ok(at >= 0, `missing ${id}`);
  const handler = events.slice(at).find(([method]) => method === "on_click")?.[1];
  assert.equal(typeof handler,"function");
  handler({},context);
}



test("busy actions show an animated status in sidebar full view and Focus", () => {
  const p = panel("idle","idle");
  p.snap.needs_you = []; p.snap.ensembles = [];
  p.handle = {focus(){}};
  p.busy = true;
  for (const full of [false,true]) {
    p.full=full; p.focusMode=false;
    const events=drawn(()=>p.header({}));
    assert.equal(events.filter(([m,v])=>m === "id" && v === "action-busy").length,1);
    assert.ok(events.some(([m])=>m === "frames"));
  }
  p.focusMode={items:[],n:null};
  const events=drawn(()=>p.focusView({}));
  assert.equal(events.filter(([m,v])=>m === "id" && v === "action-busy").length,1);
});

test("full view snooze reveals its card before accepting a timer key", () => {
  const p=panel("post","working");
  p.focusMode=false; p.full=true; p.stripOpen=false;
  p.handle={is_focused:()=>true};
  const n={type:"post",key:"post:4",seq:4,from:"docs",since_ms:7};
  p.snap.needs_you=[n];
  p.onKey({key:"s"},cx);
  assert.equal(p.stripOpen,true);
  assert.equal(p.snoozeOpen(n),true);
  p.onKey({key:"2"},cx);
  assert.deepEqual(p.commands,[["snooze","post:4","--for","1h","--ensemble","abc"]]);
});

test("a lone compact need anchors its menu outside the scroll mask", () => {
  const p=panel("idle","idle"), n={type:"idle",key:"idle:docs",player:"docs",since_ms:7};
  p.focusMode=false; p.needMenu=n.key; p.snap.tasks=[];
  p.handle={focus(){}};
  const events=drawn(()=>p.needRow({}, {key:n.key,item:n}));
  const at=events.findIndex(([m,v])=>m === "id" && v === "need-menu-idle:docs");
  assert.ok(at>=0);
  assert.ok(!events.slice(at).some(([m])=>m === "absolute"));
});

test("sidebar needs leave room for players cues and the composer", () => {
  const p=panel("idle","idle");
  p.focusMode=false;
  p.snap.needs_you=Array.from({length:8},(_,i)=>({type:"idle",player:`p${i}`}));
  p.stable=()=>[];
  const events=drawn(()=>p.needsView({},true));
  const at=events.findIndex(([m,v])=>m === "id" && v === "needs-list");
  const max=events.slice(at).find(([m])=>m === "max_h")?.[1];
  assert.ok(max>0 && max<=365);
});



test("full view leaves tab keys alone when snooze is unavailable or typing", () => {
  const p=panel("blocked","blocked");
  p.focusMode=false; p.full=true; p.stripOpen=false; p.snoozeMenu=null;
  p.snap.needs_you=[{type:"blocked",key:"blocked:docs",player:"docs",since_ms:7}];
  p.handle={is_focused:()=>true};
  p.showTab=tab=>{p.tab=tab;};
  p.onKey({key:"s"},cx);
  assert.equal(p.stripOpen,false);
  assert.equal(p.snoozeMenu,null);
  p.onKey({key:"2"},cx);
  assert.equal(p.tab,"stage");
  p.handle.is_focused=()=>false;
  p.snap.needs_you=[{type:"post",key:"post:4",seq:4,since_ms:7}];
  p.onKey({key:"s"},cx);
  assert.equal(p.snoozeMenu,null);
});

test("idle headers do not show an action spinner", () => {
  const p=panel("idle","idle");
  p.focusMode=false; p.snap.needs_you=[]; p.snap.ensembles=[];
  for (const full of [false,true]) {
    p.full=full;
    assert.ok(!drawn(()=>p.header({})).some(([m,v])=>m === "id" && v === "action-busy"));
  }
});

test("an ask menu anchors outside the scroll mask below permission cards", () => {
  const p=panel("post","working"), n={type:"post",key:"post:4",seq:4,from:"pm",text:"@you Ship?",since_ms:7};
  p.focusMode=false; p.needMenu=n.key; p.replyFields=new Map([[4,{}]]);
  const events=drawn(()=>p.needRow({}, {key:n.key,item:n}));
  const at=events.findIndex(([m,v])=>m === "id" && v === "need-menu-post:4");
  assert.ok(at>=0);
  assert.ok(!events.slice(at).some(([m])=>m === "absolute"));
});

test("Focus exit uses a text accessibility label for its compound caption", () => {
  const p=panel("idle","idle");
  p.focusMode={items:[],n:null};
  const events=drawn(()=>p.focusView({}));
  for (const [method,value] of events) if (method === "accessibility_label") assert.equal(typeof value,"string");
});




function nativeChange(events,id,open,context=cx) {
  const at=events.findIndex(([m,v])=>m === "popover" && v === id);
  assert.ok(at>=0,`missing native ${id}`);
  const change=events.slice(at).find(([m])=>m === "on_open_change")?.[1];
  assert.equal(typeof change,"function");
  change(open,context);
}

test("native menus stay closed through down notify rebuild and the new trigger click", () => {
  const p=panel("idle","idle"), n={type:"idle",key:"idle:docs",player:"docs",since_ms:7};
  p.focusMode=false; p.snap.needs_you=[n]; p.snap.ensembles=[{id:"abc"},{id:"def"}];
  p.handle={focus(){}}; p.rendered={needs:[{key:n.key,item:n}]}; p.sel={kind:"need",key:n.key};
  p.giveChoices=()=>base.v_flex(); p.snap.tasks=[{id:2,title:"Test",state:"open"}];
  p.batonIn={value:()=>""};
  const cases=[
    [()=>p.header({}),"popover-menu","hdr-menu",()=>{p.drawer="menu";},()=>p.drawer === "menu"],
    [()=>p.header({}),"popover-ensembles","ensemble-switcher",()=>{p.drawer="ensembles";},()=>p.drawer === "ensembles"],
    [()=>p.needRow({}, {key:n.key,item:n}),"popover-need-idle:docs","need-more-idle:docs",()=>{p.needMenu=n.key;},()=>p.needMenu === n.key],
    [()=>p.snoozeButton({},n,"test"),"popover-snooze-testidle:docs","snooze-testidle:docs",()=>{p.snoozeMenu={key:n.key,since_ms:n.since_ms};},()=>p.snoozeOpen(n)],
    [()=>p.taskListView({}),"popover-give-tasks-2","tg-2",()=>{p.giveFor={task:2,where:"tasks"};},()=>p.giveFor?.task === 2],
  ];
  for (const [draw,id,trigger,open,isOpen] of cases) {
    p.drawer=p.needMenu=p.snoozeMenu=p.giveFor=null;
    open();
    let notified=0;
    const context={...cx,notify(){notified++;}};
    const before=drawn(draw);
    assert.ok(!before.some(([m])=>m === "on_mouse_down_out"));
    nativeChange(before,id,false,context);
    assert.equal(notified,1);
    assert.equal(isOpen(),false);
    const rebuilt=drawn(draw);
    if (rebuilt.some(([m,v],i)=>m === "id" && v === trigger && rebuilt.slice(i).some(([m])=>m === "on_click"))) click(rebuilt,trigger);
    assert.equal(isOpen(),false,`${id}: rebuilt script click cannot reopen it`);
    nativeChange(rebuilt,id,false,context);
    assert.equal(isOpen(),false,`${id}: close is idempotent`);
    nativeChange(drawn(draw),id,true,context);
    assert.equal(isOpen(),true,`${id}: the next native press can open it`);
    nativeChange(drawn(draw),id,false,context);
    assert.equal(isOpen(),false);
  }
});

test("a stalled card owns its Give surface independently of Tasks and Overview", () => {
  const p=panel("stalled","working"), n={type:"stalled",key:"stalled:4",player:"docs",task:4,since_ms:7};
  const task={id:4,title:"Test",state:"claimed",owner:"docs",quiet_ms:600_000};
  p.focusMode=false; p.snap.tasks=[task]; p.snap.needs_you=[n];
  p.snap.players.push({name:"engineer",status:"idle",terminal:"t5"});
  const callbacks=new Map();
  p.menuPopover=(id,trigger,open,content,change)=>{callbacks.set(id,change);if(open)content();return base.v_flex();};
  click(drawn(()=>p.needMenuView({},n,n.key,"docs")),"card-give-4");
  const events=drawn(()=>{
    p.needRow({}, {key:n.key,item:n});
    p.givePopover({},task,base.v_flex(),"tasks");
    p.givePopover({},task,base.v_flex(),"overview");
  });
  assert.equal(events.filter(([m,v])=>m === "id" && v === "give-menu-4").length,1);
  const own=p.giveFor;
  for(const change of callbacks.values()) change(false,cx);
  assert.equal(p.giveFor,own,"another surface cannot dismiss the card handoff");
  click(drawn(()=>p.stalledChoices({},n)),"tgo-4-engineer");
  assert.deepEqual(p.commands,[["task","give","--ensemble","abc","--","4","engineer"]]);
});

test("error banners and failed doctor checks use error ink rather than attention", () => {
  const p=panel("idle","idle"), t={blocked:"blocked",attention:"orange",ansi1:"red"};
  const banner=drawn(()=>p.banner(t,"err","Missing baton","Install baton"));
  assert.ok(banner.some(([m,v])=>m === "border_color" && v === "red"));
  assert.ok(!banner.some(([m,v])=>m === "text_color" && ["blocked","orange"].includes(v)));
  p.doc={problems:[{state:"fail",name:"baton",detail:"Could not start"}]};
  const doctor=drawn(()=>p.doctorView(t));
  assert.ok(doctor.some(([m,v])=>m === "text_color" && v === "red"));
  assert.ok(!doctor.some(([m,v])=>m === "text_color" && ["blocked","orange"].includes(v)));
});

test("Escape clears every popup before Focus navigation or field handling", () => {
  for (const focused of [false,true]) for (const focus of [false,true]) {
    const p=panel("blocked","blocked"), original=focus ? p.focusMode : false;
    p.focusMode=original; p.handle={is_focused:()=>focused};
    p.drawer="menu"; p.needMenu="blocked:docs"; p.snoozeMenu={key:"post:4",since_ms:7};
    p.giveFor={task:4,where:"tasks"};
    p.onKey({key:"escape"},cx);
    for(const key of ["drawer","needMenu","snoozeMenu","giveFor"]) assert.equal(p[key],null,key);
    assert.equal(p.focusMode,original);
  }
});

test("entering Focus releases all menus hidden by the new view", () => {
  const p=panel("idle","idle");
  p.handle={focus(){}}; p.updateFocus=()=>{};
  p.drawer="menu"; p.needMenu="idle:docs"; p.snoozeMenu={key:"idle:docs",since_ms:7};
  p.giveFor={task:4,where:"tasks"};
  p.openFocus(cx);
  for(const key of ["drawer","needMenu","snoozeMenu","giveFor"]) assert.equal(p[key],null,key);
});

test("selecting a tab releases menus even when the same tab is selected", () => {
  for(const target of ["tasks","overview"]) {
    const p=panel("idle","idle"); p.tab="tasks";
    p.drawer="menu"; p.needMenu="idle:docs"; p.snoozeMenu={key:"idle:docs",since_ms:7};
    p.giveFor={task:4,where:"tasks"};
    p.showTab(target);
    for(const key of ["drawer","needMenu","snoozeMenu","giveFor"]) assert.equal(p[key],null,key);
    assert.equal(p.tab,target);
  }
});

test("stale task cards use attention rather than error ink", () => {
  const p=panel("idle","gone"), t={attention:"orange",blocked:"blocked",ansi1:"red"};
  p.snap.tasks=[{id:6,title:"Accessibility",state:"claimed",owner:"docs"}];
  const events=drawn(()=>p.taskListView(t));
  assert.ok(events.some(([m,v])=>m === "border_color" && v === "orange"));
  assert.ok(events.some(([m,v])=>m === "text_color" && v === "orange"));
  assert.ok(!events.some(([m,v])=>["border_color","text_color"].includes(m) && v === "blocked"));
});

test("Esc out of a full view opened as a tab stays out until the tab is shown again", () => {
  const p = panel("idle","idle");
  app.reset(null);
  p.full = true; p.focusMode = false; p.from = null; p.targetAt = 0;
  let shown = true, fills = 0, gives = 0;
  p.fullShown = () => shown;
  p.fillWindow = () => { fills++; p.hidden = {ids:[], os:false}; };
  p.giveBack = () => { gives++; p.hidden = null; };
  p.handle = {is_focused: () => true, focus() {}};
  const cx = {notify() {}, stop_propagation() {}, spawn() {}};
  p.fullTick(cx);
  assert.equal(fills, 1);
  p.onKey({key:"escape"}, cx);
  assert.equal(gives, 1);
  p.fullTick(cx); p.fullTick(cx);
  assert.equal(fills, 1, "the next tick leaves the chrome alone");
  shown = false; p.fullTick(cx);
  shown = true; p.fullTick(cx);
  assert.equal(fills, 2, "shown anew, it fills the window again");
});

test("arrows are placed as shares of the stage, so no zoom can shift them off the seats", () => {
  const p = panel("idle","idle"), made = [];
  globalThis.window = {paint_path: () => made};
  const events = drawn(() => { try { p.arrow([], {count:1}, "grey", 200, 100, 20, 10, 100, 50, 180, 90); } catch {} });
  delete globalThis.window;
  const args = (name) => events.find(([m]) => m === name)[1];
  assert.equal(args("move_to"), "10%");
  assert.equal(args("curve_to"), "90%");
});

const TREE = {id:"root", type:"row", children:[{id:"side"},{id:"work", content:{tab:"active"}}]};

test("Full screen hides the blocks around the tab in the same step that opens it", () => {
  const p = panel("idle","idle");
  app.reset(TREE);
  p.hub = null;
  globalThis.window = {is_fullscreen: () => true};
  p.openFull();
  delete globalThis.window;
  assert.deepEqual(app.calls, [["tab.new","full"],["layout.hide","side"]]);
  assert.deepEqual(app.kept["maestro.hidden"].ids, ["side"]);
});

test("the full view takes over blocks already hidden for it and gives them back on Esc", () => {
  const p = panel("idle","idle");
  app.reset(TREE);
  app.setShared("maestro.hidden", {ids:["side"], os:false, at:Date.now()});
  Object.assign(p, {full:true, focusMode:false, from:null, targetAt:0, fullShown:() => true});
  p.fullTick({...cx, spawn() {}});
  assert.deepEqual(app.calls, [], "nothing is hidden twice");
  p.exitFull();
  assert.deepEqual(app.calls, [["layout.show","side"]]);
});

test("Full screen from the sidebar works again after Esc on the same tab", () => {
  const p = panel("idle","idle");
  Object.assign(p, {full:true, focusMode:false, stayOut:true, targetAt:0, fullShown:() => true, hub:null, refresh() {}});
  app.reset(TREE);
  app.setShared("maestro.hidden", {ids:["side"], os:false, at:Date.now()});
  app.setShared("maestro.target", {hub:"", ensemble:"abc", tab:null, at:5});
  p.useHub = () => {};
  p.fullTick({...cx, spawn() {}});
  app.setShared("maestro.target", null);
  assert.deepEqual(p.hidden.ids, ["side"]);
  assert.equal(p.stayOut, false);
});

test("a cue without a name goes to the conductor, and one with a name stays as written", () => {
  const p = panel("idle","idle");
  p.snap.me = "you"; p.snap.ensemble.conductor = "docs";
  p.recipient = "";
  p.composer = {value: () => "ship it"};
  p.send(cx);
  assert.deepEqual(p.commands, [["cue","--ensemble","abc","--","@docs ship it"]]);
  p.composer = {value: () => "@all ship it"};
  p.send(cx);
  assert.equal(p.commands[0].at(-1), "@all ship it");
  p.commands = undefined; p.snap.ensemble.conductor = "you";
  p.composer = {value: () => "ship it"};
  p.send(cx);
  assert.equal(p.commands, undefined, "with you conducting, a name is needed");
});

const theme = new Proxy({}, {get: (_t, k) => k === "is_dark" ? true : "#22262c"});

test("the stage draws no seats until it knows its size, so they never jump on opening", () => {
  const p = panel("idle","idle");
  Object.assign(p.snap, {needs_you:[], posts:[], leases:[]});
  Object.assign(p, {motion:"off", order:{ensemble:null}, hovered:{ensemble:new Set()}, leftAt:{}, rendered:{}, stageHolders:new Set(),
    entering:new Set(), leaving:new Map(), flights:[]});
  p.snap.ensemble.conductor = "docs";
  const seats = () => drawn(() => p.stageView(theme)).filter(([m, id]) => m === "id" && String(id).startsWith("seat-")).length;
  assert.equal(seats(), 0);
  p.stageW = 900; p.stageH = 560;
  assert.equal(seats(), 2, "the player and you");
});

test("a question says it was answered only when a choice was taken", () => {
  const p = panel("idle","idle"), ask = {seq:3, from:"pm", to:["you"], at:new Date().toISOString(), text:"@you ship?", options:["Yes","No"], recommend:1};
  Object.assign(p.snap, {me:"you", needs_you:[], snoozed:[]});
  p.answers = new Map();
  const texts = () => drawn(() => p.cueBlock(theme, ask)).filter(([m]) => m === "child").map(([, text]) => text);
  assert.ok(!texts().includes("✓ answered"));
  p.answers = new Map([[3, 1]]);
  assert.ok(texts().includes("✓ answered"));
  p.answers = new Map();
  p.snap.snoozed = [{type:"post", seq:3}];
  assert.ok(drawn(() => p.cueBlock(theme, ask)).some(([m, id]) => m === "id" && id === "cue-option-3-1"), "a snoozed question can still be answered");
});

test("Esc gives the blocks back even before the full view took over their record", () => {
  const p = panel("idle","idle");
  app.reset(TREE);
  app.setShared("maestro.hidden", {ids:["side"], os:false, at:Date.now()});
  Object.assign(p, {full:true, hidden:null, from:null});
  p.exitFull();
  assert.deepEqual(app.calls, [["layout.show","side"]]);
  assert.equal(app.kept["maestro.hidden"], null);
});

test("macOS hiding the window while it goes full screen does not bring the blocks back", () => {
  const p = panel("idle","idle");
  app.reset(TREE);
  let visible = true, front = true;
  Object.assign(p, {full:true, focusMode:false, hidden:{ids:["side"], os:true, at:Date.now()}, from:null, targetAt:0,
    fullShown:(seen = visible) => front && seen});
  visible = false;
  assert.equal(p.fullTick({...cx, spawn() {}}), true, "nothing to draw meanwhile");
  assert.deepEqual(app.calls, []);
  visible = true;
  p.fullTick({...cx, spawn() {}});
  assert.deepEqual(app.calls, [], "nor is anything hidden twice");
  front = false;
  globalThis.window = {is_fullscreen: () => false};
  p.fullTick({...cx, spawn() {}});
  delete globalThis.window;
  assert.deepEqual(app.calls, [["layout.show","side"]], "another tab in front does");
});

test("new cues are followed while the last one is in view, whatever padding is under it", () => {
  const p = panel("idle","idle");
  p.full = true;
  const at = y => ({content_size:() => ({height:1000}), viewport_size:() => ({height:400}), offset:() => ({y})});
  p.cueScroll = at(594);
  assert.equal(p.atBottom(), true);
  p.cueScroll = at(560);
  assert.equal(p.atBottom(), false);
});

test("no key acts on the lists hidden under a page", () => {
  const p = panel("idle","idle"), key = (k, extra) => p.onKey({key:k, key_char:k, ...extra}, cx);
  Object.assign(p.snap, {me:"you", needs_you:[{type:"post", seq:3, from:"docs", options:["Yes","No"]}], snoozed:[]});
  p.focusMode = false;
  p.handle = {is_focused:() => true, focus() {}};
  p.sel = {kind:"player", key:"docs"};
  p.drawer = "settings";
  for (const k of ["1","s","f","enter","r","j"]) key(k);
  assert.equal(p.commands, undefined);
  assert.equal(p.opened, undefined);
  assert.equal(p.focusMode, false);
  assert.equal(p.drawer, "settings");
  key("?");
  assert.equal(p.drawer, "help");
  key("escape");
  assert.equal(p.drawer, null);
  assert.ok(p.sel, "the first Escape closes only the page");
});

test("the replay moves by keys, and dragging the timeline stops at its ends", () => {
  const p = panel("idle","idle"), at = m => new Date(Date.UTC(2026,11,20,8,m)).toISOString();
  p.posts = [1,20,50].map((m,i) => ({seq:i+1, from:"pm", to:["docs"], at:at(m), text:"hi"}));
  Object.assign(p, {full:true, tab:"stage", focusMode:false, drawer:null, handle:{is_focused:() => true, focus() {}}});
  Object.assign(p.snap, {me:"you", needs_you:[], snoozed:[]});
  p.hist = {at:Date.parse(at(50)), playing:true, speed:1, run:0, drag:false};
  const key = k => p.onKey({key:k}, cx), now = () => new Date(p.hist.at).getUTCMinutes();
  key("left");
  assert.equal(now(), 20);
  assert.equal(p.hist.playing, false);
  key("right"); key("right");
  assert.equal(now(), 50, "nothing comes after the last cue");
  const on = {};
  const events = drawn(() => p.historyBar(theme));
  for (const [m, , args] of events) if (m.startsWith("on_")) on[m] = args.at(-1);
  const move = (x, button = "left") => on.on_window_mouse_move({local_position:{x}, bounds:{width:100}, pressed_button:button}, cx);
  move(0);
  assert.equal(now(), 50, "a pointer that was not pressed on the strip moves nothing");
  on.on_mouse_down({local_position:{x:100}, bounds:{width:100}}, cx);
  move(-40);
  assert.equal(now(), 1);
  move(400);
  assert.equal(now(), 50);
  move(0, null); move(0);
  assert.equal(now(), 50, "a release outside the window ends the drag");
});

function graphDraw(draw) {
  globalThis.window = {paint_path:div};
  try { return drawn(draw); } finally { delete globalThis.window; }
}

test("Graph handles empty tasks, missing references, resize and motion off", () => {
  const p = panel("idle","blocked");
  const draw = () => graphDraw(()=>p.taskGraphView(theme,true));
  assert.ok(draw().some(([m,v])=>m==="child" && v.startsWith?.("No tasks")));
  p.snap.tasks = [{id:1,owner:"docs",state:"claimed",title:"Ship",parent:9,dependencies:[8,1]}];
  Object.assign(p,{motion:"off",sel:{kind:"task",key:1}});
  const events = draw();
  for (const text of ["#9 Unavailable","#8 Unavailable","Needs you · docs"]) {
    assert.ok(events.some(([m,v])=>m==="child" && v===text),text);
  }
  assert.ok(!events.some(([m])=>["spin","loop","transition"].includes(m)));
  events.find(([m])=>m==="on_size_change")[1]({width:416,height:283},cx);
  assert.deepEqual([p.graphW,p.graphH],[416,283]);
  p.snap.tasks = [{id:1}, {id:2}, {id:3,dependencies:[1,2]}];
  assert.ok(draw().some(([m])=>m==="cubic_bezier_to"));
});

test("Tasks opens Graph, links prerequisites to work, and takes an owner to live Stage", () => {
  const p = panel("idle","working");
  Object.assign(p, {full:true, focusMode:false, handle:{focus(){},is_focused:()=>true}, composer:{value:()=>""}});
  p.snap.needs_you = [];
  p.snap.tasks = [
    {id:1,title:"Cart",state:"open"},
    {id:2,title:"Test",state:"claimed",parent:1,dependencies:[1],owner:"docs",note:"Check taxes",acceptance:["Total matches"]},
  ];
  p.onKey({key:"1"},cx);
  assert.equal(p.tab,"tasks");
  const graph = graphDraw(()=>p.tabBody(theme,false));
  click(graph,"node-2");
  p.width = 1200;
  const detail = graphDraw(()=>p.tabBody(theme,false));
  assert.ok(detail.some(([m])=>m==="border_l"));
  for (const value of ["task-graph","link-1-2","Parent-1","Prerequisites-1","Check taxes","•  Total matches"]) {
    assert.ok(detail.some(([m,v]) => (m==="id" || m==="child") && v===value),value);
  }
  click(detail,"Parent-1");
  assert.equal(p.sel.key,1);
  click(graph,"tasks-list");
  const list = graphDraw(()=>p.tabBody(theme,false));
  assert.ok(list.some(([m,v])=>m==="id" && v==="tg-1"));
  click(list,"tasks-graph");
  click(graphDraw(()=>p.tabBody(theme,true)),"node-2");
  p.hist = {at:1};
  click(graphDraw(()=>p.tabBody(theme,true)),"owner-2");
  assert.equal(p.hist,null);
  assert.equal(p.tab,"stage");
  assert.deepEqual(p.sel,{kind:"player",key:"docs"});
  p.onKey({key:"3"},cx);
  assert.equal(p.tab,"cues");
  assert.equal(p.sel,null);
});

test("Needs you expands all items on every tab and collapses without a hidden selection", () => {
  const p = panel("idle","idle");
  Object.assign(p,{full:true, focusMode:false, handle:{focus(){}}, shownCues:[], rendered:{ensemble:[]}});
  p.snap.needs_you = ["docs","qa"].map(player=>({player,type:"idle",key:"idle:"+player,since_ms:8}));
  p.stable = (kind,items) => p.rendered[kind] = items.map(item=>({item,key:item.key}));
  for (const tab of ["tasks","stage","cues"]) {
    p.showTab(tab);
    click(drawn(()=>p.strip(theme)),"strip-toggle");
    const events = drawn(()=>p.strip(theme));
    assert.ok(events.some(([m,v])=>m==="id" && v==="need-idle:qa"));
    assert.equal(p.navList()[0].kind,"need");
    p.sel={kind:"need",key:"idle:qa"};
    click(events,"strip-toggle");
    assert.equal(p.sel,null);
  }
});

test("busy fixture shows the dependency in Graph and withholds Give in List until done", () => {
  const p = panel("idle","idle");
  p.snap = JSON.parse(readFileSync(new URL("../dev/fixtures/busy.json", import.meta.url)));
  assert.ok(graphDraw(()=>p.taskGraphView(theme,false)).some(([m,v])=>m==="id" && v==="link-2-3"));
  const canGive = () => drawn(()=>p.taskListView(theme)).some(([m,v])=>m==="id" && v==="tg-3");
  assert.equal(canGive(),false);
  p.snap.tasks.find(k=>k.id===2).state="done";
  assert.equal(canGive(),true);
});

test("follow upstream and downstream through a chain, clear focus or change ensemble", () => {
  const p = panel("idle","idle");
  Object.assign(p,{full:true,tab:"tasks",focusMode:false,handle:{focus(){},is_focused:()=>true},
    composer:{value:()=>"",set_value(){}},replyFields:new Map(),peeks:new Map(),openNotices:new Set()});
  p.snap.needs_you = [];
  p.snap.tasks = [1,2,3,4].map(id=>({id,title:"Step "+id,state:"open",dependencies:id>1?[id-1]:[]}));
  const draw = narrow => graphDraw(()=>p.tabBody(theme,narrow));
  click(draw(false),"node-2");
  assert.deepEqual(p.sel,{kind:"task",key:2});
  const selected = draw(true);
  assert.ok(selected.some(([m,v])=>m==="id" && v==="node-4"));
  assert.ok(selected.some(([m])=>m==="border_t"));
  click(selected,"Downstream-3");
  assert.equal(p.sel.key,3);
  click(draw(false),"Prerequisites-2");
  assert.equal(p.sel.key,2);
  click(draw(false),"close-task");
  assert.equal(p.sel,null);
  click(draw(false),"node-2");
  p.onKey({key:"escape"},cx);
  assert.equal(p.sel,null);
  click(draw(false),"node-2");
  p.apply({...p.snap,ensemble:{id:"other"},posts:[]});
  assert.equal(p.sel,null);
});

test("Give work opens the live Stage task field when all open tasks are waiting", () => {
  const p = panel("idle","idle");
  Object.assign(p,{full:true,tab:"tasks",focusMode:false,hist:{at:1},composer:{value:()=>""},taskIn:{focus(){}}});
  p.snap.tasks = [{id:1,state:"claimed"}, {id:2,state:"open",dependencies:[1]}];
  p.doNeed({type:"idle",player:"docs"},cx);
  assert.equal(p.commands,undefined);
  assert.equal(p.tab,"stage");
  assert.equal(p.hist,null);
  assert.equal(p.cardMore,true);
  assert.equal(p.assignFor,"docs");
});

test("the start form keeps a typed folder and refuses a stale conductor selection", () => {
  const p = panel("idle", "idle");
  const input = (v) => ({value: () => v, set_value: (next) => { v = next; }});
  p.titleIn = input("Shop");
  p.goalIn = input("");
  p.repoIn = input("");
  p.hub = "box";
  p.form = {conductor:"existing", address:"box/t8", tab:"box/tab"};
  const options = {repo:"/shop", folders:[], agents:[{address:"box/t8", id:"t8", tab:"box/tab", label:"Cart", cwd:"/cart"}]};
  p.startOptions = () => options;
  p.startForm({});
  assert.equal(p.repoIn.value(), "/shop");
  p.repoIn.set_value("/custom");
  options.repo = "/other";
  p.startForm({});
  assert.equal(p.repoIn.value(), "/custom");
  p.startEnsemble(cx);
  assert.deepEqual(p.commands[0](), ["init","--conduct-terminal","t8","--title","Shop","--cwd","/custom","--json"]);
  p.hub = null;
  assert.throws(p.commands[0], /Machine changed/);
  p.commands = null;
  options.agents = [];
  p.startEnsemble(cx);
  assert.equal(p.commands, null);
  assert.match(p.notice, /idle agent/);
});

test("adopting a conductor offers a first cue without an error or a send", () => {
  const p = panel("idle","idle");
  const input = value => ({value:()=>value,set_value(){}});
  Object.assign(p,{titleIn:input("Shop"),repoIn:input("/shop"),goalIn:input("Review"),
    form:{conductor:"existing",address:"t8",tab:"tab"},handle:{focus(){}},notice:null});
  p.startOptions = () => ({agents:[{address:"t8",id:"t8",tab:"tab"}]});
  p.act = (commands,_,after) => {
    assert.equal(commands.length,1);
    assert.equal(commands[0]()[0],"init");
    after('{"id":"abc"}');
  };
  p.startEnsemble(cx);
  assert.equal(p.notice,null);
  assert.equal(p.firstCueFor,"abc");
  const hint = drawn(()=>p.firstCueHint(theme));
  assert.ok(hint.some(([m,v])=>m==="child" && v.includes?.("first cue")));
  click(hint,"first-cue-dismiss");
  assert.equal(p.firstCueFor,null);
});

test("empty Graph opens List at the new task field without adding a task", () => {
  const p = panel("idle","idle");
  let focused = false;
  p.newTaskIn = {focus(){ focused = true; }};
  p.snap.me = p.snap.ensemble.conductor = "you";
  const events = drawn(()=>p.taskGraphView(theme,true));
  assert.ok(!events.some(([m,v])=>m==="child" && v==="Cue conductor"));
  click(events,"graph-add-task");
  assert.equal(p.taskView,"list");
  assert.ok(focused);
  assert.equal(p.commands,undefined);
});

test("empty Graph cues the current conductor and keeps addressed drafts", () => {
  const p = panel("idle","idle");
  let body = "", focused = false;
  Object.assign(p,{full:true,tab:"tasks",composer:{value:()=>body,set_value:v=>{body=v;},focus(){focused=true;}}});
  p.snap.me = "you";
  p.snap.ensemble.conductor = "docs";
  for (const draft of ["","Review","@ops Check logs"]) {
    p.tab = "tasks";
    focused = false;
    p.setDraft(draft);
    click(drawn(()=>p.taskGraphView(theme,false)),"graph-cue-conductor");
    assert.equal(p.tab,"cues");
    assert.ok(focused);
    assert.equal(p.draft(),draft.startsWith("@") ? draft : "@docs "+draft);
    assert.equal(p.commands,undefined);
  }
});

test("Graph queues a waiting task only on explicit choice and can cancel it", () => {
  const p = panel("idle","working");
  p.snap = JSON.parse(readFileSync(new URL("../dev/fixtures/busy.json", import.meta.url)));
  p.handle = {focus(){}};
  const k = p.snap.tasks.find(k => k.id === 3);
  Object.assign(k,{reviewer:"qa",review_state:"required"});
  const draw = () => graphDraw(()=>p.taskGraphView(theme,true));
  click(draw(),"node-3");
  nativeChange(draw(),"popover-route-3",true);
  const menu = draw();
  assert.ok(!menu.some(([m,v])=>m==="id" && v==="route-3-qa"));
  assert.equal(p.commands,undefined);
  click(menu,"route-3-engineer");
  assert.deepEqual(p.commands,[["task","route","--ensemble",p.snap.ensemble.id,"--","3","engineer"]]);
  k.auto_to = "engineer";
  p.snap.me = "qa";
  const hasRoute = () => draw().some(([m,v])=>m==="popover" && v==="popover-route-3");
  assert.ok(draw().some(([m,v])=>m==="child" && v==="Queued for engineer"));
  assert.ok(draw().some(([m,v])=>m==="child" && v==="Paused until the agent is free"));
  assert.equal(hasRoute(),false);
  p.snap.me = p.snap.ensemble.conductor;
  nativeChange(draw(),"popover-route-3",true);
  click(draw(),"clear-route-3");
  assert.deepEqual(p.commands,[["task","route","--ensemble",p.snap.ensemble.id,"3","--clear"]]);
  k.state = "claimed";
  assert.equal(hasRoute(),false);
  Object.assign(k,{state:"open",auto_to:"",acceptance:["  "]});
  assert.equal(hasRoute(),false);
  k.acceptance = [];
  assert.equal(hasRoute(),false);
});

test("Graph keeps escalated review evidence visible after the question is answered", () => {
  const p = panel("idle","working");
  p.sel = {kind:"task",key:4};
  p.snap.tasks = [{id:4,state:"claimed",owner:"docs",title:"Ship",reviewer:"qa",review_state:"escalated",
    evidence:"Tests passed",review_note:"Retry failed",rejections:2}];
  p.snap.needs_you = [];
  const events = graphDraw(()=>p.taskGraphView(theme,false));
  for (const text of ["Review · escalated · qa","Tests passed","Retry failed","Needs you · 2 rejections","baton review retry 4 --note TEXT"]) {
    assert.ok(events.some(([m,v])=>m==="child" && v===text),text);
  }
  assert.equal(p.commands,undefined);
});

test("Inspector shows one resume attempt, a persistent stall and the latest reviewer decision", () => {
  const p = panel("stalled","idle");
  p.sel = {kind:"task",key:4};
  const k = {id:4,state:"claimed",owner:"docs",title:"Ship",resume_attempted:true,reviewer:"qa",
    review_state:"revision",review_by:"qa",review_note:"Retry",rejections:1};
  p.snap.tasks = [k];
  p.snap.needs_you = [{type:"stalled",task:4,player:"docs"}];
  const texts = () => graphDraw(()=>p.taskGraphView(theme,false)).filter(([m])=>m==="child").map(([,v])=>v);
  assert.ok(texts().includes("Resume attempted"));
  assert.ok(texts().includes("Stalled · needs you · docs"));
  assert.ok(!texts().includes("Needs you · 2 rejections"));
  Object.assign(k,{state:"done",review_state:"approved",review_by:"you",review_note:"Checked",rejections:2});
  p.snap.needs_you = [];
  assert.ok(texts().includes("Review note · you"));
  assert.ok(!texts().includes("Needs you · 2 rejections"));
  assert.equal(p.commands,undefined);
});

test("List adds an open task with optional acceptance and keeps both drafts on failure", async () => {
  const p = panel("idle","idle");
  const input = value => ({value:()=>value,set_value:v=>{value=v;}});
  p.newTaskIn = input("  --cart  ");
  p.acceptIn = input("  ");
  const commands = [];
  let code = 0;
  p.act = Panel.prototype.act;
  p.baton = async args => { commands.push(args); return {code,stdout:"",stderr:"failed"}; };
  p.refresh = async () => {};
  let pending;
  const submit = () => {
    p.addTask({...cx,spawn:fn=>{pending=fn(cx);}});
    return pending;
  };
  const drafts = () => [p.newTaskIn.value(),p.acceptIn.value()];
  await submit();
  assert.deepEqual(commands,[["task","add","--ensemble","abc","--","--cart"]]);
  assert.deepEqual(drafts(),["",""]);
  p.acceptIn.set_value("  Retry works  ");
  await submit();
  assert.equal(commands.length,1);
  p.newTaskIn.set_value("  Ship  ");
  code = 1;
  await submit();
  assert.deepEqual(commands[1],["task","add","--ensemble","abc","--accept","Retry works","--","Ship"]);
  assert.deepEqual(drafts(),["  Ship  ","  Retry works  "]);
  code = 0;
  await submit();
  assert.deepEqual(drafts(),["",""]);
});

test("Graph requires review only after choosing a reviewer on an unqueued open task", () => {
  const p = panel("idle","idle");
  p.snap.me = "you";
  p.sel = {kind:"task",key:3};
  const k = {id:3,title:"Cart",state:"open",acceptance:["Retry works"]};
  p.snap.tasks = [k];
  const draw = () => graphDraw(()=>p.taskGraphView(theme,true));
  const offered = () => draw().some(([m,v])=>m==="popover" && v==="popover-review-3");
  nativeChange(draw(),"popover-review-3",true);
  const menu = draw();
  assert.equal(p.commands,undefined);
  click(menu,"review-3-docs");
  assert.deepEqual(p.commands,[["review","require","--ensemble","abc","--","3","docs"]]);
  k.auto_to = "docs";
  assert.equal(offered(),false);
  Object.assign(k,{auto_to:"",state:"claimed"});
  assert.equal(offered(),false);
  Object.assign(k,{state:"open",acceptance:[]});
  assert.equal(offered(),false);
  k.acceptance = ["Retry works"];
  p.snap.me = "docs";
  assert.equal(offered(),false);
  p.snap.ensemble.conductor = "docs";
  assert.equal(offered(),true);
});

test("queued inspector accepts idle and done targets unless work or deliveries remain", () => {
  const p = panel("idle","done");
  p.sel = {kind:"task",key:1};
  p.snap.tasks = [{id:1,title:"Ship",state:"open",auto_to:"docs"}];
  const paused = () => graphDraw(()=>p.taskGraphView(theme,false))
    .some(([m,v])=>m==="child" && v==="Paused until the agent is free");
  const target = p.snap.players[0];
  for (const status of ["done","idle"]) {
    Object.assign(target,{status,task:null,undelivered:0});
    assert.equal(paused(),false,status);
    target.task = 2;
    assert.equal(paused(),true);
    Object.assign(target,{task:null,undelivered:1});
    assert.equal(paused(),true);
  }
});

test("Graph labels queued and review nodes even when the task has an owner", () => {
  const p = panel("idle","idle");
  const task = {id:1,title:"Ship",state:"open",auto_to:"docs"};
  p.snap.tasks = [task];
  const check = label => {
    const events = graphDraw(()=>p.taskGraphView(theme,false));
    assert.ok(events.some(([m,v])=>m==="child" && v==="#1 · "+label),label);
    assert.ok(events.some(([m,v])=>m==="tooltip" && v==="#1 Ship · "+label),label);
  };
  check("Queued");
  task.dependencies = [2];
  check("Waiting");
  Object.assign(task,{state:"claimed",owner:"docs",auto_to:"",dependencies:[],review_state:"pending"});
  check("In review");
  task.review_state = "escalated";
  check("Escalated");
});

const sourceCx = {...cx,spawn:fn=>fn(cx)};

function sourcePanel() {
  const p = panel("idle","idle");
  p.input = () => {
    assert.ok(!base.trace, "InputState.new cannot run during render");
    let value = "", change;
    return {value:()=>value, set_value:v=>{ value=v; change?.({},cx); },
      on:(event,fn)=>{ if (event==="change") change=fn; }};
  };
  Object.assign(p,{hub:"box",form:{conductor:"me"},repoIn:p.input(),titleIn:p.input(),goalIn:p.input(),
    startOptions:()=>({repo:"/cart",folders:[],agents:[]}), reads:[]});
  p.titleIn.set_value("Cart");
  p.baton = async args => {
    p.reads.push(args);
    return {code:0,stdout:JSON.stringify({source:{kind:args[args.indexOf("--source")+1],path:args[args.indexOf("--source-path")+1],
      profile:args.includes("--source-profile") ? args[args.indexOf("--source-profile")+1] : undefined},
      items:[{id:"cart",title:"Check\u001b[31m cart",acceptance:["Empty cart"]}],added:1,token:"seen"})};
  };
  return p;
}

test("Muninn discovers names on choice, tests a profile and browses full paths", async () => {
  const p=sourcePanel(), draw=()=>drawn(()=>p.startForm(theme));
  let pending, reply={profiles:["Team","Codex"]};
  p.baton=async args=>{ p.reads.push(args); return {code:0,stdout:JSON.stringify(reply)}; };
  const choose=id=>{ click(draw(),id,{...cx,spawn:fn=>{pending=fn(cx);}}); return pending; };
  draw();
  assert.equal(p.sources,undefined);
  assert.deepEqual(p.reads,[]);
  await choose("source-muninn");
  assert.deepEqual(p.reads,[["source","profiles","--json"]]);
  const d=p.sourceDraft(true);
  assert.equal(d.profile.value(),"");
  await choose("source-profiles");
  d.profile.set_value=name=>{ d.profile.value=()=>name; };
  d.browse={loading:true};
  d.test={loading:true};
  d.review={token:"stale"};
  await choose("source-profile-1");
  assert.equal(d.browse,null);
  assert.equal(d.test,null);
  assert.equal(d.review,null);
  assert.equal(d.profile.value(),"Codex");
  const flags=["--source-profile","Codex"];
  reply={ok:true};
  await choose("source-test");
  assert.deepEqual(p.reads.at(-1),["source","test",...flags,"--json"]);
  assert.ok(draw().some(([m,v])=>m==="child" && v==="Connected."));
  reply={folders:["Plans"],notes:[]};
  await choose("source-browse");
  assert.deepEqual(p.reads.at(-1),["source","browse",...flags,"--json"]);
  reply={folders:[],notes:["Plans/A.md"],next_cursor:"a+b"};
  await choose("source-folder-0");
  const folder=[...flags,"--source-path","Plans"];
  assert.deepEqual(p.reads.at(-1),["source","browse",...folder,"--json"]);
  reply={folders:[],notes:["Plans/B.md"]};
  await choose("source-more");
  assert.deepEqual(p.reads.at(-1),["source","browse",...folder,"--cursor","a+b","--json"]);
  d.review={token:"old"};
  await choose("source-note-1");
  assert.equal(d.muninn.value(),"Plans/B.md");
  assert.equal(d.review,null);
  reply={folders:["Plans"],notes:[]};
  await choose("source-browse");
  reply={folders:[],notes:[]};
  await choose("source-folder-0");
  await choose("source-up");
  assert.deepEqual(p.reads.at(-1),["source","browse",...flags,"--json"]);
  reply={folders:["Plans"],notes:[]};
  await choose("source-browse");
  reply={folders:[],notes:[]};
  await choose("source-folder-0");
  await choose("source-use-folder");
  assert.equal(d.muninn.value(),"Plans");
});

test("saved Muninn discovers once and ignores late results after edits or switching sources", async () => {
  const p=sourcePanel(), draw=()=>drawn(()=>p.pageView(theme));
  let pending;
  const context={...cx,spawn:fn=>{pending=fn(cx);}};
  p.snap.ensemble.task_source={kind:"muninn",profile:"Manual",path:"Plans"};
  p.baton=async args=>{
    p.reads.push(args);
    return {code:0,stdout:JSON.stringify({profiles:[],folders:[],notes:["Old.md"],ok:true})};
  };
  p.openSource(context);
  await pending;
  draw(); draw();
  assert.deepEqual(p.reads,[["source","profiles","--json"]]);
  const d=p.sourceDraft(false);
  assert.equal(d.profile.value(),"Manual");
  click(draw(),"source-browse",context);
  d.profile.set_value("Other");
  d.profile.set_value("Manual");
  await pending;
  assert.ok(!draw().some(([m,v])=>m==="id" && v==="source-note-0"));
  click(draw(),"source-test",context);
  click(draw(),"source-markdown",context);
  await pending;
  click(draw(),"source-muninn",context);
  await pending;
  assert.ok(!draw().some(([m,v])=>m==="child" && v==="Connected."));
});

test("Muninn keeps manual input on errors and only accepts the latest browse on this hub", async () => {
  const p=sourcePanel(), draw=()=>drawn(()=>p.startForm(theme));
  const jobs=[], context={...cx,spawn:fn=>jobs.push(fn(cx))};
  const choose=id=>click(draw(),id,context);
  p.baton=async()=>({code:1,stderr:"baton: profiles unavailable"});
  choose("source-muninn");
  await jobs.pop();
  assert.ok(draw().some(([m,v])=>m==="child" && v==="profiles unavailable"));
  const d=p.sourceDraft(true);
  d.profile.set_value("Manual");
  d.muninn.set_value("Tasks.md");
  const replies=[];
  p.baton=()=>new Promise(resolve=>replies.push(note=>resolve({
    code:0,stdout:JSON.stringify({folders:[],notes:[note]})
  })));
  choose("source-browse");
  choose("source-browse");
  replies[1]("Current.md");
  await jobs.pop();
  replies[0]("Old.md");
  await jobs.pop();
  assert.deepEqual(d.browse.notes,["Current.md"]);
  choose("source-browse");
  replies[2]("Other/Unexpected.md");
  await jobs.pop();
  assert.match(d.browse.error,/Invalid Muninn/);
  assert.equal(d.muninn.value(),"Tasks.md");
  choose("source-browse");
  p.batonIn=p.input();
  const storage=Object.getOwnPropertyDescriptor(globalThis,"localStorage");
  Object.defineProperty(globalThis,"localStorage",{configurable:true,value:{getItem:()=>null}});
  try { p.useHub("other",{...cx,spawn(){}}); }
  finally {
    if (storage) Object.defineProperty(globalThis,"localStorage",storage);
    else delete globalThis.localStorage;
  }
  replies[3]("Late.md");
  await jobs.pop();
  assert.equal(d.browse,null);
});

test("initial start keeps separate source inputs across choices and hubs", () => {
  const p=sourcePanel(), draw=()=>drawn(()=>p.startForm(theme));
  p.snap.ensemble=null;
  click(draw(),"source-muninn",sourceCx);
  draw();
  const d=p.sourceDraft(true);
  d.muninn.set_value("Plans");
  click(draw(),"source-markdown");
  draw();
  d.markdown.set_value("tasks.md");
  p.hub="other";
  click(draw(),"source-markdown");
  draw();
  assert.equal(p.sourceDraft(true).markdown.value(),"");
  p.hub="box";
  click(draw(),"source-muninn",sourceCx);
  draw();
  assert.equal(d.muninn.value(),"Plans");
  assert.equal(d.markdown.value(),"tasks.md");
});

test("an open source form follows saved source changes before rendering", () => {
  const p=sourcePanel(), draw=()=>drawn(()=>p.pageView(theme));
  Object.assign(p,{postsEnsemble:"abc",full:true,replyFields:new Map()});
  p.snap.ensemble.task_source={kind:"markdown",path:"tasks.md"};
  p.openSource(sourceCx);
  draw();
  assert.equal(p.sourceDraft(false).markdown.value(),"tasks.md");
  p.apply({ensemble:{id:"abc",task_source:{kind:"muninn",profile:"Team",path:"Plans"}},posts:[],needs_you:[]},sourceCx);
  draw();
  const d=p.sourceDraft(false);
  assert.equal(d.profile.value(),"Team");
  assert.equal(d.muninn.value(),"Plans");
  d.review={token:"seen"};
  d.profile.set_value("Other");
  assert.equal(d.review,null);
});

test("start reads only on Preview and appends reviewed flags only to init", async () => {
  const p=sourcePanel(), draw=()=>drawn(()=>p.startForm(theme));
  click(draw(),"source-markdown");
  const d=p.sourceDraft(true);
  draw();
  d.markdown.set_value("my plan.md");
  p.startEnsemble(cx);
  assert.equal(p.commands,undefined);
  assert.deepEqual(p.reads,[]);
  await p.previewSource(d,cx);
  const flags=["--source","markdown","--source-path","my plan.md"];
  assert.deepEqual(p.reads,[["source","preview","--json","--cwd","/cart",...flags]]);
  assert.ok(draw().some(([m,v])=>m==="child" && v.includes?.("Check cart")));
  p.startEnsemble(cx);
  assert.deepEqual(p.commands[0](),["init","--title","Cart","--cwd","/cart",...flags,"--source-token","seen"]);
  p.repoIn.set_value("/other");
  assert.throws(p.commands[0],/preview/i);
  p.commands=null;
  p.startEnsemble(cx);
  assert.equal(p.commands,null);
  click(draw(),"source-maestro");
  p.startEnsemble(cx);
  assert.deepEqual(p.commands,[["init","--title","Cart","--cwd","/other"]]);
});

test("existing source reopens without previewing, keeps drafts local and requires fresh preview", async () => {
  const p=sourcePanel();
  p.snap.ensemble.task_source={kind:"muninn",profile:"Team_A",path:"Plans"};
  p.openSource(sourceCx);
  const draw=()=>drawn(()=>p.pageView(theme)), d=p.sourceDraft(false);
  draw();
  assert.equal(d.muninn.value(),"Plans");
  d.profile.set_value("bad-name");
  await p.previewSource(d,cx);
  assert.deepEqual(p.reads,[["source","profiles","--json"]]);
  d.profile.set_value("Team_A");
  await p.previewSource(d,cx);
  const flags=["--ensemble","abc","--source","muninn","--source-path","Plans","--source-profile","Team_A"];
  assert.deepEqual(p.reads,[["source","profiles","--json"],["source","preview","--json",...flags]]);
  click(draw(),"source-apply");
  assert.deepEqual(p.commands[0](),["source","apply",...flags,"--source-token","seen"]);
  p.hub="other";
  assert.throws(p.commands[0],/preview/i);
  p.hub="box";
  d.muninn.set_value("Draft");
  const pending=p.previewSource(d,cx);
  d.muninn.set_value("Changed");
  d.muninn.set_value("Draft");
  await pending;
  assert.ok(!draw().some(([m,v])=>m==="id" && v==="source-apply"));
  p.snap.ensemble={id:"xyz"};
  assert.equal(p.sourceDraft(false).kind,"maestro");
  p.snap.ensemble={id:"abc",task_source:{kind:"muninn",profile:"Team_A",path:"Plans"}};
  p.openSource(sourceCx);
  assert.equal(p.sourceDraft(false).muninn.value(),"Draft");
  click(draw(),"source-clear");
  assert.deepEqual(p.commands[0](),["source","clear","--ensemble","abc"]);
});

test("source conflicts and malformed previews keep drafts and block import", async () => {
  const p=sourcePanel();
  p.openSource(sourceCx);
  const draw=()=>drawn(()=>p.pageView(theme));
  click(draw(),"source-markdown");
  draw();
  const d=p.sourceDraft(false);
  d.markdown.set_value("/plans/cart.md");
  await p.previewSource(d,cx);
  assert.ok(draw().some(([m,v])=>m==="child" && v==="Import tasks"));
  p.baton=async()=>({code:1,stderr:"baton: conflict for cart"});
  await p.previewSource(d,cx);
  assert.ok(draw().some(([m,v])=>m==="child" && v==="conflict for cart"));
  assert.ok(!draw().some(([m,v])=>m==="id" && v==="source-apply"));
  p.baton=async()=>({code:0,stdout:JSON.stringify({items:[],added:0,token:"unchecked"})});
  await p.previewSource(d,cx);
  assert.ok(!draw().some(([m,v])=>m==="id" && v==="source-apply"));
  assert.equal(d.markdown.value(),"/plans/cart.md");
});
