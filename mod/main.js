// Maestro panel: what needs you first, then the ensemble, the board and the selected player.
// It only reads `baton snapshot --json`, sleeps in `baton wait`, and runs baton for every action.
// The same mod is the full view when a tab opens it with props {view: "full", hub, ensemble}.

import { View, div, PathBuilder } from "gpui-kit";
import { v_flex, h_flex, InputState, Input, ScrollHandle, VirtualListScrollHandle, v_virtual_list, Scrollbar } from "gpui-base";
import { exec, appHome, checking, run, theme, panes, terminalRows, props as hostProps, nextCommand, window as appWindow } from "herdr";
import * as herdr from "herdr";
import * as L from "./logic.js";

const MOD = "maestro";
const AGENTS = ["claude", "codex", "agy", "pi"];
const MODES = ["shared", "worktree", "readonly"];
const MODE_LABEL = { shared: "Shared checkout", worktree: "Own worktree", readonly: "Read-only" };
const ROW = 26;
const CUE_H = 46;
const CARD_H = 130; // name, role, status, task, leases and queued cues, one line each // one Cues-tab row: a header line and one line of text
const KEYS = [
  ["1 … 4", "answer the selected ask, Focus ask or hovered strip"],
  ["f", "focus on Needs you"],
  ["s, 1/2/3", "snooze for 15m, 1h or 1d"],
  ["/", "write a cue"],
  ["j / k", "move through Needs you and the players"],
  ["Enter", "open the selected item's terminal, or do its action"],
  ["r", "reply to the selected cue's author"],
  ["Esc", "leave the composer, close a drawer"],
  ["?", "show or hide these keys"],
];
const FULL_KEYS = [["1 … 6", "Overview, Cues, Players, Tasks, Leases, Stage"], ["Enter", "with nothing selected: the Needs you strip's action"]];

export default class MaestroPanel extends View {
  init(_props, cx) {
    this.full = hostProps()?.view === "full";
    this.tab = "overview";
    this.cueView = "all"; // all | me | unanswered | tasks | p:NAME
    this.older = 0; // how many cues "Load older" last asked the log for
    this.loadingOlder = false;
    this.shownCues = [];
    this.cueRows = [];
    this.stripOpen = false;
    this.stripHeld = null; // the strip's item while the pointer is on it
    this.seen = null; // the last view of this ensemble, for "since your last view"
    this.wasShown = false;
    this.targetAt = Date.now(); // only "Open full view" requests newer than this copy apply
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
    this.sel = null; // {kind: "need" | "player" | "post", key}
    this.filter = "all";
    this.openNotices = new Set();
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
    this.boardScroll = ScrollHandle.new();
    this.ensembleScroll = ScrollHandle.new();
    this.needsScroll = ScrollHandle.new();
    this.cueScroll = VirtualListScrollHandle.new();

    this.peeks = new Map();
    this.peekWant = new Set();
    this.focusIn = this.input("Enter to send", cx => this.submitFocus(cx));
    this.replyFields = new Map();
    this.replyIn = null;
    this.composer = this.input("message, / to focus", (cx) => this.send(cx));
    this.composer.on("change", (_e, cx) => {
      if (!this.recipient && L.splitRecipient(this.composer.value())[0]) this.setDraft(this.composer.value());
      cx.notify();
    });
    this.titleIn = this.input("Title, e.g. Checkout revamp", (cx) => this.startEnsemble(cx));
    this.goalIn = this.input("Goal: what the ensemble should get done", (cx) => this.startEnsemble(cx));
    this.repoIn = this.input("Repository: a folder on that machine, e.g. ~/src/shop", (cx) => this.startEnsemble(cx));
    this.roleIn = this.input("Role, e.g. engineer", (cx) => this.addPlayer(cx));
    this.roleIn.on("change", (_e, cx) => cx.notify());
    this.nameIn = this.input("Name (suggested from the role)", (cx) => this.addPlayer(cx));
    this.taskIn = this.input("Task title", (cx) => this.assignTask(cx));
    this.newTaskIn = this.input("New task title, Enter to add", (cx) => this.addTask(cx));
    this.giveFor = null; // the task whose Give to… chips are open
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
    this.countsSeen = null; // arrow and queued counts at the last look, for the pops
    this.pops = new Map(); // count key -> {phase, run}
    this.popRun = 0;
    this.confirmBreak = null; // the lease glob a Break waits to confirm
    this.batonIn = this.input("Path to baton", (cx) => this.saveSettings(cx));

    this.announced = {}; // ensemble id → highest post-to-you seq already announced
    this.notified = new Set();
    this.badge = null;
    if (checking()) return;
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
    cx.timer.every(1000, (cx) => {
      if (this.full && this.fullTick(cx)) return;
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

  fullShown() {
    try {
      return L.tabShown(L.fullTab(panes(), MOD), herdr.spaces?.(), appWindow()?.visible);
    } catch {
      return false;
    }
  }

  // The full view counts as shown only while its own tab is in front (only one is opened).
  shown() {
    return this.full ? this.fullShown() : appWindow()?.visible !== false;
  }

  // Once a second: follow "Open full view" from the sidebar, and start a visit when the tab comes back.
  // Returns true when there is nothing to draw.
  fullTick(cx) {
    const want = herdr.shared?.("maestro.target");
    if (want && want.at > this.targetAt) {
      this.targetAt = want.at;
      this.hubChoice = want.hub ?? "";
      const hub = L.pickHub(this.hubChoice, herdr.spaces?.());
      if (hub !== this.hub) this.useHub(hub, cx);
      this.ensembleId = want.ensemble ?? null;
      cx.spawn(async (cx) => this.refresh(cx));
    }
    const shown = this.fullShown();
    if (shown && !this.wasShown) {
      this.seen = null; // a new visit: compare with the view saved when it was last shown
      cx.spawn(async (cx) => this.refresh(cx));
    }
    this.wasShown = shown;
    return !shown;
  }

  // Opens the full view on what this panel shows, or brings the open one to it.
  openFull() {
    const target = { hub: this.hub ?? "", ensemble: this.shownEnsemble, at: Date.now() };
    try {
      const tab = L.fullTab(panes(), MOD);
      if (tab) {
        herdr.setShared?.("maestro.target", target);
        run("tab.select", { id: tab });
      } else {
        run("tab.new", { mod: MOD, name: "Maestro", props: { view: "full", hub: target.hub, ensemble: target.ensemble } });
      }
    } catch (e) {
      this.notice = `Could not open the full view: ${e?.message ?? e}`;
    }
  }

  // The view to compare with is read once per visit; while shown, every snapshot becomes the last view.
  remember(next) {
    const id = next.ensemble?.id;
    if (!this.full || !id) return;
    const key = L.viewKey(this.hub, id);
    if (!this.seen || this.seen.ensemble !== id) {
      let v = null;
      try { v = JSON.parse(localStorage.getItem(key) ?? "null"); } catch {}
      this.seen = { ensemble: id, view: v };
    }
    if (this.fullShown()) localStorage.setItem(key, JSON.stringify(L.viewOf(next)));
  }

  input(placeholder, submit) {
    const s = InputState.new({ placeholder });
    s.on("focus", (_e, cx) => { this.typing++; cx.notify(); });
    s.on("blur", (_e, cx) => { this.typing = Math.max(0, this.typing - 1); cx.notify(); });
    s.on("submit", (_e, cx) => submit(cx));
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
    if (!err) this.apply(next);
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

  apply(next) {
    const id = next.ensemble?.id ?? null;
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
      this.openNotices.clear();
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
    this.remember(next);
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

  atBottom() {
    const s = this.full ? this.cueScroll : this.boardScroll;
    const c = s.content_size(), v = s.viewport_size(), o = s.offset();
    return c.height <= v.height + 1 || o.y + v.height >= c.height - 4;
  }

  // Runs baton commands one after another, then snapshots at once.
  // `failed(r)` may handle a failure itself and return true to skip the notice.
  act(cmds, cx, after, failed) {
    if (this.busy) {
      this.notice = "Still running the last action; try again in a moment.";
      return cx.notify();
    }
    this.busy = true;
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
    if (this.full && this.tab !== "cues" && this.tab !== "players") this.showTab("cues");
    const draft = this.draft();
    this.setDraft(keep ? L.addressTo(draft, name) : L.prefill(draft, name));
    this.composer.focus();
    cx?.notify();
  }

  send(cx) {
    const text = this.draft().trim();
    if (!text) return;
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
        this.assignTo(n.player); // this baton cannot hand over a task yet: write one instead
        return true;
      });
    } else if (a.act === "assign") this.assignTo(n.player);
    else if (a.act === "revive") this.act([this.ensembleArgs(["revive"], ["--", n.player])], cx);
    cx.notify();
  }

  // Nothing open to give: the task field, not the composer, so what you type becomes a task.
  assignTo(name) {
    this.select({ kind: "player", key: name });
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

  startEnsemble(cx) {
    const title = this.titleIn.value().trim();
    const goal = this.goalIn.value().trim();
    const repo = this.repoIn.value().trim();
    const missing = !title ? [this.titleIn, "Give the ensemble a title first."]
      : !repo ? [this.repoIn, "Name the repository the players work in."]
      : this.form.conductor !== "me" && !goal ? [this.goalIn, "An agent conductor needs a goal: its first cue carries it."] : null;
    if (missing) {
      this.notice = missing[1];
      missing[0].focus();
      return cx.notify();
    }
    const [init, ...rest] = L.startCommands({ title, goal, repo, ...this.form });
    // A new ensemble is not the only open one, so later commands name it.
    let made = null;
    const cmds = [init, ...rest.map((args) => (out) => {
      made = made ?? L.ensembleFromInit(out);
      return made ? [args[0], "--ensemble", made, ...args.slice(1)] : args;
    })];
    this.act(cmds, cx, (out) => {
      this.ensembleId = made ?? L.ensembleFromInit(out) ?? this.ensembleId;
      this.titleIn.set_value("");
      this.goalIn.set_value("");
      this.drawer = null;
      this.handle.focus();
    });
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
    this.act([L.taskAddArgs(this.shownEnsemble, "", title)], cx, () => this.newTaskIn.set_value(""));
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
    if (this.full && this.tab === "cues") return this.shownCues.map((p) => ({ kind: "post", key: p.seq }));
    const needs = this.rendered.needs.filter((r) => r.item).map((r) => ({ kind: "need", key: r.key }));
    const ensemble = this.rendered.ensemble.filter((r) => r.item).map((r) => ({ kind: "player", key: r.key }));
    return [...needs, ...ensemble];
  }

  move(by) {
    const list = this.navList();
    if (!list.length) return;
    const at = list.findIndex((x) => x.kind === this.sel?.kind && x.key === this.sel?.key);
    const next = list[at < 0 ? (by > 0 ? 0 : list.length - 1) : Math.max(0, Math.min(list.length - 1, at + by))];
    this.select(next);
    if (next.kind === "post") return this.cueScroll.scroll_to_item(this.cueRows.findIndex(r => r.p.seq === next.key), "center");
    const rows = this.rendered[next.kind === "need" ? "needs" : "ensemble"];
    const i = rows.findIndex((r) => r.key === next.key);
    (next.kind === "need" ? this.needsScroll : this.ensembleScroll).scroll_to_item(i);
  }

  selectedNeed() {
    return this.sel?.kind === "need" ? this.rendered.needs.find((r) => r.key === this.sel.key)?.item : null;
  }

  onKey(e, cx) {
    // Keys typed into a field reach this handler too; only Escape is ours then.
    if (!this.handle.is_focused()) {
      if (e.key === "escape") {
        if (this.focusMode) this.focusAction("cancel", cx);
        for (const s of [this.focusIn, this.replyIn, this.composer, this.titleIn, this.goalIn, this.roleIn, this.nameIn, this.taskIn, this.newTaskIn, this.batonIn]) s?.blur();
        this.handle.focus();
        cx.stop_propagation();
        cx.notify();
      }
      return;
    }
    if (e.modifiers?.control || e.modifiers?.platform || e.modifiers?.alt) return;
    const k = e.key;
    if (!this.focusMode && (k === "s" || this.snoozeMenu)) {
      const n = this.snoozeMenu ? this.snap.needs_you.find(n => this.snoozeOpen(n))
        : this.selectedNeed() ?? L.needsHead(this.snap?.needs_you,this.stripHeld);
      if (this.snoozeKey(n,k,cx)) return cx.stop_propagation();
    }
    if (this.focusMode) this.focusAction(k, cx);
    else if (k === "t" && !this.full && this.snap?.ensemble) this.toggleTasks(cx);
    else if (k === "f" && this.snap?.needs_you.length) this.openFocus(cx);
    else if (e.key_char === "?") this.drawer = this.drawer === "help" ? null : "help";
    else if (this.answer(this.askTarget(), k, cx)) return cx.stop_propagation();
    else if (this.full && L.tabForKey(k)) this.showTab(L.tabForKey(k));
    else if (k === "/") { if (this.full && this.tab !== "cues") this.showTab("cues"); this.composer.focus(); }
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
      else this.sel = null;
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

  chips(t, id, values, current, pick, label = (v) => v) {
    return h_flex().gap(4).flex_wrap().children(values.map((v) =>
      this.btn(t, `${id}-${v}`, label(v), (cx) => { pick(v, cx); cx.notify(); }, { on: v === current, always: true })));
  }

  field(t, state, focused) {
    return Input.new(state).w_full().h(28).px(8).rounded(6).border(1).border_color(focused ? t.accent : t.input ?? t.border)
      .bg(t.background).text_size(12.5).text_color(t.foreground);
  }

  mark(t, status, size = 12.5) {
    const s = L.statusOf(status);
    let el = div().w(14).flex_none().text_size(size).font_semibold().text_color(t[s.color] ?? t.dim).child(s.symbol);
    if (status === "working") el = el.frames(L.SPINNER, 180);
    if (status === "blocked") el = el.loop("opacity", { from: 0.35, to: 1, period: 1100 });
    if (status === "starting") el = el.loop("opacity", { from: 0.3, to: 0.9, period: 1600 });
    return el;
  }

  section(t, id, title, extra) {
    return h_flex().id(id).px(16).pt(10).pb(6).gap(6).items_center()
      .child(div().text_size(11).font_semibold().text_color(t.dim).child(title))
      .child(div().flex_1())
      .when(!!extra, (el) => el.child(extra));
  }

  bar(t, groups) {
    const total = groups.reduce((count, g) => count + g.count, 0);
    return h_flex().w_full().h(5).rounded(3).overflow_hidden().bg(t.border)
      .children(groups.filter(g => g.count).map(g =>
        div().h_full().w(`${100 * g.count / total}%`).bg(t[g.color] ?? t.dim)));
  }

  busyStatus(t) {
    return div().id("action-busy").flex_none().text_size(12).text_color(t.muted)
      .tooltip("Running action…").accessibility_label("Running action")
      .frames(L.SPINNER,180).child("◐");
  }

  header(t) {
    const s = this.snap, drawer = this.drawer;
    const ensemble = s?.ensemble;
    const conductor = ensemble ? (ensemble.conductor === s.me ? "you conduct" : `${ensemble.conductor} conducts`) : "";
    const many = (s?.ensembles?.length ?? 0) > 1;
    if (this.full && ensemble) return h_flex().id("hdr").px(24).pt(14).pb(4).gap(12).items_center().flex_none()
      .child(div().text_size(17).font_semibold().child(ensemble.title))
      .when(many,el => el.child(this.btn(t,"ensemble-switcher",`▾ ${s.ensembles.length}`,cx => {
        this.drawer = drawer === "ensembles" ? null : "ensembles"; this.handle.focus(); cx.notify();
      },{always:true})))
      .child(div().text_size(13).text_color(t.muted).child(`${conductor} · started ${L.ago(ensemble.created)} ago`))
      .child(div().flex_1()).when(this.busy,el => el.child(this.busyStatus(t)))
      .child(div().px(10).py(4).rounded(12).bg(t.raised).text_size(12).text_color(t.muted).child(`on ${this.hub ?? "this computer"}`))
      .child(this.btn(t,"hdr-menu","⋯",cx => { this.drawer = drawer === "menu" ? null : "menu"; this.handle.focus(); cx.notify(); },{tip:"More",always:true,h:30}));
    const top = h_flex().id("hdr").px(10).h(34).gap(6).items_center().border_b(1).border_color(t.border).flex_none()
      .child(h_flex().id("hdr-title").min_w(0).gap(4).items_center()
        .when(many, (el) => el.cursor_pointer().hover((st) => st.text_color(t.accent))
          .on_click((_e, cx) => { this.drawer = drawer === "ensembles" ? null : "ensembles"; this.handle.focus(); cx.notify(); }))
        .child(div().truncate().text_size(13).font_semibold().text_color(t.foreground).child(ensemble?.title ?? "Maestro"))
        .when(many, (el) => el.child(div().text_size(11).text_color(t.dim).child(`▾ ${s.ensembles.length}`))))
      .when(this.full && !!conductor, (el) => el.child(div().flex_none().text_size(12).text_color(t.muted).child(`· ${conductor}`)))
      .child(div().flex_1()).when(this.busy && (!ensemble || this.full || this.focusMode),el => el.child(this.busyStatus(t)))
      .when(this.full, (el) => el.child(div().flex_none().text_size(11.5).text_color(t.dim).child(`on ${this.hub ?? "this computer"}`)))
      .when(!this.full && !!ensemble, (el) => el.child(this.btn(t, "hdr-full", "⤢", () => this.openFull(), { tip: "Open full view", always: true })))
      .child(this.btn(t, "hdr-menu", "⋯", (cx) => { this.drawer = drawer === "menu" ? null : "menu"; this.handle.focus(); cx.notify(); }, { tip: "Menu", always: true }));
    if (this.full || !ensemble || this.focusMode) return top;
    const groups = L.health(s.players,s.needs_you);
    const done = s.tasks.filter(k => k.state === "done").length;
    const icons = btn => btn.w(32).h(32).px(0).rounded(8).justify_center();
    const title = h_flex().gap(6).min_w(0).items_center()
      .child(div().truncate().text_size(15).font_semibold().child(ensemble.title))
      .when(many,el => el.child(div().id("ensemble-switcher").cursor_pointer().text_size(11).text_color(t.muted).child(`▾ ${s.ensembles.length}`)
        .on_click((_e,cx) => { this.drawer = drawer === "ensembles" ? null : "ensembles"; this.handle.focus(); cx.notify(); })));
    return v_flex().id("sidebar-header").flex_none().px(16).pt(14).pb(12).gap(10).border_b(1).border_color(t.border)
      .child(h_flex().gap(8).items_center()
        .child(v_flex().flex_1().min_w(0).gap(2).child(title)
          .child(div().truncate().text_size(12).text_color(t.muted).child(`${conductor} · ${s.players.length} players · on ${this.hub ?? "this computer"}`)))
        .when(this.busy,el => el.child(this.busyStatus(t)))
        .child(icons(this.btn(t,"hdr-full","⤢",() => this.openFull(),{tip:"Open full view",always:true})))
        .child(icons(this.btn(t,"hdr-menu","⋯",cx => { this.drawer = drawer === "menu" ? null : "menu"; this.handle.focus(); cx.notify(); },{tip:"More",always:true}))))
      .child(h_flex().h(6).gap(2).rounded(3).overflow_hidden().children(groups.filter(g => g.count).map(g =>
        div().w(`${100*g.count/s.players.length}%`).h_full().bg(t[g.color] ?? t.dim))))
      .child(h_flex().gap(10).flex_wrap().items_center().text_size(12)
        .children(groups.map(g => h_flex().gap(4).items_center()
          .child(div().font_semibold().text_color(L.readable(t[g.color] ?? t.muted,t.surface ?? t.background,t.foreground)).child(`${g.symbol} ${g.labelCount}`))
          .child(div().text_color(t.muted).child(g.word))))
        .child(div().flex_1())
        .child(div().text_color(t.muted).child(`tasks ${done}/${s.tasks.length}`)));
  }

  // What baton doctor found while the panel cannot read the ensemble: each failing check and its fix.
  doctorView(t) {
    return v_flex().id("doctor").px(10).py(5).gap(3).bg(t.raised).border_b(1).border_color(t.border).flex_none()
      .child(div().text_size(10.5).font_semibold().text_color(t.dim).child("BATON DOCTOR"))
      .child(v_flex().id("doctor-list").max_h(ROW * 6).overflow_y_scrollbar().gap(3)
      .children(this.doc.problems.map((c, i) => v_flex().id(`doc-${i}`).gap(1)
        .child(h_flex().gap(6).items_center()
          .child(div().w(10).flex_none().text_size(12).text_color(c.state === "fail" ? t.blocked : t.muted).child(c.state === "fail" ? "✕" : "!"))
          .child(div().flex_1().min_w(0).text_size(12).text_color(t.foreground).child(c.detail ? `${c.name}: ${c.detail}` : c.name)))
        .when(!!c.fix, (el) => el.child(div().ml(16).text_size(11).font_family("JetBrains Mono").text_color(t.muted).child(c.fix))))));
  }

  banner(t, id, text, fix, onClose) {
    return v_flex().id(id).px(10).py(5).gap(3).bg(t.raised).border_b(1).border_color(t.blocked).flex_none()
      .child(h_flex().gap(6).items_center()
        .child(div().text_color(t.blocked).font_semibold().text_size(12.5).child("!"))
        .child(div().flex_1().min_w(0).text_size(12).text_color(t.foreground).child(text))
        .when(!!onClose, (el) => el.child(div().id(`${id}-x`).px(4).cursor_pointer().text_color(t.dim).child("✕")
          .on_click((_e, cx) => { onClose(); cx.notify(); }))))
      .when(!!fix, (el) => el.child(div().ml(14).text_size(11.5).text_color(t.muted).child(fix)));
  }


  menuSurface(t,id) {
    return v_flex().id(id).p(4).rounded(8).border(1).border_color(t.border).bg(t.popover ?? t.raised).flex_none()
      .on_mouse_down_out((_e,cx) => {
        this.drawer = null; this.needMenu = null; this.snoozeMenu = null; this.giveFor = null; cx.notify();
      });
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

  drawerView(t) {
    const d = this.drawer;
    const box = (id, ...kids) => v_flex().id(id).px(10).py(8).gap(6).bg(t.raised).border_b(1).border_color(t.border).flex_none().children(kids);
    if (d === "menu") {
      const entry = (id,icon,label,hint,fn,danger = false) => this.menuItem(t,id,icon,label,hint,cx => {
        this.drawer = null; fn(cx);
      },danger);
      return this.menuSurface(t,"dr-menu")
        .when(!this.full,el => el.child(entry("mi-full","⤢","Open full view","",() => this.openFull())))
        .child(entry("mi-start","+","Start an ensemble","",() => { this.drawer = "start"; }))
        .child(this.menuDivider(t))
        .child(entry("mi-settings","⚙","Settings","",() => { this.batonIn.set_value(localStorage.getItem(this.batonKey()) ?? ""); this.drawer = "settings"; }))
        .child(entry("mi-help","?","Keyboard shortcuts","?",() => { this.drawer = "help"; }))
        .child(entry("mi-refresh","↻","Refresh now","",cx => cx.spawn(async cx => this.refresh(cx))))
        .when(!!this.snap?.ensemble,el => el.child(this.menuDivider(t)).child(entry("mi-close","×","Close ensemble…","",() => {
          this.closing = {id:this.snap.ensemble.id,title:this.snap.ensemble.title}; this.drawer = "close";
        },true)));
    }
    if (d === "close" && this.closing) {
      const c = this.closing;
      return box("dr-close",
        div().text_size(12.5).font_semibold().text_color(t.foreground).child(`Close ${c.title}?`),
        div().text_size(12).text_color(t.muted).child("This stops its courier. Players keep running until you stop them, and baton lists the worktrees to remove once their work is saved."),
        h_flex().gap(6)
          .child(this.btn(t, "close-go", "Close ensemble", (cx) => this.act([L.withEnsemble(["close"], c.id, ["--cleanup"])], cx, (out) => {
            this.closed = { title: c.title, text: L.clean(out).trim() };
            this.drawer = "closed";
            this.closing = null;
            if (this.ensembleId === c.id || this.snap?.ensemble?.id === c.id) this.ensembleId = null;
          }), { solid: true }))
          .child(this.btn(t, "close-cancel", "Cancel", (cx) => { this.drawer = null; this.closing = null; cx.notify(); }, { always: true })));
    }
    if (d === "closed" && this.closed) {
      return box("dr-closed",
        div().text_size(12.5).font_semibold().text_color(t.foreground).child(`${this.closed.title} is closed`),
        div().p(6).rounded(5).bg(t.background).border(1).border_color(t.border).font_family("JetBrains Mono")
          .text_size(11).line_height("15px").text_color(t.foreground).child(this.closed.text),
        h_flex().child(this.btn(t, "closed-ok", "Done", (cx) => { this.drawer = null; this.closed = null; cx.notify(); }, { always: true })));
    }
    if (d === "ensembles") {
      return this.menuSurface(t,"dr-ensembles").children(this.snap.ensembles.map(c =>
        this.menuItem(t,`cr-${c.id}`,c.id === this.snap.ensemble?.id ? "●" : "○",c.title,"",cx => {
          this.drawer = null; this.ensembleId = c.id; cx.spawn(async cx => this.refresh(cx));
        })));
    }
    if (d === "help") {
      return box("dr-help", ...(this.full ? [...FULL_KEYS, ...KEYS] : [["t", "show or hide tasks"], ...KEYS]).map(([k, what]) => h_flex().gap(8)
        .child(div().w(this.full ? 64 : 52).flex_none().text_size(12).font_semibold().text_color(t.foreground).child(k))
        .child(div().flex_1().text_size(12).text_color(t.muted).child(what))));
    }
    if (d === "settings") {
      const hubs = L.hubChoices(herdr.machines?.() ?? [], this.hubChoice);
      const key = (c) => c ?? "*";
      const where = this.hub ?? "this computer";
      return box("dr-settings",
        div().text_size(12.5).font_semibold().text_color(t.foreground).child("Machine: where the ensembles this panel shows run"),
        this.chips(t, "hub", hubs.map((h) => key(h.choice)), key(this.hubChoice), (v, cx) => this.chooseHub(v === "*" ? null : v, cx),
          (v) => { const h = hubs.find((x) => key(x.choice) === v); return h.offline ? `${h.label} (offline)` : h.label; }),
        div().text_size(12).text_color(t.muted).child(`baton on ${where}: ${this.batonPath ?? "not found"}`),
        this.field(t, this.batonIn, false),
        div().text_size(11.5).text_color(t.dim).child(this.hub ? `Empty: baton on ${this.hub}'s PATH, then ~/.local/bin/baton there.` : `Empty: mods/${MOD}/bin/baton, then PATH.`),
        div().text_size(12.5).font_semibold().text_color(t.foreground).child("Motion on the stage"),
        this.chips(t, "motion", L.MOTIONS, this.motion, (v) => { this.motion = v; localStorage.setItem("maestro.motion", v); },
          (v) => ({ full: "Full", reduced: "Reduced: no pulses or flying cues", off: "Off" })[v]),
        h_flex().gap(6).child(this.btn(t, "set-save", "Save", (cx) => this.saveSettings(cx), { solid: true, always: true }))
          .child(this.btn(t, "set-cancel", "Cancel", (cx) => { this.drawer = null; cx.notify(); }, { always: true })));
    }
    if (d === "add") return this.addView(t, box);
    if (d === "start") return box("dr-start", this.startForm(t));
    return null;
  }

  addView(t, box) {
    const taken = this.snap.players.map((m) => m.name);
    const role = this.roleIn.value().trim() || "engineer";
    return box("dr-add",
      div().text_size(12.5).font_semibold().text_color(t.foreground).child("Add player"),
      this.chips(t, "add-agent", AGENTS, this.form.addAgent, (v) => { this.form.addAgent = v; }),
      this.field(t, this.roleIn, false),
      this.field(t, this.nameIn, false),
      div().text_size(11.5).text_color(t.dim).child(`Name if left empty: ${L.suggestName(role, taken)}`),
      this.chips(t, "add-mode", MODES, this.form.mode, (v) => { this.form.mode = v; }, (v) => MODE_LABEL[v]),
      ...(this.snap.ensemble?.repo ? [div().text_size(11.5).text_color(t.dim).child(`Starts in ${this.snap.ensemble.repo}`)] : []),
      h_flex().gap(6).child(this.btn(t, "add-go", "Add and start", (cx) => this.addPlayer(cx), { solid: true }))
        .child(this.btn(t, "add-cancel", "Cancel", (cx) => { this.drawer = null; cx.notify(); }, { always: true })));
  }

  startForm(t) {
    const f = this.form;
    return v_flex().gap(8)
      .child(div().text_size(12).text_color(t.muted).child(`Machine: ${this.hub ?? "this computer"} (change it in ⋯ → Settings)`))
      .child(this.field(t, this.repoIn, false))
      .child(this.field(t, this.titleIn, false))
      .child(this.field(t, this.goalIn, false))
      .child(div().text_size(11.5).text_color(t.muted)
        .child(f.conductor === "me" ? "Goal is optional when you conduct." : "Goal is required: the conductor's first cue carries it. It adds the players it needs."))
      .child(h_flex().gap(8).items_center().child(div().w(64).text_size(12).text_color(t.muted).child("Conductor"))
        .child(this.chips(t, "conductor", ["me", "agent"], f.conductor, (v) => { f.conductor = v; }, (v) => (v === "me" ? "You" : "An agent"))))
      .when(f.conductor !== "me", (el) => el.child(h_flex().gap(8).items_center().child(div().w(64).text_size(12).text_color(t.muted).child("Agent"))
        .child(this.chips(t, "agent", AGENTS, f.agent, (v) => { f.agent = v; }))))
      .child(h_flex().child(this.btn(t, "start-go", "Start an ensemble", (cx) => this.startEnsemble(cx), { solid: true, h: 26 })));
  }

  emptyView(t) {
    const s = this.snap;
    return v_flex().id("empty").flex_1().min_h(0).max_w(560).p(14).gap(10).overflow_y_scrollbar()
      .child(div().text_size(15).font_semibold().text_color(t.foreground).child("No ensemble yet"))
      .child(div().text_size(12.5).line_height("18px").text_color(t.muted)
        .child("An ensemble is a few coding agents on one board. They cue each other with @name, and this panel tells you when one needs you. You can conduct it, or let an agent conduct."))
      .when(s.ensembles.length > 0, (el) => el.child(v_flex().gap(4)
        .child(div().text_size(10.5).font_semibold().text_color(t.dim).child("OPEN ENSEMBLES"))
        .children(s.ensembles.map((c) => this.btn(t, `open-${c.id}`, c.title, (cx) => { this.ensembleId = c.id; cx.spawn(async (cx) => this.refresh(cx)); })))))
      .child(this.startForm(t));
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
      // A "name+" key is a player's action strip, drawn only under the selected player when narrow.
      const strip = (k) => k.endsWith("+") && this.sel?.kind === "player" && this.sel.key === k.slice(0, -1) && this.width < L.NARROW;
      const keep = L.pruneHovered(this.hovered[kind], this.order[kind].filter(Boolean), strip);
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
    const open = this.snoozeOpen(n);
    return this.btn(t,"snooze-"+where+n.key,"Snooze ▾",cx => {
      this.handle.focus();
      this.snoozeMenu = open ? null : {key:n.key,since_ms:n.since_ms};
      cx.notify();
    }, {on:open,h:21,size:11,tip:"Snooze  s"});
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
    this.stripHeld = null;
    this.snoozeMenu = null;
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
    } else if ((error && key === "x") || ((error || f.n.type === "stalled") && key === "g" && task)) {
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
        .child(h_flex().gap(4).children(items.map((_,j) => div().w(22).h(5).rounded(3).bg(i === j ? t.amber : t.border)))))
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
        .children(open.length ? open.map(k => div().child(title(k))) : [div().child("No open tasks")])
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
        button("g","Give to…  g");
        if (task && f.edit === "g") right.child(this.giveChoices(t,task));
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
        if (task) button("g",`Give #${task.id} to another  g`);
        if (task && f.edit === "g") right.child(this.giveChoices(t,task));
        button("x","Remove  x");
        if (f.edit === "x" && m) {
          right.child(div().child(L.removeNote(m)));
          button("remove","Confirm removal"); button("cancel","Cancel");
        }
      }
    }
    if (!f.resolved && L.canSnooze(n)) {
      right.child(this.snoozeButton(t,n,"focus").w_full().h(42).px(14).rounded(8).text_size(13));
      if (this.snoozeOpen(n)) right.child(this.snoozeTimes(t,n));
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
    const focus = needs.length ? div().id("focus-needs").text_size(12).text_color(t.accent).cursor_pointer()
      .role("button").child("Focus ▸ F").on_click((_e,cx) => this.openFocus(cx)) : null;
    return v_flex().when(this.full, el => el.flex_none()).min_h(0)
      .child(this.section({...t,dim:L.readable(t.amber,t.surface ?? t.background,t.foreground)},"sec-needs",`NEEDS YOU · ${needs.length}`,focus).px(16).py(10)
        .text_color(L.readable(t.amber,t.surface ?? t.background,t.foreground)))
      .child(needs.length || rows.length ? list : div().px(16).pb(8).text_size(12).text_color(t.dim).child("Nothing needs you right now."))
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
    const bg = blocked ? L.tint(t.surface ?? t.background,t.amber,.09) : t.surface ?? t.background;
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
    const more = this.btn(t,`need-more-${r.key}`,"⋯",cx => {
      this.needMenu = menuOpen ? null : r.key;
      this.snoozeMenu = this.needMenu && L.canSnooze(n) ? {key:n.key,since_ms:n.since_ms} : null;
      this.select({kind:"need",key:r.key});
      this.handle.focus();
      cx.notify();
    },{h:22,size:12,tip:`More actions for ${name}`,always:true});
    const head = h_flex().gap(7).items_center()
      .child(this.needMark({...t,amber:L.readable(t.amber,bg,t.foreground),accent:L.readable(t.accent,bg,t.foreground)},n))
      .child(div().flex_none().text_size(13).font_semibold().child(name))
      .child(div().flex_1().min_w(0).truncate().tooltip(reason).text_size(12).text_color(ink).child(reason))
      .when(!compact && !!L.needWait(n),el => el.child(div().flex_none().text_size(11).text_color(L.waitColor(n,t,bg)).child(L.needWait(n))))
      .when(compact,el => el.child(action)).child(more);
    row.on_mouse_down("left",(_e,cx) => { this.select({kind:"need",key:r.key}); cx.notify(); })
      .bg(bg).text_color(t.foreground).border(post ? 1.5 : 1).border_color(post || sel ? t.accent : blocked ? L.tint(bg,t.amber,.4) : t.border).child(head)
      .when(blocked,el => el.child(this.promptBox(t,m,n.msg))
        .child(h_flex().gap(8).items_center().child(div().flex_1().min_w(0).truncate().text_size(12).text_color(ink).child(L.needTask(m,this.snap.tasks))).child(action)))
      .when(post,el => el.child(div().text_size(13).line_height("19px").child(L.stripMentions(n.text)))
        .when(!!n.options,el => el.child(this.options(t,n,"card")))
        .child(h_flex().id(`reply-${n.seq}`).h(34).px(8).gap(6).items_center().rounded(7).border(1).border_color(L.tint(bg,t.accent,.35)).bg(L.tint(bg,t.accent,.04))
          .child(div().text_size(12).text_color(L.readable(t.accent,bg,t.foreground)).font_family("JetBrains Mono").child(`@${n.from}`))
          .child(Input.new(this.replyFields.get(n.seq)).flex_1().min_w(0).text_size(13).text_color(t.foreground))
          .child(div().id(`reply-send-${n.seq}`).cursor_pointer().text_size(11).text_color(ink).child("send ⏎")
            .on_click((_e,cx) => this.sendReply(cx,n,this.replyState(n))))));
    if (this.needMenu === r.key || this.snoozeOpen(n)) {
      const menu = this.menuSurface(t,`need-menu-${r.key}`).w_full();
      if (L.canSnooze(n)) menu.children(this.snoozeItems(t,n)).child(this.menuDivider(t));
      menu.child(this.menuItem(t,`need-message-${r.key}`,"@",`Message ${name}`,"r",cx => {
        this.needMenu = null; this.snoozeMenu = null; this.compose(name,cx);
      }));
      if (n.type === "stalled") menu.child(this.menuItem(t,`card-give-${n.task}`,"→","Give to…","",cx => {
        this.needMenu = null; this.snoozeMenu = null; this.giveFor = n.task;
      }));
      row.child(menu);
    }
    return row.when(n.type === "stalled" && this.giveFor === n.task,el => el.child(this.stalledChoices(t,n)));
  }

  ensembleView(t, narrow) {
    const s = this.snap;
    const rows = this.stable("ensemble", s.players, (m) => m.name);
    const idle = new Map(s.needs_you.filter((n) => n.type === "idle").map((n) => [n.player, L.needSince(n)]));
    const add = this.btn(t, "ensemble-add", "+", (cx) => { this.drawer = this.drawer === "add" ? null : "add"; cx.notify(); }, { tip: "Add player", always: true, h: 28 });
    const list = v_flex().id("ensemble-list").track_scroll(this.ensembleScroll).overflow_y_scrollbar()
      .when(narrow, (el) => el.min_h(0).max_h(ROW * 6.5))
      .when(!narrow, (el) => el.flex_1().min_h(0))
      .children(rows.flatMap((r) => this.playerRows(t, r, idle, narrow)));
    return v_flex().when(!narrow, (el) => el.flex_1().min_h(0)).when(narrow, (el) => el.min_h(0))
      .border_t(1).border_color(t.border)
      .child(this.section(t, "sec-ensemble", `PLAYERS · ${s.players.length}`, add))
      .child(s.players.length ? list : div().px(10).pb(6).text_size(12).text_color(t.dim).child("No players yet. + adds one."));
  }

  playerRows(t, r, idle, narrow) {
    const m = r.item;
    if (!m) return [h_flex().id(`mem-${r.key}`).on_hover((h) => this.rowHover("ensemble", r.key, h)).h(ROW).px(10).items_center().text_size(12).text_color(t.dim).child(`${r.key} left the ensemble`)];
    const sel = this.sel?.kind === "player" && this.sel.key === m.name;
    const { line, chip, glob } = L.rosterDetail(m, this.snap, idle.get(m.name));
    const row = h_flex().id(`mem-${m.name}`).on_hover((h) => this.rowHover("ensemble", r.key, h)).h(ROW).px(10).gap(6).items_center().cursor_pointer()
      .bg(sel ? t.selected : t.surface ?? t.background).hover((st) => st.bg(sel ? t.selected : t.hover))
      .on_click((_e, cx) => { this.select({ kind: "player", key: m.name }); this.compose(m.name, cx, true); })
      .child(this.mark(t, m.status))
      .child(h_flex().w(narrow ? 86 : 80).flex_none().gap(3).items_center()
        .child(div().min_w(0).truncate().text_size(12.5).font_semibold().text_color(m.status === "gone" ? t.dim : t.foreground).child(m.name))
        .when(m.conductor, (el) => el.child(div().flex_none().text_size(11).text_color(t.accent).tooltip("Conductor").child("♪"))))
      .child(div().w(42).flex_none().truncate().text_size(11.5).text_color(t.dim).child(m.agent))
      .child(div().flex_1().min_w(0).truncate().tooltip(line).text_size(12).text_color(m.status === "blocked" ? t.blocked : t.muted).child(line))
      .when(!!chip, el => el.child(m.status === "gone"
        ? this.btn(t, `revive-row-${m.name}`, chip, cx => this.act([this.ensembleArgs(["revive"], ["--", m.name])], cx), { size: 11, h: 20 })
        : div().max_w(102).truncate().tooltip(chip).px(5).rounded(4).bg(t.raised).text_size(10.5).text_color(t.muted)
          .when(!!glob, c => c.font_family("JetBrains Mono")).child(chip)));
    if (!(narrow && sel)) return [row];
    return [row, v_flex().id(`mem-${m.name}-actions`).on_hover((h) => this.rowHover("ensemble", `${r.key}+`, h)).px(10).pb(6).pl(30).gap(6).bg(t.selected).child(this.playerActions(t, m))];
  }

  playerActions(t, m) {
    const starting = m.status === "starting"; // no terminal yet, and nothing to revive or kill
    const gone = !starting && (m.status === "gone" || !m.terminal);
    const live = !starting && !gone;
    const conductor = this.snap.ensemble.conductor === m.name;
    const row = h_flex().gap(4).flex_wrap()
      .when(live, (el) => el.child(this.btn(t, `ma-open-${m.name}`, "Open terminal ⏎", () => this.openTerminal(m.name), { always: true })))
      .child(this.btn(t, `ma-assign-${m.name}`, "Give task…", (cx) => { this.assignFor = this.assignFor === m.name ? null : m.name; if (this.assignFor) this.taskIn.focus(); cx.notify(); }, { always: true }))
      .when(!conductor, (el) => el.child(this.btn(t, `ma-pass-${m.name}`, "Pass the baton", (cx) => this.act([this.ensembleArgs(["pass"], ["--", m.name])], cx), { tip: `${m.name} conducts next` })))
      .when(gone, (el) => el.child(this.btn(t, `ma-revive-${m.name}`, "Revive", (cx) => this.act([this.ensembleArgs(["revive"], ["--", m.name])], cx))))
      .when(live, (el) => el.child(this.btn(t, `ma-kill-${m.name}`, "Kill", (cx) => { this.confirmKill = m.name; this.confirmRemove = null; cx.notify(); }, { color: t.ansi1, always: true })))
      .child(this.btn(t, `ma-rm-${m.name}`, "Remove…", (cx) => { this.confirmRemove = m.name; this.confirmKill = null; cx.notify(); }, { color: t.ansi1, always: true }));
    const kids = [row];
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
    return v_flex().gap(6).children(kids);
  }

  boardView(t) {
    const s = this.snap;
    const me = s.me;
    const toMe = L.cueFilter(this.posts, "me", me).length;
    const chip = (key, label) => div().id(`flt-${key}`).px(6).rounded(4).cursor_pointer().text_size(11.5)
      .text_color(this.filter === key ? t.foreground : t.dim).when(this.filter === key, (el) => el.bg(t.selected))
      .hover((st) => st.text_color(t.foreground))
      .on_click((_e, cx) => { this.filter = key; this.scrollToEnd = true; this.unseen = 0; cx.notify(); }).child(label);
    const head = h_flex().id("sec-board").flex_wrap().px(16).pt(10).pb(8).gap(4).items_center()
      .child(div().text_size(11).font_semibold().text_color(t.dim).child("CUES"))
      .child(div().w(6))
      .child(chip("all", "All")).child(div().text_size(11).text_color(t.dim).child("·"))
      .child(chip("me", toMe ? `To me ${toMe}` : "To me")).child(div().text_size(11).text_color(t.dim).child("·"))
      .child(chip("unanswered", "Unanswered")).child(chip("tasks", "Tasks"));
    const groups = L.noticeGroups(L.cueFilter(this.posts, this.filter, me));
    if (this.scrollToEnd && groups.length) {
      this.boardScroll.scroll_to_item(groups.length - 1);
      this.scrollToEnd = false;
    }
    if (this.unseen && this.atBottom()) this.unseen = 0;
    const body = groups.length
      ? v_flex().id("board").flex_1().min_h(0).track_scroll(this.boardScroll).overflow_y_scrollbar()
        .on_scroll_wheel((_e, cx) => { if (this.unseen) cx.notify(); })
        .children(groups.map(group => {
          const p = group[0];
          if (group.length === 1) return this.postRow(t, p);
          const open = this.openNotices.has(p.seq);
          return v_flex().flex_none()
            .child(div().id(`notices-${p.seq}`).px(16).py(5).text_size(12).text_color(t.muted).truncate().cursor_pointer()
              .on_click((_e, cx) => {
                if (open) this.openNotices.delete(p.seq);
                else this.openNotices.add(p.seq);
                cx.notify();
              }).child(`${open ? "▾" : "·"} ${group.length} notices: ${L.stripMentions(p.text)}`))
            .when(open, el => el.children(group.map(post => this.postRow(t, post))));
        }))
      : div().flex_1().px(10).text_size(12).text_color(t.dim).child("No cues match this filter.");
    return v_flex().flex_1().min_h(0).border_t(1).border_color(t.border)
      .child(head)
      .child(v_flex().relative().flex_1().min_h(0).child(body)
        .when(this.unseen > 0,el => el.child(h_flex().absolute().left(0).right(0).bottom(10).justify_center()
          .child(this.btn(t,"new-pill",`${this.unseen} new ↓`,cx => {
            this.scrollToEnd = true; this.unseen = 0; cx.notify();
          },{solid:true,h:28}).rounded(14)))));
  }

  optionText(t,p, start = 0, count = 4) {
    return L.choiceLines(p, this.answers).slice(start,start+count).map(choice => this.choiceRow(t,choice).text_size(12.5));
  }

  postRow(t, p) {
    const me = this.snap.me;
    const sel = this.sel?.kind === "post" && this.sel.key === p.seq;
    const mine = (p.to ?? []).includes(me);
    const long = !!p.att;
    const open = this.expanded.has(p.seq);
    const via = L.viaText(p);
    return v_flex().id(`post-${p.seq}`)
      .when(!!via, (el) => el.on_hover((h, cx) => {
        // The sending terminal is audit detail: shown only on the post under the pointer.
        if (h) this.viaPost = p.seq;
        else if (this.viaPost === p.seq) this.viaPost = null;
        cx.notify();
      })).px(16).py(5).gap(3).cursor_pointer()
      .bg(sel ? t.selected : t.surface ?? t.background).hover((st) => st.bg(sel ? t.selected : t.hover))
      .when(mine, (el) => el.border_l(2).border_color(t.accent))
      .on_click((_e, cx) => { this.select({ kind: "post", key: p.seq }); this.handle.focus(); cx.notify(); })
      .child(h_flex().gap(5).items_center().text_size(11.5)
        .child(div().flex_none().text_color(t.dim).child(L.clock(p.at)))
        .child(div().flex_none().font_semibold().text_color(p.from === me ? t.accent : t.foreground).child(p.from === me ? "you" : p.from))
        .child(div().flex_none().text_color(t.dim).child("→"))
        .child(div().min_w(0).truncate().text_color(t.muted).child(L.recipients(p, me)))
        .child(div().flex_1())
        .when(!!via && (sel || this.viaPost === p.seq), (el) => el.child(div().flex_none().text_size(10.5).text_color(t.dim).child(via)))
        )
      .child(div().text_size(12.5).line_height("17px").text_color(t.foreground).child(L.stripMentions(p.text) || p.text))
      .children(this.optionText(t,p))
      .when(long, (el) => el.child(h_flex().gap(6).items_center()
        .child(this.btn(t, `read-${p.seq}`, open ? "Hide" : `Read all · ${L.size(p.size)}`, (cx) => this.readBody(p.seq, cx), { always: true, h: 20, size: 11.5 }))))
      .when(long && open, (el) => el.child(div().mt(2).p(8).rounded(5).bg(t.background).border(1).border_color(t.border)
        .text_size(12).line_height("17px").text_color(t.foreground).child(this.bodies[p.seq] ?? "")));
  }

  get taskListKey() {
    return L.viewKey(this.hub, this.snap.ensemble.id) + "/tasks";
  }

  toggleTasks(cx) {
    const key = this.taskListKey;
    localStorage.setItem(key, localStorage.getItem(key) === "open" ? "closed" : "open");
    this.giveFor = null;
    this.handle.focus();
    cx.notify();
  }

  sidebarTasks(t) {
    const tasks = this.snap.tasks;
    const expanded = localStorage.getItem(this.taskListKey) === "open";
    const done = tasks.filter(k => k.state === "done").length;
    const open = tasks.filter(k => k.state === "open").length;
    const giving = tasks.some(k => k.id === this.giveFor && k.state === "open");
    const label = `TASKS · ${done}/${tasks.length} · open ${open} ${expanded ? "⌄" : "›"}`;
    return v_flex().flex_none().border_t(1).border_color(t.border)
      .child(this.btn(t, "sidebar-tasks", label, cx => this.toggleTasks(cx), {always:true,h:32,on:expanded}).px(16).rounded(0).border(0).bg(t.background).text_size(11).font_semibold().text_color(t.dim))
      .when(expanded, el => el.child(v_flex().h(48 + ROW * Math.min(5, tasks.length + (giving ? 2 : 0)))
        .child(this.taskEntry(t)).child(this.tasksView(t))));
  }

  taskEntry(t) {
    return h_flex().flex_none().px(12).py(8).gap(8).items_center().border_b(1).border_color(t.border)
        .child(div().flex_1().child(this.field(t, this.newTaskIn, false)))
        .child(this.btn(t, "task-add", "Add task", (cx) => this.addTask(cx), { solid: true, h: 28 }));
  }

  tasksView(t) {
    const giveFor = this.giveFor;
    const stalled = new Set(L.stalledTasks(this.snap).map(n => n.task));
    const tasks = L.compactTasks(this.snap.tasks,stalled);
    if (!tasks.length) return div();
    const mark = { open: "○", claimed: "◐", done: "✓" };
    return v_flex().id("tasks").flex_1().min_h(0).overflow_y_scrollbar().children(tasks.map((k) =>
      v_flex().flex_none().child(h_flex().id(`task-${k.id}`).h(ROW).px(10).gap(6).items_center()
        .when(stalled.has(k.id), el => el.border(1).border_color(t.amber).child(div().child("quiet "+L.ago(k.quiet_ms))))
        .child(div().w(14).flex_none().text_color(k.state === "done" ? t.done : t.muted).child(mark[k.state] ?? "·"))
        .child(div().flex_none().text_size(11.5).text_color(t.dim).child(`#${k.id}`))
        .child(div().flex_1().min_w(0).truncate().text_size(12.5).text_color(k.state === "done" ? t.muted : t.foreground)
          .child(k.note ? `${k.title}: ${k.note}` : k.title))
        .child(div().flex_none().text_size(11.5).text_color(t.muted).child(k.owner ? `${k.owner} · ${k.state}` : k.state))
        .when(k.state === "open", el => el.child(this.btn(t, "give-task-"+k.id, "Give", cx => {
          this.giveFor = giveFor === k.id ? null : k.id;
          cx.notify();
        }, {on:this.giveFor === k.id}))))
      .when(k.state === "open" && this.giveFor === k.id, el => el.child(this.giveChoices(t,k).px(10)))));
  }

  // Open / In progress / Done, with each card's owner and the actions its state allows.
  taskBoard(t) {
    const s = this.snap;
    const cols = L.taskColumns(s.tasks, s.players,L.stalledTasks(s));
    const card = ({ task: k, status, stale, stalled }) => {
      const acts = L.taskActions(k);
      const giving = this.giveFor === k.id;
      const run = (cmd) => (cx) => { this.giveFor = null; this.act([cmd], cx); };
      return v_flex().id(`tcard-${k.id}`).flex_none().p(10).gap(4).rounded(8).bg(t.raised).border(1)
        .border_color(stalled ? t.amber : stale ? t.blocked : giving ? t.accent : t.border)
        .when(stalled, el => el.child(div().text_size(12).text_color(t.foreground).child("quiet "+L.ago(k.quiet_ms))))
        .child(h_flex().gap(6).items_start()
          .child(div().flex_none().text_size(11.5).text_color(t.dim).child(`#${k.id}`))
          .child(div().flex_1().min_w(0).text_size(12.5).text_color(k.state === "done" ? t.muted : t.foreground).child(k.title)))
        .when(!!k.note, (el) => el.child(div().text_size(12).text_color(t.muted).child(k.note)))
        .when(!!k.owner, (el) => el.child(h_flex().gap(5).items_center()
          .when(!!status, (e) => e.child(this.mark(t, status, 11.5)))
          .child(div().text_size(12).text_color(t.muted).child(k.owner === "you" ? "you" : `${k.owner}${status ? ` · ${L.statusOf(status).word}` : ""}`))))
        .when(!!stale, (el) => el.child(div().text_size(12).text_color(t.blocked).child(`${stale}; nobody works on it.`)))
        .child(h_flex().gap(4).flex_wrap()
          .when(acts.includes("give"), (el) => el.child(this.btn(t, `tg-${k.id}`, "Give to…", (cx) => { this.giveFor = giving ? null : k.id; cx.notify(); }, { always: true, h: 22 })))
          .when(acts.includes("drop"), (el) => el.child(this.btn(t, `td-${k.id}`, "Drop", run(L.taskArgs(this.shownEnsemble, "drop", k.id)), { always: true, h: 22, tip: "Back to Open, with no owner" })))
          .when(acts.includes("reopen"), (el) => el.child(this.btn(t, `tr-${k.id}`, "Reopen", run(L.taskArgs(this.shownEnsemble, "reopen", k.id)), { always: true, h: 22, tip: k.owner ? `Back to ${k.owner}` : "Back to Open" }))))
        .when(giving, el => el.child(this.giveChoices(t, k)));
    };
    const col = (c) => v_flex().flex_1().min_w(0).h_full().border_r(1).border_color(t.border)
      .child(h_flex().flex_none().px(12).pt(10).pb(6).gap(6)
        .child(div().text_size(10.5).font_semibold().text_color(t.dim).child(`${c.label.toUpperCase()} (${c.items.length})`)))
      .child(v_flex().id(`tcol-${c.key}`).flex_1().min_h(0).overflow_y_scrollbar().px(10).pb(10).gap(8)
        .children(c.items.length ? c.items.map(card) : [div().px(2).text_size(12).text_color(t.dim).child(c.key === "open" ? "Nothing waiting." : c.key === "claimed" ? "Nobody is on a task." : "Nothing done yet.")]));
    return v_flex().flex_1().min_h(0)
      .child(this.taskEntry(t))
      .child(h_flex().flex_1().min_h(0).items_start().children(cols.map(col)));
  }

  composerView(t) {
    const bg = t.surface ?? t.background;
    return h_flex().flex_none().px(12).py(10).gap(8).items_center().border_t(1).border_color(t.border)
      .child(h_flex().flex_1().min_w(0).h(36).px(10).gap(6).items_center().rounded(8).border(1).border_color(t.input ?? t.border).bg(t.background)
        .when(!!this.recipient,el => el.child(div().id("recipient").flex_none().px(6).py(2).rounded(4)
          .bg(L.tint(bg,t.accent,.07)).text_size(12).font_family("JetBrains Mono").text_color(L.readable(t.accent,bg,t.foreground))
          .cursor_pointer().role("button").accessibility_label("Remove recipient").tooltip("Remove recipient")
          .on_click((_e,cx) => { this.recipient = ""; this.composer.focus(); cx.notify(); }).child(this.recipient+" ×")))
        .child(Input.new(this.composer).flex_1().min_w(0).text_size(13).text_color(t.foreground)))
      .child(this.btn(t,"send","Send ⏎",cx => this.send(cx),{solid:true,h:36,size:13}).px(14).rounded(8));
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

  inspectorView(t) {
    const name = this.sel?.kind === "player" ? this.sel.key : this.sel?.kind === "need" ? this.selectedNeed()?.player : null;
    const m = name ? this.player(name) : null;
    if (!m) {
      return v_flex().p(12).gap(6).child(div().text_size(12).text_color(t.dim)
        .child("Select a player to see its terminal, task, leases and diff."));
    }
    const s = this.snap;
    const st = L.statusOf(m.status);
    const task = s.tasks.find((k) => k.id === m.task);
    const leases = s.leases.filter((l) => l.player === m.name);
    const head = (label) => div().pt(4).text_size(10.5).font_semibold().text_color(t.dim).child(label);
    const live = m.terminal && m.status !== "gone";
    const lines = this.terminalLines(m);
    // Long lines scroll sideways in the box; the box itself keeps the column's width.
    // A scroll container takes all the height it is offered, so size it to its lines (+ scrollbar).
    const mono = (id, text) => div().id(id).flex_none().w_full().min_w(0).h(String(text).split("\n").length * 15 + 22).p(6).rounded(5).bg(t.background).border(1).border_color(t.border)
      .font_family("JetBrains Mono").overflow_x_scrollbar()
      .child(div().flex_none().whitespace_nowrap().text_size(11).line_height("15px").text_color(t.foreground).child(text));
    return v_flex().id("inspector").flex_1().min_h(0).p(12).gap(6).overflow_y_scrollbar()
      .child(h_flex().gap(6).items_center()
        .child(this.mark(t, m.status, 15))
        .child(div().text_size(15).font_semibold().text_color(t.foreground).child(m.name))
        .when(m.conductor, (el) => el.child(div().px(5).rounded(4).bg(t.selected).text_size(11).text_color(t.accent).child("♪ conductor"))))
      .child(div().text_size(12).text_color(t.muted).child([m.agent, m.role, MODE_LABEL[m.mode] ?? m.mode, m.terminal || "no terminal"].filter(Boolean).join(" · ")))
      .child(div().text_size(12.5).text_color(m.status === "blocked" ? t.blocked : t.foreground)
        .child([st.word, m.kind && m.status === "blocked" ? m.kind : "", m.status === "gone" ? "" : m.msg, m.status === "working" ? L.progressText(m.progress) : ""].filter(Boolean).join(" · ")))
      .child(this.playerActions(t, m))
      .child(head("TERMINAL"))
      .child(lines?.length ? mono("preview", lines.join("\n"))
        : h_flex().gap(6).items_center().child(div().flex_1().min_w(0).text_size(12).text_color(t.dim)
          .child(live ? (this.peeks.has(m.name) ? "Nothing to show yet. Peek to watch it live." : "Reading its screen…") : m.terminal ? "Its terminal ended. Revive starts it again." : "No terminal."))
          .when(!!live, (el) => el.child(this.btn(t, "peek", "Peek", () => run("terminal.peek", { terminal: this.addr(m.terminal) }), { always: true }))))
      .child(head("TASK"))
      .child(div().text_size(12.5).text_color(task ? t.foreground : t.dim).child(task ? `#${task.id} ${task.title} · ${task.state}` : "No task."))
      .child(head(`LEASES (${leases.length})`))
      .children(leases.length ? leases.map((l) => div().text_size(12).text_color(t.muted).child(`${l.glob} · ends in ${L.ago(new Date().toISOString(), Date.parse(l.expires))}`))
        : [div().text_size(12).text_color(t.dim).child("None.")])
      .when(m.undelivered > 0, (el) => el.child(div().text_size(12).text_color(t.muted)
        .child(`${m.undelivered} cue${m.undelivered > 1 ? "s" : ""} waiting until ${m.name} is free.`)))
      .child(h_flex().gap(6).items_center().child(head("DIFF")).child(div().flex_1())
        .child(this.btn(t, "diff", this.diff?.name === m.name ? "Refresh" : "Show diff", (cx) => this.loadDiff(m.name, cx), { always: true, h: 20, size: 11.5 })))
      .when(this.diff?.name === m.name, (el) => el.child(this.diff.loading ? div().text_size(12).text_color(t.dim).child("Reading the diff…") : mono("diff-text", this.diff.text)));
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

  // Keeps the row at the top of the list in place while older cues land above it.
  loadOlder(cx) {
    if (this.loadingOlder) return;
    const top = this.cueRows[Math.floor(this.cueScroll.offset().y / CUE_H)]?.p.seq;
    this.older = L.olderWindow(Math.max(this.older, this.posts.length));
    this.loadingOlder = true;
    cx.notify();
    this.readLog(["-n", String(this.older)], cx, () => {
      this.loadingOlder = false;
      const i = L.cueRows(L.cueFilter(this.posts, this.cueView, this.snap?.me)).findIndex(r => r.p.seq === top);
      if (i >= 0) this.cueScroll.scroll_to_item(i, "top");
    });
  }

  pickCueView(key) {
    this.cueView = key;
    this.scrollToEnd = true;
    this.unseen = 0;
  }

  cuesTab(t, narrow) {
    const s = this.snap;
    const me = s.me;
    const list = L.cueFilter(this.posts, this.cueView, me);
    this.shownCues = list;
    const entries = this.cueRows = L.cueRows(list);
    if (this.unseen && this.atBottom()) this.unseen = 0;
    if (this.scrollToEnd && list.length) {
      this.cueScroll.scroll_to_bottom();
      this.scrollToEnd = false;
    }
    const n = (key) => L.cueFilter(this.posts, key, me).length;
    const chip = (key, label) => div().id(`cv-${key}`).px(6).h(20).flex().items_center().rounded(4).cursor_pointer().text_size(11.5)
      .text_color(this.cueView === key ? t.foreground : t.muted).when(this.cueView === key, (el) => el.bg(t.selected))
      .hover((st) => st.bg(this.cueView === key ? t.selected : t.hover))
      .on_click((_e, cx) => { this.pickCueView(key); cx.notify(); }).child(label);
    const names = s.players.map((m) => m.name);
    const bar = h_flex().id("cue-bar").px(10).py(5).gap(4).items_center().flex_wrap().flex_none().border_b(1).border_color(t.border)
      .child(chip("all", "All"))
      .child(chip("me", `To me ${n("me")}`))
      .child(chip("unanswered", `Unanswered ${n("unanswered")}`))
      .child(chip("tasks", `Tasks ${n("tasks")}`))
      .child(div().w(8)).child(div().text_size(11).text_color(t.dim).child("From or to:"))
      .children(names.map((m) => chip(`p:${m}`, m)));
    const first = this.posts[0]?.seq ?? 1;
    const older = first > 1
      ? h_flex().id("older").px(10).h(26).gap(8).items_center().flex_none().border_b(1).border_color(t.border).text_size(11.5).text_color(t.dim)
        .child(`Showing #${first}–#${s.last_seq}`)
        .child(this.btn(t, "older-go", this.loadingOlder ? "Loading…" : "Load older", (cx) => this.loadOlder(cx), { always: true, h: 20, size: 11.5 }))
      : null;
    const rows = list.length
      ? div().flex_1().min_h(0).relative()
        .child(v_virtual_list("cue-list", entries.length, CUE_H, i => entries[i].p.seq + ":" + entries[i].offset,
          range => entries.slice(range.start, range.end).map(({p,offset}) => offset < 0 ? this.cueRow(t,p)
            : v_flex().h(CUE_H).px(18).text_color(t.muted).text_size(12).children(this.optionText(t,p,offset,2))))
          // Rows of a virtual list can't hold their own handlers: the list reports the row's key.
          .on_item_click((key, cx) => { this.select({ kind: "post", key: Number(key.split(":")[0]) }); this.handle.focus(); cx.notify(); })
          .track_scroll(this.cueScroll).size_full())
        .child(Scrollbar.vertical("cue-list").absolute().inset_0())
      : div().flex_1().p(12).text_size(12.5).text_color(t.dim).child(this.cueView === "all" ? "No cues yet. Write one below: @name …" : "No cues match this filter.");
    const pill = this.unseen > 0 ? h_flex().id("new-pill").justify_center().py(3).cursor_pointer().bg(t.raised).flex_none()
      .border_t(1).border_color(t.border).text_size(12).text_color(t.accent)
      .on_click((_e, cx) => { this.scrollToEnd = true; this.unseen = 0; cx.notify(); })
      .child(`${this.unseen} new ↓`) : null;
    const left = v_flex().flex_1().min_w(0).h_full()
      .child(bar).when(!!older, (el) => el.child(older)).child(rows).when(!!pill, (el) => el.child(pill)).child(this.composerView(t));
    if (narrow) return left;
    return h_flex().flex_1().min_h(0).items_start()
      .child(left)
      .child(v_flex().w(380).h_full().flex_none().border_l(1).border_color(t.border).child(this.readerView(t)));
  }

  cueRow(t, p) {
    const me = this.snap.me;
    const sel = this.sel?.kind === "post" && this.sel.key === p.seq;
    const mine = p.from !== me && (p.to ?? []).includes(me);
    return v_flex().id(`cue-${p.seq}`).h(CUE_H).flex_none().px(10).py(5).gap(1).cursor_pointer()
      .bg(sel ? t.selected : t.surface ?? t.background).hover((st) => st.bg(sel ? t.selected : t.hover))
      .border_l(2).border_color(mine ? t.accent : t.surface ?? t.background)
      .child(h_flex().gap(5).items_center().text_size(11.5)
        .child(div().flex_none().text_color(t.dim).child(L.clock(p.at)))
        .child(div().flex_none().font_semibold().text_color(p.from === me ? t.accent : t.foreground).child(p.from === me ? "you" : p.from))
        .child(div().flex_none().text_color(t.dim).child("→"))
        .child(div().min_w(0).truncate().text_color(t.muted).child(L.recipients(p, me)))
        .child(div().flex_1())
        .when(!!p.att, (el) => el.child(div().flex_none().text_color(t.dim).child(L.size(p.size))))
        .child(div().flex_none().text_color(t.dim).child(`#${p.seq}`)))
      .child(div().truncate().text_size(12.5).text_color(t.foreground).child(L.stripMentions(p.text) || p.text));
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
    return v_flex().id("reader").flex_1().min_h(0).p(12).gap(6).overflow_y_scrollbar()
      .child(h_flex().gap(6).items_center().text_size(12)
        .child(div().font_semibold().text_color(t.foreground).child(p.from === me ? "you" : p.from))
        .child(div().text_color(t.dim).child("→"))
        .child(div().flex_1().min_w(0).truncate().text_color(t.muted).child(L.recipients(p, me)))
        .child(div().text_color(t.dim).child(`#${p.seq} · ${L.clock(p.at)}`)))
      .when(!!via, (el) => el.child(div().text_size(11).text_color(t.dim).child(via)))
      .child(div().text_size(13).line_height("19px").text_color(t.foreground).child(L.stripMentions(p.text) || p.text))
      .children(L.choiceLines(p,this.answers).map(choice => this.choiceRow(t,choice,true)))
      .when(!!p.att, (el) => el.child(h_flex().child(this.btn(t, `read-${p.seq}`, open ? "Hide" : `Read all · ${L.size(p.size)}`, (cx) => this.readBody(p.seq, cx), { always: true, h: 22 }))))
      .when(!!p.att && open, (el) => el.child(div().p(8).rounded(5).bg(t.background).border(1).border_color(t.border)
        .text_size(12).line_height("17px").text_color(t.foreground).child(this.bodies[p.seq] ?? "")))
      .child(h_flex().gap(6).pt(4)
        .child(this.btn(t, "reader-reply", `Reply to ${to === me ? "you" : to}  r`, (cx) => this.compose(to, cx), { solid: true, always: true }))
        .when(to !== "all" && to !== me && this.snap.players.some((m) => m.name === to), (el) =>
          el.child(this.btn(t, "reader-only", `Only ${to}'s cues`, (cx) => { this.pickCueView(`p:${to}`); cx.notify(); }, { always: true }))));
  }

  showTab(key) {
    if (key === this.tab) return;
    this.tab = key;
    this.drawer = null;
    if (key === "cues") this.scrollToEnd = !this.unseen;
  }

  tabBar(t, narrow) {
    return h_flex().id("tabs").px(24).h(44).gap(4).items_center().border_b(1).border_color(t.border).flex_none()
      .children(L.TABS.map((k, i) => {
        const on = k === this.tab;
        const label = L.tabLabel(k, this.snap);
        return div().id(`tab-${k}`).px(12).h_full().flex().gap(5).items_center().border_b(2).border_color(on ? t.foreground : t.surface ?? t.background).cursor_pointer().text_size(12.5)
          .text_color(on ? t.foreground : t.muted).when(on, (el) => el.font_semibold())
          .hover((st) => st.bg(on ? t.selected : t.hover))
          .tooltip(k === "tasks" && this.snap?.tasks.length ? `Tasks: ${label.split(" ")[1].replace("/", " of ")} done · ${i + 1}` : `${label} · ${i + 1}`)
          .on_click((_e, cx) => { this.showTab(k); this.handle.focus(); cx.notify(); })
          .child(narrow ? String(i+1) : label.split(" ")[0])
          .when(!narrow && label.includes(" "),el => el.child(div().text_color(t.muted).child(label.slice(label.indexOf(" ")+1))));
      }));
  }

  // One line on every tab: the most urgent thing waiting for you, and its one action.
  strip(t) {
    const needs = this.snap.needs_you;
    if (!needs.length) {
      return h_flex().id("strip").px(10).h(30).items_center().border_b(1).border_color(t.border).flex_none()
        .text_size(12).text_color(t.dim).child("✓ Nothing needs you right now.");
    }
    const n = L.needsHead(needs, this.stripHeld);
    const key = L.needKey(n);
    const bg = L.tint(t.surface ?? t.background,t.amber,.09);
    const more = needs.length-1;
    const line = h_flex().id("strip").px(24).py(10).gap(12).items_center().flex_none()
      .bg(bg).border_b(1).border_color(L.tint(bg,t.amber,.35))
      .on_hover((hover,cx) => { this.stripHeld = hover ? key : null; cx.notify(); })
      .child(div().flex_none().text_size(11).font_semibold().text_color(L.readable(t.amber,bg,t.foreground)).child(`NEEDS YOU · ${needs.length}`))
      .child(this.needMark(t,n))
      .child(div().id("strip-title").flex_1().min_w(0).truncate().text_size(13).text_color(t.foreground)
        .cursor_pointer().on_click((_e,cx) => { this.handle.focus(); this.doNeed(n,cx); })
        .child(L.needText(n,Date.now(),this.snap.tasks)))
      .when(!!L.needWait(n),el => el.child(div().text_size(12).text_color(L.waitColor(n,t,bg)).child(L.needWait(n))))
      .when(more > 0,el => el.child(this.btn(t,"strip-more",this.stripOpen ? "Hide" : `${more} more ▾`,cx => {
        this.stripOpen = !this.stripOpen; cx.notify();
      },{always:true,h:30}).rounded(7)))
      .child(this.btn(t,"focus-all",`Focus on all ${needs.length} ▸`,cx => this.openFocus(cx),{always:true,solid:true,h:30}).rounded(7));
    return this.stripOpen ? v_flex().flex_none().child(line).child(this.needsView(t,true)) : line;
  }

  needMark(t, n) {
    const m = this.player(n.player);
    if (n.type === "stalled") return div().w(14).text_color(t.amber).child("◷");
    return n.type === "blocked" ? this.mark({ ...t, blocked: t.amber }, "blocked")
      : n.type === "post" ? div().w(14).flex_none().font_semibold().text_color(t.accent).child("@")
      : n.type === "idle" ? this.mark(t, "idle") : this.mark(t, m?.status === "gone" ? "gone" : "error");
  }

  arrow(kids, e, color, z, sx, sy, qx, qy, ex, ey) {
    const tl = Math.hypot(ex - qx, ey - qy) || 1, ux = (ex - qx) / tl, uy = (ey - qy) / tl; // direction at the arrow
    let line = PathBuilder.stroke((e.blocked ? 2 : 1.25 + Math.min(e.count, 6) * 0.25) * z);
    if (e.blocked) line = line.dash_array([5 * z, 4 * z]);
    kids.push(window.paint_path(line.move_to(sx * z, sy * z).curve_to(ex * z, ey * z, qx * z, qy * z).build(), color).absolute().top(0).left(0).size_full());
    const head = [[ex, ey], [ex - ux * 9 - uy * 4.5, ey - uy * 9 + ux * 4.5], [ex - ux * 9 + uy * 4.5, ey - uy * 9 - ux * 4.5]];
    kids.push(window.paint_path(PathBuilder.fill().add_polygon(head.map(([x, y]) => [x * z, y * z]), true).build(), color).absolute().top(0).left(0).size_full());
  }

  miniStage(t, seats, edges) {
    const z = 1;
    const kids = [];
    for (const e of edges) {
      const a = seats[e.from], b = seats[e.to];
      const {qx,qy} = L.miniCurve(a,b,Object.values(seats).filter(p => p !== a && p !== b));
      const r = 22 / Math.hypot(qx - a.x, qy - a.y);
      if (r >= 1) continue;
      this.arrow(kids, e, t.muted, z, a.x, a.y, qx, qy, b.x + (qx - b.x) * r, b.y + (qy - b.y) * r);
    }
    for (const [name, {x, y, share, waiting, gone}] of Object.entries(seats)) {
      if (waiting && !gone) kids.push(div().absolute().top(y - 24).left(x - 24).size(48).rounded(24).border(2).border_dashed().border_color(t.amber));
      kids.push(div().absolute().left(x - 18).top(y - 18).size(36).rounded(18).bg(t.raised)
        .border(2).border_color(gone ? t.dim : t.border).when(gone, el => el.border_dashed())
        .flex().items_center().justify_center().text_color(gone ? t.dim : t.foreground).child(name.slice(0,2).toUpperCase()));
      if (share) {
        let ring = PathBuilder.stroke(3*z).move_to(x*z, (y-18)*z);
        for (let i = 1; i <= 48; i++) {
          const angle = Math.PI * 2 * share * i / 48;
          ring = ring.line_to((x+18*Math.sin(angle))*z, (y-18*Math.cos(angle))*z);
        }
        kids.push(window.paint_path(ring.build(), t.ansi2).absolute().top(0).left(0).size_full());
      }
      kids.push(div().absolute().top(y + 24).left(x - 37).w(74).flex().justify_center()
        .child(div().truncate().bg(t.background).text_size(11).text_color(t.foreground)
          .child((this.snap.ensemble.conductor === name ? "♪ " : "") + name)));
    }
    return div().id("mini-stage").relative().h(210).w_full().overflow_hidden().children(kids)
      .on_size_change((px, cx) => {
        const {width} = L.unzoomed(px, herdr.settings?.()?.zoom);
        if (Math.abs((this.miniWidth ?? 0) - width) > 1) { this.miniWidth = width; cx.notify(); }
      });
  }

  stalledChoices(t,n) {
    return v_flex().id("stalled-"+n.task).max_h(260).overflow_y_scrollbar()
      .child(this.giveChoices(t,this.snap.tasks.find(k => k.id === n.task)));
  }

  giveChoices(t,k) {
    return this.menuSurface(t,`give-menu-${k.id}`).max_h(260).overflow_y_scrollbar()
      .child(div().px(8).py(6).text_size(11).font_semibold().text_color(t.muted).child(L.giveLabel(k.id)))
      .child(this.menuDivider(t))
      .children(L.giveCandidates(this.snap.players,k.owner).map(m =>
        this.menuItem(t,`tgo-${k.id}-${m.name}`,"○",m.name,"",cx => {
          this.giveFor = null; this.act([L.taskArgs(this.shownEnsemble,"give",k.id,m.name)],cx);
        })));
  }

  overviewView(t, narrow) {
    const s = this.snap;
    const {seats, edges, counts, stale} = L.overview(s, this.miniWidth ?? 400);
    const card = (title, link, tab, subtitle) => v_flex().w_full().min_w(0).flex_none().gap(12).px(20).py(18).rounded(12).border(1).border_color(t.border).bg(t.surface ?? t.background)
      .child(h_flex().gap(10).items_center().child(div().when(!subtitle,el => el.flex_1()).font_semibold().text_size(14).text_color(t.foreground).child(title))
        .when(!!subtitle,el => el.child(div().flex_1().min_w(0).truncate().text_size(13).text_color(t.foreground).tooltip(subtitle).child(subtitle)))
        .when(!!link, el => el.child(div().id("ov-"+tab).cursor_pointer().text_size(12).text_color(t.accent).child(link).on_click((_e,cx) => { this.showTab(tab); cx.notify(); }))));
    const ch = L.changesSince(this.seen?.view, s);
    const lines = [];
    if (ch) {
      if (ch.cues) lines.push(["@", `${ch.cues} new cue${ch.cues > 1 ? "s" : ""}`, () => this.showTab("cues")]);
      for (const x of ch.stalled) lines.push(["◷", x+" stalled", () => this.showTab("tasks")]);
      for (const x of ch.done) lines.push(["✓", `Done: ${x}`, () => this.showTab("tasks")]);
      for (const x of ch.joined) lines.push(["+", `${x} joined`, () => { this.showTab("players"); this.select({ kind: "player", key: x }); }]);
      for (const x of ch.exited) lines.push(["⌀", `${x} exited`, null, x]);
      for (const x of ch.left) lines.push(["−", `${x} left the ensemble`, null]);
      for (const x of ch.held) lines.push(["⚿", x, () => this.showTab("leases")]);
      for (const x of ch.freed) lines.push(["⚿", x, () => this.showTab("leases")]);
    }
    const changes = card("While you were away");
    if (ch) {
      const mine = L.freshToMe(this.posts,this.seen.view.seq,s.me);
      const stats = [ch.done.length,ch.cues,ch.joined.length,ch.exited.length];
      if (stats.some(Boolean)) changes.child(h_flex().gap(12).children(stats.map((count,i) => {
        const bg = i === 3 && count ? L.tint(t.surface ?? t.background,t.ansi1,.08) : t.raised;
        const ink = L.readable(i === 3 && count ? t.ansi1 : t.muted,bg,t.foreground);
        return v_flex().flex_1().min_w(0).px(12).py(10).rounded(8).gap(3).bg(bg)
          .child(div().text_size(20).font_semibold().text_color(i === 3 && count ? ink : t.foreground).child(String(count)))
          .child(div().text_size(12).text_color(ink).child(["tasks done",`cues, ${mine} to you`,"players joined","players exited"][i]));
      })));
    }
    if (!lines.length) changes.child(div().text_color(t.muted).child(ch ? "Nothing changed." : "Changes appear after your first visit."));
    const events = v_flex().gap(9);
    lines.forEach(([sym, text, go, name], i) => {
      const row = h_flex().id(`chg-${i}`).gap(10).h(22).items_center()
        .when(!!go, el => el.cursor_pointer().hover(st => st.bg(t.hover)).on_click((_e, cx) => { go(); cx.notify(); }))
        .child(div().flex_1().truncate().text_color(t.foreground).child(sym+"  "+text));
      if (!name) return events.child(row);
      const choices = [];
      row.child(this.btn(t, "ov-revive-"+name, "Revive", cx => this.act([this.ensembleArgs(["revive"], ["--", name])], cx)));
      for (const task of s.tasks.filter(k => k.owner === name && k.state === "claimed")) {
        const open = this.giveFor === task.id;
        row.child(this.btn(t, "ov-give-"+task.id, `Give #${task.id}…`, cx => { this.giveFor = open ? null : task.id; cx.notify(); }));
        if (open) choices.push(this.giveChoices(t, task));
      }
      events.child(row).children(choices);
    });
    if (lines.length) changes.child(events);
    const stalled = L.stalledTasks(s).length;
    const goal = card("Goal",null,null,s.ensemble.goal || "No goal written.")
      .child(this.bar({...t,done:t.ansi2},counts.map((count,i) => ({count,color:["done","working","idle"][i]}))).h(10).gap(2).rounded(5))
      .child(h_flex().gap(16).items_center().flex_wrap()
        .children(counts.map((count,i) => h_flex().gap(4)
          .child(div().font_semibold().text_color(L.readable([t.ansi2,t.working,t.muted][i],t.surface ?? t.background,t.foreground)).child(String(count)))
          .child(div().text_color(t.muted).child(["done","in progress","open"][i]))))
        .child(div().flex_1())
        .when(stale > 0,el => el.child(div().text_size(12).text_color(L.readable(t.amber,t.surface ?? t.background,t.foreground))
          .child(`${stale} claimed ${stale === 1 ? "task has nobody on it" : "tasks have nobody on them"}`)))
        .when(stalled > 0,el => el.child(div().text_color(L.readable(t.amber,t.surface ?? t.background,t.foreground)).child(`${stalled} stalled`))))
      .when(!s.ensemble.activity_tracking,el => el.child(div().text_size(12).text_color(t.muted)
        .child("Stall detection needs a current courier. Run baton status for the start command.")));
    const cues = card("Latest cues",`All ${s.last_seq} →`,"cues").gap(10).child(v_flex().gap(8).children(this.posts.slice(-3).reverse().map(p =>
      h_flex().id(`latest-${p.seq}`).gap(12).h(18).items_center().text_size(12.5).cursor_pointer()
        .on_click((_e,cx) => { this.showTab("cues"); this.select({kind:"post",key:p.seq}); this.handle.focus(); cx.notify(); })
        .child(div().w(44).flex_none().text_color(t.muted).child(L.clock(p.at)))
        .child(div().w(150).flex_none().truncate().child(`${p.from} → ${L.recipients(p,s.me)}`))
        .child(div().flex_1().min_w(0).truncate().child(L.stripMentions(p.text))))));
    const ensemble = card("Ensemble","Stage →","stage").child(this.miniStage(t,seats,edges))
      .child(div().truncate().text_size(12).text_color(t.muted).child("Ring = done share · dashes = waiting · grey = exited"));
    if (s.leases.length) this.ticking = true;
    const leases = card("Leases","Leases →","leases").children(s.leases.map(l => h_flex().items_center().gap(8)
      .child(div().flex_1().truncate().font_family("JetBrains Mono").child(l.glob))
      .child(div().text_color(t.muted).child(l.player)).child(this.leaseMeter(t,l))))
      .when(!s.leases.length, el => el.child(div().text_color(t.dim).child("No file locks.")));
    const column = id => v_flex().id(id).flex_1().min_w(0).min_h(0).overflow_y_scrollbar().gap(20).text_size(12.5).text_color(t.foreground);
    if (narrow || this.width < 1000) return column("overview").px(24).py(20).bg(t.canvas).children([changes, goal, cues, ensemble, leases]);
    return h_flex().flex_1().min_h(0).px(24).pt(20).pb(28).gap(20).bg(t.canvas)
      .child(v_flex().w("68.65%").flex_none().min_w(0).h_full().child(column("ov-left").w_full().children([changes, goal, cues])))
      .child(column("ov-right").children([ensemble, leases]));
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

  // What the stage counts: cues per pair in its window, and cues queued per player (live only).
  stageCounts() {
    const s = this.snap, h = this.hist;
    const src = h ? { needs_you: [], posts: L.postsUpTo(this.posts, h.at) } : s;
    const counts = new Map(L.stageEdges(src, { now: h ? h.at : Date.now(), cap: Infinity }).filter((e) => !e.blocked)
      .map((e) => [`e:${e.from}>${e.to}`, e.count]));
    if (!h) for (const m of s.players) if (m.undelivered > 0) counts.set(`q:${m.name}`, m.undelivered);
    return counts;
  }

  // Seats fade in and out and counts pop, on a shown Stage with motion; Reduced keeps these, Off drops them.
  animateStage(cx) {
    const live = this.full && this.tab === "stage" && this.motion !== "off" && !!this.snap?.ensemble && this.shown();
    if (!live) {
      this.stageNames = null;
      this.countsSeen = null;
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
    const counts = this.stageCounts();
    const changed = L.countChanges(this.countsSeen, counts);
    this.countsSeen = counts;
    if (!changed.length) return;
    const run = ++this.popRun;
    for (const k of changed) this.pops.set(k, { phase: 0, run });
    const mine = (k) => this.pops.get(k)?.run === run;
    cx.timer.after(40, (cx) => { for (const k of changed) if (mine(k)) this.pops.get(k).phase = 1; cx.notify(); });
    cx.timer.after(520, (cx) => { for (const k of changed) if (mine(k)) this.pops.delete(k); cx.notify(); });
  }

  // The pointer on the stage or its inspector holds the seats; they move 600 ms after it leaves both.
  holdStage(part, on, cx) {
    this.holdRun++;
    if (on) {
      if (!this.heldAt && !this.hist) this.heldAt = this.seatAt;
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

  // A ring that grows out of a count and fades: drawn small, then the transitions open it.
  pop(t, key, x, y) {
    const p = this.pops.get(key);
    if (!p) return null;
    const r = p.phase ? 22 : 9;
    const ms = { duration: 450, easing: "ease-out" };
    return div().id(`pop-${key}`).absolute().left(x - r).top(y - r).w(r * 2).h(r * 2).rounded(r).border(2).border_color(t.accent)
      .opacity(p.phase ? 0 : 0.9)
      .transition("left", ms).transition("top", ms).transition("width", ms).transition("height", ms).transition("opacity", ms);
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
    this.hist = { at: last, playing: false, speed: 1, bucket: null, run: 0 };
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

  // Moves the replay to a moment: stops playback unless `keep`.
  seek(at, cx, { bucket = null, keep = false } = {}) {
    if (!this.hist) return;
    this.hist.at = at;
    this.hist.bucket = bucket;
    if (!keep) this.hist.playing = false;
    cx.notify();
  }

  play(cx) {
    const h = this.hist;
    if (!h) return;
    if (h.playing) { h.playing = false; return cx.notify(); }
    if (!L.nextCueAfter(this.posts, h.at)) h.at = Date.parse(this.posts[0]?.at) - 1; // from the start again
    h.playing = true;
    h.bucket = null;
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

  historyBar(t) {
    const h = this.hist;
    const posts = this.posts;
    const b = L.historyBuckets(posts, 60);
    const clock = (ms) => new Date(ms).toTimeString().slice(0, 5);
    const prev = [...posts].reverse().find((p) => Date.parse(p.at) < h.at);
    const next = L.nextCueAfter(posts, h.at);
    const controls = h_flex().gap(6).items_center()
      .child(this.btn(t, "hist-play", h.playing ? "Pause" : "Play", (cx) => this.play(cx), { solid: true, h: 24 }))
      .child(this.btn(t, "hist-prev", "◀ Cue", (cx) => prev && this.seek(Date.parse(prev.at), cx), { always: true, h: 24, tip: "Previous cue" }))
      .child(this.btn(t, "hist-next", "Cue ▶", (cx) => next && this.seek(Date.parse(next.at), cx), { always: true, h: 24, tip: "Next cue" }))
      .child(this.chips(t, "hist-speed", ["1", "4", "16"], String(h.speed), (v) => { h.speed = Number(v); }, (v) => `${v}×`))
      .child(div().flex_1())
      .child(div().text_size(12).text_color(t.muted).child(this.histLoading ? "Reading the whole log…" : `${L.postsUpTo(posts, h.at).length} of ${posts.length} cues · ${clock(h.at)}`))
      .child(this.btn(t, "hist-live", "Back to live", (cx) => this.closeHistory(cx), { always: true, h: 24 }));
    if (!b) return v_flex().flex_none().p(10).gap(8).border_t(1).border_color(t.border).child(controls)
      .child(div().text_size(12).text_color(t.dim).child("No cues yet."));
    const top = Math.max(...b.buckets.map((x) => x.count), 1);
    const pos = Math.max(0, Math.min(1, (h.at - b.start) / (b.end - b.start)));
    const bars = h_flex().relative().h(44).items_end().gap(1)
      .children(b.buckets.map((x, i) => div().id(`hb-${i}`).flex_1().h_full().flex().items_end().cursor_pointer()
        .tooltip(`${clock(x.from)}–${clock(x.to)} · ${x.count} cue${x.count === 1 ? "" : "s"}`)
        .on_click((_e, cx) => this.seek(x.to, cx, { bucket: i }))
        .child(div().w_full().h(x.count ? Math.max(3, Math.round((40 * x.count) / top)) : 1).rounded(1)
          .bg(h.bucket === i ? t.accent : x.to <= h.at ? t.muted : t.border))))
      .child(div().absolute().top(0).bottom(0).left(`${pos * 100}%`).w(2).bg(t.accent));
    return v_flex().flex_none().px(12).py(8).gap(6).border_t(1).border_color(t.border)
      .child(controls)
      .child(bars)
      .child(h_flex().text_size(11).text_color(t.dim).child(div().child(clock(b.start))).child(div().flex_1()).child(div().child(clock(b.end))));
  }

  // The cues of the bucket picked on the timeline; a click moves the replay to that cue.
  bucketView(t) {
    const h = this.hist;
    const b = L.historyBuckets(this.posts, 60)?.buckets[h.bucket];
    if (!b) return null;
    const bySeq = new Map(this.posts.map((p) => [p.seq, p]));
    const clock = (ms) => new Date(ms).toTimeString().slice(0, 5);
    return v_flex().w(380).h_full().flex_none().border_l(1).border_color(t.border)
      .child(div().flex_none().px(12).pt(10).pb(6).text_size(10.5).font_semibold().text_color(t.dim)
        .child(`${clock(b.from)}–${clock(b.to)} · ${b.count} CUE${b.count === 1 ? "" : "S"}`))
      .child(v_flex().id("bucket-cues").flex_1().min_h(0).overflow_y_scrollbar()
        .children(b.count ? b.seqs.map((q) => bySeq.get(q)).filter(Boolean).map((p) => v_flex().id(`hc-${p.seq}`).px(12).py(5).gap(1).cursor_pointer()
          .hover((st) => st.bg(t.hover)).on_click((_e, cx) => this.seek(Date.parse(p.at), cx, { bucket: h.bucket }))
          .child(h_flex().gap(5).text_size(11.5)
            .child(div().text_color(t.dim).child(clock(Date.parse(p.at))))
            .child(div().font_semibold().text_color(t.foreground).child(p.from))
            .child(div().text_color(t.dim).child("→"))
            .child(div().min_w(0).truncate().text_color(t.muted).child((p.to ?? []).join(", ")))
            .child(div().flex_1())
            .child(div().text_color(t.dim).child(`#${p.seq}`)))
          .child(div().min_w(0).truncate().text_size(12).text_color(Date.parse(p.at) <= h.at ? t.foreground : t.dim).child(L.clean(p.text ?? "").replace(/\s+/g, " "))))
          : [div().px(12).text_size(12).text_color(t.dim).child("No cues in this span.")]));
  }

  stageView(t) {
    const s = this.snap;
    // Drawn means shown: cues after this one fly, even if they arrive with the next refresh.
    if (this.flightSeen == null && this.motion === "full") this.flightSeen = s.posts.length ? s.posts[s.posts.length - 1].seq : 0;
    // The same for fades and pops: what is drawn now is the look the next change compares with.
    if (this.motion !== "off") {
      if (this.stageNames == null && !this.hist) this.stageNames = s.players.map((m) => m.name);
      if (this.countsSeen == null) this.countsSeen = this.stageCounts();
    }
    const hist = this.hist;
    const held = !hist && this.heldAt ? L.heldSeats(this.heldAt, s.players.map((m) => m.name)) : null;
    const rows = hist
      ? L.historySeats(s.players, this.posts).map((key) => ({ key, item: null, past: true, player: this.player(key) }))
      : held ? held.keys.map((key) => ({ key, item: this.player(key) ?? null }))
      : this.stable("ensemble", s.players, (m) => m.name);
    const conductor = s.ensemble.conductor;
    const W = this.stageW || 900, H = this.stageH || 560;
    const at = held ? this.heldAt : L.seatLayout(rows.map((r) => r.key), conductor, W, H);
    const players = rows.filter((r) => r.key !== conductor).length;
    const selName = this.sel?.kind === "player" ? this.sel.key : null;
    const src = hist ? { needs_you: [], posts: L.postsUpTo(this.posts, hist.at) } : s;
    const now = hist ? hist.at : Date.now();
    const all = L.stageEdges(src, { now });
    const edges = players < 8 ? all : selName ? L.stageEdges(src, { now, only: selName }) : all.filter((e) => e.blocked);
    const z = herdr.settings?.()?.zoom ?? 1; // elements scale with zoom, paint_path takes raw pixels
    const full = this.motion === "full", still = this.motion === "off";
    const kids = [];
    for (const e of edges) {
      const a = at[e.from], b = at[e.to];
      if (!a || !b) continue;
      const others = Object.entries(at).filter(([n]) => n !== e.from && n !== e.to).map(([, p]) => p);
      const { sx, sy, cx: qx, cy: qy, ex, ey } = L.edgeCurve(a, b, others, { w: W, h: H });
      const color = e.blocked ? t.blocked : e.to === selName || e.from === selName ? t.accent : t.muted;
      this.arrow(kids, e, color, z, sx, sy, qx, qy, ex, ey);
      const label = e.blocked ? "needs you" : String(e.count);
      const lx = 0.25 * sx + 0.5 * qx + 0.25 * ex, ly = 0.25 * sy + 0.5 * qy + 0.25 * ey;
      const popped = this.pops.has(`e:${e.from}>${e.to}`);
      kids.push(div().absolute().left(lx - 30).top(ly - 9).w(60).flex().justify_center()
        .child(div().px(5).rounded(8).bg(t.surface ?? t.background).border(1).border_color(popped ? t.accent : color)
          .text_size(10.5).text_color(popped ? t.accent : color).child(label)));
      const ring = this.pop(t, `e:${e.from}>${e.to}`, lx, ly);
      if (ring) kids.push(ring);
    }
    // Halos sit on their own layer that takes no clicks, so a pulse never moves a hit area.
    for (const r of rows) {
      const m = r.item, p = at[r.key];
      if (!m || !p || (m.status !== "working" && m.status !== "blocked")) continue;
      const blocked = m.status === "blocked";
      let halo = div().id(`halo-${m.name}`).absolute().left(p.x - L.SEAT.w / 2 - 6).top(p.y - L.SEAT.h / 2 - 6).w(L.SEAT.w + 12).h(L.SEAT.h + 12)
        .rounded(14).border(2).border_color(blocked ? t.blocked : t.accent).when(blocked, (el) => el.border_dashed());
      if (full) halo = halo.loop("opacity", blocked ? { from: 0.25, to: 1, period: 900 } : { from: 0.15, to: 0.55, period: 2600 });
      else halo = halo.opacity(blocked ? 0.8 : 0.35);
      if (!still) halo = halo.spring("left").spring("top");
      kids.push(halo);
    }
    this.seatAt = at;
    const seat = (name, p, body, extra) => {
      const coming = this.entering.has(name); // first drawn low and clear, then sprung into place
      let el = div().id(`seat-${name}`).absolute().left(p.x - L.SEAT.w / 2).top(p.y - L.SEAT.h / 2 + (coming ? 16 : 0)).w(L.SEAT.w).h(L.SEAT.h)
        .opacity(coming ? 0 : 1);
      if (!still) el = el.spring("left", { response: 450, damping: 0.85 }).spring("top", { response: 450, damping: 0.7 }).transition("opacity", 350);
      return extra(el.child(body));
    };
    for (const r of rows) {
      const m = r.item, p = at[r.key];
      if (!p) continue;
      if (r.past) {
        const sel = selName === r.key;
        kids.push(seat(r.key, p, v_flex().size_full().px(8).py(6).gap(1).rounded(10).cursor_pointer()
          .bg(sel ? t.selected : t.raised).border(1).border_color(sel ? t.accent : t.border)
          .when(!r.player, (el) => el.border_dashed())
          .child(h_flex().gap(5).items_center()
            .child(div().min_w(0).truncate().text_size(12.5).font_semibold().text_color(r.player ? t.foreground : t.dim).child(r.key))
            .when(r.key === conductor, (el) => el.child(div().flex_none().text_size(11).text_color(t.accent).child("♪"))))
          .child(div().text_size(11.5).text_color(t.dim).child(r.player ? (r.key === conductor ? "conductor" : "player") : "no longer here")),
          (el) => el.on_click((_e, cx) => { this.select(sel ? null : { kind: "player", key: r.key }); cx.notify(); })));
        continue;
      }
      if (!m) {
        kids.push(seat(r.key, p, v_flex().size_full().items_center().justify_center().rounded(10).border(1).border_color(t.border).border_dashed()
          .text_size(11.5).text_color(t.dim).child(`${r.key} left`), (el) => el.on_hover((h) => this.rowHover("ensemble", r.key, h))));
        continue;
      }
      const sel = selName === m.name;
      const st = L.statusOf(m.status);
      const body = v_flex().size_full().px(8).py(6).gap(1).rounded(10).cursor_pointer()
        .bg(sel ? t.selected : t.raised).border(1).border_color(sel ? t.accent : t.border).hover((x) => x.bg(sel ? t.selected : t.hover))
        .child(h_flex().gap(5).items_center()
          .child(this.mark(t, m.status, 12.5))
          .child(div().min_w(0).truncate().text_size(12.5).font_semibold().text_color(m.status === "gone" ? t.dim : t.foreground).child(m.name))
          .when(m.conductor, (el) => el.child(div().flex_none().text_size(11).text_color(t.accent).tooltip("Conductor").child("♪"))))
        .child(div().min_w(0).truncate().text_size(11.5).text_color(m.status === "blocked" ? t.blocked : t.muted)
          .child(m.conductor ? `conductor · ${st.word}` : st.word));
      kids.push(seat(m.name, p, body, (el) => el
        .on_hover((h) => this.rowHover("ensemble", r.key, h))
        .on_click((_e, cx) => { this.select({ kind: "player", key: m.name }); this.handle.focus(); cx.notify(); })
        .when(m.undelivered > 0, (x) => x.child(div().absolute().top(-7).right(-7).px(5).rounded(8).bg(t.surface ?? t.background)
          .border(1).border_color(this.pops.has(`q:${m.name}`) ? t.accent : t.border)
          .text_size(10.5).text_color(this.pops.has(`q:${m.name}`) ? t.accent : t.muted).tooltip(`${m.undelivered} cue${m.undelivered > 1 ? "s" : ""} queued`).child(`${m.undelivered} queued`)))));
      const ring = this.pop(t, `q:${m.name}`, p.x + L.SEAT.w / 2 - 28, p.y - L.SEAT.h / 2);
      if (ring) kids.push(ring);
    }
    // A player just removed keeps its seat while it fades; the others spring to their new places.
    if (!hist) for (const [name, p] of this.leaving) {
      if (at[name]) continue;
      kids.push(seat(name, p, v_flex().size_full().px(8).py(6).rounded(10).bg(t.raised).border(1).border_color(t.border)
        .child(div().text_size(12.5).font_semibold().text_color(t.dim).child(name)).child(div().text_size(11.5).text_color(t.dim).child("left")),
      (el) => el.opacity(0)));
    }
    const asks = hist ? 0 : s.needs_you.length;
    kids.push(seat("you", at.you, v_flex().size_full().items_center().justify_center().rounded(10).border(1).border_color(asks ? t.blocked : t.border)
      .child(div().text_size(12.5).font_semibold().text_color(t.foreground).child("You"))
      .child(div().text_size(11).text_color(asks ? t.blocked : t.dim).child(asks ? `${asks} need${asks > 1 ? "" : "s"} you` : "nothing waiting")), (el) => el));
    for (const f of this.flights) {
      const a = at[f.from], b = at[f.to];
      if (!a || !b) continue;
      const p = f.phase ? b : a;
      kids.push(div().id(f.id).absolute().left(p.x - 4).top(p.y - 4).size(8).rounded(4).bg(t.accent).opacity(f.phase ? 0 : 1)
        .transition("left", { duration: f.ms, easing: "ease-out" }).transition("top", { duration: f.ms, easing: "ease-out" })
        .transition("opacity", { duration: 200, delay: f.ms - 100 }));
    }
    const stage = div().id("stage").relative().flex_1().min_w(0).h_full().overflow_hidden()
      .on_hover((h, cx) => this.holdStage("stage", h, cx))
      .on_size_change((px, cx) => {
        const size = L.unzoomed(px, herdr.settings?.()?.zoom);
        if (Math.abs(size.width - this.stageW) <= 1 && Math.abs(size.height - this.stageH) <= 1) return;
        this.stageW = size.width;
        this.stageH = size.height;
        cx.notify();
      })
      .children(s.players.length ? kids : [div().p(14).text_size(12.5).text_color(t.dim).child("No players yet. Add one from Players.")])
      .child(div().absolute().left(12).top(10).text_size(11).text_color(t.dim)
        .child(`${held?.waiting.length ? `${held.waiting.join(", ")} joined; seats move once the pointer leaves · ` : ""}${hist ? `History at ${new Date(hist.at).toTimeString().slice(0, 5)}, statuses hidden · ` : ""}${players >= 8 ? (selName ? `cues to and from ${selName}, 30 minutes before` : "select a seat to see its cues") : hist ? "cues in the 30 minutes before" : "Cues in the last 30 minutes"}`))
      .when(!hist, (el) => el.child(div().absolute().right(12).top(8)
        .child(this.btn(t, "stage-history", "History", (cx) => this.openHistory(cx), { always: true, h: 22, tip: "Replay the cues" }))));
    const side = hist ? (hist.bucket != null ? this.bucketView(t) : null)
      : selName && this.player(selName) ? v_flex().id("stage-side").w(440).h_full().flex_none().border_l(1).border_color(t.border)
        .on_hover((h, cx) => this.holdStage("side", h, cx)).child(this.inspectorView(t)) : null;
    return v_flex().flex_1().min_h(0)
      .child(h_flex().flex_1().min_h(0).child(stage).when(!!side, (el) => el.child(side)))
      .when(!!hist, (el) => el.child(this.historyBar(t)));
  }

  // One card per player; the selected card's terminal, task, leases and diff show in the inspector.
  cardsView(t) {
    const s = this.snap;
    const rows = this.stable("ensemble", s.players, (m) => m.name);
    const idle = new Map(s.needs_you.filter((n) => n.type === "idle").map((n) => [n.player, L.needSince(n)]));
    const add = this.btn(t, "cards-add", "+ Add player", (cx) => { this.drawer = this.drawer === "add" ? null : "add"; cx.notify(); }, { always: true, h: 22 });
    const card = (r) => {
      const m = r.item;
      if (!m) {
        return div().id(`card-${r.key}`).w(250).h(CARD_H).p(10).rounded(8).border(1).border_color(t.border).on_hover((h) => this.rowHover("ensemble", r.key, h))
          .text_size(12).text_color(t.dim).child(`${r.key} left the ensemble`);
      }
      const sel = this.sel?.kind === "player" && this.sel.key === m.name;
      const f = L.cardFacts(m, s);
      const line = (text, color) => div().flex_none().h(17).min_w(0).truncate().text_size(12).text_color(color).child(text);
      return v_flex().id(`card-${m.name}`).w(250).h(CARD_H).p(10).gap(1).rounded(8).cursor_pointer()
        .border(1).border_color(sel ? t.accent : t.border).bg(sel ? t.selected : t.raised).hover((st) => st.bg(sel ? t.selected : t.hover))
        .on_hover((h) => this.rowHover("ensemble", r.key, h))
        .on_click((_e, cx) => { this.select({ kind: "player", key: m.name }); this.compose(m.name, cx, true); })
        .child(h_flex().flex_none().h(20).gap(6).items_center()
          .child(this.mark(t, m.status, 14))
          .child(div().min_w(0).truncate().text_size(13.5).font_semibold().text_color(m.status === "gone" ? t.dim : t.foreground).child(m.name))
          .when(m.conductor, (el) => el.child(div().flex_none().text_size(11).text_color(t.accent).child("♪ conductor"))))
        .child(line(f.sub, t.dim))
        .child(h_flex().flex_none().h(17).gap(6).items_center()
          .child(div().flex_1().min_w(0).truncate().text_size(12).text_color(m.status === "blocked" ? t.blocked : t.muted)
            .child(L.playerLine(m, idle.get(m.name))))
          .when(m.status === "working" && m.progress != null, (el) => el.child(div().flex_none().text_size(11.5).text_color(t.muted).child(L.progressText(m.progress)))))
        .child(line(f.task ?? "No task", f.task ? t.foreground : t.dim))
        .child(line(f.leases ? `Holds ${f.leases}` : "No leases", f.leases ? t.muted : t.dim))
        .when(!!f.queued, (el) => el.child(line(f.queued, t.muted)));
    };
    return v_flex().flex_1().min_h(0)
      .child(h_flex().flex_none().px(12).pt(10).pb(6).gap(8).items_center()
        .child(div().text_size(10.5).font_semibold().text_color(t.dim).child(`PLAYERS (${s.players.length} of ${s.ensemble.max_players ?? 4})`))
        .child(div().flex_1()).child(add))
      .child(s.players.length
        ? div().id("cards").flex_1().min_h(0).overflow_y_scrollbar().track_scroll(this.ensembleScroll)
          .child(h_flex().flex_wrap().items_start().gap(10).px(12).pb(12).children(rows.map(card)))
        : v_flex().px(12).gap(8).items_start().child(div().text_size(12.5).text_color(t.dim).child("No players yet.")).child(add));
  }

  // Each lock with its holder and a countdown; Break asks first, and the holder's name opens its card.
  leaseMeter(t, lease) {
    const share = L.leaseShare(lease);
    return v_flex().w(110).flex_none().gap(3)
      .child(div().text_size(12).text_color(t.muted).child(`${L.leaseLeft(lease.expires)} left`))
      .when(share !== null, el => el.child(div().h(4).w_full().rounded(2).bg(t.border)
        .child(div().h_full().rounded(2).bg(t.working).w(`${share * 100}%`))));
  }

  leasesView(t) {
    const live = this.snap.leases;
    if (!live.length) return div().p(12).text_size(12.5).text_color(t.dim).child("No file locks. Players take one with baton lease before editing shared files.");
    this.ticking = true; // the countdown wants a draw each second
    return v_flex().id("leases").flex_1().min_h(0).overflow_y_scrollbar().children(live.flatMap((l, i) => {
      const holder = this.player(l.player);
      const row = h_flex().id(`lease-${i}`).h(ROW + 6).px(12).gap(10).items_center().border_b(1).border_color(t.border)
        .child(div().w(14).flex_none().text_color(t.muted).child("⚿"))
        .child(div().flex_1().min_w(0).truncate().text_size(12.5).font_family("JetBrains Mono").text_color(t.foreground).child(l.glob))
        .child(h_flex().id(`lease-who-${i}`).flex_none().gap(5).items_center().px(6).py(2).rounded(5).cursor_pointer().hover((st) => st.bg(t.hover))
          .tooltip(`Show ${l.player} in Players`)
          .on_click((_e, cx) => { this.select({ kind: "player", key: l.player }); this.showTab("players"); cx.notify(); })
          .when(!!holder, (el) => el.child(this.mark(t, holder.status, 11.5)))
          .child(div().text_size(12).text_color(t.foreground).child(l.player)))
        .child(this.leaseMeter(t, l))
        .child(this.btn(t, `lease-break-${i}`, "Break…", (cx) => { this.confirmBreak = this.confirmBreak === l.glob ? null : l.glob; cx.notify(); }, { color: t.ansi1, always: true, h: 22 }));
      if (this.confirmBreak !== l.glob) return [row];
      return [row, h_flex().id(`lease-confirm-${i}`).px(12).py(8).gap(8).items_center().bg(t.raised).border_b(1).border_color(t.border)
        .child(div().flex_1().text_size(12).text_color(t.foreground).child(`Break ${l.player}'s lease on ${l.glob}? baton tells ${l.player} on the board, and anyone may edit those files again.`))
        .child(this.btn(t, `lease-break-yes-${i}`, "Break", (cx) => { this.confirmBreak = null; this.act([L.leaseBreakArgs(this.shownEnsemble, l.glob)], cx); }, { solid: true }))
        .child(this.btn(t, `lease-break-no-${i}`, "Cancel", (cx) => { this.confirmBreak = null; cx.notify(); }, { always: true }))];
    }));
  }

  tabBody(t, narrow) {
    switch (this.tab) {
      case "overview": return this.overviewView(t, narrow);
      case "cues": return this.cuesTab(t, narrow);
      case "players":
        if (narrow) return v_flex().flex_1().min_h(0).child(this.ensembleView(t, true)).child(this.inspectorView(t));
        return h_flex().flex_1().min_h(0).items_start()
          .child(v_flex().flex_1().min_w(0).h_full().child(this.cardsView(t)).child(this.composerView(t)))
          .child(v_flex().w(440).h_full().flex_none().border_l(1).border_color(t.border).child(this.inspectorView(t)));
      case "tasks": return narrow ? v_flex().flex_1().min_h(0).child(this.taskEntry(t)).child(this.tasksView(t)) : this.taskBoard(t);
      case "leases": return this.leasesView(t);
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
    let body;
    if (!s && !this.err) body = div().p(14).text_size(12.5).text_color(t.dim).child("Reading the ensemble…");
    else if (!s) body = div().p(14).text_size(12.5).text_color(t.dim).child("The view will fill in once baton answers.");
    else if (!s.ensemble && this.err) body = div().p(14).text_size(12.5).text_color(t.dim).child("The ensemble shows here again once baton answers.");
    else if (!s.ensemble) body = this.emptyView(t);
    else if (this.focusMode) body = this.focusView(t);
    else body = v_flex().flex_1().min_h(0).child(this.tabBar(t, narrow)).child(this.strip(t))
      .when(s.snoozed?.length > 0, el => el.child(this.snoozedView(t))).child(this.tabBody(t, narrow));
    const drawer = s || ["menu", "settings", "help"].includes(this.drawer) ? this.drawerView(t) : null;
    const floatingDrawer = ["menu","ensembles"].includes(this.drawer);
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
      .when(!!this.notice, (el) => el.child(this.banner(t, "notice", this.notice, "", () => { this.notice = null; })))
      .when(!!drawer && !floatingDrawer,el => el.child(drawer))
      .child(body)
      .when(!!drawer && floatingDrawer,el => el.child(drawer.absolute().top(this.full ? 52 : 62).right(12).w(280)));
  }

  render() {
    if (this.answerPosts !== this.posts) {
      this.answerPosts = this.posts;
      this.answers = new Map();
      for (const p of this.posts) if (p.answers) this.answers.set(p.answers, p.choice);
    }
    const tokens = theme();
    const t = { ...tokens, amber: tokens.blocked };
    if (this.full) return this.fullView(t);
    const narrow = this.width < L.NARROW;
    const s = this.snap;
    // Only an inspector drawn in this frame may ask for a peek; anything else stops the poll.
    this.peekWant = new Set();
    this.previewing = false;
    this.ticking = false;
    // Wide, forms open in the right column so the lists keep their place.
    const formOpen = ["add", "settings"].includes(this.drawer) && !narrow && !!s?.ensemble;
    let body;
    if (!s && !this.err) body = div().p(14).text_size(12.5).text_color(t.dim).child("Reading the ensemble…");
    else if (!s) body = div().p(14).text_size(12.5).text_color(t.dim).child("The panel will fill in once baton answers.");
    else if (!s.ensemble && this.err) body = div().p(14).text_size(12.5).text_color(t.dim).child("The ensemble shows here again once baton answers.");
    else if (!s.ensemble) body = this.emptyView(t);
    else if (this.focusMode) body = this.focusView(t);
    else if (narrow) {
      body = v_flex().flex_1().min_h(0)
        .child(this.needsView(t, true))
        .child(this.ensembleView(t, true))
        .child(this.sidebarTasks(t))
        .child(this.boardView(t).min_h(90))
        .child(this.composerView(t));
    } else {
      const left = Math.max(260, Math.min(380, Math.round(this.width * 0.33)));
      const right = Math.max(240, Math.min(360, Math.round(this.width * 0.27)));
      this.compact = left < 330;
      body = h_flex().flex_1().min_h(0).items_start()
        .child(v_flex().w(left).h_full().flex_none().border_r(1).border_color(t.border)
          .child(this.needsView(t, false))
          .child(this.ensembleView(t, false))
          .child(this.sidebarTasks(t)))
        .child(v_flex().flex_1().min_w(0).h_full()
          .child(this.boardView(t))
          .child(this.composerView(t)))
        .child(v_flex().w(right).h_full().flex_none().border_l(1).border_color(t.border)
          .child(formOpen ? this.drawerView(t) : this.inspectorView(t)));
    }
    // Menu, Settings and keys work before baton answers, so a wrong hub or baton path can be fixed.
    const drawer = !formOpen && (s || ["menu", "settings", "help"].includes(this.drawer)) ? this.drawerView(t) : null;
    const floatingDrawer = ["menu","ensembles"].includes(this.drawer);
    return v_flex().id("maestro-root").relative().size_full().bg(t.surface ?? t.background).text_color(t.foreground)
      .track_focus(this.handle)
      .on_key_down((e, cx) => this.onKey(e, cx))
      .on_size_change((px, cx) => {
        const size = L.unzoomed(px, herdr.settings?.()?.zoom);
        if (Math.abs(size.width - this.width) <= 1) return;
        // The board is a new element in the other layout; keep it at the end if it was there.
        if (size.width < L.NARROW !== this.width < L.NARROW && !this.unseen) this.scrollToEnd = true;
        this.width = size.width;
        cx.notify();
      })
      .when(!this.focusMode,el => el.child(this.header(t)))
      .when(!!this.err, (el) => el.child(this.banner(t, "err", this.err.text, this.err.fix)))
      .when(!!this.err && !!this.doc.problems, (el) => el.child(this.doctorView(t)))
      .when(!!this.notice, (el) => el.child(this.banner(t, "notice", this.notice, "", () => { this.notice = null; })))
      .when(!!drawer && !floatingDrawer,el => el.child(drawer))
      .child(body)
      .when(!!drawer && floatingDrawer,el => el.child(drawer.absolute().top(this.full ? 52 : 62).right(12).w(280)));
  }
}
