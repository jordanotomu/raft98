// Measures how smoothly the page draws: frames per second and the slowest
// frames, at several speeds, with a second tab watching the same cluster.
//
//   go run ./cmd/raft98 demo & node e2e/fps.mjs [url]
import { chromium } from "@playwright/test";

const url = process.argv[2] ?? "http://127.0.0.1:9898";
const browsers = await Promise.all([1, 2].map(() => chromium.launch({ channel: "chrome" })));
const pages = [];
for (const b of browsers) {
  const p = await b.newPage({ viewport: { width: 1440, height: 900 }, deviceScaleFactor: 2 });
  await p.goto(url);
  pages.push(p);
}
const set = (value) => pages[0].request.post(`${url}/api/speed`, { data: { value } });
console.log("SPEED     TAB   FPS   95TH PERCENTILE FRAME   MOST MESSAGES AT ONCE");
for (const [name, speed] of [["1/40", 1 / 40], ["1/4", 1 / 4], ["1", 1], ["10", 10]]) {
  await set(speed);
  await pages[0].waitForTimeout(1000);
  const results = await Promise.all(pages.map((p) => p.evaluate(async () => {
    const { stats } = await import("./js/wire.js");
    const gaps = [];
    let last = performance.now(), most = 0;
    const end = last + 5000;
    while (last < end) {
      const t = await new Promise(requestAnimationFrame);
      gaps.push(t - last);
      last = t;
      most = Math.max(most, stats.flying);
    }
    gaps.shift();
    const total = gaps.reduce((a, b) => a + b, 0);
    gaps.sort((a, b) => a - b);
    return { fps: (gaps.length * 1000) / total, p95: gaps[Math.floor(gaps.length * 0.95)], most };
  })));
  results.forEach((r, i) => console.log(`${name.padEnd(9)} ${i + 1}   ${r.fps.toFixed(1).padStart(5)}   ${r.p95.toFixed(1).padStart(18)} ms   ${String(r.most).padStart(21)}`));
}
await set(1 / 40);
await Promise.all(browsers.map((b) => b.close()));
