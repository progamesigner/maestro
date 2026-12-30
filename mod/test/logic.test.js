import { test } from "node:test";
import assert from "node:assert/strict";
import * as L from "../logic.js";

test("every status has a symbol and a word, and unknown ones fall back", () => {
  for (const s of ["working", "blocked", "done", "idle", "error", "gone", "starting", ""]) {
    assert.ok(L.statusOf(s).symbol && L.statusOf(s).word, s);
  }
  assert.equal(L.statusOf("weird"), L.STATUS[""]);
  const words = Object.fromEntries(Object.entries(L.STATUS).map(([k, v]) => [k, `${v.symbol} ${v.word}`]));
  assert.deepEqual(words, { working: "◐ playing", blocked: "! needs you", done: "○ resting", idle: "○ resting",
    error: "✕ error", gone: "⌀ exited", starting: "◌ starting", "": "? no status" });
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
  assert.ok(!L.hasMention("hey @pm"), "baton routes by the names a post starts with");
  assert.ok(!L.hasMention("mail me at a@b"));
});

test("merging posts keeps old ones, replaces by seq and stays sorted", () => {
  const kept = [{ seq: 1, text: "a" }, { seq: 2, text: "b" }];
  const merged = L.mergePosts(kept, [{ seq: 3, text: "c" }, { seq: 2, text: "B" }]);
  assert.deepEqual(merged.map((p) => p.text), ["a", "B", "c"]);
  assert.equal(L.mergePosts(merged, [], 2).length, 2);
});

test("each needs-you kind gets one action", () => {
  const players = [{ name: "ops", status: "gone" }, { name: "docs", status: "error" }];
  assert.equal(L.needAction({ type: "blocked", player: "qa" }, players).act, "open");
  assert.equal(L.needAction({ type: "post", seq: 1, from: "pm" }, players).act, "reply");
  assert.equal(L.needAction({ type: "idle", player: "design" }, players).act, "assign");
  assert.equal(L.needAction({ type: "error", player: "ops" }, players).act, "revive");
  assert.equal(L.needAction({ type: "error", player: "docs" }, players).act, "open");
});

test("an idle player is given the oldest open task in one step, else the task field", () => {
  const tasks = [
    { id: 4, title: "Test the cart", state: "claimed", owner: "qa" },
    { id: 7, title: "Release note", state: "open", owner: "" },
    { id: 3, title: "Empty states", state: "open", owner: "" },
    { id: 1, title: "Plan", state: "done", owner: "pm" },
  ];
  const n = { type: "idle", player: "design", since: "2026-12-13T10:00:00Z" };
  const a = L.needAction(n, [], tasks);
  assert.deepEqual([a.act, a.task.id, a.label], ["give", 3, "Give #3"]);
  assert.equal(L.needAction(n, [], tasks.filter((t) => t.state !== "open")).act, "assign");
  const now = Date.parse("2026-12-13T10:14:00Z");
  assert.equal(L.needText(n, now, tasks), "design is resting for 14m, #3 Empty states is open");
  assert.equal(L.needText(n, now, []), "design is resting for 14m, nothing queued");
});

test("needs show how long they have waited", () => {
  const now = Date.parse("2026-12-13T11:00:00Z");
  assert.equal(L.needWait({ type: "blocked", player: "qa", since: "2026-12-13T10:48:00Z" }, now), "waiting 12m");
  assert.equal(L.needWait({ type: "post", seq: 3, from: "pm", since: "2026-12-13T09:00:00Z" }, now), "waiting 2h");
  assert.equal(L.needWait({ type: "idle", player: "d", since: "2026-12-13T10:00:00Z" }, now), "waiting 1h");
  assert.equal(L.needWait({ type: "error", player: "ops" }, now), "", "no since, no wait");
});

test("only posts to you newer than the mark are announced, oldest first", () => {
  const needs = [
    { type: "blocked", player: "qa" },
    { type: "post", seq: 12, from: "pm", text: "@you b" },
    { type: "post", seq: 9, from: "qa", text: "@you a" },
  ];
  assert.deepEqual(L.postsToAnnounce(needs, 8).map((n) => n.seq), [9, 12]);
  assert.deepEqual(L.postsToAnnounce(needs, 9).map((n) => n.seq), [12]);
  assert.deepEqual(L.postsToAnnounce(needs, 12), []);
});

test("needs text reads like the design", () => {
  assert.equal(L.needText({ type: "blocked", player: "qa", kind: "permission", msg: "run npm test" }), "qa wants permission: run npm test");
  assert.equal(L.needText({ type: "post", from: "pm", text: "@you ship it?" }), "pm: ship it?");
});

test("names are suggested from the role and never collide", () => {
  assert.equal(L.suggestName("Engineer", []), "engineer");
  assert.equal(L.suggestName("engineer", ["engineer", "engineer-2"]), "engineer-3");
  assert.equal(L.suggestName("  ", []), "player");
});

test("starting an ensemble: you conduct an empty one; an agent conductor starts with init --conductor", () => {
  assert.deepEqual(L.startCommands({ title: "T", goal: "", repo: "~/src/shop", conductor: "me", agent: "codex" }),
    [["init", "--title", "T", "--cwd", "~/src/shop"]]);
  assert.deepEqual(L.startCommands({ title: "T", goal: "G", repo: "/r", conductor: "agent", agent: "pi" }),
    [["init", "--conductor", "pi", "--title", "T", "--goal", "G", "--cwd", "/r", "--json"]]);
});

test("the new ensemble's id comes from init --json, or from its text before --json exists", () => {
  assert.equal(L.ensembleFromInit('{"ensemble":"8c7a77","title":"T","conductor":"conductor","players":[],"courier":"t9"}'), "8c7a77");
  assert.equal(L.ensembleFromInit('{"id":"abc123"}'), "abc123");
  assert.equal(L.ensembleFromInit("Ensemble 7398ef (E2E panel) started as a pair; conductor leads it.\nPosted the goal to conductor (#1)."), "7398ef");
  assert.equal(L.ensembleFromInit("nothing useful"), null);
});

test("a baton without --json gets the same command again, without the flag", () => {
  const cmd = ["init", "--conductor", "claude", "--title", "T", "--json"];
  assert.deepEqual(L.withoutJson(cmd, { stderr: "flag provided but not defined: -json\nUsage…" }), cmd.slice(0, -1));
  assert.equal(L.withoutJson(cmd, { stderr: "baton: --conductor needs --goal" }), null, "other failures are not retried");
  assert.equal(L.withoutJson(["cue", "--", "@pm hi"], { stderr: "flag provided but not defined: -json" }), null);
});

test("a timeout never runs the action again with another baton", async () => {
  const calls = [];
  const run = async (path) => {
    calls.push(path);
    throw new Error(`\`herdr.exec\`: ${path} took longer than 120 s and was stopped`);
  };
  await assert.rejects(L.runFirst(["/a/baton", "/b/baton", "baton"], run), (e) => e.timeout && !e.missing);
  assert.deepEqual(calls, ["/a/baton"]);
  assert.match(L.explainFailure({ timeout: true, message: "/a/baton took longer than 120 s and was stopped" }).text, /did not answer in time \(120 s\)/);
});

test("only a baton that cannot start passes on to the next path", async () => {
  const calls = [];
  const run = async (path) => {
    calls.push(path);
    if (path !== "baton") throw new Error(`\`herdr.exec\`: cannot run ${path}: No such file or directory (os error 2)`);
    return { code: 0, stdout: "ok", stderr: "" };
  };
  assert.deepEqual(await L.runFirst(["/a/baton", "/b/baton", "baton"], run), { path: "baton", result: { code: 0, stdout: "ok", stderr: "" } });
  assert.deepEqual(calls, ["/a/baton", "/b/baton", "baton"]);
  await assert.rejects(L.runFirst(["/a/baton"], run), (e) => e.missing === true);
  const other = L.runFirst(["/a", "/b"], async () => { throw new Error("`herdr.exec`: machine m1 cannot be reached"); });
  await assert.rejects(other, (e) => !e.missing && !e.timeout && /cannot be reached/.test(e.message));
});

test("a hub without baton on its PATH passes on to ~/.local/bin/baton", async () => {
  const calls = [];
  const run = async (path) => {
    calls.push(path);
    if (path === "baton") throw new Error("cannot start baton: No such file or directory (os error 2)");
    return { code: 0, stdout: "ok", stderr: "" };
  };
  assert.equal((await L.runFirst(L.batonCandidates({ hub: "m1" }), run)).path, ".local/bin/baton");
  assert.deepEqual(calls, ["baton", ".local/bin/baton"]);
  assert.equal(L.execFailure(new Error("cannot start baton: program not found")), "missing");
  assert.equal(L.execFailure(new Error("cannot start baton: boom (os error 32)")), "other");
});

test("a baton that Windows cannot find or open counts as missing", () => {
  const dir = "C:\\Users\\A B\\.config\\herdr-app/mods/maestro/bin/baton";
  for (const n of [2, 3, 5]) {
    assert.equal(L.execFailure(new Error(`cannot run ${dir}: 系統找不到指定的路徑。 (os error ${n})`)), "missing", n);
  }
  assert.equal(L.execFailure(new Error("cannot run baton: boom (os error 32)")), "other");
});

test("the user's text is always last, right after --, so it never reads as a flag", () => {
  for (const args of [
    L.cueArgs("c1", "-1 @pm"),
    L.taskAddArgs("c1", "qa", "--dry-run support"),
    L.addArgs("c1", "-v", { agent: "codex", role: "--note=x", mode: "shared" }),
  ]) {
    assert.equal(args.at(-2), "--");
    assert.equal(args.indexOf("--"), args.length - 2);
  }
  assert.deepEqual(L.cueArgs("c1", "@pm hi"), ["cue", "--ensemble", "c1", "--", "@pm hi"]);
  assert.deepEqual(L.taskAddArgs("c1", "qa", "-v flag"), ["task", "add", "--ensemble", "c1", "--to", "qa", "--", "-v flag"]);
});

test("moving the selection retargets only a draft with no words yet", () => {
  assert.equal(L.retarget("@pm ", "design"), "@design ");
  assert.equal(L.retarget("@pm @qa", "design"), "@design ");
  assert.equal(L.retarget("@pm ship the cart behind the flag", "qa"), "@pm ship the cart behind the flag");
  assert.equal(L.retarget("@pm @qa ship it now", "design"), "@pm @qa ship it now");
  assert.equal(L.retarget("", "design"), "");
  assert.equal(L.retarget("notes to self", "design"), "notes to self");
});

test("clicking a player addresses a draft only when it has no words for someone else", () => {
  assert.equal(L.addressTo("", "qa"), "@qa ");
  assert.equal(L.addressTo("ship it", "qa"), "@qa ship it");
  assert.equal(L.addressTo("@pm ", "qa"), "@qa ");
  assert.equal(L.addressTo("@pm ship it", "qa"), "@pm ship it");
});

test("baton peek runs only for a drawn inspector, with the window visible, every 3 s", () => {
  const now = 100000;
  assert.equal(L.shouldPeek({ want: null, visible: true, now }), false, "no inspector drawn");
  assert.equal(L.shouldPeek({ want: "qa", visible: false, now }), false, "window hidden");
  assert.equal(L.shouldPeek({ want: "qa", visible: true, peeking: true, now }), false, "one at a time");
  assert.equal(L.shouldPeek({ want: "qa", visible: true, peeked: { name: "qa", at: now - 1000 }, now }), false);
  assert.equal(L.shouldPeek({ want: "qa", visible: true, peeked: { name: "qa", at: now - 3000 }, now }), true);
  assert.equal(L.shouldPeek({ want: "qa", visible: undefined, peeked: { name: "pm", at: now }, now }), true, "no window info: run");
});

test("via is shown as 'via t7' only when baton sent one", () => {
  assert.equal(L.viaText({ via: "t7" }), "via t7");
  assert.equal(L.viaText({ via: "" }), "");
  assert.equal(L.viaText({}), "");
});

test("doctor is asked once per failure of an ensemble, never about a missing baton", () => {
  const fail = { code: 1 };
  let { next: d, ask } = L.doctorOnRefresh(L.DOCTOR_IDLE, fail, "cannot reach herdr-core", "a1");
  assert.equal(ask, 1, "a new failure asks");
  ({ next: d, ask } = L.doctorOnRefresh(d, fail, "cannot reach herdr-core", "a1"));
  assert.equal(ask, null, "the same failure again does not");
  ({ ask } = L.doctorOnRefresh(d, fail, "cannot reach herdr-core", "b2"));
  assert.notEqual(ask, null, "the same text for another ensemble asks again");
  ({ ask } = L.doctorOnRefresh(d, fail, "no ensemble a1", "a1"));
  assert.notEqual(ask, null, "another failure asks again");
  const gone = L.doctorOnRefresh(d, { missing: true }, "baton was not found.", "a1");
  assert.equal(gone.ask, null, "no baton to ask");
  assert.equal(gone.next.key, null);
});

test("an answer about an earlier failure never replaces the current one, even with the same text", () => {
  const fail = { code: 1 };
  const old = [{ state: "fail", name: "core", detail: "old", fix: "" }];
  const fresh = [{ state: "fail", name: "core", detail: "fresh", fix: "" }];
  // Failure F asks run 1; a good refresh clears it; F again asks run 2; run 2 answers before run 1.
  let { next: d, ask: first } = L.doctorOnRefresh(L.DOCTOR_IDLE, fail, "F", "a1");
  ({ next: d } = L.doctorOnRefresh(d, null, "", "a1"));
  let second;
  ({ next: d, ask: second } = L.doctorOnRefresh(d, fail, "F", "a1"));
  assert.notEqual(first, second);
  d = L.doctorOnAnswer(d, second, fresh);
  d = L.doctorOnAnswer(d, first, old);
  assert.deepEqual(d.problems, fresh);
  // An answer after the failure cleared is dropped too, and so is an empty one.
  let late;
  ({ next: d, ask: late } = L.doctorOnRefresh(d, fail, "G", "a1"));
  ({ next: d } = L.doctorOnRefresh(d, null, "", "a1"));
  assert.equal(L.doctorOnAnswer(d, late, fresh).problems, null);
  assert.equal(L.doctorOnAnswer(L.doctorOnRefresh(d, fail, "H", "a1").next, d.gen + 1, []).problems, null);
});

test("doctor --json gives its failures first, cleaned, and nothing for other output", () => {
  const out = JSON.stringify({ checks: [
    { name: "hc", state: "ok", detail: "hc 0.4", fix: "" },
    { name: "ensemble", state: "warn", detail: "no open ensemble", fix: "baton init --title T" },
    { name: "core", state: "fail", detail: "cannot reach\u001b[31m herdr-core", fix: "hc server start" },
  ] });
  assert.deepEqual(L.doctorProblems(out), [
    { state: "fail", name: "core", detail: "cannot reach herdr-core", fix: "hc server start" },
    { state: "warn", name: "ensemble", detail: "no open ensemble", fix: "baton init --title T" },
  ]);
  assert.equal(L.doctorProblems("usage: baton doctor"), null);
  assert.equal(L.doctorProblems("{}"), null);
  assert.deepEqual(L.doctorProblems('{"checks":[{"name":"hc","state":"ok"}]}'), []);
});

test("hidden, the loop keeps waiting only when posts to you can still notify", () => {
  assert.equal(L.shouldPoll({ visible: true, canNotify: false }), true);
  assert.equal(L.shouldPoll({ visible: undefined, canNotify: false }), true, "no window info");
  assert.equal(L.shouldPoll({ visible: false, canNotify: false }), false);
  assert.equal(L.shouldPoll({ visible: false, canNotify: true }), true);
});

test("notifications of closed ensembles and answered posts are taken down", () => {
  assert.deepEqual(L.parseTag("post-6e6ceb-12"), { ensemble: "6e6ceb", seq: 12 });
  assert.equal(L.parseTag("other"), null);
  const tags = new Set(["post-aaa111-3", "post-aaa111-4", "post-bbb222-9", "post-ccc333-1", "junk"]);
  // aaa111 is shown and #4 still needs you; bbb222 is open but not shown; ccc333 closed.
  assert.deepEqual(L.staleTags(tags, ["aaa111", "bbb222"], "aaa111", [4]).sort(), ["junk", "post-aaa111-3", "post-ccc333-1"]);
  assert.deepEqual(L.staleTags(tags, [], null, []).length, 5, "no ensemble open: all go");
});

test("a baton without task give is recognised by its usage line", () => {
  const usage = 'baton: usage: baton task add "title" [--to NAME] | claim N | done N [--note TEXT] | drop N | list [--json]';
  assert.equal(L.lacksTaskGive({ code: 2, stderr: usage }), true);
  assert.equal(L.lacksTaskGive({ code: 2, stderr: usage.replace("| list", "| give N NAME | list") }), false);
  assert.equal(L.lacksTaskGive({ code: 1, stderr: "baton: task 3 is not open" }), false);
});

test("baton peek --json gives the preview lines, cleaned", () => {
  assert.deepEqual(L.peekLines('{"player":"qa","terminal":"t3","status":"working","lines":["\\u001b[1mclaude\\u001b[0m","ok  "]}'), ["claude", "ok"]);
  assert.equal(L.peekLines("baton: no player qa"), null);
  assert.equal(L.peekLines('{"player":"qa"}'), null);
});

test("a draft keeps its words but not the old ensemble's names", () => {
  assert.equal(L.draftForNewEnsemble("@engineer take the tests"), "take the tests");
  assert.equal(L.draftForNewEnsemble("@engineer "), "");
});

test("a hovered row that is no longer drawn stops freezing its list", () => {
  const kept = L.pruneHovered(new Set(["pm", "gone"]), ["pm", "qa"]);
  assert.deepEqual([...kept], ["pm"]);
});

test("--ensemble goes before positional arguments", () => {
  assert.deepEqual(L.withEnsemble(["cue"], "abc", ["@pm hi"]), ["cue", "--ensemble", "abc", "@pm hi"]);
  assert.deepEqual(L.withEnsemble(["cue"], null, ["@pm hi"]), ["cue", "@pm hi"]);
});

test("core recovery uses the command quoted by doctor on the selected hub", () => {
  for (const fix of ["hc server start", String.raw`'/opt/Dev  team'\''s tools/hc' server start`]) {
    const checks = [{ name: "core", state: "fail", fix }];
    assert.equal(L.doctorProblems(JSON.stringify({ checks }))[0].fix, fix);
  }
});

test("failures become one line with the fix", () => {
  assert.match(L.explainFailure({ missing: true }).fix, /PATH/);
  const core = L.explainFailure({ code: 1, stderr: "baton: cannot reach herdr-core: hc connect: connection refused\n  at stack" });
  assert.equal(core.fix, "baton doctor");
  assert.ok(!core.text.includes("stack"));
  assert.equal(L.explainFailure({ code: 1, stderr: "baton: hc connect ended: EOF" }).fix, "baton doctor");
  assert.match(L.explainFailure({ code: 1, stderr: 'baton: start hc connect: exec: "hc": executable file not found in $PATH' }).fix, /Install herdr-core/);
  assert.match(L.explainFailure({ version: 2 }).text, /version 2/);
});

test("errors that only mention a core or a connection are not called unreachable", () => {
  for (const stderr of ["baton: no ensemble 6e6ceb on this core", "baton: lease src/score/** is held by qa", "baton: reconnect the player first"]) {
    const f = L.explainFailure({ code: 1, stderr });
    assert.equal(f.fix, "", stderr);
    assert.ok(!/not reachable/.test(f.text), stderr);
  }
});

test("escape sequences, control characters and bidi overrides never reach the screen", () => {
  assert.equal(L.clean("a\x1b[31mred\x1b[0m b"), "ared b");
  assert.equal(L.clean("x\x1b]52;c;cm0gLXJm\x07y"), "xy");
  assert.equal(L.clean("x\x1bP+q54\x1b\\y"), "xy");
  assert.equal(L.clean("a\u202eexe.txt\u202c\u2066b\u2069"), "aexe.txtb");
  assert.equal(L.clean("a\x00\x07\x7f\x9bb\r\nc\td"), "ab\nc\td");
  assert.equal(L.clean("<b>stays text</b>"), "<b>stays text</b>");
  assert.equal(L.clean("a\u200bb\u200c\u200dc\u061cd\u2028e\u2029f\ufeffg"), "abcdefg");
});

test("times", () => {
  const now = Date.parse("2026-12-13T10:30:00Z");
  assert.equal(L.ago("2026-12-13T10:18:00Z", now), "12m");
  assert.equal(L.ago("2026-12-13T08:00:00Z", now), "2h");
  assert.equal(L.progressText(40), "40%");
  assert.equal(L.progressText(null), "");
  assert.equal(L.size(4300), "4.2 KB");
});

test("a hub's terminals are named with its machine; this computer's stay bare", () => {
  assert.equal(L.hubAddress(null, "t3"), "t3");
  assert.equal(L.hubAddress("garchomp", "t3"), "garchomp/t3");
  assert.equal(L.hubAddress("garchomp", ""), "");
  assert.equal(L.hubAddress("garchomp", "garchomp/t3"), "garchomp/t3");
});

test("baton is looked for on the hub, not in this computer's mod folder", () => {
  const local = L.batonCandidates({ hub: null, prop: "/p/baton", saved: "/s/baton", bundled: "/m/bin/baton-darwin-arm64", dir: "/m/bin" });
  assert.deepEqual(local, ["/p/baton", "/s/baton", "/m/bin/baton-darwin-arm64", "/m/bin/baton", "baton"]);
  const remote = L.batonCandidates({ hub: "garchomp", prop: "/p/baton", saved: "/opt/baton", bundled: "/m/bin/baton-darwin-arm64", dir: "/m/bin" });
  assert.deepEqual(remote, ["/opt/baton", "baton", ".local/bin/baton"]);
  assert.deepEqual(L.batonCandidates({ hub: "garchomp" }), ["baton", ".local/bin/baton"]);
});

test("the hub menu offers the shown space first, then this computer and each machine, and keeps a hub that went away", () => {
  const ms = [{ name: null, layout: "ready" }, { name: "garchomp", layout: "ready" }, { name: "vps", layout: "unavailable" }];
  assert.deepEqual(L.hubChoices(ms, null), [
    { choice: null, label: "Shown space", offline: false },
    { choice: "", label: "This computer", offline: false },
    { choice: "garchomp", label: "garchomp", offline: false },
    { choice: "vps", label: "vps", offline: true },
  ]);
  assert.deepEqual(L.hubChoices([], "old").map((c) => [c.choice, c.offline]), [[null, false], ["", false], ["old", true]]);
  assert.equal(L.hubChoices([], "").length, 2);
});

test("with no hub chosen the panel follows the machine of the shown space", () => {
  const spaces = [{ active: false, machine: "vps" }, { active: true, machine: "box" }];
  assert.equal(L.pickHub(null, spaces), "box");
  assert.equal(L.pickHub(undefined, [{ active: true, machine: null }]), null);
  assert.equal(L.pickHub(null, []), null);
  assert.equal(L.pickHub("", spaces), null);
  assert.equal(L.pickHub("vps", spaces), "vps");
});

test("a missing baton on a hub says where to install it", () => {
  assert.match(L.explainFailure({ missing: true }, "garchomp").text, /garchomp/);
  assert.match(L.explainFailure({ missing: true }, "garchomp").fix, /garchomp/);
  assert.match(L.explainFailure({ missing: true }).fix, /mods\/maestro\/bin/);
});

test("a blocked player needs you, in the status's own words", () => {
  assert.equal(L.needText({ type: "blocked", player: "qa", kind: "question", msg: "which flag?" }), "qa needs you: question: which flag?");
  assert.equal(L.needText({ type: "blocked", player: "qa", kind: "permission", msg: "run npm test" }), "qa wants permission: run npm test");
});

test("the full view has three tabs on keys 1 to 3", () => {
  assert.deepEqual(L.TABS.map((k) => L.tabLabel(k)), ["Tasks", "Stage", "Cues"]);
  assert.deepEqual(["1", "2", "3"].map(L.tabForKey), L.TABS);
  assert.equal(L.tabForKey("4"), null);
});

test("the strip shows the oldest item of the most urgent kind", () => {
  const needs = [
    { type: "blocked", player: "a", since_ms: 300 },
    { type: "blocked", player: "b", since_ms: 100 },
    { type: "blocked", player: "c", since_ms: 0 },
    { type: "post", seq: 4, from: "pm", since_ms: 50 },
  ];
  assert.equal(L.needsHead(needs).player, "b");
  assert.equal(L.needsHead(needs, "post:4").seq, 4, "a held item keeps its place");
  assert.equal(L.needsHead(needs, "post:9").player, "b", "a resolved held item lets go");
  assert.equal(L.needsHead([]), null);
  assert.equal(L.needsHead([{ type: "error", player: "x", since_ms: 0 }]).player, "x");
});

test("the full view is shown only when its tab is the shown tab of the shown space", () => {
  const panes = [{ pane: "p1", mod: "maestro", tab: "tb2" }, { pane: "p2", terminal: "t1", tab: "tb1" }];
  const spaces = (activeTab, activeSpace = true) => [{ active: activeSpace, tabs: [{ id: "tb1", active: activeTab === "tb1" }, { id: "tb2", active: activeTab === "tb2" }] }];
  assert.equal(L.fullTab(panes, "maestro"), "tb2");
  assert.equal(L.fullTab(panes, "other"), null);
  assert.equal(L.tabShown("tb2", spaces("tb2"), true), true);
  assert.equal(L.tabShown("tb2", spaces("tb1"), true), false);
  assert.equal(L.tabShown("tb2", spaces("tb2", false), true), false);
  assert.equal(L.tabShown("tb2", spaces("tb2"), false), false);
  assert.equal(L.tabShown(null, spaces("tb2"), true), false);
});

test("the Cues tab filters by who it is to, what is unanswered, tasks and one player", () => {
  const p = (seq, from, to, text = "hi") => ({ seq, from, to, text });
  const posts = [
    p(1, "pm", ["you"], "@you which flag?"),
    p(2, "you", ["pm"], "@pm the old one"),
    p(3, "qa", ["you"], "@you can I skip e2e?"),
    p(4, "pm", ["api"], "task #1 is yours: Cart reducer"),
    p(5, "api", ["all"], "@all reducer done"),
    p(6, "eng", ["you", "pm"], "@you @pm lease?"),
    p(7, "you", ["all"], "@all thanks"),
  ];
  const seqs = (f) => L.cueFilter(posts, f, "you").map((x) => x.seq);
  assert.deepEqual(seqs("all"), [1, 2, 3, 4, 5, 6, 7]);
  assert.deepEqual(seqs("me"), [1, 3, 5, 6]);
  assert.deepEqual(seqs("unanswered"), [3, 6], "#1 got a reply to pm; an @all answers no one");
  assert.deepEqual(seqs("tasks"), [4]);
  assert.deepEqual(seqs("p:pm"), [1, 2, 4, 6]);
  assert.deepEqual(seqs("p:api"), [4, 5], "@all counts only for the sender");
});

test("a jump in sequence numbers asks the log for what the snapshot skipped", () => {
  const s = (...n) => n.map((seq) => ({ seq }));
  assert.equal(L.gapSince(s(1, 2, 3), s(4, 5)), null);
  assert.equal(L.gapSince(s(1, 2, 3), s(150, 151)), 3);
  assert.equal(L.gapSince([], s(150)), null, "a first read has nothing to fill");
  assert.equal(L.gapSince(s(1, 2), []), null);
});

test("Load older widens the window by doubling it", () => {
  assert.equal(L.olderWindow(0), 200);
  assert.equal(L.olderWindow(120), 200);
  assert.equal(L.olderWindow(200), 400);
  assert.equal(L.olderWindow(400), 800);
});

test("a full view keeps every cue it has read", () => {
  const many = Array.from({ length: 900 }, (_, i) => ({ seq: i + 1 }));
  assert.equal(L.mergePosts([], many).length, 500);
  assert.equal(L.mergePosts([], many, Infinity).length, 900);
});

test("a baton too old for the panel's flags is named as such", () => {
  const old = L.explainFailure({ code: 2, stderr: "flag provided but not defined: -ensemble\nUsage of snapshot:" }, "vps");
  assert.equal(old.text, "baton on vps is older than this panel.");
  assert.match(old.fix, /Update baton on vps/);
  assert.equal(L.explainFailure({ code: 2, stderr: "flag provided but not defined: -ensemble" }).text, "baton is older than this panel.");
  assert.equal(L.explainFailure({ code: 1, stderr: "flag provided but not defined: -bogus" }).text, "flag provided but not defined: -bogus");
});

test("the remove confirmation says what happens to leases, terminal and worktree", () => {
  const live = L.removeNote({ name: "api", mode: "shared", status: "working", terminal: "t1" });
  assert.match(live, /^Remove api from the ensemble\? Its leases are freed\./);
  assert.match(live, /If baton started its terminal, baton ends it; a terminal bound with --terminal keeps running\./);
  assert.doesNotMatch(live, /worktree/);
  const gone = L.removeNote({ name: "qa", mode: "worktree", status: "gone", terminal: "t2" });
  assert.doesNotMatch(gone, /--terminal/, "an exited terminal has nothing to end");
  assert.match(gone, /Its worktree and branch stay\./);
});

test("a terminal screen with no text counts as unread, so the panel peeks instead", () => {
  const row = (s) => ({ cells: [...s].map((text) => ({ text })) });
  assert.deepEqual(L.screenLines([row("hi  "), row("there"), row("   "), row("")]), ["hi", "there"]);
  assert.equal(L.screenLines([row("  "), row("")]), null);
  assert.equal(L.screenLines([]), null);
});

test("tasks fall into Open, In progress and Done, and a claimed task whose owner is gone stands out", () => {
  const players = [{ name: "api", status: "working" }, { name: "qa", status: "gone" }];
  const tasks = [
    { id: 1, title: "a", state: "claimed", owner: "api" },
    { id: 2, title: "b", state: "open" },
    { id: 3, title: "c", state: "claimed", owner: "qa" },
    { id: 4, title: "d", state: "done", owner: "api" },
    { id: 5, title: "e", state: "claimed", owner: "old" },
    { id: 6, title: "f", state: "claimed", owner: "you" },
  ];
  const cols = L.taskColumns(tasks, players);
  assert.deepEqual(cols.map((c) => [c.key, c.label, c.items.map((i) => i.task.id)]),
    [["open", "Open", [2]], ["claimed", "In progress", [1, 3, 5, 6]], ["done", "Done", [4]]]);
  const by = Object.fromEntries(cols[1].items.map((i) => [i.task.id, [i.status, i.stale]]));
  assert.deepEqual(by, { 1: ["working", null], 3: ["gone", "qa exited"], 5: [null, "old left the ensemble"], 6: [null, null] });
});

test("each task state offers its own actions", () => {
  assert.deepEqual(L.taskActions({ state: "open" }), ["give"]);
  assert.deepEqual(L.taskActions({ state: "claimed" }), ["give", "drop"]);
  assert.deepEqual(L.taskActions({ state: "done" }), ["reopen"]);
});

test("task and lease commands name the ensemble and end flags before their arguments", () => {
  assert.deepEqual(L.taskAddArgs("c1", "", "Empty states"), ["task", "add", "--ensemble", "c1", "--", "Empty states"]);
  assert.deepEqual(L.taskAddArgs("c1", "qa", "Tests"), ["task", "add", "--ensemble", "c1", "--to", "qa", "--", "Tests"]);
  assert.deepEqual(L.taskArgs("c1", "give", 3, "api"), ["task", "give", "--ensemble", "c1", "--", "3", "api"]);
  assert.deepEqual(L.taskArgs("c1", "drop", 3), ["task", "drop", "--ensemble", "c1", "--", "3"]);
  assert.deepEqual(L.leaseBreakArgs("c1", "-x/**"), ["lease", "break", "--ensemble", "c1", "--glob", "--", "-x/**"]);
});

test("a lease counts down to its end", () => {
  const now = Date.parse("2026-12-15T10:00:00Z");
  assert.equal(L.leaseLeft("2026-12-15T13:12:30Z", now), "3h 12m");
  assert.equal(L.leaseLeft("2026-12-15T10:04:05Z", now), "4m 05s");
  assert.equal(L.leaseLeft("2026-12-15T10:00:09Z", now), "9s");
  assert.equal(L.leaseLeft("2026-12-15T09:59:00Z", now), "ending");
  assert.equal(L.leaseLeft("2026-12-17T11:00:00Z", now), "2d 1h");
});

test("stage seats stay inside the stage, apart, with the conductor before the players and you in front", () => {
  for (const n of [0, 1, 2, 5, 7, 8, 12, 20]) {
    const players = Array.from({ length: n }, (_, i) => `p${i}`);
    const at = L.seatLayout(["conductor", ...players], "conductor", 1100, 620);
    const seats = Object.entries(at);
    assert.equal(seats.length, n + 2, `${n}: every player, the conductor and you`);
    for (const [name, p] of seats) {
      const { w: SW, h: SH } = L.boxOf(p);
      assert.ok(p.x >= SW / 2 && p.x <= 1100 - SW / 2 && p.y >= SH / 2 && p.y <= 620 - SH / 2, `${n}: ${name} inside`);
      assert.equal(p.shape, at.you.shape, `${n}: ${name} matches the others`);
    }
    for (let i = 0; i < seats.length; i++) for (let j = i + 1; j < seats.length; j++) {
      const [a, b] = [seats[i][1], seats[j][1]];
      assert.ok(Math.abs(a.x - b.x) >= L.boxOf(a).w || Math.abs(a.y - b.y) >= L.boxOf(a).h, `${n}: ${seats[i][0]} and ${seats[j][0]} overlap`);
    }
    assert.ok(at.you.y > at.conductor.y, `${n}: you sit in front of the conductor`);
    for (const p of players) assert.ok(at[p].y < at.conductor.y, `${n}: ${p} sits behind the conductor`);
    assert.equal(L.seatShape(n), n >= 8 ? "grid" : "arc");
    // Circles while the arc has room for them; chips in rows once it does not.
    if (n <= 5) assert.equal(at.you.shape, "circle", `${n}: circles`);
    if (n >= 8) assert.equal(at.you.shape, "chip", `${n}: chips`);
  }
});

test("a narrow stage still keeps seats apart", () => {
  const at = L.seatLayout(["conductor", "a", "b", "c", "d", "e", "f"], "conductor", 520, 420);
  const seats = Object.values(at);
  for (let i = 0; i < seats.length; i++) for (let j = i + 1; j < seats.length; j++) {
    assert.ok(Math.abs(seats[i].x - seats[j].x) >= L.boxOf(seats[i]).w || Math.abs(seats[i].y - seats[j].y) >= L.boxOf(seats[i]).h);
  }
});

test("stage edges put players blocked on you first, then cue counts per pair from the last 30 minutes", () => {
  const now = Date.parse("2026-12-15T10:00:00Z");
  const at = (min) => new Date(now - min * 60000).toISOString();
  const snap = {
    needs_you: [{ type: "blocked", player: "qa" }, { type: "post", seq: 9, from: "pm" }],
    posts: [
      { seq: 1, from: "pm", to: ["api"], at: at(45) },
      { seq: 2, from: "pm", to: ["api", "qa"], at: at(20) },
      { seq: 3, from: "pm", to: ["api"], at: at(5) },
      { seq: 4, from: "api", to: ["pm"], at: at(4) },
      { seq: 5, from: "you", to: ["all"], at: at(3) },
      { seq: 6, from: "you", to: ["design"], at: at(2) },
    ],
  };
  assert.deepEqual(L.stageEdges(snap, { now }), [
    { from: "qa", to: "you", count: 0, blocked: true },
    { from: "pm", to: "api", count: 2, blocked: false },
    { from: "pm", to: "qa", count: 1, blocked: false },
    { from: "api", to: "pm", count: 1, blocked: false },
    { from: "you", to: "design", count: 1, blocked: false },
  ]);
  assert.deepEqual(L.stageEdges(snap, { now, only: "api" }).map((e) => `${e.from}>${e.to}`), ["pm>api", "api>pm"]);
  assert.equal(L.stageEdges(snap, { now, cap: 2 }).length, 2);
});

test("new cues fly from sender to each recipient, at most three a pair, and none on a first look", () => {
  const posts = [
    { seq: 4, from: "pm", to: ["api"] },
    ...[5, 6, 7, 8].map((seq) => ({ seq, from: "pm", to: ["api", "qa"] })),
    { seq: 9, from: "you", to: ["all"] },
  ];
  assert.deepEqual(L.flightsFor(null, posts), []);
  const f = L.flightsFor(4, posts);
  assert.deepEqual(f.map((x) => `${x.seq}:${x.from}>${x.to}`), ["5:pm>api", "5:pm>qa", "6:pm>api", "6:pm>qa", "7:pm>api", "7:pm>qa"]);
});

test("motion is Full unless set to Reduced or Off", () => {
  assert.deepEqual(L.MOTIONS, ["full", "reduced", "off"]);
  assert.equal(L.motionOf(null), "full");
  assert.equal(L.motionOf("off"), "off");
  assert.equal(L.motionOf("weird"), "full");
});

test("an edge bends around the seats between its ends and leaves each seat at its border", () => {
  const at = L.seatLayout(["pm", "engineer", "api", "qa"], "pm", 1100, 620);
  const others = Object.entries(at).filter(([n]) => n !== "engineer" && n !== "you").map(([, p]) => p);
  const c = L.edgeCurve(at.engineer, at.you, others);
  const point = (t) => ({
    x: (1 - t) ** 2 * c.sx + 2 * (1 - t) * t * c.cx + t * t * c.ex,
    y: (1 - t) ** 2 * c.sy + 2 * (1 - t) * t * c.cy + t * t * c.ey,
  });
  for (let i = 0; i <= 40; i++) {
    const p = point(i / 40);
    for (const o of others) assert.ok(Math.hypot(p.x - o.x, p.y - o.y) > o.r + 8, `crosses a seat at ${i}`);
  }
  for (const [end, seat] of [[{ x: c.sx, y: c.sy }, at.engineer], [{ x: c.ex, y: c.ey }, at.you]]) {
    assert.ok(Math.hypot(end.x - seat.x, end.y - seat.y) >= seat.r + 8, "ends outside the seat's ring");
  }
  const back = L.edgeCurve(at.you, at.engineer, others);
  assert.ok((c.cx - (c.sx + c.ex) / 2) * (back.cx - (back.sx + back.ex) / 2) <= 0 || c.cx !== back.cx, "the two directions bend apart");
});

test("cue history splits the log into equal time buckets and counts each one", () => {
  const t0 = Date.parse("2026-12-15T10:00:00Z");
  const at = (min) => new Date(t0 + min * 60000).toISOString();
  const posts = [0, 1, 2, 30, 59, 60].map((m, i) => ({ seq: i + 1, at: at(m) }));
  const h = L.historyBuckets(posts, 6);
  assert.equal(h.start, t0);
  assert.equal(h.end, t0 + 60 * 60000);
  assert.deepEqual(h.buckets.map((b) => b.count), [3, 0, 0, 1, 0, 2], "the last cue falls in the last bucket");
  assert.deepEqual(h.buckets.map((b) => b.seqs), [[1, 2, 3], [], [], [4], [], [5, 6]]);
  assert.equal(h.buckets[0].from, t0);
  assert.equal(h.buckets[5].to, t0 + 60 * 60000);
  assert.equal(L.historyBuckets([], 6), null);
  const one = L.historyBuckets([{ seq: 1, at: at(5) }], 4);
  assert.deepEqual(one.buckets.map((b) => b.count), [1, 0, 0, 0], "a single cue still gets a span");
});

test("history shows the cues up to a moment, and the next cue after it", () => {
  const t0 = Date.parse("2026-12-15T10:00:00Z");
  const posts = [0, 5, 10].map((m, i) => ({ seq: i + 1, at: new Date(t0 + m * 60000).toISOString() }));
  assert.deepEqual(L.postsUpTo(posts, t0 + 5 * 60000).map((p) => p.seq), [1, 2]);
  assert.equal(L.nextCueAfter(posts, t0 + 5 * 60000)?.seq, 3);
  assert.equal(L.nextCueAfter(posts, t0 + 10 * 60000), null);
  assert.equal(L.nextCueAfter(posts, t0 - 1)?.seq, 1);
});

test("history seats everyone who cued, players who left included, but never you or @all", () => {
  const players = [{ name: "pm" }, { name: "api" }];
  const posts = [{ from: "old", to: ["pm"] }, { from: "you", to: ["all"] }, { from: "pm", to: ["gone", "api"] }];
  assert.deepEqual(L.historySeats(players, posts), ["pm", "api", "old", "gone"]);
});

test("the stage knows who joined and who left since it last looked, and nothing on a first look", () => {
  assert.deepEqual(L.rosterChange(null, ["pm", "api"]), { joined: [], left: [] });
  assert.deepEqual(L.rosterChange(["pm", "api", "qa"], ["pm", "qa", "design"]), { joined: ["design"], left: ["api"] });
  assert.deepEqual(L.rosterChange(["pm"], ["pm"]), { joined: [], left: [] });
});

test("a held stage keeps every drawn seat in place and lets newcomers wait", () => {
  const at = { you: { x: 450, y: 520 }, pm: { x: 450, y: 420 }, api: { x: 200, y: 200 }, qa: { x: 700, y: 200 } };
  const held = L.heldSeats(at, ["pm", "qa", "docs"]);
  assert.deepEqual(held.keys, ["pm", "api", "qa"], "api left but keeps its seat until the stage is let go");
  assert.deepEqual(held.waiting, ["docs"]);
  assert.deepEqual(L.heldSeats(at, ["pm", "api", "qa"]), { keys: ["pm", "api", "qa"], waiting: [] });
});

test("seats leave the caption row free and fill the grid in even rows", () => {
  const rowsOf = (at, players) => {
    const by = new Map();
    for (const p of players) by.set(Math.round(at[p].y), (by.get(Math.round(at[p].y)) ?? 0) + 1);
    return [...by.entries()].sort((a, b) => a[0] - b[0]).map(([, k]) => k);
  };
  for (const [w, h] of [[1370, 830], [1100, 620], [900, 560]]) {
    for (let n = 1; n <= 20; n++) {
      const players = Array.from({ length: n }, (_, i) => `p${i}`);
      const at = L.seatLayout(["conductor", ...players], "conductor", w, h);
      for (const p of players) assert.ok(at[p].y - L.boxOf(at[p]).h / 2 >= 40, `${w}x${h} ${n}: ${p} covers the top row`);
      if (L.seatShape(n) === "grid") {
        const rows = rowsOf(at, players);
        assert.ok(Math.max(...rows) - Math.min(...rows) <= 1, `${w}x${h} ${n}: uneven rows ${rows}`);
      }
    }
  }
  const players = Array.from({ length: 11 }, (_, i) => `p${i}`);
  assert.deepEqual(rowsOf(L.seatLayout(["conductor", ...players], "conductor", 1370, 830), players), [4, 4, 3]);
});

test("sizes the host reports in window px become the units elements are written in", () => {
  assert.deepEqual(L.unzoomed({ width: 1500, height: 900 }, 1.25), { width: 1200, height: 720 });
  assert.deepEqual(L.unzoomed({ width: 800, height: 600 }, undefined), { width: 800, height: 600 }, "no zoom setting means 1");
});

test("an edge stays on the stage, bending the other way or crossing fewest seats when it must", () => {
  const point = (c, t) => ({
    x: (1 - t) ** 2 * c.sx + 2 * (1 - t) * t * c.cx + t * t * c.ex,
    y: (1 - t) ** 2 * c.sy + 2 * (1 - t) * t * c.cy + t * t * c.ey,
  });
  for (const [w, h] of [[1644, 1130], [1100, 620], [900, 560]]) {
    for (let n = 2; n <= 16; n++) {
      const names = ["pm", ...Array.from({ length: n }, (_, i) => `p${i}`)];
      const at = L.seatLayout(names, "pm", w, h);
      for (const from of names) for (const to of ["you", "pm", "p0"]) {
        if (from === to) continue;
        const others = Object.entries(at).filter(([k]) => k !== from && k !== to).map(([, p]) => p);
        const c = L.edgeCurve(at[from], at[to], others, { w, h });
        for (let i = 0; i <= 40; i++) {
          const p = point(c, i / 40);
          assert.ok(p.x >= 0 && p.x <= w && p.y >= 0 && p.y <= h, `${w}x${h} ${n} ${from}>${to} leaves the stage at ${Math.round(p.x)},${Math.round(p.y)}`);
        }
      }
    }
  }
});

test("need cards show five clean prompt rows, the assigned task and the wait", () => {
  const n = { type: "idle", player: "qa", since_ms: 1000 };
  assert.equal(L.needWait(n, 181000), "waiting 3m");
  assert.equal(L.needWait({ ...n, since_ms: 0, since: "2026-01-01T00:00:00Z" }), "");
  assert.deepEqual(L.promptRows(["old", "1", "2", "3", "4", "\x1b[31mrun\u202e?\x07", " "]), ["1", "2", "3", "4", "run?"]);
  assert.equal(L.needTask({ task: 4 }, [{ id: 4, title: "Test the cart" }]), "task #4 Test the cart");
  assert.equal(L.needAction({type:"blocked"}, []).label, "Open terminal");
});

test("an inline reply stays addressed to its post and ignores an empty reply", () => {
  assert.deepEqual(L.replyArgs("aa", "pm", "@pm -yes"), ["cue", "--ensemble", "aa", "--", "@pm -yes"]);
  assert.equal(L.replyArgs("aa", "pm", "@pm "), null);
});

test("prompt rows skip blank lines before taking the five latest", () => {
  assert.deepEqual(L.promptRows(["a", " ", "b", "", "c", "d", "e", "   "]), ["a","b","c","d","e"]);
});



test("only a complete first recipient becomes a removable composer chip", () => {
  assert.deepEqual(L.splitRecipient("@qa @ops test"), ["@qa","@ops test"]);
  assert.deepEqual(L.splitRecipient("@q"), ["","@q"]);
});

test("Focus keeps the item through insertions and advances in queue order", () => {
  const items = ["qa","pm","docs"].map(player => ({type:"blocked",player}));
  const first = L.focusItem(items);
  assert.equal(first, items[0]);
  assert.equal(L.focusItem(items, items, first, "skip"), items[1]);
  assert.equal(L.focusItem(items, items, items[2], "skip"), first);
  assert.equal(L.focusItem(items, items.slice(1), items[1]), items[1]);
  const rest = [first,items[2]];
  assert.equal(L.focusItem(rest, items, items[1], "hover"), items[1]);
  assert.equal(L.focusItem(rest, items, items[1]), items[2]);
  assert.equal(L.focusItem([], items, first), null);
});

test("Focus finds the last related cue, attachment, two oldest tasks and possible handoff", () => {
  const tasks = [5,3,7].map(id => ({id,state:"open"}));
  tasks.push({id:4, state:"claimed", owner:"qa"});
  const posts = [{seq:6,from:"qa",att:"a"}, {seq:7,to:["qa"]}, {seq:8,from:"pm"}];
  const post = L.focusDetails({type:"post",seq:6,from:"qa"},tasks,posts);
  assert.equal(post.last.seq,7);
  assert.equal(post.post.att,"a");
  assert.equal(post.headline,"qa asks you");
  assert.deepEqual(L.focusDetails({type:"idle",player:"qa"},tasks,posts).open.map(k=>k.id),[3,5]);
  assert.equal(L.focusDetails({type:"error",player:"qa"},tasks,posts).task.id,4);
});

test("blocked wait text has at least 4.5:1 contrast on white and black", () => {
  for (const background of ["#ffffff", "#000000"]) {
    const color = L.waitColor({type:"blocked"}, {background, attention:"#e99b14"});
    const [r,g,b] = color.slice(1).match(/../g).map(hex => {
      const c = parseInt(hex, 16) / 255;
      return c <= .04045 ? c / 12.92 : ((c + .055) / 1.055) ** 2.4;
    });
    const luminance = .2126*r + .7152*g + .0722*b;
    const ratio = background === "#ffffff" ? 1.05 / (luminance + .05) : (luminance + .05) / .05;
    assert.ok(ratio >= 4.5, `${color} on ${background}: ${ratio}:1`);
  }
  assert.equal(L.waitColor({type:"error"}, {ansi1:"red"}), "red");
});

test("Give excludes the current owner, exited, terminal-less and starting players", () => {
  const players = ["working","idle","done","blocked","error","gone","","starting"]
    .map(status => ({name:status || "intern", status}));
  assert.deepEqual(L.giveCandidates(players, "idle").map(m => m.name), ["working","done","blocked","error"]);
});

test("a lease countdown shows the time left", () => {
  const expires = "2026-12-15T11:00:00Z", now = Date.parse(expires) - 3000000;
  assert.match(L.leaseLeft(expires, now), /50m/);
});

test("Focus holds even the last resolved item until the pointer leaves", () => {
  const n = {type:"error", player:"docs"};
  assert.equal(L.focusItem([], [n], n, "hover"), n);
  assert.equal(L.focusItem([], [n], n), null);
});

test("choices show recommendations and mark the answer for this question", () => {
  const p = {seq:4,options:["a","b"],recommend:2};
  assert.deepEqual(L.choiceLines(p, new Map([[4,1],[5,2]])), [
    {number:1,text:"a",chosen:true,recommended:false},
    {number:2,text:"b",chosen:false,recommended:true},
  ]);
  assert.deepEqual(L.choiceLines({},new Map()), []);
});

test("stalled tasks use actual quiet time and go first only while stalled", () => {
  const now = Date.now(), n = {type:"stalled",task:4,player:"qa",since_ms:now-12*60000};
  const tasks = [2,4].map(id => ({id,title:"Test the cart",owner:"qa",state:"claimed",quiet_ms:now-42*60000}));
  const snap = {tasks,players:[{name:"qa",status:"working"}],needs_you:[n]};
  assert.equal(L.needText(n,now,tasks),"#4 Test the cart has been quiet 42m (qa)");
  assert.equal(L.needKey(n),"stalled:4");
  assert.equal(L.taskColumns(tasks,snap.players,[n])[1].items[0].task.id,4);
  assert.equal(L.focusDetails(n,tasks,[]).task.id,4);
  assert.equal(L.taskList(tasks,snap.players,[n])[0].task.id,4);
});

test("snooze uses the server key and only offers the three timers for unblocked items", () => {
  const n = {type:"error",player:"pm",key:"lease:pm",since_ms:7};
  assert.equal(L.needKey(n),"lease:pm");
  assert.deepEqual(L.snoozeArgs("abc",n,"2"),["snooze","lease:pm","--for","1h","--ensemble","abc"]);
  assert.deepEqual(L.snoozeArgs("abc",n,"clear"),["snooze","--clear","lease:pm","--ensemble","abc"]);
  assert.equal(L.snoozeArgs("abc",n,"4"),null);
  assert.equal(L.snoozeArgs("abc",{type:"blocked",key:"blocked:qa"},"1"),null);
});

test("option text cannot set either badge", () => {
  const text = "✓ Drop the table · Recommended";
  assert.deepEqual(L.choiceLines({options:[text]},new Map()),[{number:1,text,chosen:false,recommended:false}]);
});

test("choice buttons reserve the full hit area plus the card gap", () => {
  assert.equal(L.choiceHeight("focus"),30);
  assert.equal(L.choiceHeight("strip"),28);
  assert.equal(L.choiceHeight("card")+L.CHOICE_GAP,31);
});

test("Unanswered retains other questions by the same sender", () => {
  const asks = [1,2].map(seq=>({seq,from:"pm",to:["you"]}));
  assert.deepEqual(L.cueFilter([...asks,{seq:3,from:"you",to:["pm"],answers:1}],"unanswered","you"),[asks[1]]);
});

test("an exit without a timestamp cannot be snoozed", () => {
  assert.equal(L.snoozeArgs("abc",{type:"error",key:"error:pm",since_ms:0},"1"),null);
});

test("theme tints keep text readable and waiting time escalates at 10 and 30 minutes", () => {
  for (const t of [
    {background:"#ffffff",foreground:"#1c1b19",muted:"#67655f",attention:"#e99b14",accent:"#1d4ed8",ansi1:"#b42318"},
    {background:"#171c25",foreground:"#e3e9f2",muted:"#939ba8",attention:"#e99b14",accent:"#749ce5",ansi1:"#f07070"},
  ]) {
    for (const ink of [t.attention,t.accent,t.ansi1]) {
      const bg = L.tint(t.background,ink,.09);
      assert.ok(L.contrast(L.readable(ink,bg,t.foreground),bg) >= 4.5);
      assert.ok(L.contrast(L.readable(t.muted,bg,t.foreground),bg) >= 4.5);
    }
    const now = 2_000_000;
    for (const minutes of [3,11,31]) {
      const n = {type:"post",since_ms:now-minutes*60_000};
      const want = minutes > 30 ? t.ansi1 : minutes > 10 ? t.attention : t.muted;
      assert.equal(L.waitColor(n,t,t.background,now),L.readable(want,t.background,t.foreground));
    }
  }
});

test("errors keep their red waiting time before during and after 10–30 minutes", () => {
  for (const t of [
    {background:"#ffffff",foreground:"#1b1b1e",attention:"#9a6700",ansi1:"#c62a2a"},
    {background:"#18181b",foreground:"#f4f4f5",attention:"#e5b567",ansi1:"#e06c75"},
  ]) for (const minutes of [3,10,11,20,30,31]) {
    const now=3_000_000, n={type:"error",since_ms:now-minutes*60_000};
    const color=L.waitColor(n,t,t.background,now);
    assert.equal(color,L.readable(t.ansi1,t.background,t.foreground));
    assert.ok(L.contrast(color,t.background)>=4.5);
  }
});

test("actual paper and graphite keep attention orange and overdue errors red", () => {
  const hue = hex => {
    const [r,g,b]=hex.slice(1).match(/../g).map(x=>parseInt(x,16)/255);
    const max=Math.max(r,g,b), min=Math.min(r,g,b), d=max-min;
    const h=max===r ? (g-b)/d : max===g ? (b-r)/d+2 : (r-g)/d+4;
    return (h*60+360)%360;
  };
  const distance = (a,b) => {
    const rgb=h=>h.slice(1).match(/../g).map(x=>parseInt(x,16));
    return Math.hypot(...rgb(a).map((v,i)=>v-rgb(b)[i]));
  };
  for (const tokens of [
    {background:"#ffffff",foreground:"#1b1b1e",muted:"#69696b",blocked:"#c93c2c",working:"#9a6700",ansi1:"#c62a2a"},
    {background:"#17191d",foreground:"#eeeeef",muted:"#98999b",blocked:"#f0705f",working:"#e5c07b",ansi1:"#dc8c95"},
  ]) {
    assert.notEqual(tokens.blocked,tokens.ansi1);
    const attention=L.attentionColor(tokens), t={...tokens,attention:attention};
    assert.ok(hue(attention)>=18 && hue(attention)<=40);
    const now=3_000_000;
    const waiting=L.waitColor({type:"post",since_ms:now-20*60_000},t,t.background,now);
    const overdue=L.waitColor({type:"post",since_ms:now-31*60_000},t,t.background,now);
    const angle=Math.abs(hue(waiting)-hue(overdue));
    assert.ok(Math.min(angle,360-angle)>=18);
    assert.ok(distance(waiting,overdue)>=45);
    for (const color of [waiting,overdue]) assert.ok(L.contrast(color,t.background)>=4.5);
    const bg=L.tint(t.background,attention,.09);
    assert.ok(L.contrast(L.readable(attention,bg,t.foreground),bg)>=4.5);
    assert.equal(L.waitColor({type:"error",since_ms:now-20*60_000},t,t.background,now),overdue);
  }
});

test("attention keeps status and neutral ink distinct saturated and readable in real palettes", () => {
  const lab = color => {
    const [r,g,b]=color.slice(1).match(/../g).map(h=>parseInt(h,16)/255)
      .map(v=>v<=.04045 ? v/12.92 : ((v+.055)/1.055)**2.4);
    const l=Math.cbrt(.4122214708*r+.5363325363*g+.0514459929*b);
    const m=Math.cbrt(.2119034982*r+.6806995451*g+.1073969566*b);
    const s=Math.cbrt(.0883024619*r+.2817188376*g+.6299787005*b);
    return [.2104542553*l+.7936177850*m-.0040720468*s,
      1.9779984951*l-2.4285922050*m+.4505937099*s,
      .0259040371*l+.7827717662*m-.8086757660*s];
  };
  const distance=(a,b)=>Math.hypot(...lab(a).map((v,i)=>v-lab(b)[i]));
  const paper={background:"#ffffff",foreground:"#1b1b1e",muted:"#69696b",blocked:"#c93c2c",working:"#9a6700",ansi1:"#c62a2a"};
  const graphite={background:"#17191d",foreground:"#eeeeef",muted:"#98999b",blocked:"#f0705f",working:"#e5c07b",ansi1:"#dc8c95"};
  for (const [name,t] of [["paper",paper],["graphite",graphite]]) {
    const colors=[t.working,L.attentionColor(t),t.ansi1];
    for (const color of colors) assert.ok(L.contrast(color,t.background)>=4.5,`${name}: contrast ${color}`);
    for (const [a,b] of [[0,1],[1,2],[0,2]]) {
      assert.ok(distance(colors[a],colors[b])>=.1,`${name}: pair ${a}/${b} ΔE ${distance(colors[a],colors[b])}`);
    }
    const attention=lab(colors[1]), ends=[lab(t.working),lab(t.ansi1)];
    for (const ink of [t.foreground,t.muted]) assert.ok(distance(colors[1],ink)>=.1,`${name}: attention and ${ink}`);
    const chroma=([,a,b])=>Math.hypot(a,b);
    assert.ok(chroma(attention)>=.8*(chroma(ends[0])+chroma(ends[1]))/2,`${name}: chroma`);
    // Paper needs the fixed orange hue after the midpoint has no saturated solution.
    if (name === "paper") assert.ok(Math.abs(Math.atan2(attention[2],attention[1])*180/Math.PI-43)<1);
    assert.equal(t.blocked,name === "graphite" ? "#f0705f" : "#c93c2c");
  }
});

test("attention reuses a palette result and recomputes for each changed token", async context => {
  const {attentionColor}=await import("../logic.js?attention-cache-test");
  const cubic=Math.cbrt;
  const probe=context.mock.method(Math,"cbrt",n=>cubic(n));
  const tokens={working:"#9a6700",ansi1:"#c62a2a",background:"#ffffff",foreground:"#1b1b1e",muted:"#69696b"};
  const color=attentionColor(tokens), initial=probe.mock.callCount();
  assert.ok(initial>0,"the first palette runs the perceptual search");
  assert.equal(attentionColor({...tokens,surface:"#eeeeee"}),color);
  assert.equal(probe.mock.callCount(),initial,"equivalent token values reuse the result");
  for (const [key,value] of Object.entries({working:"#996700",ansi1:"#c52a2a",background:"#fefefe",foreground:"#1c1b1e",muted:"#68696b"})) {
    const before=probe.mock.callCount();
    attentionColor({...tokens,[key]:value});
    const after=probe.mock.callCount();
    assert.ok(after>before,`${key} invalidates the palette result`);
    attentionColor({...tokens,[key]:value});
    attentionColor(tokens);
    assert.equal(probe.mock.callCount(),after,"both palettes remain cached");
  }
});

test("full screen hides the shown siblings on the way to the active tab, never inside a stack", () => {
  const tree = { id: "root", type: "row", children: [
    { id: "sidebar", type: "block" },
    { id: "work", type: "column", children: [
      { id: "tabs", type: "block" },
      { id: "body", type: "row", children: [
        { id: "margin", type: "block", hidden: true },
        { id: "sheet", type: "stack", children: [{ id: "main", type: "block", content: { tab: "active" } }, { id: "chat", type: "block" }] },
        { id: "maestro", type: "block" },
      ] },
      { id: "bottom", type: "block" },
    ] },
  ] };
  assert.deepEqual(L.chromeIds(tree), ["sidebar", "tabs", "bottom", "maestro"]);
  assert.deepEqual(L.chromeIds({ id: "root", type: "row", children: [{ id: "x", type: "block" }] }), [], "no active tab: nothing to hide");
});

test("agents get Herdr's program icon, and agy is Antigravity", () => {
  const programs = [{ key: "codex", icon: "icons/codex.svg", tint: false }, { key: "antigravity", icon: "icons/antigravity.svg", tint: true }];
  assert.deepEqual(L.agentIcon("codex", programs), { path: "icons/codex.svg", tint: false });
  assert.deepEqual(L.agentIcon("agy", programs), { path: "icons/antigravity.svg", tint: true });
  assert.deepEqual(L.agentIcon("claude", null), { path: "icons/claude.svg", tint: true });
  assert.equal(L.agentIcon("", programs), null);
});

test("the Tasks list puts work in progress first, stalled or stale on top, then open, then done", () => {
  const tasks = [{ id: 1, state: "done" }, { id: 2, state: "open" }, { id: 3, state: "claimed", owner: "a" }, { id: 4, state: "claimed", owner: "gone" }];
  const players = [{ name: "a", status: "working" }, { name: "gone", status: "gone" }];
  assert.deepEqual(L.taskList(tasks, players).map((r) => r.task.id), [4, 3, 2, 1]);
});

test("long seat names keep their start and their end", () => {
  assert.equal(L.middle("codex-fw", 18), "codex-fw");
  assert.equal(L.middle("migration-batch-3-secret-send", 18), "migration…ret-send");
  assert.equal(L.middle("migration-batch-3-secret-send", 18).length, 18);
  assert.equal(L.middle("前端審查員與測試負責人", 6), "前端審…責人");
});

test("notices never answer a question", () => {
  const posts = [1,2,3,4,6].map(seq => ({ seq, notice: seq !== 1, to: ["pm"], from:"you", text:"task #3" }));
  posts[0] = {seq:1,from:"pm",to:["you"],text:"@you ship?"};
  assert.deepEqual(L.cueFilter(posts,"unanswered","you"), [posts[0]]);
});

test("an edge from a circle seat goes around its own name", () => {
  const at = L.seatLayout(["conductor", "a", "b"], "conductor", 1500, 850);
  const c = L.edgeCurve(at.conductor, at.you, [at.a, at.b], { w: 1500, h: 850 });
  for (let i = 0; i <= 40; i++) {
    const t = i / 40;
    const p = { x: (1 - t) ** 2 * c.sx + 2 * (1 - t) * t * c.cx + t * t * c.ex, y: (1 - t) ** 2 * c.sy + 2 * (1 - t) * t * c.cy + t * t * c.ey };
    const s = at.conductor;
    const onLabel = Math.abs(p.x - s.x) < s.lw && p.y > s.y + s.r + 8 && p.y < s.y + s.r + 44;
    assert.ok(!onLabel, `crosses the conductor's label at ${Math.round(p.x)},${Math.round(p.y)}`);
  }
});

test("waits read since_ms, and idle falls back to its RFC 3339 since", () => {
  const now = Date.parse("2026-12-13T11:00:00Z");
  const ms = (iso) => Date.parse(iso);
  assert.equal(L.needWait({ type: "blocked", player: "qa", since_ms: ms("2026-12-13T10:48:00Z") }, now), "waiting 12m");
  assert.equal(L.needWait({ type: "error", player: "ops", since_ms: 0 }, now), "", "0 means unknown");
  assert.equal(L.needSince({ type: "idle", player: "d", since: "2026-12-13T10:46:00Z", since_ms: 0 }), ms("2026-12-13T10:46:00Z"));
  assert.match(L.needText({ type: "idle", player: "d", since_ms: ms("2026-12-13T10:46:00Z") }, now), /resting for 14m/);
});

test("on an arc no edge to you or the conductor crosses a label or another seat", () => {
  for (const [W, H] of [[1512, 850], [1100, 620], [1440, 900]]) for (let n = 1; n <= 7; n++) {
    const names = ["conductor", ...Array.from({ length: n }, (_, i) => `p${i}`)];
    const at = L.seatLayout(names, "conductor", W, H);
    if (at.p0.shape !== "circle") continue;
    for (const k of names) at[k].lw2 = 75; // the widest status line
    for (const from of names.slice(1)) for (const to of ["you", "conductor"]) {
      const others = Object.entries(at).filter(([k]) => k !== from && k !== to).map(([, p]) => p);
      const c = L.edgeCurve(at[from], at[to], others, { w: W, h: H });
      for (let i = 0; i <= 80; i++) {
        const t = i / 80;
        const p = { x: (1 - t) ** 2 * c.sx + 2 * (1 - t) * t * c.cx + t * t * c.ex, y: (1 - t) ** 2 * c.sy + 2 * (1 - t) * t * c.cy + t * t * c.ey };
        for (const [k, s] of Object.entries(at)) {
          const dy = s.up ? s.y - s.r - p.y : p.y - s.y - s.r;
          const half = (s.up ? dy >= 22 : dy < 22) ? s.lw : s.lw2;
          assert.ok(!(dy > 0 && dy < 40 && Math.abs(p.x - s.x) < half), `${W}x${H} n=${n} ${from}->${to} crosses ${k}'s label`);
          if (k !== from && k !== to) assert.ok(Math.hypot(p.x - s.x, p.y - s.y) >= s.r, `${from}->${to} crosses ${k}`);
        }
      }
    }
  }
});

test("cues group into time lines, cues and one line per run of notices from a sender", () => {
  const at = (h, m) => new Date(2026, 11, 20, h, m).toISOString();
  const post = (seq, from, time, more = {}) => ({ seq, from, to: ["ui"], at: time, text: `@ui cue ${seq}`, ...more });
  const yours = (seq, time) => post(seq, "pm", time, { notice: true, text: `@ui task #${seq} is yours: Cart. When it is done, run baton task done ${seq}.` });
  const blocks = L.cueBlocks([post(1, "you", at(15, 11)), yours(2, at(15, 12)), yours(3, at(15, 12)), post(4, "ui", at(15, 13)),
    post(5, "ui", at(16, 0), { notice: true }), post(6, "pm", at(16, 0), { notice: true })]);
  assert.deepEqual(blocks.map((b) => [b.type, b.posts.map((p) => p.seq)]),
    [["time", []], ["cue", [1]], ["notices", [2, 3]], ["cue", [4]], ["time", []], ["notices", [5]], ["notices", [6]]]);
  assert.equal(blocks[0].label, "15:11");
  assert.equal(L.noticeText(blocks[2].posts, "you"), "pm gave out 2 tasks");
  assert.equal(L.noticeText(blocks[5].posts, "you"), "ui → ui: cue 5");
  assert.equal(new Set(blocks.map((b) => b.key)).size, blocks.length, "keys are unique");
  const next = L.cueBlocks([post(1, "you", at(23, 59)), post(2, "you", new Date(2026, 11, 21, 0, 1).toISOString())]);
  assert.equal(next[2].label, "12/21 00:01", "a new day says so");
});

test("every cue is in exactly one block, in order, whatever mix of notices and times", () => {
  for (let run = 0; run < 200; run++) {
    const posts = Array.from({ length: run % 30 }, (_, i) => ({ seq: i + 1, from: "ab"[(run * 7 + i * i) % 2], to: ["x"], text: "t",
      notice: (run + i * 3) % 4 < 2, at: (run + i) % 11 ? new Date(1e12 + i * ((run % 5) * 2e7)).toISOString() : "bad" }));
    assert.deepEqual(L.cueBlocks(posts).flatMap((b) => b.posts.map((p) => p.seq)), posts.map((p) => p.seq));
  }
});

test("a cue leads with its first sentence, without losing a character", () => {
  assert.deepEqual(L.leadOf("@pm #56 read-only review done, keep B. The eight parameters are still readable."),
    { lead: "#56 read-only review done, keep B.", rest: "The eight parameters are still readable." });
  assert.deepEqual(L.leadOf("@pm @qa 審查完成，建議保留 B。八個參數仍可讀。"), { lead: "審查完成，建議保留 B。", rest: "八個參數仍可讀。" });
  assert.deepEqual(L.leadOf("Main is v0.3.1 now, e.g. on every hub. Pull it."), { lead: "Main is v0.3.1 now, e.g. on every hub.", rest: "Pull it." });
  assert.deepEqual(L.leadOf("Plan\n1. first\n2. second"), { lead: "Plan", rest: "1. first\n2. second" });
  assert.deepEqual(L.leadOf("@all"), { lead: "@all", rest: "" });
  for (const text of ["ok", "a。b", "Wait... what? Yes!", "收到。", "x. y. z.", "one\n\ntwo. three"]) {
    const { lead, rest } = L.leadOf(text);
    assert.equal((lead + rest).replace(/\s/g, ""), text.replace(/\s/g, ""), text);
  }
});

test("a long line becomes short paragraphs, and lists keep their marks", () => {
  const four = "The first sentence is here. The second one follows it. A third one comes next. The fourth one ends it.";
  assert.deepEqual(L.paragraphs(four, 60).map((p) => p.text),
    ["The first sentence is here. The second one follows it.", "A third one comes next. The fourth one ends it."]);
  assert.deepEqual(L.paragraphs("Plan:\n- one. Two.\n2) three\n\nDone"), [
    { mark: "", text: "Plan:", tight: false }, { mark: "-", text: "one. Two.", tight: true },
    { mark: "2)", text: "three", tight: true }, { mark: "", text: "Done", tight: false }]);
  assert.deepEqual(L.paragraphs("他說「好。」然後離開。再見。", 14).map((p) => p.text), ["他說「好。」", "然後離開。", "再見。"]);
  const long = "word ".repeat(200).trim();
  assert.equal(L.paragraphs(long)[0].text, long, "one long sentence stays whole");
});

test("clipped text fits its columns and shows that it was cut", () => {
  assert.equal(L.clip("ship it", 7), "ship it");
  assert.equal(L.clip("ship it now", 7), "ship it…");
  assert.equal(L.clip("建議保留", 4), "建議…");
  assert.equal(L.clip("建議", 4), "建議");
});

test("the replay lists the cues of the 30 minutes its arrows count, newest first", () => {
  const at = (m) => new Date(Date.UTC(2026, 11, 20, 8, m)).toISOString(), now = Date.parse(at(45));
  const posts = [1, 15, 16, 45, 46].map((m, i) => ({ seq: i + 1, from: "pm", to: ["qa"], at: at(m) }));
  assert.deepEqual(L.historyWindow(posts, now).map((p) => p.seq), [4, 3, 2]);
  assert.equal(L.stageEdges({ needs_you: [], posts: L.postsUpTo(posts, now) }, { now })[0].count, 3);
});

test("Graph separates parents and missing references from dependency paths", () => {
  const tasks = [{id:1}, {id:2}, {id:3,parent:1,dependencies:[2,2,99]}, {id:4,dependencies:[3]}];
  const {focus,lit,edges} = L.taskGraph(tasks,3,900,500);
  assert.equal(focus.parent.task.id,1);
  assert.deepEqual(focus.missing,[99]);
  assert.deepEqual(focus.before.map(n=>n.task.id),[2]);
  assert.deepEqual(focus.after.map(n=>n.task.id),[4]);
  assert.deepEqual([...lit].map(n=>n.task.id).sort(),[2,3,4]);
  assert.equal(edges.length,2);
  assert.ok(edges.every(e=>e.active && e.from.x < e.to.x));
  assert.equal(L.taskGraph(tasks,99).focus,undefined);
});

test("Graph keeps cycles, self links and long chains finite and separated", () => {
  const tasks = [{id:1,dependencies:[2,1]}, {id:2,dependencies:[1,3]}, {id:3},
    {id:4,dependencies:[1]}, {id:5,dependencies:[4,2]}, {id:6}];
  for (const width of [320,1440]) {
    const {nodes,edges,w,h,lit} = L.taskGraph(tasks,1,width,400);
    assert.equal(nodes.length,6);
    assert.equal(edges.length,7);
    assert.equal(lit.size,5);
    for (const a of nodes) {
      assert.ok(a.x >= 76 && a.x <= w-76 && a.y >= 38 && a.y <= h-94);
      for (const b of nodes) if (a !== b) {
        assert.ok(Math.abs(a.x-b.x) >= 152 || Math.abs(a.y-b.y) >= 136);
      }
    }
    for (const e of edges) assert.ok(e.points.flat().every(Number.isFinite));
  }
  const chain = Array.from({length:10000},(_,id)=>({id,dependencies:id?[id-1]:[]}));
  assert.equal(L.taskGraph(chain,5000).lit.size,chain.length);
});

test("Needs you and Focus offer only open tasks with all prerequisites done", () => {
  const idle = {type:"idle",player:"qa"};
  const tasks = [{id:1,state:"claimed"}, {id:2,state:"open",dependencies:[1]}, {id:3,state:"open",parent:1}];
  assert.equal(L.needAction(idle,[],tasks).task.id,3);
  assert.deepEqual(L.focusDetails(idle,tasks,[]).open,[tasks[2]]);
  tasks[0].state = "done";
  assert.equal(L.nextOpenTask(tasks).id,2);
});

test("idle cards and Focus skip work queued for automatic assignment", () => {
  const queued = {id:1,state:"open",auto_to:"qa"};
  const ready = {id:2,state:"open"};
  const n = {type:"idle",player:"docs"};
  assert.equal(L.needAction(n,[],[queued,ready]).task,ready);
  assert.deepEqual(L.focusDetails(n,[queued,ready],[]).open,[ready]);
});

test("Give and Drop respect queued tasks, reviewers and pending decisions", () => {
  const k = {id:1,state:"open",reviewer:"qa"};
  assert.equal(L.needAction({type:"idle",player:"qa"},[],[k]).act,"assign");
  assert.deepEqual(L.taskActions({...k,auto_to:"docs"}),[]);
  for (const review_state of ["pending","escalated"]) {
    assert.deepEqual(L.taskActions({...k,state:"claimed",review_state}),[]);
  }
  assert.deepEqual(L.taskActions({...k,state:"claimed",review_state:"revision"}),["give","drop"]);
});
