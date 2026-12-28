import { test, expect } from "@playwright/test";

test("Admin UI : le raccourci clavier ouvre la recherche globale", async function ({ page }) {
  await page.goto("apps/admin-ui/#/overview");
  await page.keyboard.press("Control+k");
  await expect(page.getByRole("dialog")).toBeVisible();
  await expect(page.getByLabel("Rechercher un module")).toBeFocused();
});

test("User Portal : le raccourci clavier et le lien de saut sont utilisables", async function ({ page }) {
  await page.goto("apps/user-portal/#/");
  await page.keyboard.press("Control+k");
  await expect(page.getByRole("combobox", { name: "Rechercher des ressources" })).toBeFocused();
  await page.reload();
  await page.keyboard.press("Tab");
  const skipLink = page.getByRole("link", { name: "Aller au contenu" });
  await expect(skipLink).toBeFocused();
  await skipLink.press("Enter");
  await expect(page.locator("#portal-main")).toBeFocused();
});
