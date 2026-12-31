import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync, mkdtempSync, rmSync } from "node:fs";
import { spawnSync } from "node:child_process";
import { tmpdir } from "node:os";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import { checker } from "./schema.js";

const here = dirname(fileURLToPath(import.meta.url));
const repo = join(here, "..", "..");
const fixtures = join(here, "..", "dev", "fixtures");
const load = (p) => JSON.parse(readFileSync(p, "utf8"));
const check = checker(load(join(repo, "docs", "snapshot.schema.json")));

for (const f of readdirSync(fixtures).filter((f) => f.endsWith(".json"))) {
  test(`fixture ${f} follows docs/snapshot.schema.json`, () => {
    assert.deepEqual(check("#", load(join(fixtures, f))), []);
  });
}

test("baton's own testdata/snapshot.json follows docs/snapshot.schema.json", () => {
  assert.deepEqual(check("#", load(join(repo, "testdata", "snapshot.json"))), []);
});

test("the checker catches what the schema forbids", () => {
  const s = load(join(fixtures, "busy.json"));
  const m0 = s.players[0];
  const cases = {
    "posts null": { ...s, posts: null },
    "unknown status": { ...s, players: [{ ...m0, status: "sleeping" }] },
    "missing key": { ...s, players: [Object.fromEntries(Object.entries(m0).filter(([k]) => k !== "undelivered"))] },
    "extra key": { ...s, players: [{ ...m0, mood: "fine" }] },
    "fractional task": { ...s, players: [{ ...m0, task: 1.5 }] },
    "local time": { ...s, ensemble: { ...s.ensemble, created: "2026-12-13T10:00:00+08:00" } },
    "no ensemble but players": { ...s, ensemble: null },
    "need of no type": { ...s, needs_you: [{ type: "lunch" }] },
  };
  for (const [name, doc] of Object.entries(cases)) assert.ok(check("#", doc).length, name);
  assert.throws(() => checker({ $defs: { x: { type: "string", maxLength: 3 } } }), /maxLength/);
});

// testdata/schema-cases.json holds cases both checkers must judge alike; internal/cli/schema_test.go runs them too.
test("the checker judges the shared cases as the Go checker does", () => {
  for (const c of load(join(repo, "testdata", "schema-cases.json"))) {
    assert.equal(check(c.ref, JSON.parse(c.doc)).length === 0, c.ok, `${c.name}: ${c.doc}`);
  }
  // A rule the checker does not know fails at load, even where no data reaches it.
  for (const root of [
    { $defs: { t: { type: "array", items: { properties: { x: { maxLength: 0 } } } } } },
    { $defs: { t: { oneOf: [{ type: "string", format: "email" }] } } },
    { $defs: { t: { type: "int" } } },
  ]) assert.throws(() => checker(root), /not supported/, JSON.stringify(root));
  assert.throws(() => check("#/$defs/constructor", {}), /unknown \$ref/);
});

// fake-baton stands in for baton while the panel is built, so what it prints must follow the same contract.
const python = spawnSync("python3", ["--version"]).status === 0;

test("fake-baton's --json outputs follow docs/snapshot.schema.json", { skip: !python && "python3 is not installed" }, () => {
  const state = mkdtempSync(join(tmpdir(), "fake-baton-"));
  const run = (...args) => {
    const r = spawnSync("python3", [join(here, "..", "dev", "fake-baton"), ...args], { env: { ...process.env, FAKE_BATON_STATE: state }, encoding: "utf8" });
    assert.equal(r.status, 0, `fake-baton ${args.join(" ")}: ${r.stderr}`);
    return JSON.parse(r.stdout);
  };
  try {
    for (const f of readdirSync(fixtures).filter((f) => f.endsWith(".json")).map((f) => f.slice(0, -5))) {
      spawnSync("python3", [join(here, "..", "dev", "fake-baton"), "use", f], { env: { ...process.env, FAKE_BATON_STATE: state } });
      const snap = run("snapshot", "--json");
      assert.deepEqual(check("#", snap), [], `snapshot after use ${f}`);
      for (const m of snap.players) {
        if (m.status === "gone" || !m.terminal) {
          // baton peek refuses a gone player and one with no terminal; the panel shows that error, so the fake must too.
          const r = spawnSync("python3", [join(here, "..", "dev", "fake-baton"), "peek", "--json", "--", m.name], { env: { ...process.env, FAKE_BATON_STATE: state }, encoding: "utf8" });
          assert.equal(r.status, 1, `peek of ${m.name} in ${f}: ${r.stdout}`);
          assert.match(r.stderr, m.terminal ? /is gone/ : /has no terminal/);
        } else {
          assert.deepEqual(check("#/$defs/peek", run("peek", "--json", "--", m.name)), [], `peek ${m.name} in ${f}`);
        }
      }
    }
    assert.deepEqual(check("#/$defs/init", run("init", "--json", "--conductor", "claude", "--title", "T", "--goal", "G")), [], "init --conductor");
    const snap = run("snapshot", "--json");
    assert.deepEqual(check("#", snap), [], "snapshot after init");
    assert.deepEqual(check("#/$defs/peek", run("peek", snap.players[0].name, "--json", "--lines", "3")), [], "peek");
    assert.deepEqual(check("#/$defs/init", run("init", "--json", "--title", "Plain")), [], "plain init");
    const adopted = run("init", "--json", "--title", "Cart", "--conduct-terminal", "t37", "--goal", "Review");
    assert.deepEqual(check("#/$defs/init", adopted), []);
    assert.equal(adopted.players[0].terminal, "t37");
    assert.deepEqual(run("snapshot", "--json").posts, []);
    const flags = ["--source","markdown","--source-path","Cart plan.md"];
    const preview = run("source","preview","--json","--cwd","/cart",...flags);
    assert.ok(preview.added > 0);
    assert.deepEqual(run("snapshot","--json").tasks, []);
    const created = run("init","--json","--title","Cart","--cwd","/cart",...flags,"--source-token",preview.token);
    const target = ["--ensemble",created.ensemble];
    const imported = run("snapshot","--json");
    assert.deepEqual(check("#", imported), []);
    assert.deepEqual(imported.ensemble.task_source, preview.source);
    assert.equal(imported.tasks.length,preview.added);
    assert.ok(imported.tasks.every(t=>t.state==="open" && !t.owner && !t.auto_to));
    assert.equal(run("source","preview","--json",...target,...flags).added,0);
    const profile = ["--source-profile","Codex"];
    assert.ok(run("source","profiles","--json").profiles.includes("Codex"));
    assert.deepEqual(run("source","test",...profile,"--json"),{ok:true});
    const root = run("source","browse",...profile,"--json");
    const browse = ["source","browse",...profile,"--source-path",root.folders[0]];
    const page = run(...browse,"--json");
    assert.ok(page.next_cursor);
    const more = run(...browse,"--cursor",page.next_cursor,"--json");
    assert.ok(more.notes[0].startsWith(root.folders[0]+"/"));
    assert.ok(!page.notes.includes(more.notes[0]));
    const notes = ["--source","muninn","--source-profile","Team_A","--source-path","Notes"];
    const other = run("source","preview","--json",...target,...notes);
    const change = (...args) => {
      const r = spawnSync("python3",[join(here,"..","dev","fake-baton"),"source",...args],
        {env:{...process.env,FAKE_BATON_STATE:state},encoding:"utf8"});
      return r.status;
    };
    assert.equal(change("apply",...target,...notes,"--source-token",preview.token),1);
    assert.equal(change("apply",...target,...notes,"--source-token",other.token),0);
    const updated = run("snapshot","--json");
    assert.deepEqual(check("#", updated), []);
    assert.deepEqual(updated.ensemble.task_source,other.source);
    assert.equal(change("clear",...target),0);
    const disconnected = run("snapshot","--json");
    assert.equal(disconnected.ensemble.task_source,undefined);
    assert.deepEqual(disconnected.tasks,updated.tasks);
    // Every action the panel runs must leave a snapshot that still follows the contract.
    spawnSync("python3", [join(here, "..", "dev", "fake-baton"), "use", "busy"], { env: { ...process.env, FAKE_BATON_STATE: state } });
    const [a, b] = run("snapshot", "--json").players.filter((m) => m.terminal && m.status !== "gone").map((m) => m.name);
    for (const next of [
      ["task","add","--accept","Retry works","--","Test checkout"],
      () => ["review","require","--",String(run("snapshot","--json").tasks.at(-1).id),"qa"],
      ["task","route","--","3","engineer"], ["task","route","3","--clear"],
      ["cue", "--", `@${a} hello`], ["tutti", "--", "standup"], ["say", b, "@you a question"],
      ["task", "add", "--", "open one"], ["task", "add", "--to", a, "--", "given one"], () => ["task", "give", String(run("snapshot", "--json").tasks.find((t) => t.state === "open").id), "--", b],
      ["task", "give", "--", "1", "design"],
      ["kill", "--", a], ["revive", "--space", "sp1", "--", a], ["add", "--space", "sp1", "--agent", "codex", "--", "newbie"], ["pass", "--", b],
    ].map((x) => (typeof x === "function" ? x : () => x))) {
      const action = next();
      const r = spawnSync("python3", [join(here, "..", "dev", "fake-baton"), ...action], { env: { ...process.env, FAKE_BATON_STATE: state }, encoding: "utf8" });
      assert.equal(r.status, 0, `fake-baton ${action.join(" ")}: ${r.stderr}`);
      assert.deepEqual(check("#", run("snapshot", "--json")), [], `snapshot after ${action.join(" ")}`);
      if (action.includes("--accept") || action[0] === "review") {
        const task = run("snapshot","--json").tasks.at(-1);
        assert.equal(task.title,"Test checkout");
        assert.deepEqual(task.acceptance,["Retry works"]);
        assert.equal(task.state,"open");
        if (action[0] === "review") assert.deepEqual([task.reviewer,task.review_state],["qa","required"]);
      }
      if (action[1] === "route") {
        const task = run("snapshot","--json").tasks.find(k => k.id === 3);
        assert.equal(task.state,"open");
        assert.equal(task.auto_to || "",action.at(-1) === "--clear" ? "" : "engineer");
      }
      if (action[1] === "give") {
        const snap = run("snapshot", "--json");
        assert.equal(snap.posts.at(-1).notice, true);
        assert.ok(snap.needs_you.some(n => n.type === "post" && n.from === b));
        if (action.at(-1) === "design") assert.equal(snap.tasks.find(k => k.id === 1).owner, "design");
      }
    }
    for (const mode of ["off", "core", "missing-ensemble"]) {
      spawnSync("python3", [join(here, "..", "dev", "fake-baton"), "fail", mode], { env: { ...process.env, FAKE_BATON_STATE: state } });
      // doctor exits 1 when a check fails, as baton does, and prints the same shape either way.
      const r = spawnSync("python3", [join(here, "..", "dev", "fake-baton"), "doctor", "--json"], { env: { ...process.env, FAKE_BATON_STATE: state }, encoding: "utf8" });
      assert.equal(r.status, mode === "off" ? 0 : 1, `doctor in fail ${mode}: ${r.stderr}`);
      assert.deepEqual(check("#/$defs/doctor", JSON.parse(r.stdout)), [], `doctor in fail ${mode}`);
    }
  } finally {
    rmSync(state, { recursive: true, force: true });
  }
});
