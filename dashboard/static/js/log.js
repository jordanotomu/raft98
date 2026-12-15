// The event log.

import { h, $, text, plural } from "./dom.js";
import { icon } from "./icons.js";
import { state, on } from "./state.js";

const KINDS = [
  { name: "Elections", kinds: ["election", "leader"] },
  { name: "Log", kinds: ["log"] },
  { name: "Snapshots", kinds: ["snapshot"] },
  { name: "Faults", kinds: ["fault"] },
  { name: "Client", kinds: ["client"] },
];
const ICON = { election: "vote-ask", leader: "leadership", log: "entries", snapshot: "snapshot", fault: "warning", client: "mail" };
const MAX_ROWS = 300;
const FLUSH_MS = 200;

const off = new Set();
let onlyNode = 0;
let find = "";
let body, box;
let waiting = [];

export const seconds = (ms) => `${(ms / 1000).toFixed(3)} s`;

export function initLog() {
  box = $("#events");
  body = $("#events tbody");
  const bar = $("#log-kinds");
  for (const k of KINDS) {
    const input = h("input", {
      type: "checkbox", id: `log-${k.name}`, checked: true,
      onchange: () => {
        k.kinds.forEach((kind) => (input.checked ? off.delete(kind) : off.add(kind)));
        rebuild();
      },
    });
    bar.append(h("span", null, input, h("label", { htmlFor: input.id }, k.name)));
  }
  const pick = h("select", { "aria-label": "Node", onchange: () => { onlyNode = Number(pick.value); rebuild(); } },
    h("option", { value: 0 }, "All nodes"), [1, 2, 3, 4, 5].map((i) => h("option", { value: i }, `Node ${i}`)));
  const search = h("input", { type: "text", id: "log-find", spellcheck: false, autocomplete: "off", oninput: () => { find = search.value.trim().toLowerCase(); rebuild(); } });
  bar.append(h("span.push", null, pick, h("label", { htmlFor: "log-find" }, "Find"), search));

  on("full", rebuild);
  on("events", (events) => waiting.push(...events));
  setInterval(flush, FLUSH_MS);
}

const wanted = (e) =>
  !off.has(e.kind) && (onlyNode === 0 || e.node === onlyNode) && (find === "" || e.text.toLowerCase().includes(find));

const row = (e) => h("tr", { title: e.text }, h("td", null, seconds(e.at)), h("td", null, icon(ICON[e.kind]), h("span", null, e.text)));

function rebuild() {
  waiting = [];
  body.replaceChildren(...state.events.filter(wanted).slice(-MAX_ROWS).map(row));
  box.scrollTop = box.scrollHeight;
  count();
}

function flush() {
  if (waiting.length === 0) return;
  const rows = waiting.filter(wanted).slice(-MAX_ROWS).map(row);
  waiting = [];
  if (rows.length) {
    // Follow the end, unless the reader has scrolled up.
    const atEnd = box.scrollTop + box.clientHeight >= box.scrollHeight - 24;
    body.append(...rows);
    while (body.childElementCount > MAX_ROWS) body.firstElementChild.remove();
    if (atEnd) box.scrollTop = box.scrollHeight;
  }
  count();
}

function count() {
  const total = state.events.length;
  const shown = body.childElementCount;
  const all = off.size === 0 && onlyNode === 0 && find === "";
  if (total === 0) text($("#log-count"), "No events yet");
  else if (all) text($("#log-count"), `Last ${plural(shown, "event")}`);
  else text($("#log-count"), shown ? `${shown} of the last ${total} events match` : `None of the last ${total} events match`);
}
