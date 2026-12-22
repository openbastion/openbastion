# Feuille de route d'intégration des fonctionnalités du benchmark

> Statut : **proposition à relire**. Complète la [feuille de route produit](../roadmap.md) sans la remplacer : elle ordonne les capacités retenues par le [benchmark](../benchmark/feature-comparison-matrix.md) et les rattache aux versions existantes. Aucune durée n'est estimée ici ; un chiffre se mesure avant de s'écrire. L'ordre seul est proposé.

## 1. Principes d'ordonnancement

1. **Sécurité d'abord.** Les écarts qui prolongent un invariant (F01, F02, F05) passent avant toute fonctionnalité visible.
2. **Fin du simulé ensuite.** Un écran simulé est une dette de vérité (ADR-0195). F08 et F10 remplacent les deux plus visibles.
3. **Un incrément = un ADR accepté + ses contrats + ses tests + sa documentation + une PR.** Il n'existe pas de lot « fonctionnalités du benchmark » : chaque capacité est livrée et relue seule, selon les portes de fin du dépôt (`.agents/rules/completion-gates.md`).
4. **Réutiliser avant de créer.** Une capacité couverte par un ADR existant au statut `Proposé` passe par cet ADR (0126, 0128, 0140, 0195, 0206, 0211, 0212, 0213, 0102–0110).
5. **Les décisions irréversibles attendent le propriétaire** : nouveau microservice (F31, F32), dépendance nouvelle (F11), périmètre (F40, F41).

## 2. Vagues

| Vague | Contenu | Capacités | ADR | Version produit de rattachement |
|---|---|---|---|---|
| 0 — Relecture | Relecture de ce benchmark ; création des fichiers ADR 0217 à 0227 au statut `Proposé` ; décision sur ADR-0195 et ADR-0212 | — | 0195, 0212, 0217–0227 | — |
| 1 — Durcissement | garde d'adresse cible ; révocation des sessions ouvertes ; chaîne et manifeste signé des enregistrements | F01, F02, F05 | 0217, 0218, 0219 | consolidation du MVP |
| 2 — Fin du simulé | journal d'audit lisible ; liste des sessions actives et terminaison groupée ; retrait ou badge des coquilles (sélecteur d'espace) | F08, F10 | 0212, 0227, 0195 | v0.0.1 (Admin UI) |
| 3 — Gouvernance et preuve | explication et simulation ; conditions de politique ; identités et groupes ; tags et groupes d'actifs ; points de contrôle signés ; export SIEM | F14, F15, F22, F21, F06, F07 | 0224, 0225, 0226, 0211, 0220, 0221 | v0.0.1 (LDAP/AD/Entra, Workflow), v0.0.2 (forensics) |
| 4 — Accès et contrôle | certificats SSH éphémères ; proxy PostgreSQL câblé ; workflow multi-étapes ; politiques de commande ; lecteur enrichi | F03, F29, F16, F11, F09 | 0222, 0140, 0126, 0223 | v0.0.1 (DB proxy, Workflow, Secrets Manager) |
| 5 — Approfondissement | rapports de conformité ; gel ; risque ; rotation Windows/PostgreSQL ; prise en main ; profils natifs ; notifications ; SAML puis SCIM ; MySQL | F18, F19, F20, F25, F12, F37, F38, F23, F30 | 0228, 0229, 0128, 0230, 0206, 0213, 0226 (suite) | v0.0.1 (SAML/SCIM), v0.0.2 (Risk Engine, Reporting) |
| 6 — Nouveaux protocoles et portée | proxy Kubernetes ; proxy HTTP(S) ; agents sortants | F31, F32, F35 | 0231, 0232, 0102–0110 | v0.0.1 (K8s), v0.0.2 (HTTP), v0.0.3 (agents) |
| Réserve P3 | filigrane ; références de coffre externe ; A2A ; navigateur isolé ; Telnet ; MFA hors bande ; GitOps ; agents IA (MCP) ; OT/IACS | F13, F27, F28, F33, F34, F36, F39, F40, F41 | à ouvrir sur demande | v0.0.2 (Telnet) ; reste hors périmètre |

## 3. Dépendances

```mermaid
flowchart LR
    R0["Vague 0<br/>relecture, ADR proposes"] --> F01["F01 garde d'adresse<br/>ADR-0217"]
    R0 --> F02["F02 revocation vivante<br/>ADR-0218"]
    R0 --> F05["F05 integrite enregistrements<br/>ADR-0219"]
    R0 --> F08["F08 journal lisible<br/>ADR-0212"]
    R0 --> F10["F10 sessions actives<br/>ADR-0227"]
    F02 --> F15["F15 conditions<br/>ADR-0225"]
    F15 --> F14["F14 explication, simulation<br/>ADR-0224"]
    F05 --> F09["F09 lecteur enrichi"]
    F08 --> F06["F06 points de controle signes<br/>ADR-0220"]
    F06 --> F07["F07 SIEM<br/>ADR-0221"]
    F22["F22 identites, groupes<br/>ADR-0226"] --> F23["F23 SAML, SCIM"]
    F22 --> F16["F16 workflow multi-etapes<br/>ADR-0126"]
    F21["F21 tags, groupes<br/>ADR-0211"] --> F15
    F01 --> F29["F29 proxy PostgreSQL<br/>ADR-0140"]
    F01 --> F03["F03 certificats SSH<br/>ADR-0222"]
    F16 --> F11["F11 politiques de commande<br/>ADR-0223"]
    F29 --> F30["F30 MySQL"]
    F10 --> F19["F19 gel<br/>ADR-0229"]
    F02 --> F19
    F16 --> F18["F18 rapports<br/>ADR-0228"]
    F25["F25 rotation Windows, PG<br/>ADR-0230"] --> F26["F26 decouverte, constats"]
    F01 --> F31["F31 Kubernetes<br/>ADR-0231"]
    F01 --> F32["F32 HTTP<br/>ADR-0232"]
    F01 --> F35["F35 agents<br/>ADR-0102..0110"]
```

Lecture : une flèche signifie « s'appuie sur ». Le motif de chaque dépendance :
- F01 précède tout nouveau proxy, pour qu'aucun n'apporte son propre `net.Dial`.
- F02 précède F15, car une condition horaire doit pouvoir couper une session en cours.
- F16 précède F11, car la mise en revue d'une commande passe par le Workflow Service.

## 4. Critères de sortie par vague

| Vague | Sortie (vérifiable) |
|---|---|
| 1 | une cible résolue vers une adresse interne est refusée avant `connect` sur chaque proxy (test et contre-épreuve) ; une politique retirée termine la session concernée avec `access_revoked` audité ; la suppression d'un segment est signalée « échec » à la vérification |
| 2 | aucun écran `mockup` monté dans la construction de production pour le journal et les sessions actives ; `GET /sessions?state=active` et la terminaison groupée sont dans `openapi.yaml` et testés en processus réels |
| 3 | `explain` donne la politique décisive ; une politique hors fenêtre refuse ; un groupe retiré à l'IdP retire le rôle à la resynchronisation suivante ; un message SIEM manquant est détectable par sa séquence |
| 4 | une cible `ssh-certificate` s'ouvre sans secret stocké ; `psql` traverse le proxy avec un ticket, et un certificat amont inconnu est refusé ; un workflow à deux étapes refuse le demandeur comme approbateur ; une commande illisible est refusée |
| 5, 6 | définis dans leurs ADR respectifs |

## 5. Ce que ce plan ne fait pas

- Il ne modifie ni la [feuille de route produit](../roadmap.md) ni le [backlog](../../.agents/tasks/backlog.md). Leur mise à jour suivra la relecture, dans le même commit que les premiers ADR créés.
- Il n'engage aucune capacité P3.
- Il ne fixe ni dates ni durées.
