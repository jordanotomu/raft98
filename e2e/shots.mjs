// Records docs/img: the README's GIF and the desktop and phone screenshots,
// from a real run of the demo. Nothing is staged beyond the seed and the
// clicks below. Needs Chrome and ffmpeg.
import { chromium } from "@playwright/test";
import { spawn, execFileSync } from "node:child_process";
import { mkdtempSync, mkdirSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import { join } from "node:path";

const OUT = new URL("../docs/img/", import.meta.url).pathname;
const URL_ = "http://127.0.0.1:9896";
const FPS = 12;
mkdirSync(OUT, { recursive: true });
const tmp = mkdtempSync(join(tmpdir(), "raft98-shots-"));

const demo = spawn(new URL("../bin/raft98", import.meta.url).pathname, ["demo", "-addr", "127.0.0.1:9896", "-seed", "7", "-speed", "0.05"], { stdio: "ignore" });
await new Promise((r) => setTimeout(r, 800));
const browser = await chromium.launch({ channel: "chrome" });
try {
  const page = await browser.newPage({ viewport: { width: 1440, height: 900 } });
  await page.goto(URL_);
  const api = (cmd, data = {}) => page.request.post(`${URL_}/api/${cmd}`, { data });
  const title = (id) => page.locator(`#node-${id}-title`);

  // Let the log fill up quickly, then record in slow motion.
  await api("speed", { value: 1 });
  await page.waitForFunction(() => document.querySelector(".node[data-role=leader] [data-f=commit]")?.textContent >= 12);
  await api("speed", { value: 0.05 });

  let n = 0, recording = true;
  const start = Date.now();
  const film = (async () => {
    while (recording) {
      const due = start + (n * 1000) / FPS;
      const ahead = due - Date.now();
      if (ahead > 0) await page.waitForTimeout(ahead);
      await page.screenshot({ path: join(tmp, `${String(n++).padStart(4, "0")}.png`) });
      // Capturing can fall behind; repeat frame numbers so time stays true.
      while (start + ((n + 1) * 1000) / FPS < Date.now()) {
        execFileSync("cp", [join(tmp, `${String(n - 1).padStart(4, "0")}.png`), join(tmp, `${String(n).padStart(4, "0")}.png`)]);
        n++;
      }
    }
  })();
  const next = page.locator(".guide-buttons button.default");
  const act = page.locator(".guide-page button.default:not(:disabled)");
  await page.waitForTimeout(1200);
  await page.getByRole("button", { name: "Cut the leader off" }).click();
  await act.waitFor();
  await page.waitForTimeout(1500);
  await act.click();
  await page.waitForFunction(() => !document.querySelector(".guide-buttons button.default").disabled, null, { timeout: 60_000 });
  await page.waitForTimeout(1500);
  await next.click();
  await act.waitFor();
  await page.waitForTimeout(800);
  await act.click();
  await page.waitForFunction(() => !document.querySelector(".guide-buttons button.default").disabled, null, { timeout: 60_000 });
  await page.waitForTimeout(500);
  await page.screenshot({ path: join(OUT, "desktop.png") });
  await page.waitForTimeout(1000);
  await next.click();
  await act.waitFor();
  await page.waitForTimeout(800);
  await act.click();
  await page.waitForFunction(() => !document.querySelector(".guide-buttons button.default").disabled, null, { timeout: 60_000 });
  await page.waitForTimeout(2500);
  recording = false;
  await film;
  execFileSync("ffmpeg", ["-y", "-loglevel", "error", "-framerate", String(FPS), "-i", join(tmp, "%04d.png"), "-vf",
    // The desktop uses a few dozen flat colors, so a small palette without
    // dithering is exact, and full size keeps the bitmap font readable.
    "split[a][b];[a]palettegen=max_colors=64:stats_mode=full[p];[b][p]paletteuse=dither=none:diff_mode=rectangle",
    join(OUT, "cut-the-leader-off.gif")]);

  // One node down, seen from a phone.
  const down = (await title(1).textContent()).includes("Leader") ? 2 : 1;
  await api("crash", { node: down });
  const phone = await browser.newPage({ viewport: { width: 390, height: 844 }, deviceScaleFactor: 3 });
  await phone.goto(URL_);
  await phone.waitForTimeout(1500);
  await phone.screenshot({ path: join(OUT, "phone.png") });
  console.log(`${n} frames, ${(n / FPS).toFixed(1)} s`);
} finally {
  await browser.close();
  demo.kill();
  rmSync(tmp, { recursive: true, force: true });
}
