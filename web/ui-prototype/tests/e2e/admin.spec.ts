import { test, expect } from "@playwright/test";
import AxeBuilder from "@axe-core/playwright";

test("Admin UI : créer un asset et retrouver un module avec la recherche globale", async ({ page }) => {
  await page.goto("apps/admin-ui/#/overview");
  await expect(page.getByRole("heading", { name: "Vue d'ensemble" })).toBeVisible();
  await page.getByRole("button", { name: /Ajouter un asset/ }).click();
  await expect(page.getByRole("heading", { name: "Assets" })).toBeVisible();
  await page.getByRole("button", { name: "Ajouter une ressource" }).click();
  await page.getByLabel("Nom de la ressource *").fill("demo-app-03");
  await page.getByLabel("Adresse / hostname *").fill("192.0.2.33");
  await page.getByRole("button", { name: "Ajouter à la démo" }).click();
  await expect(page.getByText("demo-app-03", { exact: true })).toBeVisible();

  await page.getByRole("button", { name: /Rechercher dans OpenBastion/ }).click();
  await page.getByLabel("Rechercher un module").fill("Audit");
  await expect(page.getByRole("link", { name: "Audit explorer" })).toBeVisible();
  await page.getByRole("link", { name: "Audit explorer" }).click();
  await expect(page.getByRole("heading", { name: "Audit explorer" })).toBeVisible();
});

test("Admin UI : navigation mobile sans débordement horizontal", async ({ page }) => {
  await page.setViewportSize({ width: 390, height: 844 });
  await page.goto("apps/admin-ui/#/overview");
  await expect(page.getByRole("heading", { name: "Vue d'ensemble" })).toBeVisible();
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
  expect(overflow).toBe(false);
  await page.getByRole("button", { name: "Ouvrir la navigation" }).click();
  await expect(page.getByRole("link", { name: "Identity & access" })).toBeVisible();
});

test("Admin UI : contrôles d'accessibilité du dashboard", async ({ page }) => {
  await page.goto("apps/admin-ui/#/overview");
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.length })), null, 2)).toEqual([]);
});

test("Admin UI : créer un utilisateur et configurer un connecteur", async ({ page }) => {
  await page.goto("apps/admin-ui/#/identity/users");
  await page.getByRole("button", { name: "Inviter un utilisateur" }).click();
  await page.getByLabel("Nom complet *").fill("Morgan Test");
  await page.getByLabel("Adresse e-mail *").fill("morgan.test@example.test");
  await page.getByRole("button", { name: "Créer l'invitation" }).click();
  await expect(page.getByText("morgan.test@example.test", { exact: true })).toBeVisible();

  await page.goto("apps/admin-ui/#/infrastructure/connectors");
  await page.getByRole("button", { name: "Ajouter un connecteur" }).click();
  await page.getByLabel("Nom *").fill("OIDC Demo Provider");
  await page.getByLabel("Endpoint *").fill("https://idp.example.test");
  await page.getByRole("button", { name: "Enregistrer le connecteur" }).click();
  await expect(page.getByText("OIDC Demo Provider", { exact: true })).toBeVisible();
});

test("Admin UI : examiner une demande, inspecter une session et diagnostiquer", async ({ page }) => {
  await page.goto("apps/admin-ui/#/governance/requests");
  await page.getByRole("button", { name: "Examiner" }).first().click();
  await page.getByRole("button", { name: "Approuver temporairement" }).click();
  await expect(page.getByText(/décision approuvée/)).toBeVisible();

  await page.goto("apps/admin-ui/#/sessions/active");
  await page.getByRole("button", { name: "Inspecter" }).first().click();
  await expect(page.getByRole("dialog")).toBeVisible();
  await page.getByRole("button", { name: "Contrôle" }).click();
  await page.getByRole("button", { name: "Terminer", exact: true }).click();
  await expect(page.getByRole("heading", { name: "Terminer cette session ?" })).toBeVisible();
  await page.getByRole("button", { name: "Confirmer la terminaison" }).click();
  await expect(page.getByText(/terminaison simulée/)).toBeVisible();

  await page.goto("apps/admin-ui/#/operations/diagnostics");
  await page.getByRole("button", { name: "Diagnostiquer" }).click();
  await expect(page.getByText("Authentication", { exact: true })).toBeVisible();
});

test("Admin UI : IdP, policy simulator et drill-down du dashboard", async ({ page }) => {
  await page.goto("apps/admin-ui/#/identity/providers");
  await page.getByRole("button", { name: "Ajouter un IdP" }).click();
  await page.getByLabel("Nom *").fill("Workforce OIDC");
  await page.getByLabel("Issuer / metadata URL *").fill("https://idp.example.test/.well-known/openid-configuration");
  await page.getByRole("button", { name: "Enregistrer en brouillon" }).click();
  await expect(page.getByText(/Workforce OIDC configuré en brouillon/)).toBeVisible();

  await page.goto("apps/admin-ui/#/identity/policies");
  await page.getByLabel("Principal").selectOption("Security Operator");
  await page.getByRole("button", { name: "Évaluer la décision" }).click();
  await expect(page.getByText("ALLOW · simulé")).toBeVisible();

  await page.goto("apps/admin-ui/#/overview");
  await page.getByRole("button", { name: "Voir les sessions du lundi" }).click();
  await expect(page.getByRole("heading", { name: "Sessions actives" })).toBeVisible();
});

test("Admin UI : petit écran 320 px sans débordement horizontal", async ({ page }) => {
  await page.setViewportSize({ width: 320, height: 740 });
  await page.goto("apps/admin-ui/#/overview");
  const overflow = await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth);
  expect(overflow).toBe(false);
});


test("Admin UI : les six domaines présentent leurs sous-pages sous forme d'onglets", async ({ page }) => {
  const sections = [
    { path: "identity/users", tabs: ["Users", "Groups", "Roles & permissions", "Identity providers", "Access policies", "Service accounts"] },
    { path: "infrastructure/assets", tabs: ["Assets", "Asset groups", "Gateways", "Connectors", "Networks", "Environments", "Protocols"] },
    { path: "governance/requests", tabs: ["Access requests", "Approval workflows", "Access reviews", "Emergency access"] },
    { path: "sessions/active", tabs: ["Active sessions", "Session history", "Recordings & replay", "Session policies"] },
    { path: "security/audit", tabs: ["Audit explorer", "Authentication events", "Command history", "Security alerts", "Compliance reports"] },
    { path: "operations/health", tabs: ["System health", "Diagnostics", "Integrations", "Platform settings"] },
  ];
  for (const section of sections) {
    await page.goto(`apps/admin-ui/#/${section.path}`);
    const tabs = page.getByRole("navigation", { name: /Onglets/ });
    await expect(tabs).toBeVisible();
    for (const name of section.tabs) await expect(tabs.getByRole("link", { name, exact: true })).toBeVisible();
  }
});


test("Admin UI : sessions actives expose les filtres, l'inspection, le shadowing et la terminaison", async ({ page }) => {
  await page.goto("apps/admin-ui/#/sessions/active");
  await expect(page.getByRole("heading", { name: "Sessions actives" })).toBeVisible();
  for (const label of ["Recherche session", "État session", "Protocole session", "Passerelle session", "Latence session", "Durée session", "Fenêtre de création session"]) {
    await expect(page.getByLabel(label)).toBeVisible();
  }
  await page.getByLabel("Recherche session").fill("10.24.8.51");
  await expect(page.getByText("ses-8F2A91", { exact: true })).toBeVisible();
  await expect(page.getByText("ses-8F2A87", { exact: true })).toHaveCount(0);
  await page.getByRole("button", { name: "Réinitialiser" }).click();

  await page.getByRole("button", { name: "Inspecter" }).first().click();
  await expect(page.getByRole("heading", { name: /Tiroir d'inspection/ })).toBeVisible();
  await page.getByRole("button", { name: "Activité" }).click();
  await expect(page.getByText("Session ouverte", { exact: true })).toBeVisible();
  await page.getByRole("button", { name: "Fermer le tiroir" }).click();

  await page.getByRole("button", { name: "Observer" }).first().click();
  await expect(page.getByRole("heading", { name: "Supervision et Shadowing" })).toBeVisible();
  await page.getByLabel("Justification obligatoire *").fill("Investigation support INC-2026-031");
  await page.getByLabel("Ticket ITSM").fill("INC-2026-031");
  await page.getByRole("button", { name: "Démarrer la supervision (démo)" }).click();
  await expect(page.getByText("Viewer de supervision · lecture seule")).toBeVisible();
  await page.getByRole("button", { name: "Arrêter la supervision" }).click();

  await page.getByRole("button", { name: "Prise en main" }).first().click();
  await page.getByLabel("Justification obligatoire *").fill("Assistance technique INC-2026-032");
  await page.getByLabel("Référence ticket").fill("INC-2026-032");
  await page.getByRole("button", { name: "Continuer (démo)" }).click();
  await expect(page.getByText(/Prise en main simulée/)).toBeVisible();

  await page.getByRole("button", { name: "Terminer" }).first().click();
  await expect(page.getByRole("heading", { name: "Terminer cette session ?" })).toBeVisible();
  await page.getByRole("button", { name: "Confirmer la terminaison" }).click();
  await expect(page.getByText(/terminaison simulée/)).toBeVisible();
});


test("Admin UI : sessions actives respecte WCAG 2.2 AA sur la liste et le tiroir", async ({ page }) => {
  await page.goto("apps/admin-ui/#/sessions/active");
  const listResults = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(listResults.violations, JSON.stringify(listResults.violations.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.length })), null, 2)).toEqual([]);
  await page.getByRole("button", { name: "Inspecter" }).first().click();
  const drawerResults = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(drawerResults.violations, JSON.stringify(drawerResults.violations.map((v) => ({ id: v.id, impact: v.impact, nodes: v.nodes.length })), null, 2)).toEqual([]);
});


test("Admin UI : les cinq vues Sessions complémentaires sont filtrables et inspectables", async ({ page }) => {
  const views = [
    { path: "mine", title: "My sessions", query: "api-prod-01", result: "ses-8F2A91" },
    { path: "history", title: "Session history", query: "postgres-primary", result: "ses-8F2A61" },
    { path: "alerts", title: "Session alerts", query: "k8s-prod-eu1", result: "ALT-2026-091" },
    { path: "reviews", title: "Session reviews", query: "Platform Owner", result: "REV-2026-Q4-18" },
    { path: "commands", title: "Command search", query: "kubectl delete pod", result: "CMD-00841" },
  ];
  for (const view of views) {
    await page.goto(`apps/admin-ui/#/sessions/${view.path}`);
    await expect(page.getByRole("heading", { name: view.title, exact: true })).toBeVisible();
    await expect(page.getByRole("navigation", { name: "Onglets Sessions" })).toBeVisible();
    const search = page.getByRole("textbox", { name: `Rechercher dans ${view.title}` });
    await search.fill(view.query);
    await expect(page.getByText(view.result, { exact: false }).first()).toBeVisible();
    await expect(page.locator("tbody tr")).toHaveCount(1);
    await page.getByRole("button", { name: "Inspecter" }).click();
    await expect(page.getByRole("heading", { name: "Inspection · " + view.result })).toBeVisible();
    await page.getByRole("button", { name: "Fermer l'inspection" }).click();
  }
});


test("Admin UI : les vues Sessions complémentaires respectent WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  for (const route of ["mine", "history", "alerts", "reviews", "commands"]) {
    await page.goto(`apps/admin-ui/#/sessions/${route}`);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, `${route}: ${JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact }))) }`).toEqual([]);
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
    await page.setViewportSize({ width: 1280, height: 900 });
  }
});

test("Admin UI : Session Workbench impose ticket et justification puis simule le parcours SSH", async ({ page }) => {
  await page.goto("apps/admin-ui/#/sessions/workbench");
  await expect(page.getByRole("heading", { name: "Session Workbench" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Soumettre pour approbation" })).toBeDisabled();
  await page.getByLabel("Justification métier").fill("Maintenance planifiée sur le service de paiement");
  await expect(page.getByRole("button", { name: "Soumettre pour approbation" })).toBeDisabled();
  await page.getByLabel("Ticket ITSM").fill("INC-2026-042");
  await page.getByRole("button", { name: "Soumettre pour approbation" }).click();
  await expect(page.getByText("Validation simulée · N+1")).toBeVisible();
  await page.getByRole("button", { name: "Approuver (démo)" }).click();
  await page.getByRole("button", { name: "Ouvrir la session SSH" }).click();
  await expect(page.getByText("CONNECTED (DEMO)")).toBeVisible();
  await page.getByLabel("Secret à injecter").selectOption("db");
  await expect(page.getByText("••••••••••••••••")).toBeVisible();
  await page.getByRole("button", { name: "Injecter dans la session" }).click();
  await expect(page.getByText(/valeur affichée/)).toBeVisible();
  await expect(page.getByText(/Secret injecté/)).toBeVisible();
});

test("Admin UI : Session Workbench respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  await page.goto("apps/admin-ui/#/sessions/workbench");
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })), null, 2)).toEqual([]);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
});

test("Admin UI : profils RDP et canaux périphériques sont configurables avec journalisation", async ({ page }) => {
  await page.goto("apps/admin-ui/#/sessions/workbench");
  await page.getByLabel("Protocole").selectOption("RDP");
  await page.getByLabel("Justification métier").fill("Intervention sur le poste financier de production");
  await page.getByLabel("Ticket ITSM").fill("CHG-2026-108");
  await page.getByRole("button", { name: "Soumettre pour approbation" }).click();
  await page.getByRole("button", { name: "Approuver (démo)" }).click();
  await page.getByRole("button", { name: "Ouvrir la session RDP" }).click();
  await expect(page.getByRole("heading", { name: "Profil d’affichage RDP" })).toBeVisible();
  await page.getByLabel("Profil de résolution RDP").selectOption("2560 × 1440 · QHD");
  await page.getByLabel("Profondeur couleur RDP").selectOption("24 bits");
  await page.getByLabel("Mise à l’échelle RDP").selectOption("125 %");
  await expect(page.getByLabel("Presse-papiers")).not.toBeChecked();
  await expect(page.getByLabel("Transfert de fichiers")).not.toBeChecked();
  await page.getByLabel("Impression").check();
  await page.getByRole("button", { name: "Appliquer au workspace" }).click();
  await expect(page.getByText(/Profil RDP appliqué/)).toBeVisible();
  await expect(page.getByText(/clipboard bloqué/)).toBeVisible();
});

test("Admin UI : paramètres RDP accessibles et sans débordement mobile", async ({ page }) => {
  await page.goto("apps/admin-ui/#/sessions/workbench");
  await page.getByLabel("Protocole").selectOption("RDP");
  await page.getByLabel("Justification métier").fill("Diagnostic poste de travail utilisateur");
  await page.getByLabel("Ticket ITSM").fill("INC-2026-118");
  await page.getByRole("button", { name: "Soumettre pour approbation" }).click();
  await page.getByRole("button", { name: "Approuver (démo)" }).click();
  await page.getByRole("button", { name: "Ouvrir la session RDP" }).click();
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })), null, 2)).toEqual([]);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
});

test("Admin UI : Security & Audit filtre, inspecte, traite les alertes et vérifie l'intégrité simulée", async ({ page }) => {
  await page.goto("apps/admin-ui/#/security/audit");
  await expect(page.getByRole("heading", { name: "Audit explorer" })).toBeVisible();
  await page.getByLabel("Recherche corrélée").fill("sudo");
  await expect(page.getByText("AUD-2026-12838")).toBeVisible();
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await page.getByRole("button", { name: "Inspecter" }).click();
  await expect(page.getByRole("heading", { name: "Événement · AUD-2026-12838" })).toBeVisible();
  await expect(page.getByText(/Signature et chaîne de conservation non vérifiées/)).toBeVisible();

  await page.goto("apps/admin-ui/#/security/alerts");
  await page.getByRole("button", { name: "Accuser réception" }).click();
  await expect(page.locator("p[role='status']")).toContainText("état d'investigation modifié localement");

  await page.goto("apps/admin-ui/#/security/reports");
  await page.getByRole("button", { name: "Vérifier l'intégrité (démo)" }).click();
  await expect(page.getByText("Continuité de la fixture : conforme")).toBeVisible();
});

test("Admin UI : Security & Audit respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  for (const route of ["audit", "auth-events", "commands", "alerts", "reports"]) {
    await page.goto(`apps/admin-ui/#/security/${route}`);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, `${route}: ${JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact }))) }`).toEqual([]);
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
    await page.setViewportSize({ width: 1440, height: 1000 });
  }
});
test("Admin UI : Platform Operations inspecte les services, teste les intégrations et prépare les changements", async ({ page }) => {
  await page.goto("apps/admin-ui/#/operations/health");
  await expect(page.getByRole("heading", { name: "System health" })).toBeVisible();
  await page.getByRole("button", { name: /Session Broker/ }).click();
  await expect(page.getByRole("heading", { name: "Session Broker", exact: true })).toBeVisible();
  await expect(page.getByText("nats", { exact: true })).toBeVisible();
  await page.goto("apps/admin-ui/#/operations/integrations");
  const serviceNow = page.locator("tbody tr").filter({ hasText: "ServiceNow" }).first();
  await serviceNow.getByRole("button", { name: "Tester" }).click();
  await expect(serviceNow).toContainText("Connected");
  const failedDelivery = page.locator("tbody tr").filter({ hasText: "evt-900" });
  await failedDelivery.getByRole("button", { name: "Relancer" }).click();
  await expect(failedDelivery).toContainText("Delivered");
  await page.goto("apps/admin-ui/#/operations/settings");
  await page.getByRole("button", { name: "Préparer" }).first().click();
  await expect(page.getByText("Draft pending")).toBeVisible();
  await expect(page.getByRole("status").last()).toContainText("Modification préparée localement");
});

test("Admin UI : Platform Operations respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  for (const route of ["health", "integrations", "settings"]) {
    await page.goto("apps/admin-ui/#/operations/" + route);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, route + ": " + JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
    await page.setViewportSize({ width: 1440, height: 1000 });
  }
});
test("Admin UI : Infrastructure inspecte les gateways, les zones et les capacités proxy", async ({ page }) => {
  await page.goto("apps/admin-ui/#/infrastructure/gateways");
  await expect(page.getByRole("heading", { name: "Gateway fleet" })).toBeVisible();
  await page.getByText("gw-us-01", { exact: true }).click();
  await page.getByRole("button", { name: "Drainer la gateway" }).click();
  await expect(page.locator("p[role='status']")).toContainText("drainage simulé");
  await page.goto("apps/admin-ui/#/infrastructure/networks");
  await page.getByLabel("Rechercher une zone réseau").fill("Legacy DMZ");
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await page.goto("apps/admin-ui/#/infrastructure/protocols");
  const sshRow = page.locator("tbody tr").filter({ hasText: "SSH" }).first();
  await sshRow.getByRole("button", { name: "Mettre en pilote" }).click();
  await expect(sshRow).toContainText("Pilot");
  await page.goto("apps/admin-ui/#/infrastructure/environments");
  await expect(page.getByText("Pas de promotion directe Dev → Production")).toBeVisible();
  await page.goto("apps/admin-ui/#/infrastructure/groups");
  await expect(page.getByRole("heading", { name: "Asset groups" })).toBeVisible();
});

test("Admin UI : Infrastructure respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  for (const route of ["groups", "gateways", "networks", "environments", "protocols"]) {
    await page.goto("apps/admin-ui/#/infrastructure/" + route);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, route + ": " + JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
    await page.setViewportSize({ width: 1440, height: 1000 });
  }
});
test("Admin UI : Service accounts gère le cycle de vie sans exposer de secrets", async ({ page }) => {
  await page.goto("apps/admin-ui/#/identity/service-accounts");
  await expect(page.getByRole("heading", { name: "Service accounts" })).toBeVisible();
  await page.getByRole("button", { name: "Créer un compte de service" }).click();
  await page.getByLabel("Nom *").fill("release-bot");
  await page.getByLabel("Owner humain *").fill("m.rousseau");
  await page.getByRole("button", { name: "Créer en local" }).click();
  await expect(page.getByText("release-bot", { exact: true })).toBeVisible();
  await expect(page.locator("p[role='status']")).toContainText("Aucun secret n'a été généré ou exposé");

  const accountRow = page.locator("tbody tr").filter({ hasText: "backup-orchestrator" });
  await accountRow.getByRole("button", { name: "Inspecter" }).click();
  await expect(page.getByRole("heading", { name: "Inspection · backup-orchestrator" })).toBeVisible();
  await page.getByRole("button", { name: "Rotation (démo)" }).click();
  await expect(page.locator("p[role='status']")).toContainText("rotation simulée");

  await page.locator("tbody tr").filter({ hasText: "ci-deployer" }).getByRole("button", { name: "Inspecter" }).click();
  await page.getByRole("button", { name: "Révoquer" }).click();
  await expect(page.getByRole("heading", { name: "Révoquer ce compte ?" })).toBeVisible();
  await page.getByRole("button", { name: "Confirmer la révocation" }).click();
  await expect(page.locator("p[role='status']")).toContainText("révocation simulée");
});

test("Admin UI : Service accounts respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  await page.goto("apps/admin-ui/#/identity/service-accounts");
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
});
test("Admin UI : Access governance édite les workflows et soumet un break-glass", async ({ page }) => {
  await page.goto("apps/admin-ui/#/governance/workflows");
  await expect(page.getByRole("heading", { name: "Approval workflows" })).toBeVisible();
  await page.getByRole("checkbox", { name: "Revue post-session" }).check();
  await expect(page.locator("p[role='status']")).toContainText("règle modifiée dans le brouillon local");

  await page.goto("apps/admin-ui/#/governance/emergency");
  await page.getByRole("button", { name: "Demander un accès d'urgence" }).click();
  await page.getByLabel("Justification détaillée *").fill("Restauration urgente après incident de production.");
  await page.getByLabel("Ticket d'incident *").fill("INC-2026-9001");
  await page.getByRole("button", { name: "Soumettre pour approbation" }).click();
  await expect(page.locator("p[role='status']")).toContainText("Aucun accès privilégié n'a été accordé");
  const request = page.locator("tbody tr").filter({ hasText: "BG-DEMO-4" });
  await expect(request).toContainText("Awaiting approval");
  await request.getByRole("button", { name: "Approuver" }).click();
  await expect(request).toContainText("Active");
});

test("Admin UI : Access governance respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  for (const route of ["workflows", "emergency"]) {
    await page.goto("apps/admin-ui/#/governance/" + route);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, route + ": " + JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
    await page.setViewportSize({ width: 1440, height: 1000 });
  }
});
test("Admin UI : Access reviews filtre, inspecte et trace les décisions", async ({ page }) => {
  await page.goto("apps/admin-ui/#/governance/reviews");
  await expect(page.getByRole("heading", { name: "Access reviews" })).toBeVisible();
  await page.getByLabel("Rechercher un droit à revoir").fill("postgres-primary");
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await page.getByRole("button", { name: "Examiner" }).click();
  await expect(page.getByRole("heading", { name: /Examiner le droit/ })).toBeVisible();
  await page.getByLabel("Justification de révocation (si nécessaire)").fill("Droit devenu inutile après transfert de responsabilité.");
  await page.getByRole("button", { name: "Demander la révocation" }).click();
  await expect(page.locator("p[role='status']")).toContainText("révocation demandée avec justification");
  await page.getByLabel("Rechercher un droit à revoir").fill("k8s-prod-eu1");
  await page.getByRole("button", { name: "Examiner" }).click();
  await page.getByRole("button", { name: "Confirmer le droit" }).click();
  await expect(page.locator("p[role='status']")).toContainText("accès attesté");
});

test("Admin UI : Access reviews respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  await page.goto("apps/admin-ui/#/governance/reviews");
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
});
test("Admin UI : Identity lifecycle invite, suspend et inspecte les utilisateurs", async ({ page }) => {
  await page.goto("apps/admin-ui/#/identity/users");
  await expect(page.getByRole("heading", { name: "Users & identity lifecycle" })).toBeVisible();
  await page.getByRole("button", { name: "Inviter un utilisateur" }).click();
  await page.getByLabel("Nom complet *").fill("Taylor Example");
  await page.getByLabel("Adresse e-mail *").fill("taylor@example.test");
  await page.getByRole("button", { name: "Créer l'invitation" }).click();
  await expect(page.locator("tbody tr").filter({ hasText: "taylor@example.test" })).toBeVisible();
  const userRow = page.locator("tbody tr").filter({ hasText: "Sarah Dubois" });
  await userRow.getByRole("button", { name: "Inspecter" }).click();
  await page.getByRole("button", { name: "Suspendre (démo)" }).click();
  await expect(page.locator("p[role='status']")).toContainText("suspendu localement");
  await expect(page.locator("tbody tr").filter({ hasText: "Sarah Dubois" })).toContainText("Suspended");
});

test("Admin UI : Identity providers teste la synchronisation et le mapping", async ({ page }) => {
  await page.goto("apps/admin-ui/#/identity/providers");
  await expect(page.getByRole("heading", { name: "Identity providers" })).toBeVisible();
  await expect(page.getByText("sub → external_id")).toBeVisible();
  await page.getByRole("button", { name: /Entra ID/ }).click();
  await page.getByRole("button", { name: "Tester la synchro (démo)" }).click();
  await expect(page.locator("p[role='status']")).toContainText("Aucun annuaire ni endpoint IdP n'a été contacté");
  await expect(page.getByText("À l'instant")).toBeVisible();
});

test("Admin UI : Identity lifecycle respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  for (const route of ["users", "providers"]) {
    await page.goto("apps/admin-ui/#/identity/" + route);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, route + ": " + JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
    await page.setViewportSize({ width: 1440, height: 1000 });
  }
});
test("Admin UI : Session evidence filtre, inspecte et navigue dans le replay", async ({ page }) => {
  await page.goto("apps/admin-ui/#/sessions/recordings");
  await expect(page.getByRole("heading", { name: "Recordings & replay" })).toBeVisible();
  await page.locator("tbody tr").filter({ hasText: "ses-8F2A54" }).getByRole("button", { name: "Ouvrir" }).click();
  await expect(page.getByRole("heading", { name: /Replay workspace · ses-8F2A54/ })).toBeVisible();
  await page.getByRole("tab", { name: "Commands" }).click();
  await expect(page.getByRole("button", { name: /kubectl delete pod/ }).first()).toBeVisible();
  await page.getByLabel("Recherche d'événement").fill("sudo");
  await expect(page.getByRole("button", { name: /sudo escalation/ }).last()).toBeVisible();
  await page.getByRole("button", { name: /sudo escalation/ }).last().click();
  await expect(page.getByText("09:02 · sudo escalation")).toBeVisible();
  await page.getByRole("button", { name: "Exporter l'index (démo)" }).click();
  await expect(page.locator("p[role='status']")).toContainText("Aucune preuve réelle n'a été exportée");
});

test("Admin UI : Session evidence respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  await page.goto("apps/admin-ui/#/sessions/recordings");
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
});
test("Admin UI : Access policy simulator explique les décisions RBAC / ABAC", async ({ page }) => {
  await page.goto("apps/admin-ui/#/identity/policies");
  await expect(page.getByRole("heading", { name: "Access policy simulator" })).toBeVisible();
  await page.getByRole("button", { name: "Évaluer la décision" }).click();
  await expect(page.locator("strong").filter({ hasText: "ALLOW" })).toBeVisible();
  await expect(page.getByText("pol-prod-db")).toBeVisible();
  await page.getByLabel("Zone réseau policy").selectOption("Public");
  await page.getByRole("button", { name: "Évaluer la décision" }).click();
  await expect(page.locator("strong").filter({ hasText: "DENY" })).toBeVisible();
  await expect(page.getByRole("paragraph").filter({ hasText: "base de production exige un réseau Corporate" })).toBeVisible();
  await page.getByLabel("Principal / rôle").selectOption("Global Admin");
  await page.getByLabel("Ressource policy").selectOption("Platform configuration");
  await page.getByLabel("Action policy").selectOption("manage");
  await page.getByLabel("Zone réseau policy").selectOption("Corporate");
  await page.getByRole("button", { name: "Évaluer la décision" }).click();
  await expect(page.getByText("pol-platform")).toBeVisible();
});

test("Admin UI : Access policy simulator respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  await page.goto("apps/admin-ui/#/identity/policies");
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
});
test("Admin UI : Access requests filtre, inspecte et trace les approbations", async ({ page }) => {
  await page.goto("apps/admin-ui/#/governance/requests");
  await expect(page.getByRole("heading", { name: "Access requests" })).toBeVisible();
  await page.getByLabel("Rechercher une demande d'accès").fill("REQ-2026-0418");
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await page.getByRole("button", { name: "Examiner" }).click();
  await expect(page.getByRole("heading", { name: /Examiner la demande/ })).toBeVisible();
  await page.getByLabel("Justification de décision obligatoire *").fill("Accès requis pour incident validé par le propriétaire.");
  await page.getByRole("button", { name: "Approuver temporairement" }).click();
  await expect(page.locator("p[role='status']")).toContainText("décision approuvée");
  await expect(page.locator("tbody tr")).toContainText("Approved");

  await page.getByLabel("Rechercher une demande d'accès").fill("REQ-2026-0419");
  await page.getByRole("button", { name: "Examiner" }).click();
  await page.getByLabel("Justification de décision obligatoire *").fill("Refus : fenêtre de changement non autorisée.");
  await page.getByRole("button", { name: "Refuser" }).click();
  await page.getByRole("button", { name: "Confirmer le refus" }).click();
  await expect(page.locator("p[role='status']")).toContainText("décision refusée");
});

test("Admin UI : Access requests respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  await page.goto("apps/admin-ui/#/governance/requests");
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
});
test("Admin UI : Connection diagnostics retrace les échecs sans exposer de secrets", async ({ page }) => {
  await page.goto("apps/admin-ui/#/operations/diagnostics");
  await expect(page.getByRole("heading", { name: "Connection diagnostics" })).toBeVisible();
  await page.getByRole("button", { name: "Diagnostiquer" }).click();
  await expect(page.getByRole("heading", { name: /Diagnostic trace · ses-8F2A91/ })).toBeVisible();
  await expect(page.getByText("Session Broker", { exact: true })).toBeVisible();

  await page.getByLabel("Identifiant diagnostic").fill("ses-8F2A87");
  await page.getByRole("button", { name: "Diagnostiquer" }).click();
  await expect(page.getByRole("heading", { name: /Diagnostic trace · ses-8F2A87/ })).toBeVisible();
  await expect(page.getByText("Required change ticket missing for Finance Admin policy.")).toBeVisible();
  await expect(page.getByText(/Attach a valid change ticket/)).toBeVisible();

  await page.getByLabel("Identifiant diagnostic").fill("not-a-real-session");
  await page.getByRole("button", { name: "Diagnostiquer" }).click();
  await expect(page.getByRole("heading", { name: "Diagnostic non disponible" })).toBeVisible();
});

test("Admin UI : Connection diagnostics respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  await page.goto("apps/admin-ui/#/operations/diagnostics");
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
});
test("Admin UI : command center filtre la période, acquitte une alerte et navigue", async ({ page }) => {
  await page.goto("apps/admin-ui/#/overview");
  await expect(page.getByRole("heading", { name: "Security command center" })).toBeVisible();
  await page.getByLabel("Période dashboard").selectOption("7d");
  await expect(page.getByText("1,024", { exact: true })).toBeVisible();
  const alertRow = page.locator("div.rounded-lg.border").filter({ hasText: "ALT-091" }).first();
  await alertRow.getByRole("button", { name: "Acquitter" }).click();
  await expect(alertRow.getByText("Acquittée")).toBeVisible();
  await page.getByRole("button", { name: "Voir la santé de la plateforme" }).click();
  await expect(page.getByRole("heading", { name: "System health" })).toBeVisible();
});

test("Admin UI : command center respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  await page.goto("apps/admin-ui/#/overview");
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
});
test("Admin UI : IAM groups et roles gèrent les appartenances et permissions locales", async ({ page }) => {
  await page.goto("apps/admin-ui/#/identity/groups");
  await expect(page.getByRole("heading", { name: "Groups & memberships" })).toBeVisible();
  await page.getByRole("button", { name: /Finance Operations/ }).click();
  await page.getByLabel("Membre l.petit").uncheck();
  await expect(page.locator("p[role='status']")).toContainText("appartenance au groupe modifiée localement");

  await page.goto("apps/admin-ui/#/identity/roles");
  await expect(page.getByRole("heading", { name: "Roles & permissions" })).toBeVisible();
  await page.getByRole("button", { name: /Global Admin/ }).click();
  await page.getByLabel("settings:manage").uncheck();
  await expect(page.locator("p[role='status']")).toContainText("permission modifiée dans le brouillon local");
});

test("Admin UI : IAM groups et roles respectent WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  for (const route of ["groups", "roles"]) {
    await page.goto("apps/admin-ui/#/identity/" + route);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, route + ": " + JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
    await page.setViewportSize({ width: 1440, height: 1000 });
  }
});
test("Admin UI : Session policies édite les garde-fous et simule le profil applicable", async ({ page }) => {
  await page.goto("apps/admin-ui/#/sessions/policies");
  await expect(page.getByRole("heading", { name: "Session policies" })).toBeVisible();
  await page.getByRole("button", { name: "Simuler la politique" }).click();
  await expect(page.locator("div[role='status']").last()).toContainText("MATCH · Production privileged");
  await page.getByLabel("MFA validé").uncheck();
  await page.getByRole("button", { name: "Simuler la politique" }).click();
  await expect(page.locator("div[role='status']").last()).toContainText("DENY · MFA required");
  await page.getByLabel("MFA validé").check();
  await page.getByLabel("Environnement session").selectOption("Staging");
  await page.getByLabel("Rôle session").selectOption("Requester");
  await page.getByRole("button", { name: "Simuler la politique" }).click();
  await expect(page.locator("div[role='status']").last()).toContainText("MATCH · Staging standard");
});

test("Admin UI : Session policies respecte WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  await page.goto("apps/admin-ui/#/sessions/policies");
  const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
  expect(results.violations, JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
  await page.setViewportSize({ width: 390, height: 844 });
  expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
});
test("Admin UI : My sessions et History filtrent, inspectent et reprennent les sessions", async ({ page }) => {
  await page.goto("apps/admin-ui/#/sessions/mine");
  await expect(page.getByRole("heading", { name: "My sessions" })).toBeVisible();
  await page.getByLabel("Rechercher une session").fill("win-finance-02");
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await page.getByRole("button", { name: "Inspecter" }).click();
  await page.getByRole("button", { name: "Reprendre" }).click();
  await expect(page.locator("p[role='status']")).toContainText("état active appliqué");

  await page.goto("apps/admin-ui/#/sessions/history");
  await page.getByLabel("Rechercher une session").fill("ses-8F2A54");
  await page.getByRole("button", { name: "Inspecter" }).click();
  await expect(page.getByRole("heading", { name: /Session inspection · ses-8F2A54/ })).toBeVisible();
  await page.getByRole("button", { name: "Ouvrir les enregistrements" }).click();
  await expect(page.getByRole("heading", { name: "Recordings & replay" })).toBeVisible();
});

test("Admin UI : My sessions et History respectent WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  for (const route of ["mine", "history"]) {
    await page.goto("apps/admin-ui/#/sessions/" + route);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, route + ": " + JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
    await page.setViewportSize({ width: 1440, height: 1000 });
  }
});
test("Admin UI : Session alerts, reviews et command search traitent les preuves", async ({ page }) => {
  await page.goto("apps/admin-ui/#/sessions/alerts");
  await expect(page.getByRole("heading", { name: "Session alerts" })).toBeVisible();
  await page.getByRole("button", { name: "Examiner" }).first().click();
  await page.getByRole("button", { name: "Acquitter" }).click();
  await expect(page.locator("p[role='status']")).toContainText("statut acknowledged");

  await page.goto("apps/admin-ui/#/sessions/reviews");
  await page.getByRole("button", { name: "Examiner" }).first().click();
  await page.getByRole("button", { name: "Valider la revue" }).click();
  await expect(page.locator("p[role='status']")).toContainText("revue completed");

  await page.goto("apps/admin-ui/#/sessions/commands");
  await page.getByLabel("Rechercher dans les sessions").fill("kubectl delete pod");
  await expect(page.locator("tbody tr")).toHaveCount(1);
  await page.getByRole("button", { name: "Inspecter" }).click();
  await expect(page.getByRole("heading", { name: "Command event · CMD-881" })).toBeVisible();
  await expect(page.getByText("Destructive command pattern in production namespace.")).toBeVisible();
});

test("Admin UI : Session alerts, reviews et commands respectent WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  for (const route of ["alerts", "reviews", "commands"]) {
    await page.goto("apps/admin-ui/#/sessions/" + route);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, route + ": " + JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
    await page.setViewportSize({ width: 1440, height: 1000 });
  }
});
test("Admin UI : Tenant administration isole les périmètres et expose la matrice de délégation", async ({ page }) => {
  await page.goto("apps/admin-ui/#/operations/tenants");
  await expect(page.getByRole("heading", { name: "Tenant administration" })).toBeVisible();
  await page.getByRole("button", { name: /Shared Services/ }).click();
  await expect(page.getByRole("heading", { name: "Tenant detail · Shared Services" })).toBeVisible();
  await expect(page.locator("tbody").getByText("Tenant Admin", { exact: true })).toBeVisible();
  await expect(page.locator("tbody").getByText("Global Admin", { exact: true })).toBeVisible();
  await expect(page.getByText(/ne peuvent pas accéder aux autres tenants/)).toBeVisible();
});

test("Admin UI : HA & DR exécute un dry-run et une bascule strictement simulée", async ({ page }) => {
  await page.goto("apps/admin-ui/#/operations/ha");
  await expect(page.getByRole("heading", { name: "High availability & disaster recovery" })).toBeVisible();
  await expect(page.getByRole("button", { name: "Bascule simulée" })).toBeDisabled();
  await page.getByRole("button", { name: "Exécuter le dry-run" }).click();
  await page.getByRole("button", { name: "Bascule simulée" }).click();
  await expect(page.locator("p[role='status']")).toContainText("Aucun trafic, DNS ou rôle primaire réel");
  await expect(page.getByText("Simulated")).toBeVisible();
});

test("Admin UI : Tenant administration et HA respectent WCAG 2.2 AA et le responsive mobile", async ({ page }) => {
  for (const route of ["tenants", "ha"]) {
    await page.goto("apps/admin-ui/#/operations/" + route);
    const results = await new AxeBuilder({ page }).withTags(["wcag2a", "wcag2aa", "wcag21a", "wcag21aa", "wcag22aa"]).analyze();
    expect(results.violations, route + ": " + JSON.stringify(results.violations.map(v => ({ id: v.id, impact: v.impact })))).toEqual([]);
    await page.setViewportSize({ width: 390, height: 844 });
    expect(await page.evaluate(() => document.documentElement.scrollWidth > window.innerWidth)).toBe(false);
    await page.setViewportSize({ width: 1440, height: 1000 });
  }
});
