import { test } from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";

// Load the real panel handlers without a desktop window.
const stubs = {
  "gpui-kit": "export class View {} export const div = () => chain, PathBuilder = null;",
  "gpui-base": "export const v_flex = () => chain, h_flex = v_flex, InputState=0, Input=0, ScrollHandle=0, VirtualListScrollHandle=0, v_virtual_list=0, Scrollbar=0;",
  herdr: "export const exec=0, appHome=0, checking=0, run=0, theme=0, panes=0, terminalRows=0, props=0, nextCommand=0, window=0;",
};
const hooks = registerHooks({
  resolve(name, context, next) {
    if (!Object.hasOwn(stubs, name)) return next(name, context);
    const source = `
      export let trace;
      export function capture(events) { trace = events; }
      const chain = new Proxy({}, {get: (_,method) => (...args) => {
        trace?.push([method,args[0]]);
        if (trace && method === "when" && args[0]) args[1](chain);
        return chain;
      }});
    ` + stubs[name];
    return {shortCircuit:true, url:"data:text/javascript," + encodeURIComponent(source)};
  },
});
const {default: Panel} = await import("../main.js");
const {capture} = await import("gpui-kit");
const base = await import("gpui-base");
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

test("an empty inspector preserves the blocked card's terminal refresh", () => {
  const p = panel("blocked","blocked");
  p.preview = () => ["permission?"];
  p.terminalLines(p.snap.players[0]);
  p.inspectorView({});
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
  assert.equal(p.tab,"cues");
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

test("Overview explains why stall detection is off", () => {
  const p = panel("post","working");
  Object.assign(p.snap,{posts:[],needs_you:[],leases:[]});
  p.miniStage = () => null;
  p.bar = () => base.v_flex();
  for (const active of [false,true]) {
    p.snap.ensemble.activity_tracking = active;
    const events = rendered(() => p.overviewView({},true));
    assert.equal(events.some(([method,text])=>method==="child" && typeof text==="string" && text.includes("courier")),!active);
    assert.ok(!events.some(([key,v])=>key==="child" && typeof v==="string" && v.includes("Restart the courier")));
  }
});

test("sidebar Tasks toggles per ensemble and leaves typing and full view alone", t => {
  const saved = new Map();
  globalThis.localStorage = {getItem:k=>saved.get(k),setItem:(k,v)=>saved.set(k,v)};
  t.after(()=>{delete globalThis.localStorage;});
  const p = panel("post","working");
  p.focusMode = false;
  p.snap.tasks = [{id:1,state:"done"},{id:2,state:"open"},{id:3,state:"claimed",owner:"docs",quiet_ms:1}];
  p.snap.needs_you = [{type:"stalled",task:3}];
  p.field = () => null;
  let focused = false;
  p.handle = {is_focused:()=>focused,focus(){}};
  const press = () => p.onKey({key:"t"},cx);
  press();
  assert.equal(saved.size,0);
  focused = true;
  press();
  assert.equal(saved.size,1);
  const labels = () => rendered(()=>p.sidebarTasks({})).filter(([key])=>key==="child").map(e=>e[1]);
  for (const label of ["Tasks 1/3 · open 1 ⌄","Give","Add task","docs · claimed"]) assert.ok(labels().includes(label), label);
  assert.ok(labels().some(v=>typeof v==="string" && v.startsWith("quiet ")));
  const height = () => Math.max(...rendered(()=>p.sidebarTasks({})).filter(([key])=>key==="h").map(e=>e[1]));
  const normal = height();
  p.giveFor = 3;
  assert.equal(height(),normal,"stalled Give belongs to Needs you");
  p.giveFor = 2;
  assert.ok(height() > normal,"open task reserves room for Give choices");
  p.giveFor = null;
  p.snap.ensemble.id = "other";
  assert.ok(labels().includes("Tasks 1/3 · open 1 ›"));
  p.snap.ensemble.id = "abc";
  assert.ok(labels().includes("Give"));
  press();
  assert.ok(!labels().includes("Give"));
  p.full = true;
  press();
  assert.ok(!labels().includes("Give"));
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
