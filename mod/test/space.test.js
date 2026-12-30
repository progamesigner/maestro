import { test } from "node:test";
import assert from "node:assert/strict";
import { registerHooks } from "node:module";

const stubs = {
  "gpui-kit": "export class View {} export const div=0, svg=0, image=0, PathBuilder=0;",
  "gpui-base": "export const v_flex=0, h_flex=0, InputState=0, Input=0, TextareaState=0, Textarea=0, ScrollHandle=0, Popover=0;",
  herdr: `
    export const calls=[], all=[], kept={};
    export const spaces=()=>all, shared=k=>kept[k], setShared=(k,v)=>kept[k]=v;
    export const run=(cmd,args)=>calls.push([cmd,args.id]);
    export const exec=async (path,args,opts)=>{calls.push([args,opts.on]); return {code:0};};
    export const layout=()=>({type:"row",children:[
      {id:"right",content:{mod:"maestro"}},
      {id:"stack",type:"stack",active:"panel",children:[{id:"panel",content:{mod:"maestro"}}]},
      {id:"tools",type:"stack",active:"files",children:[{id:"files"},{id:"other",content:{mod:"maestro"}}]},{content:{tab:"active"}}]});
    export const appHome=0, checking=0, theme=0, panes=()=>[{mod:"maestro",tab:"full"}],
      terminalRows=0, props=0, nextCommand=0, window=()=>({visible:true});
  `,
};
const hooks = registerHooks({
  resolve(name, context, next) {
    if (!Object.hasOwn(stubs, name)) return next(name, context);
    return {shortCircuit:true, url:"data:text/javascript," + encodeURIComponent(stubs[name])};
  },
});
const {default: Panel} = await import("../main.js");
const {calls, all, kept} = await import("herdr");
hooks.deregister();

test("panel launches pass only a space local to the selected core", async () => {
  const p = new Panel();
  p.candidates = () => ["baton"];
  all.push({id:"sp1",machine:null,active:true}, {id:"lab/sp2",machine:"lab"});
  p.hub = "lab";
  await p.baton(["revive","--","writer"]);
  await p.baton(["snapshot"]);
  await p.baton(["init","--title","--conductor"]);
  all.push({id:"lab/sp3",machine:"lab",active:true});
  all[0].active = false;
  await p.baton(["add","--spawn","--","writer"]);
  p.hub = null;
  await p.baton(["init","--conductor","pi"]);
  p.hub = "other";
  await p.baton(["add","--spawn","writer"]);
  assert.deepEqual(calls.splice(0), [
    [["revive","--space","sp2","--","writer"],"lab"],
    [["snapshot"],"lab"],
    [["init","--title","--conductor"],"lab"],
    [["add","--space","sp3","--spawn","--","writer"],"lab"],
    [["init","--space","sp1","--conductor","pi"],undefined],
    [["add","--spawn","writer"],"other"],
  ]);
});

test("switching spaces leaves Maestro closed and returning does not enter full screen", () => {
  const p = new Panel(), cx = {notify() {}, spawn() {}};
  Object.assign(p, {full:true, targetAt:0});
  const home = {id:"sp1",active:true,tabs:[{id:"full",active:true}]};
  all.splice(0,all.length,home);
  p.fillWindow();
  p.fullTick(cx);
  calls.length = 0;
  all[0] = {id:"lab/sp2",machine:"lab",active:true,tabs:[]};
  p.fullTick(cx);
  assert.deepEqual(calls.splice(0), [["layout.show","tools"]]);
  p.fullTick(cx);
  all.length = 0;
  p.fullTick(cx);
  p.fullTick(cx);
  all[0] = home;
  p.fullTick(cx);
  assert.deepEqual(calls, []);
  kept["maestro.target"] = {at:Date.now(),hub:"",ensemble:"abc"};
  p.hub = null;
  p.fullTick(cx);
  assert.deepEqual(calls.splice(0), [["layout.hide","right"],["layout.hide","stack"],["layout.hide","tools"]]);
  p.giveBack();
  assert.deepEqual(calls.splice(0), [["layout.show","right"],["layout.show","stack"],["layout.show","tools"]]);
});
