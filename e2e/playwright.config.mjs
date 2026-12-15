import { defineConfig } from "@playwright/test";

const port = 9899;

export default defineConfig({
  testDir: ".",
  timeout: 90_000,
  workers: 1, // one shared cluster
  reporter: "list",
  use: {
    baseURL: `http://127.0.0.1:${port}`,
    channel: "chrome",
    viewport: { width: 1440, height: 900 },
  },
  webServer: {
    command: `go run ../cmd/raft98 demo -addr 127.0.0.1:${port} -seed 7 -speed 0.1`,
    url: `http://127.0.0.1:${port}`,
    reuseExistingServer: false,
    gracefulShutdown: { signal: "SIGTERM", timeout: 3000 },
  },
});
