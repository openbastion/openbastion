# Analyse des écarts d'architecture et propositions d'ADR

> Statut : **analyse à relire**. Les ADR décrits ici sont des **propositions** : aucun fichier n'est créé dans `docs/adr/`, et leurs numéros (à partir de 0217) sont provisoires. Chacun ne deviendra un fichier, au statut `Proposé`, puis `Accepté` avec l'accord du propriétaire, qu'après relecture de ce benchmark. Un ADR `Proposé` n'autorise aucune implémentation.

## 1. Méthode

Un **écart** est une capacité du [catalogue](feature-comparison-matrix.md) classée P0 à P2 qu'OpenBastion n'a pas, n'a qu'en partie (**Pa**) ou n'a qu'en conception (**D**). Pour chacun : l'invariant qu'il touche ([`invariants.md`](../../.agents/architecture/invariants.md)), le risque s'il reste ouvert, et la décision d'architecture qu'il demande. Quand un ADR existant au statut `Proposé` couvre déjà l'écart, il est **réutilisé** et non dupliqué.

```mermaid
flowchart TB
    subgraph Inv["Invariants deja tenus"]
        I1["Secrets hors control plane<br/>ADR-0003"]
        I2["Enregistrer ou refuser<br/>ADR-0008"]
        I3["Identite du certificat<br/>ADR-0010"]
        I4["Audit avant de servir<br/>ADR-0021..0023"]
        I5["Epinglage cible<br/>ADR-0039, ADR-0048"]
    end
    subgraph Gaps["Ecarts qui les prolongent"]
        G1["F01 garde d'adresse"]
        G2["F02 revocation vivante"]
        G5["F05 integrite des enregistrements"]
        G6["F06 ancrage signe"]
        G3["F03 certificats ephemeres"]
    end
    subgraph Value["Ecarts de valeur"]
        V1["F08 journal lisible"]
        V2["F10 sessions actives"]
        V3["F11 politiques de commande"]
        V4["F14/F15 explication, conditions"]
        V5["F16 workflow multi-etapes"]
        V6["F22 identites"]
        V7["F07 SIEM"]
        V8["F29 proxy PostgreSQL"]
    end
    I5 --> G1
    I3 --> G2
    I2 --> G5
    I4 --> G6
    I1 --> G3
    G2 --> V2
    G6 --> V7
    V4 --> V3
```

## 2. Table des écarts

| Id | Écart | Invariant ou exigence | Risque si l'écart reste ouvert | Prio | ADR |
|---|---|---|---|---|---|
| F01 | Les sessions SSH composent la cible sans contrôle d'adresse (`ssh_server.go:148`, `ssh_terminal.go:180`, `ssh_sftp.go:150`) | défense en profondeur autour de l'épinglage (ADR-0039) | un compte dont l'hôte résout vers `169.254.169.254` ou un service interne fait du proxy un pivot réseau. Le secret n'est pas envoyé faute d'épinglage, mais la socket est ouverte | P0 | **0217** (nouveau) |
| F02 | Aucune réévaluation des sessions ouvertes | moindre privilège, fail-closed | un droit retiré, un compte désactivé ou un utilisateur verrouillé laisse la session vivre jusqu'à son expiration | P0 | **0218** (nouveau) |
| F05 | Segments d'enregistrement non chaînés, sans manifeste signé | ADR-0008 (preuve) | suppression ou permutation d'un segment chiffré non détectée par la relecture | P0 | **0219** (nouveau) |
| F08 | Journal d'audit non lisible, onglet simulé | ADR-0195 (proposé) | écran qui ment ; auditeur sans outil | P0 | ADR-0212 (proposé) à accepter |
| F10 | Aucune liste globale des sessions actives | ADR-0195 | supervision simulée ; terminaison au cas par cas | P0 | **0227** (nouveau), s'appuie sur ADR-0198 |
| F03 | Mot de passe seul vers les cibles | ADR-0003 (renforcé) | secret statique à faire tourner ; rotation SSH seulement | P1 | **0222** (nouveau) |
| F06 | Ancre d'audit dans un fichier local | ADR-0192 | un attaquant qui tient l'hôte d'audit réécrit la chaîne et l'ancre | P1 | **0220** (nouveau) |
| F07 | Aucun export SIEM | exigence de conformité | journal isolé, corrélation impossible | P1 | **0221** (nouveau) |
| F11 | Aucune politique de commande | — | pas de frein aux commandes destructives, pas de revue quatre yeux | P1 | **0223** (nouveau) |
| F14 | Aucune explication de décision | — | support et audit à l'aveugle | P1 | **0224** (nouveau) |
| F15 | ABAC sans conditions | ADR-0114 | heures ouvrées, source et validité impossibles à exprimer | P1 | **0225** (nouveau) |
| F16 | Approbation à une étape | ADR-0138 | pas de quorum ni d'étapes ; quatre yeux comparés par identifiant | P1 | ADR-0126 (proposé), à enrichir |
| F21 | Inventaire à plat | — | politiques et écrans illisibles au-delà de quelques centaines de comptes | P1 | ADR-0211 (proposé) |
| F22 | Utilisateurs par la CLI, rôles `TEXT[]`, pas de groupes | — | pas d'administration en libre-service ; groupes IdP ignorés | P1 | **0226** (nouveau) |
| F29 | Proxy PostgreSQL non câblé | ADR-0139 (accepté) | v0.0.1 non tenue | P1 | ADR-0140 (proposé) |
| F12 | Pas de prise en main | — | assistance impossible sans partager le poste | P2 | ADR-0206 (proposé) |
| F18 | Pas de rapports de conformité | — | preuve manuelle | P2 | **0228** (nouveau) |
| F19 | Pas de gel | ADR-0009 (le break-glass est borné ; le gel est son pendant) | réponse à incident lente | P2 | **0229** (nouveau) |
| F20 | Pas de risque | — | | P2 | ADR-0128 (proposé) |
| F25 | Rotation SSH seulement | — | comptes Windows et BD non tournés | P2 | **0230** (nouveau) |
| F31 | Pas de Kubernetes | v0.0.1 | | P2 | **0231** (nouveau, **décision de service**) |
| F32 | Pas de HTTP | v0.0.2 | | P2 | **0232** (nouveau, **décision de service**) |
| F35 | Pas d'agents | v0.0.3 | | P2 | ADR-0102 à 0110 (proposés) |
| F37 | Pas de profils natifs | — | | P2 | ADR-0213 (proposé) |

## 3. Propositions d'ADR

Format abrégé de `docs/adr/template.md`. Les bénéfices (+) seront mesurés au moment de l'implémentation ; ici, ce sont des attentes.

### ADR-0217 (proposé) — Toute composition de socket vers une cible passe par un `Dialer` commun qui refuse les adresses internes après résolution

- **Contexte.** Le contrôle d'adresse existe pour les tunnels (`ssh_tunnel.go:355`), pas pour les sessions. BastionOS et Vauban contrôlent l'adresse au moment du `connect`, après DNS, ce qui ferme aussi le rebinding.
- **Décision.** `pkg/proxycore` expose un `TargetDialer` dont la fonction `Control` refuse :
  - les adresses de boucle locale, non spécifiées, de lien local et multicast ;
  - les plages déclarées interdites (métadonnées cloud) ;
  - les adresses des services OpenBastion.

  Une liste d'exceptions par installation, déclarée et auditée au démarrage, couvre les cibles légitimement privées. Tout proxy compose par ce `Dialer` ; un test de structure refuse un `net.Dial` direct dans `services/proxy`.
- **Conséquences.** (+) Un seul point de contrôle, testable par table d'adresses. (−) Les cibles sur des plages privées doivent être déclarées si l'installation restreint ces plages : le défaut doit rester compatible avec les installations sur réseau privé (seules boucle locale, lien local, métadonnées et adresses de la pile sont refusées par défaut).
- **Alternatives écartées.** Valider l'hôte à la création du compte : contournable par DNS. Faire composer la socket par un processus tiers (Vauban) : sans objet dans un déploiement en conteneurs ; le `Control` du `Dialer` donne la même garantie au bon moment.
- **Tests.** Résolution vers `127.0.0.1`, `::1`, `169.254.169.254` ou `fe80::1` ⇒ refus et audit. Contre-épreuve : retirer le contrôle fait échouer le test.

### ADR-0218 (proposé) — Une session ouverte est réévaluée quand ce qui l'a autorisée change, et coupée avec un motif audité

- **Contexte.** Le Broker décide à l'ouverture ; rien ne réévalue ensuite. Casvisor (30 s), BastionOS (battement de cœur), Werbot (60 s) et Warpgate (fin de rôle) réévaluent.
- **Décision.**
  - Authorization, Authentication et le Vault émettent un événement d'invalidation (politique, utilisateur verrouillé ou désactivé, compte désactivé) vers le Broker, par une route mTLS dédiée et une outbox, sans bus.
  - Le Broker réévalue les sessions actives concernées, et termine celles qui ne passent plus par le chemin de terminaison existant, avec le motif `access_revoked`.
  - Un filet périodique, réglable (défaut : 60 s), rattrape un événement perdu.
  - Un PDP injoignable pendant plus de N cycles termine la session (fail-closed), N étant réglable.
- **Conséquences.** (+) Révocation effective en quelques secondes. (−) Charge sur le PDP proportionnelle aux sessions actives ; à mesurer avant de fixer le défaut. (−) Limite connue : une instance SSH injoignable bloque la terminaison (limite 6 de l'inventaire) ; elle reste ouverte.
- **Alternatives écartées.** Sondage seul : trop lent. Politique compilée et poussée aux proxys (Werbot) : deuxième source de décision.

### ADR-0219 (proposé) — Les segments d'enregistrement sont chaînés et clos par un manifeste signé par Transit

- **Contexte.** Chaque segment vidéo porte son SHA-256, sans lien entre segments ; les entrées du Command Recorder ne sont pas chaînées. Werbot signe un manifeste sans chiffrer ; BastionOS chiffre sans manifeste signé.
- **Décision.**
  - Chaque segment, ou bloc d'entrées de commande, porte `prev_sha256`.
  - À la clôture, le recorder écrit un manifeste : session, nombre de segments, empreinte finale, bornes de temps. Le manifeste est signé par une clé Transit `sign` non exportable, propre au recorder.
  - Une route de vérification relit la chaîne et le manifeste. La relecture affiche le résultat (vérifié, échec, non vérifiable pour les anciens enregistrements).
  - Migration additive (nouvelles colonnes nullables, ADR-0030).
- **Conséquences.** (+) Suppression, ajout ou permutation détectables. (−) Une session coupée avant clôture n'a pas de manifeste : elle est marquée « incomplète », jamais « vérifiée ».
- **Alternatives écartées.** Inscrire chaque segment dans la chaîne d'audit : volume ; la chaîne d'audit reçoit seulement l'empreinte du manifeste.

### ADR-0220 (proposé) — Les points de contrôle de la chaîne d'audit sont signés par Transit et copiés hors de l'hôte

- **Contexte.** ADR-0192 vérifie une archive hors ligne avec la clé et un fichier d'ancres local.
- **Décision.**
  - À intervalle réglable, et à chaque archive, l'Audit Service écrit un point de contrôle (séquence, empreinte de tête, horodatage). Il le signe par une clé Transit `sign` dédiée, distincte de la clé HMAC.
  - Il l'écrit dans le stockage objet avec verrouillage d'objet quand il est disponible (SeaweedFS : à vérifier), en plus du fichier.
  - `verify-archive` accepte la clé publique et ces points.
- **Conséquences.** (+) Réécrire la chaîne exige aussi la clé de signature Transit. (−) La troncature après le dernier point reste indétectable (limite partagée avec Vauban) ; l'intervalle la borne.
- **Alternatives écartées.** Horodatage RFC 3161 par une TSA publique : dépendance réseau externe ; à proposer en option plus tard.

### ADR-0221 (proposé) — L'audit s'exporte vers des puits SIEM, dans l'ordre, au moins une fois, avec attestation chaînée

- **Contexte.** L'outbox des webhooks d'alerte existe ; aucun export général.
- **Décision.**
  - Un puits est une destination déclarée : syslog TLS RFC 5424 sur RFC 5425 avec vérification du certificat, ou HTTPS signé.
  - Les formats sont CEF et OCSF ; l'enveloppe native n'est pas un format exposé.
  - Une outbox par puits, livraison au moins une fois, ordre par puits.
  - Chaque message porte son numéro de séquence dans le puits et l'empreinte du précédent.
  - Un puits en échec n'arrête jamais le service : l'alerte est durable (ADR-0117), et la file est bornée en volume avec un compteur de retard.
- **Conséquences.** (+) Corrélation SIEM, détection de perte côté SIEM. (−) Données d'audit hors du périmètre OpenBastion : champs minimisés (pas de contenu de commande par défaut).
- **Alternatives écartées.** Bus Kafka dès maintenant : dépendance d'exploitation non justifiée par ce seul besoin (ADR-0001 reste la cible).

### ADR-0222 (proposé) — Le proxy SSH présente à la cible un certificat éphémère signé par la CA SSH d'OpenBao

- **Contexte.** Seul le mot de passe sert vers les cibles. Werbot, Warpgate, JumpServer et BastionOS signent une clé par session.
- **Décision.**
  - Un compte peut être de type `ssh-certificate`. Le proxy génère une paire Ed25519 en mémoire protégée (ADR-0115) et demande au Vault une signature.
  - Le Vault transmet la demande au moteur SSH d'OpenBao, avec le principal du compte et une durée égale au minimum de la session restante et de 5 min.
  - La clé privée ne quitte jamais le proxy, et le certificat ne transite pas par le control plane : ADR-0003 est tenu.
  - L'épinglage de la clé d'hôte reste obligatoire.
- **Conséquences.** (+) Plus de secret statique pour ces comptes ; rotation sans objet. (−) La cible doit faire confiance à la CA (`TrustedUserCAKeys`) : procédure d'enrôlement documentée.
- **Alternatives écartées.** Clé privée stockée au Vault : un secret statique de plus.

### ADR-0223 (proposé) — Les politiques de commande sont une aide à l'audit appliquée par le proxy ; une commande illisible est refusée

- **Contexte.** Le filtrage textuel est contournable (BastionOS PT3-SSH-01/02 ; Warpgate le dit « audit aid »).
- **Décision.**
  - Un nouveau paquet `pkg/cmdpolicy` classe chaque commande exécutée (`exec`) ou chaque ligne validée en shell interactif.
  - La classification utilise une analyse syntaxique shell, avec des classes inspirées de Werbot : lecture, écriture, destructive, privilège, secrets, sortie réseau, opaque.
  - Issue `allow`, `alert`, `deny` ou `review`. `review` suspend la ligne jusqu'à une décision du Workflow Service, avec délai et refus à l'expiration.
  - Une ligne non reconstructible ou trop longue donne `deny`.
  - La documentation et l'UI disent que ce n'est pas une frontière de sécurité.
- **Conséquences.** (+) Frein explicite et quatre yeux sur les commandes. (−) **Dépendance nouvelle** probable (analyseur shell `mvdan.cc/sh`, BSD-3) : à valider par le propriétaire. (−) Latence d'une revue.
- **Alternatives écartées.** Expressions régulières seules : trop contournables. Console à ligne unique (Werbot) : à étudier en option.

### ADR-0224 (proposé) — Le PDP explique ses décisions et simule une politique sans la publier

- **Décision.**
  - Une route `explain` rend la décision et les politiques qui l'ont produite (correspondance, motif de refus).
  - Une route `simulate` évalue un jeu de politiques candidat contre une requête, sans l'enregistrer.
  - Les deux routes sont en lecture seule, autorisées par une action dédiée et auditées.
  - La Gateway les expose sous `/policies` et `/me/access`.
- **Conséquences.** (+) Support et revue d'accès. (−) Révèle la structure des politiques : réservé aux rôles d'administration, et à soi-même pour `/me`.

### ADR-0225 (proposé) — Les politiques portent des conditions de fenêtre horaire, de source et de validité

- **Décision.**
  - Une politique peut porter, additivement : `valid_from` et `valid_until` ; une fenêtre hebdomadaire avec fuseau IANA ; des CIDR source.
  - L'évaluation se fait à l'ouverture et à chaque réévaluation (ADR-0218).
  - Une condition illisible rend la politique inapplicable, ce qui vaut refus.
  - La source est l'adresse vue par la Gateway, selon ADR-0015.
  - Migration additive, et contrat additif.

### ADR-0226 (proposé) — Utilisateurs et groupes s'administrent par l'API publique ; les groupes d'un IdP se résolvent en rôles

- **Décision.**
  - Une table de groupes et d'appartenances dans Authentication.
  - Un CRUD public sous budget d'actions (ADR-0016) et audité.
  - Un mapping déclaratif des groupes OIDC/LDAP vers les groupes OpenBastion, appliqué à la connexion et lors d'une resynchronisation périodique, qui retire les appartenances disparues.
  - La CLI reste le moyen d'amorçage.
  - Le champ `roles TEXT[]` est conservé pendant la transition, puis dérivé.
- **À demander** : la suppression d'un utilisateur est-elle logique seulement ? Proposition : oui, pour garder l'attribution des enregistrements.

### ADR-0227 (proposé) — La liste des sessions actives est une lecture autorisée du Broker ; la terminaison groupée exige un motif

- **Décision.**
  - `GET /sessions?state=active` (contrat additif) rend les sessions que l'appelant peut voir selon ses politiques ; la vue d'ensemble est réservée à ceux qui en ont la politique.
  - `POST /sessions/terminate` prend une liste bornée (50) et un motif obligatoire, sous budget d'actions.
  - Chaque terminaison est auditée avant d'être envoyée au proxy.
  - L'onglet simulé est retiré.

### ADR-0228 à 0232 (proposés, en aval)

| ADR | Sujet | Décision proposée en une phrase |
|---|---|---|
| 0228 | Rapports de conformité | Authorization tient un historique append-only des politiques. Le rapport rattache chaque session à la politique ou à la demande qui l'a ouverte, ou la classe « non résolue ». Exports CSV et PDF signés |
| 0229 | Gel | Un gel ciblé (utilisateur, compte, tag) ou total refuse les ouvertures et termine les sessions. Il exige un motif et une MFA ; la levée du gel total exige deux personnes distinctes |
| 0230 | Rotation Windows et PostgreSQL | La rotation s'étend par connecteur. Elle est vérifiée par reconnexion avec le nouveau secret avant activation de la version ; un échec garde l'ancienne version et alerte |
| 0231 | Proxy Kubernetes | **Nouveau service** `services/proxy/kubernetes-proxy`, ou extension d'un proxy existant : le choix revient au propriétaire (section 4). Impersonation forcée, retrait des en-têtes d'identité du client, flux exec enregistrés |
| 0232 | Proxy HTTP(S) | **Nouveau service** : même question. Hôte lié par cible, isolation de même origine, aucune destination venue du client |

## 4. Décisions qui reviennent au propriétaire

Selon AGENTS.md (« Quand demander »), ces points sont irréversibles ou coûteux, et ambigus. Ils sont exposés ici et ne seront pas tranchés sans réponse.

| Décision | Options | Proposition (renversable) |
|---|---|---|
| Ajouter des microservices (Kubernetes, HTTP) | nouveau service par protocole ; un proxy « applicatif » commun ; extension du proxy BD | un service par protocole, comme `ssh-proxy` et `rdp-vnc-proxy` : isolement des identités mTLS et des surfaces d'attaque |
| Dépendance nouvelle pour F11 | `mvdan.cc/sh` (BSD-3) ; analyseur maison minimal | `mvdan.cc/sh`, analyseur éprouvé et fuzzé ; licence compatible |
| Accepter les ADR proposés réutilisés | 0126, 0128, 0140, 0206, 0211, 0212, 0213, 0195 | accepter d'abord 0212 et 0195 (P0), puis 0211 et 0126 |
| Ordre P0 | celui de la [feuille de route](../roadmap/feature-integration-roadmap.md) | F01, F02, F05 en premier (sécurité), puis F08 et F10 (fin du simulé) |
| Agents IA (MCP) et OT/IACS | dans ou hors du périmètre | hors du périmètre tant qu'aucun client ne le demande (P3) |

## 5. Ce qui ne change pas

- Aucun contrat public n'est rompu : toutes les routes proposées sont additives sous `/api/v1`.
- Aucune migration existante n'est modifiée ; les changements de schéma sont de nouvelles migrations, idempotentes.
- Aucun invariant n'est affaibli. ADR-0217, 0218, 0219, 0220 et 0222 en renforcent quatre.
- Le transport reste HTTP/JSON sur mTLS ; aucune nouvelle exception gRPC.
