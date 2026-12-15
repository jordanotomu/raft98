// "Try this": three failures to cause, with what to watch for. Every action
// goes through the same commands as the buttons, and every result is read off
// the live cluster, so nothing here can claim something that did not happen.

import { h, list } from "./dom.js";
import { icon } from "./icons.js";
import { state, on, send, leader, node } from "./state.js";
import { message } from "./dialogs.js";

const majority = () => Math.floor(state.nodes.length / 2) + 1;
const others = (id) => state.nodes.filter((n) => n.id !== id);
const write = (value, to = 0) => send("op", { node: to, op: { kind: "put", key: "color", value } });
const op = (id) => state.ops.find((o) => o.id === id);
const termAt = (n, index) => (index >= n.first ? n.tail[index - n.first]?.t : undefined);
const ms = (from) => Math.round(state.t - from);

// A step: what to read, the button that acts, what to watch for while it
// plays out, when it is over, and what happened.
const SCENARIOS = [
  {
    icon: "leader-32",
    name: "Crash the leader",
    blurb: "The others notice and elect a new one.",
    steps: [
      {
        start: (c) => (c.old = leader().id),
        text: (c) => [`Node ${c.old} is the leader. Its heartbeats, the hearts, keep resetting the election timers on the other four.`, "Crash it and the hearts stop."],
        button: (c) => `Crash node ${c.old}`,
        act: async (c) => {
          c.at = state.t;
          c.term = leader().term;
          await send("crash", { node: c.old });
        },
        watch: () => "Watch the election timers fill. The first to run out asks for votes.",
        until: () => leader() !== undefined,
        result: (c) => {
          const l = leader();
          c.next = l.id;
          return `Node ${l.id} leads term ${l.term}, elected by ${list(l.votes ?? [])}. The cluster was without a leader for about ${ms(c.at)} ms.${l.term > c.term + 1 ? " It took more than one try: when nodes stand at the same time, the votes can split." : ""}`;
        },
      },
      {
        text: (c) => [`Node ${c.old} is still down. Three of five nodes make a majority, so the cluster should accept writes without it.`],
        button: () => "Write color = green",
        act: async (c) => (c.op = (await write("green")).id),
        watch: () => "The envelope goes to the leader, the new entry goes to the followers, and the leader answers once a majority has it.",
        until: (c) => op(c.op)?.state !== "waiting",
        result: (c) => (op(c.op).state === "done" ? `Committed as entry ${op(c.op).index} in ${op(c.op).ms} ms, with a node down.` : op(c.op).detail),
      },
      {
        start: (c) => (c.had = node(c.old).lastIndex),
        text: (c) => [`Node ${c.old} still has its log through entry ${c.had} on disk, and still believes in term ${node(c.old).term}.`],
        button: (c) => `Restart node ${c.old}`,
        act: (c) => send("restart", { node: c.old }),
        watch: () => "It comes back as a follower, learns the new term from the first message it gets, and is sent what it missed.",
        until: (c) => node(c.old).up && leader() && node(c.old).leader === leader().id && node(c.old).commit >= leader().commit - 1 && node(c.old).commit > c.had,
        result: (c) => `Node ${c.old} follows node ${node(c.old).leader} in term ${node(c.old).term} and has caught up to entry ${node(c.old).commit}. Nothing that was committed is gone.`,
      },
    ],
  },
  {
    icon: "candidate-32",
    name: "Cut the leader off",
    blurb: "Two leaders at once, but only one can commit.",
    setup: () => send("autowrite", { on: false }),
    restore: () => send("autowrite", { on: true }),
    steps: [
      {
        start: (c) => {
          c.old = leader().id;
          c.buddy = others(c.old)[0].id;
          c.rest = others(c.old).map((n) => n.id).filter((id) => id !== c.buddy);
        },
        text: (c) => [`Split the network: node ${c.old}, the leader, and node ${c.buddy} on side A, the other three on side B.`, `At the same moment a client that can still reach node ${c.old} writes color = red there.`],
        button: () => "Split, and write color = red",
        act: async (c) => {
          const l = leader();
          c.old = l.id;
          c.index = l.lastIndex + 1;
          c.term = l.term;
          await send("partition", { sides: state.nodes.map((n) => (n.id === c.old || n.id === c.buddy ? 0 : 1)) });
          c.op = (await write("red", c.old)).id;
        },
        watch: (c) => `Entry ${c.index ?? "for red"} appears on side A as an outlined cell: stored, but not committed. Two nodes are not a majority. Meanwhile side B stops hearing from node ${c.old}.`,
        until: (c) => op(c.op)?.state !== "waiting" && leader() && c.rest.includes(leader().id) && leader().commit >= c.index,
        result: (c) => {
          c.next = leader().id;
          return `The client never got an answer for red. Side B elected node ${c.next} for term ${leader().term}. Node ${c.old} ${node(c.old).role === "leader" ? "still thinks it leads" : "gave up leading when no majority answered it"}.`;
        },
      },
      {
        start: (c) => (c.next = leader().id),
        text: () => ["Side B has three of the five nodes. Write there."],
        button: (c) => `Write color = blue to node ${c.next}`,
        act: async (c) => (c.op2 = (await write("blue", c.next)).id),
        watch: () => "Three nodes store it, and that is enough.",
        until: (c) => op(c.op2)?.state !== "waiting",
        result: (c) => (op(c.op2).state === "done" ? `Committed as entry ${op(c.op2).index}. Now compare entry ${c.index} in the five windows: the two sides have different terms there. Only side B's is committed.` : op(c.op2).detail),
      },
      {
        text: () => ["Both sides have written to the same stretch of the log. Join them again and see which version survives."],
        button: () => "Heal the network",
        act: () => send("heal"),
        watch: () => "The side with the more complete log wins. The other side's entries are refused, backed up past and replaced.",
        until: (c) => leader() && !state.split && state.nodes.every((n) => n.commit >= (op(c.op2)?.index || c.index) && (termAt(n, c.index) ?? 0) !== c.term),
        result: (c) => `All five nodes agree. Red is gone from nodes ${Math.min(c.old, c.buddy)} and ${Math.max(c.old, c.buddy)}. No client was ever told it was saved, so no promise was broken.`,
      },
      {
        text: () => ["Ask the cluster."],
        button: () => "Read color",
        act: async (c) => (c.op3 = (await send("op", { node: 0, op: { kind: "get", key: "color" } })).id),
        watch: () => "Before it answers, the leader checks with a majority that it still leads. Otherwise a leader that had been cut off could return old data.",
        until: (c) => op(c.op3)?.state !== "waiting",
        result: (c) => op(c.op3).detail,
      },
    ],
  },
  {
    icon: "down-32",
    name: "Leave a node behind",
    blurb: "It misses more than the log still holds.",
    setup: () => send("autowrite", { on: true }),
    steps: [
      {
        start: (c) => (c.id = others(leader().id).at(-1).id),
        text: (c) => [`Stop node ${c.id}, a follower. The others carry on without it.`],
        button: (c) => `Crash node ${c.id}`,
        act: (c) => send("crash", { node: c.id }),
        watch: () => "",
        until: (c) => !node(c.id).up,
        result: (c) => {
          c.had = node(c.id).lastIndex;
          return `Node ${c.id} stopped with entries through ${c.had} on its disk.`;
        },
      },
      {
        text: (c) => [`Logs cannot grow forever. After every ${state.timing.snapshotEvery} entries a node saves its data as a snapshot and drops those entries, the checkered cells.`, `Let time run faster until the leader has dropped what node ${c.id} needs.`],
        button: () => "Run faster",
        act: async (c) => {
          c.speed = state.speed;
          await send("speed", { value: Math.max(state.speed, 1 / 4) });
        },
        watch: (c) => `Waiting for the leader to fold up entry ${c.had + 1}, the next one node ${c.id} needs.`,
        until: (c) => leader() && leader().snapIndex > c.had,
        after: (c) => send("speed", { value: c.speed }),
        result: (c) => `The leader's log now starts at entry ${leader().snapIndex + 1}. Node ${c.id} needs entry ${c.had + 1}, which no longer exists as a log entry.`,
      },
      {
        text: (c) => [`Bring node ${c.id} back. The leader cannot send it the entries it missed.`],
        button: (c) => `Restart node ${c.id}`,
        act: (c) => send("restart", { node: c.id }),
        watch: () => "The leader sends a snapshot instead, the floppy disk: all the data as of one entry. After that, ordinary entries again.",
        until: (c) => node(c.id).up && node(c.id).snapIndex > c.had && leader() && node(c.id).commit >= leader().commit - 1,
        result: (c) => `Node ${c.id} loaded a snapshot through entry ${node(c.id).snapIndex} and has caught up to entry ${node(c.id).commit}.`,
      },
    ],
  },
];
let root;
let run = 0; // increases whenever the guide moves on, to cancel old waits

export function initGuide(el) {
  root = el;
  showList();
}

export const scenarioNames = SCENARIOS.map((s) => s.name);

export function showList() {
  run++;
  root.replaceChildren(
    h("p.guide-intro", null, "Pick one. Each takes about a minute and uses the same controls you have."),
    h("ul.guide-list.field-border", null, SCENARIOS.map((s, i) =>
      h("li", null, h("button", { type: "button", onclick: () => begin(i) }, icon(s.icon), h("b", null, s.name), h("span", null, s.blurb))))),
  );
}

/** Resolves once cond() holds, or false if the guide has moved on. */
function wait(cond, me) {
  return new Promise((resolve) => {
    const check = () => {
      if (me !== run) done(false);
      else if (cond()) done(true);
    };
    const done = (v) => {
      frameHooks.delete(check);
      resolve(v);
    };
    frameHooks.add(check);
    check();
  });
}
const frameHooks = new Set();
on("frame", () => [...frameHooks].forEach((f) => f()));

export async function begin(i) {
  const me = ++run;
  const s = SCENARIOS[i];
  const c = {};
  const page = h("div.guide-page.field-border", { tabIndex: 0, role: "region", "aria-label": s.name });
  const next = h("button.default", { type: "button", disabled: true }, "Next >");
  const progress = h("span.grow");
  const leave = async () => {
    if (me !== run) return;
    showList();
    try {
      await s.restore?.();
    } catch {
      // Nothing to restore if the demo is gone.
    }
    root.querySelectorAll(".guide-list button")[i].focus();
  };
  root.replaceChildren(page, h("div.guide-buttons", null, progress, h("button", { type: "button", onclick: leave }, "Cancel"), next));

  const say = (...children) => {
    page.append(...children);
    page.scrollTop = page.scrollHeight;
  };
  const note = (name, words) => h("div.result", null, icon(name), h("p", null, words));
  const pressed = () => new Promise((resolve) => (next.onclick = resolve));

  try {
    page.replaceChildren(h("h3", null, s.name), note("hourglass", "Getting the cluster ready: all five nodes running, one leader."));
    await send("run", { on: true });
    await send("loss", { value: 0 });
    if (state.split) await send("heal");
    for (const n of state.nodes) if (!n.up) await send("restart", { node: n.id });
    await s.setup?.();
    const ready = () => {
      const l = leader();
      return l && !state.split && l.commit > 0 && state.nodes.every((n) => n.up && n.term === l.term && n.leader === l.id && n.commit === l.commit && n.lastIndex === l.lastIndex);
    };
    if (!(await wait(ready, me))) return;

    for (const [k, step] of s.steps.entries()) {
      // Something else may have gone wrong since the last step.
      if (!(await wait(() => leader() !== undefined, me))) return;
      step.start?.(c);
      progress.textContent = `Step ${k + 1} of ${s.steps.length}`;
      next.textContent = "Next >";
      next.disabled = true;
      const act = h("button.default", { type: "button" }, step.button(c));
      page.replaceChildren(h("h3", null, s.name), ...step.text(c).map((p) => h("p", null, p)), h("div", null, act));
      page.scrollTop = 0;
      await new Promise((resolve) => (act.onclick = resolve));
      if (me !== run) return;
      act.disabled = true;
      if (!state.running) await send("run", { on: true });
      await step.act(c);
      const watching = note("hourglass", step.watch(c) || "Waiting");
      const stuck = h("p", { hidden: true }, `This needs ${majority()} running nodes that can reach each other. Restart some, heal the network, or cancel.`);
      say(watching, stuck);
      const over = await wait(() => {
        stuck.hidden = largestSide() >= majority();
        return step.until(c);
      }, me);
      if (!over) return;
      await step.after?.(c);
      stuck.remove();
      const watched = step.watch(c);
      if (watched) watching.replaceWith(h("p", null, watched));
      else watching.remove();
      say(note("tick", step.result(c)));
      const last = k === s.steps.length - 1;
      next.textContent = last ? "Finish" : "Next >";
      next.disabled = false;
      next.focus({ preventScroll: true });
      await pressed();
      if (me !== run) return;
    }
    await leave();
  } catch (err) {
    if (me !== run) return;
    showList();
    message({ title: "Try this", body: [err.message] });
  }
}

function largestSide() {
  const sizes = [0, 0];
  for (const n of state.nodes) if (n.up) sizes[state.split ? state.sides[n.id - 1] : 0]++;
  return Math.max(...sizes);
}
