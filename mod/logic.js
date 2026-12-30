// Pure helpers for the Maestro panel: no herdr or gpui imports, so node --test can load them.

export const NARROW = 640;
export const SNAPSHOT_VERSION = 2;

// Symbol, word and theme color name for each player status; color is never the only signal.
// herdr's "done" only means a turn ended, so it rests like idle.
export const STATUS = {
  working: { symbol: "◐", word: "playing", color: "working" },
  blocked: { symbol: "!", word: "needs you", color: "blocked" },
  done: { symbol: "○", word: "resting", color: "idle" },
  idle: { symbol: "○", word: "resting", color: "idle" },
  error: { symbol: "✕", word: "error", color: "ansi1" },
  gone: { symbol: "⌀", word: "exited", color: "dim" },
  starting: { symbol: "◌", word: "starting", color: "dim" },
  "": { symbol: "?", word: "no status", color: "dim" },
};

// After this long a start that still beats is slow, not broken.
export const SLOW_START_MS = 2 * 60_000;

export const SPINNER = ["◐", "◓", "◑", "◒"];

export function statusOf(status) {
  return STATUS[status] ?? STATUS[""];
}


export function progressText(p) {
  if (p == null || !Number.isFinite(Number(p))) return "";
  return `${Math.max(0, Math.min(100, Math.round(Number(p))))}%`;
}

export function ago(at, now = Date.now()) {
  const t = typeof at === "number" ? at : Date.parse(at);
  if (!Number.isFinite(t)) return "";
  const s = Math.max(0, Math.round((now - t) / 1000));
  if (s < 60) return `${s}s`;
  const m = Math.floor(s / 60);
  if (m < 60) return `${m}m`;
  const h = Math.floor(m / 60);
  if (h < 24) return `${h}h`;
  return `${Math.floor(h / 24)}d`;
}

export function clock(at) {
  const d = new Date(at);
  if (Number.isNaN(d.getTime())) return "";
  return `${String(d.getHours()).padStart(2, "0")}:${String(d.getMinutes()).padStart(2, "0")}`;
}

export function size(bytes) {
  if (!bytes) return "";
  if (bytes < 1024) return `${bytes} B`;
  return `${(bytes / 1024).toFixed(1)} KB`;
}

export const SNOOZE_TIMES = ["15m","1h","1d"];

export function canSnooze(n) {
  return !!n?.key && n.type !== "blocked" && n.since_ms > 0;
}

export function snoozeArgs(ensemble,n,key) {
  if (!n?.key || (key !== "clear" && !canSnooze(n))) return null;
  const duration = SNOOZE_TIMES[Number(key)-1];
  if (!duration && key !== "clear") return null;
  return withEnsemble(key === "clear" ? ["snooze","--clear",n.key] : ["snooze",n.key,"--for",duration], ensemble, []);
}

export function needKey(n) {
  if (n.key) return n.key;
  if (n.type === "stalled") return `stalled:${n.task}`;
  return n.type === "post" ? `post:${n.seq}` : `${n.type}:${n.player}`;
}

// The one action that resolves a "needs you" item, and its key hint.
function availableTasks(tasks = [], player) {
  const done = new Set(tasks.filter(k => k.state === "done").map(k => k.id));
  return tasks.filter(k => k.state === "open" && !k.auto_to && (!player || k.reviewer !== player) &&
    !k.dependencies?.some(id => !done.has(id)))
    .sort((a,b) => a.id - b.id);
}

export function nextOpenTask(tasks, player) {
  return availableTasks(tasks ?? [], player)[0] ?? null;
}

export function needAction(n, players, tasks = []) {
  const m = players.find((x) => x.name === n.player);
  switch (n.type) {
    case "stalled":
      return { act:"ask", hint:"⏎", label:`Ask ${n.player}` };
    case "blocked":
      return { act: "open", hint: "⏎", label: "Open terminal" };
    case "post":
      return { act: "reply", hint: "r", label: "Reply" };
    case "idle": {
      const t = nextOpenTask(tasks,n.player);
      return t ? { act: "give", task: t, hint: "⏎", label: `Give #${t.id}` } : { act: "assign", hint: "⏎", label: "Give work" };
    }
    default:
      return m?.status === "gone" ? { act: "revive", hint: "⏎", label: "Revive" } : { act: "open", hint: "⏎", label: "Open" };
  }
}

// When a need began, in ms: since_ms (0 means unknown), else an idle need's RFC 3339 since.
export function needSince(n) {
  if (Number.isFinite(n?.since_ms) && n.since_ms > 0) return n.since_ms;
  const t = Date.parse(n?.since ?? "");
  return Number.isFinite(t) ? t : null;
}

// How long a need has waited, for the row: "waiting 12m".
export function needWait(n, now = Date.now()) {
  const t = needSince(n);
  if (n.since_ms === 0 || t === null) return "";
  const a = ago(t, now);
  return a ? `waiting ${a}` : "";
}

export function promptRows(lines) {
  const rows = (lines ?? []).map(line => clean(line).replace(/\n/g, " ").trimEnd());
  while (rows.length && !rows.at(-1)) rows.pop();
  return rows.filter(line => line.trim()).slice(-5);
}

export function needTask(player, tasks) {
  const task = tasks.find(t => t.id === player?.task);
  return task ? `task #${task.id} ${task.title}` : "";
}

export function replyArgs(ensemble, from, draft) {
  const body = stripMentions(draft).trim();
  return body ? cueArgs(ensemble, `@${from} ${body}`) : null;
}

export const statusDraft = n => `@${n.player} status on #${n.task}?`;

export function needText(n, now = Date.now(), tasks = []) {
  switch (n.type) {
    case "stalled": {
      const task = tasks.find(k => k.id === n.task);
      return `#${n.task} ${task?.title ?? ""} has been quiet ${ago(task?.quiet_ms, now)} (${n.player})`;
    }
    case "blocked": {
      const what = [n.kind && n.kind !== "permission" ? n.kind : "", n.msg].filter(Boolean).join(": ");
      return n.kind === "permission" ? `${n.player} wants permission${what ? `: ${what}` : ""}` : `${n.player} needs you${what ? `: ${what}` : ""}`;
    }
    case "post":
      return `${n.from}: ${stripMentions(n.text)}`;
    case "idle":
    {
      const t = nextOpenTask(tasks,n.player);
      const t0 = needSince(n);
      return `${n.player} is resting${t0 !== null ? ` for ${ago(t0, now)}` : ""}, ${t ? `#${t.id} ${t.title} is open` : "nothing queued"}`;
    }
    default:
      return `${n.player}: ${n.msg || "error"}`;
  }
}

export function stripMentions(text) {
  return String(text ?? "").replace(/^(\s*@[\w.-]+[\s,]*)+/, "");
}

// Keeps rows where they are while the pointer is over a list. Unfrozen, the list takes the
// snapshot's order. Frozen, known rows keep their place, new ones go to the end, and a row
// that went away leaves a gap (item null) instead of pulling the rows below it up.
export function stabilize(prevKeys, items, keyOf, frozen) {
  const byKey = new Map(items.map((it) => [keyOf(it), it]));
  if (!frozen || !prevKeys) return items.map((it) => ({ key: keyOf(it), item: it }));
  const rows = prevKeys.map((k) => ({ key: k, item: byKey.get(k) ?? null }));
  const seen = new Set(prevKeys);
  for (const it of items) if (!seen.has(keyOf(it))) rows.push({ key: keyOf(it), item: it });
  return rows;
}

// Puts "@name " in front of the composer text, replacing the mentions already there.
export function prefill(text, name) {
  const rest = stripMentions(text).trimStart();
  return `@${name} ${rest}`;
}

// baton routes a post by the names it starts with, so a mention counts only up front.
export function hasMention(text) {
  return stripMentions(text) !== String(text ?? "");
}

// Posts kept across snapshots, by seq, so the oldest do not drop off under a reader.
export function mergePosts(kept, incoming, limit = 500) {
  const by = new Map(kept.map((p) => [p.seq, p]));
  for (const p of incoming) by.set(p.seq, p);
  const all = [...by.values()].sort((a, b) => a.seq - b.seq);
  return all.length > limit ? all.slice(all.length - limit) : all;
}

export function recipients(p, me) {
  const to = p.to ?? [];
  if (!to.length) return "all";
  return to.map((n) => (n === me ? "you" : n)).join(", ");
}

// A name for a new player from its role: the role itself, or role-2, role-3 … when taken.
export function suggestName(role, taken) {
  const base = String(role ?? "").toLowerCase().trim().replace(/[^a-z0-9-]+/g, "-").replace(/^-+|-+$/g, "") || "player";
  const used = new Set(taken);
  if (!used.has(base)) return base;
  for (let i = 2; ; i++) if (!used.has(`${base}-${i}`)) return `${base}-${i}`;
}

// A pane address includes the machine. Only strip it once the space and terminal agree.
export function startOptions(hub, spaces, panes, terminals) {
  const live = new Map(terminals.map((t) => [t.address, t]));
  const folders = new Set(), agents = [];
  const folder = (v) => v && clean(v) === v && !/[\n\t]/.test(v) && v.trim() === v ? v : "";
  const byTab = new Map();
  for (const p of panes) {
    if (!p.terminal || hubAddress(hub, p.terminal.split("/").pop()) !== p.terminal) continue;
    if (!byTab.has(p.tab)) byTab.set(p.tab, []);
    byTab.get(p.tab).push(p);
  }
  let repo = "";
  for (const space of spaces) {
    if ((space.machine ?? null) !== (hub ?? null)) continue;
    if (folder(space.folder)) folders.add(space.folder);
    if (space.active) repo = folder(space.folder);
    for (const tab of space.tabs ?? []) {
      const rows = byTab.get(tab.id) ?? [];
      if (space.active && tab.active) {
        repo = folder(rows.find((p) => p.focused)?.cwd) || folder(rows.find((p) => folder(p.cwd))?.cwd) || repo;
      }
      for (const p of rows) {
        const address = p.terminal, id = address.split("/").pop();
        if (!/^t[0-9a-z]+$/.test(id)) continue;
        const cwd = folder(p.cwd);
        if (cwd) folders.add(cwd);
        const t = live.get(address);
        if (t?.state !== "live" || !p.app || !["idle", "done"].includes(p.status)) continue;
        if (["ensemble", "player", "kind", "role"].some((k) => t.labels?.["maestro." + k])) continue;
        const label = clean(`${id} · ${p.app} · ${space.name} / ${tab.name}`).replace(/[\n\t]/g, " ");
        agents.push({ address, id, cwd, label, tab: tab.id });
      }
    }
  }
  return { repo, folders: [...folders], agents };
}

export function startCommands({ title, goal, repo, conductor, agent, terminal }) {
  const where = repo ? ["--cwd", repo] : [];
  if (conductor === "existing") return [["init", "--conduct-terminal", terminal, "--title", title,
    ...(goal ? ["--goal", goal] : []), ...where, "--json"]];
  if (conductor !== "me") return [["init", "--conductor", agent, "--title", title, "--goal", goal, ...where, "--json"]];
  return [["init", "--title", title, ...(goal ? ["--goal", goal] : []), ...where]];
}

// The new ensemble's id from baton init: its --json object, or the line "Ensemble <id> (<title>) started…".
export function ensembleFromInit(out) {
  const text = String(out ?? "").trim();
  if (text.startsWith("{")) {
    try {
      const j = JSON.parse(text);
      const id = j.ensemble?.id ?? j.id ?? (typeof j.ensemble === "string" ? j.ensemble : null);
      if (typeof id === "string" && id) return id;
    } catch {}
  }
  return text.match(/\b(?:ensemble|ensemble)\s+([0-9a-z]+)\b/i)?.[1] ?? null;
}

// A baton that predates --json rejects the flag before doing anything; returns the command without it.
export function withoutJson(args, result) {
  if (!Array.isArray(args) || !args.includes("--json")) return null;
  if (!/flag provided but not defined: -+json/.test(String(result?.stderr ?? ""))) return null;
  return args.filter((a) => a !== "--json");
}

// A draft that is only "@name " follows the selection to the next player. A draft with words stays
// addressed as written: moving the selection must never change who a message goes to.
export function retarget(draft, name) {
  return hasMention(draft) && !stripMentions(draft).trim() ? prefill(draft, name) : draft;
}

// What clicking a player does to the draft: no recipient yet gets "@name", an empty "@x " moves to
// "@name", and words already written to someone stay theirs.
export function addressTo(draft, name) {
  return hasMention(draft) ? retarget(draft, name) : prefill(draft, name);
}

// A draft written for one ensemble keeps its words but loses names that belonged to that ensemble.
export function draftForNewEnsemble(text) {
  return stripMentions(text).trimStart();
}

// Text from baton or a terminal, made safe to show: no escape sequences, control characters
// (newlines and tabs stay) or bidi overrides that could disguise what a line says.
export function clean(text) {
  return String(text ?? "")
    .replace(/\x1b\[[0-?]*[ -\/]*[@-~]/g, "")
    .replace(/\x1b\][^\x07\x1b]*(\x07|\x1b\\)?/g, "")
    .replace(/\x1b[PX^_][^\x1b]*(\x1b\\)?/g, "")
    .replace(/\x1b./g, "")
    .replace(/\r\n?/g, "\n")
    .replace(/[\x00-\x08\x0b-\x1f\x7f-\x9f\u061c\u200b-\u200f\u2028\u2029\u202a-\u202e\u2066-\u2069\ufeff]/g, "");
}

// Every string in a snapshot comes from people and agents; clean them all once, on arrival.
// Only post text and the goal may span lines; every other field is drawn on one.
const MULTILINE = new Set(["text", "goal", "evidence", "review_note"]);
export function cleanSnapshot(v, key = "") {
  if (typeof v === "string") return MULTILINE.has(key) ? clean(v) : clean(v).replace(/\s*[\n\t]\s*/g, " ");
  if (Array.isArray(v)) return v.map((x) => cleanSnapshot(x, key));
  if (v && typeof v === "object") return Object.fromEntries(Object.entries(v).map(([k, x]) => [clean(k), cleanSnapshot(x, k)]));
  return v;
}

// Hovered row keys that still name a row on screen. Removed rows send no hover-out, so a stale key
// would freeze its list for good.
export function pruneHovered(hovered, rowKeys) {
  const keys = new Set(rowKeys);
  return new Set([...hovered].filter((k) => keys.has(k)));
}

// Whether to run `baton peek` now: only for the player an inspector drawn this frame asked for,
// only with the window visible, one at a time, and at most every 3 seconds per player.
export function shouldPeek({ want, visible, peeking, peeked, now = Date.now() }) {
  if (!want || visible === false || peeking) return false;
  return !(peeked?.name === want && now - peeked.at < 3000);
}

// The lines of `baton peek NAME --json`, cleaned; null when the output is not that object.
export function peekLines(out) {
  try {
    const j = JSON.parse(out);
    return Array.isArray(j?.lines) ? j.lines.map((l) => clean(String(l)).replace(/\n/g, " ").trimEnd()) : null;
  } catch {
    return null;
  }
}

// Whether the snapshot loop runs now. Hidden, it pauses, unless posts to you can still notify:
// then it keeps waiting, since `baton wait` blocks on the core and costs nothing while idle.
export function shouldPoll({ visible, canNotify }) {
  return visible !== false || !!canNotify;
}

// Notification tags are "post-<ensemble>-<seq>"; null for anything else.
export function parseTag(tag) {
  const m = /^post-([0-9a-z]+)-(\d+)$/.exec(String(tag ?? ""));
  return m ? { ensemble: m[1], seq: Number(m[2]) } : null;
}

// Tags to take down: those of ensembles no longer open, and the shown ensemble's posts that no longer need you.
export function staleTags(tags, openEnsembles, shown, openSeqs) {
  const ensembles = new Set(openEnsembles), seqs = new Set(openSeqs);
  return [...tags].filter((tag) => {
    const t = parseTag(tag);
    if (!t || !ensembles.has(t.ensemble)) return true;
    return t.ensemble === shown && !seqs.has(t.seq);
  });
}

// A baton without `task give` answers with the task usage line, which then does not mention give.
export function lacksTaskGive(result) {
  const err = String(result?.stderr ?? result?.message ?? "");
  return /usage: baton task\b/.test(err) && !/\bgive\b/.test(err);
}

// Where a post was sent from, for the board's hover line: "via t7", or "" when baton did not say.
export function viaText(p) {
  return typeof p?.via === "string" && p.via ? `via ${p.via}` : "";
}

// What baton doctor said about the failure on screen. key names the failure (ensemble and text); gen counts
// failures, so an answer about an earlier one, even with the same text, is dropped.
export const DOCTOR_IDLE = { key: null, gen: 0, problems: null };

// After a refresh: the next state, and ask, the gen of a doctor run to start for ensemble, or null.
// No failure, or a missing baton (no doctor to ask), clears it; the same failure again asks nothing.
export function doctorOnRefresh(d, err, text, ensemble) {
  if (!err || err.missing || !text) return { next: { key: null, gen: d.gen + 1, problems: null }, ask: null };
  const key = `${ensemble ?? ""}\n${text}`;
  if (key === d.key) return { next: d, ask: null };
  return { next: { key, gen: d.gen + 1, problems: null }, ask: d.gen + 1 };
}

// Doctor's answer for run gen, kept only while that failure is still the one on screen.
export function doctorOnAnswer(d, gen, problems) {
  return gen === d.gen && d.key !== null && problems?.length ? { ...d, problems } : d;
}

// The checks of `baton doctor --json` worth showing beside an error: failures first, then warnings.
// Returns null when the output is not doctor's {checks:[…]}.
export function doctorProblems(out) {
  let j;
  try {
    j = JSON.parse(out);
  } catch {
    return null;
  }
  if (!Array.isArray(j?.checks)) return null;
  const rank = { fail: 0, warn: 1 };
  return j.checks
    .filter((c) => c && c.state in rank)
    .map((c) => ({ state: c.state, name: clean(c.name), detail: clean(c.detail).replace(/\s+/g, " ").trim(), fix: clean(c.fix).replace(/[\n\t]+/g, " ").trim() }))
    .sort((a, b) => rank[a.state] - rank[b.state]);
}

// Posts to you that arrived since `seen` (the highest seq already announced), oldest first.
export function postsToAnnounce(needs, seen) {
  return (needs ?? []).filter((n) => n.type === "post" && n.seq > seen).sort((a, b) => a.seq - b.seq);
}

// How an exec rejection reads: the program never started, it ran past its timeout, or neither.
export function execFailure(err) {
  const msg = String(err?.message ?? err ?? "");
  if (/took longer than .* and was stopped|timed out/i.test(msg)) return "timeout";
  if (/cannot (run|start) .*(No such file|Permission denied|not found|os error (2|3|5|13)\b)/i.test(msg)) return "missing";
  return "other";
}

// Runs the first baton that starts. Only a program that could not start passes on to the next path:
// once one has run, even past its timeout, its action may have happened and must not run twice.
// The hub's ensemble names its terminals as that machine does (t3); this window reaches them as hub/t3.
export function hubAddress(hub, terminal) {
  return hub && terminal && !terminal.includes("/") ? `${hub}/${terminal}` : terminal;
}

// Where to look for baton. On a hub it runs there, so this computer's mod folder means nothing;
// exec starts in the hub's home, so .local/bin/baton is ~/.local/bin/baton there.
export function batonCandidates({ hub, prop, saved, bundled, dir }) {
  const list = hub ? [saved, "baton", ".local/bin/baton"] : [prop, saved, bundled, dir && `${dir}/baton`, "baton"];
  return list.filter(Boolean);
}

// The hub a choice names: null follows the machine of the shown space, "" is this computer.
export function pickHub(choice, spaces) {
  if (choice == null) return (spaces ?? []).find((s) => s.active)?.machine ?? null;
  return choice || null;
}

// The hub menu: the shown space, this computer, each machine herdr knows, and a chosen one that is gone.
export function hubChoices(machines, current) {
  const out = [{ choice: null, label: "Shown space", offline: false }, { choice: "", label: "This computer", offline: false }];
  for (const m of machines) {
    if (m.name) out.push({ choice: m.name, label: m.name, offline: m.layout === "unavailable" });
  }
  if (current && !out.some((c) => c.choice === current)) out.push({ choice: current, label: current, offline: true });
  return out;
}

export async function runFirst(paths, run) {
  for (const path of paths) {
    try {
      return { path, result: await run(path) };
    } catch (e) {
      const kind = execFailure(e);
      if (kind === "missing") continue;
      const f = new Error(String(e?.message ?? e).replace(/^`herdr\.exec`:\s*/, ""));
      f.timeout = kind === "timeout";
      throw f;
    }
  }
  const e = new Error("baton not found");
  e.missing = true;
  throw e;
}

// Argument lists for actions that carry the user's own text: flags first, then --, then the text,
// so a title or post that starts with "-" never reads as a flag.
export function cueArgs(ensemble, text) {
  return withEnsemble(["cue"], ensemble, ["--", text]);
}
export function taskAddArgs(ensemble, to, title, acceptance = "") {
  const flags = to ? ["--to", to] : [];
  if (acceptance) flags.push("--accept", acceptance);
  return withEnsemble(["task", "add"], ensemble, [...flags, "--", title]);
}
// give N NAME, drop N, reopen N.
export function taskArgs(ensemble, verb, n, ...rest) {
  return withEnsemble(["task", verb], ensemble, ["--", String(n), ...rest]);
}
export function leaseBreakArgs(ensemble, glob) {
  return withEnsemble(["lease", "break"], ensemble, ["--glob", "--", glob]);
}
export function addArgs(ensemble, name, { agent, role, mode }) {
  return withEnsemble(["add"], ensemble, ["--agent", agent, "--role", role, "--mode", mode, "--spawn", "--", name]);
}

// Puts --ensemble right after the subcommand words, before any positional argument.
export function withEnsemble(words, ensemble, rest) {
  return ensemble ? [...words, "--ensemble", ensemble, ...rest] : [...words, ...rest];
}

// One line for a failed baton run; never a stack trace.
export function explainFailure(err, hub = null) {
  if (err.missing && hub) return { text: `baton was not found on ${hub}.`, fix: `Install baton on ${hub}, on its PATH or in ~/.local/bin, or set its path in ⋯ → Settings.` };
  if (err.missing) return { text: "baton was not found.", fix: "Put it in mods/maestro/bin/ or on PATH, or set its path in ⋯ → Settings." };
  if (err.timeout) return { text: `baton did not answer in time (${String(err.message ?? "").replace(/^.*took longer than\s*/, "").replace(/\s*and was stopped.*$/, "") || "timeout"}).`, fix: "" };
  const first = clean(err.stderr || err.stdout || err.message || "").split("\n").map((l) => l.trim()).find(Boolean) ?? "";
  const line = first.replace(/^baton:\s*/, "").slice(0, 160);
  if (/flag provided but not defined: -ensemble\b/.test(line)) {
    const on = hub ? ` on ${hub}` : "";
    return { text: `baton${on} is older than this panel.`, fix: `Update baton${on} to the version that ships with this mod; baton version shows which one runs.` };
  }
  if (/\bstart hc connect\b/.test(line)) return { text: "baton cannot start hc, the herdr-core client.", fix: "Install herdr-core, or put hc on the PATH herdr-app runs baton with." };
  if (/\bhc connect ended\b|connection refused|cannot (connect|reach)\b.*\bherdr-core\b|\bherdr-core\b.*\b(unreachable|not running|unavailable)\b/i.test(line)) {
    // Only doctor on the selected hub knows BATON_HC and can quote the server command.
    return { text: `herdr-core is not reachable: ${line.replace(/^.*herdr-core:\s*/i, "")}`, fix: "baton doctor" };
  }
  if (err.version != null) return { text: `baton sent snapshot version ${err.version}; this panel reads version ${SNAPSHOT_VERSION}.`, fix: "Update baton and the mod together." };
  if (err.parse) return { text: "baton printed something that is not a snapshot.", fix: "baton snapshot --json" };
  return { text: line || `baton exited with code ${err.code}`, fix: "" };
}

// Checks a snapshot against docs/panel.md and returns the problems found.
export function validateSnapshot(s) {
  const bad = [];
  if (!s || typeof s !== "object") return ["not an object"];
  if (s.v !== SNAPSHOT_VERSION) bad.push(`v is ${s.v}`);
  if (typeof s.token !== "string" || !s.token) bad.push("token missing");
  if (typeof s.me !== "string") bad.push("me missing");
  for (const k of ["ensembles", "players", "needs_you", "snoozed", "posts", "tasks", "leases"]) if (!Array.isArray(s[k])) bad.push(`${k} is not an array`);
  if (bad.length) return bad;
  if (s.ensemble === null) {
    for (const k of ["players", "posts", "tasks", "leases", "needs_you", "snoozed"]) if (s[k].length) bad.push(`${k} not empty without an ensemble`);
    return bad;
  }
  for (const k of ["id", "title", "conductor", "created"]) if (typeof s.ensemble[k] !== "string") bad.push(`ensemble.${k} missing`);
  const names = new Set(s.players.map((m) => m.name));
  for (const m of s.players) {
    if (!(m.status in STATUS)) bad.push(`${m.name}: status ${m.status}`);
    for (const k of ["name", "agent", "role", "mode", "terminal", "kind", "msg"]) if (typeof m[k] !== "string") bad.push(`${m.name}: ${k} not a string`);
    if (m.progress !== null && typeof m.progress !== "number") bad.push(`${m.name}: progress`);
    if (typeof m.conductor !== "boolean") bad.push(`${m.name}: conductor`);
    if (m.task !== null && typeof m.task !== "number") bad.push(`${m.name}: task`);
    if (typeof m.undelivered !== "number" || typeof m.leases !== "number") bad.push(`${m.name}: counts`);
  }
  const conductor = s.players.filter((m) => m.conductor).map((m) => m.name);
  // When you conduct, "you" is not a player row (even if `me` names one); otherwise exactly the conductor is marked.
  if (s.ensemble.conductor === "you" || s.ensemble.conductor === s.me) {
    if (conductor.length) bad.push(`${conductor.join(", ")} marked conductor, but ${s.ensemble.conductor} leads`);
  } else if (!(conductor.length === 1 && conductor[0] === s.ensemble.conductor)) bad.push(`conductor ${s.ensemble.conductor} not marked`);
  const rank = { blocked: 0, post: 1, idle: 2, error: 3, stalled: 4 };
  const keys = new Set();
  for (const n of [...s.needs_you,...s.snoozed]) {
    if (!n.key || keys.has(n.key)) bad.push("missing or duplicate need key");
    keys.add(n.key);
  }
  for (const n of s.snoozed) {
    if (n.type === "blocked" || !Number.isFinite(Date.parse(n.until))) bad.push("invalid snooze");
  }
  let last = -1;
  for (const n of s.needs_you) {
    if (!(n.type in rank)) bad.push(`need type ${n.type}`);
    if (rank[n.type] < last) bad.push(`needs_you not sorted at ${needKey(n)}`);
    last = rank[n.type];
    if (n.type !== "post" && !names.has(n.player)) bad.push(`need for unknown player ${n.player}`);
    if (n.since !== undefined && (typeof n.since !== "string" || !Number.isFinite(Date.parse(n.since)))) bad.push(`need ${needKey(n)}: since`);
    if (n.since_ms !== undefined && !(Number.isInteger(n.since_ms) && n.since_ms >= 0)) bad.push(`need ${needKey(n)}: since_ms`);
  }
  let seq = 0;
  for (const p of s.posts) {
    if (p.seq <= seq) bad.push(`posts not oldest first at ${p.seq}`);
    seq = p.seq;
    if (!Array.isArray(p.to)) bad.push(`post ${p.seq}: to`);
    if (typeof p.att !== "string" || typeof p.size !== "number") bad.push(`post ${p.seq}: att/size`);
    if (Number.isNaN(Date.parse(p.at))) bad.push(`post ${p.seq}: at`);
    if (p.via !== undefined && (typeof p.via !== "string" || !p.via)) bad.push(`post ${p.seq}: via`);
  }
  if (typeof s.last_seq !== "number") bad.push("last_seq is not a number");
  else if (s.posts.length && s.last_seq < seq) bad.push("last_seq behind posts");
  for (const l of s.leases) {
    if (typeof l.glob !== "string" || !(names.has(l.player) || l.player === "you") || typeof l.since !== "string" || typeof l.expires !== "string") bad.push(`lease ${l.glob}: fields`);
  }
  for (const t of s.tasks) {
    if (!["open", "claimed", "done"].includes(t.state)) bad.push(`task ${t.id}: state ${t.state}`);
    if (t.state === "open" && t.owner !== "") bad.push(`task ${t.id}: open with owner ${t.owner}`);
    if (typeof t.note !== "string") bad.push(`task ${t.id}: note missing`);
  }
  return bad;
}

// ---- full view ----

export const TABS = ["tasks", "stage", "cues"];

export function tabLabel(key) {
  return key[0].toUpperCase() + key.slice(1);
}

// Keys 1 to 3 pick a tab.
export function tabForKey(key) {
  return TABS[Number(key) - 1] ?? null;
}

// The strip's item: the one held (hovered or selected) while it still needs you, else the
// oldest of the most urgent kind. needs_you comes sorted by kind; unknown times count as newest.
export function needsHead(needs, held = null) {
  if (!needs?.length) return null;
  const keep = held && needs.find((n) => needKey(n) === held);
  if (keep) return keep;
  const first = needs.filter((n) => n.type === needs[0].type);
  const at = (n) => needSince(n) ?? Infinity;
  return first.reduce((a, b) => (at(b) < at(a) ? b : a));
}



export function stalledTasks(snap) {
  return [...snap.needs_you ?? [], ...snap.snoozed ?? []].filter(n => n.type === "stalled");
}

// The tab that holds the full view: layout blocks and overlays are not panes, so a pane is a tab.
export function fullTab(panes, mod) {
  return (panes ?? []).find((p) => p.mod === mod)?.tab ?? null;
}

export function tabShown(tab, spaces, windowVisible) {
  if (!tab || windowVisible === false) return false;
  return (spaces ?? []).some((s) => s.active && s.tabs.some((t) => t.id === tab && t.active));
}

// ---- Cues tab ----

const TASK_REF = /\btask #\d+/i;

// filter: all | me | unanswered | tasks | p:NAME. A cue to @all reaches you, but answers no one.
export function cueFilter(posts, filter, me) {
  const to = (p) => p.to ?? [];
  const toMe = (p) => p.from !== me && (to(p).includes(me) || to(p).includes("all"));
  if (filter === "me") return posts.filter(toMe);
  if (filter === "tasks") return posts.filter((p) => TASK_REF.test(p.text ?? ""));
  if (filter === "unanswered") {
    const answered = new Map(); // sender → seq of your last cue to them
    const targeted = new Set();
    for (const p of posts) if (p.from === me && !p.notice) {
      if (p.answers) targeted.add(p.answers);
      else for (const n of to(p)) answered.set(n, p.seq);
    }
    return posts.filter((p) => p.from !== me && to(p).includes(me) && !targeted.has(p.seq) && !((answered.get(p.from) ?? 0) > p.seq));
  }
  if (filter?.startsWith("p:")) {
    const name = filter.slice(2);
    return posts.filter((p) => p.from === name || to(p).includes(name));
  }
  return posts;
}

// The seq to read the log from when the snapshot's newest cues skip past what is kept; null when none.
export function gapSince(kept, incoming) {
  if (!kept.length || !incoming.length) return null;
  const top = kept[kept.length - 1].seq;
  return Math.min(...incoming.map((p) => p.seq)) > top + 1 ? top : null;
}

// How many cues "Load older" asks the log for next.
export function olderWindow(have) {
  return have < 200 ? 200 : have * 2;
}

// What Remove… does, said before it happens. The snapshot can't tell who started the terminal.
export function removeNote(m) {
  const parts = [`Remove ${m.name} from the ensemble? Its leases are freed.`];
  if (m.terminal && m.status !== "gone") {
    parts.push("If baton started its terminal, baton ends it; a terminal bound with --terminal keeps running.");
  }
  if (m.mode === "worktree") parts.push("Its worktree and branch stay.");
  return parts.join(" ");
}

// The text rows of a terminal screen without trailing blanks; null when nothing is drawn yet.
export function screenLines(rows) {
  const lines = rows.map((row) => clean(row.cells.map((c) => c.text || " ").join("")).replace(/\n/g, " ").trimEnd());
  while (lines.length && !lines[lines.length - 1]) lines.pop();
  return lines.length ? lines : null;
}

// Work back from the sinks so prerequisites sit just before their earliest consumer.
export function taskGraph(tasks, selected, width = 744, height = 340) {
  const nodes = tasks.map(task => ({task, before:[], after:[], missing:[]}));
  const byId = new Map(nodes.map(n => [n.task.id,n]));
  const edges = [];
  for (const n of nodes) {
    n.parent = byId.get(n.task.parent);
    for (const id of new Set(n.task.dependencies)) {
      const from = byId.get(id);
      if (!from) { n.missing.push(id); continue; }
      n.before.push(from);
      from.after.push(n);
      edges.push({from,to:n});
    }
  }
  const pending = new Map(nodes.map(n => [n,n.after.length]));
  const queue = nodes.filter(n => !n.after.length);
  let last = 0;
  for (const n of queue) {
    n.depth = n.after.reduce((depth,k) => Math.max(depth,k.depth+1),0);
    last = Math.max(last,n.depth);
    for (const k of n.before) {
      pending.set(k,pending.get(k)-1);
      if (!pending.get(k)) queue.push(k);
    }
  }
  // Cycles and their prerequisites never drain. Keep them together in the first column.
  if (queue.length && queue.length < nodes.length) last++;
  const columns = Array.from({length:last+1}, () => []);
  for (const n of nodes) {
    n.col = n.depth != null && (n.before.length || n.after.length) ? last-n.depth : 0;
    columns[n.col].push(n);
  }
  const focus = byId.get(selected);
  const lit = new Set();
  for (const dir of ["before","after"]) {
    const seen = new Set(focus ? [focus] : []);
    for (const n of seen) {
      lit.add(n);
      for (const k of n[dir]) seen.add(k);
    }
  }
  const rows = columns.reduce((max,c) => Math.max(max,c.length),1);
  const dx = Math.max(184,Math.min(300,(width-192)/Math.max(1,last)));
  const dy = Math.max(168,Math.min(210,(height-172)/Math.max(1,rows-1)));
  const w = Math.max(width,192+dx*last), h = Math.max(height,172+dy*(rows-1));
  for (const [i,col] of columns.entries()) {
    col.sort((a,b) => (a.before[0]?.row ?? (a.after.length ? 0 : Infinity)) -
      (b.before[0]?.row ?? (b.after.length ? 0 : Infinity)) || a.task.id-b.task.id);
    col.forEach((n,j) => {
      const mean = n.before.reduce((sum,k) => sum+(k.row ?? 0),0)/n.before.length;
      n.row = i && col.length === 1 && n.before.length ? mean : j;
      n.x = (w-last*dx)/2+i*dx;
      n.y = (h-(rows-1)*dy)/2-26+n.row*dy;
    });
  }
  for (const e of edges) {
    const a = e.from, b = e.to;
    e.active = lit.has(a) && lit.has(b);
    const start = [a.x+40,a.y], end = [b.x-42,b.y];
    const mid = (a.x+b.x)/2;
    if (a === b) {
      e.points = [start,[a.x+94,a.y-60],[a.x+8,a.y-68],[a.x+8,a.y-41]];
    } else if (a.col === b.col) {
      const side = a.y < b.y ? 1 : -1, x = a.x+side*86;
      e.points = [[a.x+side*40,a.y],[x,a.y],[x,b.y],[b.x+side*42,b.y]];
    } else if (b.col > a.col+1) {
      // Cross intervening columns above the top row.
      const left = a.x+dx/2, right = b.x-dx/2;
      e.points = [start,[left,a.y],[left,12],[right,12],[right,b.y],end];
    } else if (a.y !== b.y) {
      e.points = [start,[mid,a.y],[mid,b.y],end];
    } else {
      e.points = [start,[mid,a.y-14],[mid,b.y-14],end];
    }
  }
  return {nodes,edges,focus,lit,w,h};
}

// The Tasks tab's columns. A claimed task whose owner exited or left says so, since nobody works on it.
export function taskColumns(tasks, players, needs = []) {
  const stalled = new Set(stalledTasks({needs_you:needs}).map(n => n.task));
  const cols = [["open", "Open"], ["claimed", "In progress"], ["done", "Done"]].map(([key, label]) => ({ key, label, items: [] }));
  for (const task of tasks) {
    const col = cols.find((c) => c.key === task.state);
    if (!col) continue;
    const m = task.owner && task.owner !== "you" ? players.find((x) => x.name === task.owner) : null;
    let stale = null;
    if (task.state === "claimed" && task.owner && task.owner !== "you") {
      if (!m) stale = `${task.owner} left the ensemble`;
      else if (m.status === "gone") stale = `${task.owner} exited`;
    }
    col.items.push({ task, status: m?.status ?? null, stale, stalled: stalled.has(task.id) });
  }
  cols[1].items.sort((a,b) => Number(b.stalled) - Number(a.stalled));
  return cols;
}

export function reviewLocked(task) {
  return task?.review_state === "pending" || task?.review_state === "escalated";
}

export function taskActions(task) {
  if (task.auto_to || reviewLocked(task)) return [];
  if (task.state === "open") return ["give"];
  if (task.state === "claimed") return ["give", "drop"];
  return task.state === "done" ? ["reopen"] : [];
}

// Time left on a lease: two units, seconds padded once minutes show.
export function leaseLeft(expires, now = Date.now()) {
  const s = Math.floor((Date.parse(expires) - now) / 1000);
  if (!(s > 0)) return "ending";
  const d = Math.floor(s / 86400), h = Math.floor((s % 86400) / 3600), m = Math.floor((s % 3600) / 60), sec = s % 60;
  if (d) return `${d}d ${h}h`;
  if (h) return `${h}h ${m}m`;
  if (m) return `${m}m ${String(sec).padStart(2, "0")}s`;
  return `${sec}s`;
}

// ---- stage ----

// Up to 7 players sit on an arc as circles with their name below; 8 or more sit in rows as chips.
export const SEAT = { w: 136, h: 56 }; // a chip
export const CIRCLE = { w: 150, h: 136 }; // a circle seat and its two label lines, centred on the circle
export const RADIUS = { conductor: 42, player: 34, you: 28, chip: 16 };
const GAP = 16;

export function seatShape(players) {
  return players >= 8 ? "grid" : "arc";
}

export function boxOf(p) {
  return p?.shape === "circle" ? CIRCLE : SEAT;
}

function apart(points) {
  for (let i = 0; i < points.length; i++) for (let j = i + 1; j < points.length; j++) {
    const a = points[i], b = points[j];
    if (Math.abs(a.x - b.x) < (boxOf(a).w + boxOf(b).w) / 2 && Math.abs(a.y - b.y) < (boxOf(a).h + boxOf(b).h) / 2) return false;
  }
  return true;
}

// on_size_change reports window px; .w(), .left() and friends take px before zoom.
export function unzoomed(size, zoom) {
  const z = zoom || 1;
  return { width: size.width / z, height: size.height / z };
}

// Seat centres: you at the front, the conductor behind you, the players behind the conductor.
// Circles when the players fit on an arc, chips in rows otherwise; every point says which, and its radius.
export function seatLayout(names, conductor, w, h) {
  const players = names.filter((n) => n !== conductor);
  // The conductor sits mid-stage when the arc fits round it, lower when that gives the arc more height.
  if (seatShape(players.length) === "arc") for (const mid of [0.45, 0]) {
    const at = place(names, conductor, players, w, h, CIRCLE, "circle", mid);
    if (at) return at;
  }
  return place(names, conductor, players, w, h, SEAT, "chip");
}

function place(names, conductor, players, w, h, box, shape, mid = 0) {
  const seat = (x, y, role) => ({ x, y, shape, r: shape === "chip" ? RADIUS.chip : RADIUS[role] });
  const at = {};
  const you = seat(w / 2, h - box.h / 2 - 8, "you");
  const top = 40 + box.h / 2; // keep the stage's top row clear
  // `mid` lifts the conductor that share of the way up from you; chips keep it just above you.
  const conductorY = shape === "chip" ? you.y - box.h - 24 : you.y - Math.max(box.h + 8, (you.y - top) * mid);
  if (names.includes(conductor)) at[conductor] = seat(w / 2, conductorY, "conductor");
  at.you = you;
  if (shape === "circle") {
    const rx = (w - box.w) / 2 - 8, ry = conductorY - top;
    const spots = players.map((_, i) => {
      const a = Math.PI + (Math.PI * (i + 1)) / (players.length + 1);
      return seat(w / 2 + rx * Math.cos(a), conductorY + ry * Math.sin(a), "player");
    });
    if (!apart([...spots, ...Object.values(at)])) return null;
    players.forEach((n, i) => { at[n] = spots[i]; });
    // Seats above the conductor carry their label on top, so edges leaving downward miss it.
    for (const p of spots) if (p.y < conductorY - box.h / 2) p.up = true;
    // Half the width of the name under each circle (13 px semibold is about 7.6 px a letter).
    for (const n of Object.keys(at)) at[n].lw = Math.min(CIRCLE.w / 2, Math.max(middle(n, 22).length * 3.8, 14) + 4);
    return at;
  }
  // A roughly 2:1 block in even rows, spread over the room the stage has and centred in it.
  const n = players.length, bottom = conductorY - box.h - GAP;
  const maxCols = Math.max(1, Math.floor((w - GAP) / (box.w + GAP)));
  const maxRows = Math.max(1, Math.floor((bottom - top) / (box.h + 12)) + 1);
  const rows = Math.min(maxRows, Math.ceil(n / Math.min(maxCols, Math.ceil(Math.sqrt(n * 2)))));
  const dy = rows > 1 ? Math.min((bottom - top) / (rows - 1), box.h * 3) : 0;
  const y0 = top + (bottom - top - dy * (rows - 1)) / 2;
  const spots = [];
  for (let r = 0; r < rows; r++) {
    const k = Math.floor(n / rows) + (r < n % rows ? 1 : 0);
    const dx = k > 1 ? Math.min((w - box.w - 16) / (k - 1), box.w * 2) : 0;
    for (let c = 0; c < k; c++) spots.push(seat(w / 2 + (c - (k - 1) / 2) * dx, y0 + r * dy, "player"));
  }
  players.forEach((n, i) => { at[n] = spots[i]; });
  return at;
}

// What the stage draws as arrows: who is blocked on you, then cues per sender and recipient lately.
export function stageEdges(snap, { now = Date.now(), minutes = 30, only = null, cap = 12 } = {}) {
  const edges = snap.needs_you.filter((n) => n.type === "blocked" && n.player)
    .map((n) => ({ from: n.player, to: "you", count: 0, blocked: true }));
  const counts = new Map();
  for (const p of snap.posts) {
    if (!(now - Date.parse(p.at) <= minutes * 60000)) continue;
    for (const to of p.to ?? []) {
      if (to === "all" || to === p.from) continue;
      const key = `${p.from}>${to}`;
      const e = counts.get(key) ?? { from: p.from, to, count: 0, blocked: false };
      e.count++;
      counts.set(key, e);
    }
  }
  // A stable sort keeps first-seen order among equal counts.
  const cues = [...counts.values()].sort((a, b) => b.count - a.count);
  return [...edges, ...cues].filter((e) => !only || e.from === only || e.to === only).slice(0, cap);
}

// The cue dots to fly for posts after `seen`; none on a first look, three at most per pair.
export function flightsFor(seen, posts, perPair = 3) {
  if (seen == null) return [];
  const used = new Map(), out = [];
  for (const p of posts) {
    if (p.seq <= seen) continue;
    for (const to of p.to ?? []) {
      if (to === "all" || to === p.from) continue;
      const key = `${p.from}>${to}`;
      if ((used.get(key) ?? 0) >= perPair) continue;
      used.set(key, (used.get(key) ?? 0) + 1);
      out.push({ seq: p.seq, from: p.from, to });
    }
  }
  return out;
}

export const MOTIONS = ["full", "reduced", "off"];
export function motionOf(v) {
  return MOTIONS.includes(v) ? v : "full";
}

// A circle seat is its ring and the label under it; a chip is its box. `ends` asks for the ring alone.
function inSeat(p, seat, pad = 0, ends = false) {
  if (seat.shape !== "circle") {
    const b = boxOf(seat);
    return Math.abs(p.x - seat.x) < b.w / 2 + pad && Math.abs(p.y - seat.y) < b.h / 2 + pad;
  }
  if (Math.hypot(p.x - seat.x, p.y - seat.y) < seat.r + 8 + pad) return true;
  // The label is two rows beside the ring, under it or (up) over it: the name (lw wide each side),
  // then the status line (lw2); dy runs from the ring outward.
  const dy = seat.up ? seat.y - seat.r - p.y : p.y - seat.y - seat.r;
  if (ends || dy <= 0 || dy >= 44 + pad) return false;
  const half = (seat.up ? dy >= 22 : dy < 22) ? seat.lw : seat.lw2 ?? seat.lw;
  return Math.abs(p.x - seat.x) < (half ?? CIRCLE.w / 2) + pad;
}

// A quadratic curve from seat a to seat b, bent to its left (so a reverse edge bends the other way),
// more when a seat in `others` is in the way (a graze beats a wide detour),
// and trimmed to start and end at the seats' borders.
export function edgeCurve(a, b, others, box = null) {
  const len = Math.hypot(b.x - a.x, b.y - a.y) || 1;
  const nx = -(b.y - a.y) / len, ny = (b.x - a.x) / len;
  const at = (c, t) => ({
    x: (1 - t) ** 2 * a.x + 2 * (1 - t) * t * c.x + t * t * b.x,
    y: (1 - t) ** 2 * a.y + 2 * (1 - t) * t * c.y + t * t * b.y,
  });
  // Left bends, so the two directions of a pair part; a right one only where the left leaves the stage.
  const bends = [0.05, 0.12, 0.2, 0.3, 0.45, 0.6, 0.8];
  let best = null;
  for (const k of [...bends, ...bends.map((x) => -x)]) {
    // A quadratic reaches half its control offset at the middle, so k is twice the visible bend.
    const cand = { x: (a.x + b.x) / 2 + nx * k * 2 * len, y: (a.y + b.y) / 2 + ny * k * 2 * len };
    let hits = 0, off = false;
    for (let i = 1; i < 60; i++) {
      const p = at(cand, i / 60);
      if (box && (p.x < 0 || p.x > box.w || p.y < 0 || p.y > box.h)) { off = true; break; }
      if (inSeat(p, a, 4, true) || inSeat(p, b, 4, true)) continue;
      if (others.some((o) => inSeat(p, o, 6)) || inSeat(p, a, 4) || inSeat(p, b, 4)) hits++; // its own ends' labels too
    }
    // A brief graze costs less than a wide detour across the stage.
    const score = (off ? 1e6 : 0) + (k < 0 ? 3 : 0) + hits * 2 + Math.abs(k) * 10;
    if (!best || score < best.score) best = { cand, score };
  }
  const c = best.cand;
  let t0 = 0, t1 = 1;
  while (t0 < 0.5 && inSeat(at(c, t0), a, 6, true)) t0 += 0.005;
  while (t1 > 0.5 && inSeat(at(c, t1), b, 6, true)) t1 -= 0.005;
  const s = at(c, t0), e = at(c, t1);
  // The control point of the curve between t0 and t1.
  const w0 = (1 - t0) * (1 - t1), w1 = (1 - t0) * t1 + t0 * (1 - t1), w2 = t0 * t1;
  return { sx: s.x, sy: s.y, cx: w0 * a.x + w1 * c.x + w2 * b.x, cy: w0 * a.y + w1 * c.y + w2 * b.y, ex: e.x, ey: e.y };
}

// ---- cue history ----

// The log cut into n equal spans of time, each with its cues; the last cue lands in the last span.
export function historyBuckets(posts, n = 48) {
  const times = posts.map((p) => Date.parse(p.at)).filter(Number.isFinite);
  if (!times.length) return null;
  const start = Math.min(...times);
  const end = Math.max(Math.max(...times), start + 60000); // a lone cue still spans a minute
  const size = (end - start) / n;
  const buckets = Array.from({ length: n }, (_, i) => ({ from: start + i * size, to: i === n - 1 ? end : start + (i + 1) * size, count: 0, seqs: [] }));
  for (const p of posts) {
    const t = Date.parse(p.at);
    if (!Number.isFinite(t)) continue;
    const b = buckets[Math.min(n - 1, Math.floor((t - start) / size))];
    b.count++;
    b.seqs.push(p.seq);
  }
  return { start, end, size, buckets };
}

// The cues behind the arrows at a moment of the replay, newest first.
export function historyWindow(posts, at, minutes = 30) {
  return posts.filter((p) => { const age = at - Date.parse(p.at); return age >= 0 && age <= minutes * 60000; }).reverse();
}

export function postsUpTo(posts, t) {
  return posts.filter((p) => Date.parse(p.at) <= t);
}

export function nextCueAfter(posts, t) {
  return posts.find((p) => Date.parse(p.at) > t) ?? null;
}

// Seats for a replay: today's players first, then anyone else who sent or got a cue.
export function historySeats(players, posts) {
  const names = players.map((m) => m.name);
  const seen = new Set(names);
  for (const p of posts) {
    for (const n of [p.from, ...(p.to ?? [])]) {
      if (!n || n === "you" || n === "all" || seen.has(n)) continue;
      seen.add(n);
      names.push(n);
    }
  }
  return names;
}

// While the stage is held, the seats drawn stay put, a player who left included; a newcomer waits.
export function heldSeats(at, names) {
  const keys = Object.keys(at).filter((k) => k !== "you");
  return { keys, waiting: names.filter((n) => !(n in at)) };
}

// Who joined and who left between two looks at the stage; a first look changes nothing.
export function rosterChange(prev, names) {
  if (!prev) return { joined: [], left: [] };
  const was = new Set(prev), now = new Set(names);
  return { joined: names.filter((n) => !was.has(n)), left: prev.filter((n) => !now.has(n)) };
}





export function splitRecipient(text) {
  const match = /^(@[\w.-]+)\s+/.exec(text);
  return match ? [match[1], text.slice(match[0].length)] : ["", text];
}

export function focusItem(items, previous = [], current, action) {
  if (!current) return items[0] ?? null;
  const key = needKey(current), live = new Map(items.map(n => [needKey(n), n]));
  if (action !== "skip" && live.has(key)) return live.get(key);
  if (action === "hover") return current;
  if (!items.length) return null;
  const i = previous.findIndex(n => needKey(n) === key);
  for (const n of previous.slice(i + 1)) if (live.has(needKey(n))) return live.get(needKey(n));
  return items[0];
}

export function focusDetails(n, tasks, posts) {
  const name = n.from ?? n.player;
  const phrase = {blocked: n.kind === "permission" ? "asks permission" : "needs you",
    post: "asks you", idle: "is resting", error: n.msg === "exited" ? "exited" : "stopped with an error"};
  return {
    name, headline: n.type === "stalled" ? needText(n, Date.now(), tasks) : name + " " + phrase[n.type],
    task: tasks.find(k => n.type === "stalled" ? k.id === n.task : k.owner === name && k.state === "claimed"),
    open: availableTasks(tasks,name).slice(0,2),
    last: posts.findLast(p => p.from === name || p.to?.includes(name)),
    post: n.type === "post" ? posts.find(p => p.seq === n.seq) : null,
  };
}

export const giveLabel = id => `Give #${id} to`;
export const needColor = n => n.type === "blocked" ? "attention" : n.type === "error" ? "ansi1" : "dim";

function rgb(color) {
  return /^#[0-9a-f]{6}([0-9a-f]{2})?$/i.test(color ?? "")
    ? color.slice(1,7).match(/../g).map(c => parseInt(c,16)) : null;
}

export function tint(background, color, share) {
  const a = rgb(background), b = rgb(color);
  if (!a || !b) return background;
  return "#" + a.map((c,i) => Math.round(c+(b[i]-c)*share).toString(16).padStart(2,"0")).join("");
}

export function contrast(a,b) {
  const luminance = color => {
    const c = rgb(color)?.map(v => v/255).map(v => v <= .04045 ? v/12.92 : ((v+.055)/1.055)**2.4);
    return c ? .2126*c[0]+.7152*c[1]+.0722*c[2] : null;
  };
  const x = luminance(a), y = luminance(b);
  return x == null || y == null ? 0 : (Math.max(x,y)+.05)/(Math.min(x,y)+.05);
}

export function readable(color, background, foreground) {
  if (!rgb(color) || !rgb(background)) return color;
  const target = foreground ?? (contrast(background,"#ffffff") > contrast(background,"#000000") ? "#ffffff" : "#000000");
  for (let step=0; step<=20; step++) {
    const ink = tint(color,target,step/20);
    if (contrast(ink,background) >= 4.5) return ink;
  }
  return target;
}

// OKLab matrices: https://bottosson.github.io/posts/oklab/
function oklab(color) {
  const [r,g,b] = rgb(color).map(v => v/255).map(v => v <= .04045 ? v/12.92 : ((v+.055)/1.055)**2.4);
  const l = Math.cbrt(.4122214708*r+.5363325363*g+.0514459929*b);
  const m = Math.cbrt(.2119034982*r+.6806995451*g+.1073969566*b);
  const s = Math.cbrt(.0883024619*r+.2817188376*g+.6299787005*b);
  return [.2104542553*l+.7936177850*m-.0040720468*s,
    1.9779984951*l-2.4285922050*m+.4505937099*s,
    .0259040371*l+.7827717662*m-.8086757660*s];
}

function oklchColor(lightness,chroma,hue) {
  const a = chroma*Math.cos(hue), b = chroma*Math.sin(hue);
  const l = (lightness+.3963377774*a+.2158037573*b)**3;
  const m = (lightness-.1055613458*a-.0638541728*b)**3;
  const s = (lightness-.0894841775*a-1.2914855480*b)**3;
  const linear = [4.0767416621*l-3.3077115913*m+.2309699292*s,
    -1.2684380046*l+2.6097574011*m-.3413193965*s,
    -.0041960863*l-.7034186147*m+1.7076147010*s];
  if (linear.some(v => v < 0 || v > 1)) return null;
  return "#"+linear.map(v => Math.round(255*(v <= .0031308 ? 12.92*v : 1.055*v**(1/2.4)-.055))
    .toString(16).padStart(2,"0")).join("");
}

const attentionColors = new Map();

export function attentionColor(t) {
  if (![t.working,t.ansi1,t.background].every(rgb)) return t.blocked;
  const key = JSON.stringify([t.working,t.ansi1,t.background,t.foreground,t.muted]);
  if (!attentionColors.has(key)) attentionColors.set(key,deriveAttentionColor(t));
  return attentionColors.get(key);
}

function deriveAttentionColor(t) {
  const ends = [oklab(t.working),oklab(t.ansi1)];
  const angles = ends.map(([,a,b]) => Math.atan2(b,a));
  const arc = Math.atan2(Math.sin(angles[1]-angles[0]),Math.cos(angles[1]-angles[0]));
  const hue = angles[0]+arc/2;
  const chroma = ends.reduce((sum,[,a,b]) => sum+Math.hypot(a,b),0)/2;
  const middle = (ends[0][0]+ends[1][0])/2;
  const inks = [...ends,...[t.foreground,t.muted].filter(rgb).map(oklab)];
  const minimum = chroma*.8;
  const search = (angle, strict) => {
    let best, score = -1;
    for (let li=0; li<=70; li++) for (let ci=0; ci<=140; ci++) {
      const lightness = middle+Math.ceil(li/2)*.01*(li%2 ? -1 : 1);
      const candidate = oklchColor(lightness,minimum+ci*.002,angle);
      if (!candidate || contrast(candidate,t.background) < 4.5) continue;
      const lab = oklab(candidate), c = Math.hypot(lab[1],lab[2]);
      if (c < minimum) continue;
      const delta = Math.min(...inks.map(ink => Math.hypot(...lab.map((v,i) => v-ink[i]))));
      if (strict && delta >= .1) return candidate;
      if (delta > score) { best = candidate; score = delta; }
    }
    return strict ? null : best;
  };
  // Keep neutral ink separate as well as status colors before considering the orange fallback.
  return search(hue,true) ?? search(43*Math.PI/180,true) ?? search(43*Math.PI/180,false)
    ?? readable("#c06010",t.background,t.foreground);
}

export function waitColor(n,t,background = t.surface ?? t.background,now = Date.now()) {
  const age = now - (needSince(n) ?? now);
  const color = n.type === "error" || age > 30*60_000 ? t.ansi1 : age > 10*60_000 || n.type === "blocked" ? t.attention : t.muted ?? t.dim;
  return readable(color,background,t.foreground);
}

export function giveCandidates(players, owner) {
  return players.filter(m => m.name !== owner && m.status && m.status !== "gone" && m.status !== "starting");
}

export const CHOICE_GAP = 3;

export function choiceHeight(where) {
  return where === "focus" ? 30 : 28;
}

export function choiceLines(p, answers) {
  return (p.options ?? []).map((text,i) => ({
    number:i+1, text, chosen:answers.get(p.seq) === i+1, recommended:p.recommend === i+1,
  }));
}

// A line cut after each sentence; joined again it is the same line.
function sentences(line) {
  return line.split(/(?<=[。！？][」』）”]*)(?![」』）”])(?=.)|(?<=(?<!\b(?:e\.g|i\.e|vs|etc|\d+))[.!?]["')\]]*)(?=\s)/u);
}

const LIST_ITEM = /^\s*([-*•]|\d+[.)])\s+(.*)$/;

// A cue as its first sentence, which says what it is about, and the rest.
export function leadOf(text) {
  const all = (stripMentions(text) || String(text ?? "")).trim();
  let lead = "";
  for (const part of sentences(all.split("\n", 1)[0])) {
    lead += part;
    if (columns(lead) >= 10) break;
  }
  return { lead: lead.trim(), rest: all.slice(lead.length).trim() };
}

// Text as short paragraphs: its own lines, with a long one split between sentences. `tight` marks a line
// that followed the one above without a blank line, `mark` the bullet or number of a list item.
export function paragraphs(text, most = 200) {
  const out = [];
  let tight = false;
  for (const line of String(text ?? "").split("\n")) {
    if (!line.trim()) { tight = false; continue; }
    const item = line.match(LIST_ITEM);
    let part = "";
    const push = () => {
      out.push({ mark: "", text: part.trimEnd(), tight });
      part = "";
      tight = false;
    };
    if (item) {
      out.push({ mark: item[1], text: item[2].trimEnd(), tight });
    } else {
      for (const next of sentences(line)) {
        if (part && columns(part + next) > most) { push(); part = next.trimStart(); } else part += next;
      }
      push();
    }
    tight = true;
  }
  return out;
}

// Width in half-width columns, where a CJK character or an emoji takes two.
const WIDE = /[\u1100-\u115f\u2e80-\ua4cf\uac00-\ud7a3\uf900-\ufaff\ufe30-\ufe6f\uff00-\uff60\uffe0-\uffe6\u{1f300}-\u{1faff}]/u;
export function columns(text) {
  let n = 0;
  for (const c of String(text ?? "")) n += WIDE.test(c) ? 2 : 1;
  return n;
}

export function clip(text, most) {
  let used = 0, out = "";
  for (const c of String(text ?? "")) {
    used += columns(c);
    if (used > most) return out.trimEnd() + "…";
    out += c;
  }
  return out;
}

const TASK_YOURS = /\btask #\d+ is yours\b/;

// The Cues tab as blocks: a time line at the start and after a pause or a new day, each cue,
// and a run of notices from one sender as one line.
export function cueBlocks(posts, pause = 30 * 60000) {
  const blocks = [];
  let last = null;
  for (const p of posts) {
    const at = new Date(p.at);
    if (!Number.isNaN(at.getTime())) {
      const newDay = !!last && last.toDateString() !== at.toDateString();
      if (!last || newDay || at - last >= pause) {
        const day = newDay ? `${at.getMonth() + 1}/${at.getDate()} ` : "";
        blocks.push({ type: "time", key: `t${p.seq}`, posts: [], label: day + clock(p.at) });
      }
      last = at;
    }
    const prev = blocks[blocks.length - 1];
    if (!p.notice) blocks.push({ type: "cue", key: `c${p.seq}`, posts: [p] });
    else if (prev?.type === "notices" && prev.posts[0].from === p.from) prev.posts.push(p);
    else blocks.push({ type: "notices", key: `n${p.seq}`, posts: [p] });
  }
  return blocks;
}

export function noticeText(posts, me) {
  const [p] = posts, from = p.from === me ? "you" : p.from;
  if (posts.length === 1) return `${from} → ${recipients(p, me)}: ${stripMentions(p.text).replace(/\s+/g, " ")}`;
  return posts.every((x) => TASK_YOURS.test(x.text ?? "")) ? `${from} gave out ${posts.length} tasks` : `${posts.length} notices from ${from}`;
}

// ---- full screen ----

// The layout blocks to hide so the active tab fills the window: the shown siblings of every block
// on the way from the root to it. A stack shows one child at a time, so its siblings stay.
export function chromeIds(tree) {
  const path = [];
  const walk = (n, trail) => {
    if (!n || typeof n !== "object") return false;
    if (n.content?.tab === "active") { path.push(...trail, n); return true; }
    return (n.children ?? []).some((c) => walk(c, [...trail, n]));
  };
  walk(tree, []);
  const ids = [];
  for (let i = 0; i < path.length - 1; i++) {
    if (path[i].type === "stack") continue;
    for (const c of path[i].children ?? []) if (c !== path[i + 1] && c.id && !c.hidden) ids.push(c.id);
  }
  return ids;
}

// ---- seats ----

// Herdr's program icon for an agent baton knows: its program table names agy "antigravity".
const PROGRAM = { agy: "antigravity" };
export function agentIcon(agent, programs) {
  const key = PROGRAM[agent] ?? agent;
  const p = programs?.find((x) => x.key === key);
  if (p?.icon) return { path: p.icon, tint: !!p.tint };
  return key ? { path: `icons/${key}.svg`, tint: true } : null;
}

// One row per task for the Tasks list: work in progress first (stalled or stale on top), then open, then done.
export function taskList(tasks, players, needs = []) {
  const [open, claimed, done] = taskColumns(tasks, players, needs);
  claimed.items.sort((a, b) => Number(!!(b.stalled || b.stale)) - Number(!!(a.stalled || a.stale)));
  return [...claimed.items, ...open.items, ...done.items];
}

// A long name cut in the middle: names a conductor picks often differ at the end (batch-1, batch-2).
export function middle(name, max) {
  const chars = [...String(name ?? "")];
  if (chars.length <= max) return chars.join("");
  const tail = Math.floor((max - 1) / 2), head = max - 1 - tail;
  return chars.slice(0, head).join("") + "…" + chars.slice(chars.length - tail).join("");
}
