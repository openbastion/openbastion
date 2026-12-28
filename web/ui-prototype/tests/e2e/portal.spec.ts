import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

test("User Portal : démarrer et terminer une session SSH de démonstration", async ({ page }) => {
  await page.goto("apps/user-portal/#/resources");
  const resource = page.locator("article.resource-card").filter({ hasText: "api-prod-01" });
  await resource.getByRole("button", { name: "Se connecter" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.getByRole("button", { name: "Démarrer la session" }).click();
  await expect(page.getByRole("heading", { name: "Mes sessions" })).toBeVisible();
  await expect(page.getByText("api-prod-01").first()).toBeVisible();
  const terminalInput = page.getByLabel("Commande de démonstration");
  await terminalInput.fill("whoami");
  await terminalInput.press("Enter");
  await expect(page.getByText(/Commande simulée/)).toBeVisible();
  await page.getByRole("button", { name: "Terminer la session" }).click();
  const endDialog = page.getByRole("dialog");
  await expect(endDialog).toBeVisible();
  await endDialog.getByRole("button", { name: "Annuler" }).click();
  await expect(page.getByRole("heading", { name: "Mes sessions" })).toBeVisible();
  await page.getByRole("button", { name: "Terminer la session" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Terminer la session" }).click();
  await expect(page.getByText(/Aucune session ouverte/)).toBeVisible();
});

test("User Portal : la vue liste conserve le parcours de demande", async ({ page }) => {
  await page.goto("apps/user-portal/#/resources");
  await page.getByRole("button", { name: "Liste" }).click();
  const resource = page.locator(".portal-list-item").filter({ hasText: "postgres-primary" });
  await resource.getByRole("button").first().click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.getByLabel("Justification *").fill("Analyse incident base de donnees INC-2841");
  await page.getByRole("button", { name: "Envoyer la demande" }).click();
  await expect(page.getByRole("heading", { name: "Mes demandes" })).toBeVisible();
});

test("User Portal : demander un accès avec justification obligatoire", async ({ page }) => {
  await page.goto("apps/user-portal/#/resources");
  const resource = page.locator("article.resource-card").filter({ hasText: "postgres-primary" });
  await resource.getByRole("button", { name: "Demander l'accès" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  const submit = page.getByRole("button", { name: "Envoyer la demande" });
  await expect(submit).toBeDisabled();
  await page.getByLabel("Justification *").fill("Diagnostic incident transactionnel INC-2841");
  await expect(submit).toBeEnabled();
  await submit.click();
  await expect(page.getByRole("heading", { name: "Mes demandes" })).toBeVisible();
  await expect(page.getByText("REQ-DEMO-4")).toBeVisible();
});

test("User Portal : responsive et accessibilité de l'accueil", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("apps/user-portal/#/");
  await expect(page.getByRole("heading", { name: "Bienvenue dans votre espace" })).toBeVisible();
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
  expect(overflow).toBe(false);
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.length })), null, 2)).toEqual([]);
});

test("User Portal : workspace multi-session SSH + RDP et reprise contrôlée", async ({ page }) => {
  await page.goto("apps/user-portal/#/resources");
  const ssh = page.locator("article.resource-card").filter({ hasText: "api-prod-01" });
  await ssh.getByRole("button", { name: "Se connecter" }).click();
  await page.getByRole("button", { name: "Démarrer la session" }).click();

  await page.goto("apps/user-portal/#/resources");
  const rdp = page.locator("article.resource-card").filter({ hasText: "win-finance-02" });
  await rdp.getByRole("button", { name: "Se connecter" }).click();
  await page.getByRole("button", { name: "Démarrer la session" }).click();

  const tabs = page.getByRole("tablist", { name: "Sessions ouvertes" }).getByRole("tab");
  await expect(tabs).toHaveCount(2);
  await tabs.filter({ hasText: "api-prod-01" }).click();
  await expect(page.getByLabel("Commande de démonstration")).toBeVisible();
  await tabs.filter({ hasText: "win-finance-02" }).click();
  await expect(page.getByText("Bureau distant simulé")).toBeVisible();
  await page.getByRole("button", { name: "Terminer la session" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Terminer la session" }).click();
  await expect(page.getByRole("tablist", { name: "Sessions ouvertes" }).getByRole("tab")).toHaveCount(1);
  await page.getByRole("button", { name: "Terminer la session" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Terminer la session" }).click();
  await expect(page.getByText(/Aucune session ouverte/)).toBeVisible();
  await page.getByRole("button", { name: "Reprendre \(démo\)" }).first().click();
  await expect(page.getByRole("tablist", { name: "Sessions ouvertes" }).getByRole("tab")).toHaveCount(1);
});

test("User Portal : fiche ressource, notifications, langue et thème", async ({ page }) => {
  await page.goto("apps/user-portal/#/resources");
  await page.getByRole("link", { name: "api-prod-01" }).click();
  await expect(page.getByRole("heading", { name: "api-prod-01" })).toBeVisible();
  await expect(page.getByText("10.24.8.11")).toBeVisible();

  await page.getByRole("link", { name: "Notifications" }).click();
  await expect(page.getByRole("heading", { name: "Notifications" })).toBeVisible();
  await page.getByRole("button", { name: "Tout marquer comme lu" }).click();
  await expect(page.getByText("Lu").first()).toBeVisible();

  await page.getByRole("button", { name: "Changer de langue" }).click();
  await expect(page.getByRole("link", { name: "Home" })).toBeVisible();
  await page.getByRole("button", { name: "Changer de thème" }).click();
  await expect.poll(() => page.locator("html").getAttribute("data-theme")).toBe("dark");
});

test("User Portal : contraste automatisé en thème sombre", async ({ page }) => {
  await page.goto("apps/user-portal/#/");
  await page.getByRole("button", { name: "Changer de thème" }).click();
  await expect.poll(() => page.locator("html").getAttribute("data-theme")).toBe("dark");
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.length })), null, 2)).toEqual([]);
});
test("User Portal : Account Security gère les facteurs MFA et les appareils de confiance", async ({ page }) => {
  await page.goto("apps/user-portal/#/security");
  await expect(page.getByRole("heading", { name: "Sécurité du compte" })).toBeVisible();
  const passkeyRow = page.locator(".portal-list-item").filter({ hasText: "Passkey / WebAuthn" });
  await passkeyRow.getByRole("button", { name: "Configurer" }).click();
  await expect(page.getByRole("status")).toContainText("Enregistrement de passkey simulé");
  const totpRow = page.locator(".portal-list-item").filter({ hasText: "TOTP" });
  await totpRow.getByRole("button", { name: "Gérer" }).click();
  const disableDialog = page.getByRole("dialog");
  await expect(disableDialog).toBeVisible();
  await disableDialog.getByRole("button", { name: "Annuler" }).click();
  await expect(totpRow).toContainText("Activé");
  await totpRow.getByRole("button", { name: "Gérer" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Confirmer" }).click();
  await expect(page.getByRole("status")).toContainText("Désactivation TOTP simulée");
  await expect(totpRow).toContainText("Non configuré");
  const safariRow = page.locator("tbody tr").filter({ hasText: "Safari · macOS" });
  await safariRow.getByRole("button", { name: "Révoquer" }).click();
  const revokeDialog = page.getByRole("dialog");
  await expect(revokeDialog).toBeVisible();
  await revokeDialog.getByRole("button", { name: "Annuler" }).click();
  await expect(page.locator("tbody tr")).toHaveCount(3);
  await safariRow.getByRole("button", { name: "Révoquer" }).click();
  await page.getByRole("dialog").getByRole("button", { name: "Confirmer" }).click();
  await expect(page.getByRole("status")).toContainText("Appareil révoqué dans la démonstration");
  await expect(page.locator("tbody tr")).toHaveCount(2);
  await page.getByRole("button", { name: "Régénérer les codes (démo)" }).click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.getByRole("dialog").getByRole("button", { name: "Confirmer" }).click();
  await expect(page.getByRole("status")).toContainText("Régénération simulée");
  await expect(page.getByText("valeurs masquées")).toBeVisible();
});

test("User Portal : Account Security est accessible et bilingue", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("apps/user-portal/#/security");
  let results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
  await page.getByRole("button", { name: "Changer de langue" }).click();
  await expect(page.getByRole("heading", { name: "Account security" })).toBeVisible();
  results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
});
test("User Portal : suivre une demande et inspecter sa chronologie de validation", async ({ page }) => {
  await page.goto("apps/user-portal/#/requests");
  await expect(page.getByRole("heading", { name: "Mes demandes" })).toBeVisible();
  await page.getByLabel("Rechercher une demande").fill("postgres-primary");
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await page.getByRole("button", { name: "Détails" }).click();
  await expect(page.getByRole("heading", { name: /Suivi de la demande/ })).toBeVisible();
  await expect(page.getByText("Chronologie de validation")).toBeVisible();
  await expect(page.getByText("En attente d'un approbateur")).toBeVisible();
  await page.getByRole("button", { name: "Fermer" }).click();
  await page.getByLabel("Rechercher une demande").fill("");
  await page.getByLabel("État de la demande").selectOption("approved");
  await expect(page.locator("tbody tr")).toHaveCount(1);
});

test("User Portal : Request tracking respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("apps/user-portal/#/requests");
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
  await page.getByRole("button", { name: "Changer de langue" }).click();
  await expect(page.getByRole("heading", { name: "My requests" })).toBeVisible();
});
test("User Portal : notifications et activité offrent recherche, lecture et navigation contextuelle", async ({ page }) => {
  await page.goto("apps/user-portal/#/notifications");
  await expect(page.getByRole("heading", { name: "Notifications" })).toBeVisible();
  await expect(page.getByText("4 non lues")).toBeVisible();
  await page.getByLabel("Catégorie notification").selectOption("Security");
  await expect(page.getByText("Nouveau facteur MFA détecté")).toBeVisible();
  await page.getByRole("button", { name: "Ouvrir" }).click();
  await expect(page.getByRole("heading", { name: "Sécurité du compte" })).toBeVisible();

  await page.goto("apps/user-portal/#/activity");
  await page.getByLabel("Rechercher dans l'activité").fill("session");
  await expect(page.locator(".portal-list-item")).toHaveCount(2);
  await page.locator(".portal-list-item").first().click();
  await expect(page.getByRole("heading", { name: "Détail de l'activité" })).toBeVisible();
});

test("User Portal : activity et notifications respectent WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  for (const route of ["activity", "notifications"]) {
    await page.goto("apps/user-portal/#/" + route);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, route + ": " + JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
  }
});
test("User Portal : profil et préférences configurent le workspace et les notifications", async ({ page }) => {
  await page.goto("apps/user-portal/#/profile");
  await expect(page.getByRole("heading", { name: "Profil et préférences" })).toBeVisible();
  await page.getByLabel("Protocole préféré").selectOption("RDP");
  await page.getByLabel("Fuseau horaire").selectOption("UTC");
  await page.getByLabel("Maintenance planifiée").check();
  await page.getByRole("button", { name: "Enregistrer les préférences" }).click();
  await expect(page.getByRole("status")).toContainText("Préférences enregistrées sur cet appareil");
  await page.goto("apps/user-portal/#/profile");
  await expect(page.getByLabel("Protocole préféré")).toHaveValue("RDP");
  await expect(page.getByLabel("Fuseau horaire")).toHaveValue("UTC");
  await expect(page.getByLabel("Maintenance planifiée")).toBeChecked();
  await page.getByRole("link", { name: "Ouvrir le centre de sécurité" }).click();
  await expect(page.getByRole("heading", { name: "Sécurité du compte" })).toBeVisible();
});

test("User Portal : Profile preferences respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("apps/user-portal/#/profile");
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
  await page.getByRole("button", { name: "Changer de langue" }).click();
  await expect(page.getByRole("heading", { name: "Profile & preferences" })).toBeVisible();
});
