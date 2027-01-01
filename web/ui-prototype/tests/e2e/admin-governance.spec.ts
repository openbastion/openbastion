import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

test("Admin UI : groupes et rôles exposent leurs membres et permissions", async ({ page }) => {
  await page.goto("apps/admin-ui/#/identity/groups");
  await expect(page.getByRole("heading", { name: "Groups & memberships" })).toBeVisible();
  await page.getByLabel("Rechercher dans le modèle IAM").fill("Finance");
  await page.getByRole("button", { name: /Finance Operations/ }).click();
  await expect(page.getByRole("heading", { name: "Group membership" })).toBeVisible();
  await expect(page.getByRole("definition").filter({ hasText: "s.dubois" })).toBeVisible();
  await page.goto("apps/admin-ui/#/identity/roles");
  await page.getByRole("button", { name: /Auditor/ }).click();
  await expect(page.getByRole("heading", { name: "Permission matrix" })).toBeVisible();
  await expect(page.getByLabel("audit:read")).toBeChecked();
});

test("Admin UI : revue des accès permet confirmation et révocation justifiée", async ({ page }) => {
  await page.goto("apps/admin-ui/#/governance/reviews");
  await page.getByLabel("Rechercher un droit à revoir").fill("postgres-primary");
  await page.getByRole("button", { name: "Examiner" }).click();
  await page.getByLabel("Justification de révocation (si nécessaire)").fill("Accès non requis après changement de fonction.");
  await page.getByRole("button", { name: "Demander la révocation" }).click();
  await expect(page.locator("p[role='status']")).toContainText("révocation demandée avec justification");
  await page.getByLabel("Rechercher un droit à revoir").fill("k8s-prod-eu1");
  await page.getByRole("button", { name: "Examiner" }).click();
  await page.getByRole("button", { name: "Confirmer le droit" }).click();
  await expect(page.locator("p[role='status']")).toContainText("accès attesté");
});

test("Admin UI : accès d'urgence exige justification, ticket et MFA avant approbation", async ({ page }) => {
  await page.goto("apps/admin-ui/#/governance/emergency");
  await page.getByRole("button", { name: "Demander un accès d'urgence" }).click();
  await expect(page.getByRole("heading", { name: "Demande d'accès break-glass" })).toBeVisible();
  await page.getByLabel("Justification détaillée *").fill("Incident critique : restauration du service transactionnel.");
  await page.getByLabel("Ticket d'incident *").fill("INC-2026-8841");
  await page.getByRole("button", { name: "Soumettre pour approbation" }).click();
  const request = page.locator("tbody tr").filter({ hasText: "BG-DEMO-4" });
  await expect(request).toContainText("Awaiting approval");
  await request.getByRole("button", { name: "Approuver" }).click();
  await expect(page.locator("p[role='status']")).toContainText("statut local mis à jour");
  await expect(request).toContainText("Active");
});

test("Admin UI : recordings permet recherche, inspection et navigation de timeline", async ({ page }) => {
  await page.goto("apps/admin-ui/#/sessions/recordings");
  await expect(page.getByRole("heading", { name: "Recordings & replay" })).toBeVisible();
  await page.locator("tbody tr").filter({ hasText: "ses-8F2A87" }).getByRole("button", { name: "Ouvrir" }).click();
  await expect(page.getByRole("heading", { name: /Replay workspace · ses-8F2A87/ })).toBeVisible();
  await page.getByRole("tab", { name: "Commands" }).click();
  await expect(page.getByRole("button", { name: /Get-Service/ }).first()).toBeVisible();
  await page.getByRole("button", { name: "Lecture simulée" }).click();
  await expect(page.getByRole("button", { name: "Pause simulée" })).toBeVisible();
  await page.getByLabel("Recherche d'événement").fill("clipboard");
  await page.getByRole("button", { name: /Clipboard copy detected/ }).last().click();
  await expect(page.getByText("04:18 · Clipboard copy detected")).toBeVisible();
});

test("Admin UI : les modules Infrastructure, Sessions, Audit et Operations sont fonctionnels", async ({ page }) => {
  await page.goto("apps/admin-ui/#/infrastructure/networks");
  await expect(page.getByRole("heading", { name: "Network zones" })).toBeVisible();
  await page.getByLabel("Rechercher une zone réseau").fill("Legacy DMZ");
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await page.goto("apps/admin-ui/#/infrastructure/gateways");
  await page.getByText("gw-us-01", { exact: true }).click();
  await page.getByRole("button", { name: "Drainer la gateway" }).click();
  await expect(page.locator("p[role='status']")).toContainText("drainage simulé");
  await page.goto("apps/admin-ui/#/sessions/policies");
  await page.getByRole("button", { name: "Simuler la politique" }).click();
  await expect(page.locator("div[role='status']").last()).toContainText("MATCH · Production privileged");
  await page.goto("apps/admin-ui/#/security/reports");
  await page.getByRole("button", { name: "Vérifier l'intégrité (démo)" }).click();
  await expect(page.getByText("Continuité de la fixture : conforme", { exact: false })).toBeVisible();
  await page.goto("apps/admin-ui/#/operations/integrations");
  const serviceNow = page.locator("tbody tr").filter({ hasText: "ServiceNow" });
  await serviceNow.getByRole("button", { name: "Tester" }).click();
  await expect(page.locator("p[role='status']")).toContainText("Aucun endpoint externe contacté");
  await page.goto("apps/admin-ui/#/operations/settings");
  const mfaRow = page.locator("tbody tr").filter({ hasText: "MFA for privileged roles" });
  await mfaRow.getByRole("button", { name: "Préparer" }).click();
  await expect(page.locator("p[role='status']")).toContainText("Modification préparée localement");
  await expect(mfaRow).toContainText("Draft pending");
});

test("Admin UI : gouvernance, replay et operations sans violations Axe WCAG 2.2 AA", async ({ page }) => {
  for (const route of ["identity/groups", "identity/roles", "governance/reviews", "governance/emergency", "sessions/recordings", "operations/tenants", "operations/ha"]) {
    await page.goto("apps/admin-ui/#/" + route);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, route + ": " + JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact, nodes: v.nodes.length })))).toEqual([]);
  }
});

test("Admin UI : les principaux modules restent utilisables sur mobile", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  for (const route of ["identity/groups", "identity/roles", "governance/reviews", "governance/emergency", "sessions/recordings", "infrastructure/networks", "operations/tenants", "operations/ha"]) {
    await page.goto("apps/admin-ui/#/" + route);
    await expect(page.locator("main")).toBeVisible();
    const dimensions = await page.evaluate(() => ({ viewport: document.documentElement.clientWidth, content: document.documentElement.scrollWidth }));
    expect(dimensions.content, route + " déborde à 390px").toBeLessThanOrEqual(dimensions.viewport + 1);
  }
});
