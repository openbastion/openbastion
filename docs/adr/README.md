# Architecture Decision Records

Les décisions structurantes d'OpenBastion, une par fichier. Un ADR `Accepté` ne se réécrit pas : il se remplace par un nouvel ADR (« Remplacé par ADR-NNNN »).

## Format retenu

Chaque ADR suit un gabarit léger (inspiré de Michael Nygard / MADR) : **Contexte, Décision, Conséquences, Alternatives envisagées**. Statuts possibles : `Proposé`, `Accepté`, `Déprécié`, `Remplacé par ADR-NNNN`. Chaque ADR est un fichier `NNNN-titre-kebab-case.md` de ce dossier ; un nouvel ADR part de [`template.md`](template.md), prend le numéro suivant et ajoute sa ligne aux **deux** index ci-dessous : dans sa catégorie, à sa place dans l'ordre de mise en œuvre, et à la fin de l'index numérique. Le compteur de sa catégorie, dans le tableau ci-dessous, se recompte. `make adr-index-check` (`scripts/check-adr-index.py`) refuse tout écart entre ces index et les fichiers : un ADR absent ou rangé deux fois, un compteur faux, un ordre qui ne va pas de 1 à n, un index numérique non trié ou dont la catégorie diffère de la section ; la CI le lance.

## Index par catégorie

Les ADR sont regroupés par domaine. Dans chaque domaine, ils sont rangés dans l'**ordre logique de mise en œuvre** : un ADR suppose ceux qui le précèdent dans sa catégorie. Les numéros ne changent pas, puisqu'ils sont cités partout ; seul l'ordre de lecture est donné ici. L'index numérique, plus bas, reste la référence pour retrouver un numéro.

| # | Catégorie | ADR |
|---|---|---|
| 1 | [Fondations du code](#1-fondations-du-code) | 7 |
| 2 | [Communication entre services](#2-communication-entre-services) | 5 |
| 3 | [Invariants de sécurité transverses](#3-invariants-de-sécurité-transverses) | 10 |
| 4 | [Identité et authentification](#4-identité-et-authentification) | 23 |
| 5 | [Coffre, secrets et confiance dans les cibles](#5-coffre-secrets-et-confiance-dans-les-cibles) | 16 |
| 6 | [Sessions : cycle de vie et contrôle](#6-sessions--cycle-de-vie-et-contrôle) | 16 |
| 7 | [Break-glass](#7-break-glass) | 6 |
| 8 | [Proxy SSH](#8-proxy-ssh) | 13 |
| 9 | [Proxy écran RDP et VNC](#9-proxy-écran-rdp-et-vnc) | 41 |
| 10 | [Proxy base de données](#10-proxy-base-de-données) | 4 |
| 11 | [Chaîne d'audit](#11-chaîne-daudit) | 16 |
| 12 | [Lectures auditées](#12-lectures-auditées) | 7 |
| 13 | [Enregistrement et relecture](#13-enregistrement-et-relecture) | 15 |
| 14 | [Interfaces et notifications](#14-interfaces-et-notifications) | 19 |
| 15 | [Déploiement, CI et chaîne d'approvisionnement](#15-déploiement-ci-et-chaîne-dapprovisionnement) | 16 |
| 16 | [Agents distribués](#16-agents-distribués) | 11 |
| 17 | [Posture de sécurité](#17-posture-de-sécurité) | 3 |
| 18 | [Alignement UI, contrats et roadmap](#18-alignement-ui-contrats-et-roadmap) | 22 |
| 19 | [Gouvernance et workflows](#19-gouvernance-et-workflows) | 1 |
| 20 | [Proxy Kubernetes](#20-proxy-kubernetes) | 1 |

### 1. Fondations du code

Langage, organisation du dépôt, accès aux données, schéma, binaires et versions.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0004](0004-go-comme-langage-unique-des-microservices-backend.md) | Go comme langage unique des microservices backend | Accepté |
| 2 | [ADR-0002](0002-organisation-en-monorepo-multi-module-go.md) | Organisation en monorepo multi-module Go | Accepté |
| 3 | [ADR-0029](0029-l-acces-aux-donnees-reste-en-database-sql-et-sql-ecrit-a-la.md) | L'accès aux données reste en `database/sql` et SQL écrit à la main ; pas d'ORM | Accepté |
| 4 | [ADR-0030](0030-des-migrations-de-schema-versionnees-appliquees-une-fois.md) | Des migrations de schéma versionnées, appliquées une fois, sous verrou, et dont le texte appliqué ne change plus | Accepté |
| 5 | [ADR-0135](0135-borner-les-pools-postgresql-par-service-dans-un-budget-de-deploiement.md) | Borner les pools PostgreSQL par service dans un budget de déploiement | Accepté |
| 6 | [ADR-0072](0072-la-cli-cobra-et-une-version-homogene-pour-chaque-binaire.md) | Les exécutables OpenBastion adoptent Cobra et exposent une version de build homogène | Accepté |
| 7 | [ADR-0063](0063-le-projet-suit-semantic-versioning-version-dans-un-fichier-estampillee-a-la-construction.md) | Le projet suit Semantic Versioning : un fichier `VERSION`, estampillé dans chaque binaire, vérifié par la CI, et un tag `vX.Y.Z` pour chaque release | Accepté |

### 2. Communication entre services

Comment les services se parlent et s'identifient.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0001](0001-double-bus-nats-temps-reel-kafka-streaming-durable.md) | Double bus NATS (temps réel) + Kafka (streaming durable) | Accepté |
| 2 | [ADR-0010](0010-mtls-interne-l-identite-de-l-appelant-vient-du-certificat-et.md) | mTLS interne : l'identité de l'appelant vient du certificat, et chaque route a sa liste d'appelants | Accepté |
| 3 | [ADR-0050](0050-le-transport-interne-reste-http-json-sous-mtls.md) | Le transport entre services reste HTTP/JSON sous mTLS, avec les noms des messages de `proto/`, et un test empêche les deux de diverger | Accepté |
| 4 | [ADR-0190](0190-un-service-se-sonde-par-son-propre-binaire-sous-son-identite-sans-port-de-sante-en-clair.md) | Un service se sonde par son propre binaire, sous son identité ; aucun port de santé sans mTLS | Accepté |
| 5 | [ADR-0235](0235-les-services-d-une-meme-machine-se-parlent-par-sockets-unix-sous-mtls.md) | Sur une même machine, les services se parlent par sockets Unix sous mTLS ; le port TCP se demande par son nom | Accepté |

### 3. Invariants de sécurité transverses

Les règles que tout le reste respecte : secrets, enregistrement, refus.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0003](0003-les-secrets-ne-traversent-jamais-le-control-plane.md) | Les secrets ne traversent jamais le control plane | Accepté |
| 2 | [ADR-0008](0008-enregistrer-ou-refuser-une-session-qui-ne-peut-pas-etre.md) | Enregistrer ou refuser : une session qui ne peut pas être enregistrée n'a pas lieu | Accepté |
| 3 | [ADR-0042](0042-un-refus-dit-son-motif-a-l-operateur-par-un-code-stable-et.md) | Un refus dit son motif à l'opérateur par un code stable, et une panne ne dit jamais sa cause | Accepté |
| 4 | [ADR-0043](0043-aucune-route-publique-ne-rend-le-texte-d-une-erreur-interne.md) | Aucune route publique ne rend le texte d'une erreur interne ; une session ne se crée que sur un compte qui existe et dont la clé est épinglée | Accepté |
| 5 | [ADR-0114](0114-les-politiques-authorization-portent-sur-la-ressource-et-l-action.md) | Les politiques Authorization portent sur la ressource et l’action | Accepté |
| 6 | [ADR-0115](0115-reduire-la-vie-des-secrets-en-memoire-et-interdire-les-core-dumps.md) | Réduire la durée de vie des secrets en mémoire et interdire les core dumps | Accepté |
| 7 | [ADR-0225](0225-une-decision-s-explique-et-une-politique-s-essaie-avant-d-etre-creee.md) | Une décision d'accès s'explique, et une politique s'essaie avant d'être créée | Accepté, mis en œuvre |
| 8 | [ADR-0231](0231-une-politique-se-retire-et-retirer-un-refus-demande-un-second-facteur.md) | Une politique se retire par l'API et l'écran ; retirer un refus demande un second facteur | Accepté, mis en œuvre |
| 9 | [ADR-0232](0232-creer-une-politique-qui-donne-un-acces-demande-un-second-facteur.md) | Créer une politique qui donne un accès demande un second facteur | Accepté, mis en œuvre |
| 10 | [ADR-0236](0236-une-politique-qui-donne-un-acces-peut-porter-des-conditions.md) | Une politique qui donne un accès peut porter des conditions : horaire, réseau, second facteur | Accepté, mis en œuvre |

### 4. Identité et authentification

Qui se connecte, par quel fournisseur, avec quel second facteur ; l'audit des connexions.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0007](0007-keycloak-comme-idp-de-plateforme-federation-externe-en.md) | Keycloak comme IdP de plateforme, fédération externe en complément | Accepté |
| 2 | [ADR-0035](0035-le-connecteur-oidc-un-code-d-autorisation-avec-pkce-un-jeton.md) | Le connecteur OIDC : un code d'autorisation avec PKCE, un jeton d'identité vérifié champ par champ, des rôles tirés d'une table de groupes déclarée | Accepté |
| 3 | [ADR-0076](0076-plusieurs-fournisseurs-d-identite-chaque-compte-lie-au-sien.md) | Plusieurs fournisseurs d'identité à la fois, chaque compte lié au sien | Accepté |
| 4 | [ADR-0078](0078-chaque-fournisseur-oidc-garde-son-emetteur-un-changement-se-declare.md) | Chaque fournisseur OIDC garde son émetteur ; un changement se déclare | Accepté |
| 5 | [ADR-0079](0079-entra-id-est-un-profil-oidc-lie-a-un-tenant-declare.md) | Entra ID est un profil OIDC lié à un tenant déclaré | Accepté |
| 6 | [ADR-0061](0061-connexion-par-annuaire-ldap-et-active-directory.md) | Un utilisateur d'annuaire (LDAP ou Active Directory) se connecte avec son mot de passe d'annuaire ; seuls ses groupes déclarés lui donnent des rôles | Accepté |
| 7 | [ADR-0062](0062-un-second-facteur-totp-exige-par-role-enrole-par-un-code-d-administrateur.md) | Un second facteur TOTP est exigé pour les rôles déclarés ; on l'enrôle avec un code à usage unique qu'un administrateur a émis | Accepté |
| 8 | [ADR-0065](0065-webauthn-second-facteur-qui-resiste-a-l-hameconnage-exige-pour-les-roles-stricts.md) | WebAuthn est un second facteur à côté de TOTP ; pour les rôles déclarés stricts, il est le seul qui compte, parce qu'il résiste à l'hameçonnage | Accepté |
| 9 | [ADR-0066](0066-une-cle-de-secours-s-ajoute-avec-la-cle-actuelle-et-un-code-d-administrateur.md) | Une clé de secours s'ajoute avec la signature de la clé actuelle et un code d'administrateur ; un administrateur révoque une seule clé | Accepté |
| 10 | [ADR-0064](0064-les-connexions-et-les-gestes-d-administration-du-second-facteur-sont-ecrits-a-l-audit.md) | Les connexions et les gestes d'administration du second facteur sont écrits à l'audit ; un jeton n'est émis qu'une fois sa connexion écrite | Accepté |
| 11 | [ADR-0175](0175-chaque-cle-et-chaque-appareil-de-confiance-porte-un-nom-que-son-titulaire-lit.md) | Chaque clé et chaque appareil de confiance porte un nom ; son titulaire liste ses moyens de connexion | Accepté |
| 12 | [ADR-0176](0176-une-passkey-verifiee-par-l-utilisateur-connecte-sans-mot-de-passe.md) | Une passkey, vérifiée par son utilisateur, connecte sans mot de passe ; elle compte comme deux facteurs qui résistent à l'hameçonnage | Accepté |
| 13 | [ADR-0177](0177-des-codes-de-recuperation-a-usage-unique-remplacent-le-second-facteur-hors-roles-stricts.md) | Des codes de récupération à usage unique remplacent le second facteur, jamais pour un rôle strict | Accepté |
| 14 | [ADR-0178](0178-faire-confiance-a-un-appareil-dispense-du-second-facteur-pour-une-duree-bornee.md) | « Faire confiance à cet appareil » dispense du second facteur, sur cet appareil, pour une durée bornée, jamais pour un rôle strict | Accepté |
| 15 | [ADR-0179](0179-une-connexion-s-approuve-depuis-une-session-ouverte-en-recopiant-un-nombre.md) | Une connexion s'approuve depuis une session déjà ouverte du même compte, en recopiant le nombre affiché ; la notification reste dans l'application | Accepté |
| 16 | [ADR-0180](0180-un-domaine-declare-oriente-l-identifiant-vers-son-fournisseur-oidc.md) | Un domaine déclaré oriente l'identifiant vers son fournisseur OIDC ; la réponse ne dépend que de la configuration | Accepté |
| 17 | [ADR-0181](0181-le-serveur-verrouille-un-identifiant-apres-trop-d-echecs-le-client-affiche-la-duree.md) | Le serveur verrouille un identifiant après trop d'échecs ; le client n'en affiche que la durée | Accepté |
| 18 | [ADR-0186](0186-les-refus-d-une-connexion-federee-sont-ecrits-a-l-audit.md) | Les refus d'une connexion fédérée sont écrits à l'audit, sous un nom que l'attaquant ne choisit pas | Accepté |
| 19 | [ADR-0200](0200-l-enrolement-webauthn-se-fait-en-quatre-etapes.md) | L'enrôlement WebAuthn se fait en quatre étapes, avec le contrat existant | Accepté |
| 20 | [ADR-0229](0229-un-utilisateur-se-desactive-et-ses-roles-se-reverifient-tant-que-son-jeton-vit.md) | Un utilisateur se crée, change de rôles et se désactive par l'API publique ; un compte désactivé n'entre plus, et ses rôles se revérifient tant que son jeton vit | Accepté, mis en œuvre |
| 21 | [ADR-0243](0243-une-connexion-saml-commence-ici-et-seule-l-assertion-signee-dit-qui-se-connecte.md) | Une connexion SAML commence chez OpenBastion, et seule l'assertion signée dit qui se connecte | Accepté |
| 22 | [ADR-0244](0244-un-fournisseur-pousse-les-departs-par-scim-et-ne-donne-jamais-un-acces.md) | Un fournisseur pousse les départs par SCIM, et ne donne jamais un accès | Accepté |
| 23 | [ADR-0252](0252-un-fournisseur-scim-qui-n-appelle-plus-se-dit-et-un-silence-n-est-pas-toujours-une-panne.md) | Un fournisseur SCIM qui n'appelle plus se dit, et un silence n'est pas toujours une panne | Accepté |

### 5. Coffre, secrets et confiance dans les cibles

Où vivent les secrets, comment la cible est reconnue, comment les secrets tournent et sont scellés.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0005](0005-separation-password-vault-secrets-manager.md) | Séparation Password Vault / Secrets Manager | Accepté |
| 2 | [ADR-0039](0039-la-cle-d-hote-de-chaque-cible-est-epinglee-au-vault-et.md) | La clé d'hôte de chaque cible est épinglée au Vault, et livrée au proxy avec le secret | Accepté |
| 3 | [ADR-0048](0048-une-cible-peut-etre-reconnue-par-une-autorite-de-certificats-ssh.md) | Une cible peut être reconnue par une autorité de certificats SSH épinglée au compte, à la place de sa clé | Accepté |
| 4 | [ADR-0054](0054-une-cle-d-hote-certifiee-peut-etre-revoquee.md) | Une clé d'hôte certifiée peut être révoquée au compte, comme dans `known_hosts`, et ne reçoit plus rien même avec un certificat valable | Accepté |
| 5 | [ADR-0037](0037-la-rotation-d-un-secret-atteint-la-cible-un-compte-de.md) | La rotation d'un secret atteint la cible : un compte de réconciliation, une version en attente, une vérification avant de la rendre courante | Accepté |
| 6 | [ADR-0040](0040-les-rotations-planifiees-sont-executees-un-intervalle-par.md) | Les rotations planifiées sont exécutées : un intervalle par compte, un balayage du Vault, une prise par compare-échange | Accepté |
| 7 | [ADR-0041](0041-une-rotation-planifiee-qui-echoue-se-voit-echecs-comptes.md) | Une rotation planifiée qui échoue se voit : échecs comptés, alerte à l'audit ; et elle peut être tenue dans une fenêtre horaire | Accepté |
| 8 | [ADR-0044](0044-une-rotation-apres-usage-est-une-dette-enregistree-reglee.md) | Une rotation après usage est une dette enregistrée, réglée jusqu'au bout : le Broker la remet, le Vault la paie | Accepté |
| 9 | [ADR-0049](0049-les-cles-de-chiffrement-gardees-par-transit.md) | Les clés de chiffrement du Vault et du Command Recorder sont gardées par le moteur Transit d'OpenBao, et les anciennes lignes restent lisibles | Accepté |
| 10 | [ADR-0053](0053-le-jeton-transit-se-renouvelle-de-lui-meme.md) | Le jeton Transit se renouvelle de lui-même, à mi-vie, et le dit quand il ne le peut pas | Accepté |
| 11 | [ADR-0056](0056-un-jeton-transit-remplace-sur-disque-est-pris-sans-redemarrer.md) | Un jeton Transit remplacé sur disque est pris sans redémarrer, après avoir été vérifié auprès de Transit | Accepté |
| 12 | [ADR-0058](0058-le-vault-et-le-recorder-se-connectent-a-transit-par-approle.md) | Le Vault et le Recorder peuvent se connecter à Transit par AppRole, et reprennent un jeton neuf quand le leur atteint sa fin | Accepté |
| 13 | [ADR-0055](0055-ce-que-la-cle-locale-protege-encore-est-rescelle-sous-transit.md) | Ce que la clé locale protège encore est rescellé sous la clé courante, en tâche de fond, jusqu'à ce que la clé locale puisse partir | Accepté |
| 14 | [ADR-0222](0222-toute-connexion-vers-une-cible-passe-par-une-garde-d-adresse-commune.md) | Toute connexion vers une cible passe par une garde d'adresse commune, appliquée après la résolution | Accepté, mis en œuvre |
| 15 | [ADR-0226](0226-une-session-ssh-s-ouvre-avec-un-certificat-ephemere-propre-au-compte.md) | Une session SSH peut s'ouvrir avec un certificat éphémère, propre au compte, à la place d'un mot de passe | Accepté |
| 16 | [ADR-0242](0242-une-cible-se-declare-dans-kubernetes-et-un-administrateur-l-adopte.md) | Une cible se déclare dans Kubernetes, et n'ouvre aucun accès tant qu'un administrateur ne l'a pas adoptée | Accepté |

### 6. Sessions : cycle de vie et contrôle

Créer, approuver, borner, lire, terminer une session ; limiter les demandes.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0067](0067-une-session-vers-un-compte-qui-l-exige-attend-l-approbation-d-une-autre-personne-avec-un-ticket.md) | Une session vers un compte qui l'exige attend l'approbation d'une autre personne, et porte un ticket au format déclaré | Accepté |
| 2 | [ADR-0014](0014-une-limitation-de-debit-par-identite-sur-les-demandes-de.md) | Une limitation de débit par identité sur les demandes de session, au Gateway — et un limiteur dont les unités et la mémoire sont justes | Accepté |
| 3 | [ADR-0015](0015-qui-est-le-client-derriere-l-arete-une-confiance-a-x.md) | Qui est « le client » derrière l'arête : une confiance à `X-Forwarded-For` limitée aux proxys déclarés, et des limites par adresse réglables | Accepté |
| 4 | [ADR-0016](0016-un-budget-par-identite-sur-les-actions-de-session-qui.md) | Un budget par identité sur les actions de session qui écrivent à chaque appel (`approve`, `reject`, `connect`) — et pas sur ce qui n'écrit qu'une fois ou rien | Accepté |
| 5 | [ADR-0017](0017-mettre-fin-a-une-session-son-demandeur-ou-une-autorite.md) | Mettre fin à une session : son demandeur ou une autorité déclarée, et au nom de celui qui le demande | Accepté |
| 6 | [ADR-0018](0018-rendre-la-terminaison-reelle-cote-proxy-le-broker-fait.md) | Rendre la terminaison réelle côté proxy : le Broker fait couper les connexions et jeter les tickets avant de marquer la session terminée | Accepté |
| 7 | [ADR-0034](0034-une-session-ou-une-demande-arrivee-a-echeance-est-marquee.md) | Une session ou une demande arrivée à échéance est marquée expirée, une fois, et l'expiration est écrite dans la trace | Accepté |
| 8 | [ADR-0019](0019-qui-peut-lire-une-session-son-demandeur-celui-qui-l-a.md) | Qui peut lire une session : son demandeur, celui qui l'a décidée, ou le titulaire d'une politique `session-read` — et une lecture n'écrit rien | Accepté (règle 6 amendée par ADR-0020) |
| 9 | [ADR-0116](0116-attester-les-metadonnees-de-session-hors-de-postgresql.md) | Attester les métadonnées de session hors de PostgreSQL | Accepté |
| 10 | [ADR-0117](0117-les-alertes-de-session-sont-durables-autorisees-et-acquittees-dans-la-chaine.md) | Les alertes de session sont durables, autorisées et acquittées dans la chaîne d’audit | Accepté |
| 11 | [ADR-0205](0205-une-session-s-observe-en-lecture-seule-par-le-proxy.md) | Une session s'observe en lecture seule, par le proxy, avec audit avant la première image | Accepté |
| 12 | [ADR-0206](0206-la-prise-en-main-d-une-session-est-explicite-visible-et-bornee.md) | La prise en main d'une session est explicite, visible, attribuée et bornée | Accepté |
| 13 | [ADR-0207](0207-une-session-ouverte-par-un-administrateur-pour-un-tiers-garde-les-deux-identites.md) | Une session ouverte par un administrateur pour un tiers garde les deux identités | Accepté, mis en œuvre |
| 14 | [ADR-0223](0223-une-session-ouverte-est-reevaluee-et-coupee-quand-son-droit-disparait.md) | Une session ouverte est réévaluée, et coupée quand le droit qui l'a ouverte disparaît | Accepté, mis en œuvre |
| 15 | [ADR-0224](0224-plusieurs-sessions-actives-se-terminent-en-un-geste-avec-un-motif.md) | Plusieurs sessions actives se terminent en un geste, avec un motif et un résultat par session | Accepté, mis en œuvre |
| 16 | [ADR-0234](0234-une-session-changee-pendant-une-panne-de-l-audit-se-repare-par-ses-revisions-signees.md) | Une session changée pendant une panne de l'Audit se répare par ses révisions signées | Accepté, mis en œuvre |

### 7. Break-glass

La dérogation d'urgence à « enregistrer ou refuser », bornée et validée.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0009](0009-break-glass-une-derogation-d-urgence-bornee-et-auditee-a.md) | Break-glass : une dérogation d'urgence, bornée et auditée, à « enregistrer ou refuser » | Accepté |
| 2 | [ADR-0011](0011-break-glass-double-validation-une-demande-en-attente.md) | Break-glass : double validation — une demande en attente, approuvée par une autre personne | Accepté |
| 3 | [ADR-0012](0012-break-glass-l-approbateur-decouvre-les-demandes-en-attente.md) | Break-glass : l'approbateur découvre les demandes en attente (liste filtrée par son droit) et en est prévenu (webhook, au mieux) | Accepté |
| 4 | [ADR-0013](0013-break-glass-un-plafond-de-demandes-en-attente-par-demandeur.md) | Break-glass : un plafond de demandes en attente par demandeur (atomique) et un message de notification signé (HMAC) | Accepté |
| 5 | [ADR-0191](0191-un-allow-n-accorde-le-break-glass-que-s-il-le-nomme.md) | Un `allow` n'accorde le break-glass que s'il le nomme | Accepté |
| 6 | [ADR-0193](0193-un-break-glass-accorde-doit-une-revue-faite-par-une-troisieme-personne.md) | Un break-glass accordé doit une revue, faite par une troisième personne | Accepté |

### 8. Proxy SSH

Le pipeline proxy partagé, les transferts, la mise à l'échelle et la bibliothèque SSH.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0006](0006-pipeline-proxy-partage-factorise-en-bibliotheque-interne.md) | Pipeline proxy partagé factorisé en bibliothèque interne | Accepté |
| 2 | [ADR-0038](0038-sftp-et-scp-a-travers-le-proxy-chaque-transfert-est.md) | SFTP et SCP à travers le proxy : chaque transfert est enregistré, avant d'être transmis | Accepté |
| 3 | [ADR-0046](0046-plusieurs-instances-du-proxy-ssh-le-broker-les-connait-toutes.md) | Plusieurs instances du proxy SSH : le Broker les connaît toutes, émet un ticket chez l'une, et fait révoquer chez toutes | Accepté |
| 4 | [ADR-0083](0083-bibliotheque-ssh-openbastion-avec-politiques-capture-et-audit.md) | La bibliothèque SSH OpenBastion intègre politiques, capture et audit au cycle protocolaire | Proposé |
| 5 | [ADR-0082](0082-rsync-distant-passe-par-le-proxy-ssh-sans-shell-arbitraire.md) | rsync distant passe par le proxy SSH, sans shell arbitraire | Accepté |
| 6 | [ADR-0134](0134-client-ssh-standard-et-mfa-lie-a-la-session.md) | Le client SSH standard ouvre une session à ticket ; le step-up MFA reste lié à l’action dans l’Admin UI | Accepté |
| 7 | [ADR-0172](0172-le-proxy-ssh-borne-le-debit-de-chaque-session.md) | Le proxy SSH borne le débit de chaque session, dans chaque sens, si l'installation le demande | Accepté |
| 8 | [ADR-0201](0201-le-terminal-web-ssh-passe-par-la-gateway.md) | Le terminal web SSH passe par la Gateway et le proxy SSH, avec le même enregistrement | Accepté |
| 9 | [ADR-0215](0215-le-registre-des-rattachements-ssh-web-est-partage-et-les-revocations-sont-diffusees.md) | Le registre des rattachements SSH Web est partagé et les révocations sont diffusées entre réplicas Gateway | Accepté |
| 10 | [ADR-0202](0202-l-explorateur-sftp-du-navigateur-passe-par-le-proxy-et-s-audite.md) | L'explorateur SFTP du navigateur passe par le proxy SSH, et chaque fichier s'enregistre | Accepté |
| 11 | [ADR-0203](0203-les-snippets-sont-gardes-cote-serveur-et-ne-s-executent-jamais-seuls.md) | Les snippets sont gardés côté serveur et ne s'exécutent jamais seuls | Accepté |
| 12 | [ADR-0204](0204-les-tunnels-ssh-locaux-sont-bornes-par-une-politique-de-compte.md) | Un tunnel SSH ne s'ouvre que par politique de compte, et le bastion reste le seul saut | Accepté |
| 13 | [ADR-0228](0228-les-politiques-de-commande-ssh-sont-un-garde-fou-applique-par-le-proxy.md) | Les politiques de commande SSH sont un garde-fou appliqué par le proxy ; une ligne qu'il ne sait pas lire est refusée | Accepté, mis en œuvre : (a), (b), (c1), (c2) et (c3) |

### 9. Proxy écran RDP et VNC

Terminer la cible graphique, servir un flux acquitté, ouvrir RDP, puis l'étendre.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0069](0069-le-proxy-rdp-verifie-la-cible-et-refuse-les-sessions-non-enregistrees.md) | Le proxy RDP vérifie la cible et refuse les sessions non enregistrées | Accepté |
| 2 | [ADR-0071](0071-le-proxy-rdp-vnc-termine-la-cible-en-go-pur-et-sert-un-flux-ecran-acquitte.md) | Le proxy RDP/VNC termine la cible en Go pur et sert un flux écran acquitté | Accepté, mis en œuvre |
| 3 | [ADR-0086](0086-le-client-rdp-decode-15-et-16-bpp-pour-les-cibles-windows-par-defaut.md) | Le client RDP décode 15 et 16 bpp, pour les cibles Windows laissées par défaut | Accepté, mis en œuvre |
| 4 | [ADR-0088](0088-rdp-ouvert-aux-operateurs-par-la-route-ecran-derriere-un-interrupteur.md) | RDP est ouvert aux opérateurs par la route écran de VNC, derrière un interrupteur éteint par défaut | Accepté, mis en œuvre (allumé par défaut le 13 novembre 2026) |
| 5 | [ADR-0089](0089-le-texte-rdp-reste-rendu-par-bitmaps-sans-cache-de-glyphes.md) | Le texte RDP reste rendu par bitmaps : le cache de glyphes n'est pas implémenté tant qu'une mesure ne le demande pas | Accepté |
| 6 | [ADR-0091](0091-le-pointeur-est-dessine-dans-l-image-enregistree.md) | Le pointeur est dessiné dans l'image, celle que l'opérateur voit et que l'auditeur rejoue | Accepté |
| 7 | [ADR-0081](0081-veille-rdp-externe-et-integration-selective.md) | Veille RDP externe et intégration sélective des enseignements | Proposé |
| 8 | [ADR-0084](0084-bibliotheque-rdp-openbastion-moteur-protocolaire-instrumente.md) | La bibliothèque RDP OpenBastion sépare le moteur protocolaire des contrôles PAM | Proposé |
| 9 | [ADR-0085](0085-bibliotheque-vnc-openbastion-moteur-rfb-instrumente.md) | La bibliothèque VNC OpenBastion sépare RFB des contrôles PAM et de l'enregistrement | Proposé |
| 10 | [ADR-0087](0087-contrats-transverses-des-bibliotheques-protocolaires-ssh-rdp-vnc.md) | Les bibliothèques SSH, RDP et VNC partagent des contrats PAM sans partager leurs moteurs protocolaires | Proposé |
| 11 | [ADR-0090](0090-rdp-v002-glyphes-ordres-canaux-et-protocoles.md) | RDP en v0.0.2 : glyphes, ordres graphiques, canaux virtuels et protocoles, par incréments prouvés | Proposé |
| 12 | [ADR-0141](0141-le-client-rdp-annonce-dstblt-apres-decoder-son-profil-complet.md) | Le client RDP annonce DstBlt seulement après décodage de son profil complet | Accepté |
| 13 | [ADR-0142](0142-cache-bitmap-rdp-v2-v3-et-ordres-memblt.md) | Le cache bitmap RDP v2/v3 n'est annoncé qu'avec MemBlt et Mem3Blt bornés | Accepté |
| 14 | [ADR-0143](0143-cache-de-pinceaux-rdp-et-brosses-motif-bornees.md) | Le cache de pinceaux RDP reste borné par session et n'est annoncé qu'avec ses consommateurs | Accepté |
| 15 | [ADR-0144](0144-activation-du-profil-patblt-et-opaquerect-rdp.md) | PatBlt et OpaqueRect partagent l’index de négociation 1, annoncé uniquement en 32 bpp | Accepté |
| 16 | [ADR-0145](0145-negociation-de-multiopaquerect-rdp.md) | MultiOpaqueRect est négocié indépendamment, uniquement en 32 bpp | Proposé |
| 17 | [ADR-0095](0095-le-proxy-rdp-ouvre-les-canaux-virtuels-d-une-liste-fermee-en-commencant-par-le-redimensionnement.md) | Le proxy RDP ouvre les canaux virtuels d'une liste fermée, en commençant par le redimensionnement | Accepté |
| 18 | [ADR-0096](0096-le-presse-papiers-rdp-texte-par-sens-enregistre-et-audite.md) | Le presse-papiers RDP passe du texte, dans chaque sens selon une politique, enregistré et audité | Accepté |
| 19 | [ADR-0097](0097-un-secret-du-vault-est-saisi-dans-la-session-par-le-proxy-jamais-par-le-presse-papiers.md) | Un secret est saisi dans la session par le proxy, pour tous les protocoles, sans passer par le presse-papiers ni par l'enregistrement | Accepté |
| 20 | [ADR-0099](0099-la-licence-rds-complete-est-geree-sans-consommer-une-cal-par-connexion.md) | Le client RDP gère la licence RDS complète, sans consommer une licence d'accès par connexion | Accepté |
| 21 | [ADR-0100](0100-credssp-accepte-kerberos-a-cote-de-ntlmv2-pour-les-domaines-sans-ntlm.md) | CredSSP accepte Kerberos à côté de NTLMv2, pour les domaines qui ferment NTLM | Accepté |
| 22 | [ADR-0101](0101-le-proxy-rdp-annonce-le-pipeline-graphique-avec-des-codecs-sans-perte.md) | Le proxy RDP annonce le pipeline graphique (RDPGFX) avec des codecs sans perte seulement | Accepté |
| 23 | [ADR-0133](0133-le-mot-de-passe-de-l-operateur-traverse-la-gateway-chiffre-pour-le-proxy.md) | Le mot de passe de l'opérateur traverse la Gateway chiffré pour le proxy | Accepté |
| 24 | [ADR-0146](0146-ordres-polygone-ellipse-avec-brosse-cachee-rdp.md) | PolygonCB et EllipseCB consomment une brosse couleur mise en cache, avec deux négociations indépendantes | Proposé |
| 25 | [ADR-0147](0147-brosses-monochromes-pour-polygoncb-et-ellipsecb-rdp.md) | PolygonCB et EllipseCB développent les brosses monochromes en utilisant ForeColor et BackColor | Proposé |
| 26 | [ADR-0148](0148-coordonnees-delta-pour-polygoncb-et-ellipsecb-rdp.md) | PolygonCB et EllipseCB utilisent des coordonnées delta bornées | Accepté |
| 27 | [ADR-0149](0149-fast-path-input-clavier-souris-rdp.md) | Le client RDP envoie les entrées clavier et souris en Fast-Path | Accepté |
| 28 | [ADR-0150](0150-fast-path-souris-etendue-rdp.md) | La souris étendue Fast-Path RDP prend en charge les boutons latéraux | Accepté |
| 29 | [ADR-0151](0151-souris-relative-mouserel-rdp.md) | La souris relative RDP utilise MOUSEREL sans conversion absolue | Accepté |
| 30 | [ADR-0152](0152-clipping-des-ordres-graphiques-rdp.md) | Le clipping des ordres graphiques RDP est partagé et borné | Accepté |
| 31 | [ADR-0153](0153-clipping-patblt-opaquerect-rdp.md) | PatBlt et OpaqueRect respectent les bornes de clipping RDP | Accepté |
| 32 | [ADR-0154](0154-clipping-multiopaquerect-rdp.md) | MultiOpaqueRect respecte les bornes de clipping RDP | Accepté |
| 33 | [ADR-0155](0155-clipping-multipatblt-rdp.md) | MultiPatBlt respecte les bornes de clipping RDP | Accepté |
| 34 | [ADR-0156](0156-clipping-multiscrblt-rdp.md) | MultiScrBlt respecte les bornes de clipping RDP | Accepté |
| 35 | [ADR-0157](0157-clipping-multidstblt-rdp.md) | MultiDstBlt respecte les bornes de clipping RDP | Accepté |
| 36 | [ADR-0158](0158-clipping-polygonsc-ellipsesc-rdp.md) | PolygonSC et EllipseSC respectent les bornes de clipping RDP | Accepté |
| 37 | [ADR-0159](0159-clipping-lineto-polyline-rdp.md) | LineTo et Polyline respectent les bornes de clipping RDP | Accepté |
| 38 | [ADR-0208](0208-la-latence-de-l-ecran-se-mesure-par-un-message-du-protocole.md) | La latence de l'écran se mesure par un message du protocole, du navigateur au proxy | Proposé |
| 39 | [ADR-0209](0209-chaque-redirection-rdp-est-fermee-par-defaut-et-s-ouvre-par-son-propre-adr.md) | Chaque redirection RDP est fermée par défaut et s'ouvre par son propre ADR | Proposé |
| 40 | [ADR-0210](0210-le-multi-ecran-rdp-porte-une-disposition-de-moniteurs-bornee.md) | Le multi-écran RDP porte une disposition de moniteurs bornée, dans un seul enregistrement | Proposé |
| 41 | [ADR-0233](0233-une-connexion-rdp-ne-se-ferme-qu-une-fois-la-session-windows-ouverte.md) | Une connexion RDP que l'opérateur quitte ne se ferme qu'une fois la session Windows ouverte | Accepté, mis en œuvre |

### 10. Proxy base de données

Terminer le protocole SQL, séparer ticket opérateur et credential cible, et enregistrer les opérations sans exposer les paramètres sensibles.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0139](0139-le-proxy-postgresql-termine-deux-canaux-tls-et-n-expose-aucun-secret.md) | Le proxy PostgreSQL termine deux canaux TLS et n’expose aucun secret cible | Accepté |
| 2 | [ADR-0140](0140-contrats-de-session-et-denregistrement-des-operations-postgresql.md) | Les contrats PostgreSQL séparent l’établissement de session et l’acquittement des opérations | Remplacé par ADR-0237 |
| 3 | [ADR-0237](0237-une-base-de-donnees-s-interroge-depuis-la-console-et-le-proxy-parle-seul-a-la-cible.md) | Une base de données s'interroge depuis la console : le navigateur envoie une requête, et seul le Database Proxy parle à la cible | Accepté |
| 4 | [ADR-0240](0240-un-compte-de-base-de-donnees-peut-etre-cree-pour-une-session-puis-supprime.md) | Un compte de base de données peut être créé pour une session, puis supprimé | Accepté |

### 11. Chaîne d'audit

La trace : ce qu'elle accepte, comment elle est chaînée, ancrée, archivée, et ses alertes.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0025](0025-l-audit-service-ne-prend-dans-la-trace-que-ce-qu-un-emetteur.md) | L'Audit Service ne prend dans la trace que ce qu'un émetteur peut vouloir dire (forme et taille de chaque champ, corps borné) | Accepté |
| 2 | [ADR-0068](0068-les-details-d-un-evenement-d-audit-sont-bornes-et-proteges-par-le-hash.md) | Les détails d'un événement d'audit sont bornés et protégés par le hash | Accepté |
| 3 | [ADR-0026](0026-le-hash-d-un-evenement-d-audit-couvre-chaque-champ-comme-un.md) | Le hash d'un événement d'audit couvre chaque champ comme un champ : un format versionné, et l'ancien seulement pour vérifier | Accepté |
| 4 | [ADR-0027](0027-la-chaine-d-audit-est-a-cle-hmac-et-chaque-evenement-dit.md) | La chaîne d'audit est à clé (HMAC), et chaque événement dit quel service l'a écrit | Accepté |
| 5 | [ADR-0028](0028-la-tete-de-la-chaine-d-audit-est-ancree-hors-de-la-base-et.md) | La tête de la chaîne d'audit est ancrée hors de la base, et la chaîne se vérifie contre ses ancres | Accepté |
| 6 | [ADR-0031](0031-audit-events-n-est-pas-partitionne-tant-qu-une-retention-ne.md) | `audit_events` n'est pas partitionné tant qu'une rétention ne garde pas la chaîne vérifiable | Accepté |
| 7 | [ADR-0032](0032-archiver-la-chaine-d-audit-hors-de-la-base-sans-la-rendre.md) | Archiver la chaîne d'audit hors de la base sans la rendre invérifiable : un point de contrôle ancré | Accepté |
| 8 | [ADR-0045](0045-une-alerte-ecrite-a-l-audit-est-poussee-par-un-webhook-signe.md) | Une alerte écrite à l'audit est poussée par un webhook signé, et seulement si celui qui l'écrit a le droit de la dire | Accepté |
| 9 | [ADR-0057](0057-les-alertes-en-attente-survivent-a-un-redemarrage.md) | Avec une base, les alertes en attente d'un renvoi survivent à un redémarrage de l'Audit Service | Accepté |
| 10 | [ADR-0112](0112-rapprocher-les-injections-de-secrets-depuis-la-chaine-d-audit-sans-la-modifier.md) | Rapprocher les injections de secrets depuis la chaîne d’audit, sans la modifier | Accepté |
| 11 | [ADR-0113](0113-exposer-le-rapprochement-des-injections-a-l-admin-ui-sous-autorisation-explicite.md) | Exposer le rapprochement des injections à l’Admin UI sous autorisation explicite | Accepté |
| 12 | [ADR-0136](0136-provenance-des-evenements-par-identite-de-lappelant-mtls.md) | Attribuer l’émetteur d’un événement à l’appelant mTLS immédiat | Accepté |
| 13 | [ADR-0160](0160-le-premier-rapport-d-activite-privilegiee-est-calcule-sur-la-chaine-d-audit-verifiee.md) | Le premier rapport d'activité privilégiée est calculé sur la chaîne d'audit vérifiée | Accepté |
| 14 | [ADR-0192](0192-une-archive-d-audit-se-verifie-hors-ligne-avec-la-cle-le-fichier-d-ancres-et-rien-d-autre.md) | Une archive d'audit se vérifie hors ligne, avec la clé, le fichier d'ancres et rien d'autre | Accepté |
| 15 | [ADR-0230](0230-les-points-de-controle-et-les-archives-d-audit-sont-signes-et-copies-dans-un-stockage-verrouille.md) | Les points de contrôle et les archives d'audit sont signés par Transit et copiés dans un stockage verrouillé | Accepté |
| 16 | [ADR-0227](0227-le-journal-d-audit-s-exporte-vers-un-siem-dans-l-ordre-et-une-perte-s-y-voit.md) | Le journal d'audit s'exporte en continu vers un collecteur SIEM, dans l'ordre, et une perte s'y voit | Accepté, mis en œuvre |

### 12. Lectures auditées

Toute lecture servie (session, enregistrement, demandes) est écrite avant d'être servie ; les refus sont budgétés.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0020](0020-auditer-les-refus-de-lecture-d-une-session-au-nom-de-celui.md) | Auditer les refus de lecture d'une session, au nom de celui qui lit, dans la limite d'un budget par identité | Accepté (règle 2 amendée par ADR-0021) |
| 2 | [ADR-0021](0021-une-lecture-servie-a-un-titulaire-de-politique-s-enregistre.md) | Une lecture servie à un titulaire de politique s'enregistre avant d'être servie — et sans enregistrement, elle n'est pas servie | Accepté |
| 3 | [ADR-0022](0022-chaque-page-d-un-enregistrement-servie-s-enregistre-avant-d.md) | Chaque page d'un enregistrement du Command Recorder servie s'enregistre avant d'être servie, au nom de celui que le Gateway a vérifié — et sans enregistrement, elle n'est pas servie | Accepté (règle 6 amendée par ADR-0024) |
| 4 | [ADR-0023](0023-chaque-demande-servie-par-la-liste-des-demandes-en-attente-s.md) | Chaque demande servie par la liste des demandes en attente s'enregistre avant d'être servie — et sans enregistrement, la liste n'est pas servie | Accepté |
| 5 | [ADR-0024](0024-auditer-les-refus-de-lecture-d-un-enregistrement-dans-un.md) | Auditer les refus de lecture d'un enregistrement, dans un budget par identité — et un seul seau à jetons, partagé (`pkg/refusalbudget`) | Accepté |
| 6 | [ADR-0212](0212-le-journal-d-audit-se-lit-par-la-gateway.md) | Le journal d'audit se lit par la Gateway, vérifié, borné et lui-même audité | Accepté, mis en œuvre |
| 7 | [ADR-0249](0249-les-lectures-de-l-audit-ne-verifient-que-ce-qu-elles-servent.md) | Une lecture de l'audit ne vérifie plus toute la chaîne, seulement ce qu'elle sert | Accepté |

### 13. Enregistrement et relecture

Le stockage des sessions enregistrées, leur relecture et leur recherche.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0070](0070-le-video-recorder-acquitte-des-segments-chiffres-avant-de-les-servir.md) | Le Video Recorder acquitte des segments chiffrés avant de les servir | Accepté |
| 2 | [ADR-0092](0092-l-ecran-s-enregistre-en-images-partielles-ancrees-sur-des-images-cles.md) | L'écran s'enregistre en images partielles, ancrées sur des images clés | Accepté |
| 3 | [ADR-0093](0093-une-relecture-lit-plusieurs-segments-par-requete.md) | Une relecture lit plusieurs segments par requête | Accepté |
| 4 | [ADR-0111](0111-les-marqueurs-de-relecture-video-sont-des-evenements-lateraux.md) | Les marqueurs de relecture vidéo sont des événements latéraux, indépendants des images | Accepté |
| 5 | [ADR-0080](0080-la-recherche-plein-texte-dechiffre-a-la-volee-dans-une-fenetre-bornee.md) | La recherche plein texte déchiffre à la volée, dans une fenêtre bornée, sans index en clair | Accepté, mise en œuvre en cours |
| 6 | [ADR-0187](0187-seaweedfs-n-expose-que-s3-et-le-video-recorder-n-a-de-droits-que-sur-son-bucket.md) | SeaweedFS n'expose que S3 au réseau, et le Video Recorder n'a de droits que sur les objets de son bucket | Accepté |
| 7 | [ADR-0188](0188-postgresql-cree-lui-meme-le-role-du-video-recorder-sans-transmettre-le-mot-de-passe-superutilisateur.md) | PostgreSQL crée lui-même le rôle du Video Recorder ; le mot de passe superutilisateur ne quitte pas son conteneur | Accepté |
| 8 | [ADR-0218](0218-integrite-cryptographique-et-checkpoints-des-enregistrements.md) | L’intégrité cryptographique des enregistrements est vérifiée par checkpoints externes avant restitution | Accepté |
| 9 | [ADR-0219](0219-le-video-recorder-ecrit-dans-un-bucket-s3-verrouille-en-compliance.md) | Le Video Recorder écrit dans un bucket S3 verrouillé en mode Compliance | Accepté |
| 10 | [ADR-0220](0220-les-segments-video-sont-prepares-par-une-intention-durable-avant-ecriture-s3.md) | Les segments vidéo sont préparés par une intention durable avant écriture S3 | Accepté |
| 11 | [ADR-0221](0221-la-restauration-video-verifie-la-coherence-postgresql-et-des-versions-s3.md) | La restauration vidéo vérifie la cohérence PostgreSQL et des versions S3 | Accepté |
| 12 | [ADR-0245](0245-une-commande-attend-le-retour-de-l-audit-et-ne-s-enregistre-qu-une-fois.md) | Une commande attend le retour de l'audit au lieu de couper la session, et ne s'enregistre qu'une fois | Accepté |
| 13 | [ADR-0246](0246-un-transfert-de-fichiers-ssh-attend-le-retour-de-l-audit.md) | Un transfert de fichiers SSH attend le retour de l'audit au lieu de couper la session | Accepté |
| 14 | [ADR-0247](0247-l-explorateur-de-fichiers-du-portail-attend-le-retour-de-l-audit.md) | L'explorateur de fichiers du portail attend le retour de l'audit, et l'Audit Service reconnaît un événement renvoyé | Accepté |
| 15 | [ADR-0248](0248-l-enregistrement-ne-reverifie-plus-toute-la-chaine-d-audit-a-chaque-ligne.md) | L'enregistrement ne revérifie plus toute la chaîne d'audit à chaque ligne | Accepté |

### 14. Interfaces et notifications

Admin UI, portail utilisateur, système de conception, notifications vers les messageries.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0036](0036-l-admin-ui-react-vite-et-typescript-servie-par-la-gateway.md) | L'Admin UI : React, Vite et TypeScript, servie par la Gateway sous `/ui/`, de même origine que l'API, sous une CSP stricte | Accepté |
| 2 | [ADR-0073](0073-l-admin-ui-adopte-un-systeme-de-conception-et-une-experience-operateur-progressive.md) | L'Admin UI adopte un système de conception cohérent et une expérience opérateur progressive | Accepté, mise en œuvre en cours |
| 3 | [ADR-0075](0075-architecture-du-user-portal-et-socle-frontend-partage.md) | Architecture du User Portal et socle frontend partagé | Accepté |
| 4 | [ADR-0161](0161-le-self-service-d-un-operateur-repose-sur-deux-lectures-ses-comptes-utilisables-et-ses-sessions.md) | Le self-service d'un opérateur repose sur deux lectures : ses comptes utilisables et ses propres sessions | Accepté |
| 5 | [ADR-0162](0162-le-visualiseur-d-ecran-est-un-paquet-partage-entre-l-admin-ui-et-le-user-portal.md) | Le visualiseur d'écran est un paquet partagé entre l'Admin UI et le User Portal | Accepté |
| 6 | [ADR-0163](0163-l-activite-et-le-profil-d-un-utilisateur-sont-deux-lectures-de-ses-propres-donnees.md) | L'activité et le profil d'un utilisateur sont deux lectures de ses propres données | Accepté |
| 7 | [ADR-0170](0170-les-transferts-de-fichiers-du-portail-passent-par-sftp-a-travers-le-proxy-ssh.md) | Les transferts de fichiers du portail passent par SFTP à travers le proxy SSH, sans nouveau chemin de données | Accepté |
| 8 | [ADR-0183](0183-le-user-portal-utilise-react-router-pour-une-navigation-adressable.md) | Le User Portal utilise `react-router` pour une navigation adressable et protégée | Accepté |
| 9 | [ADR-0184](0184-le-user-portal-prend-en-charge-le-francais-et-l-anglais.md) | Le User Portal prend en charge le français et l’anglais, avec une préférence locale | Accepté |
| 10 | [ADR-0137](0137-navigation-adressable-de-l-admin-ui-avec-react-router.md) | La navigation de l'Admin UI devient adressable, avec `react-router`, une déclaration unique et des refus explicites | Accepté, mise en œuvre en cours |
| 11 | [ADR-0165](0165-les-parcours-d-authentification-web-partagent-les-ceremonies-webauthn.md) | La connexion web est un paquet partagé : formulaire, second facteur et enrôlement WebAuthn, sur le contrat public | Proposé |
| 12 | [ADR-0166](0166-postcss-et-tailwind-pour-les-styles-web-partages.md) | Tailwind, par PostCSS, sert les styles web ; son thème est exclusivement celui des design tokens | Accepté |
| 13 | [ADR-0167](0167-la-migration-des-classes-ob-vers-tailwind-garde-le-rendu-a-l-identique.md) | La migration des classes `ob-*` vers Tailwind garde le rendu à l'identique : ordre des feuilles, `data-slot`, `tailwind-merge` et banc d'équivalence | Accepté |
| 14 | [ADR-0168](0168-l-admin-ui-et-le-user-portal-partagent-la-meme-page-de-connexion.md) | L'Admin UI et le User Portal partagent la même page de connexion ; l'accent de chaque application vient des tokens | Accepté |
| 15 | [ADR-0169](0169-le-user-portal-recoit-sa-propre-url-de-retour-oidc-enregistree-dans-la-tentative.md) | Le User Portal reçoit sa propre URL de retour OIDC, enregistrée dans la tentative de connexion | Accepté |
| 16 | [ADR-0098](0098-le-client-desktop-utilise-flutter.md) | Le client Desktop OpenBastion utilise Flutter | Accepté |
| 17 | [ADR-0074](0074-slack-et-teams-recoivent-les-notifications-dans-leur-format-sans-nouveau-service.md) | Slack et Teams reçoivent les notifications dans leur format, sans nouveau service | Accepté |
| 18 | [ADR-0185](0185-le-user-portal-est-servable-par-la-gateway-dans-la-previsualisation-base44.md) | Le User Portal est servi par la Gateway dans la prévisualisation Base44 | Accepté |
| 19 | [ADR-0213](0213-profils-de-connexion-natifs-et-lancement-securise-des-sessions.md) | Les profils de connexion natifs ne contiennent aucun ticket et le lancement réutilise le Broker | Proposé |
### 15. Déploiement, CI et chaîne d'approvisionnement

Installer, vérifier à chaque commit, épingler, analyser et mettre à jour les dépendances.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0033](0033-un-deploiement-docker-compose-reproductible-sous-mtls-une.md) | Un déploiement `docker-compose` reproductible, sous mTLS, une base par service, et le premier outil du CLI | Accepté |
| 2 | [ADR-0047](0047-une-ci-github-actions-qui-rejoue-la-verification-complete.md) | Une CI GitHub Actions qui rejoue la vérification complète, sur des actions et une image épinglées par empreinte | Accepté |
| 3 | [ADR-0077](0077-modulariser-les-workflows-github-actions-derriere-une-porte-de-validation-stable.md) | Modulariser les workflows GitHub Actions derrière une porte de validation stable | Accepté |
| 4 | [ADR-0051](0051-les-images-tirees-sont-epinglees-par-empreinte.md) | Toute image tirée d'un registre est épinglée par son empreinte, et un test refuse celle qui ne l'est pas | Accepté |
| 5 | [ADR-0052](0052-les-vulnerabilites-connues-se-cherchent-a-chaque-commit-et-chaque-semaine.md) | Les vulnérabilités connues se cherchent à chaque commit et chaque semaine, sur les modules sous leur vrai nom | Accepté |
| 6 | [ADR-0059](0059-dependabot-propose-une-dependance-a-la-fois-la-ci-decide.md) | Dependabot propose les mises à jour, une dépendance à la fois et après sept jours ; la CI décide | Accepté |
| 7 | [ADR-0060](0060-les-images-sont-analysees-par-trivy-verifie-contre-son-empreinte.md) | Les images sont analysées par Trivy, un binaire vérifié contre son empreinte, jamais par ses actions ; ce qui est accepté l'est par écrit, par chemin et jusqu'à une date | Accepté |
| 8 | [ADR-0094](0094-provenance-sbom-signature-et-verification-des-artefacts.md) | La chaîne de livraison atteste la provenance et le SBOM, signe les artefacts publiés et impose leur vérification au déploiement | Accepté |
| 9 | [ADR-0171](0171-la-ci-windows-garde-le-media-d-installation-epingle-par-son-empreinte.md) | La CI Windows garde le média d'installation entre deux exécutions, épinglé par son empreinte | Accepté |
| 10 | [ADR-0173](0173-la-ci-windows-pourrait-cloner-une-image-preinstallee-versionnee.md) | La CI Windows démarre d'une image préinstallée, versionnée et maîtrisée, clonée pour chaque job | Accepté |
| 11 | [ADR-0174](0174-la-ci-ne-tourne-pas-pour-un-changement-de-documentation-seule.md) | La CI ne rejoue pas la vérification pour un changement de documentation seule | Accepté |
| 12 | [ADR-0182](0182-les-agents-travaillent-chacun-dans-un-worktree-et-une-microvm-sbx.md) | Les agents travaillent chacun dans un worktree et une microVM sbx, sous un hook de périmètre qui refuse en cas de doute | Accepté |
| 13 | [ADR-0189](0189-postgresql-n-accepte-du-reseau-que-tls-et-chaque-service-le-verifie-par-son-nom.md) | PostgreSQL n'accepte du réseau que TLS, et chaque service le vérifie par son nom | Accepté |
| 14 | [ADR-0217](0217-images-windows-preinstallees-services-github-actions.md) | Les images Windows préinstallées s’exécutent comme services GitHub Actions, épinglées par digest | Accepté |
| 15 | [ADR-0239](0239-une-installation-par-client-et-chaque-base-connait-la-sienne.md) | Un client a sa propre installation, et chaque base refuse les services d'une autre | Accepté, mis en œuvre |
| 16 | [ADR-0241](0241-openbastion-s-installe-sur-kubernetes-par-un-chart-et-l-effet-de-chaque-panne-est-eprouve.md) | OpenBastion s'installe sur Kubernetes par un chart Helm, et l'effet de chaque panne est éprouvé | Accepté |

### 16. Agents distribués

Identité, transport, autorisations locales, durcissement, télémétrie, mise à jour, haute disponibilité et audit des agents.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0102](0102-framework-d-agents-distribues-a-deux-plans-de-capacites.md) | Le framework d'agents sépare le transport réseau de la télémétrie de sécurité | Accepté |
| 2 | [ADR-0104](0104-chaque-agent-possede-une-identite-pki-individuelle.md) | Chaque agent possède une identité PKI individuelle et enrôlée une seule fois | Remplacé par ADR-0250 |
| 3 | [ADR-0103](0103-le-network-agent-etablit-un-tunnel-sortant-multiplexe.md) | Le Network Agent établit un tunnel sortant multiplexé sans terminer le protocole PAM | Remplacé par ADR-0250 |
| 4 | [ADR-0105](0105-les-tunnels-exigent-des-capacites-signees-ephemeres.md) | Chaque tunnel exige une capacité signée, éphémère et bornée | Remplacé par ADR-0250 |
| 5 | [ADR-0106](0106-les-agents-sont-isoles-et-fonctionnent-avec-des-privileges-minimaux.md) | Les agents sont isolés et fonctionnent avec des privilèges minimaux | Accepté sous Linux |
| 6 | [ADR-0107](0107-le-security-agent-collecte-une-telemetrie-structuree.md) | Le Security Agent collecte une télémétrie structurée en lecture seule | Accepté |
| 7 | [ADR-0110](0110-les-evenements-agent-sont-attribues-et-separes-de-la-preuve-daudit-pam.md) | Les événements agent sont attribués et séparés de la preuve d'audit PAM | Accepté |
| 8 | [ADR-0108](0108-les-binaires-et-politiques-agent-sont-signes-et-anti-retour.md) | Les binaires et politiques agent sont signés et protégés contre le retour arrière | Accepté en partie |
| 9 | [ADR-0109](0109-la-haute-disponibilite-des-agents-ne-reprend-pas-une-session-a-l-aveugle.md) | La haute disponibilité des agents ne reprend pas une session à l'aveugle | Accepté |
| 10 | [ADR-0250](0250-un-agent-installe-dans-un-site-isole-ouvre-les-connexions-vers-ses-cibles.md) | Un agent installé dans un site isolé ouvre les connexions vers ses cibles, sans rien voir des secrets | Accepté |
| 11 | [ADR-0251](0251-le-security-agent-dit-qui-entre-sur-un-hote-sans-passer-par-le-bastion.md) | Le Security Agent dit qui entre sur un hôte sans passer par le bastion, en lecture seule | Accepté |

### 17. Posture de sécurité

Agrégation des constats, preuve d’intégrité et santé des composants présentées dans le Centre de sécurité.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0118](0118-le-centre-de-securite-agrege-des-constats-explicables-et-couvres.md) | Le centre de sécurité agrège des constats explicables et mesure leur couverture | Proposé |
| 2 | [ADR-0119](0119-la-verification-de-la-chaine-daudit-reste-reservee-a-admin-cli.md) | La vérification de la chaîne d'audit reste réservée à admin-cli | Retiré |
| 3 | [ADR-0120](0120-la-sante-des-composants-est-publiee-sans-exposer-la-topologie-interne.md) | La santé des composants est publiée sans exposer la topologie interne | Proposé |


### 18. Alignement UI, contrats et roadmap

Traçabilité des écrans, supervision, workflow, secrets dynamiques, alertes et détection de risque.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0121](0121-dashboard-supervision.md) | Les écrans de supervision ne présentent que des métriques issues de contrats vérifiés | Proposé |
| 2 | [ADR-0122](0122-alertes-session.md) | La file d’alertes de session sépare détection, visibilité et acquittement | Accepté |
| 3 | [ADR-0123](0123-audit-conformite.md) | Les journaux et preuves d’audit restent cloisonnés derrière la Gateway | Proposé |
| 4 | [ADR-0124](0124-infrastructure-sante.md) | La santé des composants est agrégée sans exposer les routes internes | Proposé |
| 5 | [ADR-0125](0125-sessions-replay.md) | Les sessions et relectures exposent uniquement les capacités réellement acquittées | Proposé |
| 6 | [ADR-0126](0126-workflow-approbations.md) | Les workflows d’accès imposent une approbation explicite et vérifiable | Proposé |
| 7 | [ADR-0127](0127-secrets-dynamiques.md) | Les secrets dynamiques restent confinés au Vault et au proxy autorisé | Accepté |
| 8 | [ADR-0128](0128-risque-forensics.md) | La détection de risque utilise des signaux minimisés et des règles explicables | Proposé |
| 9 | [ADR-0129](0129-tracabilite-ui-roadmap.md) | Les écrans roadmap distinguent les capacités livrées des capacités planifiées | Proposé |
| 10 | [ADR-0130](0130-connecteurs-protocoles.md) | Les connecteurs et protocoles ne sont visibles qu’après preuve de disponibilité | Proposé |
| 11 | [ADR-0131](0131-admin-ui-capacites-appelant.md) | L'Admin UI s'adapte aux capacités que les politiques ouvrent à l'appelant | Accepté |
| 12 | [ADR-0132](0132-profil-ecran-rdp-par-compte-et-choix-operateur.md) | Le profil d'écran RDP se règle par compte, et l'opérateur choisit dans ses limites | Accepté |
| 13 | [ADR-0164](0164-les-elements-de-maquette-sans-contrat-d-api-sont-simules-et-signales.md) | Les éléments de maquette sans contrat d'API sont simulés, signalés et isolés | Remplacé par ADR-0195 |
| 14 | [ADR-0194](0194-la-palette-et-les-polices-des-ecrans-de-reference-deviennent-les-tokens.md) | La palette et les polices des écrans de référence deviennent les tokens | Proposé |
| 15 | [ADR-0195](0195-la-construction-de-production-ne-contient-aucun-ecran-simule.md) | La construction de production ne contient aucun écran simulé | Accepté, mis en œuvre |
| 16 | [ADR-0196](0196-le-portail-accueille-par-les-ressources-les-favoris-locaux-et-la-reprise.md) | Le portail accueille par la reprise de session, les ressources et des favoris locaux | Proposé |
| 17 | [ADR-0197](0197-l-ecran-distant-a-un-hud-et-jusqu-a-quatre-sessions-ouvertes.md) | L'écran distant a une barre flottante, garde le clavier et accepte jusqu'à quatre sessions ouvertes | Accepté |
| 18 | [ADR-0198](0198-les-sessions-actives-se-lisent-dans-la-recherche-et-s-inspectent-dans-un-tiroir.md) | Les sessions actives se lisent dans la recherche auditée et s'inspectent dans un tiroir | Proposé |
| 19 | [ADR-0199](0199-l-admin-ui-demande-une-session-depuis-une-ressource-ticket-et-break-glass-compris.md) | L'Admin UI demande une session depuis une ressource, ticket SSH et Break-Glass compris | Accepté |
| 20 | [ADR-0211](0211-le-catalogue-porte-l-etat-et-les-tags-des-cibles-mesures-cote-serveur.md) | Le catalogue porte l'état et les tags des cibles, mesurés et déclarés côté serveur | Proposé |
| 21 | [ADR-0214](0214-les-demandeurs-de-session-sont-resolus-par-une-lecture-d-annuaire-bornee-et-auditee.md) | Les demandeurs de session sont résolus par une lecture d'annuaire bornée et auditée | Proposé |
| 22 | [ADR-0216](0216-les-fichiers-de-marque-et-les-icones-des-applications-viennent-du-paquet-de-tokens.md) | Les fichiers de marque et les icônes des applications viennent du paquet de tokens | Accepté |

### 19. Gouvernance et workflows

Hiérarchie des approbateurs, définition et exécution des processus de validation.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0138](0138-hierarchie-des-approbateurs-administree-dans-openbastion.md) | La hiérarchie des approbateurs est administrée dans OpenBastion | Accepté |

### 20. Proxy Kubernetes

Ouvrir un shell enregistré dans un conteneur, sans donner l'API du cluster.

| Ordre | ID | Titre | Statut |
|---|---|---|---|
| 1 | [ADR-0238](0238-un-shell-dans-un-pod-kubernetes-s-ouvre-par-un-proxy-qui-n-envoie-que-cela.md) | Un shell dans un pod Kubernetes s'ouvre par un proxy dédié, qui n'envoie rien d'autre au cluster | Accepté, mis en œuvre : (a), (b) et (c) |

## Index numérique

Dans l'ordre des numéros, c'est-à-dire l'ordre où les décisions ont été prises.

| ID | Titre | Statut | Catégorie |
|---|---|---|---|
| [ADR-0001](0001-double-bus-nats-temps-reel-kafka-streaming-durable.md) | Double bus NATS (temps réel) + Kafka (streaming durable) | Accepté | Communication entre services |
| [ADR-0002](0002-organisation-en-monorepo-multi-module-go.md) | Organisation en monorepo multi-module Go | Accepté | Fondations du code |
| [ADR-0003](0003-les-secrets-ne-traversent-jamais-le-control-plane.md) | Les secrets ne traversent jamais le control plane | Accepté | Invariants de sécurité transverses |
| [ADR-0004](0004-go-comme-langage-unique-des-microservices-backend.md) | Go comme langage unique des microservices backend | Accepté | Fondations du code |
| [ADR-0005](0005-separation-password-vault-secrets-manager.md) | Séparation Password Vault / Secrets Manager | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0006](0006-pipeline-proxy-partage-factorise-en-bibliotheque-interne.md) | Pipeline proxy partagé factorisé en bibliothèque interne | Accepté | Proxy SSH |
| [ADR-0007](0007-keycloak-comme-idp-de-plateforme-federation-externe-en.md) | Keycloak comme IdP de plateforme, fédération externe en complément | Accepté | Identité et authentification |
| [ADR-0008](0008-enregistrer-ou-refuser-une-session-qui-ne-peut-pas-etre.md) | Enregistrer ou refuser : une session qui ne peut pas être enregistrée n'a pas lieu | Accepté | Invariants de sécurité transverses |
| [ADR-0009](0009-break-glass-une-derogation-d-urgence-bornee-et-auditee-a.md) | Break-glass : une dérogation d'urgence, bornée et auditée, à « enregistrer ou refuser » | Accepté | Break-glass |
| [ADR-0010](0010-mtls-interne-l-identite-de-l-appelant-vient-du-certificat-et.md) | mTLS interne : l'identité de l'appelant vient du certificat, et chaque route a sa liste d'appelants | Accepté | Communication entre services |
| [ADR-0011](0011-break-glass-double-validation-une-demande-en-attente.md) | Break-glass : double validation — une demande en attente, approuvée par une autre personne | Accepté | Break-glass |
| [ADR-0012](0012-break-glass-l-approbateur-decouvre-les-demandes-en-attente.md) | Break-glass : l'approbateur découvre les demandes en attente (liste filtrée par son droit) et en est prévenu (webhook, au mieux) | Accepté | Break-glass |
| [ADR-0013](0013-break-glass-un-plafond-de-demandes-en-attente-par-demandeur.md) | Break-glass : un plafond de demandes en attente par demandeur (atomique) et un message de notification signé (HMAC) | Accepté | Break-glass |
| [ADR-0014](0014-une-limitation-de-debit-par-identite-sur-les-demandes-de.md) | Une limitation de débit par identité sur les demandes de session, au Gateway — et un limiteur dont les unités et la mémoire sont justes | Accepté | Sessions : cycle de vie et contrôle |
| [ADR-0015](0015-qui-est-le-client-derriere-l-arete-une-confiance-a-x.md) | Qui est « le client » derrière l'arête : une confiance à `X-Forwarded-For` limitée aux proxys déclarés, et des limites par adresse réglables | Accepté | Sessions : cycle de vie et contrôle |
| [ADR-0016](0016-un-budget-par-identite-sur-les-actions-de-session-qui.md) | Un budget par identité sur les actions de session qui écrivent à chaque appel (`approve`, `reject`, `connect`) — et pas sur ce qui n'écrit qu'une fois ou rien | Accepté | Sessions : cycle de vie et contrôle |
| [ADR-0017](0017-mettre-fin-a-une-session-son-demandeur-ou-une-autorite.md) | Mettre fin à une session : son demandeur ou une autorité déclarée, et au nom de celui qui le demande | Accepté | Sessions : cycle de vie et contrôle |
| [ADR-0018](0018-rendre-la-terminaison-reelle-cote-proxy-le-broker-fait.md) | Rendre la terminaison réelle côté proxy : le Broker fait couper les connexions et jeter les tickets avant de marquer la session terminée | Accepté | Sessions : cycle de vie et contrôle |
| [ADR-0019](0019-qui-peut-lire-une-session-son-demandeur-celui-qui-l-a.md) | Qui peut lire une session : son demandeur, celui qui l'a décidée, ou le titulaire d'une politique `session-read` — et une lecture n'écrit rien | Accepté (règle 6 amendée par ADR-0020) | Sessions : cycle de vie et contrôle |
| [ADR-0020](0020-auditer-les-refus-de-lecture-d-une-session-au-nom-de-celui.md) | Auditer les refus de lecture d'une session, au nom de celui qui lit, dans la limite d'un budget par identité | Accepté (règle 2 amendée par ADR-0021) | Lectures auditées |
| [ADR-0021](0021-une-lecture-servie-a-un-titulaire-de-politique-s-enregistre.md) | Une lecture servie à un titulaire de politique s'enregistre avant d'être servie — et sans enregistrement, elle n'est pas servie | Accepté | Lectures auditées |
| [ADR-0022](0022-chaque-page-d-un-enregistrement-servie-s-enregistre-avant-d.md) | Chaque page d'un enregistrement du Command Recorder servie s'enregistre avant d'être servie, au nom de celui que le Gateway a vérifié — et sans enregistrement, elle n'est pas servie | Accepté (règle 6 amendée par ADR-0024) | Lectures auditées |
| [ADR-0023](0023-chaque-demande-servie-par-la-liste-des-demandes-en-attente-s.md) | Chaque demande servie par la liste des demandes en attente s'enregistre avant d'être servie — et sans enregistrement, la liste n'est pas servie | Accepté | Lectures auditées |
| [ADR-0024](0024-auditer-les-refus-de-lecture-d-un-enregistrement-dans-un.md) | Auditer les refus de lecture d'un enregistrement, dans un budget par identité — et un seul seau à jetons, partagé (`pkg/refusalbudget`) | Accepté | Lectures auditées |
| [ADR-0025](0025-l-audit-service-ne-prend-dans-la-trace-que-ce-qu-un-emetteur.md) | L'Audit Service ne prend dans la trace que ce qu'un émetteur peut vouloir dire (forme et taille de chaque champ, corps borné) | Accepté | Chaîne d'audit |
| [ADR-0026](0026-le-hash-d-un-evenement-d-audit-couvre-chaque-champ-comme-un.md) | Le hash d'un événement d'audit couvre chaque champ comme un champ : un format versionné, et l'ancien seulement pour vérifier | Accepté | Chaîne d'audit |
| [ADR-0027](0027-la-chaine-d-audit-est-a-cle-hmac-et-chaque-evenement-dit.md) | La chaîne d'audit est à clé (HMAC), et chaque événement dit quel service l'a écrit | Accepté | Chaîne d'audit |
| [ADR-0028](0028-la-tete-de-la-chaine-d-audit-est-ancree-hors-de-la-base-et.md) | La tête de la chaîne d'audit est ancrée hors de la base, et la chaîne se vérifie contre ses ancres | Accepté | Chaîne d'audit |
| [ADR-0029](0029-l-acces-aux-donnees-reste-en-database-sql-et-sql-ecrit-a-la.md) | L'accès aux données reste en `database/sql` et SQL écrit à la main ; pas d'ORM | Accepté | Fondations du code |
| [ADR-0030](0030-des-migrations-de-schema-versionnees-appliquees-une-fois.md) | Des migrations de schéma versionnées, appliquées une fois, sous verrou, et dont le texte appliqué ne change plus | Accepté | Fondations du code |
| [ADR-0031](0031-audit-events-n-est-pas-partitionne-tant-qu-une-retention-ne.md) | `audit_events` n'est pas partitionné tant qu'une rétention ne garde pas la chaîne vérifiable | Accepté | Chaîne d'audit |
| [ADR-0032](0032-archiver-la-chaine-d-audit-hors-de-la-base-sans-la-rendre.md) | Archiver la chaîne d'audit hors de la base sans la rendre invérifiable : un point de contrôle ancré | Accepté | Chaîne d'audit |
| [ADR-0033](0033-un-deploiement-docker-compose-reproductible-sous-mtls-une.md) | Un déploiement `docker-compose` reproductible, sous mTLS, une base par service, et le premier outil du CLI | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0034](0034-une-session-ou-une-demande-arrivee-a-echeance-est-marquee.md) | Une session ou une demande arrivée à échéance est marquée expirée, une fois, et l'expiration est écrite dans la trace | Accepté | Sessions : cycle de vie et contrôle |
| [ADR-0035](0035-le-connecteur-oidc-un-code-d-autorisation-avec-pkce-un-jeton.md) | Le connecteur OIDC : un code d'autorisation avec PKCE, un jeton d'identité vérifié champ par champ, des rôles tirés d'une table de groupes déclarée | Accepté | Identité et authentification |
| [ADR-0036](0036-l-admin-ui-react-vite-et-typescript-servie-par-la-gateway.md) | L'Admin UI : React, Vite et TypeScript, servie par la Gateway sous `/ui/`, de même origine que l'API, sous une CSP stricte | Accepté | Interfaces et notifications |
| [ADR-0037](0037-la-rotation-d-un-secret-atteint-la-cible-un-compte-de.md) | La rotation d'un secret atteint la cible : un compte de réconciliation, une version en attente, une vérification avant de la rendre courante | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0038](0038-sftp-et-scp-a-travers-le-proxy-chaque-transfert-est.md) | SFTP et SCP à travers le proxy : chaque transfert est enregistré, avant d'être transmis | Accepté | Proxy SSH |
| [ADR-0039](0039-la-cle-d-hote-de-chaque-cible-est-epinglee-au-vault-et.md) | La clé d'hôte de chaque cible est épinglée au Vault, et livrée au proxy avec le secret | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0040](0040-les-rotations-planifiees-sont-executees-un-intervalle-par.md) | Les rotations planifiées sont exécutées : un intervalle par compte, un balayage du Vault, une prise par compare-échange | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0041](0041-une-rotation-planifiee-qui-echoue-se-voit-echecs-comptes.md) | Une rotation planifiée qui échoue se voit : échecs comptés, alerte à l'audit ; et elle peut être tenue dans une fenêtre horaire | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0042](0042-un-refus-dit-son-motif-a-l-operateur-par-un-code-stable-et.md) | Un refus dit son motif à l'opérateur par un code stable, et une panne ne dit jamais sa cause | Accepté | Invariants de sécurité transverses |
| [ADR-0043](0043-aucune-route-publique-ne-rend-le-texte-d-une-erreur-interne.md) | Aucune route publique ne rend le texte d'une erreur interne ; une session ne se crée que sur un compte qui existe et dont la clé est épinglée | Accepté | Invariants de sécurité transverses |
| [ADR-0044](0044-une-rotation-apres-usage-est-une-dette-enregistree-reglee.md) | Une rotation après usage est une dette enregistrée, réglée jusqu'au bout : le Broker la remet, le Vault la paie | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0045](0045-une-alerte-ecrite-a-l-audit-est-poussee-par-un-webhook-signe.md) | Une alerte écrite à l'audit est poussée par un webhook signé, et seulement si celui qui l'écrit a le droit de la dire | Accepté | Chaîne d'audit |
| [ADR-0046](0046-plusieurs-instances-du-proxy-ssh-le-broker-les-connait-toutes.md) | Plusieurs instances du proxy SSH : le Broker les connaît toutes, émet un ticket chez l'une, et fait révoquer chez toutes | Accepté | Proxy SSH |
| [ADR-0047](0047-une-ci-github-actions-qui-rejoue-la-verification-complete.md) | Une CI GitHub Actions qui rejoue la vérification complète, sur des actions et une image épinglées par empreinte | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0048](0048-une-cible-peut-etre-reconnue-par-une-autorite-de-certificats-ssh.md) | Une cible peut être reconnue par une autorité de certificats SSH épinglée au compte, à la place de sa clé | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0049](0049-les-cles-de-chiffrement-gardees-par-transit.md) | Les clés de chiffrement du Vault et du Command Recorder sont gardées par le moteur Transit d'OpenBao, et les anciennes lignes restent lisibles | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0050](0050-le-transport-interne-reste-http-json-sous-mtls.md) | Le transport entre services reste HTTP/JSON sous mTLS, avec les noms des messages de `proto/`, et un test empêche les deux de diverger | Accepté | Communication entre services |
| [ADR-0051](0051-les-images-tirees-sont-epinglees-par-empreinte.md) | Toute image tirée d'un registre est épinglée par son empreinte, et un test refuse celle qui ne l'est pas | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0052](0052-les-vulnerabilites-connues-se-cherchent-a-chaque-commit-et-chaque-semaine.md) | Les vulnérabilités connues se cherchent à chaque commit et chaque semaine, sur les modules sous leur vrai nom | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0053](0053-le-jeton-transit-se-renouvelle-de-lui-meme.md) | Le jeton Transit se renouvelle de lui-même, à mi-vie, et le dit quand il ne le peut pas | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0054](0054-une-cle-d-hote-certifiee-peut-etre-revoquee.md) | Une clé d'hôte certifiée peut être révoquée au compte, comme dans `known_hosts`, et ne reçoit plus rien même avec un certificat valable | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0055](0055-ce-que-la-cle-locale-protege-encore-est-rescelle-sous-transit.md) | Ce que la clé locale protège encore est rescellé sous la clé courante, en tâche de fond, jusqu'à ce que la clé locale puisse partir | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0056](0056-un-jeton-transit-remplace-sur-disque-est-pris-sans-redemarrer.md) | Un jeton Transit remplacé sur disque est pris sans redémarrer, après avoir été vérifié auprès de Transit | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0057](0057-les-alertes-en-attente-survivent-a-un-redemarrage.md) | Avec une base, les alertes en attente d'un renvoi survivent à un redémarrage de l'Audit Service | Accepté | Chaîne d'audit |
| [ADR-0058](0058-le-vault-et-le-recorder-se-connectent-a-transit-par-approle.md) | Le Vault et le Recorder peuvent se connecter à Transit par AppRole, et reprennent un jeton neuf quand le leur atteint sa fin | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0059](0059-dependabot-propose-une-dependance-a-la-fois-la-ci-decide.md) | Dependabot propose les mises à jour, une dépendance à la fois et après sept jours ; la CI décide | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0060](0060-les-images-sont-analysees-par-trivy-verifie-contre-son-empreinte.md) | Les images sont analysées par Trivy, un binaire vérifié contre son empreinte, jamais par ses actions ; ce qui est accepté l'est par écrit, par chemin et jusqu'à une date | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0061](0061-connexion-par-annuaire-ldap-et-active-directory.md) | Un utilisateur d'annuaire (LDAP ou Active Directory) se connecte avec son mot de passe d'annuaire ; seuls ses groupes déclarés lui donnent des rôles | Accepté | Identité et authentification |
| [ADR-0062](0062-un-second-facteur-totp-exige-par-role-enrole-par-un-code-d-administrateur.md) | Un second facteur TOTP est exigé pour les rôles déclarés ; on l'enrôle avec un code à usage unique qu'un administrateur a émis | Accepté | Identité et authentification |
| [ADR-0063](0063-le-projet-suit-semantic-versioning-version-dans-un-fichier-estampillee-a-la-construction.md) | Le projet suit Semantic Versioning : un fichier `VERSION`, estampillé dans chaque binaire, vérifié par la CI, et un tag `vX.Y.Z` pour chaque release | Accepté | Fondations du code |
| [ADR-0064](0064-les-connexions-et-les-gestes-d-administration-du-second-facteur-sont-ecrits-a-l-audit.md) | Les connexions et les gestes d'administration du second facteur sont écrits à l'audit ; un jeton n'est émis qu'une fois sa connexion écrite | Accepté | Identité et authentification |
| [ADR-0065](0065-webauthn-second-facteur-qui-resiste-a-l-hameconnage-exige-pour-les-roles-stricts.md) | WebAuthn est un second facteur à côté de TOTP ; pour les rôles déclarés stricts, il est le seul qui compte, parce qu'il résiste à l'hameçonnage | Accepté | Identité et authentification |
| [ADR-0066](0066-une-cle-de-secours-s-ajoute-avec-la-cle-actuelle-et-un-code-d-administrateur.md) | Une clé de secours s'ajoute avec la signature de la clé actuelle et un code d'administrateur ; un administrateur révoque une seule clé | Accepté | Identité et authentification |
| [ADR-0067](0067-une-session-vers-un-compte-qui-l-exige-attend-l-approbation-d-une-autre-personne-avec-un-ticket.md) | Une session vers un compte qui l'exige attend l'approbation d'une autre personne, et porte un ticket au format déclaré | Accepté | Sessions : cycle de vie et contrôle |
| [ADR-0068](0068-les-details-d-un-evenement-d-audit-sont-bornes-et-proteges-par-le-hash.md) | Les détails d'un événement d'audit sont bornés et protégés par le hash | Accepté | Chaîne d'audit |
| [ADR-0069](0069-le-proxy-rdp-verifie-la-cible-et-refuse-les-sessions-non-enregistrees.md) | Le proxy RDP vérifie la cible et refuse les sessions non enregistrées | Accepté | Proxy écran RDP et VNC |
| [ADR-0070](0070-le-video-recorder-acquitte-des-segments-chiffres-avant-de-les-servir.md) | Le Video Recorder acquitte des segments chiffrés avant de les servir | Accepté | Enregistrement et relecture |
| [ADR-0071](0071-le-proxy-rdp-vnc-termine-la-cible-en-go-pur-et-sert-un-flux-ecran-acquitte.md) | Le proxy RDP/VNC termine la cible en Go pur et sert un flux écran acquitté | Accepté, mis en œuvre | Proxy écran RDP et VNC |
| [ADR-0072](0072-la-cli-cobra-et-une-version-homogene-pour-chaque-binaire.md) | Les exécutables OpenBastion adoptent Cobra et exposent une version de build homogène | Accepté | Fondations du code |
| [ADR-0073](0073-l-admin-ui-adopte-un-systeme-de-conception-et-une-experience-operateur-progressive.md) | L'Admin UI adopte un système de conception cohérent et une expérience opérateur progressive | Accepté, mise en œuvre en cours | Interfaces et notifications |
| [ADR-0074](0074-slack-et-teams-recoivent-les-notifications-dans-leur-format-sans-nouveau-service.md) | Slack et Teams reçoivent les notifications dans leur format, sans nouveau service | Accepté | Interfaces et notifications |
| [ADR-0075](0075-architecture-du-user-portal-et-socle-frontend-partage.md) | Architecture du User Portal et socle frontend partagé | Remplacé par ADR-0185 | Interfaces et notifications |
| [ADR-0076](0076-plusieurs-fournisseurs-d-identite-chaque-compte-lie-au-sien.md) | Plusieurs fournisseurs d'identité à la fois, chaque compte lié au sien | Accepté | Identité et authentification |
| [ADR-0077](0077-modulariser-les-workflows-github-actions-derriere-une-porte-de-validation-stable.md) | Modulariser les workflows GitHub Actions derrière une porte de validation stable | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0078](0078-chaque-fournisseur-oidc-garde-son-emetteur-un-changement-se-declare.md) | Chaque fournisseur OIDC garde son émetteur ; un changement se déclare | Accepté | Identité et authentification |
| [ADR-0079](0079-entra-id-est-un-profil-oidc-lie-a-un-tenant-declare.md) | Entra ID est un profil OIDC lié à un tenant déclaré | Accepté | Identité et authentification |
| [ADR-0080](0080-la-recherche-plein-texte-dechiffre-a-la-volee-dans-une-fenetre-bornee.md) | La recherche plein texte déchiffre à la volée, dans une fenêtre bornée, sans index en clair | Accepté, mise en œuvre en cours | Enregistrement et relecture |
| [ADR-0081](0081-veille-rdp-externe-et-integration-selective.md) | Veille RDP externe et intégration sélective des enseignements | Proposé | Proxy écran RDP et VNC |
| [ADR-0082](0082-rsync-distant-passe-par-le-proxy-ssh-sans-shell-arbitraire.md) | rsync distant passe par le proxy SSH, sans shell arbitraire | Accepté | Proxy SSH |
| [ADR-0083](0083-bibliotheque-ssh-openbastion-avec-politiques-capture-et-audit.md) | La bibliothèque SSH OpenBastion intègre politiques, capture et audit au cycle protocolaire | Proposé | Proxy SSH |
| [ADR-0084](0084-bibliotheque-rdp-openbastion-moteur-protocolaire-instrumente.md) | La bibliothèque RDP OpenBastion sépare le moteur protocolaire des contrôles PAM | Proposé | Proxy écran RDP et VNC |
| [ADR-0085](0085-bibliotheque-vnc-openbastion-moteur-rfb-instrumente.md) | La bibliothèque VNC OpenBastion sépare RFB des contrôles PAM et de l'enregistrement | Proposé | Proxy écran RDP et VNC |
| [ADR-0086](0086-le-client-rdp-decode-15-et-16-bpp-pour-les-cibles-windows-par-defaut.md) | Le client RDP décode 15 et 16 bpp, pour les cibles Windows laissées par défaut | Accepté, mis en œuvre | Proxy écran RDP et VNC |
| [ADR-0087](0087-contrats-transverses-des-bibliotheques-protocolaires-ssh-rdp-vnc.md) | Les bibliothèques SSH, RDP et VNC partagent des contrats PAM sans partager leurs moteurs protocolaires | Proposé | Proxy écran RDP et VNC |
| [ADR-0088](0088-rdp-ouvert-aux-operateurs-par-la-route-ecran-derriere-un-interrupteur.md) | RDP est ouvert aux opérateurs par la route écran de VNC, derrière un interrupteur éteint par défaut | Accepté, mis en œuvre (allumé par défaut le 13 novembre 2026) | Proxy écran RDP et VNC |
| [ADR-0089](0089-le-texte-rdp-reste-rendu-par-bitmaps-sans-cache-de-glyphes.md) | Le texte RDP reste rendu par bitmaps : le cache de glyphes n'est pas implémenté tant qu'une mesure ne le demande pas | Accepté | Proxy écran RDP et VNC |
| [ADR-0090](0090-rdp-v002-glyphes-ordres-canaux-et-protocoles.md) | RDP en v0.0.2 : glyphes, ordres graphiques, canaux virtuels et protocoles, par incréments prouvés | Proposé | Proxy écran RDP et VNC |
| [ADR-0091](0091-le-pointeur-est-dessine-dans-l-image-enregistree.md) | Le pointeur est dessiné dans l'image, celle que l'opérateur voit et que l'auditeur rejoue | Accepté | Proxy écran RDP et VNC |
| [ADR-0092](0092-l-ecran-s-enregistre-en-images-partielles-ancrees-sur-des-images-cles.md) | L'écran s'enregistre en images partielles, ancrées sur des images clés | Accepté | Enregistrement et relecture |
| [ADR-0093](0093-une-relecture-lit-plusieurs-segments-par-requete.md) | Une relecture lit plusieurs segments par requête | Accepté | Enregistrement et relecture |
| [ADR-0094](0094-provenance-sbom-signature-et-verification-des-artefacts.md) | La chaîne de livraison atteste la provenance et le SBOM, signe les artefacts publiés et impose leur vérification au déploiement | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0095](0095-le-proxy-rdp-ouvre-les-canaux-virtuels-d-une-liste-fermee-en-commencant-par-le-redimensionnement.md) | Le proxy RDP ouvre les canaux virtuels d'une liste fermée, en commençant par le redimensionnement | Accepté | Proxy écran RDP et VNC |
| [ADR-0096](0096-le-presse-papiers-rdp-texte-par-sens-enregistre-et-audite.md) | Le presse-papiers RDP passe du texte, dans chaque sens selon une politique, enregistré et audité | Accepté | Proxy écran RDP et VNC |
| [ADR-0097](0097-un-secret-du-vault-est-saisi-dans-la-session-par-le-proxy-jamais-par-le-presse-papiers.md) | Un secret est saisi dans la session par le proxy, pour tous les protocoles, sans passer par le presse-papiers ni par l'enregistrement | Accepté | Proxy écran RDP et VNC |
| [ADR-0098](0098-le-client-desktop-utilise-flutter.md) | Le client Desktop OpenBastion utilise Flutter | Accepté | Interfaces et notifications |
| [ADR-0099](0099-la-licence-rds-complete-est-geree-sans-consommer-une-cal-par-connexion.md) | Le client RDP gère la licence RDS complète, sans consommer une licence d'accès par connexion | Accepté | Proxy écran RDP et VNC |
| [ADR-0100](0100-credssp-accepte-kerberos-a-cote-de-ntlmv2-pour-les-domaines-sans-ntlm.md) | CredSSP accepte Kerberos à côté de NTLMv2, pour les domaines qui ferment NTLM | Accepté | Proxy écran RDP et VNC |
| [ADR-0101](0101-le-proxy-rdp-annonce-le-pipeline-graphique-avec-des-codecs-sans-perte.md) | Le proxy RDP annonce le pipeline graphique (RDPGFX) avec des codecs sans perte seulement | Accepté | Proxy écran RDP et VNC |
| [ADR-0102](0102-framework-d-agents-distribues-a-deux-plans-de-capacites.md) | Le framework d'agents sépare le transport réseau de la télémétrie de sécurité | Accepté | Agents distribués |
| [ADR-0103](0103-le-network-agent-etablit-un-tunnel-sortant-multiplexe.md) | Le Network Agent établit un tunnel sortant multiplexé sans terminer le protocole PAM | Remplacé par ADR-0250 | Agents distribués |
| [ADR-0104](0104-chaque-agent-possede-une-identite-pki-individuelle.md) | Chaque agent possède une identité PKI individuelle et enrôlée une seule fois | Remplacé par ADR-0250 | Agents distribués |
| [ADR-0105](0105-les-tunnels-exigent-des-capacites-signees-ephemeres.md) | Chaque tunnel exige une capacité signée, éphémère et bornée | Remplacé par ADR-0250 | Agents distribués |
| [ADR-0106](0106-les-agents-sont-isoles-et-fonctionnent-avec-des-privileges-minimaux.md) | Les agents sont isolés et fonctionnent avec des privilèges minimaux | Accepté sous Linux | Agents distribués |
| [ADR-0107](0107-le-security-agent-collecte-une-telemetrie-structuree.md) | Le Security Agent collecte une télémétrie structurée en lecture seule | Accepté | Agents distribués |
| [ADR-0108](0108-les-binaires-et-politiques-agent-sont-signes-et-anti-retour.md) | Les binaires et politiques agent sont signés et protégés contre le retour arrière | Accepté en partie | Agents distribués |
| [ADR-0109](0109-la-haute-disponibilite-des-agents-ne-reprend-pas-une-session-a-l-aveugle.md) | La haute disponibilité des agents ne reprend pas une session à l'aveugle | Accepté | Agents distribués |
| [ADR-0110](0110-les-evenements-agent-sont-attribues-et-separes-de-la-preuve-daudit-pam.md) | Les événements agent sont attribués et séparés de la preuve d'audit PAM | Accepté | Agents distribués |
| [ADR-0111](0111-les-marqueurs-de-relecture-video-sont-des-evenements-lateraux.md) | Les marqueurs de relecture vidéo sont des événements latéraux, indépendants des images | Accepté | Enregistrement et relecture |
| [ADR-0112](0112-rapprocher-les-injections-de-secrets-depuis-la-chaine-d-audit-sans-la-modifier.md) | Rapprocher les injections de secrets depuis la chaîne d’audit, sans la modifier | Accepté | Chaîne d'audit |
| [ADR-0113](0113-exposer-le-rapprochement-des-injections-a-l-admin-ui-sous-autorisation-explicite.md) | Exposer le rapprochement des injections à l’Admin UI sous autorisation explicite | Accepté | Chaîne d'audit |
| [ADR-0114](0114-les-politiques-authorization-portent-sur-la-ressource-et-l-action.md) | Les politiques Authorization portent sur la ressource et l’action | Accepté | Invariants de sécurité transverses |
| [ADR-0115](0115-reduire-la-vie-des-secrets-en-memoire-et-interdire-les-core-dumps.md) | Réduire la durée de vie des secrets en mémoire et interdire les core dumps | Accepté | Invariants de sécurité transverses |
| [ADR-0116](0116-attester-les-metadonnees-de-session-hors-de-postgresql.md) | Attester les métadonnées de session hors de PostgreSQL | Accepté | Sessions : cycle de vie et contrôle |
| [ADR-0117](0117-les-alertes-de-session-sont-durables-autorisees-et-acquittees-dans-la-chaine.md) | Les alertes de session sont durables, autorisées et acquittées dans la chaîne d’audit | Accepté | Sessions : cycle de vie et contrôle |
| [ADR-0118](0118-le-centre-de-securite-agrege-des-constats-explicables-et-couvres.md) | Le centre de sécurité agrège des constats explicables et mesure leur couverture | Proposé | Posture de sécurité |
| [ADR-0119](0119-la-verification-de-la-chaine-daudit-reste-reservee-a-admin-cli.md) | La vérification de la chaîne d'audit reste réservée à admin-cli | Retiré | Posture de sécurité |
| [ADR-0120](0120-la-sante-des-composants-est-publiee-sans-exposer-la-topologie-interne.md) | La santé des composants est publiée sans exposer la topologie interne | Proposé | Posture de sécurité |
| [ADR-0121](0121-dashboard-supervision.md) | Les écrans de supervision ne présentent que des métriques issues de contrats vérifiés | Proposé | Alignement UI, contrats et roadmap |
| [ADR-0122](0122-alertes-session.md) | La file d’alertes de session sépare détection, visibilité et acquittement | Accepté | Alignement UI, contrats et roadmap |
| [ADR-0123](0123-audit-conformite.md) | Les journaux et preuves d’audit restent cloisonnés derrière la Gateway | Proposé | Alignement UI, contrats et roadmap |
| [ADR-0124](0124-infrastructure-sante.md) | La santé des composants est agrégée sans exposer les routes internes | Proposé | Alignement UI, contrats et roadmap |
| [ADR-0125](0125-sessions-replay.md) | Les sessions et relectures exposent uniquement les capacités réellement acquittées | Proposé | Alignement UI, contrats et roadmap |
| [ADR-0126](0126-workflow-approbations.md) | Les workflows d’accès imposent une approbation explicite et vérifiable | Proposé | Alignement UI, contrats et roadmap |
| [ADR-0127](0127-secrets-dynamiques.md) | Les secrets dynamiques restent confinés au Vault et au proxy autorisé | Proposé | Alignement UI, contrats et roadmap |
| [ADR-0128](0128-risque-forensics.md) | La détection de risque utilise des signaux minimisés et des règles explicables | Proposé | Alignement UI, contrats et roadmap |
| [ADR-0129](0129-tracabilite-ui-roadmap.md) | Les écrans roadmap distinguent les capacités livrées des capacités planifiées | Proposé | Alignement UI, contrats et roadmap |
| [ADR-0130](0130-connecteurs-protocoles.md) | Les connecteurs et protocoles ne sont visibles qu’après preuve de disponibilité | Proposé | Alignement UI, contrats et roadmap |
| [ADR-0131](0131-admin-ui-capacites-appelant.md) | L'Admin UI s'adapte aux capacités que les politiques ouvrent à l'appelant | Accepté | Alignement UI, contrats et roadmap |
| [ADR-0132](0132-profil-ecran-rdp-par-compte-et-choix-operateur.md) | Le profil d'écran RDP se règle par compte, et l'opérateur choisit dans ses limites | Accepté | Alignement UI, contrats et roadmap |
| [ADR-0133](0133-le-mot-de-passe-de-l-operateur-traverse-la-gateway-chiffre-pour-le-proxy.md) | Le mot de passe de l'opérateur traverse la Gateway chiffré pour le proxy | Accepté | Proxy écran RDP et VNC |
| [ADR-0134](0134-client-ssh-standard-et-mfa-lie-a-la-session.md) | Le client SSH standard ouvre une session à ticket ; le step-up MFA reste lié à l’action dans l’Admin UI | Accepté | Proxy SSH |
| [ADR-0135](0135-borner-les-pools-postgresql-par-service-dans-un-budget-de-deploiement.md) | Borner les pools PostgreSQL par service dans un budget de déploiement | Accepté | Fondations du code |
| [ADR-0136](0136-provenance-des-evenements-par-identite-de-lappelant-mtls.md) | Attribuer l’émetteur d’un événement à l’appelant mTLS immédiat | Accepté | Chaîne d'audit |
| [ADR-0137](0137-navigation-adressable-de-l-admin-ui-avec-react-router.md) | La navigation de l'Admin UI devient adressable, avec `react-router`, une déclaration unique et des refus explicites | Accepté, mise en œuvre en cours | Interfaces et notifications |
| [ADR-0138](0138-hierarchie-des-approbateurs-administree-dans-openbastion.md) | La hiérarchie des approbateurs est administrée dans OpenBastion | Accepté | Gouvernance et workflows |
| [ADR-0139](0139-le-proxy-postgresql-termine-deux-canaux-tls-et-n-expose-aucun-secret.md) | Le proxy PostgreSQL termine deux canaux TLS et n’expose aucun secret cible | Accepté | Proxy base de données |
| [ADR-0140](0140-contrats-de-session-et-denregistrement-des-operations-postgresql.md) | Les contrats PostgreSQL séparent l’établissement de session et l’acquittement des opérations | Remplacé par ADR-0237 | Proxy base de données |
| [ADR-0141](0141-le-client-rdp-annonce-dstblt-apres-decoder-son-profil-complet.md) | Le client RDP annonce DstBlt seulement après décodage de son profil complet | Accepté | Proxy écran RDP et VNC |
| [ADR-0142](0142-cache-bitmap-rdp-v2-v3-et-ordres-memblt.md) | Le cache bitmap RDP v2/v3 n'est annoncé qu'avec MemBlt et Mem3Blt bornés | Accepté | Proxy écran RDP et VNC |
| [ADR-0143](0143-cache-de-pinceaux-rdp-et-brosses-motif-bornees.md) | Le cache de pinceaux RDP reste borné par session et n'est annoncé qu'avec ses consommateurs | Accepté | Proxy écran RDP et VNC |
| [ADR-0144](0144-activation-du-profil-patblt-et-opaquerect-rdp.md) | PatBlt et OpaqueRect partagent l’index de négociation 1, annoncé uniquement en 32 bpp | Accepté | Proxy écran RDP et VNC |
| [ADR-0145](0145-negociation-de-multiopaquerect-rdp.md) | MultiOpaqueRect est négocié indépendamment, uniquement en 32 bpp | Proposé | Proxy écran RDP et VNC |
| [ADR-0146](0146-ordres-polygone-ellipse-avec-brosse-cachee-rdp.md) | PolygonCB et EllipseCB consomment une brosse couleur mise en cache, avec deux négociations indépendantes | Proposé | Proxy écran RDP et VNC |
| [ADR-0147](0147-brosses-monochromes-pour-polygoncb-et-ellipsecb-rdp.md) | PolygonCB et EllipseCB développent les brosses monochromes avec ForeColor et BackColor | Proposé | Proxy écran RDP et VNC |
| [ADR-0148](0148-coordonnees-delta-pour-polygoncb-et-ellipsecb-rdp.md) | PolygonCB et EllipseCB utilisent des coordonnées delta bornées | Accepté | Proxy écran RDP et VNC |
| [ADR-0149](0149-fast-path-input-clavier-souris-rdp.md) | Le client RDP envoie les entrées clavier et souris en Fast-Path | Accepté | Proxy écran RDP et VNC |
| [ADR-0150](0150-fast-path-souris-etendue-rdp.md) | La souris étendue Fast-Path RDP prend en charge les boutons latéraux | Accepté | Proxy écran RDP et VNC |
| [ADR-0151](0151-souris-relative-mouserel-rdp.md) | La souris relative RDP utilise MOUSEREL sans conversion absolue | Accepté | Proxy écran RDP et VNC |
| [ADR-0152](0152-clipping-des-ordres-graphiques-rdp.md) | Le clipping des ordres graphiques RDP est partagé et borné | Accepté | Proxy écran RDP et VNC |
| [ADR-0153](0153-clipping-patblt-opaquerect-rdp.md) | PatBlt et OpaqueRect respectent les bornes de clipping RDP | Accepté | Proxy écran RDP et VNC |
| [ADR-0154](0154-clipping-multiopaquerect-rdp.md) | MultiOpaqueRect respecte les bornes de clipping RDP | Accepté | Proxy écran RDP et VNC |
| [ADR-0155](0155-clipping-multipatblt-rdp.md) | MultiPatBlt respecte les bornes de clipping RDP | Accepté | Proxy écran RDP et VNC |
| [ADR-0156](0156-clipping-multiscrblt-rdp.md) | MultiScrBlt respecte les bornes de clipping RDP | Accepté | Proxy écran RDP et VNC |
| [ADR-0157](0157-clipping-multidstblt-rdp.md) | MultiDstBlt respecte les bornes de clipping RDP | Accepté | Proxy écran RDP et VNC |
| [ADR-0158](0158-clipping-polygonsc-ellipsesc-rdp.md) | PolygonSC et EllipseSC respectent les bornes de clipping RDP | Accepté | Proxy écran RDP et VNC |
| [ADR-0159](0159-clipping-lineto-polyline-rdp.md) | LineTo et Polyline respectent les bornes de clipping RDP | Accepté | Proxy écran RDP et VNC |
| [ADR-0160](0160-le-premier-rapport-d-activite-privilegiee-est-calcule-sur-la-chaine-d-audit-verifiee.md) | Le premier rapport d'activité privilégiée est calculé sur la chaîne d'audit vérifiée | Accepté | Chaîne d'audit |
| [ADR-0161](0161-le-self-service-d-un-operateur-repose-sur-deux-lectures-ses-comptes-utilisables-et-ses-sessions.md) | Le self-service d'un opérateur repose sur deux lectures : ses comptes utilisables et ses propres sessions | Accepté | Interfaces et notifications |
| [ADR-0162](0162-le-visualiseur-d-ecran-est-un-paquet-partage-entre-l-admin-ui-et-le-user-portal.md) | Le visualiseur d'écran est un paquet partagé entre l'Admin UI et le User Portal | Accepté | Interfaces et notifications |
| [ADR-0163](0163-l-activite-et-le-profil-d-un-utilisateur-sont-deux-lectures-de-ses-propres-donnees.md) | L'activité et le profil d'un utilisateur sont deux lectures de ses propres données | Accepté | Interfaces et notifications |
| [ADR-0164](0164-les-elements-de-maquette-sans-contrat-d-api-sont-simules-et-signales.md) | Les éléments de maquette sans contrat d'API sont simulés, signalés et isolés | Remplacé par ADR-0195 | Alignement UI, contrats et roadmap |
| [ADR-0165](0165-les-parcours-d-authentification-web-partagent-les-ceremonies-webauthn.md) | La connexion web est un paquet partagé : formulaire, second facteur et enrôlement WebAuthn, sur le contrat public | Proposé | Interfaces et notifications |
| [ADR-0166](0166-postcss-et-tailwind-pour-les-styles-web-partages.md) | Tailwind, par PostCSS, sert les styles web ; son thème est exclusivement celui des design tokens | Accepté | Interfaces et notifications |
| [ADR-0167](0167-la-migration-des-classes-ob-vers-tailwind-garde-le-rendu-a-l-identique.md) | La migration des classes `ob-*` vers Tailwind garde le rendu à l'identique : ordre des feuilles, `data-slot`, `tailwind-merge` et banc d'équivalence | Accepté | Interfaces et notifications |
| [ADR-0168](0168-l-admin-ui-et-le-user-portal-partagent-la-meme-page-de-connexion.md) | L'Admin UI et le User Portal partagent la même page de connexion ; l'accent de chaque application vient des tokens | Accepté | Interfaces et notifications |
| [ADR-0169](0169-le-user-portal-recoit-sa-propre-url-de-retour-oidc-enregistree-dans-la-tentative.md) | Le User Portal reçoit sa propre URL de retour OIDC, enregistrée dans la tentative de connexion | Accepté | Interfaces et notifications |
| [ADR-0170](0170-les-transferts-de-fichiers-du-portail-passent-par-sftp-a-travers-le-proxy-ssh.md) | Les transferts de fichiers du portail passent par SFTP à travers le proxy SSH, sans nouveau chemin de données | Accepté | Interfaces et notifications |
| [ADR-0171](0171-la-ci-windows-garde-le-media-d-installation-epingle-par-son-empreinte.md) | La CI Windows garde le média d'installation entre deux exécutions, épinglé par son empreinte | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0172](0172-le-proxy-ssh-borne-le-debit-de-chaque-session.md) | Le proxy SSH borne le débit de chaque session, dans chaque sens, si l'installation le demande | Accepté | Proxy SSH |
| [ADR-0173](0173-la-ci-windows-pourrait-cloner-une-image-preinstallee-versionnee.md) | La CI Windows démarre d'une image préinstallée, versionnée et maîtrisée, clonée pour chaque job | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0174](0174-la-ci-ne-tourne-pas-pour-un-changement-de-documentation-seule.md) | La CI ne rejoue pas la vérification pour un changement de documentation seule | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0175](0175-chaque-cle-et-chaque-appareil-de-confiance-porte-un-nom-que-son-titulaire-lit.md) | Chaque clé et chaque appareil de confiance porte un nom ; son titulaire liste ses moyens de connexion | Accepté | Identité et authentification |
| [ADR-0176](0176-une-passkey-verifiee-par-l-utilisateur-connecte-sans-mot-de-passe.md) | Une passkey, vérifiée par son utilisateur, connecte sans mot de passe ; elle compte comme deux facteurs qui résistent à l'hameçonnage | Accepté | Identité et authentification |
| [ADR-0177](0177-des-codes-de-recuperation-a-usage-unique-remplacent-le-second-facteur-hors-roles-stricts.md) | Des codes de récupération à usage unique remplacent le second facteur, jamais pour un rôle strict | Accepté | Identité et authentification |
| [ADR-0178](0178-faire-confiance-a-un-appareil-dispense-du-second-facteur-pour-une-duree-bornee.md) | « Faire confiance à cet appareil » dispense du second facteur, sur cet appareil, pour une durée bornée, jamais pour un rôle strict | Accepté | Identité et authentification |
| [ADR-0179](0179-une-connexion-s-approuve-depuis-une-session-ouverte-en-recopiant-un-nombre.md) | Une connexion s'approuve depuis une session déjà ouverte du même compte, en recopiant le nombre affiché ; la notification reste dans l'application | Accepté | Identité et authentification |
| [ADR-0180](0180-un-domaine-declare-oriente-l-identifiant-vers-son-fournisseur-oidc.md) | Un domaine déclaré oriente l'identifiant vers son fournisseur OIDC ; la réponse ne dépend que de la configuration | Accepté | Identité et authentification |
| [ADR-0181](0181-le-serveur-verrouille-un-identifiant-apres-trop-d-echecs-le-client-affiche-la-duree.md) | Le serveur verrouille un identifiant après trop d'échecs ; le client n'en affiche que la durée | Accepté | Identité et authentification |
| [ADR-0182](0182-les-agents-travaillent-chacun-dans-un-worktree-et-une-microvm-sbx.md) | Les agents travaillent chacun dans un worktree et une microVM sbx, sous un hook de périmètre qui refuse en cas de doute | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0183](0183-le-user-portal-utilise-react-router-pour-une-navigation-adressable.md) | Le User Portal utilise `react-router` pour une navigation adressable et protégée | Accepté | Interfaces et notifications |
| [ADR-0184](0184-le-user-portal-prend-en-charge-le-francais-et-l-anglais.md) | Le User Portal prend en charge le français et l’anglais, avec une préférence locale | Accepté | Interfaces et notifications |
| [ADR-0185](0185-le-user-portal-est-servable-par-la-gateway-dans-la-previsualisation-base44.md) | Le User Portal est servi par la Gateway dans la prévisualisation Base44 | Accepté | Interfaces et notifications |
| [ADR-0186](0186-les-refus-d-une-connexion-federee-sont-ecrits-a-l-audit.md) | Les refus d'une connexion fédérée sont écrits à l'audit, sous un nom que l'attaquant ne choisit pas | Accepté | Identité et authentification |
| [ADR-0187](0187-seaweedfs-n-expose-que-s3-et-le-video-recorder-n-a-de-droits-que-sur-son-bucket.md) | SeaweedFS n'expose que S3 au réseau, et le Video Recorder n'a de droits que sur les objets de son bucket | Accepté | Enregistrement et relecture |
| [ADR-0188](0188-postgresql-cree-lui-meme-le-role-du-video-recorder-sans-transmettre-le-mot-de-passe-superutilisateur.md) | PostgreSQL crée lui-même le rôle du Video Recorder ; le mot de passe superutilisateur ne quitte pas son conteneur | Accepté | Enregistrement et relecture |
| [ADR-0189](0189-postgresql-n-accepte-du-reseau-que-tls-et-chaque-service-le-verifie-par-son-nom.md) | PostgreSQL n'accepte du réseau que TLS, et chaque service le vérifie par son nom | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0190](0190-un-service-se-sonde-par-son-propre-binaire-sous-son-identite-sans-port-de-sante-en-clair.md) | Un service se sonde par son propre binaire, sous son identité ; aucun port de santé sans mTLS | Accepté | Communication entre services |
| [ADR-0191](0191-un-allow-n-accorde-le-break-glass-que-s-il-le-nomme.md) | Un `allow` n'accorde le break-glass que s'il le nomme | Accepté | Break-glass |
| [ADR-0192](0192-une-archive-d-audit-se-verifie-hors-ligne-avec-la-cle-le-fichier-d-ancres-et-rien-d-autre.md) | Une archive d'audit se vérifie hors ligne, avec la clé, le fichier d'ancres et rien d'autre | Accepté | Chaîne d'audit |
| [ADR-0193](0193-un-break-glass-accorde-doit-une-revue-faite-par-une-troisieme-personne.md) | Un break-glass accordé doit une revue, faite par une troisième personne | Accepté | Break-glass |
| [ADR-0194](0194-la-palette-et-les-polices-des-ecrans-de-reference-deviennent-les-tokens.md) | La palette et les polices des écrans de référence deviennent les tokens | Proposé | Alignement UI, contrats et roadmap |
| [ADR-0195](0195-la-construction-de-production-ne-contient-aucun-ecran-simule.md) | La construction de production ne contient aucun écran simulé | Accepté, mis en œuvre | Alignement UI, contrats et roadmap |
| [ADR-0196](0196-le-portail-accueille-par-les-ressources-les-favoris-locaux-et-la-reprise.md) | Le portail accueille par la reprise de session, les ressources, les favoris locaux et les profils natifs (ADR-0213) | Accepté | Alignement UI, contrats et roadmap |
| [ADR-0197](0197-l-ecran-distant-a-un-hud-et-jusqu-a-quatre-sessions-ouvertes.md) | L'écran distant a une barre flottante, garde le clavier et accepte jusqu'à quatre sessions ouvertes | Accepté | Alignement UI, contrats et roadmap |
| [ADR-0198](0198-les-sessions-actives-se-lisent-dans-la-recherche-et-s-inspectent-dans-un-tiroir.md) | Les sessions actives se lisent dans la recherche auditée et s'inspectent dans un tiroir | Proposé | Alignement UI, contrats et roadmap |
| [ADR-0199](0199-l-admin-ui-demande-une-session-depuis-une-ressource-ticket-et-break-glass-compris.md) | L'Admin UI demande une session depuis une ressource, ticket SSH et Break-Glass compris | Accepté | Alignement UI, contrats et roadmap |
| [ADR-0200](0200-l-enrolement-webauthn-se-fait-en-quatre-etapes.md) | L'enrôlement WebAuthn se fait en quatre étapes, avec le contrat existant | Accepté | Identité et authentification |
| [ADR-0201](0201-le-terminal-web-ssh-passe-par-la-gateway.md) | Le terminal web SSH passe par la Gateway et le proxy SSH, avec le même enregistrement | Accepté | Proxy SSH |
| [ADR-0202](0202-l-explorateur-sftp-du-navigateur-passe-par-le-proxy-et-s-audite.md) | L'explorateur SFTP du navigateur passe par le proxy SSH, et chaque fichier s'enregistre | Accepté | Proxy SSH |
| [ADR-0203](0203-les-snippets-sont-gardes-cote-serveur-et-ne-s-executent-jamais-seuls.md) | Les snippets sont gardés côté serveur et ne s'exécutent jamais seuls | Accepté | Proxy SSH |
| [ADR-0204](0204-les-tunnels-ssh-locaux-sont-bornes-par-une-politique-de-compte.md) | Les tunnels SSH locaux sont bornés par une politique de compte | Accepté | Proxy SSH |
| [ADR-0205](0205-une-session-s-observe-en-lecture-seule-par-le-proxy.md) | Une session s'observe en lecture seule, par le proxy, avec audit avant la première image | Accepté | Sessions : cycle de vie et contrôle |
| [ADR-0206](0206-la-prise-en-main-d-une-session-est-explicite-visible-et-bornee.md) | La prise en main d'une session est explicite, visible, attribuée et bornée | Accepté | Sessions : cycle de vie et contrôle |
| [ADR-0207](0207-une-session-ouverte-par-un-administrateur-pour-un-tiers-garde-les-deux-identites.md) | Une session ouverte par un administrateur pour un tiers garde les deux identités | Accepté, mis en œuvre | Sessions : cycle de vie et contrôle |
| [ADR-0208](0208-la-latence-de-l-ecran-se-mesure-par-un-message-du-protocole.md) | La latence de l'écran se mesure par un message du protocole, du navigateur au proxy | Proposé | Proxy écran RDP et VNC |
| [ADR-0209](0209-chaque-redirection-rdp-est-fermee-par-defaut-et-s-ouvre-par-son-propre-adr.md) | Chaque redirection RDP est fermée par défaut et s'ouvre par son propre ADR | Proposé | Proxy écran RDP et VNC |
| [ADR-0210](0210-le-multi-ecran-rdp-porte-une-disposition-de-moniteurs-bornee.md) | Le multi-écran RDP porte une disposition de moniteurs bornée, dans un seul enregistrement | Proposé | Proxy écran RDP et VNC |
| [ADR-0211](0211-le-catalogue-porte-l-etat-et-les-tags-des-cibles-mesures-cote-serveur.md) | Le catalogue porte l'état et les tags des cibles, mesurés et déclarés côté serveur | Proposé | Alignement UI, contrats et roadmap |
| [ADR-0212](0212-le-journal-d-audit-se-lit-par-la-gateway.md) | Le journal d'audit se lit par la Gateway, vérifié, borné et lui-même audité | Accepté, mis en œuvre | Lectures auditées |
| [ADR-0213](0213-profils-de-connexion-natifs-et-lancement-securise-des-sessions.md) | Les profils de connexion natifs ne contiennent aucun ticket et le lancement réutilise le Broker | Proposé | Interfaces et notifications |
| [ADR-0214](0214-les-demandeurs-de-session-sont-resolus-par-une-lecture-d-annuaire-bornee-et-auditee.md) | Les demandeurs de session sont résolus par une lecture d'annuaire bornée et auditée | Proposé | Alignement UI, contrats et roadmap |
| [ADR-0215](0215-le-registre-des-rattachements-ssh-web-est-partage-et-les-revocations-sont-diffusees.md) | Le registre des rattachements SSH Web est partagé et les révocations sont diffusées entre réplicas Gateway | Accepté | Proxy SSH |
| [ADR-0216](0216-les-fichiers-de-marque-et-les-icones-des-applications-viennent-du-paquet-de-tokens.md) | Les fichiers de marque et les icônes des applications viennent du paquet de tokens | Accepté | Alignement UI, contrats et roadmap |
| [ADR-0217](0217-images-windows-preinstallees-services-github-actions.md) | Les images Windows préinstallées s’exécutent comme services GitHub Actions, épinglées par digest | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0218](0218-integrite-cryptographique-et-checkpoints-des-enregistrements.md) | L’intégrité cryptographique des enregistrements est vérifiée par checkpoints externes avant restitution | Accepté | Enregistrement et relecture |
| [ADR-0219](0219-le-video-recorder-ecrit-dans-un-bucket-s3-verrouille-en-compliance.md) | Le Video Recorder écrit dans un bucket S3 verrouillé en mode Compliance | Accepté | Enregistrement et relecture |
| [ADR-0220](0220-les-segments-video-sont-prepares-par-une-intention-durable-avant-ecriture-s3.md) | Les segments vidéo sont préparés par une intention durable avant écriture S3 | Accepté | Enregistrement et relecture |
| [ADR-0221](0221-la-restauration-video-verifie-la-coherence-postgresql-et-des-versions-s3.md) | La restauration vidéo vérifie la cohérence PostgreSQL et des versions S3 | Accepté | Enregistrement et relecture |
| [ADR-0222](0222-toute-connexion-vers-une-cible-passe-par-une-garde-d-adresse-commune.md) | Toute connexion vers une cible passe par une garde d'adresse commune, appliquée après la résolution | Accepté, mis en œuvre | Coffre, secrets et confiance dans les cibles |
| [ADR-0223](0223-une-session-ouverte-est-reevaluee-et-coupee-quand-son-droit-disparait.md) | Une session ouverte est réévaluée, et coupée quand le droit qui l'a ouverte disparaît | Accepté, mis en œuvre | Sessions : cycle de vie et contrôle |
| [ADR-0224](0224-plusieurs-sessions-actives-se-terminent-en-un-geste-avec-un-motif.md) | Plusieurs sessions actives se terminent en un geste, avec un motif et un résultat par session | Accepté, mis en œuvre | Sessions : cycle de vie et contrôle |
| [ADR-0225](0225-une-decision-s-explique-et-une-politique-s-essaie-avant-d-etre-creee.md) | Une décision d'accès s'explique, et une politique s'essaie avant d'être créée | Accepté, mis en œuvre | Invariants de sécurité transverses |
| [ADR-0226](0226-une-session-ssh-s-ouvre-avec-un-certificat-ephemere-propre-au-compte.md) | Une session SSH peut s'ouvrir avec un certificat éphémère, propre au compte, à la place d'un mot de passe | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0227](0227-le-journal-d-audit-s-exporte-vers-un-siem-dans-l-ordre-et-une-perte-s-y-voit.md) | Le journal d'audit s'exporte en continu vers un collecteur SIEM, dans l'ordre, et une perte s'y voit | Accepté, mis en œuvre | Chaîne d'audit |
| [ADR-0228](0228-les-politiques-de-commande-ssh-sont-un-garde-fou-applique-par-le-proxy.md) | Les politiques de commande SSH sont un garde-fou appliqué par le proxy ; une ligne qu'il ne sait pas lire est refusée | Accepté, mis en œuvre : (a), (b), (c1), (c2) et (c3) | Proxy SSH |
| [ADR-0229](0229-un-utilisateur-se-desactive-et-ses-roles-se-reverifient-tant-que-son-jeton-vit.md) | Un utilisateur se crée, change de rôles et se désactive par l'API publique ; un compte désactivé n'entre plus, et ses rôles se revérifient tant que son jeton vit | Accepté, mis en œuvre | Identité et authentification |
| [ADR-0230](0230-les-points-de-controle-et-les-archives-d-audit-sont-signes-et-copies-dans-un-stockage-verrouille.md) | Les points de contrôle et les archives d'audit sont signés par Transit et copiés dans un stockage verrouillé | Accepté | Chaîne d'audit |
| [ADR-0231](0231-une-politique-se-retire-et-retirer-un-refus-demande-un-second-facteur.md) | Une politique se retire par l'API et l'écran ; retirer un refus demande un second facteur | Accepté, mis en œuvre | Invariants de sécurité transverses |
| [ADR-0232](0232-creer-une-politique-qui-donne-un-acces-demande-un-second-facteur.md) | Créer une politique qui donne un accès demande un second facteur | Accepté, mis en œuvre | Invariants de sécurité transverses |
| [ADR-0233](0233-une-connexion-rdp-ne-se-ferme-qu-une-fois-la-session-windows-ouverte.md) | Une connexion RDP que l'opérateur quitte ne se ferme qu'une fois la session Windows ouverte | Accepté, mis en œuvre | Proxy écran RDP et VNC |
| [ADR-0234](0234-une-session-changee-pendant-une-panne-de-l-audit-se-repare-par-ses-revisions-signees.md) | Une session changée pendant une panne de l'Audit se répare par ses révisions signées | Accepté, mis en œuvre | Sessions : cycle de vie et contrôle |
| [ADR-0235](0235-les-services-d-une-meme-machine-se-parlent-par-sockets-unix-sous-mtls.md) | Sur une même machine, les services se parlent par sockets Unix sous mTLS ; le port TCP se demande par son nom | Accepté | Communication entre services |
| [ADR-0236](0236-une-politique-qui-donne-un-acces-peut-porter-des-conditions.md) | Une politique qui donne un accès peut porter des conditions : horaire, réseau, second facteur | Accepté, mis en œuvre | Invariants de sécurité transverses |
| [ADR-0237](0237-une-base-de-donnees-s-interroge-depuis-la-console-et-le-proxy-parle-seul-a-la-cible.md) | Une base de données s'interroge depuis la console : le navigateur envoie une requête, et seul le Database Proxy parle à la cible | Accepté | Proxy base de données |
| [ADR-0238](0238-un-shell-dans-un-pod-kubernetes-s-ouvre-par-un-proxy-qui-n-envoie-que-cela.md) | Un shell dans un pod Kubernetes s'ouvre par un proxy dédié, qui n'envoie rien d'autre au cluster | Accepté, mis en œuvre : (a), (b) et (c) | Proxy Kubernetes |
| [ADR-0239](0239-une-installation-par-client-et-chaque-base-connait-la-sienne.md) | Un client a sa propre installation, et chaque base refuse les services d'une autre | Accepté, mis en œuvre | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0240](0240-un-compte-de-base-de-donnees-peut-etre-cree-pour-une-session-puis-supprime.md) | Un compte de base de données peut être créé pour une session, puis supprimé | Accepté | Proxy base de données |
| [ADR-0241](0241-openbastion-s-installe-sur-kubernetes-par-un-chart-et-l-effet-de-chaque-panne-est-eprouve.md) | OpenBastion s'installe sur Kubernetes par un chart Helm, et l'effet de chaque panne est éprouvé | Accepté | Déploiement, CI et chaîne d'approvisionnement |
| [ADR-0242](0242-une-cible-se-declare-dans-kubernetes-et-un-administrateur-l-adopte.md) | Une cible se déclare dans Kubernetes, et n'ouvre aucun accès tant qu'un administrateur ne l'a pas adoptée | Accepté | Coffre, secrets et confiance dans les cibles |
| [ADR-0243](0243-une-connexion-saml-commence-ici-et-seule-l-assertion-signee-dit-qui-se-connecte.md) | Une connexion SAML commence chez OpenBastion, et seule l'assertion signée dit qui se connecte | Accepté | Identité et authentification |
| [ADR-0244](0244-un-fournisseur-pousse-les-departs-par-scim-et-ne-donne-jamais-un-acces.md) | Un fournisseur pousse les départs par SCIM, et ne donne jamais un accès | Accepté | Identité et authentification |
| [ADR-0245](0245-une-commande-attend-le-retour-de-l-audit-et-ne-s-enregistre-qu-une-fois.md) | Une commande attend le retour de l'audit au lieu de couper la session, et ne s'enregistre qu'une fois | Accepté | Enregistrement et relecture |
| [ADR-0246](0246-un-transfert-de-fichiers-ssh-attend-le-retour-de-l-audit.md) | Un transfert de fichiers SSH attend le retour de l'audit au lieu de couper la session | Accepté | Enregistrement et relecture |
| [ADR-0247](0247-l-explorateur-de-fichiers-du-portail-attend-le-retour-de-l-audit.md) | L'explorateur de fichiers du portail attend le retour de l'audit, et l'Audit Service reconnaît un événement renvoyé | Accepté | Enregistrement et relecture |
| [ADR-0248](0248-l-enregistrement-ne-reverifie-plus-toute-la-chaine-d-audit-a-chaque-ligne.md) | L'enregistrement ne revérifie plus toute la chaîne d'audit à chaque ligne | Accepté | Enregistrement et relecture |
| [ADR-0249](0249-les-lectures-de-l-audit-ne-verifient-que-ce-qu-elles-servent.md) | Une lecture de l'audit ne vérifie plus toute la chaîne, seulement ce qu'elle sert | Accepté | Lectures auditées |
| [ADR-0250](0250-un-agent-installe-dans-un-site-isole-ouvre-les-connexions-vers-ses-cibles.md) | Un agent installé dans un site isolé ouvre les connexions vers ses cibles, sans rien voir des secrets | Accepté | Agents distribués |
| [ADR-0251](0251-le-security-agent-dit-qui-entre-sur-un-hote-sans-passer-par-le-bastion.md) | Le Security Agent dit qui entre sur un hôte sans passer par le bastion, en lecture seule | Accepté | Agents distribués |
| [ADR-0252](0252-un-fournisseur-scim-qui-n-appelle-plus-se-dit-et-un-silence-n-est-pas-toujours-une-panne.md) | Un fournisseur SCIM qui n'appelle plus se dit, et un silence n'est pas toujours une panne | Accepté | Identité et authentification |
