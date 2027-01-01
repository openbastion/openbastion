import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

const adminRoutes = [
  "overview",
  "infrastructure/assets", "infrastructure/groups", "infrastructure/gateways",
  "infrastructure/connectors", "infrastructure/networks", "infrastructure/environments", "infrastructure/protocols",
  "identity/users", "identity/groups", "identity/roles", "identity/providers", "identity/policies", "identity/service-accounts",
  "governance/requests", "governance/workflows", "governance/reviews", "governance/emergency",
  "sessions/active", "sessions/workbench", "sessions/mine", "sessions/history", "sessions/alerts", "sessions/reviews", "sessions/commands", "sessions/recordings", "sessions/policies",
  "security/audit", "security/auth-events", "security/commands", "security/alerts", "security/reports",
  "operations/health", "operations/tenants", "operations/ha", "operations/diagnostics", "operations/integrations", "operations/settings",
];

const portalRoutes = [
  "", "resources", "resources/ast-001", "sessions", "requests", "activity", "notifications", "profile", "security",
];

for (const route of adminRoutes) {
  test("UX review Admin � " + route + " � WCAG and responsive", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto("apps/admin-ui/#/" + route);
    await expect(page.locator("main")).toBeVisible();
    await expect(page.locator("main h1").first()).toBeVisible();
    const dimensions = await page.evaluate(() => ({ viewport: document.documentElement.clientWidth, content: document.documentElement.scrollWidth }));
    expect(dimensions.content, route + " horizontal overflow").toBeLessThanOrEqual(dimensions.viewport + 1);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, route + ": " + JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact, nodes: v.nodes.length })))).toEqual([]);
  });
}

for (const route of portalRoutes) {
  test("UX review Portal � " + (route || "home") + " � WCAG and responsive", async ({ page }) => {
    await page.setViewportSize({ width: 390, height: 844 });
    await page.goto("apps/user-portal/#/" + route);
    await expect(page.locator("main")).toBeVisible();
    await expect(page.locator("main h1").first()).toBeVisible();
    const dimensions = await page.evaluate(() => ({ viewport: document.documentElement.clientWidth, content: document.documentElement.scrollWidth }));
    expect(dimensions.content, route + " horizontal overflow").toBeLessThanOrEqual(dimensions.viewport + 1);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, route + ": " + JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact, nodes: v.nodes.length })))).toEqual([]);
  });
}

test("Admin UI : les alertes et la rubrique active suivent le contexte de navigation", async ({ page }) => {
  await page.goto("apps/admin-ui/#/identity/groups");
  await expect(page.getByRole("link", { name: "Identity & access" })).toHaveAttribute("aria-current", "location");
  await page.getByRole("button", { name: "Notifications" }).click();
  await expect(page).toHaveURL(/security\/alerts/);
  await expect(page.getByRole("heading", { name: /Security alerts/i })).toBeVisible();
});

test("User Portal : la recherche globale propose des ressources et ouvre le catalogue filtré", async ({ page }) => {
  await page.goto("apps/user-portal/#/");
  const search = page.getByRole("combobox", { name: "Rechercher des ressources" });
  await search.fill("api-prod");
  await expect(page.getByRole("listbox", { name: "Résultats des ressources" })).toBeVisible();
  await expect(page.getByRole("option", { name: /api-prod-01/ })).toBeVisible();
  await search.press("Enter");
  await expect(page).toHaveURL(/resources/);
  await expect(page.getByRole("heading", { name: "Ressources" })).toBeVisible();
  await expect(page.getByText("api-prod-01")).toBeVisible();
});

test("Admin UI : une route inconnue affiche une vraie page 404", async ({ page }) => {
  await page.goto("apps/admin-ui/#/this-route-does-not-exist");
  await expect(page.getByRole("heading", { name: "Page introuvable" })).toBeVisible();
  await page.getByRole("link", { name: /Retour à la vue d'ensemble/ }).click();
  await expect(page.getByRole("heading", { name: "Security command center" })).toBeVisible();
});

test("Les tableaux défilants des deux applications sont accessibles au clavier", async ({ page }) => {
  await page.goto("apps/admin-ui/#/identity/users");
  const adminTable = page.getByRole("region", { name: "Tableau de données défilant" }).first();
  await adminTable.focus();
  await expect(adminTable).toBeFocused();
  await page.goto("apps/user-portal/#/security");
  const portalTable = page.getByRole("region", { name: "Tableau de données défilant" }).first();
  await portalTable.focus();
  await expect(portalTable).toBeFocused();
});
