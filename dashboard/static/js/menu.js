// Pop-up menus: the Start menu and window menus.

import { h } from "./dom.js";
import { icon } from "./icons.js";

let current = null; // the open top-level menu

/**
 * Opens a menu. Items: {text, icon?, run?, disabled?, items?}, or null for a
 * separator. at: {x, y, from, above, className}; `from` gets focus back.
 */
export function popup(items, at) {
  dismiss();
  const close = (refocus) => {
    root.close();
    document.removeEventListener("pointerdown", outside, true);
    current = null;
    at.onClose?.();
    if (refocus) at.from?.focus();
  };
  const outside = (e) => {
    if (!root.contains(e.target) && !at.from?.contains(e.target)) close(false);
  };
  const root = build(items, at, close, null);
  document.addEventListener("pointerdown", outside, true);
  current = { close };
  root.focusFirst();
}

export function dismiss() {
  current?.close(false);
}

export const isOpen = () => current !== null;

function build(items, at, closeAll, parent) {
  let sub = null;
  const closeSub = () => {
    sub?.close();
    sub = null;
  };
  const openSub = (item, btn, focus) => {
    if (sub?.owner === btn) return focus && sub.focusFirst();
    closeSub();
    const r = btn.getBoundingClientRect();
    btn.setAttribute("aria-expanded", "true");
    sub = build(item.items, { x: r.right - 3, y: r.top - 3, bottom: r.bottom + 3 }, closeAll, btn);
    sub.owner = btn;
    if (focus) sub.focusFirst();
  };
  const list = h(`ul.menu${at.className ? "." + at.className.replaceAll(" ", ".") : ""}`, { role: "menu" });
  for (const item of items) {
    if (!item) {
      list.append(h("li", { role: "separator" }));
      continue;
    }
    const btn = h("button", {
      type: "button", role: "menuitem", tabIndex: -1, disabled: item.disabled,
      "aria-haspopup": item.items ? "menu" : undefined, "aria-expanded": item.items ? "false" : undefined,
      onclick: () => {
        if (item.items) return openSub(item, btn, true);
        closeAll(true);
        item.run();
      },
      onpointerenter: () => {
        if (item.items) openSub(item, btn, false);
        else closeSub();
        btn.focus();
      },
    }, item.icon ? icon(item.icon) : h("span"), h("span", null, item.text), h(item.items ? "span.more" : "span"));
    list.append(h("li", { role: "none" }, btn));
  }
  document.body.append(list);
  const { width, height } = list.getBoundingClientRect();
  const x = Math.min(at.x, innerWidth - width - 2);
  let y = at.above ? at.y - height : at.y;
  if (y + height > innerHeight) y = Math.max(2, (at.bottom ?? innerHeight) - height);
  const zoom = list.currentCSSZoom ?? 1;
  list.style.left = `${Math.max(0, x) / zoom}px`;
  list.style.top = `${y / zoom}px`;

  const buttons = () => [...list.querySelectorAll("button:not(:disabled)")];
  list.addEventListener("keydown", (e) => {
    const all = buttons();
    const i = all.indexOf(document.activeElement);
    const go = (n) => all[(n + all.length) % all.length].focus();
    switch (e.key) {
      case "ArrowDown": go(i + 1); break;
      case "ArrowUp": go(i < 0 ? -1 : i - 1); break;
      case "Home": go(0); break;
      case "End": go(-1); break;
      case "ArrowRight": if (all[i]?.getAttribute("aria-haspopup")) all[i].click(); break;
      case "ArrowLeft": if (parent) { parent.focus(); menu.close(); } break;
      case "Escape": closeAll(true); break;
      case "Tab": closeAll(true); break;
      default: {
        // Typing a letter jumps to the next item that starts with it.
        const k = e.key.toLowerCase();
        const next = k.length === 1 && [...all.slice(i + 1), ...all].find((b) => b.textContent.toLowerCase().startsWith(k));
        if (!next) return;
        next.focus();
      }
    }
    e.preventDefault();
    e.stopPropagation();
  });
  const menu = {
    contains: (n) => list.contains(n) || (sub?.contains(n) ?? false),
    focusFirst: () => buttons()[0]?.focus(),
    close: () => {
      closeSub();
      parent?.setAttribute("aria-expanded", "false");
      list.remove();
    },
  };
  return menu;
}
