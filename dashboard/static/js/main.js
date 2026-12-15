// Puts the desktop together.

import { h, $, text } from "./dom.js";
import { hydrate, malformed } from "./icons.js";
import { state, on, connect, send, leader } from "./state.js";
import { initWindows, manage, open, activate } from "./wm.js";
import { popup, isOpen, dismiss } from "./menu.js";
import { message, attempt, initTips } from "./dialogs.js";
import { createNodes, summary } from "./nodes.js";
import { initWire, invalidate, buildLegend } from "./wire.js";
import { initLog } from "./log.js";
import { initClient } from "./client.js";
import { initControls } from "./controls.js";
import { initGuide, begin, scenarioNames } from "./guide.js";
import { arrange } from "./layout.js";

if (malformed.length) console.error("malformed icons:", malformed);

hydrate();
initWindows($("#tasks"), invalidate);
createNodes($("#nodes"), 5);
for (const el of document.querySelectorAll("#desktop > .window")) {
  manage(el, { title: el.dataset.title, icon: el.dataset.icon, resize: "resize" in el.dataset, above: el.id === "w-readme", closed: "closed" in el.dataset || "phoneOnly" in el.dataset, home: "closed" in el.dataset || "phoneOnly" in el.dataset ? false : undefined });
}
$("#w-map").hidden = false; // shown by the stylesheet on phones only
$("#w-readme").hidden = !matchMedia("(max-width: 899px)").matches;
buildLegend($("#legend"));
initGuide($("#guide"));
initClient();
initControls();
initLog();
initWire();
initTips();
arrange();
activate("w-guide");
let placed = false;
on("full", () => {
  // Node windows only have their real height once they have something to show.
  if (!placed) requestAnimationFrame(() => (arrange(), invalidate()));
  placed = true;
});
addEventListener("resize", () => {
  arrange();
  invalidate();
});
document.fonts?.ready.then(() => {
  arrange();
  invalidate();
});

for (const b of document.querySelectorAll("[data-open]")) b.addEventListener("click", () => open(b.dataset.open));

// ---- Start menu ----
const start = $("#start");
start.addEventListener("click", () => {
  if (isOpen()) return dismiss();
  const r = start.getBoundingClientRect();
  start.setAttribute("aria-expanded", "true");
  const phone = document.body.classList.contains("phone");
  const go = (id) => () => {
    open(id);
    if (phone) document.getElementById(id).scrollIntoView();
  };
  popup([
    { text: "Try this", icon: "guide", items: scenarioNames.map((name, i) => ({ text: name, icon: ["leader", "candidate", "down"][i], run: () => { go("w-guide")(); begin(i); } })) },
    { text: "Windows", icon: "windows", items: [
      { text: "Client", icon: "mail", run: go("w-client") },
      { text: "Event log", icon: "log", run: go("w-log") },
      { text: "Messages", icon: "legend", run: go("w-legend") },
      { text: "Time and network", icon: "clock", run: go("w-controls") },
      { text: "Try this", icon: "guide", run: go("w-guide") },
      null,
      ...state.nodes.map((n) => ({ text: `Node ${n.id}`, icon: n.role, run: go(`node-${n.id}`) })),
    ] },
    { text: "What is Raft", icon: "readme", run: go("w-readme") },
    { text: "The Raft paper", icon: "link", run: () => window.open("https://raft.github.io/raft.pdf", "_blank", "noreferrer") },
    { text: "Put windows back", icon: "windows", disabled: phone, run: () => { arrange(true); invalidate(); } },
    null,
    { text: "Shut Down...", icon: "shutdown", run: shutDown },
  ], { x: r.left, y: r.top, above: true, from: start, className: "start large", onClose: () => start.setAttribute("aria-expanded", "false") });
});

async function shutDown() {
  const choice = (value, label, checked) => {
    const id = `shutdown-${value}`;
    return h("div", null, h("input", { type: "radio", name: "shutdown", id, value, checked }), h("label", { htmlFor: id }, label));
  };
  const choices = h("div.choices", { role: "radiogroup", "aria-label": "Shut down" },
    choice("crash", "Crash all five nodes", true),
    choice("restart", "Restart the nodes that are down"),
    choice("reset", "Start over with a new, empty cluster"));
  const answer = await message({ title: "Shut Down Cluster", icon: "shutdown-32", body: ["What do you want to do?", choices], buttons: ["OK", "Cancel"] });
  if (answer !== "OK") return;
  const pick = choices.querySelector("input:checked").value;
  if (pick === "reset") return attempt(send("reset"));
  for (const n of state.nodes) {
    if (n.up === (pick === "crash")) await attempt(send(pick, { node: n.id }));
  }
}

// ---- Status for people and screen readers ----
let said = "";
on("frame", () => {
  text($("#map-status"), summary());
  const l = leader();
  const now = l ? `Node ${l.id} leads term ${l.term}` : "No leader";
  if (now !== said) text($("#announce"), (said = now));
  document.title = l ? `raft98 - node ${l.id} leads` : "raft98 - no leader";
});

// ---- Connection ----
let lost = null;
$("#desktop").inert = true; // until there is something to control
on("connection", () => {
  lost?.remove();
  lost = null;
  $("#desktop").inert = !state.connected;
  if (state.connected) return;
  text($("#clock"), "offline");
  lost = h("div.modal", null, h("div.window", { role: "alert" },
    h("div.title-bar", null, h("h2.title-bar-text", null, "Not connected")),
    h("div.window-body", null, h("div.message", null, (() => { const i = h("img", { alt: "" }); i.dataset.icon = "warning-32"; return i; })(),
      h("div", null, h("p", null, "The demo stopped answering. Check that raft98 demo is still running."), h("p", null, "This page picks up again by itself."))))));
  hydrate(lost);
  document.body.append(lost);
});
connect();
