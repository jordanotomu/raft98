// Time and network: pause, step, speed, partition and loss.

import { h, $, text, attr } from "./dom.js";
import { setIcon } from "./icons.js";
import { state, on, send } from "./state.js";
import { attempt } from "./dialogs.js";
import { seconds } from "./log.js";

export const SPEEDS = [1 / 200, 1 / 100, 1 / 40, 1 / 20, 1 / 10, 1 / 4, 1, 10];

const speedName = (s) => (s === 1 ? "Real time" : s > 1 ? `${s} times faster` : `Slowed ${Math.round(1 / s)} times`);

let draft = [0, 0, 1, 1, 1]; // sides chosen but not yet applied

export const toggleRun = () => attempt(send("run", { on: !state.running }));

export function initControls() {
  const run = $("#run"), speed = $("#speed"), loss = $("#loss");
  run.addEventListener("click", toggleRun);
  $("#tray-run").addEventListener("click", toggleRun);
  $("#step").addEventListener("click", () => attempt(send("step")));
  speed.addEventListener("input", () => attempt(send("speed", { value: SPEEDS[speed.value] })));
  loss.addEventListener("change", () => attempt(send("loss", { value: Number(loss.value) })));
  $("#split").addEventListener("click", () => attempt(send("partition", { sides: draft })));
  $("#heal").addEventListener("click", () => attempt(send("heal")));

  const radios = buildSides();
  sync(radios);
  on("connection", () => {
    $("#tray-run").disabled = !state.connected;
    if (!state.connected) setIcon($("#tray-run img"), "paused");
  });
  let applied = "";
  on("frame", () => {
    text(run, state.running ? "Pause" : "Run");
    attr($("#tray-run"), "aria-label", state.running ? "Pause" : "Run");
    setIcon($("#tray-run img"), state.running && state.connected ? "running" : "paused");
    text($("#clock"), seconds(state.t));
    text($("#speed-text"), state.running ? speedName(state.speed) : "Paused");
    if (document.activeElement !== speed || !speed.matches(":active")) {
      speed.value = SPEEDS.reduce((best, s, i) => (Math.abs(Math.log(s / state.speed)) < Math.abs(Math.log(SPEEDS[best] / state.speed)) ? i : best), 0);
    }
    attr(speed, "aria-valuetext", speedName(state.speed));
    if (document.activeElement !== loss) loss.value = [...loss.options].find((o) => Math.abs(o.value - state.loss) < 1e-6)?.value ?? "0";
    text($("#net-text"), state.split ? "Split in two" : "Whole");
    const now = JSON.stringify([state.split, state.sides]);
    if (now !== applied) {
      applied = now;
      if (state.split) draft = [...state.sides];
      sync(radios);
    }
  });
}

function buildSides() {
  const radios = [];
  const rows = ["A", "B"].map((name, side) =>
    h("tr", null, h("th", { scope: "row" }, `Side ${name}`), draft.map((_, i) => {
      const input = h("input", {
        type: "radio", name: `side-${i + 1}`, id: `side-${i + 1}-${name}`, "aria-label": `Node ${i + 1} on side ${name}`,
        onchange: () => {
          draft[i] = side;
          sync(radios);
        },
      });
      radios.push({ input, i, side });
      return h("td", null, input, h("label", { htmlFor: input.id }));
    })));
  $("#sides").append(
    h("colgroup", null, h("col"), draft.map(() => h("col"))),
    h("thead", null, h("tr", null, h("td", null, "Node"), draft.map((_, i) => h("th", { scope: "col" }, i + 1)))),
    h("tbody", null, rows));
  return radios;
}

function sync(radios) {
  for (const r of radios) r.input.checked = draft[r.i] === r.side;
  const oneSided = draft.every((s) => s === draft[0]);
  const same = state.split && draft.every((s, i) => s === state.sides[i]);
  $("#split").disabled = oneSided || same;
  $("#heal").disabled = !state.split;
}
