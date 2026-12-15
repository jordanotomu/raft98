// Message boxes, the "What's This?" pointer and tooltips.

import { h, clamp } from "./dom.js";
import { icon } from "./icons.js";

/**
 * Shows a message box and resolves with the text of the button pressed, or
 * null if it was closed. body: strings (paragraphs) or elements.
 */
export function message({ title, icon: name = "warning-32", body, buttons = ["OK"], initial = 0 }) {
  return new Promise((resolve) => {
    const back = document.activeElement;
    const done = (value) => {
      layer.remove();
      back?.focus?.();
      resolve(value);
    };
    const row = buttons.map((b, i) =>
      h(i === initial ? "button.default" : "button", { type: "button", onclick: () => done(b) }, b));
    const box = h("div.window", { role: "alertdialog", "aria-modal": "true", "aria-labelledby": "message-title", "aria-describedby": "message-body" },
      h("div.title-bar", null,
        h("h2.title-bar-text", { id: "message-title" }, title),
        h("div.title-bar-controls", null, h("button", { type: "button", "aria-label": "Close", onclick: () => done(null) }))),
      h("div.window-body", null,
        h("div.message", null, icon(name),
          h("div", { id: "message-body" }, body.map((p) => (typeof p === "string" ? h("p", null, p) : p)))),
        h("div.dialog-buttons", null, row)));
    const layer = h("div.modal", {
      onkeydown: (e) => {
        if (e.key === "Escape") done(null);
        if (e.key === "Tab") {
          const all = [...box.querySelectorAll("button, input")];
          const first = all[0], last = all[all.length - 1];
          if (e.shiftKey && document.activeElement === first) { last.focus(); e.preventDefault(); }
          if (!e.shiftKey && document.activeElement === last) { first.focus(); e.preventDefault(); }
        }
        if (e.key === "Enter" && e.target.tagName === "INPUT") row[initial].click();
        e.stopPropagation();
      },
    }, box);
    document.body.append(layer);
    row[initial].focus();
  });
}

/** Runs a command and shows what went wrong, if anything. */
export async function attempt(promise, title = "raft98") {
  try {
    return await promise;
  } catch (err) {
    await message({ title, body: [err.message] });
    return undefined;
  }
}

// ---------------------------------------------------------------------------
// Explanations

export const HELP = {
  term: "Term: which election this node is in. Terms only go up, and each has at most one leader. A node that hears of a higher term moves to it at once.",
  vote: "Voted for: the node that got this one's vote in the current term. One vote per term, written to disk before it is sent, so a crash cannot lead to voting twice.",
  commit: "Committed: the last entry this node knows to be safe on a majority. Everything up to it has been applied to its data and cannot be undone.",
  last: "Last entry: the end of this node's log. Entries after the committed one may still be thrown away.",
  timer: "Election timer: fills while the node hears nothing from a leader. When it is full, the node stands for election. Each node draws a new random limit every time, so they rarely run out together. On the leader, it fills until the next check that a majority still answers.",
  log: "Log: one cell per entry, numbered above, with the term it was written in and the key and value it sets. An entry with no key is the empty one each leader starts with. Solid cells are committed, outlined ones are not yet, checkered ones have been folded into a snapshot. All five windows show the same stretch, so a difference between nodes stands out.",
};

let tip = null;
let timer = 0;

function showTip(el, x, y) {
  hideTip();
  const words = HELP[el.dataset.help] ?? el.dataset.tip;
  if (!words) return;
  tip = h("div.tip", { role: "tooltip" }, words);
  document.body.append(tip);
  const r = tip.getBoundingClientRect();
  const zoom = tip.currentCSSZoom ?? 1;
  tip.style.left = `${clamp(x, 4, innerWidth - r.width - 4) / zoom}px`;
  tip.style.top = `${(y + r.height + 22 > innerHeight ? y - r.height - 8 : y + 20) / zoom}px`;
}

export function hideTip() {
  clearTimeout(timer);
  tip?.remove();
  tip = null;
}

export function initTips() {
  document.addEventListener("pointerover", (e) => {
    hideTip();
    const el = e.target.closest?.("[data-tip]:not([data-tip='']), [data-help]");
    if (!el || e.pointerType === "touch") return;
    timer = setTimeout(() => showTip(el, e.clientX, e.clientY), 700);
  });
  document.addEventListener("pointerdown", hideTip, true);
  document.addEventListener("keydown", hideTip, true);
}

/**
 * The [?] button: the next click explains what it lands on. Pressed from the
 * keyboard, it lists every explanation instead.
 */
export function whatsThis(e) {
  if (e.detail === 0) {
    message({ title: "What the fields mean", icon: "guide-32", body: Object.values(HELP) });
    return;
  }
  document.body.classList.add("asking");
  const stop = () => {
    document.body.classList.remove("asking");
    document.removeEventListener("click", click, true);
    document.removeEventListener("keydown", stop, true);
  };
  const click = (c) => {
    c.preventDefault();
    c.stopPropagation();
    stop();
    const el = c.target.closest("[data-help]");
    if (el) showTip(el, c.clientX, c.clientY);
  };
  setTimeout(() => {
    document.addEventListener("click", click, true);
    document.addEventListener("keydown", stop, true);
  });
}
