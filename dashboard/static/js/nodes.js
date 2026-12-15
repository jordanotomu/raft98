// One window per node.

import { h, $, text, attr, plural, list } from "./dom.js";
import { hydrate, setIcon } from "./icons.js";
import { termClass } from "./terms.js";
import { state, on, send, node } from "./state.js";
import { manage, retitle } from "./wm.js";
import { attempt, message, whatsThis } from "./dialogs.js";
import { openProperties } from "./properties.js";

const COLUMNS = 9; // log entries shown; the same ones in every window

const FACE = { follower: "follower", candidate: "candidate", leader: "leader", down: "down" };
export const ROLE = { follower: "Follower", candidate: "Candidate", leader: "Leader", down: "Stopped" };

const panels = [];

export function createNodes(container, count) {
  for (let id = 1; id <= count; id++) panels.push(createNode(container, id));
  on("frame", render);
  on("connection", render);
  render();
}

function createNode(container, id) {
  const el = $("#node-window").content.firstElementChild.cloneNode(true);
  el.id = `node-${id}`;
  container.append(el);
  hydrate(el);
  const f = {};
  for (const e of el.querySelectorAll("[data-f]")) f[e.dataset.f] = e;
  const strip = $(".strip", el);
  const cells = Array.from({ length: COLUMNS }, () => {
    const cell = h("span", null, h("i"), h("b"), h("u"), h("u"));
    strip.append(cell);
    return cell;
  });
  const power = $("[data-do=power]", el);
  power.addEventListener("click", () => attempt(send(node(id).up ? "crash" : "restart", { node: id })));
  $("[data-do=log]", el).addEventListener("click", () => openProperties(id, "Log"));
  $("[data-do=properties]", el).addEventListener("click", () => openProperties(id));
  manage(el, {
    title: `Node ${id}`, short: `Node ${id}`, icon: "follower",
    onHelp: whatsThis,
    onClose: () => confirmEnd(id),
  });
  return { id, el, f, strip, cells, power, waiting: $(".waiting", el), buttons: el.querySelectorAll(".node-buttons button"), face: $(".node-face", el), top: $(".node-top", el), stop: $(".stop", el), bar: $(".bar > div", el), blocks: blocksIn($(".bar", el)) };
}

// How many 8-pixel blocks fit in a progress bar, kept up to date.
function blocksIn(bar) {
  const n = { count: 1 };
  new ResizeObserver(() => (n.count = Math.max(1, Math.floor((bar.clientWidth - 2) / 8)))).observe(bar);
  return n;
}

// Closing a window ends its program, so closing a node crashes it. The window
// stays, to show what the crash left behind.
async function confirmEnd(id) {
  if (!node(id).up) {
    await message({ title: `Node ${id}`, icon: "down-32", body: [`Node ${id} has already stopped. Its window stays open so you can restart it.`] });
    return false;
  }
  const answer = await message({
    title: `Node ${id}`,
    body: [`End node ${id}?`, "The process stops at once. What it holds only in memory is lost. Its disk survives."],
    buttons: ["Crash", "Cancel"],
  });
  if (answer === "Crash") attempt(send("crash", { node: id }));
  return false;
}

function render() {
  for (const p of panels) {
    p.waiting.hidden = state.timing !== null;
    p.buttons.forEach((b) => (b.disabled = !state.connected));
    if (!state.timing) {
      p.top.hidden = p.stop.hidden = true;
      retitle(p.el.id, `Node ${p.id} - Connecting`, "hourglass");
      text(p.f.status, "Waiting for the first update");
    }
  }
  if (!state.timing) return;
  const end = Math.max(COLUMNS, ...state.nodes.map((n) => n.lastIndex));
  const first = end - COLUMNS + 1;
  for (const p of panels) renderNode(p, node(p.id), first);
}

function renderNode(p, n, first) {
  retitle(p.el.id, `Node ${n.id} - ${state.connected ? ROLE[n.role] : "No connection"}`, FACE[n.role]);
  p.el.classList.toggle("stale", !state.connected);
  attr(p.el, "data-role", n.role);
  p.top.hidden = !n.up;
  p.stop.hidden = n.up;
  text(p.power, n.up ? "Crash" : "Restart");
  if (n.up) renderRunning(p, n);
  else {
    text(p.stop, [
      `Node ${n.id} has stopped.`,
      `Memory: lost`,
      `Disk: term ${n.term}, ${n.votedFor ? `vote ${n.votedFor}` : "no vote"}, log to ${n.lastIndex}`,
    ].join("\n"));
  }
  text(p.f.status, state.connected ? sentence(n) : `Was ${n.role} when last heard from`);
  text(p.f.side, state.split ? `Side ${"AB"[state.sides[n.id - 1]]}` : "");
  renderStrip(p, n, first);
}

function renderRunning(p, n) {
  setIcon(p.face, `${FACE[n.role]}-32`);
  text(p.f.term, n.term);
  text(p.f.vote, n.votedFor ? (n.votedFor === n.id ? "itself" : `node ${n.votedFor}`) : "nobody");
  text(p.f.commit, n.commit);
  text(p.f.last, n.lastIndex);
  const leads = n.role === "leader";
  const tick = state.timing.tickMs;
  const limit = leads ? state.timing.electionMinMs : n.electionTimeout * tick;
  const elapsed = Math.min(limit, n.electionElapsed * tick);
  text(p.f["timer-name"], leads ? "Majority check" : "Election timer");
  text(p.f["timer-text"], `${elapsed} of ${limit} ms`);
  // Whole blocks only, like the progress bars of the period.
  const width = `${Math.floor((elapsed / limit) * p.blocks.count) * 8}px`;
  if (p.bar.style.width !== width) p.bar.style.width = width;
}

const majority = () => Math.floor(state.nodes.length / 2) + 1;

/** What a node is doing, in words. */
export function sentence(n) {
  switch (n.role) {
    case "leader": {
      const followers = state.nodes.filter((o) => o.up && o.role === "follower" && o.leader === n.id && o.term === n.term).length;
      return `Followed by ${plural(followers, "node")}`;
    }
    case "candidate":
      return `Has ${plural(n.votes?.length ?? 1, "vote")}, needs ${majority()}`;
    case "down":
      return "Not running";
  }
  return n.leader ? `Follows node ${n.leader}` : "Knows no leader";
}

function renderStrip(p, n, first) {
  const words = [];
  p.cells.forEach((cell, k) => {
    const index = first + k;
    let kind = "";
    let term = 0;
    let entry;
    if (index <= n.snapIndex) kind = "folded";
    else if (index <= n.lastIndex && index >= n.first) {
      entry = n.tail[index - n.first];
      term = entry.t;
      kind = index <= n.commit || !n.up ? "committed" : "pending";
      // A stopped node does not remember what was committed; its disk only
      // holds entries. Anything the others have committed is still right.
      if (!n.up && !settled(index, term)) kind = "pending";
    }
    // Four-digit indexes need two columns each.
    text(cell.firstChild, index < 1000 || (index - first) % 2 === 0 ? index : "");
    text(cell.children[1], term || "");
    text(cell.children[2], entry?.k ?? "");
    text(cell.children[3], entry?.d ? "gone" : (entry?.v ?? ""));
    attr(cell, "data-tip", entry ? describe(index, entry, kind) : "");
    const cls = `${kind} ${termClass(term)}`.trim();
    if (cell.className !== cls) cell.className = cls;
    if (kind === "pending") words.push(`entry ${index}, term ${term}, not committed`);
  });
  attr(p.strip, "aria-label", `Log through entry ${n.lastIndex}. ${n.snapIndex ? `Snapshot through ${n.snapIndex}. ` : ""}${words.join(". ") || "Nothing uncommitted"}`);
}

function describe(index, e, kind) {
  const what = e.k === undefined ? "the empty entry a leader opens its term with" : e.d ? `delete ${e.k}` : `put ${e.k}=${e.v ?? ""}`;
  return `Entry ${index}, written in term ${e.t}: ${what}. ${kind === "committed" ? "Committed." : "Not committed."}`;
}

function settled(index, term) {
  return state.nodes.some((o) => o.up && index <= o.commit && (index <= o.snapIndex || o.tail[index - o.first]?.t === term));
}

/** One line about the whole cluster. */
export function summary() {
  const up = state.nodes.filter((n) => n.up);
  const lead = up.filter((n) => n.role === "leader");
  if (up.length === 0) return "Every node has stopped.";
  if (lead.length === 0) return up.length < majority() ? `Only ${plural(up.length, "node")} running. No majority.` : "No leader right now.";
  const top = lead.sort((a, b) => b.term - a.term)[0];
  if (lead.length > 1) return `Node ${top.id} leads term ${top.term}. ${list(lead.slice(1).map((n) => n.id)).replace(/^n/, "N")} has not noticed.`;
  return `Node ${top.id} leads term ${top.term}. Committed: ${top.commit}.`;
}
