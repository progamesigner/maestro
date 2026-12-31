// Maestro panel: what needs you first, then the ensemble, the board and the selected player.
// It only reads `baton snapshot --json`, sleeps in `baton wait`, and runs baton for every action.
// The same mod is the full view when a tab opens it with props {view: "full", hub, ensemble}.

import { View, div, svg, image, PathBuilder } from "gpui-kit";
import { v_flex, h_flex, InputState, Input, TextareaState, Textarea, ScrollHandle, Popover } from "gpui-base";
import { exec, appHome, checking, run, theme, panes, terminalRows, props as hostProps, nextCommand, window as appWindow } from "herdr";
import * as herdr from "herdr";
import * as L from "./logic.js";

const DEFAULT_SOURCE = Object.freeze({kind:"maestro"});
const PROFILE = /^[A-Za-z][A-Za-z0-9_]{0,31}$/;
const MOD = "maestro";
const AGENTS = ["claude", "codex", "agy", "pi"];
const MODES = ["shared", "worktree", "readonly"];
const MODE_LABEL = { shared: "Shared checkout", worktree: "Own worktree", readonly: "Read-only" };
const ROW = 26;
const CUES_SHOWN = 200; // cues drawn at once; "Load older" adds as many
const ICON = (name) => `mods/${MOD}/icons/${name}.svg`;
// [group, [[keys, what they do]]]; `full` groups exist only in the full view.
const KEYS = [
  ["Full view", [[["1", "2", "3"], "Tasks, Stage, Cues"], [["Enter"], "Do what the Needs you strip offers"], [["Esc"], "Leave full screen"]], "full"],
  ["Needs you", [[["1", "–", "4"], "Answer the selected question"], [["f"], "Focus on one item at a time"],
    [["s"], "Snooze, then 1, 2 or 3 for 15m, 1h or 1d"]]],
  ["Cues", [[["/"], "Write a cue"], [["r"], "Reply to the selected cue"]]],
  ["Cue history", [[["←", "→"], "Previous or next cue"], [["Space"], "Play or pause"]], "full"],
  ["Anywhere", [[["j", "k"], "Move through the list"], [["Enter"], "Open the terminal, or do the item's action"],
    [["Esc"], "Stop writing, or close what is open"], [["?"], "Show or hide these keys"]]],
];
const MODE_TEXT = {
  shared: "Edits the same files as everyone else; it takes a lease on them first.",
  worktree: "Edits its own copy of the repository, on its own branch.",
  readonly: "For review and testing: it is told not to edit, and cannot take a lease.",
};
const MOTION_TEXT = {
  full: "Cues fly between players, and a player that needs you pulses.",
  reduced: "Seats still move and fade; nothing pulses or flies.",
  off: "Nothing moves.",
};

export default class MaestroPanel extends View {
  init(_props, cx) {
    this.full = hostProps()?.view === "full";
    this.tab = L.TABS.includes(hostProps()?.tab) ? hostProps().tab : L.TABS[0];
    this.cueView = "all"; // all | me | unanswered | tasks | p:NAME
    this.older = 0; // how many cues "Load older" last asked the log for
    this.loadingOlder = false;
    this.shownCues = [];
    this.cueRows = [];
    this.cueCount = CUES_SHOWN;
    this.openNotices = new Set();
    this.latestH = 0;
    this.playerMenu = null; // the player whose ⋯ is open in the sidebar
    this.stripOpen = false;
    this.stripHeld = null; // the strip's item while the pointer is on it
    this.wasShown = false;
    this.stayOut = !herdr.shared?.("maestro.hidden"); // restoring a saved tab is not a full-screen request
    this.targetAt = Date.now(); // only "Open full view" requests newer than this copy apply
    this.from = hostProps()?.from ?? null; // the tab Full screen was opened from, for Esc
    this.hidden = null; // {ids, os}: the layout blocks this copy hid, and whether it entered OS full screen
    this.programs = null; // Herdr's program table, for agent icons
    this.cardMore = false; // the stage card's "more" section
    this.snap = null;
    this.err = null;
    this.doc = L.DOCTOR_IDLE; // what baton doctor said about this.err
    this.notice = null;
    this.busy = false;
    this.gen = 0;
    this.ensembleId = hostProps()?.ensemble ?? null;
    this.batonPath = null;
    this.hubChoice = hostProps()?.hub ?? localStorage.getItem("maestro.hub"); // null: follow the shown space
    this.hub = L.pickHub(this.hubChoice, herdr.spaces?.()); // null: this computer
    this.posts = [];
    this.postsEnsemble = null;
    this.width = 420;
    this.sel = null; // {kind: "need" | "player" | "post" | "task", key}
    this.recipient = "";
    this.hovered = { needs: new Set(), ensemble: new Set() };
    this.leftAt = { needs: 0, ensemble: 0 };
    this.order = { needs: null, ensemble: null };
    this.rendered = { needs: [], ensemble: [] };
    this.unseen = 0;
    this.scrollToEnd = true;
    this.drawer = null; // menu | ensembles | add | settings | help
    this.bodies = {};
    this.expanded = new Set();
    this.diff = null; // {name, text, loading}
    this.confirmKill = null;
    this.confirmRemove = null;
    this.assignFor = null;
    this.typing = 0;
    this.form = { conductor: "me", agent: "claude", addAgent: "claude", mode: "worktree" };

    this.handle = cx.focus_handle();
    this.ensembleScroll = ScrollHandle.new();
    this.needsScroll = ScrollHandle.new();
    this.cueScroll = ScrollHandle.new();

    this.peeks = new Map();
    this.peekWant = new Set();
    this.focusIn = this.input("Enter to send", cx => this.submitFocus(cx));
    this.replyFields = new Map();
    this.replyIn = null;
    this.composer = this.input("", (cx) => this.send(cx));
    this.composer.on("change", (_e, cx) => {
      if (!this.recipient && L.splitRecipient(this.composer.value())[0]) this.setDraft(this.composer.value());
      cx.notify();
    });
    this.titleIn = this.input("Checkout revamp", (cx) => this.startEnsemble(cx));
    this.goalIn = this.watch(TextareaState.new({ placeholder: "What the ensemble should get done", rows: 3 }));
    this.repoIn = this.input("~/src/shop", (cx) => this.startEnsemble(cx));
    this.repoIn.on("change", (_e, cx) => { this.resetStartReview(); cx.notify(); });
    this.roleIn = this.input("engineer", (cx) => this.addPlayer(cx));
    this.roleIn.on("change", (_e, cx) => cx.notify());
    this.nameIn = this.input("", (cx) => this.addPlayer(cx));
    this.taskIn = this.input("Task title", (cx) => this.assignTask(cx));
    this.newTaskIn = this.input("New task title, Enter to add", (cx) => this.addTask(cx));
    this.acceptIn = this.input("Acceptance criterion (optional)", (cx) => this.addTask(cx));
    this.giveFor = null; // {task, where} owns the single open handoff surface
    this.motion = L.motionOf(localStorage.getItem("maestro.motion"));
    this.flights = []; // cue dots in the air: {id, from, to, phase}
    this.flightSeen = null; // the last cue the stage saw while shown; null flies nothing
    this.stageNames = null; // players at the stage's last look, for seats fading in and out
    this.entering = new Set();
    this.leaving = new Map(); // name -> its last seat centre, kept while it fades out
    this.seatAt = {};
    this.stageHolders = new Set(); // "stage" and "side" while the pointer is on them
    this.heldAt = null; // seat places kept while the stage is held
    this.holdRun = 0;
    this.confirmBreak = null; // the lease glob a Break waits to confirm
    this.batonIn = this.input("Found automatically", (cx) => this.saveSettings(cx));

    this.announced = {}; // ensemble id → highest post-to-you seq already announced
    this.notified = new Set();
    this.badge = null;
    if (checking()) return;
    cx.spawn(async (cx) => {
      try { this.programs = await herdr.knownAgents?.(); } catch {}
      cx.notify();
    });
    // A click on a "post to you" notification opens the composer to its sender. Older herdr-app
    // builds lack these calls, so the panel only uses them when they exist.
    if (herdr.nextSystemNotificationClick && !this.full) {
      cx.spawn(async (cx) => {
        for (;;) {
          const click = await herdr.nextSystemNotificationClick();
          const tag = L.parseTag(click?.tag);
          if (!tag) continue;
          // An ensemble closed since (or never seen) is not opened from an old notification.
          if (!this.snap?.ensembles.some((c) => c.id === tag.ensemble)) {
            this.withdraw(click.tag);
            continue;
          }
          if (tag.ensemble !== this.snap.ensemble?.id) {
            this.ensembleId = tag.ensemble;
            await this.refresh(cx);
          }
          const seq = tag.seq;
          const p = this.snap?.needs_you.find((n) => n.type === "post" && n.seq === seq) ?? this.posts.find((x) => x.seq === seq);
          if (p) this.compose(p.from, cx);
          cx.notify();
        }
      });
    }

    cx.spawn(async (cx) => {
      let backoff = 1000;
      for (;;) {
        const visible = this.full ? this.shown() : appWindow()?.visible;
        if (!L.shouldPoll({ visible, canNotify: !this.full && !!herdr.systemNotify })) {
          await cx.sleep(2000);
          continue;
        }
        const ok = await this.refresh(cx);
        if (!ok || !this.snap) {
          await cx.sleep(backoff);
          backoff = Math.min(backoff * 2, 15000);
          continue;
        }
        backoff = 1000;
        try {
          const r = await this.baton(L.withEnsemble(["wait"], this.ensembleId, ["--changed", this.snap.token, "--timeout", "25s"]), 40000);
          if (r.code !== 0 && r.code !== 3) await cx.sleep(2000); // a baton without wait: poll gently
        } catch {
          await cx.sleep(2000);
        }
      }
    });
    cx.spawn(async (cx) => {
      for (;;) {
        const c = await nextCommand();
        // With the full view in front, it takes the commands; the sidebar leaves them alone.
        if (!this.full && c !== "focus" && this.fullShown()) continue;
        if (c === "focus") this.handle.focus();
        else if (c === "compose") this.composer.focus();
        else if (c === "help") this.drawer = this.drawer === "help" ? null : "help";
        else if (this.full && c.startsWith("tab-") && L.TABS.includes(c.slice(4))) this.showTab(c.slice(4));
        cx.notify();
      }
    });
    // Idle times on the roster, and the terminal preview, change without a snapshot.
    if (this.full) cx.timer.every(150, (cx) => this.fullTick(cx)); // often, so its tab never shows framed first
    cx.timer.every(1000, (cx) => {
      if (this.full && !this.fullShown()) return;
      if (!this.full) {
        const left = herdr.shared?.("maestro.hidden");
        // A full view that went away without giving back; one just asked for gets time to appear.
        if (left && Date.now() - (left.at ?? 0) > 3000 && !this.fullShown(true)) this.giveBack(left);
      }
      if (!this.full && appWindow()?.visible === false) return; // nothing to draw while hidden; fullTick checked
      if (this.hubChoice == null) this.useHub(L.pickHub(null, herdr.spaces?.()), cx);
      this.refreshPeek(cx);
      const thaw = ["needs", "ensemble"].some((k) => this.order[k] && !this.frozen(k));
      const tick = Date.now() - (this.lastTick ?? 0) > (this.ticking ? 1000 : this.previewing ? 3000 : 30000);
      if (thaw || tick) {
        this.lastTick = Date.now();
        cx.notify();
      }
    });
  }

  // ---- full view ----

  fullShown(visible = appWindow()?.visible) {
    try {
      return L.tabShown(L.fullTab(panes(), MOD), herdr.spaces?.(), visible);
    } catch {
      return false;
    }
  }

  // The full view counts as shown only while its own tab is in front (only one is opened).
  shown() {
    return this.full ? this.fullShown() : appWindow()?.visible !== false;
  }

  // Several times a second: follow "Full screen" from the sidebar, fill the window while the tab is in front,
  // and give the window back when it is not. Returns true when there is nothing to draw.
  fullTick(cx) {
    const space = herdr.spaces?.()?.find(s => s.active)?.id;
    const switched = this.lastSpace != null && space !== this.lastSpace;
    if (space != null) this.lastSpace = space;
    if (switched) this.stayOut = true;
    const want = herdr.shared?.("maestro.target");
    if (want && want.at > this.targetAt) {
      this.targetAt = want.at;
      this.hubChoice = want.hub ?? "";
      const hub = L.pickHub(this.hubChoice, herdr.spaces?.());
      if (hub !== this.hub) this.useHub(hub, cx);
      this.ensembleId = want.ensemble ?? null;
      this.from = want.from ?? this.from;
      this.stayOut = false;
      if (L.TABS.includes(want.tab)) this.showTab(want.tab);
      cx.spawn(async (cx) => this.refresh(cx));
    }
    const shown = this.fullShown();
    if (shown && !this.wasShown) cx.spawn(async (cx) => this.refresh(cx));
    const front = this.fullShown(true); // macOS hides the window while it goes in or out of full screen
    if (!front && !switched) this.stayOut = false; // allow re-entry when selecting the tab in this space
    if (shown && !this.hidden && !this.stayOut) {
      this.hidden = herdr.shared?.("maestro.hidden") ?? null; // the sidebar hid them when it opened this
      if (!this.hidden) this.fillWindow();
      cx.notify();
    }
    if (!front && this.hidden) this.giveBack();
    this.wasShown = shown;
    return !shown;
  }

  // Hides the blocks around the active tab and enters OS full screen; remembers both to undo them.
  fillWindow() {
    let ids = [];
    const sidebars = [];
    // A layout can give Maestro any block ID or put it inside a stack.
    const visit = (node, block) => {
      if (!node || node.hidden) return;
      if (ids.includes(node.id)) block = node.id;
      if (block && node.content?.mod === MOD) sidebars.push(block);
      const children = node.children ?? [];
      if (node.type === "stack") {
        visit(children.find(c => !c.hidden && c.id === node.active) ?? children.find(c => !c.hidden), block);
      } else {
        for (const child of children) visit(child, block);
      }
    };
    try {
      const layout = herdr.layout?.();
      ids = L.chromeIds(layout);
      visit(layout);
    } catch {}
    for (const id of ids) try { run("layout.hide", { id }); } catch {}
    let os = false;
    try { if (!window.is_fullscreen()) { window.toggle_fullscreen(); os = true; } } catch {}
    const hidden = { ids, os, sidebars, space: herdr.spaces?.()?.find(s => s.active)?.id, at: Date.now() };
    if (this.full) this.hidden = hidden;
    herdr.setShared?.("maestro.hidden", hidden);
  }

  // Shows what fillWindow hid. Any copy may call it, so a crash or a reload never leaves Herdr bare.
  giveBack(hidden = this.hidden ?? herdr.shared?.("maestro.hidden")) {
    const away = hidden?.space && hidden.space !== herdr.spaces?.()?.find(s => s.active)?.id;
    for (const id of hidden?.ids ?? []) {
      if (away && hidden.sidebars?.includes(id)) continue;
      try { run("layout.show", { id }); } catch {}
    }
    try { if (hidden?.os && window.is_fullscreen()) window.toggle_fullscreen(); } catch {}
    this.hidden = null;
    herdr.setShared?.("maestro.hidden", null);
  }

  // Esc with nothing else to close: back to the tab Full screen came from.
  exitFull() {
    this.giveBack();
    this.stayOut = true;
    try { if (this.from) run("tab.select", { id: this.from }); } catch {}
  }

  async close() {
    if (this.hidden) this.giveBack();
  }

  // Opens the full view on what this panel shows, or brings the open one to it.
  openFull(tab = null) {
    let from = null;
    try { from = herdr.spaces?.()?.find((s) => s.active)?.tabs.find((x) => x.active)?.id ?? null; } catch {}
    const target = { hub: this.hub ?? "", ensemble: this.shownEnsemble, tab, from, at: Date.now() };
    try {
      const open = L.fullTab(panes(), MOD);
      if (open) {
        herdr.setShared?.("maestro.target", target);
        run("tab.select", { id: open });
      } else {
        run("tab.new", { mod: MOD, name: "Maestro", props: { view: "full", hub: target.hub, ensemble: target.ensemble, tab, from } });
      }
      if (!this.full && !herdr.shared?.("maestro.hidden")) this.fillWindow(); // in the same step, or the tab shows framed first
    } catch (e) {
      this.notice = `Could not open full screen: ${e?.message ?? e}`;
    }
  }

  input(placeholder, submit) {
    const s = this.watch(InputState.new({ placeholder }));
    s.on("submit", (_e, cx) => submit(cx));
    return s;
  }

  watch(s) {
    s.on("focus", (_e, cx) => { this.typing++; cx.notify(); });
    s.on("blur", (_e, cx) => { this.typing = Math.max(0, this.typing - 1); cx.notify(); });
    return s;
  }

  // ---- baton ----

  // Where the Settings path for baton is kept: one per hub, since each machine has its own.
  batonKey() {
    return this.hub ? `maestro.baton@${this.hub}` : "maestro.baton";
  }

  candidates() {
    const dir = `${appHome()}/mods/${MOD}/bin`;
    let bundled = null;
    try {
      const os = { darwin: "darwin", linux: "linux" }[process.platform];
      const arch = { x64: "amd64", arm64: "arm64" }[process.arch];
      if (os && arch) bundled = `${dir}/baton-${os}-${arch}`;
    } catch {}
    return L.batonCandidates({ hub: this.hub, prop: hostProps()?.baton, saved: localStorage.getItem(this.batonKey()), bundled, dir });
  }

  // A player's terminal as this window names it.
  addr(terminal) {
    return L.hubAddress(this.hub, terminal);
  }

  // Saves the hub picked in Settings: null follows the shown space, "" is this computer.
  chooseHub(choice, cx) {
    this.hubChoice = choice;
    if (this.full) return this.useHub(L.pickHub(choice, herdr.spaces?.()), cx); // a full view keeps its own
    if (choice === null) localStorage.removeItem("maestro.hub");
    else localStorage.setItem("maestro.hub", choice);
    this.useHub(L.pickHub(choice, herdr.spaces?.()), cx);
  }

  // Switches to the ensembles on another machine's core (null: this computer) and starts over there.
  useHub(hub, cx) {
    if (hub === this.hub) return;
    this.invalidateSources();
    this.hub = hub;
    this.batonPath = null;
    this.ensembleId = null;
    this.snap = null;
    this.err = null;
    this.doc = L.DOCTOR_IDLE;
    this.batonIn.set_value(localStorage.getItem(this.batonKey()) ?? "");
    cx.spawn(async (cx) => this.refresh(cx));
  }

  async baton(args, timeout = 30000) {
    const rest = this.candidates().filter((c) => c !== this.batonPath);
    const tries = this.batonPath ? [this.batonPath, ...rest] : rest;
    try {
      const on = this.hub;
      if (args[0] === "revive" || (args[0] === "init" && args[1] === "--conductor") ||
          (args[0] === "add" && args.includes("--spawn"))) {
        const spaces = (herdr.spaces?.() ?? []).filter(s => (s.machine ?? null) === on);
        const id = (spaces.find(s => s.active) ?? spaces[0])?.id;
        // Remote space IDs carry the machine prefix in the window, but not on the core.
        const local = on && id?.startsWith(on + "/") ? id.slice(on.length + 1) : id;
        if (local) args = [args[0], "--space", local, ...args.slice(1)];
      }
      const { path, result } = await L.runFirst(tries, (path) => exec(path, args, on ? { timeout, on } : { timeout }));
      if (on !== this.hub) throw new Error("the hub changed");
      this.batonPath = path;
      return result;
    } catch (e) {
      if (e.missing) this.batonPath = null;
      throw e;
    }
  }


  async refresh(cx) {
    const gen = ++this.gen;
    const ensemble = this.ensembleId; // doctor checks the ensemble this snapshot asked for
    let next = null;
    let err = null;
    try {
      const r = await this.baton(L.withEnsemble(["snapshot"], ensemble, ["--json"]));
      if (r.code !== 0) err = r;
      else {
        try {
          next = L.cleanSnapshot(JSON.parse(r.stdout));
          if (next?.v !== L.SNAPSHOT_VERSION) err = { version: next?.v };
        } catch {
          err = { parse: true };
        }
      }
    } catch (e) {
      err = e;
    }
    if (gen !== this.gen) return !err;
    this.err = err ? L.explainFailure(err, this.hub) : null;
    // Once per failure, ask baton doctor what is wrong; a missing baton has no doctor to ask.
    const { next: doc, ask } = L.doctorOnRefresh(this.doc, err, this.err?.text, ensemble);
    this.doc = doc;
    if (ask !== null) cx.spawn(async (cx) => this.runDoctor(cx, ask, ensemble));
    if (!err) this.apply(next,cx);
    if (!err && this.focusMode) this.updateFocus(cx);
    if (!err) this.launchFlights(cx);
    if (!err) this.animateStage(cx);
    if (!err && this.gap != null) this.readLog(["--since", String(this.gap), "-n", "0"], cx);
    cx.notify();
    return !err;
  }

  async runDoctor(cx, gen, ensemble) {
    let problems = null;
    try {
      const r = await this.baton(L.withEnsemble(["doctor"], ensemble, ["--json"]), 60000);
      problems = L.doctorProblems(r.stdout);
    } catch {}
    this.doc = L.doctorOnAnswer(this.doc, gen, problems);
    cx.notify();
  }

  apply(next,cx) {
    const id = next.ensemble?.id ?? null;
    if (id !== this.postsEnsemble || next.ensemble?.repo !== this.snap?.ensemble?.repo) this.invalidateSources();
    if (id !== this.postsEnsemble) {
      this.posts = [];
      this.older = 0;
      this.postsEnsemble = id;
      this.stripHeld = null;
      this.sel = null;
      this.bodies = {};
      this.expanded = new Set();
      this.unseen = 0;
      this.scrollToEnd = true;
      this.cueCount = CUES_SHOWN;
      this.openNotices.clear();
      this.diff = null;
      this.peeks.clear();
      this.replyTo = this.replyIn = null;
      for (const state of this.replyFields.values()) state.release();
      this.replyFields.clear();
      this.needMenu = null;
      this.snoozeMenu = null;
      this.showSnoozed = false;
      this.focusMode = false;
      this.order = { needs: null, ensemble: null };
      this.hovered = { needs: new Set(), ensemble: new Set() };
      this.leftAt = { needs: 0, ensemble: 0 };
      this.hist = null;
      this.histFor = null;
      this.setDraft(L.draftForNewEnsemble(this.draft()));
    }
    const known = new Set(this.posts.map((p) => p.seq));
    const fresh = next.posts.filter((p) => !known.has(p.seq)).length;
    if (fresh && this.posts.length) {
      if (this.atBottom()) this.scrollToEnd = true;
      else this.unseen += fresh;
    }
    this.gap = this.full ? L.gapSince(this.posts, next.posts) : null;
    this.posts = L.mergePosts(this.posts, next.posts, this.full ? Infinity : 500);
    if (!this.full) this.announce(next); // notifications and the badge come from the sidebar only
    // An ensemble that closed while its Close confirm was open needs no confirm.
    if (this.closing && !next.ensembles.some((c) => c.id === this.closing.id)) {
      this.closing = null;
      if (this.drawer === "close") this.drawer = null;
    }
    if (this.snoozeMenu && !next.needs_you.some(n => this.snoozeOpen(n))) this.snoozeMenu = null;
    if (this.needMenu && !next.needs_you.some(n => n.key === this.needMenu)) this.needMenu = null;
    const asks = new Set(next.needs_you.filter(n => n.type === "post").map(n => n.seq));
    for (const [seq,state] of this.replyFields) if (!asks.has(seq)) {
      if (this.replyIn === state) this.replyIn = this.replyTo = null;
      state.release();
      this.replyFields.delete(seq);
    }
    for (const n of next.needs_you) if (n.type === "post") this.replyState(n);
    this.snap = next;
    if (this.drawer === "source" && next.ensemble) {
      const d = this.sourceDraft(false);
      if (!d[d.kind] && d.kind !== "maestro") this.chooseSource(d,d.kind,cx);
    }
  }

  // Posts to you announce themselves while the window is in the background, and the app badge
  // counts what needs you. The first snapshot of an ensemble only sets the mark: nothing old pops up.
  announce(next) {
    const count = next.needs_you.length;
    if (count !== this.badge) {
      this.badge = count;
      try { herdr.setBadge?.(count ? String(count) : null); } catch {}
    }
    const id = next.ensemble?.id ?? null;
    const posts = next.needs_you.filter((n) => n.type === "post");
    for (const tag of L.staleTags(this.notified, next.ensembles.map((c) => c.id), id, posts.map((n) => n.seq))) this.withdraw(tag);
    if (!id) return;
    const top = Math.max(0, ...posts.map((n) => n.seq));
    const fresh = id in this.announced ? L.postsToAnnounce(posts, this.announced[id]) : [];
    this.announced[id] = Math.max(this.announced[id] ?? 0, top);
    if (appWindow()?.active || !herdr.systemNotify) return;
    for (const n of fresh) {
      const tag = `post-${id}-${n.seq}`;
      try {
        herdr.systemNotify({ tag, title: `${n.from} → you · ${next.ensemble.title}`, body: L.stripMentions(n.text).slice(0, 240) });
        this.notified.add(tag);
      } catch {}
    }
  }

  withdraw(tag) {
    this.notified.delete(tag);
    try { herdr.withdrawSystemNotification?.(tag); } catch {}
  }

  // The sidebar shows the latest cues only, so it is always at the bottom.
  atBottom() {
    if (!this.full) return true;
    const s = this.cueScroll;
    const c = s.content_size(), v = s.viewport_size(), o = s.offset();
    return c.height <= v.height + 1 || o.y + v.height >= c.height - 8; // the list ends in 6 px of padding
  }

  // Runs baton commands one after another, then snapshots at once.
  // `failed(r)` may handle a failure itself and return true to skip the notice.
  act(cmds, cx, after, failed) {
    if (this.busy) {
      this.notice = "Still running the last action; try again in a moment.";
      return cx.notify();
    }
    this.busy = true;
    this.firstCueFor = null;
    this.notice = null;
    cx.notify();
    cx.spawn(async (cx) => {
      let out = "";
      for (const args of cmds) {
        let r;
        try {
          const cmd = typeof args === "function" ? args(out) : args;
          r = await this.baton(cmd, 120000);
          const plain = r.code !== 0 && L.withoutJson(cmd, r);
          if (plain) r = await this.baton(plain, 120000);
        } catch (e) {
          r = { code: -1, missing: !!e.missing, timeout: !!e.timeout, message: String(e?.message ?? e) };
        }
        if (r.code !== 0) {
          const f = L.explainFailure(r, this.hub);
          if (!failed?.(r, cx)) this.notice = f.fix ? `${f.text} ${f.fix}` : f.text;
          out = null;
          break;
        }
        out = r.stdout;
      }
      this.busy = false;
      if (out !== null) after?.(out, cx);
      await this.refresh(cx);
    });
  }

  // Actions always name the ensemble on screen; with two ensembles open baton cannot guess it.
  get shownEnsemble() {
    return this.ensembleId ?? this.snap?.ensemble?.id ?? null;
  }

  ensembleArgs(words, rest) {
    return L.withEnsemble(words, this.shownEnsemble, rest);
  }

  // ---- actions ----

  player(name) {
    return this.snap?.players.find((m) => m.name === name);
  }

  openTerminal(name) {
    const m = this.player(name);
    if (!m?.terminal) {
      this.notice = `${name} has no terminal. Revive it from its row.`;
      return;
    }
    try {
      const terminal = this.addr(m.terminal);
      const shown = panes().some((p) => p.terminal === terminal);
      run(shown ? "pane.focus" : "terminal.peek", { terminal });
    } catch {
      run("terminal.peek", { terminal: this.addr(m.terminal) });
    }
  }

  // `keep`: a draft already written to someone stays addressed to them (selecting is not replying).
  draft() {
    return (this.recipient ? this.recipient + " " : "") + this.composer.value();
  }

  setDraft(text) {
    const [name, body] = L.splitRecipient(text);
    this.recipient = name;
    this.composer.set_value(body);
  }

  compose(name, cx, keep = false) {
    if (this.full && this.tab !== "cues") this.showTab("cues");
    const draft = this.draft();
    this.setDraft(keep ? L.addressTo(draft, name) : L.prefill(draft, name));
    this.composer.focus();
    cx?.notify();
  }

  // Who a cue without a name goes to: the picked recipient, else the agent that conducts.
  sendsTo() {
    const c = this.snap?.ensemble?.conductor;
    return this.recipient || (c && c !== this.snap.me ? `@${c}` : "");
  }

  send(cx) {
    let text = this.draft().trim();
    if (!text) return;
    if (!L.hasMention(text) && this.sendsTo()) text = `${this.sendsTo()} ${text}`;
    if (!L.hasMention(text) || !L.stripMentions(text).trim()) {
      this.notice = L.hasMention(text) ? "Write a cue after the name." : "Start the cue with @name, or @all for everyone.";
      cx.notify();
      return;
    }
    this.act([L.cueArgs(this.shownEnsemble, text)], cx, (_out, cx) => {
      this.setDraft("");
      this.scrollToEnd = true;
      this.unseen = 0;
    });
  }

  sendReply(cx, n = this.replyTo, state = this.replyIn) {
    if (!n) return;
    const ensemble = this.shownEnsemble;
    const args = L.replyArgs(ensemble,n.from,state.value());
    if (!args) return;
    this.act([args],cx,() => {
      if (this.shownEnsemble !== ensemble || this.replyFields?.get(n.seq) !== state) return;
      state.set_value("");
      if (this.replyTo?.seq !== n.seq) return;
      this.replyTo = this.sel = null;
      this.handle.focus();
    });
  }

  doNeed(n, cx) {
    const a = L.needAction(n, this.snap.players, this.snap.tasks);
    if (a.act === "ask") {
      if (this.full) this.showTab("cues");
      this.setDraft(L.statusDraft(n));
      this.composer.focus();
    } else if (a.act === "open") this.openTerminal(n.player);
    else if (a.act === "reply") {
      if (this.selectedNeed()?.seq === n.seq) this.replyIn.focus();
      else this.compose(n.from, cx);
    }
    else if (a.act === "give") {
      this.act([this.ensembleArgs(["task", "give"], ["--", String(a.task.id), n.player])], cx, null, (r) => {
        if (!L.lacksTaskGive(r)) return false;
        this.assignTo(n.player, cx); // this baton cannot hand over a task yet: write one instead
        return true;
      });
    } else if (a.act === "assign") this.assignTo(n.player, cx);
    else if (a.act === "revive") this.act([this.ensembleArgs(["revive"], ["--", n.player])], cx);
    cx.notify();
  }

  // Nothing open to give: the task field, not the composer, so what you type becomes a task.
  assignTo(name, cx) {
    if (this.full) this.showPlayer(name, cx, true);
    else this.select({ kind: "player", key: name });
    this.assignFor = name;
    this.taskIn.focus();
  }

  // The player a selection is about: the player row itself, or the player (or author) of a need.
  selectedWho(sel = this.sel) {
    if (sel?.kind === "player") return sel.key;
    if (sel?.kind !== "need") return null;
    const n = this.snap?.needs_you.find((x) => L.needKey(x) === sel.key);
    return n?.player ?? n?.from ?? null;
  }

  select(sel) {
    const was = this.selectedWho();
    this.sel = sel;
    this.revealNeed = sel?.kind === "need";
    const n = this.selectedNeed();
    if (n?.type === "post" && this.replyTo?.seq !== n.seq) {
      this.replyTo = n;
      this.replyIn = this.replyState(n);
    }
    const now = this.selectedWho(sel);
    if (now !== was) {
      this.confirmKill = null;
      this.confirmRemove = null;
      this.assignFor = null;
      this.diff = null;
      const draft = this.draft();
      if (now && L.retarget(draft, now) !== draft) this.setDraft(L.retarget(draft, now));
    }
  }


  readText(cx, args, apply, timeout) {
    cx.notify();
    cx.spawn(async (cx) => {
      let text;
      try {
        const r = await this.baton(args, timeout);
        text = r.code === 0 ? L.clean(r.stdout).trimEnd() : L.explainFailure(r, this.hub).text;
      } catch (e) {
        text = L.explainFailure(e, this.hub).text;
      }
      apply(text);
      cx.notify();
    });
  }

  loadDiff(name, cx) {
    const diff = this.diff = { name, text: "", loading: true };
    this.readText(cx, this.ensembleArgs(["diff"], ["--stat", "--", name]), (text) => {
      if (this.diff === diff) this.diff = { name, text: text || "No changes.", loading: false };
    }, 60000);
  }

  readBody(seq, cx) {
    if (this.expanded.delete(seq)) return cx.notify();
    this.expanded.add(seq);
    this.loadBody(seq, cx);
  }

  loadBody(seq, cx) {
    const bodies = this.bodies;
    if (bodies[seq]) return cx.notify();
    bodies[seq] = "Reading…";
    this.readText(cx, this.ensembleArgs(["read"], ["--", String(seq)]), (text) => { bodies[seq] = text; });
  }

  startOptions() {
    return L.startOptions(this.hub, herdr.spaces?.() ?? [], panes(), herdr.terminals?.() ?? []);
  }

  startEnsemble(cx) {
    const title = this.titleIn.value().trim();
    const goal = this.goalIn.value().trim();
    const repo = this.repoIn.value().trim();
    const existing = this.form.conductor === "existing";
    const selected = existing && this.startOptions().agents.find((a) => a.address === this.form.address && a.tab === this.form.tab);
    if (existing && !selected) {
      this.notice = "Choose an idle agent on this machine.";
      return cx.notify();
    }
    const missing = !title ? [this.titleIn, "Give the ensemble a title first."]
      : !repo ? [this.repoIn, "Name the repository the players work in."]
      : this.form.conductor === "agent" && !goal ? [this.goalIn, "An agent conductor needs a goal: its first cue carries it."] : null;
    if (missing) {
      this.notice = missing[1];
      missing[0].focus();
      return cx.notify();
    }
    const [init, ...rest] = L.startCommands({ title, goal, repo, ...this.form, terminal: selected?.id });
    const d = this.sourceDraft(true), review = d.review;
    const external = d.kind !== "maestro";
    if (external && !this.reviewed(d, review)) {
      this.notice = "Preview the task source before starting.";
      return cx.notify();
    }
    // A new ensemble is not the only open one, so later commands name it.
    let made = null;
    const start = existing || external ? () => {
      if (existing && this.addr(selected.id) !== selected.address) throw new Error("Machine changed. Choose the conductor again.");
      return external ? [...init, ...this.importFlags(d, review)] : init;
    } : init;
    const cmds = [start, ...rest.map((args) => (out) => {
      made = made ?? L.ensembleFromInit(out);
      return made ? [args[0], "--ensemble", made, ...args.slice(1)] : args;
    })];
    this.act(cmds, cx, (out) => {
      this.ensembleId = made ?? L.ensembleFromInit(out) ?? this.ensembleId;
      if (existing) {
        this.firstCueFor = this.ensembleId;
        this.form.address = null;
      }
      this.sources.delete(d.key);
      this.repoDefault = null;
      this.repoIn.set_value("");
      this.titleIn.set_value("");
      this.goalIn.set_value("");
      this.drawer = null;
      this.handle.focus();
    }, () => { d.review = null; });
  }


  addPlayer(cx) {
    const role = this.roleIn.value().trim() || "engineer";
    const name = this.nameIn.value().trim() || L.suggestName(role, this.snap.players.map((m) => m.name));
    this.act([L.addArgs(this.shownEnsemble, name, { agent: this.form.addAgent, role, mode: this.form.mode })], cx, () => {
      this.roleIn.set_value("");
      this.nameIn.set_value("");
      this.drawer = null;
      this.handle.focus();
    });
  }

  assignTask(cx) {
    const title = this.taskIn.value().trim();
    const to = this.assignFor;
    if (!title || !to) return;
    this.act([L.taskAddArgs(this.shownEnsemble, to, title)], cx, () => {
      this.taskIn.set_value("");
      this.assignFor = null;
      this.handle.focus();
    });
  }

  addTask(cx) {
    const title = this.newTaskIn.value().trim();
    if (!title) return;
    const acceptance = this.acceptIn.value().trim();
    this.act([L.taskAddArgs(this.shownEnsemble, "", title, acceptance)], cx, () => {
      if (this.newTaskIn.value().trim() !== title || this.acceptIn.value().trim() !== acceptance) return;
      this.newTaskIn.set_value("");
      this.acceptIn.set_value("");
    });
  }

  saveSettings(cx) {
    const v = this.batonIn.value().trim();
    if (v) localStorage.setItem(this.batonKey(), v);
    else localStorage.removeItem(this.batonKey());
    this.batonPath = null;
    this.drawer = null;
    this.handle.focus();
    cx.spawn(async (cx) => this.refresh(cx));
  }

  // ---- keyboard ----

  navList() {
    const needs = this.rendered.needs.filter((r) => r.item).map((r) => ({ kind: "need", key: r.key }));
    if (this.full && this.tab === "cues") return [...needs, ...this.shownCues.map(p => ({kind:"post", key:p.seq}))];
    const ensemble = this.rendered.ensemble.filter((r) => r.item).map((r) => ({ kind: "player", key: r.key }));
    return [...needs, ...ensemble];
  }

  move(by) {
    const list = this.navList();
    if (!list.length) return;
    const at = list.findIndex((x) => x.kind === this.sel?.kind && x.key === this.sel?.key);
    const next = list[at < 0 ? (by > 0 ? 0 : list.length - 1) : Math.max(0, Math.min(list.length - 1, at + by))];
    this.select(next);
    if (next.kind === "post") return this.cueScroll.scroll_to_item(this.cueRow(next.key));
    const rows = this.rendered[next.kind === "need" ? "needs" : "ensemble"];
    const i = rows.findIndex((r) => r.key === next.key);
    (next.kind === "need" ? this.needsScroll : this.ensembleScroll).scroll_to_item(i);
  }

  selectedNeed() {
    return this.sel?.kind === "need" ? this.rendered.needs.find((r) => r.key === this.sel.key)?.item : null;
  }

  closeMenus() {
    this.drawer = this.needMenu = this.snoozeMenu = this.giveFor = this.playerMenu = null;
  }

  pageOpen() {
    const s = this.snap;
    return ["settings", "help"].includes(this.drawer) || (!!s && ["close", "closed"].includes(this.drawer)) || (!!s?.ensemble && ["add", "start", "source"].includes(this.drawer));
  }

  closePage() {
    if (["start","source"].includes(this.drawer)) this.invalidateSources();
    this.drawer = this.closing = this.closed = null;
    this.handle.focus();
  }

  onKey(e, cx) {
    if (e.key === "escape" && (["menu","ensembles"].includes(this.drawer) || this.needMenu || this.snoozeMenu || this.giveFor || this.playerMenu)) {
      this.closeMenus();
      cx.stop_propagation();
      cx.notify();
      return;
    }
    // Keys typed into a field reach this handler too; only Escape is ours then.
    if (!this.handle.is_focused()) {
      if (e.key === "escape") {
        if (this.focusMode) this.focusAction("cancel", cx);
        for (const s of [this.focusIn, this.replyIn, this.composer, this.titleIn, this.goalIn, this.repoIn, this.activeSource?.profile, this.activeSource?.[this.activeSource.kind], this.roleIn, this.nameIn, this.taskIn, this.newTaskIn, this.acceptIn, this.batonIn]) s?.blur();
        this.handle.focus();
        cx.stop_propagation();
        cx.notify();
      }
      return;
    }
    if (e.modifiers?.control || e.modifiers?.platform || e.modifiers?.alt) return;
    const k = e.key;
    // The lists under a page are out of sight, so no key may act on them.
    if (this.pageOpen()) {
      const tab = this.full && L.tabForKey(k);
      if (tab) this.showTab(tab);
      else if (e.key_char === "?" && this.drawer !== "help") this.drawer = "help";
      else if (k === "escape" || e.key_char === "?") this.closePage();
      else return;
      cx.stop_propagation();
      return cx.notify();
    }
    if (!this.focusMode && (k === "s" || this.snoozeMenu)) {
      const n = this.snoozeMenu ? this.snap.needs_you.find(n => this.snoozeOpen(n))
        : this.selectedNeed() ?? L.needsHead(this.snap?.needs_you,this.stripHeld);
      if (this.snoozeKey(n,k,cx)) return cx.stop_propagation();
    }
    if (this.focusMode) this.focusAction(k, cx);
    else if (k === "f" && this.snap?.needs_you.length) this.openFocus(cx);
    else if (e.key_char === "?") this.drawer = this.drawer === "help" ? null : "help";
    else if (this.answer(this.askTarget(), k, cx)) return cx.stop_propagation();
    else if (this.full && L.tabForKey(k)) this.showTab(L.tabForKey(k));
    else if (this.full && this.hist && this.tab === "stage" && ["left", "right", "space"].includes(k)) {
      if (k === "space") this.play(cx);
      else this.stepCue(k === "right" ? 1 : -1, cx);
    } else if (k === "/") { if (this.full && this.tab !== "cues") this.showTab("cues"); this.composer.focus(); }
    else if (k === "j" || k === "down" || (k === "right" && this.full && this.tab === "stage")) this.move(1);
    else if (k === "k" || k === "up" || (k === "left" && this.full && this.tab === "stage")) this.move(-1);
    else if (k === "enter") {
      const n = this.selectedNeed() ?? (this.full && !this.sel ? L.needsHead(this.snap?.needs_you, this.stripHeld) : null);
      if (n) this.doNeed(n, cx);
      else if (this.sel?.kind === "player") this.openTerminal(this.sel.key);
      else if (this.sel?.kind === "post") this.reply(cx);
      else return;
    } else if (k === "r") this.reply(cx);
    else if (k === "escape") {
      if (this.drawer) this.drawer = null;
      else if (this.hist && this.tab === "stage") this.closeHistory(cx);
      else if (this.sel || !this.full || this.stayOut) this.sel = null;
      else this.exitFull();
    } else return;
    cx.stop_propagation();
    cx.notify();
  }

  reply(cx) {
    const n = this.selectedNeed();
    if (n?.type === "post") return this.doNeed(n, cx);
    const ask = this.full ? L.needsHead(this.snap?.needs_you,this.stripHeld) : this.snap?.needs_you.find(item => item.options);
    if (!this.sel && ask?.options) return this.compose(ask.from,cx);
    if (this.sel?.kind === "post") {
      const p = this.posts.find((x) => x.seq === this.sel.key);
      if (p) return this.compose(p.from === this.snap.me ? (p.to[0] ?? "all") : p.from, cx);
    }
    if (this.sel?.kind === "player") return this.compose(this.sel.key, cx);
    if (n?.player) return this.compose(n.player, cx);
  }

  // ---- pieces ----

  btn(t, id, label, onClick, opts = {}) {
    const solid = opts.solid;
    return div().id(id).px(8).h(opts.h ?? 22).flex().items_center().rounded(5).flex_none().cursor_pointer()
      .text_size(opts.size ?? 12).text_color(solid ? t.solid_foreground : opts.color ?? t.foreground)
      .bg(solid ? t.solid : opts.on ? t.selected : t.raised)
      .border(1).border_color(opts.on ? t.accent : t.border)
      .hover((s) => s.bg(solid ? t.solid : t.hover))
      .role("button").accessibility_label(opts.tip ?? label)
      .when(!!opts.tip, (el) => el.tooltip(opts.tip))
      .on_click((_e, cx) => { if (!this.busy || opts.always) onClick(cx); })
      .child(label);
  }

  field(t, state, focused) {
    return Input.new(state).w_full().h(28).px(8).rounded(6).border(1).border_color(focused ? t.accent : t.input ?? t.border)
      .bg(t.background).text_size(12.5).text_color(t.foreground);
  }

  mark(t, status, size = 12.5) {
    const s = L.statusOf(status);
    let el = div().w(14).flex_none().text_size(size).font_semibold().text_color((status === "blocked" ? t.attention : t[s.color]) ?? t.dim).child(s.symbol);
    if (status === "working") el = el.frames(L.SPINNER, 180);
    if (status === "blocked") el = el.loop("opacity", { from: 0.35, to: 1, period: 1100 });
    if (status === "starting") el = el.loop("opacity", { from: 0.3, to: 0.9, period: 1600 });
    return el;
  }

  busyStatus(t) {
    return div().id("action-busy").flex_none().text_size(12).text_color(t.muted)
      .tooltip("Running action…").accessibility_label("Running action")
      .frames(L.SPINNER,180).child("◐");
  }

  // A player's circle: Herdr's icon for its agent inside, a ring for its status, the baton on the conductor.
  // Working spins, needing you pulses with a "!", resting is a still grey ring, exited is dashed and faint.
  avatar(t, m, r, you = false, still = this.motion === "off") {
    const d = r * 2, status = you ? "you" : m?.status ?? "gone";
    const ring = status === "blocked" ? t.attention : status === "working" || status === "starting" ? t.working
      : status === "you" ? t.accent : t.dim;
    const icon = you ? { path: ICON("you"), tint: true } : L.agentIcon(m?.agent, this.programs) ?? { path: ICON("agent"), tint: true };
    const size = Math.round(r * (you ? 0.95 : 1.05));
    const glyph = icon.tint ? svg(icon.path).size(size).flex_none().text_color(you ? t.accent : t.foreground)
      : image(icon.path).w(size).h(size).flex_none();
    const gap = r >= 24 ? 5 : 3, stroke = r >= 24 ? 3 : 2;
    const kids = [];
    if ((status === "working" || status === "starting") && !still) {
      kids.push(svg(ICON("arc")).absolute().left(-gap).top(-gap).size(d + gap * 2).text_color(ring).spin(1600));
    } else {
      let halo = div().absolute().left(-gap).top(-gap).size(d + gap * 2).rounded(r + gap).border(stroke).border_color(ring)
        .when(status === "gone", (el) => el.border_dashed());
      if (status === "blocked" && !still) halo = halo.loop("opacity", { from: 0.35, to: 1, period: 1100 });
      kids.push(halo);
    }
    kids.push(div().absolute().left(0).top(0).size(d).rounded(r).bg(t.raised).flex().items_center().justify_center()
      .opacity(status === "gone" ? 0.4 : 1).child(glyph));
    if (status === "blocked") {
      const b = Math.max(14, Math.round(r * 0.6));
      kids.push(div().absolute().right(-gap - 2).top(-gap - 2).size(b).rounded(b / 2).bg(t.attention).flex().items_center().justify_center()
        .text_size(Math.round(b * 0.62)).font_semibold().text_color(L.readable("#000000", t.attention, "#ffffff")).child("!"));
    }
    if (m?.conductor) {
      const b = Math.max(12, Math.round(r * 0.55));
      kids.push(div().absolute().right(-gap).bottom(-gap).size(b).rounded(b / 2).bg(t.ansi3 ?? t.accent).flex().items_center().justify_center()
        .tooltip("Conductor").child(svg(ICON("baton")).size(Math.round(b * 0.62)).text_color(L.readable("#000000", t.ansi3 ?? t.accent, "#ffffff"))));
    }
    return div().relative().size(d).flex_none().children(kids);
  }

  // One bar for the goal: a segment per task, coloured by how its work goes.
  taskBar(t, w) {
    const s = this.snap, tasks = s.tasks;
    const color = (k) => {
      if (k.state === "done") return t.done ?? t.ansi2;
      if (k.state !== "claimed") return t.border;
      const m = this.player(k.owner);
      return m?.status === "blocked" ? t.attention : m?.status === "gone" || !m ? t.dim : t.working;
    };
    const done = tasks.filter((k) => k.state === "done").length;
    const bar = h_flex().id("task-bar").h(6).gap(2).rounded(3).overflow_hidden().bg(t.border).flex_none()
      .tooltip(tasks.length ? `${done} of ${tasks.length} tasks done` : "No tasks yet")
      .children(tasks.map((k) => div().flex_1().h_full().bg(color(k))));
    return w ? bar.w(w) : bar.w_full();
  }

  iconBtn(t, id, icon, tip, onClick, on = false) {
    return div().id(id).size(32).flex().items_center().justify_center().rounded(8).flex_none().cursor_pointer()
      .when(on, (el) => el.bg(t.selected)).hover((st) => st.bg(t.hover)).role("button").accessibility_label(tip).tooltip(tip)
      .on_click((_e, cx) => { onClick(cx); cx.notify(); })
      .child(icon.endsWith(".svg") ? svg(icon).size(16).text_color(on ? t.accent : t.muted) : div().text_size(15).text_color(t.muted).child(icon));
  }

  header(t) {
    const s = this.snap, ensemble = s?.ensemble;
    const about = ensemble ? `${ensemble.conductor === s.me ? "you conduct" : `${ensemble.conductor} conducts`} · started ${L.ago(ensemble.created)} ago · on ${this.hub ?? "this computer"}` : "";
    const many = (s?.ensembles?.length ?? 0) > 1;
    const menu = () => this.drawerPopover(t,"menu",this.iconBtn(t,"hdr-menu","⋯","More",() => {}));
    const switcher = () => this.drawerPopover(t,"ensembles",div().id("ensemble-switcher").cursor_pointer().text_size(11).text_color(t.muted).child(`▾ ${s.ensembles.length}`));
    if (!ensemble) return h_flex().id("hdr").pl(20).pr(16).pt(14).pb(8).gap(8).items_center().flex_none()
      .child(div().flex_1().text_size(15).font_semibold().child("Maestro"))
      .when(this.busy,el => el.child(this.busyStatus(t))).child(menu());
    const title = h_flex().id("hdr-title").gap(6).min_w(0).items_center().tooltip(about)
      .child(div().truncate().text_size(15).font_semibold().child(ensemble.title))
      .when(many,el => el.child(switcher()));
    if (this.full) {
      const needs = s.needs_you.length;
      return h_flex().id("hdr").px(16).h(52).gap(16).items_center().flex_none().border_b(1).border_color(t.border)
        .child(title.flex_shrink_1())
        .child(this.taskBar(t, 120))
        .child(this.tabBar(t))
        .child(div().flex_1())
        .when(this.busy,el => el.child(this.busyStatus(t)))
        .when(needs > 0,el => el.child(h_flex().id("hdr-needs").h(32).px(12).rounded(16).items_center().cursor_pointer()
          .bg(t.attention).text_color(L.readable("#000000",t.attention,"#ffffff")).font_semibold().text_size(13)
          .role("button").accessibility_label(`${needs} need${needs > 1 ? "" : "s"} you: focus`).tooltip(`${needs} need${needs > 1 ? "" : "s"} you · F`)
          .on_click((_e,cx) => this.openFocus(cx)).child(`! ${needs}`)))
        .when(this.tab === "stage",el => el.child(this.iconBtn(t,"stage-history",ICON("history"),this.hist ? "Back to live" : "Cue history",
          cx => this.hist ? this.closeHistory(cx) : this.openHistory(cx),!!this.hist)))
        .child(menu())
        .child(this.stayOut
          ? this.iconBtn(t,"hdr-exit",ICON("expand"),"Full screen",() => { this.stayOut = false; this.fillWindow(); })
          : this.iconBtn(t,"hdr-exit",ICON("collapse"),"Exit full screen (Esc)",() => this.exitFull()));
    }
    return v_flex().id("sidebar-header").flex_none().px(16).pt(14).pb(12).gap(10)
      .child(h_flex().gap(8).items_center()
        .child(title.flex_1())
        .when(this.busy,el => el.child(this.busyStatus(t)))
        .child(this.iconBtn(t,"hdr-full",ICON("expand"),"Full screen",() => this.openFull()))
        .child(menu()))
      .when(s.tasks.length > 0,el => el.child(this.taskBar(t)));
  }

  // What baton doctor found while the panel cannot read the ensemble: each failing check and its fix.
  doctorView(t) {
    return v_flex().id("doctor").px(10).py(5).gap(3).bg(t.raised).border_b(1).border_color(t.border).flex_none()
      .child(div().text_size(10.5).font_semibold().text_color(t.dim).child("BATON DOCTOR"))
      .child(v_flex().id("doctor-list").max_h(ROW * 6).overflow_y_scrollbar().gap(3)
      .children(this.doc.problems.map((c, i) => v_flex().id(`doc-${i}`).gap(1)
        .child(h_flex().gap(6).items_center()
          .child(div().w(10).flex_none().text_size(12).text_color(c.state === "fail" ? t.ansi1 : t.muted).child(c.state === "fail" ? "✕" : "!"))
          .child(div().flex_1().min_w(0).text_size(12).text_color(t.foreground).child(c.detail ? `${c.name}: ${c.detail}` : c.name)))
        .when(!!c.fix, (el) => el.child(div().ml(16).text_size(11).font_family("JetBrains Mono").text_color(t.muted).child(c.fix))))));
  }

  firstCueHint(t) {
    return h_flex().flex_none().items_center().px(10).py(5).gap(6).bg(t.raised)
      .child(div().flex_1().min_w(0).text_size(12).text_color(t.foreground)
        .child("Conductor connected. Press / to write your first cue, then Enter to send it."))
      .child(this.btn(t, "first-cue-dismiss", "✕", cx => {
        this.firstCueFor = null;
        cx.notify();
      }, {tip:"Dismiss"}));
  }

  banner(t, id, text, fix, onClose) {
    return v_flex().id(id).px(10).py(5).gap(3).bg(t.raised).border_b(1).border_color(t.ansi1).flex_none()
      .child(h_flex().gap(6).items_center()
        .child(div().text_color(t.ansi1).font_semibold().text_size(12.5).child("!"))
        .child(div().flex_1().min_w(0).text_size(12).text_color(t.foreground).child(text))
        .when(!!onClose, (el) => el.child(div().id(`${id}-x`).px(4).cursor_pointer().text_color(t.dim).child("✕")
          .on_click((_e, cx) => { onClose(); cx.notify(); }))))
      .when(!!fix, (el) => el.child(div().ml(14).text_size(11.5).text_color(t.muted).child(fix)));
  }


  menuPopover(id,trigger,open,content,change) {
    return Popover.new(id).open(open).anchor("top_right").track_focus(this.handle).trigger(trigger)
      .when(open,el => el.content(content()))
      .on_open_change((open,cx) => { change(open,cx); cx.notify(); });
  }

  drawerPopover(t,kind,trigger) {
    return this.menuPopover("popover-"+kind,trigger,this.drawer === kind,() => this.menuView(t,kind).w(280),open => {
      if (open) this.drawer = kind;
      else if (this.drawer === kind) this.drawer = null;
    });
  }

  givePopover(t,k,trigger,where) {
    const owns = () => this.giveFor?.task === k.id && this.giveFor.where === where;
    return this.menuPopover(`popover-give-${where}-${k.id}`,trigger,owns(),() => this.giveChoices(t,k).w(260),open => {
      if (open) this.giveFor = {task:k.id,where};
      else if (owns()) this.giveFor = null;
    });
  }

  menuSurface(t,id) {
    return v_flex().id(id).p(4).rounded(8).border(1).border_color(t.border).bg(t.popover ?? t.raised).flex_none();
  }

  menuItem(t,id,icon,label,hint,fn,danger = false) {
    const bg = t.popover ?? t.raised;
    const ink = L.readable(danger ? t.ansi1 : t.foreground,bg,t.foreground);
    return h_flex().id(id).h(32).px(8).gap(8).items_center().rounded(4).cursor_pointer()
      .text_size(12.5).text_color(ink).hover(st => st.bg(t.hover)).role("menu_item").accessibility_label(label)
      .on_click((_e,cx) => { fn(cx); cx.notify(); })
      .child(div().w(16).flex_none().text_color(danger ? ink : L.readable(t.muted,bg,t.foreground)).child(icon))
      .child(div().flex_1().min_w(0).truncate().child(label))
      .child(div().flex_none().text_size(11).font_family("JetBrains Mono").text_color(L.readable(t.muted,bg,t.foreground)).child(hint));
  }

  menuDivider(t) {
    return div().h(1).mx(4).my(4).bg(t.border);
  }

  menuView(t,d) {
    if (d === "menu") {
      const entry = (id,icon,label,hint,fn,danger = false) => this.menuItem(t,id,icon,label,hint,cx => {
        this.drawer = null; fn(cx);
      },danger);
      return this.menuSurface(t,"dr-menu")
        .when(!this.full,el => el.child(entry("mi-full","⤢","Open full view","",() => this.openFull())))
        .when(!!this.snap?.ensemble,el => el.child(entry("mi-add","+","Add player","",() => { this.drawer = "add"; this.roleIn.focus(); })))
        .when(!!this.snap?.ensemble,el => el.child(entry("mi-source","↻","Task source","",cx => this.openSource(cx))))
        .child(entry("mi-start","+","Start an ensemble","",() => { this.sourceDraft(true).review = null; this.drawer = "start"; }))
        .child(this.menuDivider(t))
        .child(entry("mi-settings","⚙","Settings","",() => this.openSettings()))
        .child(entry("mi-help","?","Keyboard shortcuts","?",() => { this.drawer = "help"; }))
        .child(entry("mi-refresh","↻","Refresh now","",cx => cx.spawn(async cx => this.refresh(cx))))
        .when(!!this.snap?.ensemble,el => el.child(this.menuDivider(t)).child(entry("mi-close","×","Close ensemble…","",() => {
          this.closing = {id:this.snap.ensemble.id,title:this.snap.ensemble.title}; this.drawer = "close";
        },true)));
    }
    if (d === "ensembles") {
      return this.menuSurface(t,"dr-ensembles").children(this.snap.ensembles.map(c =>
        this.menuItem(t,`cr-${c.id}`,c.id === this.snap.ensemble?.id ? "●" : "○",c.title,"",cx => {
          this.drawer = null; this.ensembleId = c.id; cx.spawn(async cx => this.refresh(cx));
        })));
    }
    return null;
  }

  // A page in place of the body: one column, centred in the full view.
  page(t, id, title, sub, ...kids) {
    return v_flex().id(id).flex_1().min_h(0).w_full().when(this.full, (el) => el.items_center()).overflow_y_scrollbar()
      .child(v_flex().w_full().max_w(id === "dr-help" ? 860 : 520).px(16).pt(this.full ? 32 : 12).pb(20).gap(20)
        .child(v_flex().gap(6)
          .child(h_flex().items_center().child(div().flex_1().min_w(0).text_size(20).line_height("26px").font_semibold().text_color(t.foreground).child(title))
            .when(!!this.drawer, (el) => el.child(this.iconBtn(t, `${id}-close`, "✕", "Close (Esc)", () => this.closePage()))))
          .when(!!sub, (el) => el.child(div().text_size(13).line_height("20px").text_color(t.muted).child(sub))))
        .children(kids));
  }

  pageView(t) {
    if (!this.pageOpen()) return null;
    switch (this.drawer) {
      case "start": return this.emptyView(t);
      case "source": return this.page(t, "dr-source", "Task source",
        `${this.snap.ensemble.title} · ${this.hub ?? "this computer"} · ${this.snap.ensemble.repo ?? ""}`, this.sourceForm(t, false));
      case "add": return this.addView(t);
      case "settings": return this.settingsView(t);
      case "help": return this.helpView(t);
      case "close": return this.closing ? this.closeView(t) : null;
      default: return this.closed ? this.closedView(t) : null;
    }
  }

  // One labelled part of a page; `hint` is the line under it.
  part(t, label, note, body, hint) {
    return v_flex().w_full().min_w(0).gap(6)
      .child(h_flex().gap(5).text_size(13).child(div().font_semibold().text_color(t.foreground).child(label))
        .when(!!note, (el) => el.child(div().text_color(t.muted).child(note))))
      .child(body)
      .when(!!hint, (el) => el.child(div().text_size(12).line_height("18px").text_color(t.muted).child(hint)));
  }

  formBox(t, el) {
    return el.w_full().px(12).rounded(9).border(1).border_color(t.input ?? t.border).bg(t.background).text_size(13).text_color(t.foreground);
  }

  // One choice out of a few short ones, as a single control.
  segments(t, id, items, current, pick, tip = (label) => label) {
    return h_flex().w_full().h(40).p(3).gap(3).rounded(10).border(1).border_color(t.border).bg(t.background)
      .children(items.map(([key, label]) => {
        const on = key === current;
        return div().id(`${id}-${key}`).flex_1().h_full().flex().items_center().justify_center().rounded(7).cursor_pointer()
          .text_size(13).text_color(on ? t.foreground : t.muted).when(on, (el) => el.bg(t.selected).font_semibold())
          .role("button").accessibility_label(tip(label)).on_click((_e, cx) => { pick(key,cx); cx.notify(); }).child(label);
      }));
  }

  agentTiles(t, id, current, pick) {
    return h_flex().w_full().gap(8).children(AGENTS.map((a) => {
      const on = a === current, icon = L.agentIcon(a, this.programs) ?? { path: ICON("agent"), tint: true };
      return v_flex().id(`${id}-${a}`).flex_1().h(76).gap(8).items_center().justify_center().rounded(10).border(1).cursor_pointer()
        .border_color(on ? t.accent : t.border).bg(on ? L.tint(t.surface ?? t.background, t.accent, 0.12) : t.raised)
        .hover((st) => st.border_color(on ? t.accent : t.muted)).role("button").accessibility_label(a)
        .on_click((_e, cx) => { pick(a); cx.notify(); })
        .child(icon.tint ? svg(icon.path).size(22).text_color(on ? t.foreground : t.muted) : image(icon.path).w(22).h(22))
        .child(div().text_size(12).text_color(on ? t.foreground : t.muted).child(a));
    }));
  }

  pageButton(t, id, label, onClick, opts = {}) {
    return this.btn(t, id, label, onClick, { solid: true, h: 44, size: 13, ...opts }).w_full().justify_center().rounded(10).font_semibold();
  }

  closeView(t) {
    const c = this.closing;
    return this.page(t, "dr-close", `Close ${c.title}?`,
      "This stops its courier. Players keep running until you stop them, and baton lists the worktrees to remove once their work is saved.",
      v_flex().gap(8)
        .child(this.pageButton(t, "close-go", "Close ensemble", (cx) => this.act([L.withEnsemble(["close"], c.id, ["--cleanup"])], cx, (out) => {
          this.closed = { title: c.title, text: L.clean(out).trim() };
          this.drawer = "closed";
          this.closing = null;
          if (this.ensembleId === c.id || this.snap?.ensemble?.id === c.id) this.ensembleId = null;
        })))
        .child(this.pageButton(t, "close-cancel", "Cancel", (cx) => { this.closePage(); cx.notify(); }, { solid: false, always: true })));
  }

  closedView(t) {
    return this.page(t, "dr-closed", `${this.closed.title} is closed`, "",
      div().p(12).rounded(9).bg(t.background).border(1).border_color(t.border).font_family("JetBrains Mono")
        .text_size(12).line_height("18px").text_color(t.foreground).child(this.closed.text),
      this.pageButton(t, "closed-ok", "Done", (cx) => { this.closePage(); cx.notify(); }, { always: true }));
  }

  helpView(t) {
    const key = (k) => k === "–" ? div().text_color(t.dim).child(k)
      : div().h(24).min_w(24).px(7).flex().items_center().justify_center().rounded(6).border(1).border_b(2).border_color(t.border).bg(t.raised)
        .text_size(12).font_semibold().text_color(t.foreground).child(k);
    const group = ([name, keys]) => v_flex().gap(6)
      .child(div().text_size(13).font_semibold().text_color(t.foreground).child(name))
      .child(v_flex().px(12).rounded(10).border(1).border_color(t.border)
        .children(keys.map(([ks, what], i) => h_flex().min_h(42).py(6).gap(12).items_center().when(i > 0, (el) => el.border_t(1).border_color(t.border))
          .child(div().flex_1().min_w(0).text_size(13).line_height("19px").text_color(t.foreground).child(what))
          .child(h_flex().flex_none().gap(4).items_center().children(ks.map(key))))));
    return this.page(t, "dr-help", "Keyboard shortcuts", "They work while no text field is active.",
      this.full ? h_flex().items_start().gap(24).children([KEYS.slice(0, 3), KEYS.slice(3)].map((half) => v_flex().flex_1().min_w(0).gap(20).children(half.map(group))))
        : v_flex().gap(20).children(KEYS.filter(([, , where]) => !where).map(group)));
  }

  settingsView(t) {
    const hubs = L.hubChoices(herdr.machines?.() ?? [], this.hubChoice);
    const where = this.hub ?? "this computer";
    const about = (h) => h.choice === null ? "follows the space in front" : h.offline ? "offline" : "";
    const machine = (h) => {
      const on = h.choice === (this.hubChoice ?? null);
      return h_flex().id(`hub-${h.choice ?? "*"}`).h(38).px(10).gap(10).items_center().rounded(7).cursor_pointer()
        .when(on, (el) => el.bg(L.tint(t.surface ?? t.background, t.accent, 0.12))).hover((st) => st.bg(t.hover))
        .role("button").accessibility_label(h.label).on_click((_e, cx) => { this.chooseHub(h.choice, cx); cx.notify(); })
        .child(div().size(16).flex_none().rounded(8).border(on ? 5 : 1).border_color(on ? t.accent : t.muted))
        .child(div().min_w(0).truncate().text_size(13).text_color(t.foreground).child(h.label))
        .child(div().flex_1())
        .when(!!about(h), (el) => el.child(div().flex_none().text_size(12).text_color(t.muted).child(about(h))));
    };
    const found = this.batonPath ? `Using ${this.batonPath} on ${where}.` : `Not found on ${where}.`;
    const search = this.hub ? "Left empty, it is looked up on that machine's PATH, then in ~/.local/bin." : `Left empty, the copy in mods/${MOD}/bin is used, then PATH.`;
    return this.page(t, "dr-settings", "Settings", "",
      this.part(t, "Machine", "· where the ensembles run",
        v_flex().w_full().p(3).gap(2).rounded(10).border(1).border_color(t.border).bg(t.background).children(hubs.map(machine))),
      this.part(t, "Motion", "", this.segments(t, "motion", [["full", "Full"], ["reduced", "Reduced"], ["off", "Off"]], this.motion,
        (v) => { this.motion = v; localStorage.setItem("maestro.motion", v); }), MOTION_TEXT[this.motion]),
      this.part(t, "Path to baton", "· optional", this.formBox(t, Input.new(this.batonIn)).h(40).font_family("JetBrains Mono"), `${found} ${search}`),
      this.pageButton(t, "set-save", "Done", (cx) => this.saveSettings(cx), { always: true }));
  }

  addView(t) {
    const f = this.form, repo = this.snap.ensemble?.repo;
    const name = L.suggestName(this.roleIn.value().trim() || "engineer", this.snap.players.map((m) => m.name));
    const input = (state) => this.formBox(t, Input.new(state)).h(40);
    // The suggestion follows the role as it is typed, so it is drawn here and not kept as a placeholder.
    const nameBox = div().relative().w_full().child(input(this.nameIn))
      .when(!this.nameIn.value(), (el) => el.child(div().absolute().left(13).top(0).bottom(0).flex().items_center().text_size(13).text_color(t.muted).child(name)));
    const wide = this.full || this.width >= 480;
    return this.page(t, "dr-add", "Add player", repo ? `Joins ${this.snap.ensemble.title} and starts in ${repo}.` : `Joins ${this.snap.ensemble.title}.`,
      this.part(t, "Agent", "", this.agentTiles(t, "add-agent", f.addAgent, (a) => { f.addAgent = a; })),
      (wide ? h_flex().items_start().gap(12) : v_flex().gap(20)).w_full()
        .child(this.part(t, "Role", "· what it is for", input(this.roleIn)).when(wide, (el) => el.flex_1()))
        .child(this.part(t, "Name", "· optional", nameBox).when(wide, (el) => el.flex_1())),
      this.part(t, "Workspace", "", this.segments(t, "add-mode", MODES.map((m) => [m, MODE_LABEL[m]]), f.mode, (m) => { f.mode = m; }), MODE_TEXT[f.mode]),
      this.pageButton(t, "add-go", "Add and start", (cx) => this.addPlayer(cx)));
  }

  invalidateSources() {
    for (const d of this.sources?.values() ?? []) {
      d.review = d.test = d.browse = null;
      d.profileMenu = false;
      if (d.profiles?.loading) d.profiles = null;
    }
  }

  openSource(cx) {
    this.closeMenus();
    this.drawer = "source";
    const d = this.sourceDraft(false);
    this.chooseSource(d,d.kind,cx);
  }

  chooseSource(d,kind,cx) {
    d.kind = kind;
    d.review = d.profiles = d.test = d.browse = null;
    d.profileMenu = false;
    this.prepareSourceInputs(d);
    if (kind === "muninn") this.readMuninn(d,cx,"profiles");
  }

  resetStartReview() {
    const d = this.sourceDraft(true,false);
    if (d) d.review = null;
  }

  sourceDraft(start,create=true) {
    const e = this.snap?.ensemble, id = start ? null : e?.id;
    const key = JSON.stringify([this.hub, start, id]);
    const saved = start ? null : e?.task_source;
    let d = this.sources?.get(key);
    if (!d || JSON.stringify(saved) !== JSON.stringify(d.saved)) {
      if (!create) return;
      this.sources ??= new Map();
      d = {key, start, id, saved, kind:["markdown","muninn"].includes(saved?.kind) ? saved.kind : "maestro"};
      this.sources.set(key, d);
    }
    return d;
  }

  sourceArgs(d) {
    const repo = d.start ? this.repoIn.value().trim() : this.snap?.ensemble?.repo;
    const path = d[d.kind]?.value().trim(), profile = d.profile?.value().trim();
    const flags = ["--source", d.kind, "--source-path", path];
    if (d.kind === "muninn") flags.push("--source-profile", profile);
    const target = d.start ? ["--cwd", repo] : ["--ensemble", d.id];
    return {repo, path, profile, flags, target, key:JSON.stringify([repo, target, flags])};
  }

  currentSource(d) {
    return d === this.sourceDraft(d.start,false) && (d.start || d.id === this.shownEnsemble);
  }

  reviewed(d, review) {
    return !!review?.token && review === d.review && this.currentSource(d) && review.key === this.sourceArgs(d).key;
  }

  importFlags(d, review) {
    if (!this.reviewed(d, review)) throw new Error("Task source changed. Preview again.");
    return [...this.sourceArgs(d).flags, "--source-token", review.token];
  }

  async previewSource(d, cx) {
    if (!this.currentSource(d) || d.kind === "maestro" || this.busy) return;
    const {repo, path, profile, flags, target, key} = this.sourceArgs(d);
    const review = d.review = {key};
    this.notice = null;
    if (d.start && !repo) review.error = "Enter a repository first.";
    else if (!path || /:\/\//.test(path)) review.error = "Enter a file, note or folder path without a URL.";
    else if (d.kind === "muninn" && !PROFILE.test(profile ?? ""))
      review.error = "Enter the hub’s profile name. Start with a letter and use up to 32 letters, digits or underscores.";
    cx.notify();
    if (review.error) return;
    try {
      const r = await this.baton(["source","preview","--json",...target,...flags]);
      if (r.code !== 0) throw r;
      let data;
      try { data = JSON.parse(r.stdout); } catch {}
      const source = data?.source;
      if (source?.kind !== d.kind || typeof source.path !== "string" || !source.path ||
          (d.kind === "muninn" && source.profile !== profile) || typeof data.token !== "string" || !data.token.trim() || !Array.isArray(data.items) ||
          !Number.isInteger(data.added) || data.added < 0 || data.added > data.items.length ||
          data.items.some(i => typeof i?.id !== "string" || !i.id || typeof i.title !== "string" ||
            (i.parent != null && typeof i.parent !== "string") ||
            [i.dependencies, i.acceptance].some(list => list != null && (!Array.isArray(list) || list.some(x => typeof x !== "string")))))
        throw new Error("Invalid task preview. Check the baton version on this hub.");
      if (d.review === review && this.currentSource(d) && key === this.sourceArgs(d).key)
        Object.assign(review, {source:L.cleanSnapshot(source), items:L.cleanSnapshot(data.items), added:data.added, token:data.token});
    } catch (e) {
      review.error = L.explainFailure(e, this.hub).text;
    }
    cx.notify();
  }

  saveSource(d, review, cx) {
    const command = () => {
      if (!this.currentSource(d)) throw new Error("Ensemble changed. Open Task source and preview again.");
      return review ? ["source","apply","--ensemble",d.id,...this.importFlags(d, review)]
        : ["source","clear","--ensemble",d.id];
    };
    this.act([command], cx, () => {
      if (!this.currentSource(d)) return;
      this.sources.delete(d.key);
      if (this.drawer === "source") this.closePage();
      this.notice = review ? "Task source saved. Existing tasks kept." : "Disconnected. All tasks kept.";
    }, () => { d.review = null; });
  }

  // GPUI only allows InputState.new outside render.
  prepareSourceInputs(d) {
    if (d.kind === "maestro" || d[d.kind]) return;
    for (const key of d.kind === "muninn" ? ["profile","muninn"] : ["markdown"]) {
      const state = d[key] = this.input("", () => this.handle.focus());
      const value = key === "profile" ? d.saved?.profile : key === d.saved?.kind && d.saved.path;
      if (typeof value === "string") state.set_value(value);
      state.on("change", (_e,cx) => {
        d.review = d.browse = null;
        if (key === "profile") d.test = null;
        cx.notify();
      });
    }
  }

  readMuninn(d,cx,op,path="",more=false) {
    const profile = d.profile.value().trim();
    const previous = more ? d.browse : null;
    const request = d[op] = {loading:true};
    const args = ["source",op];
    if (op !== "profiles") {
      if (!PROFILE.test(profile)) {
        d[op] = {error:"Choose or enter a valid Muninn profile name."};
        return cx.notify();
      }
      args.push("--source-profile",profile);
      if (path) args.push("--source-path",path);
      if (previous) args.push("--cursor",previous.next);
    }
    cx.notify();
    const current = () => d[op] === request && d.kind === "muninn" && this.currentSource(d);
    cx.spawn(async cx => {
      if (!current()) return;
      try {
        const r = await this.baton([...args,"--json"]);
        if (!current()) return;
        if (r.code !== 0) throw r;
        let data;
        try { data = JSON.parse(r.stdout); } catch {}
        const invalid = new Error("Invalid Muninn response. Check the baton version on this hub.");
        if (op === "profiles") {
          if (!Array.isArray(data?.profiles) || !data.profiles.every(p => typeof p === "string" && PROFILE.test(p))) throw invalid;
          request.names = data.profiles;
        } else if (op === "test") {
          if (data?.ok !== true) throw invalid;
        } else {
          const prefix = path ? path + "/" : "";
          const children = list => Array.isArray(list) && list.every(v => typeof v === "string" &&
            v === L.cleanSnapshot(v) && v === v.trim() && v.startsWith(prefix) && /^[^/]+$/.test(v.slice(prefix.length)) &&
            ![".",".."].includes(v.slice(prefix.length)));
          if (!children(data?.folders) || !children(data?.notes) ||
              (data.next_cursor != null && typeof data.next_cursor !== "string")) throw invalid;
          request.path = path;
          request.folders = [...(previous?.folders ?? []),...data.folders];
          request.notes = [...(previous?.notes ?? []),...data.notes];
          request.next = data.next_cursor;
        }
      } catch (e) {
        if (!current()) return;
        if (previous) Object.assign(request,previous);
        request.error = L.explainFailure(e,this.hub).text;
      }
      request.loading = false;
      cx.notify();
    });
  }

  muninnFields(t,body,d,field,note) {
    const button = (id,label,fn) => this.pageButton(t,"source-"+id,label,fn,{solid:false,h:32});
    const {profiles,test,browse:b} = d;
    body.child(field("profile","Muninn profile","Enter the exact name on this hub. Keep URLs and credentials on the hub."));
    if (profiles?.names?.length) {
      body.child(button("profiles","Choose a profile ▾",cx => { d.profileMenu = !d.profileMenu; cx.notify(); }));
      if (d.profileMenu) body.child(v_flex().id("source-names").max_h(160).overflow_y_scrollbar()
        .children(profiles.names.map((name,i) => button("profile-"+i,name,cx => {
          d.profileMenu = false;
          d.review = d.test = d.browse = null;
          d.profile.set_value(name);
          cx.notify();
        }))));
    } else if (profiles) body.child(note(profiles.loading ? "Finding profiles…" : profiles.error || "No profiles found."));
    body.child(button("test","Test connection",cx => this.readMuninn(d,cx,"test")));
    if (test) body.child(note(test.loading ? "Testing…" : test.error || "Connected."));
    body.child(field("muninn","Note or folder","Enter a vault path or browse from the root."));
    body.child(button("browse","Browse",cx => this.readMuninn(d,cx,"browse")));
    if (!b) return;
    if (b.error) body.child(note(b.error));
    if (b.loading) body.child(note("Loading…"));
    if (!b.folders) return;
    const select = path => cx => {
      d.review = d.browse = null;
      d.muninn.set_value(path);
      cx.notify();
    };
    body.child(note(b.path || "Vault root"));
    if (b.path) {
      body.child(button("up","Up",cx => this.readMuninn(d,cx,"browse",b.path.split("/").slice(0,-1).join("/"))));
      body.child(button("use-folder","Use this folder",select(b.path)));
    }
    const name = path => path.split("/").pop();
    body.child(v_flex().id("source-children").max_h(220).overflow_y_scrollbar().gap(4)
      .children(b.folders.map((path,i) => button("folder-"+i,name(path)+" /",cx => this.readMuninn(d,cx,"browse",path))))
      .children(b.notes.map((path,i) => button("note-"+i,name(path),select(path)))));
    if (b.next) body.child(button("more","Load more",cx => this.readMuninn(d,cx,"browse",b.path,true)));
    else if (!b.notes.length && !b.folders.length) body.child(note("This folder is empty."));
  }

  sourceForm(t, start) {
    const d = this.activeSource = this.sourceDraft(start,false) ?? DEFAULT_SOURCE;
    const field = (key, label, hint) =>
      this.part(t,label,"",this.formBox(t,Input.new(d[key])).h(40),hint);
    const body = v_flex().w_full().gap(12);
    const choices = this.segments(t,"source",[["maestro","Maestro"],["markdown","Markdown"],["muninn","Muninn"]],
      d.kind, (kind,cx) => this.chooseSource(this.sourceDraft(start),kind,cx));
    body.child(start ? this.part(t,"Task source","",choices) : choices);
    const note = text => div().text_size(12).line_height("18px").text_color(t.muted).child(text);
    if (d.kind === "maestro") body.child(note(d.saved ? "Choose Disconnect to return to manual entry."
      : "Add tasks manually. Maestro reads no external source."));
    else {
      if (d.kind === "muninn") {
        this.muninnFields(t,body,d,field,note);
      } else body.child(field("markdown","Markdown file or folder","Use a path relative to Repository or an absolute path on this hub."));
      const r = d.review;
      if (r && r.key !== this.sourceArgs(d).key) d.review = null;
      const loading = d.review && !r.error && !r.token;
      body.child(this.pageButton(t,"source-preview",loading ? "Reading…" : "Preview", cx => {
        if (!loading) cx.spawn(cx => this.previewSource(d,cx));
      }, {solid:false}));
      if (d.review?.error) body.child(note(r.error));
      if (this.reviewed(d,r)) {
        const reload = d.saved && d.saved.kind === r.source.kind && d.saved.path === r.source.path && d.saved.profile === r.source.profile;
        body.child(note(`Preview of ${r.source.path}`));
        body.child(note(`${r.items.length} in source · ${r.added} new · ${r.items.length-r.added} already imported. New tasks stay unassigned.`));
        body.child(v_flex().id("source-items").max_h(240).overflow_y_scrollbar().gap(8)
          .children(r.items.map(i => v_flex().flex_none().text_size(13).child(`${i.id} · ${i.title}`)
            .when(!!i.parent, el => el.child(note(`Parent ${i.parent}`)))
            .when(!!i.dependencies?.length, el => el.child(note(`After ${i.dependencies.join(", ")}`)))
            .children((i.acceptance ?? []).map(note)))));
        if (!start) body.child(this.pageButton(t,"source-apply",reload ? "Reload tasks" : "Import tasks",cx => this.saveSource(d,r,cx)));
      }
    }
    if (d.saved) body.child(note(`Connected to ${d.saved.profile ? "Muninn · " + d.saved.profile : "Markdown"} · ${d.saved.path}. Disconnect keeps all tasks.`))
      .child(this.pageButton(t,"source-clear","Disconnect",cx => this.saveSource(d,null,cx),{solid:false}));
    return body;
  }

  startForm(t) {
    const f = this.form, agentLeads = f.conductor === "agent";
    const { repo, folders, agents } = this.startOptions();
    if (!this.repoDefault || this.repoDefault.hub !== this.hub || this.repoDefault.path !== repo) {
      const fill = !this.repoDefault || this.repoIn.value() === this.repoDefault.path;
      this.repoDefault = { hub: this.hub, path: repo };
      if (fill && this.repoIn.value() !== repo) {
        this.resetStartReview();
        this.repoIn.set_value(repo);
      }
    }
    const path = this.repoIn.value();
    const matches = folders.filter((v) => v !== path && v.startsWith(path)).slice(0, 4);
    const chosen = agents.find((a) => a.address === f.address && a.tab === f.tab);
    const hint = chosen?.cwd && chosen.cwd !== path
      ? `This agent stays in ${chosen.cwd}. New players use the repository above.`
      : "No automatic cue. After starting, send @conductor a cue to begin.";
    return v_flex().w_full().gap(20)
      .child(this.part(t, "Repository", "", this.formBox(t, Input.new(this.repoIn)).h(40).font_family("JetBrains Mono"))
        .children(matches.map((v, i) => this.btn(t, `start-folder-${i}`, L.middle(v, 42),
          (cx) => { this.sourceDraft(true).review = null; this.repoIn.set_value(v); cx.notify(); }, { h: 28, tip: v })))
        .child(h_flex().gap(4).text_size(12).text_color(t.muted).child(div().child(`on ${this.hub ?? "this computer"} ·`))
          .child(div().id("start-machine").cursor_pointer().text_color(t.accent).role("button").child("Change")
            .on_click((_e, cx) => { this.openSettings(); cx.notify(); }))))
      .child(this.part(t, "Title", "", this.formBox(t, Input.new(this.titleIn)).h(40)))
      .child(this.part(t, "Who conducts", "", this.segments(t, "conductor", [["me", "You"], ["agent", "New agent"], ["existing", "Existing"]],
        f.conductor, (id) => { f.conductor = id; }, (label) => label === "Existing" ? "An agent already running" : `${label} conducts`)))
      .when(f.conductor === "existing", (el) => el.child(this.part(t, "An agent already running", "",
        v_flex().gap(5).children(agents.map((a, i) => this.btn(t, `start-agent-${i}`, L.middle(a.label, 42),
          (cx) => { f.address = a.address; f.tab = a.tab; cx.notify(); }, { h: 32, on: a === chosen, tip: a.label }))),
        agents.length ? hint : "No free agent here. Wait for one to finish or start a new agent.")))
      .when(agentLeads, (el) => el.child(this.agentTiles(t, "agent", f.agent, (a) => { f.agent = a; })))
      .child(this.part(t, "Goal", agentLeads ? "· becomes the first cue" : "· optional", this.formBox(t, Textarea.new(this.goalIn)).h(84).py(8)))
      .child(this.sourceForm(t, true))
      .child(this.pageButton(t, "start-go", "Start ensemble", (cx) => this.startEnsemble(cx)));
  }

  openSettings() {
    this.batonIn.set_value(localStorage.getItem(this.batonKey()) ?? "");
    this.drawer = "settings";
  }

  // The start form: the whole panel with no ensemble open, or over an open one from the ⋯ menu.
  emptyView(t) {
    const s = this.snap;
    return this.page(t, "empty", "Start an ensemble", "A few coding agents on one board. This panel tells you when one needs you.",
      ...(!s.ensemble && s.ensembles.length > 0 ? [v_flex().gap(6)
        .child(div().text_size(13).font_semibold().text_color(t.foreground).child("Open ensembles"))
        .children(s.ensembles.map((c) => this.btn(t, `open-${c.id}`, c.title, (cx) => { this.ensembleId = c.id; cx.spawn(async (cx) => this.refresh(cx)); }, { h: 34, size: 13 }).rounded(8)))] : []),
      this.startForm(t));
  }

  // Nothing moves under the pointer: a list keeps its order while a row of it is hovered,
  // and for a moment after, so going from one row to the next does not reorder it.
  frozen(kind) {
    return this.hovered[kind].size > 0 || Date.now() - this.leftAt[kind] < 600;
  }

  rowHover(kind, key, on) {
    if (on) {
      if (!this.order[kind]) this.order[kind] = this.rendered[kind].map((r) => r.key);
      this.hovered[kind].add(key);
    } else {
      this.hovered[kind].delete(key);
      if (!this.hovered[kind].size) this.leftAt[kind] = Date.now();
    }
  }

  stable(kind, items, keyOf) {
    if (this.order[kind] && this.hovered[kind].size) {
      const keep = L.pruneHovered(this.hovered[kind], this.order[kind].filter(Boolean));
      if (keep.size < this.hovered[kind].size) {
        this.hovered[kind] = keep;
        if (!keep.size) this.leftAt[kind] = Date.now();
      }
    }
    const frozen = this.frozen(kind) && !!this.order[kind];
    if (!frozen) this.order[kind] = null;
    const rows = L.stabilize(this.order[kind], items, keyOf, frozen);
    this.rendered[kind] = rows;
    return rows;
  }

  snoozeOpen(n) {
    return !!this.snoozeMenu && n?.key === this.snoozeMenu.key && n.since_ms === this.snoozeMenu.since_ms;
  }

  snoozeKey(n,key,cx) {
    if (key === "s" && L.canSnooze(n)) {
      this.snoozeMenu = this.snoozeOpen(n) ? null : {key:n.key, since_ms:n.since_ms};
      if (this.full && !this.focusMode && this.snoozeMenu) this.stripOpen = true;
      cx.notify();
      return true;
    }
    if (!this.snoozeMenu) return false;
    const args = this.snoozeOpen(n) && L.snoozeArgs(this.shownEnsemble,n,key);
    this.snoozeMenu = null;
    this.needMenu = null;
    if (args && !this.busy) {
      const f = this.focusMode;
      this.act([args],cx,() => {
        if (f && this.focusMode === f && f.n?.key === n.key) f.hover = false;
        this.hovered.needs.delete(n.key);
        if (!this.hovered.needs.size) this.order.needs = null;
        if (this.sel?.kind === "need" && this.sel.key === n.key) this.sel = null;
      });
    }
    cx.notify();
    return key === "escape" || /^[1-4]$/.test(key);
  }

  snoozeButton(t,n,where) {
    const trigger = this.btn(t,"snooze-"+where+n.key,"Snooze ▾",() => {},
      {on:this.snoozeOpen(n),h:where === "focus" ? 42 : 21,size:where === "focus" ? 13 : 11,tip:"Snooze  s"})
      .when(where === "focus",el => el.w_full().px(14).rounded(8));
    return this.menuPopover("popover-snooze-"+where+n.key,trigger,this.snoozeOpen(n),() => this.snoozeTimes(t,n).w(260),open => {
      if (open) this.snoozeMenu = {key:n.key,since_ms:n.since_ms};
      else if (this.snoozeOpen(n)) this.snoozeMenu = null;
    });
  }

  snoozeItems(t,n) {
    return L.SNOOZE_TIMES.map((time,i) => this.menuItem(t,"delay-"+n.key+i,"◷",`Snooze for ${time}`,String(i+1),cx => {
      this.snoozeKey(n,String(i+1),cx);
    }));
  }

  snoozeTimes(t,n) {
    return this.menuSurface(t,"snooze-times-"+n.key).children(this.snoozeItems(t,n));
  }

  snoozedView(t) {
    const items = this.snap.snoozed;
    if (this.showSnoozed) this.ticking = true;
    return v_flex().flex_none().px(10).py(4).gap(4)
      .child(h_flex().child(this.btn(t,"snoozed",`${items.length} snoozed ${this.showSnoozed ? "⌄" : "›"}`,cx => {
        this.showSnoozed = !this.showSnoozed;
        cx.notify();
      },{always:true})))
      .when(this.showSnoozed, el => el.child(v_flex().id("snoozed-list").max_h(140).overflow_y_scrollbar()
        .children(items.map(n => h_flex().h(30).gap(6).items_center()
          .child(div().flex_1().min_w(0).truncate().text_size(12).child(L.needText(n,Date.now(),this.snap.tasks)))
          .child(div().text_size(11).text_color(t.muted).child(L.leaseLeft(n.until)+" left"))
          .child(this.btn(t,"wake-"+n.key,"Unsnooze",cx => this.act([L.snoozeArgs(this.shownEnsemble,n,"clear")],cx)))))));
  }

  openFocus(cx) {
    this.closeMenus();
    this.stripHeld = null;
    this.focusMode = { items: [] };
    this.handle.focus();
    this.updateFocus(cx);
  }

  updateFocus(cx, action) {
    const f = this.focusMode;
    if (!f || f.complete) return;
    const items = this.snap.needs_you;
    const n = L.focusItem(items, f.items, f.n, action ?? (f.hover ? "hover" : ""));
    if (n && !items.includes(n)) {
      f.resolved = true;
      return cx.notify();
    }
    f.resolved = false;
    f.items = items;
    if (!n || !f.n || L.needKey(n) !== L.needKey(f.n) || n.since_ms !== f.n.since_ms) {
      this.snoozeMenu = null;
      if (f.edit === "r" || f.edit === "t") this.handle.focus();
      f.edit = null;
      this.giveFor = null;
    }
    f.n = n;
    if (!n) {
      f.complete = true;
      cx.spawn(async cx => {
        await cx.sleep(3000);
        if (this.focusMode === f) { this.focusMode = false; cx.notify(); }
      });
    } else {
      const p = n.type === "post" && this.posts.find(p => p.seq === n.seq);
      if ((n.type === "post" && (!p || p.att)) && this.bodies[n.seq] == null) this.loadBody(n.seq, cx);
    }
    cx.notify();
  }

  // A redraw can lose the hover exit event while the pointer stays still.
  releaseFocus({bounds, local_position: {x, y}}, cx) {
    if (!this.focusMode?.resolved || (x >= 0 && x < bounds.width && y >= 0 && y < bounds.height)) return;
    this.focusMode.hover = false;
    this.updateFocus(cx);
  }

  submitFocus(cx) {
    const f = this.focusMode;
    if (!f?.n || f.resolved || this.busy) return;
    const text = this.focusIn.value().trim(), name = f.n.from ?? f.n.player;
    if (!text) return;
    const args = f.edit === "r" ? L.replyArgs(this.shownEnsemble, name, text)
      : f.edit === "t" ? L.taskAddArgs(this.shownEnsemble, name, text) : null;
    const key = L.needKey(f.n);
    if (args) this.act([args], cx, () => {
      if (this.focusMode === f && f.n && L.needKey(f.n) === key) {
        f.edit = null;
        this.handle.focus();
      }
    });
  }

  askTarget() {
    const key = this.sel?.kind === "need" ? this.sel.key : this.full && this.stripHeld;
    return key && this.snap?.needs_you.find(n => L.needKey(n) === key);
  }

  answer(n, key, cx) {
    if (!n?.options || !/^[1-4]$/.test(key) || +key > n.options.length) return false;
    if (!this.busy) this.act([L.withEnsemble(["answer", String(n.seq), key], this.shownEnsemble, [])], cx);
    return true;
  }

  choiceRow(t, choice, wrap = false, solid = false) {
    const badge = label => div().flex_none().rounded(4).px(4).text_size(11).font_semibold()
      .bg(solid ? t.solid_foreground : t.solid).text_color(solid ? t.solid : t.solid_foreground).child(label);
    const text = div().flex_1().min_w(0).child(choice.text);
    return h_flex().w_full().min_w(0).items_center().gap(5)
      .child(div().flex_none().child(String(choice.number)))
      .child(wrap ? text : text.truncate())
      .when(choice.recommended, el => el.child(badge("Recommended")))
      .when(choice.chosen, el => el.child(badge("✓")));
  }

  options(t, n, where) {
    return v_flex().w_full().gap(L.CHOICE_GAP).children(L.choiceLines(n,this.answers).map(choice =>
      this.btn(t, `${where}-option-${n.seq}-${choice.number}`, this.choiceRow(t,choice,false,choice.recommended),
        cx => this.answer(n,String(choice.number),cx),
        {solid:choice.recommended, h:where === "focus" ? 42 : L.choiceHeight(where), tip:choice.number+"  "+choice.text})));
  }

  focusAction(key, cx) {
    const f = this.focusMode;
    if (!f.resolved && this.snoozeKey(f.n,key,cx)) return;
    if (key === "escape") {
      this.focusMode = false;
      this.handle.focus();
      return cx.notify();
    }
    if (key === "cancel") { f.edit = null; return cx.notify(); }
    if (!f.n || this.busy) return;
    if (key === "j") return this.updateFocus(cx, "skip");
    if (f.resolved || this.answer(f.n,key,cx)) return;
    const {name, open, task} = L.focusDetails(f.n, this.snap.tasks, this.posts);
    const idle = f.n.type === "idle", error = f.n.type === "error";
    if (key === "enter" && f.n.type === "stalled") {
      f.edit = "r";
      this.focusIn.set_value(L.statusDraft(f.n));
      this.focusIn.focus();
    } else if (key === "enter" && !idle) {
      if (f.n.type !== "post") return this.doNeed(f.n, cx);
    } else if (idle && (key === "enter" || key === "second")) {
      const k = open[key === "enter" ? 0 : 1];
      if (k) this.act([L.taskArgs(this.shownEnsemble, "give", k.id, name)], cx);
      else if (key === "enter") return this.focusAction("t", cx);
    } else if ((key === "r" && !idle) || (key === "t" && idle)) {
      if (f.edit !== key) this.focusIn.set_value(key === "r" ? `@${name} ` : "");
      f.edit = key;
      this.focusIn.focus();
    } else if ((error && key === "x") || ((error || f.n.type === "stalled") && key === "g" && task && !L.reviewLocked(task))) {
      f.edit = f.edit === key ? null : key;
    } else if (key === "remove" && error && f.edit === "x") {
      this.act([this.ensembleArgs(["remove"], ["--", name])], cx);
    }
    cx.notify();
  }

  focusView(t) {
    const f = this.focusMode, {items,n} = f;
    const i = items.indexOf(n), narrow = this.width < L.NARROW;
    const view = v_flex().flex_1().min_h(0).text_size(13).text_color(t.foreground);
    view.child(h_flex().px(20).py(14).gap(14).items_center().flex_wrap().border_b(1).border_color(t.border).flex_none()
      .child(div().font_semibold().text_size(15).child("Focus"))
      .when(!!n,el => el.child(div().text_color(t.muted).child(`${i+1} of ${items.length}, most costly first`))
        .child(h_flex().gap(4).children(items.map((_,j) => div().w(22).h(5).rounded(3).bg(i === j ? t.attention : t.border)))))
      .child(div().flex_1())
      .when(this.busy,el => el.child(this.busyStatus(t)))
      .child(this.btn(t,"focus-exit",h_flex().gap(8).items_center().child(div().child("Exit"))
        .child(div().font_family("JetBrains Mono").text_size(11).text_color(t.muted).child("Esc")),cx => this.focusAction("escape",cx),{always:true,h:30,tip:"Exit Focus"}).rounded(7)));
    if (!n) {
      const bg = L.tint(t.surface ?? t.background,t.ansi2,.09);
      return view.child(v_flex().flex_1().items_center().justify_center().gap(10)
        .child(div().size(56).rounded(28).bg(bg).text_color(L.readable(t.ansi2,bg,t.foreground)).text_size(26).flex().items_center().justify_center().child("✓"))
        .child(div().text_size(18).font_semibold().child("Nothing needs you"))
        .child(div().text_color(t.muted).child("Returning to the previous view in 3 s.")));
    }
    const {name,headline,open,task,post,last} = L.focusDetails(n,this.snap.tasks,this.posts);
    const m = this.player(name);
    const label = text => div().font_semibold().text_size(11).text_color(t.muted).child(text);
    const title = k => `#${k.id} ${k.title}`;
    const light = L.contrast(t.background,"#ffffff") < L.contrast(t.background,"#000000");
    const contextBg = light ? t.foreground : t.background, contextFg = light ? t.background : t.foreground;
    const context = n.type === "post" ? div().rounded(8).px(14).py(12).bg(contextBg).text_color(contextFg).font_family("JetBrains Mono").line_height("20px")
      .child(L.stripMentions(this.bodies[n.seq] ?? post?.text ?? n.text))
      : n.type === "idle" ? v_flex().gap(8).rounded(8).px(14).py(12).bg(contextBg).text_color(contextFg)
        .children(open.length ? open.map(k => div().child(title(k))) : [div().child("No tasks ready to give")])
      : this.promptBox(t,m,n.msg).rounded(8).px(14).py(12);
    const info = (key,text) => h_flex().gap(12).text_size(12.5).items_start()
      .child(div().w(78).flex_none().text_color(t.muted).child(key))
      .child(div().flex_1().min_w(0).text_color(t.foreground).child(text));
    const left = v_flex().min_w(0).p(20).gap(14)
      .child(h_flex().items_center().gap(10).child(this.needMark(t,n))
        .child(div().text_size(18).font_semibold().child(headline))
        .child(div().flex_1()).child(div().text_size(12).text_color(L.waitColor(n,t)).child(L.needWait(n))))
      .child(label(n.type === "post" ? "THE CUE" : n.type === "idle" ? "OLDEST OPEN TASKS" : `${name.toUpperCase()}'S TERMINAL · ${n.type === "blocked" ? "LIVE" : "LAST ROWS"}`))
      .child(context.flex_1().min_h(160))
      .child(v_flex().gap(6)
        .child(info("Task",task ? title(task) : L.needTask(m,this.snap.tasks) || "None"))
        .child(info("Last cue",last ? `${last.from} → ${L.recipients(last,this.snap.me)}: ${L.stripMentions(last.text)}` : "None"))
        .child(info("Queued",m?.undelivered ? `${m.undelivered} cues for ${name}, delivered once free` : "Nothing queued")));
    const right = v_flex().p(20).gap(10).bg(t.raised).border_l(narrow ? 0 : 1).border_color(t.border).child(label("ACTIONS"));
    const hints = {enter:"⏎",r:"r",t:"t",g:"g",x:"x",j:"j"};
    const button = (key,text,solid = false) => {
      const content = h_flex().w_full().gap(8).items_center()
        .child(div().flex_1().child(text.replace(/\s+[⏎rtgxj]$/, "")))
        .when(!!hints[key],el => el.child(div().flex_none().font_family("JetBrains Mono").text_size(11).child(hints[key])));
      return right.child(this.btn(t,"focus-"+key,content,cx => this.focusAction(key,cx),
        {solid,h:42,size:13,color:key === "x" ? t.ansi1 : t.foreground,tip:text})
        .w_full().px(14).rounded(8).bg(solid ? t.solid : t.background)
        .when(key === "j",el => el.border_dashed()));
    };
    if (f.resolved) right.child(label("Resolved · Move the pointer away to continue"));
    else {
      if (n.type === "stalled") {
        button("enter",`Ask ${name}  ⏎`,true);
        if (!L.reviewLocked(task)) button("g","Give to…  g");
        if (task && !L.reviewLocked(task) && f.edit === "g") right.child(this.giveChoices(t,task));
      } else if (n.type === "idle") {
        open.forEach((k,j) => button(j ? "second" : "enter",`Give #${k.id}${j ? "" : "  ⏎"}`,!j));
        button("t","New task  t",!open.length);
      } else {
        if (n.type !== "post") {
          const action = L.needAction(n,this.snap.players);
          button("enter",action.act === "revive" ? "Revive  ⏎" : "Open terminal  ⏎",true);
        }
        if (n.options) right.child(this.options(t,n,"focus").gap(10));
        button("r",n.type === "post" ? "Write a reply  r" : `Message ${name}  r`,n.type === "post" && !n.options);
      }
      if (f.edit === "r" || f.edit === "t") right.child(this.field(t,this.focusIn,true)).child(label("Enter to send"));
      if (n.type === "error") {
        if (task && !L.reviewLocked(task)) button("g",`Give #${task.id} to another  g`);
        if (task && !L.reviewLocked(task) && f.edit === "g") right.child(this.giveChoices(t,task));
        button("x","Remove  x");
        if (f.edit === "x" && m) {
          right.child(div().child(L.removeNote(m)));
          button("remove","Confirm removal"); button("cancel","Cancel");
        }
      }
    }
    if (!f.resolved && L.canSnooze(n)) {
      right.child(this.snoozeButton(t,n,"focus"));
    }
    button("j","Skip for now  j");
    if (items.length > 1) right.child(div().flex_1()).child(v_flex().mt(12).pt(12).gap(4).border_t(1).border_color(t.border)
      .child(label("UP NEXT")).child(div().text_size(12).text_color(t.muted)
        .child(L.focusDetails(items[(i+1)%items.length],this.snap.tasks,this.posts).headline)));
    const body = (narrow ? v_flex() : h_flex()).id("focus-item").min_h(0).h_full()
      .on_hover(hover => { if (!f.resolved) f.hover = hover; })
      .when(f.resolved,el => el.on_window_mouse_move((event,cx) => this.releaseFocus(event,cx)))
      .child(narrow ? left.w_full() : left.flex_1().h_full()).child(narrow ? right.w_full() : right.w(270).flex_none().h_full());
    return view.child(v_flex().id("focus-scroll-"+L.needKey(n)).flex_1().min_h(0).overflow_y_scrollbar().child(body));
  }

  replyState(n) {
    if (!this.replyFields.has(n.seq)) {
      const state = this.input("Write a reply", cx => this.sendReply(cx,n,state));
      this.replyFields.set(n.seq,state);
    }
    return this.replyFields.get(n.seq);
  }

  needsView(t, narrow) {
    const needs = this.snap.needs_you;
    const rows = this.stable("needs", needs, L.needKey);
    const selected = rows.findIndex(r => this.sel?.kind === "need" && r.key === this.sel.key);
    if (selected >= 0 && this.revealNeed) this.needsScroll.scroll_to_item(selected);
    this.revealNeed = false;
    const list = v_flex().id("needs-list").min_h(0).px(12).pb(4).gap(8).track_scroll(this.needsScroll).overflow_y_scrollbar()
      .max_h(365).children(rows.map(r => this.needRow(t,r)));
    const focus = needs.length > 1 ? h_flex().px(16).pb(6).child(div().id("focus-needs").text_size(12).text_color(t.accent).cursor_pointer()
      .role("button").tooltip("Go through them one by one · F").child(`Focus on all ${needs.length} ▸`).on_click((_e,cx) => this.openFocus(cx))) : null;
    return v_flex().when(this.full, el => el.flex_none()).min_h(0)
      .when(needs.length > 0 || rows.length > 0, el => el.child(list))
      .when(!!focus, el => el.child(focus))
      .when(!this.full && this.snap.snoozed?.length > 0, el => el.child(this.snoozedView(t)));
  }

  promptBox(t, m, fallback) {
    const lines = L.promptRows(this.terminalLines(m));
    const light = L.contrast(t.background,"#ffffff") < L.contrast(t.background,"#000000");
    const bg = light ? t.foreground : t.background;
    const fg = light ? t.background : t.foreground;
    return v_flex().rounded(6).px(10).py(8).bg(bg).text_color(fg)
      .font_family("JetBrains Mono").text_size(11.5).line_height("17px")
      .children((lines.length ? lines : [fallback || "Reading screen…"]).map(line => div().truncate().child(line || " ")));
  }

  needRow(t, r) {
    const n = r.item;
    const row = v_flex().relative().flex_none().id(`need-${r.key}`).px(12).py(10).gap(8).rounded(10).border(1)
      .on_hover(h => this.rowHover("needs",r.key,h));
    if (!n) return row.border_color(t.border).text_size(12).text_color(t.dim).child("✓ resolved");
    const sel = this.sel?.kind === "need" && this.sel.key === r.key;
    const m = this.player(n.player);
    const a = L.needAction(n,this.snap.players,this.snap.tasks);
    const blocked = n.type === "blocked", post = n.type === "post", compact = !blocked && !post;
    const bg = blocked ? L.tint(t.surface ?? t.background,t.attention,.09) : t.surface ?? t.background;
    const ink = L.readable(t.muted,bg,t.foreground);
    const name = n.from ?? n.player;
    const reason = blocked ? (n.kind === "permission" ? "asks permission" : "needs you")
      : post ? "asks you" : n.type === "idle" ? `resting ${L.ago(L.needSince(n))}, nothing queued`
      : n.type === "stalled" ? `quiet ${L.ago(this.snap.tasks.find(k => k.id === n.task)?.quiet_ms)}` : n.msg || "stopped with an error";
    const run = cx => {
      this.select({kind:"need",key:r.key});
      this.handle.focus();
      this.doNeed(n,cx);
    };
    const action = this.btn(t,`act-${r.key}`,n.type === "error" && a.act === "open" ? "Open ⏎" : `${a.label} ${a.hint}`,run,{h:blocked ? 30 : 28,size:12,solid:blocked});
    const menuOpen = this.needMenu === r.key || this.snoozeOpen(n);
    const more = this.menuPopover("popover-need-"+r.key,
      this.btn(t,`need-more-${r.key}`,"⋯",() => {},{h:22,size:12,tip:`More actions for ${name}`,always:true}),
      menuOpen,() => this.needMenuView(t,n,r.key,name).w(260),(open,cx) => {
        if (open) {
          this.needMenu = r.key;
          this.snoozeMenu = L.canSnooze(n) ? {key:n.key,since_ms:n.since_ms} : null;
          this.select({kind:"need",key:r.key});
        } else {
          if (this.needMenu === r.key) this.needMenu = null;
          if (this.snoozeOpen(n)) this.snoozeMenu = null;
        }
      });
    const head = h_flex().gap(7).items_center()
      .child(this.needMark({...t,attention:L.readable(t.attention,bg,t.foreground),accent:L.readable(t.accent,bg,t.foreground)},n))
      .child(div().flex_none().text_size(13).font_semibold().child(name))
      .child(div().flex_1().min_w(0).truncate().tooltip(reason).text_size(12).text_color(ink).child(reason))
      .when(!compact && !!L.needWait(n),el => el.child(div().flex_none().text_size(11).text_color(L.waitColor(n,t,bg)).child(L.needWait(n))))
      .when(compact,el => el.child(action)).child(more);
    row.on_mouse_down("left",(_e,cx) => { this.select({kind:"need",key:r.key}); cx.notify(); })
      .bg(bg).text_color(t.foreground).border(post ? 1.5 : 1).border_color(post || sel ? t.accent : blocked ? L.tint(bg,t.attention,.4) : t.border).child(head)
      .when(blocked,el => el.child(this.promptBox(t,m,n.msg))
        .child(h_flex().gap(8).items_center().child(div().flex_1().min_w(0).truncate().text_size(12).text_color(ink).child(L.needTask(m,this.snap.tasks))).child(action)))
      .when(post,el => el.child(div().text_size(13).line_height("19px").child(L.stripMentions(n.text)))
        .when(!!n.options,el => el.child(this.options(t,n,"card")))
        .child(h_flex().id(`reply-${n.seq}`).h(34).px(8).gap(6).items_center().rounded(7).border(1).border_color(L.tint(bg,t.accent,.35)).bg(L.tint(bg,t.accent,.04))
          .child(div().text_size(12).text_color(L.readable(t.accent,bg,t.foreground)).font_family("JetBrains Mono").child(`@${n.from}`))
          .child(Input.new(this.replyFields.get(n.seq)).flex_1().min_w(0).text_size(13).text_color(t.foreground))
          .child(div().id(`reply-send-${n.seq}`).cursor_pointer().text_size(11).text_color(ink).child("send ⏎")
            .on_click((_e,cx) => this.sendReply(cx,n,this.replyState(n))))));
    return row.when(n.type === "stalled" && this.giveFor?.task === n.task && this.giveFor.where === "need:"+r.key,el => el.child(this.stalledChoices(t,n)));
  }

  needMenuView(t,n,key,name) {
    const menu = this.menuSurface(t,`need-menu-${key}`);
    if (L.canSnooze(n)) menu.children(this.snoozeItems(t,n)).child(this.menuDivider(t));
    menu.child(this.menuItem(t,`need-message-${key}`,"@",`Message ${name}`,"r",cx => {
      this.needMenu = null; this.snoozeMenu = null; this.compose(name,cx);
    }));
    const stalled = n.type === "stalled" && this.snap.tasks.find(k => k.id === n.task);
    if (stalled && !L.reviewLocked(stalled)) menu.child(this.menuItem(t,`card-give-${n.task}`,"→","Give to…","",cx => {
      this.needMenu = null; this.snoozeMenu = null; this.giveFor = {task:n.task,where:"need:"+key};
    }));
    return menu;
  }

  ensembleView(t, narrow) {
    const s = this.snap;
    const rows = this.stable("ensemble", s.players, (m) => m.name);
    const list = v_flex().id("ensemble-list").track_scroll(this.ensembleScroll).overflow_y_scrollbar().px(8).py(4)
      .when(narrow, (el) => el.min_h(0).flex_shrink_1().max_h(52 * 6.5))
      .when(!narrow, (el) => el.flex_1().min_h(0))
      .children(rows.map((r) => this.playerRow(t, r)));
    // In the sidebar the list gives way to the latest cues down to three rows; it scrolls.
    return v_flex().flex_shrink_1().min_h(narrow ? Math.min(rows.length, 3) * 52 + 8 : 0)
      .child(s.players.length ? list : div().px(16).py(8).text_size(12).text_color(t.dim).child("No players yet. ⋯ adds one."));
  }

  // A player: its circle, its name, and in a word what it does; selected, its actions open under it.
  playerRow(t, r) {
    const m = r.item;
    if (!m) return h_flex().id(`mem-${r.key}`).on_hover((h) => this.rowHover("ensemble", r.key, h)).h(52).px(10).items_center().text_size(12).text_color(t.dim).child(`${r.key} left the ensemble`);
    const sel = this.sel?.kind === "player" && this.sel.key === m.name;
    const blocked = m.status === "blocked";
    const word = blocked ? "needs you" : m.status === "working" ? (L.progressText(m.progress) || "working") : L.statusOf(m.status).word;
    const bg = sel ? t.selected : t.surface ?? t.background;
    const row = h_flex().id(`mem-${m.name}`).h(52).px(10).gap(12).items_center().rounded(10).cursor_pointer()
      .when(!sel, (el) => el.on_hover((h) => this.rowHover("ensemble", r.key, h)).hover((st) => st.bg(t.hover))).tooltip(this.seatLine(m))
      .on_click((_e, cx) => { this.select(sel ? null : { kind: "player", key: m.name }); if (!sel) this.compose(m.name, cx, true); cx.notify(); })
      .child(this.avatar(t, m, 16))
      .child(div().flex_1().min_w(0).truncate().text_size(13).font_semibold().text_color(m.status === "gone" ? t.dim : t.foreground).child(L.middle(m.name, 24)))
      .child(div().flex_none().text_size(12).text_color(blocked ? L.readable(t.attention, bg, t.foreground) : m.status === "working" ? L.readable(t.working, bg, t.foreground) : t.muted).child(word));
    if (!sel) return row;
    return v_flex().id(`mem-${m.name}-card`).on_hover((h) => this.rowHover("ensemble", r.key, h)).flex_none().mb(4).rounded(12).bg(bg)
      .child(row).child(v_flex().px(10).pt(2).pb(12).gap(10).child(this.selectedActions(t, m)));
  }

  // The selected player's two likely actions; the rest are under ⋯.
  selectedActions(t, m) {
    const starting = m.status === "starting", gone = !starting && (m.status === "gone" || !m.terminal);
    const wide = (el) => el.flex_1().justify_center().rounded(8);
    const main = gone ? this.btn(t, `ma-revive-${m.name}`, "Revive", (cx) => this.act([this.ensembleArgs(["revive"], ["--", m.name])], cx), { solid: true, h: 34, size: 13 })
      : starting ? null : this.btn(t, `ma-open-${m.name}`, "Open terminal ⏎", () => this.openTerminal(m.name), { always: true, solid: true, h: 34, size: 13 });
    const more = this.menuPopover(`popover-player-${m.name}`,
      this.btn(t, `ma-more-${m.name}`, "⋯", () => {}, { h: 34, size: 13, tip: `More actions for ${m.name}`, always: true }).w(34).px(0).justify_center().rounded(8),
      this.playerMenu === m.name, () => this.playerMenuView(t, m, gone || starting).w(220), (open) => {
        if (open) this.playerMenu = m.name;
        else if (this.playerMenu === m.name) this.playerMenu = null;
      });
    return v_flex().gap(10)
      .child(h_flex().gap(8).when(!!main, (el) => el.child(wide(main)))
        .child(wide(this.btn(t, `ma-assign-${m.name}`, "Give task…", (cx) => this.toggleAssign(m.name, cx), { always: true, h: 34, size: 13 })))
        .child(more))
      .children(this.playerConfirms(t, m));
  }

  playerMenuView(t, m, stopped) {
    const pick = (fn) => (cx) => { this.playerMenu = null; fn(cx); };
    const conducts = this.snap.ensemble.conductor === m.name;
    return this.menuSurface(t, `player-menu-${m.name}`)
      .when(!conducts, (el) => el.child(this.menuItem(t, `pm-pass-${m.name}`, "♪", "Pass the baton", "", pick((cx) => this.act([this.ensembleArgs(["pass"], ["--", m.name])], cx))))
        .child(this.menuDivider(t)))
      .when(!stopped, (el) => el.child(this.menuItem(t, `pm-kill-${m.name}`, "■", "Kill…", "", pick(() => { this.confirmKill = m.name; this.confirmRemove = null; }), true)))
      .child(this.menuItem(t, `pm-rm-${m.name}`, "×", "Remove…", "", pick(() => { this.confirmRemove = m.name; this.confirmKill = null; }), true));
  }

  toggleAssign(name, cx) {
    this.assignFor = this.assignFor === name ? null : name;
    if (this.assignFor) this.taskIn.focus();
    cx.notify();
  }

  // Who sent a cue, as the circle beside it.
  cueFace(t, p, r) {
    return p.from === this.snap.me ? this.avatar(t, null, r, true) : this.avatar(t, this.player(p.from) ?? { status: "gone" }, r);
  }

  // Sender, recipients and time on one line; the time keeps its place at the right.
  cueHead(t, p) {
    const me = this.snap.me, mine = p.from === me;
    return h_flex().gap(5).items_center().text_size(12).text_color(t.muted)
      .child(div().flex_none().font_semibold().text_color(mine ? t.accent : t.foreground).child(mine ? "you" : p.from))
      .child(div().flex_none().text_color(t.dim).child("→"))
      .child(div().flex_1().min_w(0).truncate().child(L.recipients(p, me)))
      .child(div().flex_none().text_color(t.dim).child(L.clock(p.at)));
  }

  // A cue's whole text: the first sentence stands out when more follows, and long text breathes in paragraphs.
  cueText(t, p, size = 13) {
    const { lead, rest } = L.leadOf(p.text), line = `${Math.round(size * 1.6)}px`;
    const strong = !!rest && L.columns(lead) <= 160;
    const text = (el) => el.text_size(size).line_height(line).text_color(strong ? L.tint(t.surface ?? t.background, t.foreground, 0.78) : t.foreground);
    return v_flex().w_full().min_w(0).max_w(720)
      .when(strong, (el) => el.child(text(div()).font_bold().text_color(t.foreground).child(lead)))
      .children(L.paragraphs(strong ? rest : L.stripMentions(p.text) || p.text).map((b, i) => {
        const row = text(b.mark ? h_flex().items_start().gap(8) : div()).mt(i || strong ? (b.tight ? 2 : 8) : 0);
        return b.mark ? row.child(div().flex_none().min_w(14).text_color(t.muted).child(/\d/.test(b.mark) ? b.mark : "•")).child(div().flex_1().min_w(0).child(b.text)) : row.child(b.text);
      }));
  }

  // The last cues, right under the players; the rest are a click away in full screen.
  latestCues(t) {
    // A short sidebar drops the oldest first: a cue takes about 74 px, the link and padding 40.
    const last = this.posts.slice(-Math.max(1, Math.min(3, Math.floor(((this.latestH || 300) - 40) / 74))));
    return v_flex().id("latest").flex_1().min_h(last.length ? 114 : 40).px(16).pt(14).gap(14)
      .border_t(1).border_color(t.border).overflow_hidden()
      .on_size_change((px, cx) => {
        const h = L.unzoomed(px, herdr.settings?.()?.zoom).height;
        if (Math.abs(h - this.latestH) <= 1) return;
        this.latestH = h;
        cx.notify();
      })
      .children(last.map((p) => {
        const { lead, rest } = L.leadOf(p.text), line = Math.floor((this.width - 72) / 7); // columns of 13 px text beside the circle
        const short = L.columns(lead) <= line;
        return h_flex().id(`latest-${p.seq}`).flex_none().gap(12).items_start().cursor_pointer()
          .on_click((_e, cx) => { this.select({ kind: "post", key: p.seq }); this.openFull("cues"); cx.notify(); })
          .child(div().pt(3).pl(3).flex_none().child(this.cueFace(t, p, 11)))
          .child(v_flex().flex_1().min_w(0).gap(2).child(this.cueHead(t, p))
            .child(div().text_size(13).line_height("20px").max_h(40).overflow_hidden().text_color(t.foreground).child(L.clip(lead, line * 2 - 6)))
            .when(short && !!rest, (el) => el.child(div().truncate().text_size(12).line_height("18px").text_color(t.muted).child(rest.replace(/\s+/g, " ")))));
      }))
      .child(h_flex().flex_none().child(div().id("all-cues").text_size(12).text_color(t.muted)
        .cursor_pointer().hover((st) => st.text_color(t.foreground))
        .on_click((_e, cx) => { this.openFull("cues"); cx.notify(); }).child(this.posts.length ? "All cues ›" : "No cues yet.")));
  }

  // Every action of a player, under More in the stage card; its main row already opens the terminal.
  playerActions(t, m) {
    const starting = m.status === "starting"; // no terminal yet, and nothing to revive or kill
    const gone = !starting && (m.status === "gone" || !m.terminal);
    const conductor = this.snap.ensemble.conductor === m.name;
    const row = h_flex().gap(4).flex_wrap()
      .child(this.btn(t, `ma-assign-${m.name}`, "Give task…", (cx) => this.toggleAssign(m.name, cx), { always: true }))
      .when(!conductor, (el) => el.child(this.btn(t, `ma-pass-${m.name}`, "Pass the baton", (cx) => this.act([this.ensembleArgs(["pass"], ["--", m.name])], cx), { tip: `${m.name} conducts next` })))
      .when(gone, (el) => el.child(this.btn(t, `ma-revive-${m.name}`, "Revive", (cx) => this.act([this.ensembleArgs(["revive"], ["--", m.name])], cx))))
      .when(!starting && !gone, (el) => el.child(this.btn(t, `ma-kill-${m.name}`, "Kill", (cx) => { this.confirmKill = m.name; this.confirmRemove = null; cx.notify(); }, { color: t.ansi1, always: true })))
      .child(this.btn(t, `ma-rm-${m.name}`, "Remove…", (cx) => { this.confirmRemove = m.name; this.confirmKill = null; cx.notify(); }, { color: t.ansi1, always: true }));
    return v_flex().gap(6).child(row).children(this.playerConfirms(t, m));
  }

  // What an action of a player asks for before it runs: a yes, or the task to give.
  playerConfirms(t, m) {
    const kids = [];
    if (this.confirmRemove === m.name) {
      kids.push(v_flex().gap(4)
        .child(div().text_size(12).text_color(t.foreground).child(L.removeNote(m)))
        .child(h_flex().gap(6).child(this.btn(t, `ma-rm-yes-${m.name}`, "Remove", (cx) => { this.confirmRemove = null; this.act([this.ensembleArgs(["remove"], ["--", m.name])], cx); }, { solid: true }))
          .child(this.btn(t, `ma-rm-no-${m.name}`, "Cancel", (cx) => { this.confirmRemove = null; cx.notify(); }, { always: true }))));
    }
    if (this.confirmKill === m.name) {
      kids.push(v_flex().gap(4)
        .child(div().text_size(12).text_color(t.foreground).child(`End ${m.name}'s terminal? It stays in the ensemble.`))
        .child(h_flex().gap(6).child(this.btn(t, `ma-kill-yes-${m.name}`, "Kill", (cx) => { this.confirmKill = null; this.act([this.ensembleArgs(["kill"], ["--", m.name])], cx); }, { solid: true }))
          .child(this.btn(t, `ma-kill-no-${m.name}`, "Cancel", (cx) => { this.confirmKill = null; cx.notify(); }, { always: true }))));
    }
    if (this.assignFor === m.name) {
      kids.push(h_flex().gap(6).items_center().child(div().flex_1().child(this.field(t, this.taskIn, false)))
        .child(this.btn(t, `ma-task-go-${m.name}`, "Add", (cx) => this.assignTask(cx), { solid: true })));
    }
    return kids;
  }

  showPlayer(name, cx, more = false) {
    if (this.hist) this.closeHistory(cx);
    this.showTab("stage");
    this.select({kind:"player", key:name});
    this.cardMore = more;
  }

  tasksTab(t, narrow) {
    const toggle = (key, label) => this.btn(t, "tasks-" + key, label, cx => {
      this.closeMenus();
      if (this.sel?.kind === "task") this.sel = null;
      this.taskView = key;
      this.handle.focus();
      cx.notify();
    }, {always:true, h:30, on:(this.taskView ?? "graph") === key});
    return v_flex().flex_1().min_h(0)
      .child(h_flex().flex_none().px(24).pt(12).gap(6).items_center()
        .child(toggle("graph","Graph")).child(toggle("list","List"))
        .child(this.btn(t, "tasks-source", "Task source", cx => { this.openSource(cx); cx.notify(); }, {h:30}))
        .child(div().text_size(12).text_color(t.muted).child(`${this.snap.tasks.length} task${this.snap.tasks.length === 1 ? "" : "s"}`)))
      .child(this.taskView === "list" ? this.taskListView(t) : this.taskGraphView(t,narrow));
  }

  taskGraphView(t, narrow) {
    if (!this.snap.tasks.length) {
      const conductor = this.snap.ensemble.conductor;
      return v_flex().p(24).gap(12).text_color(t.muted).child("No tasks yet.")
        .child(h_flex().gap(8)
          .child(this.btn(t, "graph-add-task", "Add task", cx => {
            this.closeMenus();
            this.taskView = "list";
            this.newTaskIn.focus();
            cx.notify();
          }, {solid:true, h:30}))
          .when(!!conductor && conductor !== this.snap.me, el => el.child(
            this.btn(t, "graph-cue-conductor", "Cue conductor", cx => this.compose(conductor, cx, true), {h:30}))));
    }
    const selected = this.sel?.kind === "task" ? this.sel.key : null;
    const wide = !narrow && this.width >= 1070;
    const {nodes,edges,focus,lit,w,h} = L.taskGraph(this.snap.tasks,selected,
      this.graphW || 744,this.graphH || 340);
    const pick = (n,cx) => {
      cx.stop_propagation();
      this.select(n && n !== focus ? {kind:"task",key:n.task.id} : null);
      this.handle.focus();
      cx.notify();
    };
    const ink = t.surface ?? t.background;
    const layers = [];
    const at = ([x,y]) => [x/w*100+"%",y/h*100+"%"];
    for (const e of edges) {
      const [start,c1] = e.points, c2 = e.points.at(-2), end = e.points.at(-1);
      const color = e.active ? t.accent : t.muted;
      const [x,y] = end, angle = Math.atan2(y-c2[1],x-c2[0]);
      const wing = d => at([x-11*Math.cos(angle+d),y-11*Math.sin(angle+d)]);
      const paint = path => window.paint_path(path.build(),color).absolute().left(0).top(0).size_full();
      const stroke = PathBuilder.stroke(e.active ? 2.8 : 1.9);
      let line;
      if (e.to.col === e.from.col+1 && e.from.y !== e.to.y) {
        // Keep the bend between the two labels even when the arrow spans many rows.
        const left = at([e.from.x+78,e.from.y]), right = at([e.to.x-78,e.to.y]);
        line = stroke.move_to(...at(start)).cubic_bezier_to(...left,...at(start),...left)
          .cubic_bezier_to(...right,...at(c1),...at(c2)).cubic_bezier_to(...at(end),...right,...at(end));
      } else if (e.from.y === e.to.y && e.points.length === 4) {
        line = stroke.move_to(...at(start)).cubic_bezier_to(...at(end),...at(c1),...at(c2));
      } else {
        line = stroke.add_polygon(e.points.map(at),false);
      }
      const head = PathBuilder.fill().add_polygon([at(end),wing(.48),wing(-.48)],true);
      layers.push(div().id(`link-${e.from.task.id}-${e.to.task.id}`).absolute().top(0).left(0).size_full()
        .opacity(e.active ? 1 : focus ? .28 : .76).when(this.motion !== "off",el => el.transition("opacity",180))
        .child(paint(line)).child(paint(head)));
    }
    const stalled = new Set(L.stalledTasks(this.snap).map(n => n.task));
    const status = n => {
      const k = n.task, owner = this.player(k.owner);
      if (k.state === "done") return "Done";
      if (k.state === "open") {
        if (n.missing.length || n.before.some(b => b.task.state !== "done")) return "Waiting";
        return k.auto_to ? "Queued" : "Open";
      }
      if (k.review_state === "pending") return "In review";
      if (k.review_state === "escalated") return "Escalated";
      if (k.owner && k.owner !== "you" && !owner) return "Owner left";
      if (owner?.status === "gone") return "Owner exited";
      if (owner?.status === "blocked") return "Needs you";
      if (stalled.has(k.id)) return k.resume_attempted ? "Stalled · needs you" : "Stalled";
      return "In progress";
    };
    for (const n of nodes) {
      const k = n.task, owner = this.player(k.owner), on = n === focus;
      const color = k.state === "done" ? t.done ?? t.ansi2 : k.state === "open" ? t.muted
        : owner?.status === "blocked" ? t.attention : t.working;
      const face = owner ? this.avatar(t,owner,25,false,this.motion !== "full")
        : div().size(60).rounded(30).border(2).border_dashed().border_color(color).bg(t.raised)
          .flex().items_center().justify_center().text_size(16).font_semibold().child("#"+k.id);
      const label = `#${k.id} ${k.title}`, state = status(n);
      layers.push(v_flex().id("node-"+k.id).absolute().left(n.x-76).top(n.y-38).w(152).items_center()
        .cursor_pointer().role("button").accessibility_label(label).tooltip(label+" · "+state)
        .opacity(!focus || lit.has(n) ? 1 : .56).when(this.motion !== "off",el => el.transition("opacity",180))
        .on_click((_e,cx) => pick(n,cx))
        .child(div().size(76).rounded(38).flex().items_center().justify_center()
          .bg(on ? L.tint(ink,t.accent,.16) : ink).border(2).border_color(on ? t.accent : ink)
          .hover(s => s.bg(t.hover).border_color(t.accent)).child(face))
        .child(div().w_full().text_center().font_semibold().text_size(13).line_height("17px")
          .max_h(34).overflow_hidden().child(k.title))
        .child(div().max_w_full().truncate().mt(4).text_size(12).text_color(L.readable(color,ink,t.foreground))
          .child(`#${k.id} · ${L.reviewLocked(k) ? state : k.owner || state}`)));
    }
    const canvas = div().id("task-graph").flex_1().min_w(0).min_h(0).overflow_scrollbar()
      .on_size_change((px,cx) => {
        const size = L.unzoomed(px,herdr.settings?.()?.zoom);
        const w = Math.floor(size.width), h = Math.floor(size.height);
        if (w === this.graphW && h === this.graphH) return;
        this.graphW = w; this.graphH = h; cx.notify();
      })
      .child(div().id("graph-paper").relative().flex_none().w(w).h(h)
        .on_click((_e,cx) => { if (focus) pick(null,cx); }).children(layers));
    const body = (wide ? h_flex() : v_flex()).flex_1().min_h(0).min_w(0).mt(12).child(canvas);
    if (!focus) return body;
    const k = focus.task;
    const target = this.player(k.auto_to);
    const canRoute = k.state === "open" && k.acceptance?.some(line => line.trim()) &&
      (this.snap.me === "you" || (this.snap.me && this.snap.me === this.snap.ensemble.conductor));
    const section = title => div().mt(6).font_semibold().text_size(12).text_color(t.muted).child(title);
    const links = (title,items,missing = []) => v_flex().flex_none().gap(6).child(section(title))
      .children(items.map(n => div().id(title+"-"+n.task.id).rounded(7).p(9)
        .bg(t.raised).hover(s => s.bg(t.hover)).cursor_pointer().role("button")
        .on_click((_e,cx) => pick(n,cx)).child(`#${n.task.id}  ${n.task.title} · ${status(n)} ›`)))
      .children(missing.map(id => div().text_color(t.muted).child(`#${id} Unavailable`)))
      .when(!items.length && !missing.length,el => el.child(div().text_color(t.dim).child("None")));
    return body.child(v_flex().id("inspector-"+k.id).flex_none().min_h(0).p(16).gap(10)
      .when(wide,el => el.w(304).h_full().border_l(1))
      .when(!wide,el => el.w_full().h("44%").border_t(1))
      .border_color(t.border).bg(t.background).text_size(13).overflow_y_scrollbar()
      .child(h_flex().items_center()
        .child(div().flex_1().text_color(t.muted).child(`Inspector  /  #${k.id}`))
        .child(this.iconBtn(t,"close-task","✕","Clear selection",cx => pick(null,cx))))
      .child(div().font_semibold().text_size(17).child(k.title))
      .child(div().text_color(t.muted).child(status(focus)+" · "+(k.owner || "Unassigned")))
      .when(!!this.player(k.owner),el => el.child(this.btn(t,"owner-"+k.id,L.middle(k.owner,22)+" on Stage ›",cx => {
        this.showPlayer(k.owner,cx); this.handle.focus(); cx.notify();
      },{h:32,always:true})))
      .when(!!k.resume_attempted,el => el.child(div().text_color(t.muted).child("Resume attempted")))
      .when(!!k.auto_to,el => el.child(div().font_semibold().child("Queued for "+k.auto_to))
        .when(!target || !["idle","done"].includes(target.status) || target.undelivered > 0 || !!target.task,
          row => row.child(div().text_color(t.muted).child("Paused until the agent is free"))))
      .when(!!canRoute,el => el.child(h_flex().gap(6)
        .child(this.taskPicker(t,k,"route"))
        .when(!k.auto_to,row => row.child(this.taskPicker(t,k,"review")))))
      .when(!!k.review_state,el => el.child(section("Review · "+k.review_state+" · "+k.reviewer))
        .when(k.review_state === "escalated",row => row.child(div().child("Only you can approve or request another revision."))
          .child(div().child(`baton review approve ${k.id} --note TEXT`))
          .child(div().child(`baton review retry ${k.id} --note TEXT`)))
        .when(!!k.rejections,row => row.child(div().child((k.review_state === "escalated" ? "Needs you · " : "") +
          (k.rejections === 1 ? "1 rejection" : k.rejections+" rejections")))))
      .when(!!k.evidence,el => el.child(section("Evidence")).child(div().child(k.evidence)))
      .when(!!k.review_note,el => el.child(section(k.review_by ? "Review note · "+k.review_by : "Review note")).child(div().child(k.review_note)))
      .when(!!k.note && k.note !== k.evidence,el => el.child(div().child(k.note)))
      .when(!!k.acceptance?.length,el => el.child(section("Acceptance criteria"))
        .children(k.acceptance.map(line => div().child("•  "+line))))
      .when(!!k.parent,el => el.child(focus.parent ? links("Parent",[focus.parent]) : links("Parent",[],[k.parent])))
      .child(links("Prerequisites",focus.before,focus.missing)).child(links("Downstream",focus.after)));
  }

  taskPicker(t,k,where) {
    const review = where === "review";
    const candidates = L.giveCandidates(this.snap.players,k.reviewer)
      .filter(m => m.name !== "you" && (review || (m.agent?.trim() && m.terminal && m.name !== k.auto_to)));
    if (!candidates.length && !k.auto_to) return div();
    const id = where+"-"+k.id;
    const owns = () => this.giveFor?.task === k.id && this.giveFor.where === where;
    const label = review ? (k.reviewer ? "Change reviewer…" : "Require review…") : "Auto-assign…";
    const trigger = this.btn(t,id,label,() => {},{always:true,h:30});
    const run = args => cx => {
      this.giveFor = null;
      this.act([args],cx);
    };
    return this.menuPopover("popover-"+id,trigger,owns(),() =>
      this.menuSurface(t,id+"-menu").w(260).max_h(260).overflow_y_scrollbar()
        .child(div().px(8).py(6).text_size(12).child(review ? `Require review of #${k.id} by` : `Auto-assign #${k.id} when ready`))
        .child(this.menuDivider(t))
        .children(candidates.map(m => this.menuItem(t,id+"-"+m.name,"○",m.name,"",
          run(this.ensembleArgs(review ? ["review","require"] : ["task","route"],["--",String(k.id),m.name])))))
        .when(!review && !!k.auto_to,el => el.child(this.menuItem(t,"clear-route-"+k.id,"×","Cancel auto-assignment","",
          run(this.ensembleArgs(["task","route"],[String(k.id),"--clear"])),true))),open => {
        if (open) this.giveFor = {task:k.id,where};
        else if (owns()) this.giveFor = null;
      });
  }

  // One list: work in progress first, then open, then done. Each row: owner, title, progress, one action.
  taskListView(t) {
    const s = this.snap;
    const rows = L.taskList(s.tasks, s.players, L.stalledTasks(s));
    const complete = new Set(s.tasks.filter(k => k.state === "done").map(k => k.id));
    const bg = t.surface ?? t.background;
    const row = ({ task: k, stale, stalled }) => {
      const m = k.owner && k.owner !== "you" ? this.player(k.owner) : null;
      const done = k.state === "done";
      const waits = k.dependencies?.filter(id => !complete.has(id)) ?? [];
      const acts = waits.length ? [] : L.taskActions(k);
      const giving = this.giveFor?.task === k.id && this.giveFor.where === "tasks";
      const run = (cmd) => (cx) => { this.giveFor = null; this.act([cmd], cx); };
      const warn = stalled ? `quiet ${L.ago(k.quiet_ms)}` : stale ? `${stale}; nobody works on it` : "";
      const pct = Number(m?.progress);
      const color = m?.status === "blocked" ? t.attention : t.working;
      const busy = k.state === "claimed" && Number.isFinite(pct);
      const who = k.owner ? (k.owner === "you" ? "you" : k.owner) : k.auto_to ? "Queued for "+k.auto_to : "nobody yet";
      const alert = (text) => div().min_w(0).truncate().text_color(L.readable(t.attention, bg, t.foreground)).child(text);
      return h_flex().id(`task-${k.id}`).flex_none().px(16).py(12).gap(14).items_center().rounded(12)
        .bg(bg).border(1).border_color(stalled || stale ? t.attention : giving ? t.accent : t.border)
        .opacity(done ? 0.6 : 1)
        .child(m ? this.avatar(t, m, 18) : k.owner === "you" ? this.avatar(t, null, 18, true)
          : div().size(36).flex_none().rounded(18).border(2).border_dashed().border_color(t.border).flex().items_center().justify_center()
            .text_color(t.dim).child(done ? "✓" : ""))
        .child(v_flex().flex_1().min_w(0).gap(6)
          .child(div().truncate().text_size(13).text_color(t.foreground).tooltip(k.note ? `#${k.id} ${k.title}: ${k.note}` : `#${k.id} ${k.title}`)
            .child(done ? `✓ ${k.title}` : k.title))
          .child(h_flex().gap(10).items_center().text_size(12).text_color(t.muted)
            .child(div().flex_none().child(who))
            .when(busy, (el) => el.child(div().w(120).h(4).rounded(2).bg(t.border).flex_none()
              .child(div().h_full().rounded(2).bg(color).w(`${Math.max(0, Math.min(100, pct))}%`))))
            .when(busy, (el) => el.child(div().text_color(L.readable(color, bg, t.foreground)).child(L.progressText(pct))))
            .when(m?.status === "blocked", (el) => el.child(alert("needs you")))
            .when(waits.length > 0, el => el.child(alert("Waits for #" + waits.join(", #"))))
            .when(!!warn, (el) => el.child(alert(warn)))))
        .when(acts.includes("give"), (el) => el.child(this.givePopover(t, k, this.btn(t, `tg-${k.id}`, k.owner ? "Give to…" : "Give…", () => {}, { always: true, h: 28 }), "tasks")))
        .when(acts.includes("drop"), (el) => el.child(this.btn(t, `td-${k.id}`, "Drop", run(L.taskArgs(this.shownEnsemble, "drop", k.id)), { always: true, h: 28, tip: "Back to open, with no owner" })))
        .when(acts.includes("reopen"), (el) => el.child(this.btn(t, `tr-${k.id}`, "Reopen", run(L.taskArgs(this.shownEnsemble, "reopen", k.id)), { always: true, h: 28, tip: k.owner ? `Back to ${k.owner}` : "Back to open" })));
    };
    return v_flex().id("task-list").flex_1().min_h(0).overflow_y_scrollbar().items_center()
      .child(v_flex().w_full().max_w(980).px(24).py(20).gap(10)
        .children(rows.map(row))
        .child(h_flex().flex_none().h(44).px(12).gap(8).items_center().rounded(12).border(1).border_dashed().border_color(t.border)
          .child(div().text_color(t.dim).child("+"))
          .children([this.newTaskIn,this.acceptIn].map(state =>
            div().flex_1().min_w(0).child(Input.new(state).w_full().text_size(13).text_color(t.foreground))))));
  }

  composerView(t) {
    const bg = t.surface ?? t.background;
    const typed = this.composer.value(), to = L.hasMention(typed) ? "" : this.sendsTo();
    // The recipient stays in sight while you type: first in the hint, then as a chip.
    const chip = div().id("recipient").flex_none().px(6).py(2).rounded(4)
      .bg(L.tint(bg,t.accent,.07)).text_size(12).font_family("JetBrains Mono").text_color(L.readable(t.accent,bg,t.foreground))
      .when(!!this.recipient,el => el.cursor_pointer().role("button").accessibility_label("Remove recipient").tooltip("Remove recipient")
        .on_click((_e,cx) => { this.recipient = ""; this.composer.focus(); cx.notify(); }))
      .child(this.recipient ? to+" ×" : to);
    const row = h_flex().w_full().gap(10).items_center()
      .child(h_flex().flex_1().min_w(0).h(this.full ? 40 : 38).px(12).gap(6).items_center().rounded(9).border(1).border_color(t.input ?? t.border).bg(t.raised)
        .when(!!typed && !!to,el => el.child(chip))
        .child(div().relative().flex_1().min_w(0)
          .when(!typed,el => el.child(div().absolute().inset_0().flex().items_center().text_size(13).text_color(t.muted)
            .child(to ? `Message ${to.slice(1)}` : "@name message")))
          .child(Input.new(this.composer).w_full().text_size(13).text_color(t.foreground))))
      .when(this.full,el => el.child(this.btn(t,"send","Send ⏎",cx => this.send(cx),{solid:true,h:40,size:13}).px(16).rounded(10)));
    return h_flex().flex_none().justify_center().px(this.full ? 24 : 12).py(this.full ? 12 : 10).border_t(1).border_color(t.border)
      .child(this.full ? row.max_w(932) : row);
  }

  refreshPeek(cx) {
    const name = [...this.peekWant].sort((a, b) => (this.peeks.get(a)?.at ?? 0) - (this.peeks.get(b)?.at ?? 0))[0];
    if (!L.shouldPeek({ want: name, visible: this.full ? this.shown() : appWindow()?.visible, peeking: this.peeking, peeked: this.peeks.get(name) })) return;
    const id = this.shownEnsemble, terminal = this.player(name)?.terminal;
    this.peeking = true;
    cx.spawn(async (cx) => {
      let lines = null;
      try {
        const r = await this.baton(this.ensembleArgs(["peek"], ["--lines", "14", "--json", "--", name]), 10000);
        if (r.code === 0) lines = L.peekLines(r.stdout);
      } catch {}
      this.peeking = false;
      if (id === this.shownEnsemble && terminal === this.player(name)?.terminal)
        this.peeks.set(name, { name, terminal, lines, at: Date.now() });
      cx.notify();
    });
  }

  terminalLines(m) {
    if (!m?.terminal || m.status === "gone") return null;
    this.previewing = true;
    const rows = this.preview(this.addr(m.terminal));
    if (rows) return rows;
    this.peekWant.add(m.name);
    const hit = this.peeks.get(m.name);
    return hit?.terminal === m.terminal ? hit.lines : null;
  }

  preview(terminal) {
    try {
      const head = terminalRows(terminal, 0, 1);
      if (!head) return null;
      const n = Math.min(14, head.total);
      const r = terminalRows(terminal, Math.max(0, head.total - n), n);
      return L.screenLines(r?.rows ?? []);
    } catch {
      return null;
    }
  }

  // Reads cues the snapshot does not carry (a gap, or older ones) from `baton log --json`.
  readLog(rest, cx, after) {
    const ensemble = this.shownEnsemble;
    cx.spawn(async (cx) => {
      let got = null;
      try {
        const r = await this.baton(this.ensembleArgs(["log"], [...rest, "--json"]), 60000);
        if (r.code === 0) got = JSON.parse(r.stdout);
        else this.notice = L.explainFailure(r, this.hub).text;
      } catch (e) {
        this.notice = L.explainFailure(e, this.hub).text;
      }
      if (Array.isArray(got) && ensemble === this.shownEnsemble) this.posts = L.mergePosts(this.posts, got.map((p) => L.cleanSnapshot(p)), Infinity);
      after?.(cx);
      cx.notify();
    });
  }

  // Shows older cues, asking the log when none are left here, and keeps the oldest one shown in place.
  loadOlder(cx) {
    if (this.loadingOlder) return;
    const top = this.shownCues[0]?.seq;
    const show = (cx) => {
      this.cueCount += CUES_SHOWN;
      this.loadingOlder = false;
      cx.notify();
      // Scrolling moves as little as it can, so coming up from the end puts that cue at the top.
      cx.timer.after(50, (cx) => { this.cueScroll.scroll_to_item(this.cueRows.length - 1); cx.notify(); });
      cx.timer.after(100, (cx) => { const i = this.cueRow(top); if (i >= 0) this.cueScroll.scroll_to_item(i); cx.notify(); });
    };
    if (L.cueFilter(this.posts, this.cueView, this.snap?.me).length > this.cueCount) return show(cx);
    this.older = L.olderWindow(Math.max(this.older, this.posts.length));
    this.loadingOlder = true;
    cx.notify();
    this.readLog(["-n", String(this.older)], cx, show);
  }

  // The row a cue is drawn in, inside a run of notices or on its own.
  cueRow(seq) {
    return this.cueRows.findIndex((b) => b.posts.some((p) => p.seq === seq));
  }

  pickCueView(key) {
    this.cueView = key;
    this.cueCount = CUES_SHOWN;
    this.scrollToEnd = true;
    this.unseen = 0;
  }

  cuesTab(t, narrow) {
    const s = this.snap;
    const me = s.me;
    const all = L.cueFilter(this.posts, this.cueView, me), list = all.slice(-this.cueCount);
    const blocks = this.cueRows = L.cueBlocks(list).flatMap((b) => b.type === "notices" && this.openNotices.has(b.key)
      ? [{ ...b, posts: [] }, ...b.posts.map((p) => ({ type: "cue", key: `c${p.seq}`, posts: [p] }))] : [b]);
    this.shownCues = blocks.flatMap((b) => b.posts.slice(0, 1));
    if (this.unseen && this.atBottom()) this.unseen = 0;
    if (this.scrollToEnd && blocks.length) {
      this.cueScroll.scroll_to_item(blocks.length - 1);
      this.scrollToEnd = false;
    }
    const pick = (key) => (_e, cx) => { this.pickCueView(this.cueView === key && key !== "all" ? "all" : key); cx.notify(); };
    const chip = (key, label) => div().id(`cv-${key}`).px(12).h(30).flex().items_center().rounded(15).cursor_pointer().text_size(13)
      .text_color(this.cueView === key ? t.foreground : t.muted).when(this.cueView === key, (el) => el.bg(t.selected).font_semibold())
      .hover((st) => st.bg(this.cueView === key ? t.selected : t.hover))
      .on_click(pick(key)).child(label);
    // Everything in this tab shares one centred column.
    const column = (el) => h_flex().w_full().flex_none().justify_center().px(24).child(el.w_full().max_w(932));
    const bar = column(h_flex().id("cue-bar").pt(12).pb(6).gap(6).items_center().flex_wrap()
      .child(chip("all", "All"))
      .child(chip("me", "To me"))
      .child(div().w(1).h(18).mx(6).bg(t.border))
      .children(s.players.map((m) => {
        const on = this.cueView === `p:${m.name}`;
        return div().id(`cv-p:${m.name}`).p(3).rounded(20).cursor_pointer().when(on, (el) => el.bg(t.selected))
          .tooltip(on ? `Showing ${m.name}'s cues` : `Only ${m.name}'s cues`).on_click(pick(`p:${m.name}`)).child(this.avatar(t, m, 12));
      }))
      .when(this.cueView === "unanswered" || this.cueView === "tasks", (el) => el.child(chip(this.cueView, this.cueView === "tasks" ? "Tasks" : "Unanswered"))));
    const older = (this.posts[0]?.seq ?? 1) > 1 || all.length > list.length
      ? column(h_flex().id("older").py(4).justify_center()
        .child(this.btn(t, "older-go", this.loadingOlder ? "Loading…" : "Load older", (cx) => this.loadOlder(cx), { always: true, h: 26 })))
      : null;
    const rows = list.length
      ? v_flex().id("cue-list").flex_1().min_h(0).py(6).overflow_y_scrollbar().track_scroll(this.cueScroll)
        .children(blocks.map((b) => column(b.type === "time" ? this.timeLine(t, b) : b.type === "notices" ? this.noticeLine(t, b) : this.cueBlock(t, b.posts[0]))))
      : column(div().py(12).text_size(13).text_color(t.dim).child(this.cueView === "all" ? "No cues yet. Write one below." : "No cues match this filter.")).flex_1().items_start();
    const pill = this.unseen > 0 ? h_flex().id("new-pill").justify_center().py(3).cursor_pointer().bg(t.raised).flex_none()
      .border_t(1).border_color(t.border).text_size(12).text_color(t.accent)
      .on_click((_e, cx) => { this.scrollToEnd = true; this.unseen = 0; cx.notify(); })
      .child(`${this.unseen} new ↓`) : null;
    const left = v_flex().flex_1().min_w(0).h_full()
      .child(bar).when(!!older, (el) => el.child(older)).child(rows).when(!!pill, (el) => el.child(pill)).child(this.composerView(t));
    const reading = this.sel?.kind === "post" && this.posts.some((x) => x.seq === this.sel.key);
    if (narrow || !reading) return left;
    return h_flex().flex_1().min_h(0).items_start()
      .child(left)
      .child(v_flex().w(380).h_full().flex_none().border_l(1).border_color(t.border).child(this.readerView(t)));
  }

  timeLine(t, b) {
    const rule = () => div().flex_1().h(1).bg(t.border);
    return h_flex().gap(10).py(8).items_center().text_size(12).text_color(t.dim).child(rule()).child(div().child(b.label)).child(rule());
  }

  noticeLine(t, b) {
    const open = this.openNotices.has(b.key);
    const first = Number(b.key.slice(1)), sel = this.sel?.kind === "post" && this.sel.key === first && !open;
    const posts = open ? this.posts.filter((p) => p.seq === first) : b.posts;
    return h_flex().id(`notices-${b.key}`).h(34).pl(52).pr(10).gap(6).items_center().rounded(8).cursor_pointer()
      .when(sel, (el) => el.bg(t.selected)).hover((st) => st.bg(sel ? t.selected : t.hover)).text_size(12).text_color(t.muted)
      .on_click((_e, cx) => { if (!this.openNotices.delete(b.key)) this.openNotices.add(b.key); cx.notify(); })
      .child(div().flex_none().child(open ? "▾" : "▸"))
      .child(div().flex_1().min_w(0).truncate().child(open ? `Notices from ${posts[0]?.from ?? "baton"}` : L.noticeText(b.posts, this.snap.me)));
  }

  cueBlock(t, p) {
    const sel = this.sel?.kind === "post" && this.sel.key === p.seq;
    const waits = [...this.snap.needs_you, ...(this.snap.snoozed ?? [])].some((n) => n.type === "post" && n.seq === p.seq);
    const bg = sel ? t.selected : waits ? t.raised : t.surface ?? t.background;
    return h_flex().id(`cue-${p.seq}`).p(10).gap(12).items_start().rounded(10).border(1).cursor_pointer()
      .bg(bg).border_color(waits ? t.accent : bg).hover((st) => st.bg(sel ? t.selected : t.hover))
      .on_click((_e, cx) => { this.select(sel ? null : { kind: "post", key: p.seq }); this.handle.focus(); cx.notify(); })
      .child(div().pt(3).pl(3).flex_none().child(this.cueFace(t, p, 14)))
      .child(v_flex().flex_1().min_w(0).gap(4).child(this.cueHead(t, p)).child(this.cueText(t, p))
        .when(!!p.att, (el) => el.child(div().text_size(12).text_color(t.accent).child(`Read all · ${L.size(p.size)}`)))
        .when(!!p.options, (el) => el.child(this.cueChoices(t, p, waits))));
  }

  // A question's choices side by side: buttons while it waits for you, then a record of the answer.
  cueChoices(t, p, waits) {
    const choices = L.choiceLines(p, this.answers), chosen = choices.some((c) => c.chosen);
    return h_flex().pt(4).gap(8).flex_wrap().items_center()
      .children(choices.map((c) => {
        const solid = waits ? c.recommended : c.chosen;
        const text = `${c.number}  ${c.text}${c.recommended ? " ★" : ""}`;
        if (waits) return this.btn(t, `cue-option-${p.seq}-${c.number}`, text, (cx) => { cx.stop_propagation(); this.answer(p, String(c.number), cx); },
          { solid, h: 30, tip: c.recommended ? `${c.text} (recommended)` : c.text }).px(12).rounded(7);
        return div().h(30).px(12).flex().items_center().rounded(7).border(1).border_color(solid ? t.solid : t.border).text_size(12)
          .text_color(solid ? t.solid_foreground : t.muted).when(solid, (el) => el.bg(t.solid)).child(text);
      }))
      .when(!waits && chosen, (el) => el.child(div().text_size(12).text_color(L.readable(t.ansi2, t.surface ?? t.background, t.foreground)).child("✓ answered")));
  }

  // The selected cue in full, with its reply.
  readerView(t) {
    const p = this.sel?.kind === "post" ? this.posts.find((x) => x.seq === this.sel.key) : null;
    if (!p) {
      return v_flex().p(12).gap(6).child(div().text_size(12).text_color(t.dim)
        .child("Select a cue to read it in full. j and k move through the list, r replies."));
    }
    const me = this.snap.me;
    const to = p.from === me ? (p.to[0] ?? "all") : p.from;
    const open = this.expanded.has(p.seq);
    const via = L.viaText(p);
    const fact = (label, value) => h_flex().gap(8).text_size(12).child(div().w(64).flex_none().text_color(t.dim).child(label))
      .child(div().flex_1().min_w(0).text_color(t.muted).child(value));
    return v_flex().id("reader").flex_1().min_h(0).p(20).gap(16).overflow_y_scrollbar()
      .child(h_flex().gap(12).items_center()
        .child(div().p(3).flex_none().child(this.cueFace(t, p, 16)))
        .child(v_flex().flex_1().min_w(0).gap(1)
          .child(div().truncate().text_size(14).font_semibold().text_color(p.from === me ? t.accent : t.foreground).child(p.from === me ? "you" : p.from))
          .child(div().truncate().text_size(12).text_color(t.muted).child(`to ${L.recipients(p, me)}`)))
        .child(this.iconBtn(t, "reader-close", "✕", "Close (Esc)", () => { this.sel = null; })))
      .child(this.cueText(t, p, 14))
      .children(L.choiceLines(p,this.answers).map(choice => this.choiceRow(t,choice,true)))
      .when(!!p.att, (el) => el.child(h_flex().child(this.btn(t, `read-${p.seq}`, open ? "Hide" : `Read all · ${L.size(p.size)}`, (cx) => this.readBody(p.seq, cx), { always: true, h: 22 }))))
      .when(!!p.att && open, (el) => el.child(div().p(8).rounded(5).bg(t.background).border(1).border_color(t.border)
        .text_size(12).line_height("17px").text_color(t.foreground).child(this.bodies[p.seq] ?? "")))
      .child(h_flex().gap(8).pt(4).flex_wrap()
        .child(this.btn(t, "reader-reply", `Reply to ${to === me ? "you" : to}`, (cx) => this.compose(to, cx), { solid: true, always: true, h: 34, size: 13, tip: "Reply · R" }).px(14).rounded(8))
        .when(to !== "all" && to !== me && this.snap.players.some((m) => m.name === to), (el) =>
          el.child(this.btn(t, "reader-only", `Only ${to}'s cues`, (cx) => { this.pickCueView(`p:${to}`); cx.notify(); }, { always: true, h: 34, size: 13 }).px(14).rounded(8))))
      .child(v_flex().gap(4).pt(14).border_t(1).border_color(t.border)
        .child(fact("Cue", `#${p.seq}`)).child(fact("Sent", `${L.clock(p.at)} · ${L.ago(p.at)} ago`))
        .when(!!via, (el) => el.child(fact("Terminal", via.replace(/^via /, "")))));
  }

  showTab(key) {
    this.closeMenus();
    if (key === this.tab) return;
    if (this.sel?.kind !== "need") this.sel = null;
    this.tab = key;
    if (key === "cues") this.scrollToEnd = !this.unseen;
  }

  tabBar(t) {
    return h_flex().id("tabs").gap(2).items_center().flex_none()
      .children(L.TABS.map((k, i) => {
        const on = k === this.tab;
        return div().id(`tab-${k}`).px(12).h(32).flex().items_center().rounded(7).cursor_pointer().text_size(13)
          .text_color(on ? t.foreground : t.muted).when(on, (el) => el.bg(t.selected).font_semibold())
          .hover((st) => st.bg(on ? t.selected : t.hover)).tooltip(`${L.tabLabel(k)} · ${i + 1}`)
          .on_click((_e, cx) => { this.showTab(k); this.handle.focus(); cx.notify(); })
          .child(L.tabLabel(k));
      }));
  }

  // Only while something needs you: the most urgent item, how long it waited and its one action.
  strip(t) {
    const needs = this.snap.needs_you;
    if (!needs.length) return null;
    const n = L.needsHead(needs, this.stripHeld);
    const key = L.needKey(n);
    const bg = L.tint(t.surface ?? t.background,t.attention,.09);
    const a = L.needAction(n,this.snap.players,this.snap.tasks);
    const m = this.player(n.player ?? n.from);
    const head = h_flex().id("strip").px(16).h(48).gap(12).items_center().flex_none()
      .bg(bg).border_b(1).border_color(L.tint(bg,t.attention,.35))
      .on_hover((hover,cx) => { this.stripHeld = hover ? key : null; cx.notify(); })
      .child(this.btn(t,"strip-toggle",`Needs you · ${needs.length} ${this.stripOpen ? "▴" : "▾"}`,cx => {
        this.closeMenus();
        this.stripOpen = !this.stripOpen;
        if (!this.stripOpen && this.sel?.kind === "need") this.sel = null;
        this.handle.focus();
        cx.notify();
      },{always:true,h:30,on:this.stripOpen}))
      .child(m ? this.avatar(t,m,12) : this.needMark(t,n))
      .child(div().id("strip-title").flex_1().min_w(0).truncate().text_size(13).text_color(t.foreground)
        .cursor_pointer().on_click((_e,cx) => { this.handle.focus(); this.doNeed(n,cx); })
        .child(L.needText(n,Date.now(),this.snap.tasks)))
      .when(!!L.needWait(n),el => el.child(div().text_size(12).text_color(L.waitColor(n,t,bg)).child(L.needWait(n))))
      .child(this.btn(t,"strip-act",n.type === "error" && a.act === "open" ? "Open ⏎" : `${a.label} ${a.hint}`,cx => this.doNeed(n,cx),{always:true,solid:true,h:32,size:13}).px(14).rounded(8));
    return this.stripOpen ? v_flex().flex_none().gap(8).child(head).child(this.needsView(t,true)) : head;
  }

  needMark(t, n) {
    const m = this.player(n.player);
    if (n.type === "stalled") return div().w(14).text_color(t.attention).child("◷");
    return n.type === "blocked" ? this.mark({ ...t, blocked: t.attention }, "blocked")
      : n.type === "post" ? div().w(14).flex_none().font_semibold().text_color(t.accent).child("@")
      : n.type === "idle" ? this.mark(t, "idle") : this.mark(t, m?.status === "gone" ? "gone" : "error");
  }

  // Points are shares of the stage: numbers would be scaled by the zoom, which not every Herdr does alike.
  arrow(kids, e, color, w, h, sx, sy, qx, qy, ex, ey) {
    const at = (x, y) => [`${(x / w) * 100}%`, `${(y / h) * 100}%`];
    const tl = Math.hypot(ex - qx, ey - qy) || 1, ux = (ex - qx) / tl, uy = (ey - qy) / tl; // direction at the arrow
    let line = PathBuilder.stroke((e.blocked ? 2 : 1.25 + Math.min(e.count, 6) * 0.25));
    if (e.blocked) line = line.dash_array([5, 4]);
    kids.push(window.paint_path(line.move_to(...at(sx, sy)).curve_to(...at(ex, ey), ...at(qx, qy)).build(), color).absolute().top(0).left(0).size_full());
    const head = [[ex, ey], [ex - ux * 9 - uy * 4.5, ey - uy * 9 + ux * 4.5], [ex - ux * 9 + uy * 4.5, ey - uy * 9 - ux * 4.5]];
    kids.push(window.paint_path(PathBuilder.fill().add_polygon(head.map(([x, y]) => at(x, y)), true).build(), color).absolute().top(0).left(0).size_full());
  }

  stalledChoices(t,n) {
    return v_flex().id("stalled-"+n.task).max_h(260).overflow_y_scrollbar()
      .child(this.giveChoices(t,this.snap.tasks.find(k => k.id === n.task)));
  }

  giveChoices(t,k) {
    if (L.reviewLocked(k)) return div().child("Awaiting review");
    return this.menuSurface(t,`give-menu-${k.id}`).max_h(260).overflow_y_scrollbar()
      .child(div().px(8).py(6).text_size(11).font_semibold().text_color(t.muted).child(L.giveLabel(k.id)))
      .child(this.menuDivider(t))
      .children(L.giveCandidates(this.snap.players,k.owner).filter(m => m.name !== k.reviewer).map(m =>
        this.menuItem(t,`tgo-${k.id}-${m.name}`,"○",m.name,"",cx => {
          this.giveFor = null; this.act([L.taskArgs(this.shownEnsemble,"give",k.id,m.name)],cx);
        })));
  }

  // New cues fly only on a shown Stage with full motion; coming back shows the final state.
  launchFlights(cx) {
    const posts = this.snap?.posts ?? [];
    const last = posts.length ? posts[posts.length - 1].seq : 0;
    const live = this.full && this.tab === "stage" && !this.hist && this.motion === "full" && this.shown();
    const fresh = live ? L.flightsFor(this.flightSeen, posts) : [];
    this.flightSeen = live ? last : null;
    this.fly(fresh, cx);
  }

  // Seats fade in and out on a shown Stage with motion; Reduced keeps these, Off drops them.
  animateStage(cx) {
    const live = this.full && this.tab === "stage" && this.motion !== "off" && !!this.snap?.ensemble && this.shown();
    if (!live) {
      this.stageNames = null;
      this.stageHolders.clear(); // a hidden stage gets no hover-out
      this.heldAt = null;
      return;
    }
    if (!this.hist && !this.heldAt) {
      const names = this.snap.players.map((m) => m.name);
      const { joined, left } = L.rosterChange(this.stageNames, names);
      this.stageNames = names;
      for (const n of joined) this.entering.add(n);
      for (const n of left) if (this.seatAt[n]) this.leaving.set(n, this.seatAt[n]);
      // Drawn hidden for a few frames, then shown: the native transition and spring carry it in.
      if (joined.length) cx.timer.after(120, (cx) => { for (const n of joined) this.entering.delete(n); cx.notify(); });
      if (left.length) cx.timer.after(450, (cx) => { for (const n of left) this.leaving.delete(n); cx.notify(); });
    }
  }

  // The pointer on the stage or its inspector holds the seats; they move 600 ms after it leaves both.
  holdStage(part, on, cx) {
    this.holdRun++;
    if (on) {
      // Seats laid out before the last resize are not held; the next draw holds the new ones.
      if (!this.heldAt && !this.hist && this.seatFor === `${this.stageW}x${this.stageH}`) this.heldAt = this.seatAt;
      this.stageHolders.add(part);
      return;
    }
    this.stageHolders.delete(part);
    const run = this.holdRun;
    cx.timer.after(600, (cx) => {
      if (this.holdRun !== run || this.stageHolders.size || !this.heldAt) return;
      this.heldAt = null;
      this.animateStage(cx);
      cx.notify();
    });
  }

  fly(fresh, cx, ms = 600) {
    if (!fresh.length) return;
    const born = fresh.map((f) => ({ ...f, id: `fl-${f.seq}-${f.from}-${f.to}`, phase: 0, ms }));
    this.flights.push(...born);
    // Drawn once at the sender, then sent: the native transition carries the dot to the recipient.
    cx.timer.after(40, (cx) => { for (const f of born) f.phase = 1; cx.notify(); });
    cx.timer.after(ms + 300, (cx) => { this.flights = this.flights.filter((f) => !born.includes(f)); cx.notify(); });
  }

  // Cue history replays cues and arrows only: the snapshot keeps no past statuses.
  openHistory(cx) {
    const last = this.posts.length ? Date.parse(this.posts[this.posts.length - 1].at) : Date.now();
    this.hist = { at: last, playing: false, speed: 1, run: 0, drag: false };
    this.flights = [];
    if (this.histFor !== this.shownEnsemble) {
      // The whole log once; the snapshot and its --since gap fill keep it current after that.
      this.histFor = this.shownEnsemble;
      this.histLoading = true;
      this.readLog(["-n", "0"], cx, () => { this.histLoading = false; });
    }
    cx.notify();
  }

  closeHistory(cx) {
    this.hist = null;
    this.flights = [];
    this.flightSeen = null; // back to live without flying what the replay skipped
    cx.notify();
  }

  // Moves the replay to a moment and stops playback.
  seek(at, cx) {
    if (!this.hist) return;
    this.hist.at = at;
    this.hist.playing = false;
    cx.notify();
  }

  play(cx) {
    const h = this.hist;
    if (!h) return;
    if (h.playing) { h.playing = false; return cx.notify(); }
    if (!L.nextCueAfter(this.posts, h.at)) h.at = Date.parse(this.posts[0]?.at) - 1; // from the start again
    h.playing = true;
    const run = ++h.run;
    const step = (cx) => {
      if (this.hist !== h || !h.playing || h.run !== run) return;
      if (!this.shown() || this.tab !== "stage") { h.playing = false; return cx.notify(); }
      const next = L.nextCueAfter(this.posts, h.at);
      if (!next) { h.playing = false; return cx.notify(); }
      h.at = Date.parse(next.at);
      if (this.motion === "full") this.fly(L.flightsFor(next.seq - 1, [next]), cx, Math.max(250, Math.min(600, 1000 / h.speed)));
      this.animateStage(cx);
      cx.notify();
      cx.timer.after(1000 / h.speed, step);
    };
    step(cx);
  }

  // To the cue before (-1) or after (1) the moment shown.
  stepCue(by, cx) {
    const at = this.hist?.at;
    const p = by > 0 ? L.nextCueAfter(this.posts, at) : [...this.posts].reverse().find((p) => Date.parse(p.at) < at);
    if (p) this.seek(Date.parse(p.at), cx);
  }

  // The dock under the replay: play controls, and the log as 60 bars to drag along.
  historyBar(t) {
    const h = this.hist, posts = this.posts;
    const b = L.historyBuckets(posts, 60);
    const bg = t.raised, blue = (share) => L.tint(bg, t.accent, share);
    const dock = v_flex().id("history").flex_none().px(24).pt(14).pb(12).gap(12).bg(bg).border_t(1).border_color(t.border);
    const live = this.btn(t, "hist-live", "Back to live", (cx) => this.closeHistory(cx), { always: true, h: 34, size: 13 }).px(14).rounded(8);
    if (!b) return dock.child(h_flex().items_center().child(div().flex_1().text_size(13).text_color(t.muted).child("No cues yet.")).child(live));
    const day = (ms) => { const d = new Date(ms); return `${d.getMonth() + 1}/${d.getDate()}`; };
    const days = day(b.start) !== day(b.end);
    const share = (ms) => Math.max(0, Math.min(1, (ms - b.start) / (b.end - b.start)));
    const round = (id, icon, tip, size, onClick, solid = false) => div().id(id).size(size).flex_none().flex().items_center().justify_center()
      .rounded(size / 2).cursor_pointer().when(solid, (el) => el.bg(t.solid)).hover((st) => st.bg(solid ? t.solid : t.hover))
      .role("button").accessibility_label(tip).tooltip(tip).on_click((_e, cx) => onClick(cx))
      .child(svg(ICON(icon)).size(16).text_color(solid ? t.solid_foreground : t.foreground));
    const nth = L.postsUpTo(posts, h.at).length;
    const controls = h_flex().gap(10).items_center()
      .child(round("hist-prev", "previous", "Previous cue · ←", 34, (cx) => this.stepCue(-1, cx)))
      .child(round("hist-play", h.playing ? "pause" : "play", h.playing ? "Pause · Space" : "Play · Space", 44, (cx) => this.play(cx), true))
      .child(round("hist-next", "next", "Next cue · →", 34, (cx) => this.stepCue(1, cx)))
      .child(div().pl(8).font_family("JetBrains Mono").text_size(22).font_semibold().text_color(t.foreground).child(L.clock(h.at)))
      .child(div().flex_1().min_w(0).truncate().text_size(13).text_color(t.muted)
        .child(this.histLoading ? "Reading the whole log…" : `${days ? `${day(h.at)} · ` : ""}cue ${nth} of ${posts.length}`))
      .child(div().w(150).flex_none().child(this.segments(t, "hist-speed", [[1, "1×"], [4, "4×"], [16, "16×"]], h.speed, (v) => { h.speed = v; }, (label) => `Play at ${label}`).h(34)))
      .child(live);
    const top = Math.max(...b.buckets.map((x) => x.count), 1);
    const from = share(h.at - 30 * 60000), pos = share(h.at);
    // Only the pressed strip starts a drag; it then follows the pointer anywhere in the window.
    const to = (e, cx) => {
      const w = e.bounds?.width;
      if (w) this.seek(b.start + Math.max(0, Math.min(1, e.local_position.x / w)) * (b.end - b.start), cx);
    };
    const strip = div().id("hist-strip").relative().w_full().h(60).cursor_pointer().role("slider").accessibility_label(`Moment shown: ${L.clock(h.at)}`)
      .on_mouse_down("left", (e, cx) => { h.drag = true; to(e, cx); })
      .on_window_mouse_move((e, cx) => {
        if (!h.drag) return;
        if (e.pressed_button === "left") to(e, cx);
        else h.drag = false;
      })
      .on_window_mouse_up("left", () => { h.drag = false; })
      .child(div().absolute().top(0).bottom(0).left(`${from * 100}%`).w(`${(pos - from) * 100}%`).rounded(4).bg(blue(0.16)))
      .child(h_flex().absolute().inset_0().items_end().gap(2)
        .children(b.buckets.map((x) => div().flex_1().h(x.count ? Math.max(4, Math.round((52 * x.count) / top)) : 2).rounded(2)
          .bg(!x.count || x.from > h.at ? t.border : x.to >= h.at - 30 * 60000 ? t.accent : t.dim))))
      .child(div().absolute().top(-4).bottom(-2).left(`${pos * 100}%`).ml(-1).w(2).rounded(1).bg(t.foreground))
      .child(div().absolute().top(-8).left(`${pos * 100}%`).ml(-5).size(10).rounded(5).bg(t.foreground));
    const ticks = h_flex().justify_between().text_size(11).text_color(t.muted)
      .children([0, 0.25, 0.5, 0.75, 1].map((q) => { const ms = b.start + q * (b.end - b.start); return div().child(`${days ? `${day(ms)} ` : ""}${L.clock(ms)}`); }));
    return dock.child(controls).child(v_flex().gap(6).pt(4).child(strip).child(ticks));
  }

  // The cues its arrows count, newest first; a click moves the replay to that cue.
  historyList(t) {
    const at = this.hist.at, all = L.historyWindow(this.posts, at), shown = all.slice(0, 100);
    return v_flex().id("history-cues").w(340).h_full().flex_none().border_l(1).border_color(t.border)
      .child(h_flex().flex_none().px(16).pt(16).pb(10).gap(8).items_center()
        .child(div().flex_1().text_size(13).font_semibold().text_color(t.foreground).child(`${L.clock(at - 30 * 60000)} – ${L.clock(at)}`))
        .child(div().text_size(12).text_color(t.muted).child(`${all.length} cue${all.length === 1 ? "" : "s"}`)))
      .child(v_flex().id("history-list").flex_1().min_h(0).px(8).pb(8).gap(2).overflow_y_scrollbar()
        .children(shown.map((p, i) => v_flex().id(`hc-${p.seq}`).flex_none().p(8).gap(3).rounded(8).cursor_pointer()
          .when(i === 0, (el) => el.bg(t.selected)).hover((st) => st.bg(i === 0 ? t.selected : t.hover))
          .on_click((_e, cx) => this.seek(Date.parse(p.at), cx))
          .child(this.cueHead(t, p))
          .child(i === 0 ? this.cueText(t, p)
            : div().max_h(40).overflow_hidden().text_size(13).line_height("20px").text_color(t.muted).child(L.clip((L.stripMentions(p.text) || p.text).replace(/\s+/g, " "), 80)))))
        .when(!all.length, (el) => el.child(div().p(8).text_size(13).line_height("20px").text_color(t.muted).child("No cues in these 30 minutes.")))
        .when(all.length > shown.length, (el) => el.child(div().p(8).text_size(12).text_color(t.muted).child(`${all.length - shown.length} earlier ones are not listed.`))));
  }

  // The line under a seat: what it does now, in the fewest words.
  seatLine(m) {
    if (m.status === "blocked") return `needs you${L.needWait(this.snap.needs_you.find((n) => n.player === m.name) ?? {}) ? " · " + L.needWait(this.snap.needs_you.find((n) => n.player === m.name)) : ""}`;
    if (m.status === "gone") return "exited";
    if (m.status === "starting") return "starting";
    const task = this.snap.tasks.find((k) => k.id === m.task);
    if (task) return `#${task.id} ${task.title}`;
    return m.status === "working" ? (L.progressText(m.progress) || "working") : "resting";
  }

  stageBox() {
    return div().id("stage").relative().flex_1().min_w(0).h_full().overflow_hidden()
      .on_hover((h, cx) => this.holdStage("stage", h, cx))
      .on_size_change((px, cx) => {
        const size = L.unzoomed(px, herdr.settings?.()?.zoom);
        if (Math.abs(size.width - this.stageW) <= 1 && Math.abs(size.height - this.stageH) <= 1) return;
        this.stageW = size.width;
        this.stageH = size.height;
        this.heldAt = null; // seats held at the old size would sit in the wrong room
        cx.notify();
      });
  }

  stageView(t) {
    if (!this.stageW) return this.stageBox(); // seats wait for the real size, or they jump on opening
    const s = this.snap;
    // Drawn means shown: cues after this one fly, even if they arrive with the next refresh.
    if (this.flightSeen == null && this.motion === "full") this.flightSeen = s.posts.length ? s.posts[s.posts.length - 1].seq : 0;
    // The same for fades: what is drawn now is the look the next change compares with.
    if (this.motion !== "off" && this.stageNames == null && !this.hist) this.stageNames = s.players.map((m) => m.name);
    const hist = this.hist;
    const held = !hist && this.heldAt ? L.heldSeats(this.heldAt, s.players.map((m) => m.name)) : null;
    const rows = hist
      ? L.historySeats(s.players, this.posts).map((key) => ({ key, item: null, past: true, player: this.player(key) }))
      : held ? held.keys.map((key) => ({ key, item: this.player(key) ?? null }))
      : this.stable("ensemble", s.players, (m) => m.name);
    const conductor = s.ensemble.conductor;
    const W = this.stageW, H = this.stageH;
    const at = held ? this.heldAt : L.seatLayout(rows.map((r) => r.key), conductor, W, H);
    // The status line under a circle is often wider than its name; edges go around both rows.
    if (!held) for (const r of rows) {
      const p = at[r.key], line = !hist && r.item ? this.seatLine(r.item) : "";
      if (p?.lw) p.lw2 = line ? Math.min(L.CIRCLE.w / 2, line.length * 3.1 + 4) : 0;
    }
    if (!held && !hist && this.stageHolders.size) this.heldAt = at; // the pointer stayed through a resize
    const players = rows.filter((r) => r.key !== conductor).length;
    const selName = this.sel?.kind === "player" ? this.sel.key : null;
    const src = hist ? { needs_you: [], posts: L.postsUpTo(this.posts, hist.at) } : s;
    const now = hist ? hist.at : Date.now();
    const all = L.stageEdges(src, { now });
    // The replay's latest cue: its arrows turn blue and its seats get a ring.
    const cue = hist ? src.posts[src.posts.length - 1] : null;
    const cueTo = (cue?.to ?? []).includes("all") ? rows.map((r) => r.key).concat("you") : cue?.to ?? [];
    const inCue = (name) => !!cue && (name === cue.from || cueTo.includes(name));
    const edges = hist ? L.stageEdges(src, { now, cap: Infinity }).filter((e, i) => e.from === cue?.from && cueTo.includes(e.to) || (selName ? e.from === selName || e.to === selName : i < 12)) : players < 8 ? all : selName ? L.stageEdges(src, { now, only: selName }) : all.filter((e) => e.blocked);
    const still = this.motion === "off";
    const kids = [];
    for (const e of edges) {
      const a = at[e.from], b = at[e.to];
      if (!a || !b) continue;
      const others = Object.entries(at).filter(([n]) => n !== e.from && n !== e.to).map(([, p]) => p);
      const { sx, sy, cx: qx, cy: qy, ex, ey } = L.edgeCurve(a, b, others, { w: W, h: H });
      const color = e.blocked ? t.attention : (cue ? e.from === cue.from && cueTo.includes(e.to) : e.to === selName || e.from === selName) ? t.accent : t.muted;
      this.arrow(kids, e, color, W, H, sx, sy, qx, qy, ex, ey);
    }
    this.seatAt = at;
    this.seatFor = `${this.stageW}x${this.stageH}`;
    // A seat is one element, so it springs to a new place as a whole: the circle and its label, or a chip.
    const seat = (name, p, body, extra) => {
      const box = L.boxOf(p), circle = p.shape === "circle";
      const coming = this.entering.has(name); // first drawn low and clear, then sprung into place
      const top = circle ? (p.up ? p.y - p.r - 48 : p.y - p.r - 6) : p.y - box.h / 2;
      let el = div().id(`seat-${name}`).absolute().left(p.x - box.w / 2).top(top + (coming ? 16 : 0)).w(box.w).h(circle ? p.r * 2 + 54 : box.h)
        .opacity(coming ? 0 : 1);
      if (!still) el = el.spring("left", { response: 450, damping: 0.85 }).spring("top", { response: 450, damping: 0.7 }).transition("opacity", 350);
      return extra(el.child(body));
    };
    const look = (p, m, name, line, lineColor, sel, you = false) => {
      const ring = sel || inCue(name) ? (el) => el.child(div().absolute().left(-10).top(-10).size(p.r * 2 + 20).rounded(p.r + 10).border(2).border_color(t.accent)) : (el) => el;
      if (p.shape === "circle") {
        const face = ring(div().relative().child(this.avatar(t, m, p.r, you)));
        const label = v_flex().w_full().items_center()
          .child(div().max_w_full().truncate().text_size(13).font_semibold().text_color(m?.status === "gone" ? t.dim : t.foreground).child(L.middle(name, 22)))
          .when(!!line, (el) => el.child(div().max_w_full().truncate().text_size(11.5).text_color(lineColor).child(line)));
        // A seat above the conductor reads its label on top, as on the design board.
        return p.up ? v_flex().size_full().items_center().justify_end().pb(6).gap(8).cursor_pointer().child(label).child(face)
          : v_flex().size_full().items_center().pt(6).gap(8).cursor_pointer().child(face).child(label);
      }
      return h_flex().size_full().px(10).gap(8).items_center().rounded(28).cursor_pointer()
        .bg(sel ? t.selected : t.raised).border(1).border_color(sel ? t.accent : t.border).hover((x) => x.bg(sel ? t.selected : t.hover))
        .child(this.avatar(t, m, p.r, you))
        .child(v_flex().flex_1().min_w(0)
          .child(div().truncate().text_size(12.5).font_semibold().text_color(m?.status === "gone" ? t.dim : t.foreground).child(L.middle(name, 18)))
          .when(!!line, (el) => el.child(div().truncate().text_size(11).text_color(lineColor).child(line))));
    };
    for (const r of rows) {
      const m = r.item, p = at[r.key];
      if (!p) continue;
      if (r.past || !m) {
        const sel = selName === r.key;
        const gone = { name: r.key, agent: r.player?.agent, status: r.player ? "idle" : "gone", conductor: r.key === conductor };
        kids.push(seat(r.key, p, look(p, gone, r.key, r.past ? (r.player ? "" : "no longer here") : "left", t.dim, sel),
          (el) => el.on_hover((h) => this.rowHover("ensemble", r.key, h))
            .when(!!r.past, (x) => x.on_click((_e, cx) => { this.select(sel ? null : { kind: "player", key: r.key }); cx.notify(); }))));
        continue;
      }
      const sel = selName === m.name;
      kids.push(seat(m.name, p, look(p, m, m.name, hist ? "" : this.seatLine(m), m.status === "blocked" ? t.attention : t.muted, sel),
        (el) => el.tooltip(m.undelivered > 0 ? `${m.name} · ${m.undelivered} cue${m.undelivered > 1 ? "s" : ""} queued` : m.name)
          .on_hover((h) => this.rowHover("ensemble", r.key, h))
          .on_click((_e, cx) => { this.select(sel ? null : { kind: "player", key: m.name }); this.cardMore = false; this.handle.focus(); cx.notify(); })));
    }
    // A player just removed keeps its seat while it fades; the others spring to their new places.
    if (!hist) for (const [name, p] of this.leaving) {
      if (at[name]) continue;
      kids.push(seat(name, p, look(p, { name, status: "gone" }, name, "left", t.dim, false), (el) => el.opacity(0)));
    }
    kids.push(seat("you", at.you, look(at.you, null, "you", "", t.dim, false, true), (el) => el));
    for (const f of this.flights) {
      const a = at[f.from], b = at[f.to];
      if (!a || !b) continue;
      const p = f.phase ? b : a;
      kids.push(div().id(f.id).absolute().left(p.x - 4).top(p.y - 4).size(8).rounded(4).bg(f.from === "you" || f.to === "you" ? t.accent : t.working).opacity(f.phase ? 0 : 1)
        .transition("left", { duration: f.ms, easing: "ease-out" }).transition("top", { duration: f.ms, easing: "ease-out" })
        .transition("opacity", { duration: 200, delay: f.ms - 100 }));
    }
    const note = held?.waiting.length ? `${held.waiting.join(", ")} joined` : "";
    const card = !hist && selName && this.player(selName) ? this.stageCard(t, this.player(selName)) : null;
    const stage = this.stageBox()
      .children(s.players.length ? kids : [div().p(14).text_size(12.5).text_color(t.dim).child("No players yet. Add one from ⋯.")])
      .when(!!note, (el) => el.child(div().absolute().left(16).top(12).text_size(11.5).text_color(t.dim).child(note)))
      .when(!!card, (el) => el.child(card));
    const side = hist && this.width >= L.NARROW ? this.historyList(t) : null;
    return v_flex().flex_1().min_h(0)
      .child(h_flex().flex_1().min_h(0).child(stage).when(!!side, (el) => el.child(side)))
      .when(!!hist, (el) => el.child(this.historyBar(t)));
  }

  // The selected seat, floating over the stage: its task and two actions; the rest under "more".
  stageCard(t, m) {
    const s = this.snap;
    const task = s.tasks.find((k) => k.id === m.task);
    const leases = s.leases.filter((l) => l.player === m.name);
    const live = m.terminal && m.status !== "gone" && m.status !== "starting";
    const blocked = m.status === "blocked";
    const color = blocked ? t.attention : m.status === "working" ? t.working : t.muted;
    const pct = Number(m.progress);
    const last = [...this.posts].reverse().find((p) => p.from === m.name || (p.to ?? []).includes(m.name));
    const bg = t.popover ?? t.raised;
    const more = this.cardMore;
    const lines = more && !blocked ? this.terminalLines(m) : null; // read only while shown
    // Long lines scroll sideways in the box; the box keeps the card's width.
    const mono = (id, text) => div().id(id).flex_none().w_full().min_w(0).h(Math.min(14, String(text).split("\n").length) * 15 + 22).p(6).rounded(5).bg(t.background).border(1).border_color(t.border)
      .font_family("JetBrains Mono").overflow_x_scrollbar()
      .child(div().flex_none().whitespace_nowrap().text_size(11).line_height("15px").text_color(t.foreground).child(text));
    const head = (label) => div().pt(2).text_size(10.5).font_semibold().text_color(t.dim).child(label);
    const main = live ? this.btn(t, "card-open", blocked ? "Open terminal ⏎" : "Open terminal", () => this.openTerminal(m.name), { always: true, solid: true, h: 34, size: 13 })
      : m.status === "gone" ? this.btn(t, "card-revive", "Revive", (cx) => this.act([this.ensembleArgs(["revive"], ["--", m.name])], cx), { solid: true, h: 34, size: 13 }) : null;
    // The outer box is placed; the inner one scrolls (a scrolling element did not keep its place).
    const room = Math.max(160, (this.stageH || 560) - 40);
    const body = v_flex().id("stage-card").w_full().max_h(room).p(16).gap(12).overflow_y_scrollbar()
      .on_hover((h, cx) => this.holdStage("side", h, cx))
      .child(h_flex().gap(10).items_center()
        .child(this.avatar(t, m, 16))
        .child(v_flex().flex_1().min_w(0)
          .child(div().truncate().text_size(15).font_semibold().text_color(t.foreground).child(m.name))
          .child(div().truncate().text_size(12).text_color(L.readable(color, bg, t.foreground)).child(this.seatLine(m))))
        .child(this.iconBtn(t, "card-close", "✕", "Close", () => { this.sel = null; })))
      .when(blocked, (el) => el.child(this.promptBox(t, m, m.msg)))
      .when(!!task, (el) => el.child(v_flex().gap(6)
        .child(div().text_size(12.5).line_height("18px").text_color(t.foreground).child(`#${task.id} ${task.title}`))
        .when(Number.isFinite(pct), (x) => x.child(div().h(4).w_full().rounded(2).bg(t.border)
          .child(div().h_full().rounded(2).bg(color).w(`${Math.max(0, Math.min(100, pct))}%`))))))
      .child(h_flex().gap(8)
        .when(!!main, (el) => el.child(main.flex_1().justify_center().rounded(8)))
        .child(this.btn(t, "card-message", "Message", (cx) => this.compose(m.name, cx), { always: true, h: 34, size: 13 }).flex_1().justify_center().rounded(8))
        .child(this.btn(t, "card-more", more ? "Less" : "More", (cx) => { this.cardMore = !more; cx.notify(); }, { always: true, h: 34, size: 13, on: more }).rounded(8)))
      .when(more, (el) => el
        .child(div().text_size(12).text_color(t.muted).child([m.agent, m.role, MODE_LABEL[m.mode] ?? m.mode].filter(Boolean).join(" · ")))
        .child(this.playerActions(t, m))
        // A blocked card already shows the screen in its prompt box.
        .when(!blocked, (x) => x.child(head("TERMINAL"))
          .child(lines?.length ? mono("preview", lines.join("\n"))
            : div().text_size(12).text_color(t.dim).child(live ? "Reading its screen…" : m.terminal ? "Its terminal ended. Revive starts it again." : "No terminal.")))
        .when(!!live, (x) => x.child(h_flex().gap(6)
          .child(this.btn(t, "peek", "Peek", () => run("terminal.peek", { terminal: this.addr(m.terminal) }), { always: true }))
          .child(this.btn(t, "diff", this.diff?.name === m.name ? "Refresh diff" : "Show diff", (cx) => this.loadDiff(m.name, cx), { always: true }))))
        .when(this.diff?.name === m.name, (x) => x.child(this.diff.loading ? div().text_size(12).text_color(t.dim).child("Reading the diff…") : mono("diff-text", this.diff.text)))
        .when(leases.length > 0, (x) => x.child(head(`FILES LOCKED · ${leases.length}`))
          .children(leases.flatMap((l, i) => {
            const row = h_flex().id(`lease-${i}`).gap(8).items_center()
              .child(div().flex_1().min_w(0).truncate().text_size(12).font_family("JetBrains Mono").text_color(t.foreground).tooltip(`ends in ${L.leaseLeft(l.expires)}`).child(l.glob))
              .child(this.btn(t, `lease-break-${i}`, "Break…", (cx) => { this.confirmBreak = this.confirmBreak === l.glob ? null : l.glob; cx.notify(); }, { color: t.ansi1, always: true, h: 22 }));
            if (this.confirmBreak !== l.glob) return [row];
            return [row, v_flex().gap(6).child(div().text_size(12).text_color(t.foreground).child(`Break ${m.name}'s lock on ${l.glob}? Anyone may edit those files again.`))
              .child(h_flex().gap(6).child(this.btn(t, `lease-break-yes-${i}`, "Break", (cx) => { this.confirmBreak = null; this.act([L.leaseBreakArgs(this.shownEnsemble, l.glob)], cx); }, { solid: true }))
                .child(this.btn(t, `lease-break-no-${i}`, "Cancel", (cx) => { this.confirmBreak = null; cx.notify(); }, { always: true })))];
          })))
        .when(m.undelivered > 0, (x) => x.child(div().text_size(12).text_color(t.muted)
          .child(`${m.undelivered} cue${m.undelivered > 1 ? "s" : ""} waiting until ${m.name} is free.`)))
        .when(!!last, (x) => x.child(head("LAST CUE"))
          .child(div().text_size(12).text_color(t.muted).child(`${last.from} → ${L.recipients(last, s.me)}`))
          .child(div().text_size(12.5).line_height("18px").text_color(t.foreground).child(L.stripMentions(last.text) || last.text))));
    return div().id("stage-card-box").absolute().left(Math.max(12, (this.stageW || 900) - 360)).top(20).w(340).max_h(room)
      .rounded(14).bg(bg).border(1).border_color(t.border).shadow_lg().overflow_hidden().child(body);
  }

  tabBody(t, narrow) {
    switch (this.tab) {
      case "cues": return this.cuesTab(t, narrow);
      case "tasks": return this.tasksTab(t, narrow);
      default: return this.stageView(t);
    }
  }

  fullView(t) {
    const narrow = this.width < L.NARROW;
    const s = this.snap;
    this.peekWant = new Set();
    this.previewing = false;
    this.ticking = false;
    this.rendered = { needs: [], ensemble: [] }; // navigation follows only the lists this tab draws
    let body = this.pageView(t);
    if (body) this.rendered = { needs: [], ensemble: [] };
    else if (!s && !this.err) body = div().p(14).text_size(12.5).text_color(t.dim).child("Reading the ensemble…");
    else if (!s) body = div().p(14).text_size(12.5).text_color(t.dim).child("The view will fill in once baton answers.");
    else if (!s.ensemble && this.err) body = div().p(14).text_size(12.5).text_color(t.dim).child("The ensemble shows here again once baton answers.");
    else if (!s.ensemble) body = this.emptyView(t);
    else if (this.focusMode) body = this.focusView(t);
    else {
      const strip = this.strip(t);
      body = v_flex().flex_1().min_h(0).when(!!strip, el => el.child(strip))
        .when(s.snoozed?.length > 0, el => el.child(this.snoozedView(t))).child(this.tabBody(t, narrow));
    }
    return v_flex().id("maestro-root").relative().size_full().bg(t.surface ?? t.background).text_color(t.foreground)
      .track_focus(this.handle)
      .on_key_down((e, cx) => this.onKey(e, cx))
      .on_size_change((px, cx) => {
        const size = L.unzoomed(px, herdr.settings?.()?.zoom);
        if (Math.abs(size.width - this.width) <= 1) return;
        this.width = size.width;
        cx.notify();
      })
      .when(!this.focusMode,el => el.child(this.header(t)))
      .when(!!this.err, (el) => el.child(this.banner(t, "err", this.err.text, this.err.fix)))
      .when(!!this.err && !!this.doc.problems, (el) => el.child(this.doctorView(t)))
      .when(!!this.firstCueFor && this.firstCueFor === this.snap?.ensemble?.id, el => el.child(this.firstCueHint(t)))
      .when(!!this.notice, (el) => el.child(this.banner(t, "notice", this.notice, "", () => { this.notice = null; })))
      .child(body);
  }

  render() {
    if (this.answerPosts !== this.posts) {
      this.answerPosts = this.posts;
      this.answers = new Map();
      for (const p of this.posts) if (p.answers) this.answers.set(p.answers, p.choice);
    }
    const tokens = theme();
    const attention = L.attentionColor(tokens);
    const t = { ...tokens, attention };
    if (this.full) return this.fullView(t);
    const s = this.snap;
    // Only an inspector drawn in this frame may ask for a peek; anything else stops the poll.
    this.peekWant = new Set();
    this.previewing = false;
    this.ticking = false;
    let body = this.pageView(t);
    if (body) this.rendered = { needs: [], ensemble: [] };
    else if (!s && !this.err) body = div().p(14).text_size(12.5).text_color(t.dim).child("Reading the ensemble…");
    else if (!s) body = div().p(14).text_size(12.5).text_color(t.dim).child("The panel will fill in once baton answers.");
    else if (!s.ensemble && this.err) body = div().p(14).text_size(12.5).text_color(t.dim).child("The ensemble shows here again once baton answers.");
    else if (!s.ensemble) body = this.emptyView(t);
    else if (this.focusMode) body = this.focusView(t);
    else {
      body = v_flex().flex_1().min_h(0)
        .child(this.needsView(t, true))
        .child(this.ensembleView(t, true))
        .child(this.latestCues(t))
        .child(this.composerView(t));
    }
    // Menu, Settings and keys work before baton answers, so a wrong hub or baton path can be fixed.
    return v_flex().id("maestro-root").relative().size_full().bg(t.surface ?? t.background).text_color(t.foreground)
      .track_focus(this.handle)
      .on_key_down((e, cx) => this.onKey(e, cx))
      .on_size_change((px, cx) => {
        const size = L.unzoomed(px, herdr.settings?.()?.zoom);
        if (Math.abs(size.width - this.width) <= 1) return;
        this.width = size.width;
        cx.notify();
      })
      .when(!this.focusMode,el => el.child(this.header(t)))
      .when(!!this.err, (el) => el.child(this.banner(t, "err", this.err.text, this.err.fix)))
      .when(!!this.err && !!this.doc.problems, (el) => el.child(this.doctorView(t)))
      .when(!!this.firstCueFor && this.firstCueFor === this.snap?.ensemble?.id, el => el.child(this.firstCueHint(t)))
      .when(!!this.notice, (el) => el.child(this.banner(t, "notice", this.notice, "", () => { this.notice = null; })))
      .child(body);
  }
}
