# ADR-0098 — Le client Desktop OpenBastion utilise Flutter

**Statut** Accepté · 13 décembre 2026 · décision validée par le propriétaire du projet ; l'implémentation reste conditionnée aux critères de sécurité et de validation ci-dessous.

## Contexte

OpenBastion prévoit un client Desktop destiné aux opérateurs privilégiés. Le client doit fonctionner sur Windows, macOS et Linux, fournir une expérience cohérente pour les sessions SSH et écran distant, et s'intégrer aux mécanismes d'identité, d'autorisation, de proxy et d'audit déjà portés par les services OpenBastion.

Le dépôt est un monorepo multi-module Go et Go reste le langage de référence des services backend. L'Admin UI et le User Portal restent des applications web React/TypeScript servies par la Gateway ; ce choix ne les remplace pas et ne leur impose pas Flutter.

Le choix du framework Desktop ne doit déplacer aucune autorité PAM vers le poste opérateur. Le client est un composant de confiance limitée : il présente les décisions du serveur et transporte les flux autorisés, mais ne décide ni des droits, ni de l'émission des tickets, ni des secrets à utiliser.

Le besoin mobile est explicitement reporté. Le code partagé devra éviter les dépendances Desktop inutiles afin de ne pas fermer une évolution Android/iOS, mais aucune livraison mobile n'est incluse dans cette décision.

## Décision

### 1. Framework et périmètre de plateformes

1. Le client Desktop officiel OpenBastion est développé avec **Flutter et Dart**.
2. Les plateformes obligatoires sont **Windows, macOS et Linux**. Les trois plateformes doivent être supportées, testées et distribuées ; aucune ne peut être déclarée supportée sur la seule base d'une compilation théorique.
3. Le périmètre initial est exclusivement Desktop. Android et iOS sont reportés à une décision ultérieure et ne constituent pas des critères de livraison de ce client.
4. Flutter est utilisé comme framework d'interface et de présentation. Le client n'embarque pas de WebView pour afficher l'application et ne devient pas un serveur de contrôle local.
5. Le backend OpenBastion reste en Go. Cette décision n'autorise ni le portage des services backend en Dart, ni la création d'un second backend local.

### 2. Responsabilités et frontières de confiance

1. Le Desktop est un **client de confiance limitée**. Il affiche les ressources autorisées, les états de session, les demandes d'approbation et les événements accessibles à l'utilisateur.
2. L'API Gateway est son unique point d'entrée applicatif. Le client n'appelle directement ni les cibles, ni les proxies internes, ni le Session Broker, ni le Vault, ni le Secrets Manager, ni les bases de données.
3. L'autorisation RBAC/ABAC, les approbations, les fenêtres horaires, les limites de durée, les contrôles MFA, l'émission/révocation des tickets et les décisions de refus restent côté serveur.
4. Tous les protocoles d'accès restent proxifiés par les services OpenBastion. Aucun mode direct ou fallback vers une cible n'est autorisé.
5. Le client n'obtient jamais les mots de passe, clés privées, certificats d'authentification exportables ou autres credentials des comptes privilégiés. Les secrets nécessaires à une session restent dans le Vault et dans le chemin proxy autorisé.
6. L'indisponibilité d'un contrôle de sécurité obligatoire entraîne un refus explicite. Aucun mode dégradé ne peut désactiver la validation TLS, l'autorisation, l'audit ou le proxy.

### 3. Authentification et gestion des jetons

1. L'authentification interactive utilise OIDC Authorization Code avec PKCE, conformément à ADR-0035, auprès de Keycloak ou du fournisseur fédéré configuré.
2. Le parcours interactif s'effectue dans le navigateur système, jamais dans un WebView contrôlé par l'application.
3. Le callback natif est lié à une tentative d'authentification et vérifie strictement state, nonce, issuer, redirect URI et échange PKCE. Les callbacks personnalisés et listeners loopback sont bornés, protégés contre le rejeu et implémentés par plateforme.
4. Aucun flux Resource Owner Password Credentials, mot de passe IdP local, secret client statique ou client OIDC public doté d'un secret embarqué n'est introduit.
5. Les access tokens et artefacts d'attachement sont gardés en mémoire autant que possible, avec durée minimale, suppression à la déconnexion/expiration et exclusion des logs, crash reports, analytics et diagnostics.
6. Aucun jeton, cookie d'attachement ou ticket n'est stocké dans les préférences Flutter, fichiers de configuration, fichiers de profil ou journaux. Un stockage sécurisé de plateforme ne peut être utilisé que pour un besoin explicitement justifié et approuvé ; il ne doit jamais servir à persister un ticket de session ou un secret de cible.

### 4. Communications et intégration Gateway

1. Les communications applicatives utilisent HTTPS et WSS avec validation stricte de la chaîne, du nom d'hôte, de l'usage et de la période de validité des certificats.
2. Aucun contournement de validation TLS, certificat accepté automatiquement, mode insecure ou fallback HTTP n'est permis en production.
3. Le client consomme les contrats REST/OpenAPI et WebSocket versionnés de la Gateway. Les contrats sont générés ou vérifiés depuis leurs sources canoniques ; ils ne sont pas réinventés dans l'interface.
4. Les flux WebSocket authentifiés sont liés à l'utilisateur et à la session, limités en taille et en débit, interrompus à l'expiration/révocation et reconnectés uniquement après une nouvelle vérification serveur.
5. Le client n'établit pas de mTLS avec les services internes : l'identité interne et les communications mTLS restent entre composants de la plateforme. Une éventuelle authentification par certificat du poste vers la Gateway fera l'objet d'un contrat et d'une décision dédiés.

### 5. Sessions, terminaux et affichage distant

1. SSH réutilise le parcours de session et le contrat de connexion existants, POST /sessions/{sessionId}/connect ; le ticket est émis par le Broker et consommé par le proxy selon ADR-0134.
2. RDP/VNC réutilisent le contrat d'attachement écran de la Gateway et le protocole openbastion.screen.v1, conformément à ADR-0162 et aux contrats associés.
3. Les transferts SFTP/SCP, presse-papiers, redirections et autres capacités ne sont activés que lorsqu'ils sont explicitement supportés, autorisés par politique, audités et testés. Les capacités non supportées restent désactivées.
4. Le terminal Flutter gère notamment Unicode, séquences de contrôle, redimensionnement, clavier et limites de rendu sans interpréter les sorties distantes comme du contenu UI de confiance.
5. Le visualiseur distant gère images, clavier, souris, DPI, redimensionnement et, si pris en charge par le contrat, plusieurs moniteurs. Les données de protocole sont validées et bornées avant allocation ou rendu.
6. Le client ne réimplémente pas l'autorisation ni les moteurs proxy backend. Les bibliothèques de rendu côté client restent des consommateurs de flux proxifiés.

### 6. Intégrations natives et stockage local

1. Les intégrations système sont isolées derrière des interfaces Dart et des plugins ciblés. Le code métier ne dépend pas directement d'API propres à un OS.
2. Windows : intégrations éventuelles avec Windows Credential Manager, Certificate Store, Smart Cards et mécanismes de signature uniquement via des adaptateurs audités. DPAPI n'est utilisé que pour un besoin de protection locale précisément défini.
3. macOS : intégrations éventuelles avec Keychain Services, certificats, Smart Cards et Secure Enclave lorsque le matériel et les API le permettent. Les builds distribués sont signés et notarized.
4. Linux : intégration avec Secret Service lorsqu'il est disponible et avec PKCS#11 pour les périphériques/certificats compatibles. L'absence du service requis ne déclenche pas de stockage en clair ni de fallback fichier.
5. Les préférences locales sont non sensibles. Les fichiers de profil ne contiennent aucun secret, ticket, jeton, endpoint arbitraire ou commande libre.
6. Les plugins natifs sont minimisés, épinglés, audités, limités aux capacités nécessaires et testés sur chaque plateforme. Une dépendance native non maintenue ou non vérifiable ne peut pas être intégrée au binaire de production.

### 7. Organisation du code et séparation des couches

Le client est organisé en couches, avec dépendances orientées vers le domaine et les cas d'usage. La structure cible est :

- desktop/flutter-client : application Flutter/Dart et points d'entrée Windows, macOS et Linux.
- lib/app : bootstrap, navigation et composition.
- lib/core : configuration, erreurs, journalisation expurgée, sécurité, réseau et plateforme.
- lib/domain : modèles et interfaces indépendants de Flutter.
- lib/application : cas d'usage et orchestration.
- lib/features : authentification, dashboard, ressources, sessions, terminal, bureau distant, transferts, approbations, audit, notifications et paramètres.
- lib/infrastructure : Gateway, WebSocket, OIDC, certificats, stockage sécurisé et protocoles de session.
- packages Dart isolés : contrats API, authentification, terminal, écran et adaptateurs de plateforme.
- test : tests unitaires, intégration, contrats, sécurité et E2E.
- packaging : artefacts et scripts propres à chaque OS.

Cette arborescence est une cible de conception, pas une autorisation de créer immédiatement tous les modules. Les modèles et cas d'usage indépendants de Flutter peuvent être isolés en packages Dart réutilisables. Aucun package partagé ne doit introduire une dépendance implicite à un backend local.

### 8. Build, packaging et chaîne d'approvisionnement

1. Les builds de support sont exécutés sur des runners natifs Windows, macOS et Linux ; les toolchains, SDK et versions Flutter/Dart sont épinglés.
2. La CI exécute au minimum dart format --set-exit-if-changed, flutter analyze, flutter test, tests de contrats, tests d'intégration et tests de sécurité.
3. Les dépendances Dart et natives sont soumises à l'analyse de vulnérabilités, à la revue de licences et à l'inventaire SBOM. Les versions flottantes et dépendances Git non épinglées sont interdites pour les builds de production.
4. Les artefacts sont signés, leur provenance est vérifiable et les mises à jour vérifient signature et intégrité avant installation. Aucun code téléchargé non vérifié n'est exécuté.
5. Les formats de distribution (MSIX/installer Windows, DMG/PKG macOS, DEB/RPM/AppImage ou autre format Linux) sont sélectionnés après prototype et revue de sécurité ; aucun format n'est présumé sûr par défaut.
6. Les builds reproductibles, la réduction des dépendances et la vérification des composants natifs font partie des critères de livraison.

### 9. Observabilité, confidentialité et résilience

1. Les journaux locaux sont minimaux, structurés et expurgés. Ils ne contiennent jamais de jetons, cookies, tickets, secrets, saisies terminal, captures d'écran ou contenus de session.
2. La télémétrie est désactivée par défaut tant qu'une politique explicite de minimisation, consentement, rétention et sécurité n'est pas définie. Aucun contenu de session n'est envoyé à un service d'analytics.
3. Les erreurs réseau et reconnexions ne doivent jamais réutiliser un ticket consommé ou contourner une nouvelle autorisation. La reprise d'une session est décidée côté serveur.
4. La déconnexion, l'expiration, la révocation ou la fermeture de l'application ferment les flux, invalident les références locales et effacent les buffers sensibles contrôlés par le client.
5. Les événements d'accès et actions sensibles sont audités côté serveur selon les invariants fail-closed. Les journaux Desktop ne remplacent jamais l'Audit Service.

### 10. Critères de validation avant toute implémentation fonctionnelle

Aucun incrément fonctionnel connecté à des sessions réelles ne commence avant que les preuves suivantes soient disponibles :

- builds Flutter minimaux sur Windows, macOS et Linux avec toolchains documentées ;
- démonstration OIDC/PKCE avec navigateur système et callback sûr sur les trois OS ;
- vérification TLS stricte et preuve d'absence de fallback non sécurisé ;
- preuve qu'aucun chemin réseau direct vers une cible ou un service interne n'est possible ;
- tests démontrant l'absence de secrets/tokens/tickets dans fichiers, préférences, logs, arguments, variables d'environnement, crash reports et fichiers temporaires ;
- validation de la fermeture des flux et de l'effacement des buffers lors d'une expiration/révocation ;
- tests de contrats Gateway REST/WebSocket et de compatibilité openbastion.screen.v1 ;
- prototype terminal et écran distant mesuré en latence, mémoire, débit, Unicode, clavier, souris, DPI et redimensionnement ;
- revue des plugins, dépendances transitives, licences, vulnérabilités et composants natifs ;
- tests d'accessibilité, clavier, scaling et thèmes sur les trois plateformes.

Les prototypes utilisent des environnements et identités de test. Aucune session de production n'est activée avant validation de ces critères.

## Conséquences

- (+) Flutter fournit une base d'interface cohérente et officiellement multiplateforme pour Windows, macOS et Linux.
- (+) Le client reste séparé des services Go et conserve les frontières de confiance PAM ; aucun secret privilégié ni accès direct aux cibles n'est introduit.
- (+) Les contrats Gateway et les protocoles d'écran existants sont réutilisés plutôt que dupliqués.
- (+) Les couches Dart permettent d'isoler les intégrations système et de tester les cas d'usage indépendamment du rendu.
- (+) Une évolution mobile reste possible ultérieurement pour les packages réellement indépendants de Desktop, sans faire partie du périmètre actuel.
- (−) Dart/Flutter ajoute une toolchain et un écosystème de dépendances au monorepo Go.
- (−) Les intégrations Keychain, Windows Certificate Store, Secret Service, PKCS#11, Smart Cards et YubiKey nécessitent du code ou des plugins natifs spécifiques, revus par plateforme.
- (−) Le terminal et le rendu RDP/VNC nécessitent des composants dédiés et une validation de performance, compatibilité et sécurité.
- (−) Les trois plateformes imposent une matrice CI, signature, packaging et support plus coûteuse.
- (−) Flutter ne rend pas automatiquement l'application plus sûre : la sécurité dépend des plugins, des contrats, de la gestion des jetons et du respect des frontières serveur.

## Alternatives envisagées

- **Go + Fyne Core — deuxième option Desktop, non retenue.** Cette option reste une alternative documentée si un prototype Flutter révèle une limite bloquante ou si les exigences d'intégration native/performance ne peuvent être satisfaites. Elle désigne un autre client Desktop possible, pas un second backend ni un service local : le backend PAM demeure celui de la plateforme OpenBastion. Elle ne doit pas être développée en parallèle du client Flutter sans nouvel arbitrage explicite.
- **React Native** : écarté pour ce périmètre, car Windows et macOS reposent sur des intégrations distinctes et Linux ne bénéficie pas d'un support officiel équivalent au support Desktop Flutter.
- **Tauri** : écarté comme socle du client Desktop retenu ; il ajouterait une pile Rust/WebView et une intégration frontend différente sans avantage démontré répondant à la priorité de sécurité.
- **Electron** : écarté en raison de l'empreinte et de la surface d'attaque du runtime Chromium/Node.js embarqué.
- **Wails** : écarté comme choix principal car il conserve une UI WebView et une pile frontend distincte.
- **Gio** : non retenu ; Go + Fyne constitue l'alternative Go documentée si le choix Flutter doit être réexaminé.

## Références

- ADR-0002 — Organisation en monorepo multi-module Go.
- ADR-0003 — Les secrets ne traversent jamais le control plane.
- ADR-0004 — Go comme langage unique des microservices backend.
- ADR-0008 — Enregistrer ou refuser une session.
- ADR-0010 — Identité interne mTLS.
- ADR-0018 — Révocation réelle côté proxy.
- ADR-0035 — Authentification OIDC.
- ADR-0062 et ADR-0065 — MFA.
- ADR-0094 — Chaîne de livraison.
- ADR-0134 — Client SSH standard et ticket à usage unique.
- ADR-0162 — Visualiseur d'écran partagé.
- ADR-0170 — Transferts via le proxy SSH.
- ADR-0213 — Profils de connexion natifs et lancement sécurisé.
