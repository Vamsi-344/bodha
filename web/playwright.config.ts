import { defineConfig } from "@playwright/test";

export default defineConfig({
  testDir: "./tests",
  retries: 0,
  reporter: "list",
  use: { channel: process.env.BODHA_LAB_TEST_BROWSER_CHANNEL },
});
