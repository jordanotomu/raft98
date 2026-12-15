// The kit page: every component in every state, drawn by the same code as the
// dashboard from one made-up frame.

import { h, $ } from "./dom.js";
import { icon, names, hydrate } from "./icons.js";
import { receive } from "./state.js";
import { initWindows, activate } from "./wm.js";
import { createNodes } from "./nodes.js";
import { opRow } from "./client.js";
import { HELP } from "./dialogs.js";

initWindows($("#tasks"), () => {});
createNodes($("#nodes"), 5);

const n = (id, role, more) => ({
  id, role, up: role !== "down", term: 9, votedFor: 1, leader: 1, commit: 41, applied: 41, lastIndex: 43, lastTerm: 9,
  snapIndex: 33, snapTerm: 6, electionElapsed: 7, electionTimeout: 22, first: 34, terms: [6, 6, 7, 7, 7, 8, 8, 9, 9, 9], ...more,
});
const frame = {
  full: true, seq: 0, t: 1234, speed: 0, running: false, split: true, sides: [0, 0, 0, 1, 1], loss: 0, autoWrite: false,
  timing: { tickMs: 10, electionMinMs: 150, electionMaxMs: 290, heartbeatMs: 50, delayMinMs: 12, delayMaxMs: 28, snapshotEvery: 20 },
  nodes: [
    n(1, "leader", { electionElapsed: 10, votes: [1, 2, 3] }),
    n(2, "follower"),
    n(3, "follower", { commit: 36, lastIndex: 38, terms: [6, 6, 7, 7, 7], snapIndex: 0, first: 34, electionElapsed: 0 }),
    n(4, "candidate", { term: 10, votedFor: 4, leader: 0, votes: [4], commit: 38, electionElapsed: 22, terms: [6, 6, 7, 7, 7, 8, 8, 8], lastIndex: 41 }),
    n(5, "down", { term: 8, votedFor: 0, leader: 0, commit: 0, snapIndex: 0, lastIndex: 41, terms: [6, 6, 7, 7, 7, 8, 8, 8] }),
  ],
};
receive(frame);
setTimeout(() => receive(frame), 50); // again, now that the timers know their width
activate("node-1");

const bar = (blocks) => h("div.bar", null, h("div", { style: `width:${blocks * 8}px` }));
const cell = (cls, term) => h(`span.${cls}`, null, h("i", null, "41"), h("b", null, term));
const strip = (c) => h("div.strip", { style: "grid-template-columns: 22px; width: 26px" }, c);
$("#kit-states").append(
  ...[["Timer 0", bar(0)], ["Timer half", bar(11)], ["Timer full", bar(40)],
    ["Committed", strip(cell("committed.t3", 3))], ["Pending", strip(cell("pending.t3", 3))],
    ["Folded", strip(cell("folded", ""))], ["Missing", strip(cell("none", ""))]]
    .map(([name, el]) => h("div.sample", null, h("span", null, name), el)));

$("#kit-terms").append(
  h("div.swatches", null, [1, 2, 3, 4, 5, 6, 7, 8].map((t) => h(`span.t${t}`, null, String(t)))), h("br"),
  h("ul.menu", { role: "menu", "aria-label": "Sample" }, [["Open", ""], ["Chosen", "true"], ["Not available", null]].map(([t, on]) =>
    h("li", { role: "none" }, h("button", { type: "button", role: "menuitem", "aria-expanded": on || undefined, "aria-haspopup": on ? "menu" : undefined, disabled: on === null }, icon("windows"), h("span", null, t), h("span.more")))), h("li", { role: "separator" })), h("br"),
  h("div.tip", null, HELP.vote));

$("#kit-ops").append(...[
  { op: "put color=teal", state: "waiting", node: 3, detail: "Waiting for node 3" },
  { op: "put color=teal", state: "done", node: 1, ms: 84, detail: "Committed as entry 43." },
  { op: "get color", state: "refused", node: 2, ms: 40, detail: "Node 2 is not the leader. It says to ask node 1." },
  { op: "put color=red", state: "unknown", node: 4, ms: 700, detail: "No answer in 700 ms. It may or may not take effect." },
].map(opRow));

$("#kit-icons").append(...names.map((name) => h("figure", null, icon(name), h("figcaption", null, name))));
hydrate();
$("#focused").focus({ focusVisible: true, preventScroll: true });
