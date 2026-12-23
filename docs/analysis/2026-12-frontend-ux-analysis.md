# Analyse UX/UI comparative — OpenBastion

**Date :** 20 décembre 2026  
**Branche :** `docs/reference-audit-2026-12`  
**Références :** audit UI OpenBastion existant, arborescences et échantillons frontend des projets comparés.  
**Statut :** recommandations fonctionnelles ; aucun composant externe n'est copié.

## 1. Positionnement

OpenBastion possède déjà un socle frontend React/TypeScript, une navigation React Router et un package de design tokens partagé entre Admin UI et User Portal. La stratégie recommandée est une évolution incrémentale de ce socle, et non une refonte visuelle complète.

Le benchmark doit porter sur :
- la compréhension des ressources et des droits ;
- les parcours d'accès privilégié ;
- la lisibilité des états de session ;
- les opérations sensibles et leur confirmation ;
- l'investigation et le replay ;
- les tâches administratives récurrentes ;
- l'accessibilité, la densité de données et la navigation responsive.

Les références externes sont des sources d'inspiration de patterns, jamais des modèles à reproduire pixel par pixel.

## 2. Enseignements des projets

| Référence | Parcours / pattern à étudier | Adaptation recommandée |
|---|---|---|
| Orion Belt | Live session watch, cast replay, command palette, supervision des machines | Inspection session en temps réel, actions rapides et navigation clavier |
| Casvisor | Inventaire d'assets, connexion multi-protocoles, SFTP | Fiche ressource unifiée et parcours de transfert explicite |
| Vauban | Séparation superviseur/worker visible dans les états d'exécution | Afficher les états de sécurité sans exposer la complexité technique |
| BastionOS | Control plane/gateway et organisation multi-tenant | Topologie claire des gateways et scopes d'administration |
| Werbot | Politiques et décisions de commandes | Présenter les raisons de refus et les règles appliquées de façon explicable |
| RustGuac | Sessions remote desktop et VDI | Parcours bureau distant, partage et contrôle de session |
| Warpgate | Connexion native transparente et gestion de tickets | Expérience de lancement de session et statut de connexion |
| JumpServer | Inventaire, comptes, workflows, reporting | Parcours PAM complet et administration des comptes |
| OneTerm | CMDB, ressources, SFTP et historique | Navigation ressource → compte → session → preuve |

## 3. Principes UX OpenBastion

### 3.1 Une ressource, une vue de vérité

La fiche d'une ressource doit regrouper :
- identité stable et type de ressource ;
- environnement, tags, propriétaire et criticité ;
- connectivité et gateway responsable ;
- comptes privilégiés associés ;
- protocoles autorisés ;
- politiques d'accès et contraintes ;
- historique de sessions et événements ;
- statut de découverte et provenance des métadonnées.

Les secrets et credentials ne sont jamais affichés dans cette fiche.

### 3.2 Parcours de demande d'accès

Le parcours doit rendre visibles :
1. la ressource et le compte demandés ;
2. le protocole et la gateway sélectionnés ;
3. la justification et le ticket requis ;
4. les contraintes MFA / appareil de confiance ;
5. le statut de validation ;
6. la durée et l'expiration ;
7. les règles d'enregistrement et de transfert ;
8. les raisons de refus, sans révéler de détails sensibles.

Le navigateur ne doit jamais pouvoir choisir ou injecter l'identité de l'acteur, ses rôles ou ses droits.

### 3.3 Session Center

Proposition d'une page de session avec :
- état (requested, pending approval, starting, active, terminating, terminated, failed) ;
- ressource, compte, protocole, gateway ;
- utilisateur, approbateur et ticket selon les droits ;
- chronologie unifiée ;
- état d'enregistrement ;
- alertes et niveau de gravité ;
- actions disponibles selon l'autorisation ;
- panneau d'inspection latéral ;
- liens vers replay terminal/vidéo et événements.

Une action destructive ou privilégiée doit afficher l'impact, exiger une confirmation appropriée et générer un événement d'audit préalable selon le contrat du service.

### 3.4 Session replay

Le lecteur doit permettre :
- navigation temporelle ;
- recherche de commande ;
- filtres acteur/ressource/protocole/date ;
- marqueurs d'événements ;
- comparaison entre flux vidéo et événements ;
- état explicite des segments manquants ou non vérifiables ;
- distinction claire entre enregistrement complet, partiel et indisponible.

Ne jamais présenter un replay incomplet comme preuve exhaustive. Le statut d'intégrité doit être calculé côté backend.

### 3.5 Administration globale et multi-tenant

Avant la conception des écrans, le modèle de rôles doit être validé. Prévoir des vues distinctes :
- Global Admin : tenants, gateways, posture globale et politiques plateforme ;
- Tenant Admin : utilisateurs, ressources, politiques et rapports de son tenant ;
- Operator : demandes, sessions et investigations autorisées ;
- Auditor : consultation des preuves et rapports, sans modification.

Ces noms sont des rôles UX proposés ; ils ne créent pas automatiquement des rôles de sécurité. Les permissions réelles restent dans Authorization.

## 4. Architecture frontend recommandée

Conserver :
- React et TypeScript ;
- Vite ;
- React Router pour les routes adressables ;
- le package de design tokens partagé ;
- les composants et primitives UI déjà adoptés ;
- les tests Vitest existants ;
- la séparation Admin UI / User Portal avec contrats API communs.

À étudier avant ajout :
- une librairie de tables à virtualisation pour les grands inventaires ;
- un moteur de filtres/colonnes persistants ;
- un composant timeline partagé ;
- un composant session state machine ;
- une command palette accessible ;
- un terminal xterm avec lifecycle explicite ;
- des lecteurs de replay découplés des pages d'administration.

Les bibliothèques supplémentaires doivent être justifiées par un besoin réel, leur licence et leur coût de maintenance.

## 5. Design system et cohérence

Ne pas créer une nouvelle palette ou une nouvelle navigation latérale arbitraire. Les tokens existants restent la référence. Les nouveaux composants doivent :
- consommer les tokens, pas définir des couleurs ad hoc ;
- respecter les variantes light/dark ;
- être accessibles au clavier ;
- exposer les états focus, disabled, loading et error ;
- avoir un comportement responsive ;
- être testables isolément ;
- partager les composants transverses entre Admin UI et User Portal lorsque le contexte le permet.

Le portail utilisateur doit conserver un langage visuel cohérent sans exposer les fonctions réservées aux administrateurs.

## 6. Priorités UX

| Priorité | Parcours | Résultat attendu |
|---|---|---|
| P0 | Demande et lancement de session | Parcours sans ambiguïté, états et erreurs explicites |
| P0 | Session Center / inspection | Vue fiable de l'état, de l'audit et de l'enregistrement |
| P1 | Inventaire et fiche ressource | Recherche et navigation cohérentes |
| P1 | Comptes et rotation | États de secrets sans jamais exposer les valeurs |
| P1 | Workflows | File d'attente et décisions compréhensibles |
| P1 | Replay terminal/vidéo | Preuves et intégrité visibles |
| P2 | Reporting et dashboards | Indicateurs explicables et exportables |
| P2 | Administration multi-tenant | Seulement après modèle de sécurité validé |
| P2 | Desktop / profils natifs | Après stabilisation des contrats et de l'authentification |

## 7. Critères d'acceptation UI

- Tests de navigation et deep-link.
- Tests responsive aux largeurs mobiles, tablette et desktop.
- Tests clavier et lecteurs d'écran pour les parcours critiques.
- Tests de permissions : éléments cachés et routes refusées côté serveur.
- Tests des états vide, chargement, erreur, expiré et indisponible.
- Aucun secret dans DOM, logs navigateur, analytics ou stockage local non prévu.
- Tests e2e des parcours de demande, approbation, connexion et terminaison.
- Vérification visuelle avec les tokens et captures de référence du dépôt.

## 8. Conclusion

L'amélioration UX la plus utile n'est pas une refonte cosmétique : c'est une expérience cohérente de bout en bout entre ressource, demande d'accès, approbation, session, enregistrement et audit.

La priorité est le Session Center et la navigation ressource/session. Le design system existant doit être étendu et non remplacé.

## 9. Compléments du 22 décembre 2026

### 9.1 Ce qui existe déjà et ne doit pas être dupliqué

`web/packages/ui` fournit déjà, entre autres : `Table`, `Sheet`, `Drawer`, `Dialog`, `AlertDialog`, `Command`, `Chart`, `Tabs`, `Pagination`, `Skeleton`, `Badge`. Dans `feedback/`, il fournit aussi `AppConfirmDialog`, `AppCapabilityButton`, `AppLoadingState`, `AppStatusPages` et `AppErrorBoundary`. Les tokens `--ob-color-status-{danger,info,success,warning}` existent (`design-tokens/foundation.css`). `AppCapabilityButton` joue le rôle du `PermissionGate` de Warpgate : il masque ou désactive une action, il n'autorise rien (ADR-0131).

### 9.2 Composants à composer à partir de l'existant

| Composant | Construit sur | Motif observé | Pour |
|---|---|---|---|
| `DataTable` à état dans l'URL (filtres, tri, page) | `Table`, `Pagination` | Warpgate (`LogViewer`), Werbot | journal d'audit (GAP-016), sessions actives (GAP-015) |
| `EntityDrawer` ouvert par `?id=` | `Sheet` | Werbot, BastionOS (lien profond depuis la recherche) | détail d'événement, de session, de compte |
| `IntegrityBanner` | `Alert` | Werbot (bandeau d'intégrité du replay) | état vérifié, en échec ou non vérifiable (ADR-0218), calculé côté serveur |
| `PinState` | `Badge` | aucun équivalent sûr : les références acceptent la première clé vue | clé d'hôte épinglée, non vérifiée ou en conflit |
| `ApprovalCard` à échéance annoncée (`aria-live`) | `Card` | boîte de revue de BastionOS, demandes de JumpServer | approbations et revue de commande (ADR-0228) |
| `ReasonDialog` (motif obligatoire, borné) | `AppConfirmDialog` | Casvisor, BastionOS | terminaison groupée (ADR-0224), gel |
| `StepUpDialog` (MFA récente) | `Dialog`, `InputOTP` | Werbot | mutations d'administration (ADR-0134) |

### 9.3 Tokens additifs proposés

Aucun token existant n'est modifié.

| Famille | Noms proposés | Raison |
|---|---|---|
| Données catégorielles | `--ob-color-data-categorical-1` à `-8`, lisibles avec un trouble de la vision des couleurs | aujourd'hui, les graphiques n'ont que des bleus de marque |
| Données séquentielles et divergentes | `--ob-color-data-sequential-*`, `--ob-color-data-diverging-*` | cartes de chaleur, écarts |
| État de session | `--ob-color-state-session-{pending,active,observed,ended,terminated,expired}` | un même état a partout la même couleur |
| Intégrité | `--ob-color-state-integrity-{verified,failed,unverifiable}` | `IntegrityBanner` |
| Épinglage | `--ob-color-state-pin-{pinned,unverified,mismatch}` | `PinState` |
| Risque | `--ob-color-risk-{low,medium,high,critical}` | signaux explicables (ADR-0128, proposé) |

Chaque couleur d'état s'accompagne d'un libellé ou d'une icône, et une couleur seule ne porte jamais l'information.

### 9.4 Un sixième état obligatoire : simulé

Aux états de la section 7 (vide, chargement, erreur, expiré, indisponible) s'ajoute **simulé**. Tant qu'un écran n'a pas son contrat livré, il porte le badge existant (`pages/mockup/SimulatedBadge.tsx`) et n'est pas monté en production (ADR-0195, accepté et mis en œuvre le 23 décembre 2026). La production montre la liste réelle des sessions actives (ADR-0198) et dit le journal d'audit indisponible.

### 9.5 À ne pas reproduire

- Afficher ou révéler un mot de passe de cible : contraire à ADR-0003, quelle que soit la confirmation demandée.
- Bouton « accepter la clé d'hôte » à la première connexion.
- Jeton dans l'URL ou dans `localStorage` (Orion Belt, OneTerm, Casvisor).
- Analytique tierce dans l'interface (Warpgate, même soumise à consentement).
- Observation silencieuse d'une session : l'observé doit être averti (Casvisor l'annonce, Werbot non).
- Filigrane présenté comme un contrôle de sécurité : c'est une dissuasion dessinée par le client (P3).
