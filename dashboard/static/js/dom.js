// Small helpers for building and updating the page.

/** h("button.wide", {type: "button", onclick: fn}, "text", child, ...) */
export function h(spec, props, ...children) {
  const [tag, ...classes] = spec.split(".");
  const el = document.createElement(tag || "div");
  if (classes.length) el.className = classes.join(" ");
  for (const [k, v] of Object.entries(props ?? {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith("on")) el.addEventListener(k.slice(2), v);
    else if (k in el && k !== "list" && k !== "role") el[k] = v;
    else el.setAttribute(k, v === true ? "" : v);
  }
  el.append(...children.flat().filter((c) => c !== null && c !== undefined && c !== false));
  return el;
}

/** Sets text only when it changed, so idle fields cost nothing. */
export function text(el, value) {
  value = String(value);
  if (el.textContent !== value) el.textContent = value;
}

/** Sets an attribute only when it changed. */
export function attr(el, name, value) {
  if (el.getAttribute(name) !== value) el.setAttribute(name, value);
}

export const $ = (sel, root = document) => root.querySelector(sel);

export const clamp = (v, lo, hi) => Math.max(lo, Math.min(hi, v));

export function list(ids) {
  if (ids.length === 0) return "no nodes";
  const last = ids[ids.length - 1];
  return ids.length === 1 ? `node ${last}` : `nodes ${ids.slice(0, -1).join(", ")} and ${last}`;
}

export const plural = (n, word) => `${n} ${word}${n === 1 ? "" : "s"}`;
