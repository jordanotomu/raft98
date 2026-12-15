// The Client window: send a request, see what became of it.

import { h, $ } from "./dom.js";
import { icon } from "./icons.js";
import { state, on, send } from "./state.js";
import { attempt } from "./dialogs.js";

const ICON = { waiting: "hourglass", done: "tick", refused: "cross", unknown: "warning" };

export function initClient() {
  const kind = $("#op-kind"), key = $("#op-key"), value = $("#op-value"), ask = $("#op-node");
  ask.append(h("option", { value: 0 }, "the leader"), ...[1, 2, 3, 4, 5].map((i) => h("option", { value: i }, `node ${i}`)));
  const sync = () => (value.disabled = kind.value !== "put");
  kind.addEventListener("change", sync);
  sync();
  $("#client").addEventListener("submit", async (e) => {
    e.preventDefault();
    const op = { kind: kind.value, key: key.value.trim(), value: value.disabled ? "" : value.value };
    await attempt(send("op", { node: Number(ask.value), op }), "Client");
    if (op.key === "") key.focus();
  });
  const auto = $("#autowrite");
  auto.addEventListener("change", () => attempt(send("autowrite", { on: auto.checked })));
  on("frame", () => {
    if (auto.checked !== state.autoWrite) auto.checked = state.autoWrite;
  });
  on("ops", render);
  render();
}

function render() {
  const box = $("#ops");
  if (state.ops.length === 0) {
    box.replaceChildren(h("p.empty", null, "Nothing sent yet. Press Send to store a value, then change put to get to read it back."));
    return;
  }
  box.replaceChildren(...[...state.ops].reverse().map(opRow));
}

export const opRow = (o) =>
  h("div.op", null, icon(ICON[o.state]), h("b", null, o.op),
    h("span", null, o.state === "waiting" ? `node ${o.node}` : `node ${o.node}, ${o.ms} ms`),
    h("p", null, o.detail + (o.state === "waiting" ? "." : "")));
