import { test } from "node:test";
import assert from "node:assert/strict";
import { readFileSync, readdirSync, existsSync } from "node:fs";
import { fileURLToPath } from "node:url";
import { dirname, join } from "node:path";
import { validateSnapshot } from "../logic.js";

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
  for (const s of ["working", "blocked", "done", "idle", "error", "gone", ""]) assert.ok(statuses.has(s), `status ${JSON.stringify(s)}`);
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
