// The connection to the simulation: one event stream in, commands out.
//
// The server sends about twenty frames a second. `now()` turns them into a
// smooth clock in simulated milliseconds that runs slightly behind the last
// frame, so messages can be drawn between frames without guessing ahead.

export const state = {
  connected: false,
  seq: 0, // commands the server had carried out when it sent this state
  t: 0,
  speed: 0,
  running: false,
  split: false,
  sides: [],
  loss: 0,
  autoWrite: false,
  timing: null,
  nodes: [],
  events: [],
  ops: [],
};

const MAX_EVENTS = 500;
const LAG_MS = 70; // wall-clock: a little more than one frame

const listeners = { frame: [], full: [], messages: [], events: [], ops: [], connection: [], next: [] };

/** Subscribes to "frame", "full", "messages", "events", "ops" or "connection". */
export function on(type, fn) {
  listeners[type].push(fn);
}
const emit = (type, arg) => listeners[type].forEach((fn) => fn(arg));
export { emit as announce };

let heardAt = 0; // wall-clock time of the last frame
let shown = 0; // what now() last returned
let shownAt = 0;

/** Takes in one frame. Exported for the kit page, which has no server. */
export function receive(f) {
  heardAt = performance.now();
  for (const k of ["seq", "t", "speed", "running", "split", "sides", "loss", "autoWrite", "nodes"]) state[k] = f[k];
  if (f.full) {
    state.timing = f.timing;
    state.events = f.events ?? [];
    state.ops = f.ops ?? [];
    shown = f.t;
    shownAt = heardAt;
    emit("full");
    emit("events", state.events);
    emit("ops");
  } else {
    if (f.msgs) emit("messages", f.msgs);
    if (f.events) {
      state.events.push(...f.events);
      if (state.events.length > MAX_EVENTS * 1.2) state.events.splice(0, state.events.length - MAX_EVENTS);
      emit("events", f.events);
    }
    if (f.ops) {
      for (const op of f.ops) {
        const i = state.ops.findIndex((o) => o.id === op.id);
        if (i >= 0) state.ops[i] = op;
        else state.ops.push(op);
      }
      if (state.ops.length > 40) state.ops.splice(0, state.ops.length - 40);
      emit("ops");
    }
  }
  emit("frame");
  listeners.next.splice(0).forEach((fn) => fn());
}

/** The current simulated time in milliseconds, for drawing. */
export function now() {
  const wall = performance.now();
  const dt = wall - shownAt;
  shownAt = wall;
  const goal = state.t + (state.running ? (Math.min(wall - heardAt, 200) - LAG_MS) * state.speed : 0);
  let next = shown + (state.running ? dt * state.speed : 0);
  const off = goal - next;
  if (Math.abs(off) > 400 * Math.max(state.speed, 0.05)) next = goal;
  else next += off * Math.min(1, dt / 120);
  shown = Math.max(shown, next); // never run backwards; a reset goes through receive()
  return shown;
}

export function connect() {
  const source = new EventSource("events");
  source.onmessage = (e) => {
    if (!state.connected) {
      state.connected = true;
      emit("connection");
    }
    receive(JSON.parse(e.data));
  };
  source.onerror = () => {
    if (state.connected || state.timing === null) {
      state.connected = false;
      emit("connection");
    }
  };
}

/**
 * Sends a command. Resolves once `state` includes its effects, and rejects
 * with a message fit to show.
 */
export async function send(command, args = {}) {
  let resp;
  try {
    resp = await fetch(`api/${command}`, {
      method: "POST",
      headers: { "Content-Type": "application/json" },
      body: JSON.stringify(args),
    });
  } catch {
    throw new Error("The demo is not answering. Check that raft98 demo is still running.");
  }
  const body = await resp.json();
  if (!resp.ok) throw new Error(sentence(body.error));
  while (state.seq < body.seq) await new Promise((resolve) => listeners.next.push(resolve));
  return body;
}

// Go errors are fragments; people get sentences.
const sentence = (s) => s[0].toUpperCase() + s.slice(1) + (/[.!?]$/.test(s) ? "" : ".");

export async function inspect(id) {
  const resp = await fetch(`api/node/${id}`);
  return resp.json();
}

/** The up node leading in the highest term, or undefined. */
export function leader(nodes = state.nodes) {
  return nodes.filter((n) => n.up && n.role === "leader").sort((a, b) => b.term - a.term)[0];
}

export const node = (id) => state.nodes[id - 1];
