# Phase 6 — TEN-01, TEN-02 et OPS-01 dans l'Atelier

**Date :** 27 décembre 2026  
**Périmètre :** `web/ui-prototype` uniquement  
**Statut :** parcours UX de cadrage livrés ; aucun changement backend, OpenAPI, base de données ou application de production.

## TEN-01 — Modèle Multi-Tenant

Route `#/multi-tenant` (`TenantModelScreen.tsx`). Le parcours présente les objets logiques Platform / Tenant / Resource / Principal / Membership, le cycle d'établissement et de propagation du contexte, ainsi qu'une matrice de rôles indicative : Global Admin, Tenant Admin, Operator, Auditor, Requester et Approver.

Le contenu rend explicites les décisions à accepter dans l'ADR : ressources globales ou tenant-scoped, migration mono-tenant, changement de contexte, service principals, propagation REST/gRPC/événements/jobs et audit. **Aucun sélecteur de tenant ni changement de contexte n'est implémenté**, conformément au backlog P0.

## TEN-02 — Isolation inter-tenant

Route `#/isolation-tenant` (`TenantIsolationScreen.tsx`). Le simulateur local permet de choisir le tenant du principal, l'état du contexte (valide, absent, expiré ou signature invalide) et un objet protégé (session, secret, audit, approbation, enregistrement). Il affiche une décision locale et sa justification.

Une matrice expose les tests de sécurité à exécuter contre les services réels : accès REST par ID, pagination/recherche/facettes, secrets et replay, workflows, workers/événements, caches et stockage objet. Les invariants rappellent le fail-closed, la revalidation au détail et à la mutation, l'invalidation après changement de contexte et l'absence de fuite d'existence.

**Limite :** les décisions utilisent des fixtures locales et ne testent ni la Gateway ni les services métier. Elles ne constituent pas une preuve d'isolation.

## OPS-01 — Readiness Shadow / Takeover

Route `#/readiness-shadow-takeover` (`OpsReadinessScreen.tsx`). Le parcours comprend une checklist de neuf prérequis, un sélecteur d'exercices de défaillance (Audit, Recorder, Redis, proxy, expiration/révocation et bascule multi-réplicas) et une matrice de preuves attendues pour RDP, VNC, HA, restitution et intégrité.

Les cases à cocher et scénarios sont des interactions locales de revue, sans connexion à un environnement ni création de preuve. Les flags restent désactivés par défaut ; Shared et Exclusive Takeover demeurent indisponibles. Une checklist complète ne peut pas déclarer la production prête.

## Fichiers

- `web/ui-prototype/src/screens/TenantModelScreen.tsx`
- `web/ui-prototype/src/screens/TenantIsolationScreen.tsx`
- `web/ui-prototype/src/screens/OpsReadinessScreen.tsx`
- `web/ui-prototype/src/routes.ts`, `src/App.tsx`, `src/design/screens.css`, `README.md`

## Validation

- `npm ci --no-audit --no-fund` : réussi.
- `npm run build` dans `web/ui-prototype` : TypeScript et Vite réussis (52 modules transformés).
- `git diff --check` : à confirmer au moment du commit.
- Aucune validation de navigateur multi-viewport ni aucun test E2E backend n'est revendiqué pour cet incrément.

## Suites requises avant production

1. Accepter TEN-01 et figer les contrats d'autorisation/contextes avant toute implémentation backend.
2. Implémenter les tests d'isolation TEN-02 sur les vrais services, stores, index et workers, avec plusieurs tenants et réplicas.
3. Exécuter OPS-01 sur de vrais parcours RDP/VNC et produire les preuves signées, les alertes et les procédures de rollback / désactivation.
