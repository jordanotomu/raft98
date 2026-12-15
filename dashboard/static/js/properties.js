// A node's Properties dialog: everything it holds, on four tabs.

import { h, $ } from "./dom.js";
import { termClass } from "./terms.js";
import { inspect, state } from "./state.js";
import { manage, open, close, place } from "./wm.js";

const TABS = ["General", "Log", "Data", "Followers"];

export function openProperties(id, tab = "General") {
  const winId = `properties-${id}`;
  if (document.getElementById(winId)) {
    open(winId);
    document.getElementById(`${winId}-tab-${TABS.indexOf(tab)}`).click();
    return;
  }
  const panel = h("div.window", { role: "tabpanel", id: `${winId}-panel`, tabIndex: 0 });
  let current = 0;
  const tabs = TABS.map((name, i) =>
    h("button", {
      type: "button", role: "tab", id: `${winId}-tab-${i}`, "aria-controls": panel.id,
      onclick: () => select(i),
      onkeydown: (e) => {
        const d = { ArrowRight: 1, ArrowLeft: -1 }[e.key];
        if (d) select((i + d + TABS.length) % TABS.length, true);
      },
    }, name));
  const strip = h("menu", { role: "tablist" }, tabs.map((t) => h("li", { role: "presentation" }, t)));
  const el = h("section.window.properties", { id: winId }, h("div.window-body", null, strip, panel,
    h("div.dialog-buttons.right", { style: "margin-top: 8px" }, h("button.default", { type: "button", onclick: () => close(winId) }, "OK"))));
  $("#desktop").append(el);
  manage(el, { title: `Node ${id} Properties`, icon: "log", temporary: true, above: true });
  const owner = document.getElementById(`node-${id}`);
  place(winId, Math.min(owner.offsetLeft + 24, innerWidth - 360), Math.min(owner.offsetTop + 24, innerHeight - 340));
  open(winId);

  let data = null;
  function select(i, focus) {
    current = i;
    tabs.forEach((t, k) => {
      t.parentElement.classList.toggle("on", k === i);
      t.setAttribute("aria-selected", String(k === i));
      t.tabIndex = k === i ? 0 : -1;
    });
    panel.setAttribute("aria-labelledby", tabs[i].id);
    panel.replaceChildren();
    if (focus) tabs[i].focus();
    draw();
  }
  function draw() {
    if (!data) return panel.replaceChildren(h("p", null, "Reading"));
    const scroll = panel.querySelector(".list")?.scrollTop ?? 0;
    panel.replaceChildren([general, log, store, followers][current](data));
    const box = panel.querySelector(".list");
    if (box) box.scrollTop = scroll;
  }
  select(TABS.indexOf(tab));
  let seen = "";
  const poll = async () => {
    if (!el.isConnected) return;
    try {
      const next = await inspect(id);
      const key = JSON.stringify([next, state.split, state.sides]);
      if (key !== seen) {
        seen = key;
        data = next;
        draw();
      }
    } catch {
      // The connection dialog already says so.
    }
    setTimeout(poll, 500);
  };
  poll();
}

const swatch = (term) => h(`span.swatch.${termClass(term) || "t0"}`, null, String(term));

const table = (heads, rows, empty) =>
  h("div.list.field-border", { tabIndex: 0, role: "region", "aria-label": heads.map((x) => x[0]).join(", ") }, rows.length
    ? h("table", null, h("thead", null, h("tr", null, heads.map(([name, cls]) => h(cls ? `th.${cls}` : "th", { scope: "col" }, name)))), h("tbody", null, rows))
    : h("p.empty", null, empty));

function general(n) {
  const fact = (k, v) => [h("dt", null, k), h("dd", null, v)];
  const tick = state.timing.tickMs;
  return h("dl.facts", null,
    fact("Role", n.up ? n.role : "stopped"),
    fact("Term", swatch(n.term)),
    fact("Voted for", n.votedFor ? `node ${n.votedFor}` : "nobody this term"),
    fact("Votes received", n.votes?.length ? `nodes ${n.votes.join(", ")}` : "none"),
    fact("Follows", n.leader ? `node ${n.leader}` : "nobody"),
    fact("Committed, applied", n.up ? `${n.commit}, ${n.applied}` : "not kept on disk"),
    fact("Log", `entries ${n.snapIndex + 1} to ${n.lastIndex}, ending in term ${n.lastTerm}`),
    fact("Snapshot", n.snapIndex ? `through entry ${n.snapIndex}, term ${n.snapTerm}` : "none yet"),
    fact("Election timeout", n.up ? `${n.electionTimeout * tick} ms this time` : "none"),
    fact("Network", state.split ? `side ${"AB"[state.sides[n.id - 1]]}` : "reaches everyone"));
}

const log = (n) =>
  table([["Entry", "num"], ["Term"], ["Command"], ["Committed"]],
    n.entries.map((e) => h("tr", null, h("td.num", null, e.index), h("td", null, swatch(e.term)), h("td", null, e.command), h("td", null, e.committed ? "yes" : n.up ? "no" : "unknown"))),
    `The log is empty. Everything through entry ${n.snapIndex} is in the snapshot.`);

const store = (n) =>
  table([["Key"], ["Value"]],
    n.data.map((d) => h("tr", null, h("td", null, d.key), h("td", null, d.value))),
    n.up ? "No keys yet. Use the Client window to store one." : "A stopped node holds no data in memory. It rebuilds it from the snapshot and the log when it restarts.");

const followers = (n) =>
  table([["Node", "num"], ["Next to send", "num"], ["Known to match", "num"], ["Answered lately"]],
    (n.progress ?? []).map((p) => h("tr", null, h("td.num", null, p.id), h("td.num", null, p.next), h("td.num", null, p.match), h("td", null, p.active ? "yes" : "no"))),
    "Only the leader keeps track of the other nodes. Open the leader's Properties to see it.");
