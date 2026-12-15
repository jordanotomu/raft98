// Where windows go. The five nodes stand in a ring with open desktop between
// them, so messages have somewhere to be seen.

import { place, minimize, all, isVisible, open } from "./wm.js";

const GAP = 4;
const PHONE = 900;

export function arrange(force = false) {
  const phone = innerWidth < PHONE;
  document.body.classList.toggle("phone", phone);
  if (phone) return;
  const area = document.getElementById("desktop");
  const W = area.clientWidth;
  const H = area.clientHeight;
  if (force) for (const w of all()) if (w.opts.home !== false && !isVisible(w.id)) open(w.id);

  const tight = W < 1280;
  document.body.classList.toggle("tight", tight);
  const right = tight ? 296 : 320;
  const left = tight ? GAP : 84;
  const rx = W - right - GAP;
  const cluster = rx - GAP - left; // width left for nodes and the log
  const node = document.getElementById("node-1");
  const nw = node.offsetWidth;
  const nh = node.offsetHeight;

  // Right column: guide, client, legend.
  const legendH = document.getElementById("w-legend").offsetHeight || 180;
  const clientH = Math.max(190, Math.min(260, H * 0.27));
  const guideH = H - legendH - clientH - GAP * 4;
  place("w-guide", rx, GAP, right, guideH, force);
  place("w-client", rx, guideH + GAP * 2, right, clientH, force);
  place("w-legend", rx, H - legendH - GAP, right, 0, force);

  // Bottom: controls and the log.
  const controls = document.getElementById("w-controls");
  const ch = controls.offsetHeight;
  const cw = 264;
  const logH = Math.max(ch, Math.min(250, H - nh * 2 - 120));
  place("w-controls", rx - GAP - cw, H - ch - GAP, cw, 0, force);
  place("w-log", left, H - logH - GAP, cluster - cw - GAP, logH, force);

  // The ring gets what is left.
  const ringH = H - Math.max(logH, ch) - GAP * 3;
  const mid = left + cluster / 2;
  const low = ringH - nh;
  const side = Math.max(GAP, Math.min(low * 0.42, low - nh)); // never under the bottom pair
  place("node-1", mid - nw / 2, GAP, 0, 0, force);
  place("node-2", left + cluster - nw, side, 0, 0, force);
  place("node-5", left, side, 0, 0, force);
  const inset = Math.max(0, (cluster - nw * 2) * 0.2);
  place("node-3", left + cluster - nw - inset, low + GAP, 0, 0, force);
  place("node-4", left + inset, low + GAP, 0, 0, force);

  place("w-readme", left + cluster / 2 - 190, 40, 380, 352, force);
}

export { minimize };
