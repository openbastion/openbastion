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

test("Admin UI : les six modules opérationnels exposent recherche, inspection et création locale", async ({ page }) => {
  const modules = [
    { route: "infrastructure/networks", heading: "Networks", search: "Production", expected: "Production EU", create: "Ajouter une zone" },
    { route: "infrastructure/gateways", heading: "Gateways", search: "gw-eu", expected: "gw-eu-01", create: "Enregistrer une gateway" },
    { route: "sessions/policies", heading: "Session policies", search: "Production", expected: "Production · strict", create: "Créer une politique" },
    { route: "security/reports", heading: "Compliance reports", search: "SOC 2", expected: "Privileged access review", create: "Nouveau rapport" },
    { route: "operations/integrations", heading: "Integrations", search: "Splunk", expected: "Splunk HEC", create: "Ajouter une intégration" },
    { route: "operations/settings", heading: "Platform settings", search: "MFA", expected: "MFA for privileged roles", create: "Modifier les paramètres" },
  ];
  for (const module of modules) {
    await page.goto(`apps/admin-ui/#/${module.route}`);
    await expect(page.getByRole("heading", { name: module.heading, exact: true })).toBeVisible();
    await page.getByLabel(`Rechercher dans ${module.heading}`).fill(module.search);
    await expect(page.getByRole("table").getByText(module.expected, { exact: true })).toBeVisible();
    await page.getByLabel(`Rechercher dans ${module.heading}`).clear();
    await page.getByRole("button", { name: module.create }).click();
    await expect(page.getByRole("heading", { name: module.create })).toBeVisible();
    await page.getByLabel("Nom *").fill(`Demo ${module.heading}`);
    await page.getByRole("button", { name: "Enregistrer en local" }).click();
    await expect(page.getByRole("status").filter({ hasText: `Demo ${module.heading}` })).toBeVisible();
  }
});

test("Admin UI : contrôles paramètres restent locaux et accessibles", async ({ page }) => {
  await page.goto("apps/admin-ui/#/operations/settings");
  const mfa = page.getByRole("checkbox", { name: "MFA for privileged roles", exact: true });
  await expect(mfa).toBeChecked();
  await mfa.uncheck();
  await expect(mfa).not.toBeChecked();
  await expect(page.getByRole("status").filter({ hasText: "Aucun paramètre de sécurité réel n'a changé" })).toBeVisible();
});

test("Admin UI : six modules opérationnels sans violations Axe WCAG 2.2 AA", async ({ page }) => {
  for (const route of ["infrastructure/networks", "infrastructure/gateways", "sessions/policies", "security/reports", "operations/integrations", "operations/settings"]) {
    await page.goto(`apps/admin-ui/#/${route}`);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, `${route}: ${JSON.stringify(results.violations.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.length })))}`).toEqual([]);
  }
});

test("Admin UI : les six modules opérationnels restent utilisables sur mobile", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  for (const route of ["infrastructure/networks", "infrastructure/gateways", "sessions/policies", "security/reports", "operations/integrations", "operations/settings"]) {
    await page.goto(`apps/admin-ui/#/${route}`);
    await expect(page.locator("main")).toBeVisible();
    const dimensions = await page.evaluate(() => ({ viewport: document.documentElement.clientWidth, content: document.documentElement.scrollWidth }));
    expect(dimensions.content, `${route} déborde à 390px`).toBeLessThanOrEqual(dimensions.viewport + 1);
  }
});
