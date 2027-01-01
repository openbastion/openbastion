import { test, expect } from "@playwright/test";

test("Capture des workspaces SSH et RDP de démonstration", async ({ page }) => {
  await page.goto("apps/user-portal/#/resources");
  const ssh = page.locator("article.resource-card").filter({ hasText: "api-prod-01" });
  await ssh.getByRole("button", { name: "Se connecter" }).click();
  await page.getByRole("button", { name: "Démarrer la session" }).click();
  await expect(page.getByLabel("Commande de démonstration")).toBeVisible();
  await page.screenshot({ path: "research/screenshots/new/portal-session-ssh.png", fullPage: true });

  await page.goto("apps/user-portal/#/resources");
  const rdp = page.locator("article.resource-card").filter({ hasText: "win-finance-02" });
  await rdp.getByRole("button", { name: "Se connecter" }).click();
  await page.getByRole("button", { name: "Démarrer la session" }).click();
  await expect(page.getByText("Bureau distant simulé")).toBeVisible();
  await expect(page.getByRole("tablist", { name: "Sessions ouvertes" }).getByRole("tab")).toHaveCount(2);
  await page.screenshot({ path: "research/screenshots/new/portal-session-rdp-multisession.png", fullPage: true });
});
