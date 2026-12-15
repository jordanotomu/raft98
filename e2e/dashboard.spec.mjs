import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

let problems;

test.beforeEach(async ({ page, request }) => {
  problems = [];
  page.on("console", (m) => m.type() === "error" && problems.push(m.text()));
  page.on("pageerror", (e) => problems.push(String(e)));
  await request.post("/api/speed", { data: { value: 0.1 } });
  await request.post("/api/reset", { data: {} });
});

test.afterEach(() => {
  expect(problems).toEqual([]);
});

const nodeWindow = (page, id) => page.locator(`#node-${id}`);
const title = (page, id) => page.locator(`#node-${id}-title`);

async function waitForLeader(page, not) {
  let id;
  await expect(async () => {
    const roles = await page.locator("#nodes > .window").evaluateAll((els) => els.map((e) => e.dataset.role));
    id = roles.indexOf("leader") + 1;
    expect(id).toBeGreaterThan(0);
    expect(id).not.toBe(not);
  }).toPass({ timeout: 20_000 });
  return id;
}

async function audit(page) {
  const { violations } = await new AxeBuilder({ page }).analyze();
  const bad = violations.filter((v) => v.impact === "serious" || v.impact === "critical");
  expect(bad.map((v) => `${v.id}: ${v.nodes.map((n) => n.target).join(", ")}`)).toEqual([]);
}

test("a leader is elected, crashes, and is replaced", async ({ page }) => {
  await page.goto("/");
  const old = await waitForLeader(page);
  await nodeWindow(page, old).getByRole("button", { name: "Crash" }).click();
  await expect(title(page, old)).toHaveText(`Node ${old} - Stopped`);
  await expect(nodeWindow(page, old)).toContainText("has stopped");
  await waitForLeader(page, old);
  await nodeWindow(page, old).getByRole("button", { name: "Restart" }).click();
  await expect(nodeWindow(page, old)).toContainText("Follows node");
  await expect(page.locator("#events")).toContainText(`Node ${old} crashes`);
});

test("closing a node window asks before ending it", async ({ page }) => {
  await page.goto("/");
  await waitForLeader(page);
  await nodeWindow(page, 3).getByRole("button", { name: "Close" }).click();
  const box = page.getByRole("alertdialog");
  await expect(box).toContainText("End node 3?");
  await page.keyboard.press("Escape");
  await expect(title(page, 3)).not.toContainText("Stopped");
  await nodeWindow(page, 3).getByRole("button", { name: "Close" }).click();
  await box.getByRole("button", { name: "Crash" }).click();
  await expect(title(page, 3)).toHaveText("Node 3 - Stopped");
});

for (const name of ["Crash the leader", "Cut the leader off", "Leave a node behind"]) {
  test(`guide: ${name}`, async ({ page }) => {
    await page.goto("/");
    await page.getByRole("button", { name }).click();
    const next = page.locator(".guide-buttons button.default");
    for (let more = true; more; ) {
      await page.locator(".guide-page button.default:not(:disabled)").click({ timeout: 30_000 });
      await expect(next).toBeEnabled({ timeout: 60_000 });
      more = (await next.textContent()) !== "Finish";
      await next.click();
    }
    await expect(page.locator(".guide-list")).toBeVisible();
    if (name === "Cut the leader off") {
      await expect(page.locator("#ops .op").first()).toContainText("color is blue.");
      await expect(page.locator("#events")).toContainText("throws away");
    }
    if (name === "Leave a node behind") await expect(page.locator("#events")).toContainText("It loads a snapshot");
  });
}

test("split and heal the network", async ({ page }) => {
  await page.goto("/");
  await waitForLeader(page);
  await page.locator("#side-3-A + label").click();
  await page.getByRole("button", { name: "Split" }).click();
  await expect(nodeWindow(page, 3)).toContainText("Side A");
  await expect(nodeWindow(page, 4)).toContainText("Side B");
  await expect(page.getByRole("button", { name: "Split" })).toBeDisabled();
  await page.getByRole("button", { name: "Heal" }).click();
  await expect(nodeWindow(page, 3)).not.toContainText("Side A");
});

test("put, get and delete through the client window", async ({ page }) => {
  await page.goto("/");
  await waitForLeader(page);
  const first = page.locator("#ops .op").first();
  await page.locator("#op-key").fill("fruit");
  await page.locator("#op-value").fill("pear");
  await page.getByRole("button", { name: "Send" }).click();
  await expect(first).toContainText("Committed as entry");
  await page.locator("#op-kind").selectOption("get");
  await page.getByRole("button", { name: "Send" }).click();
  await expect(first).toContainText("fruit is pear.");
  await page.locator("#op-kind").selectOption("delete");
  await page.getByRole("button", { name: "Send" }).click();
  await expect(first).toContainText("Committed as entry");
  await page.locator("#op-key").fill("");
  await page.getByRole("button", { name: "Send" }).click();
  await expect(page.getByRole("alertdialog")).toContainText("Type a key first.");
  await page.keyboard.press("Enter");
  await expect(page.locator("#op-key")).toBeFocused();
  problems = problems.filter((p) => !p.includes("400")); // the refusal above
});

test("pause, step and speed", async ({ page }) => {
  await page.goto("/");
  await waitForLeader(page);
  await page.locator("#run").click();
  await expect(page.locator("#run")).toHaveText("Run");
  const clock = page.locator("#clock");
  const before = await clock.textContent();
  await page.waitForTimeout(400);
  expect(await clock.textContent()).toBe(before);
  for (let i = 0; i < 10; i++) await page.locator("#step").click();
  await expect(clock).not.toHaveText(before);
  await expect(page.locator("#run")).toHaveText("Run");
  await page.locator("#speed").focus();
  await page.keyboard.press("End");
  await page.locator("#run").click();
  await expect(page.locator("#speed-text")).toHaveText("10 times faster");
});

test("the event log filters", async ({ page }) => {
  await page.goto("/");
  await waitForLeader(page);
  await expect(page.locator("#events")).toContainText("is the leader for term");
  await page.locator("label[for=log-Elections]").click();
  await expect(page.locator("#events")).not.toContainText("is the leader for term");
  await page.locator("#log-find").fill("no such thing");
  await expect(page.locator("#log-count")).toContainText("None of the last");
});

test("windows drag, minimize, and follow the keyboard", async ({ page }) => {
  await page.goto("/");
  await waitForLeader(page);
  const box = await nodeWindow(page, 1).boundingBox();
  await page.mouse.move(box.x + 60, box.y + 10);
  await page.mouse.down();
  await page.mouse.move(box.x + 160, box.y + 70, { steps: 4 });
  await page.mouse.up();
  const moved = await nodeWindow(page, 1).boundingBox();
  expect([moved.x - box.x, moved.y - box.y]).toEqual([100, 60]);

  await nodeWindow(page, 1).getByRole("button", { name: "Minimize" }).click();
  await expect(nodeWindow(page, 1)).toBeHidden();
  await page.locator("#tasks button").first().click();
  await expect(nodeWindow(page, 1)).toBeVisible();

  await page.locator("#start").focus();
  await page.keyboard.press("Enter");
  await page.keyboard.press("w"); // What is Raft, or Windows: the first match
  await page.keyboard.press("ArrowRight");
  await page.keyboard.press("e"); // Event log
  await page.keyboard.press("Enter");
  await expect(page.locator("#w-log")).toBeFocused();

  await nodeWindow(page, 2).getByRole("button", { name: "Node 2 window menu" }).click();
  await page.keyboard.press("Enter"); // Move comes first, as Restore is not available
  const at = await nodeWindow(page, 2).boundingBox();
  await page.keyboard.press("ArrowLeft");
  await page.keyboard.press("Enter");
  expect((await nodeWindow(page, 2).boundingBox()).x).toBe(at.x - 10);
});

test("two tabs see the same cluster", async ({ page, context }) => {
  const other = await context.newPage();
  await page.goto("/");
  await other.goto("/");
  await waitForLeader(page);
  await nodeWindow(page, 5).getByRole("button", { name: "Crash" }).click();
  await expect(title(other, 5)).toHaveText("Node 5 - Stopped");
  await other.locator("#run").click();
  await expect(page.locator("#run")).toHaveText("Run");
});

test("a lost connection says so and recovers", async ({ page }) => {
  await page.route("**/events", (r) => r.abort());
  await page.goto("/");
  await expect(page.getByRole("alert")).toContainText("stopped answering");
  await page.unroute("**/events");
  await page.reload();
  await waitForLeader(page);
  await expect(page.getByRole("alert")).toHaveCount(0);
  problems = [];
});

test("no serious accessibility problems", async ({ page }) => {
  await page.goto("/");
  await waitForLeader(page);
  await nodeWindow(page, 4).getByRole("button", { name: "Crash" }).click();
  await page.locator("#run").click();
  await audit(page);
  await nodeWindow(page, 1).getByRole("button", { name: "Properties" }).click();
  for (const tab of ["General", "Log", "Data", "Followers"]) {
    await page.getByRole("tab", { name: tab }).click();
    await audit(page);
  }
  await page.locator("#start").click();
  await audit(page);
  await page.getByRole("menuitem", { name: "Shut Down..." }).click();
  await audit(page);
  await page.goto("/kit.html");
  await audit(page);
});

test("phone: one column, map first, nothing cut off", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("/");
  await waitForLeader(page);
  const tops = await page.locator("#desktop .window:visible").evaluateAll((els) =>
    els.map((e) => ({ id: e.id, top: e.getBoundingClientRect().top, right: e.getBoundingClientRect().right })).sort((a, b) => a.top - b.top));
  expect(tops[0].id).toBe("w-map");
  expect(Math.max(...tops.map((t) => t.right))).toBeLessThanOrEqual(390);
  expect(new Set(tops.map((t) => t.top)).size).toBe(tops.length);
  expect(await page.evaluate(() => document.querySelector("#desktop").scrollWidth <= document.querySelector("#desktop").clientWidth)).toBe(true);
  await audit(page);
});
