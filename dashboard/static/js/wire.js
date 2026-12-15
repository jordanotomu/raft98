// Messages in flight, drawn over the desktop between windows, or on the map
// when there is no desktop.

import { h, $ } from "./dom.js";
import { sprite, icon } from "./icons.js";
import { termColor } from "./terms.js";
import { state, on, now, node } from "./state.js";
import { anchor } from "./wm.js";

/** The legend. Each group can be hidden; the first icon stands for it. */
export const GROUPS = [
  { id: "heartbeat", icons: ["heart"], name: "Heartbeat: the leader is alive" },
  { id: "entries", icons: ["entries"], name: "New log entries, in their term's color" },
  { id: "answers", icons: ["tick", "cross"], name: "Accepted, or refused" },
  { id: "votes", icons: ["vote-ask"], name: "Request for a vote" },
  { id: "ballots", icons: ["vote-yes", "vote-no"], name: "Vote, or refusal" },
  { id: "snapshot", icons: ["snapshot"], name: "Snapshot, for a node far behind" },
  { id: "client", icons: ["mail", "mail-yes"], name: "Client request and answer" },
  { id: "lost", icons: ["lost"], name: "Lost on the way" },
];

const KINDS = {
  RequestVote: () => ["votes", "vote-ask"],
  RequestVoteResp: (m) => ["ballots", m.ok ? "vote-yes" : "vote-no"],
  AppendEntries: (m) => (m.n ? ["entries", "entries"] : ["heartbeat", "heart"]),
  AppendEntriesResp: (m) => ["answers", m.ok ? "tick" : "cross"],
  InstallSnapshot: () => ["snapshot", "snapshot"],
  ClientRequest: () => ["client", "mail"],
  ClientReply: (m) => ["client", m.ok ? "mail-yes" : "mail-no"],
};

const hidden = new Set();
let flying = [];
let redraw = true; // geometry or connectivity changed
const still = matchMedia("(prefers-reduced-motion: reduce)");

/** For tests and the frame-rate check. */
export const stats = { drawn: 0, flying: 0 };

export function initWire() {
  on("messages", (msgs) => {
    for (const m of msgs) {
      const [group, name] = KINDS[m.type](m);
      flying.push({ ...m, group, sprite: sprite(name, name === "entries" ? termColor(m.term) : undefined) });
    }
  });
  on("full", () => {
    flying = [];
    redraw = true;
  });
  let links = "";
  on("frame", () => {
    const next = JSON.stringify([state.split, state.sides, state.nodes.map((n) => n.up)]);
    if (next !== links) redraw = true;
    links = next;
  });
  addEventListener("resize", invalidate);
  requestAnimationFrame(draw);
}

/** Call when windows move. */
export function invalidate() {
  redraw = true;
}

export function buildLegend(root) {
  for (const g of GROUPS) {
    const box = h("input", { type: "checkbox", id: `show-${g.id}`, checked: true, onchange: () => (box.checked ? hidden.delete(g.id) : hidden.add(g.id)) });
    const words = h("span", { id: `show-${g.id}-name` }, g.name);
    root.append(h("div.key", null, box, h("label", { htmlFor: box.id, "aria-hidden": "true" }),
      h("span.icons", null, g.icons.map(icon)), h("label.name", { htmlFor: box.id }, words)));
  }
}

function fit(canvas) {
  const scale = devicePixelRatio * (canvas.currentCSSZoom ?? 1);
  const w = canvas.clientWidth;
  const ht = canvas.clientHeight;
  if (canvas.width !== Math.round(w * scale) || canvas.height !== Math.round(ht * scale)) {
    canvas.width = Math.round(w * scale);
    canvas.height = Math.round(ht * scale);
    redraw = true;
  }
  const g = canvas.getContext("2d");
  g.setTransform(scale, 0, 0, scale, 0, 0);
  g.imageSmoothingEnabled = false;
  return [g, w, ht];
}

// Where node id (0: the client) is. Boxes on the desktop, icons on the map.
function desktopPlaces() {
  const origin = $("#desktop").getBoundingClientRect();
  const at = { 0: anchor("w-client", origin) };
  for (const n of state.nodes) at[n.id] = anchor(`node-${n.id}`, origin);
  return at;
}

function mapPlaces(w, ht) {
  const at = { 0: { x: w / 2 - 12, y: ht / 2 - 24, w: 24, h: 24 } };
  state.nodes.forEach((n, i) => {
    const a = -Math.PI / 2 + (i * 2 * Math.PI) / state.nodes.length;
    const x = w / 2 + Math.cos(a) * (w / 2 - 34);
    const y = ht / 2 - 6 + Math.sin(a) * (ht / 2 - 32);
    at[n.id] = { x: x - 18, y: y - 18, w: 36, h: 36 };
  });
  return at;
}

const center = (r) => [r.x + r.w / 2, r.y + r.h / 2];

/** The stretch of the line from a to b that lies between the two boxes. */
function path(a, b) {
  const [ax, ay] = center(a);
  const [bx, by] = center(b);
  const dx = bx - ax;
  const dy = by - ay;
  const reach = (r) => Math.min(dx ? r.w / 2 / Math.abs(dx) : Infinity, dy ? r.h / 2 / Math.abs(dy) : Infinity);
  let s = reach(a);
  let e = 1 - reach(b);
  if (!(s < e)) [s, e] = [0, 1]; // the windows overlap
  // Keep to the right, so traffic in both directions stays apart.
  const len = Math.hypot(dx, dy) || 1;
  const ox = (-dy / len) * 8;
  const oy = (dx / len) * 8;
  return [ax + dx * s + ox, ay + dy * s + oy, ax + dx * e + ox, ay + dy * e + oy];
}

const linked = (a, b) => a.up && b.up && (!state.split || state.sides[a.id - 1] === state.sides[b.id - 1]);

function drawWires(g, at, color) {
  g.fillStyle = color;
  for (const a of state.nodes) {
    for (const b of state.nodes) {
      if (b.id <= a.id || !linked(a, b)) continue;
      const [x1, y1] = center(at[a.id]);
      const [x2, y2] = center(at[b.id]);
      const n = Math.floor(Math.hypot(x2 - x1, y2 - y1) / 4);
      for (let i = 0; i <= n; i++) g.fillRect(Math.round(x1 + ((x2 - x1) * i) / n), Math.round(y1 + ((y2 - y1) * i) / n), 1, 1);
    }
  }
}

let at = {};
let wasEmpty = false;
let css;

function draw() {
  requestAnimationFrame(draw);
  if (!state.timing) return;
  css ??= getComputedStyle(document.documentElement);
  const onPhone = document.body.classList.contains("phone");
  const t = now();
  flying = flying.filter((m) => m.due > t);
  const visible = flying.filter((m) => m.sent <= t);
  stats.flying = visible.length;

  const canvas = $(onPhone ? "#map" : "#packets");
  const [g, w, ht] = fit(canvas);
  if (redraw || onPhone) at = onPhone ? mapPlaces(w, ht) : desktopPlaces();
  if (redraw && !onPhone) {
    const [wg, ww, wh] = fit($("#wires"));
    wg.clearRect(0, 0, ww, wh);
    drawWires(wg, at, css.getPropertyValue("--desktop-wire"));
  }
  redraw = false;
  if (!onPhone && visible.length === 0 && wasEmpty) return;
  wasEmpty = visible.length === 0;
  g.clearRect(0, 0, w, ht);
  if (onPhone) drawMap(g, w, ht);
  for (const m of visible) drawMessage(g, m, t);
  stats.drawn++;
}

function drawMessage(g, m, t) {
  if (hidden.has(m.group)) return;
  let f = (t - m.sent) / (m.due - m.sent);
  let picture = m.sprite;
  // A lost message gets halfway. One sent to a stopped node gets there and
  // finds nobody.
  const gone = m.lost ? f > 0.5 : m.to > 0 && !node(m.to).up && f > 0.88;
  if (gone) {
    if (hidden.has("lost") || (m.lost && f > 0.8)) return;
    picture = sprite("lost");
    f = m.lost ? 0.5 : 0.94;
  }
  if (still.matches) f = 0.5;
  const [x1, y1, x2, y2] = path(at[m.from], at[m.to]);
  const x = Math.round(x1 + (x2 - x1) * f) - 8;
  const y = Math.round(y1 + (y2 - y1) * f) - 8;
  g.drawImage(picture, x, y);
  if (!gone && m.type === "AppendEntries" && m.n > 1) count(g, x + 12, y + 7, m.n);
}

function count(g, x, y, n) {
  g.font = `11px ${css.getPropertyValue("--font")}`;
  const wide = g.measureText(n).width + 4;
  g.fillStyle = css.getPropertyValue("--ink");
  g.fillRect(x, y, wide + 2, 13);
  g.fillStyle = css.getPropertyValue("--tip");
  g.fillRect(x + 1, y + 1, wide, 11);
  g.fillStyle = css.getPropertyValue("--ink");
  g.fillText(n, x + 3, y + 10);
}

function drawMap(g, w, ht) {
  g.fillStyle = css.getPropertyValue("--desktop");
  g.fillRect(0, 0, w, ht);
  drawWires(g, at, css.getPropertyValue("--desktop-wire"));
  g.font = `11px ${css.getPropertyValue("--font")}`;
  g.textAlign = "center";
  const label = (s, x, y) => {
    g.fillStyle = css.getPropertyValue("--desktop");
    const wide = Math.ceil(g.measureText(s).width) + 4;
    g.fillRect(Math.round(x - wide / 2), y - 10, wide, 12);
    g.fillStyle = css.getPropertyValue("--highlight");
    g.fillText(s, Math.round(x), y);
  };
  for (const n of state.nodes) {
    const r = at[n.id];
    g.drawImage(sprite(`${n.role}-32`), Math.round(r.x) + 2, Math.round(r.y) + 2);
    const side = state.split ? `, side ${"AB"[state.sides[n.id - 1]]}` : "";
    label(`Node ${n.id}`, r.x + r.w / 2, Math.round(r.y) + 45);
    label(`term ${n.term}${side}`, r.x + r.w / 2, Math.round(r.y) + 57);
  }
  const c = at[0];
  g.drawImage(sprite("mail"), Math.round(c.x) + 4, Math.round(c.y) + 4);
  label("client", c.x + c.w / 2, Math.round(c.y) + 32);
  g.textAlign = "left";
}
