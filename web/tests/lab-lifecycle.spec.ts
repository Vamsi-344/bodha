import { expect, test } from "@playwright/test";

test("checks saved Python revisions and completes the real lab lifecycle", async ({ browser }) => {
  test.setTimeout(120_000);
  const origin = process.env.BODHA_LAB_TEST_ORIGIN;
  const invite = process.env.BODHA_LAB_TEST_INVITE;
  test.skip(!origin || !invite, "Requires a disposable rootless lab host and one-time invitation");
  if (!origin || !invite) return;
  const url = new URL(origin);
  if (url.origin !== "http://127.0.0.1:3000") {
    throw new Error("Run this destructive lifecycle test through a disposable loopback tunnel");
  }

  const context = await browser.newContext({ permissions: ["clipboard-read", "clipboard-write"] });
  const page = await context.newPage();
  page.on("dialog", dialog => void dialog.accept());
  await page.goto(url.origin);
  await page.getByRole("button", { name: "Get started with an invite" }).click();
  await page.getByLabel("Invitation code").fill(invite);
  await page.getByLabel("Email").fill(`lab-${Date.now()}@example.invalid`);
  await page.getByLabel("Password", { exact: true }).fill("disposable browser test only");
  await page.getByRole("button", { name: "Create account" }).click();
  await page.getByRole("button", { name: "Create a learning path" }).click();
  await page.getByLabel("What would you like to learn?").fill("Practice binary search");
  await page.getByRole("button", { name: "Create my path" }).click();
  await expect(page.getByRole("alert").filter({ hasText: "Choose an answer for each of the three diagnostic questions." })).toBeVisible();
  for (const value of ["sorted", "empty", "halve"]) {
    await page.locator(`input[type=radio][value=${value}]`).check();
  }
  await page.getByRole("button", { name: "Create my path" }).click();
  const practiceLesson = page.getByRole("article").filter({ hasText: "Find a target in a sorted array" });
  await expect(practiceLesson.getByText("Python lab", { exact: true })).toBeVisible();
  await practiceLesson.getByRole("link", { name: /Open lesson and lab/ }).click();
  if (process.env.BODHA_LIVE_MENTOR_TEST === "1") {
    const mentor = page.getByRole("region", { name: "AI mentor" });
    await mentor.getByLabel("Your question").fill("How should I reason about an empty input?");
    await mentor.getByRole("button", { name: "Ask for a hint" }).click();
    await expect(mentor.getByRole("heading", { name: "Hint", exact: true })).toBeVisible({ timeout: 45_000 });
  }
  await page.getByRole("button", { name: "Start lab" }).click();
  await expect(page.getByText("Terminal connected")).toBeVisible({ timeout: 45_000 });

  await page.getByRole("button", { name: "Check solution" }).click();
  await expect(page.getByText("Some checks need work")).toBeVisible({ timeout: 15_000 });
  await expect(page.getByText("Trace the candidate range", { exact: false })).toBeVisible();
  await page.reload();
  await expect(page.getByText("Some checks need work")).toBeVisible();

  const source = [
    "def binary_search(values, target):",
    "    low, high = 0, len(values) - 1",
    "    while low <= high:",
    "        mid = (low + high) // 2",
    "        if values[mid] == target:",
    "            return mid",
    "        if values[mid] < target:",
    "            low = mid + 1",
    "        else:",
    "            high = mid - 1",
    "    return -1",
    "",
    "if __name__ == '__main__':",
    "    print('BODHA' + '_EDITOR_PROOF')",
  ].join("\n");
  await page.evaluate(text => navigator.clipboard.writeText(text), source);
  await page.locator(".monaco-editor .view-line").first().click();
  await page.keyboard.press("ControlOrMeta+A");
  await page.keyboard.press("ControlOrMeta+V");
  await expect(page.getByRole("button", { name: "Save and check" })).toBeEnabled();
  await page.reload();
  await page.getByRole("button", { name: "Save and check" }).click();
  await expect(page.getByText("All checks passed")).toBeVisible({ timeout: 15_000 });
  await expect(page.getByRole("link", { name: "Open the next lesson" })).toBeVisible();

  await page.reload();
  await expect(page.getByText("All checks passed")).toBeVisible();
  await expect(page.getByText("Terminal connected")).toBeVisible({ timeout: 15_000 });
  await page.getByLabel("Lab terminal", { exact: true }).click();
  await page.keyboard.type("python solution.py");
  await page.keyboard.press("Enter");
  await expect(page.locator(".xterm-rows")).toContainText("BODHA_EDITOR_PROOF");

  await page.getByRole("button", { name: "Reset lab" }).click();
  await expect(page.locator(".monaco-editor .view-lines")).toContainText("Return the index", { timeout: 25_000 });
  await expect(page.getByText("Terminal connected")).toBeVisible();
  await page.getByRole("button", { name: "Stop lab" }).click();
  await expect(page.getByText("Lab stopped.", { exact: true })).toBeVisible({ timeout: 20_000 });
  await context.close();
});
