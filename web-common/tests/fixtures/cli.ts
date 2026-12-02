import { expect, type Page } from "@playwright/test";
import {
  execAsync,
  spawnAndMatch,
  type SpawnAndMatchResult,
} from "@rilldata/web-common/tests/utils/spawn.ts";

export async function cliLogin(page: Page) {
  // Run the login command and capture the verification URL
  const { process, match }: SpawnAndMatchResult = await spawnAndMatch(
    "rill",
    ["login", "--interactive=false"],
    /Open this URL in your browser to confirm the login: (.*)\n/,
  );

  const verificationUrl = match[1];

  // Manually navigate to the verification URL
  await page.goto(verificationUrl);

  // Confirm enables only after a pointer move once the page has been shown for a moment (see createDeliberateActionGate).
  const confirm = page.getByRole("button", { name: /confirm/i });
  await expect(async () => {
    await page.mouse.move(Math.random() * 100, Math.random() * 100);
    await expect(confirm).toBeEnabled({ timeout: 200 });
  }).toPass();
  await confirm.click();

  // Wait for the process to complete
  await new Promise((resolve, reject) => {
    process.on("close", (code) => {
      if (code === 0) resolve(null);
      else reject(new Error(`Process exited with code ${code}`));
    });
  });
}

export async function cliLogout() {
  await execAsync("rill logout");
}
