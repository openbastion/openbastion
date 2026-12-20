# Architecture d'intégration des fonctionnalités — OpenBastion

**Date :** 20 décembre 2026  
**Branche :** `docs/reference-audit-2026-12`  
**Statut :** proposition d'intégration à valider. Ce document ne crée pas de nouveaux services ni de nouveaux contrats opérationnels.

## 1. Objectif

Intégrer les capacités utiles observées dans Orion Belt, Casvisor, Vauban, BastionOS, Werbot, RustGuac, Warpgate, JumpServer et OneTerm dans les domaines OpenBastion existants.

Le principe est de compléter les services propriétaires et les parcours incomplets, pas de réécrire la plateforme ni d'introduire des services concurrents.

## 2. Principes non négociables

- Les secrets cibles restent dans Password Vault et ne traversent jamais le control plane.
- Le Session Broker orchestre la session, mais ne reçoit jamais le credential en clair.
- Le proxy protocolaire est le seul composant qui échange un scope à usage unique contre un credential.
- Authorization reste l'autorité de décision.
- Audit et Recording sont des dépendances obligatoires pour les opérations qui les exigent.
- Les communications internes restent HTTP/JSON sous mTLS, sauf exception gRPC déjà approuvée.
- Chaque service reste propriétaire de son schéma et de ses migrations.
- Les index de recherche sont reconstructibles.
- Les fonctionnalités désactivées par défaut restent explicitement désactivées jusqu'à validation.
- Aucun accès utilisateur direct vers une cible gérée ne doit être ajouté.

## 3. Architecture cible incrémentale

```mermaid
flowchart TB
    subgraph Clients
      Admin["Admin UI"]
      Portal["User Portal"]
      CLI["CLI / SDK"]
      Desktop["Desktop Client (future)"]
    end

    subgraph ControlPlane["Control plane"]
      Gateway["API Gateway"]
      AuthN["Authentication"]
      AuthZ["Authorization"]
      Broker["Session Broker"]
      Workflow["Workflow Service"]
      Inventory["Inventory / CMDB (extension à instruire)"]
    end

    subgraph DataPlane["Data plane"]
      Agent["Agent Gateway (extension à instruire)"]
      SSH["SSH Proxy"]
      Screen["RDP/VNC Proxy"]
      DB["PostgreSQL Proxy (après clôture du lot)"]
      Web["HTTP Proxy (futur)"]
    end

    subgraph Secrets["Secrets plane"]
      Vault["Password Vault"]
      KMS["Transit / KMS"]
    end

    subgraph Evidence["Evidence plane"]
      Command["Command Recorder"]
      Video["Video Recorder"]
      Audit["Audit Service"]
      Object["Object / Archive storage"]
      Search["OpenSearch projection (futur)"]
    end

    Admin --> Gateway
    Portal --> Gateway
    CLI --> Gateway
    Desktop --> Gateway
    Gateway --> AuthN
    Gateway --> AuthZ
    Gateway --> Broker
    Gateway --> Inventory
    Broker --> AuthZ
    Broker --> Workflow
    Broker --> Vault
    Broker --> SSH
    Broker --> Screen
    Broker --> DB
    Broker --> Agent
    SSH --> Vault
    Screen --> Vault
    DB --> Vault
    Web --> Vault
    SSH --> Command
    DB --> Command
    Screen --> Video
    Broker --> Audit
    Workflow --> Audit
    Vault --> Audit
    Command --> Audit
    Video --> Audit
    Vault --> KMS
    Audit --> Object
    Audit --> Search
```

Les boîtes explicitement marquées « extension », « futur » ou « après clôture du lot » ne sont pas déclarées livrées. Le diagramme décrit une cible logique.

## 4. Matrice d'intégration par domaine

| Capacité à étudier | Service propriétaire recommandé | Référence principale | Décision proposée |
|---|---|---|---|
| Agent enrollment / reverse tunnel | Domaine Agent à définir, Broker pour session | Orion Belt, BastionOS, Vauban | Nouveau contrat et ADR ; pas de bypass |
| ReBAC | Authorization | Orion Belt | Évaluer extension du modèle central |
| Command policies / SQL policies | Authorization + proxy/Recorder | Werbot | Décision centralisée, enforcement dans proxy |
| Database PostgreSQL | Database Proxy + Broker + Vault + Command Recorder | Casvisor, Warpgate, Werbot | Compléter module existant |
| RDP/VNC UX | Gateway + Video Recorder + proxy écran | Casvisor, RustGuac | Améliorer parcours sans changer le moteur Go |
| SFTP navigateur | SSH Proxy + Broker + Vault + Audit | Casvisor, OneTerm | ADR-0202 fait autorité |
| VDI / navigateur éphémère | Domaine d'exécution isolé à définir | RustGuac, JumpServer | Étude séparée, forte analyse SSRF/isolation |
| CMDB | Inventory / connecteurs | OneTerm, JumpServer | Contrat ressource canonique |
| Rotation et discovery | Password Vault + Inventory | JumpServer, Casvisor | Étendre par type de compte et protocole |
| Multi-étapes / quorum | Workflow Service | Werbot, JumpServer | Extension après contrat générique |
| WORM / archive | Audit Service + Object Storage | Vauban, Werbot | ADR et preuve de backend |
| Replay unifié | Gateway UI + Recorders | Orion Belt, Casvisor, JumpServer | Vue d'agrégation sans transfert de propriété |
| Reporting / SIEM | Reporting + Audit | Werbot, JumpServer | Projection depuis événements vérifiés |
| Multi-tenancy | AuthN/AuthZ + tous domaines stateful | BastionOS, JumpServer | Transversal, à traiter avant adoption |

## 5. Contrats interservices à préserver / compléter

### 5.1 Session Broker

Responsabilités :
- admission d'une demande de session ;
- décision Authorization ;
- vérification des métadonnées et politiques du compte ;
- orchestration de l'approbation ;
- création du scope Vault à usage unique ;
- choix du proxy selon le protocole ;
- durée, révocation, terminaison et statut ;
- événements d'audit.

Ne doit pas :
- lire le secret ;
- transmettre un credential à la Gateway ;
- décider localement une politique d'accès métier concurrente ;
- se connecter directement à la cible.

### 5.2 Password Vault

Responsabilités :
- propriétaire des comptes privilégiés et des versions de secrets ;
- chiffrement et déchiffrement ;
- émission de scopes à durée courte et usage limité ;
- rotation et rapprochement ;
- politiques de connexion et d'utilisation ;
- audit des opérations de secret.

Le Vault ne doit pas devenir un proxy réseau général ni accepter une destination cible arbitraire fournie par le client.

### 5.3 Proxy protocolaire

Responsabilités :
- terminer le protocole client ;
- valider le ticket/session et l'affinité ;
- échanger le scope contre un credential auprès du Vault ;
- vérifier l'identité de la cible (host key/certificat selon protocole) ;
- appliquer les politiques protocole ;
- acquitter les enregistrements requis ;
- propager les révocations et terminer la session.

Le proxy ne doit pas décider seul qui peut accéder à quelle ressource ; il applique une autorisation délivrée et vérifiable.

### 5.4 Recorders et Audit

- Command Recorder : événements de commande et métadonnées de flux ; aucune donnée sensible non nécessaire.
- Video Recorder : segments vidéo et événements synchronisés.
- Audit Service : preuve d'activité, chaîne et archivage ; il n'est pas le stockage des données de replay.
- Search : index dérivé, non autorité de vérité.

Chaque contrat doit préciser idempotence, taille maximale, backpressure, timeout, retry, acquittement et comportement de panne.

## 6. Contrat conceptuel de décision d'accès

Ce schéma est une proposition de discussion, pas un nouveau DTO validé :

```json
{
  "subject": {
    "userId": "opaque-user-id",
    "roles": ["operator"],
    "groups": ["ops"]
  },
  "action": "session:create",
  "resource": {
    "type": "privileged-account",
    "id": "opaque-account-id"
  },
  "context": {
    "mfaLevel": "phishing-resistant",
    "deviceTrust": "trusted",
    "ticketVerified": true,
    "requestedAt": "2026-12-20T10:00:00Z"
  }
}
```

La décision devrait pouvoir exposer :
- allow/deny ;
- reason code stable et non sensible ;
- policy revision ;
- obligations (recording required, clipboard restricted, max duration) ;
- expiration courte de la décision si un cache est utilisé.

Les attributs doivent être sourcés et validés côté serveur. Les champs du corps client ne sont pas une preuve d'identité ou de confiance.

## 7. Stratégie de migration

1. Décrire le contrat actuel et les champs réellement présents.
2. Ajouter des champs optionnels de façon additive.
3. Déployer les lecteurs tolérants avant les émetteurs.
4. Mettre à jour tests de contrat et tests de compatibilité.
5. Migrer les données par migrations additives et backfill contrôlé.
6. Mesurer l'usage avant de rendre un nouveau comportement obligatoire.
7. Retirer un ancien champ seulement après dépréciation versionnée et période de compatibilité.

Aucune modification de migration appliquée. Toute migration nouvelle doit être ajoutée dans un nouveau fichier numéroté du service propriétaire.

## 8. ADR à envisager (non acceptés)

| Sujet | Question à trancher |
|---|---|
| Recording integrity | Quelle preuve d'ordre et d'exhaustivité pour les événements multimodaux ? |
| WORM archive | Quel backend et quelles garanties de rétention/suppression ? |
| PostgreSQL proxy | Quels modes TLS, authentification, pooling et protocole étendu supportés au MVP ? |
| Authorization context | Quel schéma ABAC/ReBAC et quelle provenance des attributs ? |
| Agent identity | Quel enrôlement, certificat, révocation et modèle de tunnel ? |
| Inventory/CMDB | Quelle source de vérité et quel modèle de synchronisation ? |
| Multi-tenancy | Quel périmètre d'isolation, quelles clés et quelles frontières de rôle ? |
| Workflow generic | Quels types d'étapes, quorum, délégation, escalade et connecteurs ? |
| OpenSearch | Quelle stratégie d'outbox, backfill, reconstruction et suppression ? |

## 9. Critères d'entrée en implémentation

Une intégration peut commencer uniquement si :
- le périmètre et les non-objectifs sont acceptés ;
- le service propriétaire et les flux de confiance sont définis ;
- les ADR nécessaires sont acceptés ;
- le contrat et les erreurs sont documentés ;
- le modèle de menace et les tests négatifs sont écrits ;
- les règles de secrets, audit et recording sont respectées ;
- la stratégie de migration et de rollback est validée ;
- les dépendances et licences sont approuvées.

## 10. Conclusion

L'intégration doit s'appuyer sur les services et garanties existants. Les références externes apportent des idées complémentaires, mais aucune ne justifie de remplacer le modèle de confiance, les contrats ou le langage d'implémentation d'OpenBastion.

La première cible concrète est de réconcilier la documentation et de fermer les parcours de preuve et Database Proxy avant d'élargir la plateforme aux agents, au multi-tenant et aux workflows génériques.
