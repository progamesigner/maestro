import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync, existsSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import { validateSnapshot, cleanSnapshot } from "../logic.js";

const here = dirname(fileURLToPath(import.meta.url));
const fixtures = join(here, "..", "dev", "fixtures");
const load = (p) => JSON.parse(readFileSync(p, "utf8"));

for (const f of readdirSync(fixtures).filter((f) => f.endsWith(".json"))) {
  test(`fixture ${f} follows docs/panel.md`, () => {
    assert.deepEqual(validateSnapshot(load(join(fixtures, f))), []);
  });
}

test("baton's own testdata/snapshot.json follows docs/panel.md", (t) => {
  const p = join(here, "..", "..", "testdata", "snapshot.json");
  if (!existsSync(p)) return t.skip("testdata/snapshot.json is not on this branch yet");
  assert.deepEqual(validateSnapshot(load(p)), []);
});

test("the fixtures cover what the panel must draw", () => {
  const all = readdirSync(fixtures).map((f) => load(join(fixtures, f)));
  assert.ok(all.some((s) => s.crew === null), "no crew");
  const statuses = new Set(all.flatMap((s) => s.members.map((m) => m.status)));
  for (const s of ["working", "blocked", "done", "idle", "error", "gone", "starting", ""]) assert.ok(statuses.has(s), `status ${JSON.stringify(s)}`);
  assert.ok(all.some((s) => s.posts.some((p) => p.att && p.size > 600)), "a long post");
  assert.ok(all.some((s) => new Set(s.needs_you.map((n) => n.type)).size >= 3), "three needs-you kinds");
  assert.ok(all.some((s) => s.members.length >= 12), "overflow");
  assert.ok(all.some((s) => s.crews.length > 1), "several crews");
});

test("the validator catches what the contract forbids", () => {
  const s = load(join(fixtures, "busy.json"));
  assert.ok(validateSnapshot({ ...s, posts: null }).length);
  assert.ok(validateSnapshot({ ...s, needs_you: [...s.needs_you].reverse() }).length);
  assert.ok(validateSnapshot({ ...s, members: [{ ...s.members[0], status: "sleeping" }, ...s.members.slice(1)] }).length);
});

test("the validator takes a crew you lead while baton runs as a member", () => {
  const s = load(join(fixtures, "longpost.json"));
  assert.equal(s.crew.lead, "you");
  assert.deepEqual(validateSnapshot({ ...s, me: s.members[0].name }), []);
});

test("the validator checks task states and notes, last_seq and leases", () => {
  const s = load(join(fixtures, "busy.json"));
  const task = (t) => ({ ...s, tasks: [{ ...s.tasks[0], ...t }, ...s.tasks.slice(1)] });
  assert.ok(validateSnapshot(task({ state: "dropped" })).length);
  assert.ok(validateSnapshot(task({ note: undefined })).length);
  assert.ok(validateSnapshot(task({ state: "open", owner: "pm" })).length);
  assert.ok(validateSnapshot({ ...s, last_seq: "10" }).length);
  assert.ok(validateSnapshot({ ...s, needs_you: [{ ...s.needs_you[0], since: "soon" }, ...s.needs_you.slice(1)] }).length);
  assert.ok(validateSnapshot({ ...s, needs_you: [{ ...s.needs_you[0], since_ms: "soon" }, ...s.needs_you.slice(1)] }).length);
  assert.ok(validateSnapshot({ ...s, posts: [{ ...s.posts[0], via: 7 }, ...s.posts.slice(1)] }).length, "via must be text");
  assert.deepEqual(validateSnapshot({ ...s, posts: [{ ...s.posts[0], via: "t7" }, ...s.posts.slice(1)] }), [], "via is optional text");
  assert.deepEqual(validateSnapshot({ ...s, leases: [...s.leases, { glob: "docs/**", member: "you", expires: "2026-12-13T11:00:00Z" }] }), []);
  assert.ok(validateSnapshot({ ...s, leases: [{ glob: "x", member: "nobody", expires: "2026-12-13T11:00:00Z" }] }).length);
});

test("a hostile snapshot stays a valid snapshot and comes out as plain one-line text", () => {
  const raw = load(join(fixtures, "hostile.json"));
  const s = cleanSnapshot(raw);
  assert.deepEqual(validateSnapshot(s), []);
  const strings = [];
  const walk = (v, k) => (typeof v === "string" ? strings.push([k, v]) : v && typeof v === "object" && Object.entries(v).forEach(([kk, x]) => walk(x, kk)));
  walk(s, "");
  assert.ok(strings.length > 20);
  for (const [k, v] of strings) {
    assert.ok(!/[\x00-\x08\x0b-\x1f\x7f-\x9f\u061c\u200b-\u200f\u2028\u2029\u202a-\u202e\u2066-\u2069\ufeff]/.test(v), `${k}: ${JSON.stringify(v)}`);
    if (k !== "text" && k !== "goal") assert.ok(!v.includes("\n"), `${k} is one line`);
  }
  assert.equal(s.members.length, raw.members.length);
  assert.match(s.members[1].msg, /^<script>alert\(1\)<\/script>/, "markup stays as literal text");
});
