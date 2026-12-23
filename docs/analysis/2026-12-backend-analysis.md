# Analyse backend et frontières de services — OpenBastion

**Date :** 20 décembre 2026  
**Branche :** `docs/reference-audit-2026-12`  
**Méthode :** inspection statique ciblée des sources Go, migrations SQL, contrats et tests visibles sur `main`. Ce document ne prétend pas remplacer une exécution des suites de tests ni une revue de sécurité.

## 1. Principes d'architecture à préserver

1. Chaque microservice possède son domaine, ses tables et ses migrations.
2. Les données ne sont pas jointes directement entre bases de services.
3. HTTP/JSON sous mTLS est le transport interservices par défaut (ADR-0050).
4. Le flux gRPC du Video Recorder est une exception documentée (ADR-0070).
5. Les contrats évoluent de manière additive ; une rupture de contrat doit être versionnée.
6. L'identité interne est dérivée du certificat mTLS, pas d'un champ fourni par le client.
7. Le Gateway et le Session Broker ne doivent jamais obtenir de credential cible en clair.
8. Une opération sensible qui exige audit ou enregistrement doit échouer fermée lorsque cette garantie n'est pas obtenue.
9. PostgreSQL est la source de vérité transactionnelle ; les index de recherche sont des projections reconstructibles.
10. Les migrations déjà appliquées ne sont jamais modifiées.

Références : `.agents/architecture/invariants.md`, `.agents/architecture/transport-and-contracts.md`, `.agents/architecture/data.md`, ADR-0003, ADR-0008, ADR-0010, ADR-0030, ADR-0050 et ADR-0070.

## 2. Cartographie des responsabilités observées

| Domaine | Service / package | Responsabilité propriétaire | Dépendances importantes |
|---|---|---|---|
| Entrée publique | API Gateway | Authentification du porteur, routes publiques, budgets, UI et portail | Authentication, Broker, Workflow, Audit, Redis |
| Identité | Authentication | Identités, facteurs MFA, fournisseurs, sessions d'authentification | Audit, PostgreSQL, IdP |
| Décision d'accès | Authorization | Évaluation centralisée des politiques | PostgreSQL |
| Cycle de vie session | Session Broker | Admission, approbation, création, expiration, terminaison, recherche | Authorization, Vault, Workflow, Audit, proxies |
| Approbation | Workflow Service | Hiérarchie N+1, demandes et décisions d'approbation | Authentication, Authorization, Audit |
| Credentials | Password Vault | Comptes, secrets chiffrés, rotation et politiques d'usage | KMS/Transit, Audit, cibles |
| Proxies | SSH / RDP-VNC / Database | Terminaison protocolaire, connexion à la cible, contrôles et flux | Broker, Vault, Recorders, mTLS |
| Commandes | Command Recorder | Capture et recherche des événements de commandes | Audit, Authorization, stockage chiffré |
| Vidéo | Video Recorder | Ingestion et replay des segments vidéo | Audit, Authorization, stockage objet |
| Audit | Audit Service | Événements signés, chaîne, ancres, archives, alertes | PostgreSQL, stockage archive, clés |
| Données de recherche | PostgreSQL / OpenSearch cible | Source de vérité et projections de recherche | Propriétaires des domaines |

Cette cartographie est logique et non une affirmation que tous les services sont déployables ou activés dans toutes les configurations.

## 3. Flux de création de session privilégiée

### 3.1 Flux logique

```mermaid
sequenceDiagram
    autonumber
    actor U as Utilisateur
    participant GW as API Gateway
    participant AUTH as Authorization
    participant BR as Session Broker
    participant WF as Workflow Service
    participant VA as Password Vault
    participant PX as Proxy protocolaire
    participant CR as Recorder
    participant AU as Audit Service

    U->>GW: Demande de session (compte, justification, ticket)
    GW->>GW: Vérifie le JWT et construit le contexte acteur
    GW->>BR: Demande d'admission sous mTLS
    BR->>AUTH: CheckAccess (acteur, ressource, action)
    AUTH-->>BR: Décision
    BR->>VA: Lit les métadonnées et politiques du compte
    VA-->>BR: Hôte, utilisateur, protocole, politiques (sans secret)
    opt Approbation requise
        BR->>WF: Crée la demande idempotente
        WF->>AUTH: Vérifie le droit de l'approbateur
        WF->>AU: Événement préalable signé
        WF-->>BR: En attente de décision
    end
    BR->>AU: Audit préalable de la mutation
    BR->>VA: Autorise un scope à usage unique
    BR->>PX: Établit la session et remet le scope
    PX->>VA: Échange le scope contre le credential
    VA-->>PX: Credential à usage unique
    PX->>CR: Admission / acquittement de l'enregistrement
    PX-->>U: Ticket de connexion / flux proxifié
    Note over BR,PX: Aucun accès direct utilisateur vers la cible
```

Le diagramme représente les responsabilités et les invariants, pas une trace exacte de chaque appel pour tous les protocoles. L'ordre précis d'acquittement recorder et d'établissement doit être vérifié par protocole dans les tests.

### 3.2 Invariant des secrets

Le Session Broker expose un port `VaultAuthorizer` avec une méthode `AuthorizeScope`, mais pas de méthode `FetchCredential`. Le code du Broker documente explicitement que la capacité d'émission de credential appartient au proxy. Le retour du Broker contient un ticket de connexion, pas le scope Vault.

Conséquence : ne pas ajouter de champ credential/password/privateKey aux DTO Gateway, Broker, Workflow ou aux réponses publiques.

## 4. Authorization : capacités et limites

Source : `services/access/authorization/internal/domain/policy.go`.

Le modèle consulté :
- politique liée à un rôle ;
- ressource et action doivent correspondre simultanément ;
- pattern exact ou wildcard terminal unique ;
- effet allow/deny ;
- validation du pattern ;
- contrôle d'administration de la création de politique ;
- échec fermé sur erreur du repository.

Limites d'extension :
- le modèle de politique observé n'est pas un moteur générique d'attributs utilisateur, ressource, environnement ou session ;
- les relations hiérarchiques ne doivent pas être confondues avec des permissions : le Workflow Service vérifie explicitement l'autorisation de l'approbateur ;
- les appels interservices ne doivent pas réimplémenter des décisions locales concurrentes.

Proposition : documenter d'abord un schéma d'évaluation commun (subject, action, resource, context, obligations, reason, policy revision). Toute évolution doit garder un seul point d'autorité, être déterministe, auditable et testable en mode deny-by-default. Un choix Cedar/OpenFGA n'est pas présupposé.

## 5. Workflow : portée réelle

Le contrat `docs/architecture/workflow-approval-contracts.md` et les sources du Workflow Service décrivent un workflow spécialisé :
- hiérarchie N+1 et version de hiérarchie ;
- approbateur instantané ;
- contrôle de l'existence et de l'état actif des identités ;
- permission d'approbation vérifiée par Authorization ;
- ticket obligatoire selon la politique du compte ;
- expiration bornée ;
- idempotency key et hash de requête ;
- état de décision révisionné ;
- audit préalable ;
- outbox transactionnelle et application idempotente par le Broker.

Ne pas présenter cela comme un moteur générique de workflow. Les étapes multiples, quorums, délégations, conditions, fenêtres calendaires, connecteurs ITSM et notifications Teams/Slack nécessitent des contrats et ADR supplémentaires.

## 6. Audit : chaîne, archives et limites

### 6.1 Chaîne d'événements

Les sources consultées exposent des clés de chaîne de 32 octets, un identifiant dérivé, des versions de hash et HMAC-SHA-256. Les versions récentes incluent l'émetteur, l'identifiant de clé et les détails canoniques dans les champs authentifiés.

Points à vérifier en exécution :
- initialisation et restauration de toutes les clés historiques ;
- rotation avec recouvrement des clés de vérification ;
- comportement lorsque la clé historique manque ;
- reprise après interruption au milieu d'un archivage ;
- cohérence entre checkpoint, ancre et archive.

### 6.2 Archivage

Le service vérifie la chaîne avant de déplacer les événements, écrit les archives, relit les objets et vérifie leur somme. Les archives sont découpées par mois et associées à des checkpoints. Le vérificateur peut vérifier une archive sans exiger la conservation des archives précédentes.

Ce mécanisme protège la vérifiabilité cryptographique ; il ne suffit pas à lui seul à établir que le stockage externe est WORM ou qu'un administrateur du stockage ne peut pas supprimer les objets. Cette garantie dépend du backend, des politiques IAM, de la rétention et des procédures de sauvegarde.

### 6.3 Enregistrements

Le Command Recorder chiffre chaque entrée sous une DEK par session et enveloppe la DEK avec une KEK. L'AAD associe les données à la session et à l'horodatage. La documentation du code reconnaît la limite : des lignes individuelles peuvent être supprimées ou réordonnées sans casser leur authentification locale.

Proposition à étudier :
- manifeste de session signé ;
- séquence monotone et hash chain des chunks/événements ;
- bornes de début/fin et nombre attendu ;
- checkpoint durable périodique ;
- vérification avant replay/export ;
- politique de rétention et crypto-shredding explicite.

Cette proposition nécessite un ADR ; elle ne doit pas être ajoutée avant de mesurer les contraintes de performance, de concurrence et de reprise.

**Mise à jour du 22 décembre 2026 :** cette proposition a abouti à ADR-0218 (accepté, implémenté) ; ADR-0219 et ADR-0220 y ajoutent le stockage vidéo verrouillé en Compliance.

## 7. Vault et rotation

Le Password Vault utilise une interface de chiffrement, avec LocalKMS comme substitut et un adaptateur Transit. Le code impose une clé persistante lorsque PostgreSQL est configuré, car une clé aléatoire par processus rendrait les secrets illisibles au redémarrage.

La rotation utilise un compte de réconciliation : le nouveau secret est mis en attente, appliqué à la cible, puis vérifié avant de devenir courant. Si la vérification échoue, l'ancien état n'est pas silencieusement remplacé.

À vérifier :
- rotation de KEK et rewrap sans exposer de plaintext ;
- comportement en cas de panne réseau après changement de secret côté cible ;
- idempotence de reprise et rapprochement ;
- rotation des clés SSH et certificats ;
- découverte et rotation des secrets non-password ;
- sauvegarde/restore KMS et procédure de perte de clé.

## 8. Database Proxy : frontière entre noyau et produit

Le README du module indique que les parseurs, le client SCRAM, les tickets et contrôles internes existent. Il indique également explicitement l'absence de listener TCP/TLS, de binaire opérationnel, de relais upstream et de raccordement complet Vault/Recorder.

Le périmètre d'intégration minimum avant activation :
1. listener TLS et politique de certificats ;
2. admission via Session Broker et contrôle d'identité mTLS ;
3. résolution sûre de la cible et protection SSRF ;
4. échange du scope contre le credential exclusivement dans le proxy ;
5. relais PostgreSQL frontend/backend et gestion des erreurs ;
6. instrumentation Recorder avant toute requête autorisée ;
7. révocation, CancelRequest, limites et timeouts ;
8. tests PostgreSQL 16 et clients/drivers réels ;
9. fuzzing des parseurs et tests de protocole étendu ;
10. tests négatifs : credential absent, scope rejoué, cible non autorisée, recorder indisponible, audit indisponible.

La prise en charge du protocole étendu, des prepared statements, de COPY, du TLS amont et des mécanismes de pooling doit être explicite. La première version refuse COPY ; ne pas présenter cette restriction comme un support complet de PostgreSQL.

## 9. Agent Framework : contrat à concevoir

Aucun agent ne doit devenir une voie de contournement du modèle de session.

Avant implémentation, définir :
- identité machine unique et certificat court terme ;
- bootstrap/enrôlement à autorisation explicite ;
- rotation et révocation des certificats ;
- attestation/version et état de santé ;
- tunnel sortant avec destinations et ressources strictement autorisées ;
- séparation contrôle/flux de données ;
- protection contre replay et downgrade ;
- mises à jour signées et rollback contrôlé ;
- audit de chaque action de l'agent ;
- limitation des droits en cas de compromission.

L'agent doit appliquer les autorisations du control plane mais ne doit pas devenir une autorité de politique autonome.

## 10. Tests nécessaires pour la phase suivante

| Domaine | Tests minimum |
|---|---|
| Proxy PostgreSQL | PostgreSQL 16 réel, libpq, TLS, SCRAM, prepared statements, CancelRequest, timeouts, fuzz |
| Audit | Corruption, suppression, réordonnancement, archive interrompue, restauration, rotation clés |
| Command Recorder | Déplacement de ligne, altération timestamp, suppression, replay partiel, perte DEK/KEK |
| Workflow | Double décision concurrente, approbateur désactivé, hiérarchie modifiée, expiration, retry/outbox |
| Authorization | Deny par défaut, wildcard, collision allow/deny, erreur store, privilège de bootstrap |
| Vault | Restart, rotation, panne cible, échec de vérification, rewrap, restauration |
| Agent | Certificat expiré/révoqué, replay, tunnel hors allowlist, agent compromis |
| Multi-tenant | Fuite par API, SQL, cache, index, export, objet, audit et tâches asynchrones |

## 11. Conclusion

L'architecture OpenBastion possède déjà des frontières de sécurité structurantes. Les gains les plus importants ne viennent pas d'une réécriture, mais de la fermeture des parcours incomplets, de la cohérence documentaire et de l'amélioration de preuves d'intégrité et de disponibilité.

Ordre recommandé :
1. réconcilier l'état documentaire ;
2. fermer le Database Proxy bout en bout ;
3. prouver les propriétés d'archivage et d'intégrité des enregistrements ;
4. formaliser l'extension du modèle Authorization ;
5. concevoir Agent Framework et multi-tenancy sur des ADR dédiés.

## 12. Compléments du 22 décembre 2026

### 12.1 Patrons du chemin de connexion

| Patron | Référence (chemin) | OpenBastion sur `main` | Suite proposée |
|---|---|---|---|
| Garde d'adresse au `connect`, après DNS | BastionOS `libs/go/platform/targetguard` ; Vauban, où un superviseur ouvre seul la socket | tunnels seulement (`ssh_tunnel.go`) | GAP-013, ADR-0222 |
| Remise d'identifiant à usage unique | BastionOS (response-wrapping OpenBao), JumpServer (jeton consommé sous verrou de ligne) | scopes Vault à usage unique | rien à reprendre |
| Certificat SSH par session | Werbot, Warpgate, JumpServer, BastionOS | mot de passe | GAP-018, ADR-0226 |
| TLS amont vérifié | Vauban (empreinte de clé publique épinglée) ; contre-exemples : BastionOS (proxy BD en `prefer`), Warpgate (RDP), OneTerm | épinglage obligatoire (ADR-0039, ADR-0048) | proxy PostgreSQL : `verify-full` ou épinglage, jamais `prefer` |
| Réévaluation vivante | Casvisor (30 s), BastionOS, Werbot (60 s), Warpgate (fin de rôle) | aucune au moment du relevé ; depuis, balayage de 60 s (ADR-0223) | GAP-014, ADR-0223 |
| Classification de commandes par analyse shell | Werbot (`mvdan.cc/sh`), BastionOS (`cmdpolicy`) ; OneTerm refuse une commande illisible | aucune | GAP-020, ADR-0228 |

**Jeton de session signé de Vauban.** Il lie la décision aux paramètres réseau (utilisateur, cible, hôte, port, session). Chez OpenBastion, c'est le Broker qui émet le ticket, et l'épinglage empêche déjà l'envoi du secret vers une autre cible. **Proposition : ne pas l'adopter maintenant**, et le réexaminer avec les tunnels d'agents (ADR-0105). Choix renversable.

**Données associées du Vault.** L'enveloppe Transit utilise une donnée associée commune au service (`transit_kms.go:23`, `openbastion.password-vault.secret.v1`), pas une par ligne. À instruire : un chiffré du compte A recopié sur le compte B doit-il être refusé au déchiffrement ? Le cas de Werbot (aucune donnée associée) montre l'attaque. Le test est à écrire avant toute décision.

### 12.2 Défauts récurrents des références et test qui les attrape chez nous

| Défaut observé | Dépôts | Test d'attaque à écrire ou à conserver |
|---|---|---|
| Confiance à la première connexion pour les clés d'hôte | Casvisor, BastionOS, Werbot, Warpgate, OneTerm | cible sans empreinte épinglée : refus, aucun secret envoyé (existant, ADR-0039) |
| TLS amont non vérifié | BastionOS (BD), Warpgate (RDP), OneTerm (RDP) | proxy PostgreSQL : certificat d'une autre autorité refusé avant SCRAM |
| Enregistrement qui continue en cas d'échec | Orion Belt | recorder indisponible : session refusée (existant) ; coupure en cours de session |
| Chiffrement optionnel | Warpgate, Casvisor | démarrage sans clé : le service refuse de démarrer |
| Jeton dans l'URL | Orion Belt, OneTerm, Casvisor | jeton passé en paramètre de requête : 400, aucune authentification |
| Administrateur qui contourne le PDP | Orion Belt, Casvisor | `platform-admin` sans politique de session : 403 |
| Destination choisie par le client | OneTerm | aucun paramètre client ne choisit l'hôte |
| Connexion sans garde d'adresse | **OpenBastion** (sessions SSH, RDP et VNC) | cible résolue en boucle locale, lien local ou métadonnées : refus avant `connect` |
