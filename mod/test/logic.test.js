import { test } from "node:test";
import assert from "node:assert/strict";
import * as L from "../logic.js";

test("every status has a symbol and a word, and unknown ones fall back", () => {
  for (const s of ["working", "blocked", "done", "idle", "error", "gone", ""]) {
    assert.ok(L.statusOf(s).symbol && L.statusOf(s).word, s);
  }
  assert.equal(L.statusOf("weird"), L.STATUS[""]);
});

test("a frozen list keeps rows in place, leaves a gap and appends new ones", () => {
  const key = (x) => x.k;
  const before = L.stabilize(null, [{ k: "a" }, { k: "b" }, { k: "c" }], key, false).map((r) => r.key);
  const after = L.stabilize(before, [{ k: "new" }, { k: "c" }, { k: "a" }], key, true);
  assert.deepEqual(after.map((r) => r.key), ["a", "b", "c", "new"]);
  assert.equal(after[1].item, null);
  const thawed = L.stabilize(before, [{ k: "new" }, { k: "c" }], key, false);
  assert.deepEqual(thawed.map((r) => r.key), ["new", "c"]);
});

test("prefill replaces leading mentions and keeps what was typed", () => {
  assert.equal(L.prefill("", "pm"), "@pm ");
  assert.equal(L.prefill("@qa @design ship it", "pm"), "@pm ship it");
  assert.equal(L.prefill("ship it", "pm"), "@pm ship it");
});

test("mentions are required to post", () => {
  assert.ok(L.hasMention("@all standup"));
  assert.ok(L.hasMention("hey @pm"));
  assert.ok(!L.hasMention("mail me at a@b"));
});

test("merging posts keeps old ones, replaces by seq and stays sorted", () => {
  const kept = [{ seq: 1, text: "a" }, { seq: 2, text: "b" }];
  const merged = L.mergePosts(kept, [{ seq: 3, text: "c" }, { seq: 2, text: "B" }]);
  assert.deepEqual(merged.map((p) => p.text), ["a", "B", "c"]);
  assert.equal(L.mergePosts(merged, [], 2).length, 2);
});

test("each needs-you kind gets one action", () => {
  const members = [{ name: "ops", status: "gone" }, { name: "docs", status: "error" }];
  assert.equal(L.needAction({ type: "blocked", member: "qa" }, members).act, "open");
  assert.equal(L.needAction({ type: "post", seq: 1, from: "pm" }, members).act, "reply");
  assert.equal(L.needAction({ type: "idle", member: "design" }, members).act, "assign");
  assert.equal(L.needAction({ type: "error", member: "ops" }, members).act, "revive");
  assert.equal(L.needAction({ type: "error", member: "docs" }, members).act, "open");
});

test("needs text reads like the design", () => {
  assert.equal(L.needText({ type: "blocked", member: "qa", kind: "permission", msg: "run npm test" }), "qa wants permission: run npm test");
  assert.equal(L.needText({ type: "post", from: "pm", text: "@you ship it?" }), "pm: ship it?");
});

test("names are suggested from the role and never collide", () => {
  assert.equal(L.suggestName("Engineer", []), "engineer");
  assert.equal(L.suggestName("engineer", ["engineer", "engineer-2"]), "engineer-3");
  assert.equal(L.suggestName("  ", []), "member");
});

test("starting a crew: you lead, or an agent leads and gets the baton", () => {
  const me = L.startCommands({ title: "T", goal: "", shape: "pair", leader: "me", agent: "codex" });
  assert.deepEqual(me, [["init", "--title", "T"], ["add", "engineer", "--agent", "codex", "--role", "engineer", "--mode", "worktree", "--spawn"]]);
  const agent = L.startCommands({ title: "T", goal: "G", shape: "trio", leader: "agent", agent: "claude" });
  assert.equal(agent.length, 5);
  assert.deepEqual(agent.at(-1), ["pass", "lead"]);
});

test("--crew goes before positional arguments", () => {
  assert.deepEqual(L.withCrew(["cue"], "abc", ["@pm hi"]), ["cue", "--crew", "abc", "@pm hi"]);
  assert.deepEqual(L.withCrew(["cue"], null, ["@pm hi"]), ["cue", "@pm hi"]);
});

test("failures become one line with the fix", () => {
  assert.match(L.explainFailure({ missing: true }).fix, /PATH/);
  const core = L.explainFailure({ code: 1, stderr: "baton: cannot reach herdr-core: hc connect: refused\n  at stack" });
  assert.equal(core.fix, "hc server start");
  assert.equal(core.text, "herdr-core is not reachable: hc connect: refused");
  assert.ok(!core.text.includes("stack"));
  assert.match(L.explainFailure({ version: 2 }).text, /version 2/);
});

test("times", () => {
  const now = Date.parse("2026-12-13T10:30:00Z");
  assert.equal(L.ago("2026-12-13T10:18:00Z", now), "12m");
  assert.equal(L.ago("2026-12-13T08:00:00Z", now), "2h");
  assert.equal(L.progressText(40), "40%");
  assert.equal(L.progressText(null), "");
  assert.equal(L.size(4300), "4.2 KB");
});
