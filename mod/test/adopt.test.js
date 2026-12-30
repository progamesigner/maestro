import { test } from "node:test";
import assert from "node:assert/strict";
import * as L from "../logic.js";

test("a remote tab uses the hub's terminal id and never starts another agent", () => {
  const spaces = [{id:"s", active:true, machine:null, folder:"/local", tabs:[]},
    {id:"box/s", machine:"box", folder:"/work", tabs:[{id:"box/tab", name:"Cart", active:true}]}];
  const panes = [{tab:"box/tab", terminal:"box/t1", cwd:"/work/cart", status:"idle", app:"codex"}];
  const terminals = [{address:"box/t1",state:"live"}, {address:"t1",state:"live"}];
  const opts = L.startOptions("box", spaces, panes, terminals);
  assert.equal(opts.repo, "");
  assert.deepEqual(opts.folders, ["/work", "/work/cart"]);
  assert.equal(opts.agents[0].address, "box/t1");
  assert.deepEqual(L.startCommands({title:"T",repo:"/work",conductor:"existing",terminal:opts.agents[0].id,goal:""}),
    [["init","--conduct-terminal","t1","--title","T","--cwd","/work","--json"]]);
  spaces[1].active = true;
  assert.equal(L.startOptions("box",spaces,panes,terminals).repo, "/work/cart");
  for (const status of ["working","blocked",null]) {
    assert.equal(L.startOptions("box",spaces,[{...panes[0],status}],terminals).agents.length,0);
  }
  terminals[0].labels = {"maestro.player":"engineer"};
  assert.equal(L.startOptions("box",spaces,panes,terminals).agents.length,0);
  assert.equal(L.startOptions(null,spaces,panes,terminals).agents.length,0);
});
