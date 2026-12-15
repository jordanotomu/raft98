// The window manager: title bars, dragging, stacking, minimizing and the
// taskbar.

import { h, clamp, attr, text } from "./dom.js";
import { icon, setIcon } from "./icons.js";
import { popup } from "./menu.js";

const windows = new Map(); // id -> record
const order = []; // ids, bottom to top
const ABOVE_PACKETS = 100000; // see #packets in app.css
let active = null;
let tasks; // the taskbar's button area
let onChange = () => {};

export function initWindows(taskArea, changed) {
  tasks = taskArea;
  onChange = changed;
  new ResizeObserver(onChange).observe(taskArea);
}

/**
 * Puts a title bar on el and manages it.
 * opts: title, short (taskbar text), icon, onClose, onHelp, resize, closed
 */
export function manage(el, opts) {
  const id = el.id;
  const label = h("h2.title-bar-text", { id: `${id}-title` }, opts.title);
  const img = icon(opts.icon);
  const system = h("button.system", {
    type: "button", "aria-label": `${opts.short ?? opts.title} window menu`, "aria-haspopup": "menu",
    onclick: () => systemMenu(rec), ondblclick: () => close(id),
  }, img);
  const button = (name, fn, disabled) =>
    h("button", { type: "button", "aria-label": name, onclick: fn, disabled });
  const max = button("Maximize", () => maximize(id), !opts.resize);
  const bar = h("div.title-bar", null, system, label,
    h("div.title-bar-controls", null,
      opts.onHelp && button("Help", opts.onHelp),
      !opts.onHelp && button("Minimize", () => minimize(id)),
      !opts.onHelp && max,
      button("Close", () => close(id))));
  if (opts.onHelp) {
    // Nodes keep all three: what a field means, put away, and end process.
    bar.lastChild.replaceChildren(button("Help", opts.onHelp), button("Minimize", () => minimize(id)), button("Close", () => close(id)));
  }
  el.prepend(bar);
  el.setAttribute("aria-labelledby", label.id);
  el.tabIndex = -1;

  const rec = { id, el, opts, bar, label, img, max, title: opts.title, open: false, minimized: false, moved: false };
  windows.set(id, rec);
  rec.task = h("button", { type: "button", onclick: () => toggle(id) }, icon(opts.icon), h("span", null, opts.short ?? opts.title));
  rec.task.hidden = true;
  tasks.append(rec.task);

  el.addEventListener("pointerdown", () => activate(id), true);
  el.addEventListener("focusin", () => activate(id));
  bar.addEventListener("pointerdown", (e) => drag(e, rec));
  bar.addEventListener("dblclick", (e) => {
    if (opts.resize && !e.target.closest("button")) maximize(id);
  });
  if (opts.resize) el.querySelector(".grip")?.addEventListener("pointerdown", (e) => resize(e, rec));
  if (opts.closed) el.hidden = true;
  else show(rec);
  return rec;
}

function show(rec) {
  rec.open = true;
  rec.minimized = false;
  rec.el.hidden = false;
  rec.task.hidden = false;
}

export function open(id) {
  show(windows.get(id));
  activate(id);
  windows.get(id).el.focus({ preventScroll: false });
  onChange();
}

export async function close(id) {
  const rec = windows.get(id);
  if (rec.opts.onClose && (await rec.opts.onClose()) === false) return;
  rec.open = false;
  rec.el.hidden = true;
  rec.task.hidden = true;
  if (rec.opts.temporary) {
    rec.el.remove();
    rec.task.remove();
    windows.delete(id);
    order.splice(order.indexOf(id), 1);
  }
  activateTop(id);
}

export function minimize(id) {
  const rec = windows.get(id);
  rec.minimized = true;
  rec.el.hidden = true;
  activateTop(id);
}

function maximize(id) {
  const rec = windows.get(id);
  const on = rec.el.classList.toggle("maximized");
  rec.max.setAttribute("aria-label", on ? "Restore" : "Maximize");
  onChange();
}

function activateTop(except) {
  if (active === except) active = null;
  const next = [...order].reverse().find((i) => i !== except && visible(windows.get(i)));
  if (next) activate(next);
  else paint();
  onChange();
}

const visible = (rec) => rec.open && !rec.minimized;

export function activate(id) {
  if (active === id) return;
  active = id;
  const i = order.indexOf(id);
  if (i >= 0) order.splice(i, 1);
  order.push(id);
  paint();
}

function paint() {
  order.forEach((id, z) => (windows.get(id).el.style.zIndex = z + 1 + (windows.get(id).opts.above ? ABOVE_PACKETS : 0)));
  for (const rec of windows.values()) {
    const on = rec.id === active && visible(rec);
    rec.bar.classList.toggle("inactive", !on);
    rec.task.classList.toggle("pressed", on);
    attr(rec.task, "aria-pressed", String(on));
  }
}

function toggle(id) {
  const rec = windows.get(id);
  if (id === active && visible(rec)) minimize(id);
  else open(id);
}

/** Updates a window's title and icon, in its caption and on the taskbar. */
export function retitle(id, title, iconName) {
  const rec = windows.get(id);
  text(rec.label, title);
  setIcon(rec.img, iconName);
  setIcon(rec.task.firstChild, iconName);
  attr(rec.task, "title", title);
}

/** Where messages to a window should go: the window, or its taskbar button. */
export function anchor(id, origin) {
  const rec = windows.get(id);
  const el = visible(rec) ? rec.el : rec.open ? rec.task : tasks;
  const r = el.getBoundingClientRect();
  return { x: r.left - origin.left, y: r.top - origin.top, w: r.width, h: r.height };
}

export const isVisible = (id) => visible(windows.get(id));
export const all = () => [...windows.values()];

/** Places a window, unless the user has already moved it. */
export function place(id, x, y, w, ht, force) {
  const rec = windows.get(id);
  if (rec.moved && !force) return keepOnScreen(rec);
  rec.moved = false;
  rec.el.classList.remove("maximized");
  Object.assign(rec.el.style, {
    left: `${Math.round(x)}px`,
    top: `${Math.round(y)}px`,
    width: w ? `${Math.round(w)}px` : "",
    height: ht ? `${Math.round(ht)}px` : "",
  });
}

function moveTo(rec, x, y) {
  const area = rec.el.offsetParent ?? document.body;
  // Keep enough of the caption in reach to drag it back.
  rec.el.style.left = `${clamp(x, 60 - rec.el.offsetWidth, area.clientWidth - 60)}px`;
  rec.el.style.top = `${clamp(y, 0, area.clientHeight - 20)}px`;
  onChange();
}

function keepOnScreen(rec) {
  moveTo(rec, rec.el.offsetLeft, rec.el.offsetTop);
}

const onPhone = () => document.body.classList.contains("phone");

function drag(e, rec) {
  if (e.button !== 0 || e.target.closest("button") || onPhone() || rec.el.classList.contains("maximized")) return;
  const dx = e.clientX - rec.el.offsetLeft;
  const dy = e.clientY - rec.el.offsetTop;
  follow(e, rec.bar, (m) => {
    rec.moved = true;
    moveTo(rec, m.clientX - dx, m.clientY - dy);
  });
}

function resize(e, rec) {
  const w = rec.el.offsetWidth - e.clientX;
  const ht = rec.el.offsetHeight - e.clientY;
  follow(e, e.target, (m) => {
    rec.moved = true;
    rec.el.style.width = `${Math.max(320, m.clientX + w)}px`;
    rec.el.style.height = `${Math.max(120, m.clientY + ht)}px`;
    onChange();
  });
}

function follow(e, target, move) {
  target.setPointerCapture(e.pointerId);
  target.addEventListener("pointermove", move);
  const end = () => {
    target.removeEventListener("pointermove", move);
    target.removeEventListener("pointerup", end);
    target.removeEventListener("pointercancel", end);
  };
  target.addEventListener("pointerup", end);
  target.addEventListener("pointercancel", end);
}

function systemMenu(rec) {
  const r = rec.bar.getBoundingClientRect();
  const maxed = rec.el.classList.contains("maximized");
  popup([
    { text: "Restore", disabled: !maxed, run: () => maximize(rec.id) },
    { text: "Move", disabled: maxed, run: () => moveByKeys(rec) },
    { text: "Minimize", run: () => minimize(rec.id) },
    { text: "Maximize", disabled: maxed || !rec.opts.resize, run: () => maximize(rec.id) },
    null,
    { text: "Close", run: () => close(rec.id) },
  ], { x: r.left, y: r.bottom, from: rec.bar.querySelector(".system") });
}

/** Arrow keys move the window until Enter or Escape, as Move always did. */
function moveByKeys(rec) {
  rec.el.focus();
  rec.el.style.cursor = "move";
  const start = [rec.el.offsetLeft, rec.el.offsetTop];
  const key = (e) => {
    const step = { ArrowLeft: [-10, 0], ArrowRight: [10, 0], ArrowUp: [0, -10], ArrowDown: [0, 10] }[e.key];
    if (step) {
      rec.moved = true;
      moveTo(rec, rec.el.offsetLeft + step[0], rec.el.offsetTop + step[1]);
    } else if (e.key === "Escape") {
      moveTo(rec, ...start);
    }
    if (!step) done();
    e.preventDefault();
  };
  const done = () => {
    rec.el.style.cursor = "";
    rec.el.removeEventListener("keydown", key);
    rec.el.removeEventListener("blur", done);
  };
  rec.el.addEventListener("keydown", key);
  rec.el.addEventListener("blur", done);
}
