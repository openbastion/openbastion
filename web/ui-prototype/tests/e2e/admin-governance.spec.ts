import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

test("Admin UI : groupes et rôles exposent leurs détails et permissions", async ({ page }) => {
  await page.goto("apps/admin-ui/#/identity/groups");
  await expect(page.getByRole("heading", { name: "Groups", exact: true })).toBeVisible();
  await page.getByLabel("Rechercher un groupe").fill("Finance");
  await expect(page.getByText("Finance Operations", { exact: true })).toBeVisible();
  await expect(page.locator("tbody tr").filter({ hasText: "Platform Engineering" })).toHaveCount(0);
  await page.getByLabel("Rechercher un groupe").clear();
  await page.getByRole("button", { name: "Inspecter" }).nth(1).click();
  await expect(page.getByRole("heading", { name: "Finance Operations" })).toBeVisible();
  await page.goto("apps/admin-ui/#/identity/roles");
  await expect(page.getByRole("heading", { name: "Roles & permissions" })).toBeVisible();
  await page.getByRole("button", { name: /Auditor/ }).click();
  await expect(page.getByRole("heading", { name: "Auditor" })).toBeVisible();
  await expect(page.getByText("reports.export")).toBeVisible();
});

test("Admin UI : revue des accès permet confirmation et révocation justifiée", async ({ page }) => {
  await page.goto("apps/admin-ui/#/governance/reviews");
  await expect(page.getByRole("heading", { name: "Access reviews" })).toBeVisible();
  await page.getByRole("button", { name: "Confirmer" }).first().click();
  await expect(page.getByText("Confirmé", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Révoquer" }).first().click();
  await page.getByLabel("Motif obligatoire").fill("Accès non requis après changement de fonction.");
  await page.getByRole("button", { name: "Confirmer la révocation" }).click();
  await expect(page.getByText("Révocation demandée", { exact: true })).toBeVisible();
});

test("Admin UI : accès d'urgence exige une justification et se clôture", async ({ page }) => {
  await page.goto("apps/admin-ui/#/governance/emergency");
  await page.getByRole("button", { name: "Demander un accès d'urgence" }).click();
  await expect(page.getByRole("heading", { name: "Demande d'accès d'urgence" })).toBeVisible();
  await page.getByLabel("Justification / ticket incident *").fill("INC-2026-8841 : panne critique du service transactionnel.");
  await page.getByRole("button", { name: "Simuler la demande" }).click();
  await expect(page.getByText("Simulation active", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Clôturer la simulation" }).click();
  await expect(page.getByText("Aucun accès", { exact: true })).toBeVisible();
});

test("Admin UI : recordings permet recherche, inspection et navigation de timeline", async ({ page }) => {
  await page.goto("apps/admin-ui/#/sessions/recordings");
  await expect(page.getByRole("heading", { name: "Recordings & replay" })).toBeVisible();
  await page.getByLabel("Rechercher un enregistrement").fill("s.dubois");
  await expect(page.getByText("ses-8F2A87", { exact: true })).toBeVisible();
  await expect(page.getByText("ses-8F2A61", { exact: true })).toHaveCount(0);
  await page.getByLabel("Rechercher un enregistrement").clear();
  await page.getByRole("button", { name: "Inspecter" }).nth(1).click();
  await expect(page.getByRole("heading", { name: /Lecteur de session/ })).toBeVisible();
  await page.getByRole("button", { name: "Lecture simulée" }).click();
  await expect(page.getByRole("button", { name: "Pause" })).toBeVisible();
  await page.getByRole("button", { name: /Événement sensible/ }).click();
  await expect(page.getByLabel("Position de relecture")).toHaveValue("4");
});

test("Admin UI : modules gouvernance et recordings sans violations Axe WCAG 2.2 AA", async ({ page }) => {
  for (const route of ["identity/groups", "identity/roles", "governance/reviews", "governance/emergency", "sessions/recordings"]) {
    await page.goto(`apps/admin-ui/#/${route}`);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, `${route}: ${JSON.stringify(results.violations.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.length })))}`).toEqual([]);
  }
});
