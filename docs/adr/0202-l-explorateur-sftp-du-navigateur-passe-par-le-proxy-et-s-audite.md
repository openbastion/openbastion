# ADR-0202 — L'explorateur SFTP du navigateur passe par le proxy SSH, et chaque fichier s'enregistre

**Statut** `Accepté` · 14 décembre 2026, sur le go explicite du propriétaire du projet (« Oui, accepté », le 14 décembre 2026). La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)).

**Contexte** — Les transferts se font par `sftp`, `scp` et `rsync` à travers le proxy SSH, avec un client natif. ADR-0170 a écarté l'envoi et la réception par le navigateur via la Gateway. Le besoin d'un explorateur sans client natif est maintenant retenu : le présent ADR **remplace explicitement cette partie d'ADR-0170** pour les transferts initiés depuis le navigateur, sans changer le parcours natif `sftp`/`scp`/`rsync`. Écran [11](../ui/proposition-ui-ux/ecrans/11-portail-terminal-ssh.md).

**Décision**

1. La Gateway offre lister, recevoir et envoyer, pour une session SSH active du demandeur, à travers le sous-système SFTP du proxy.
2. Chaque fichier laisse la même trace que le client natif : nom, taille, SHA-256 ; le contenu n'est pas conservé. Sans enregistrement, pas de transfert (ADR-0008).
3. Taille par fichier, nombre d'entrées listées et transferts simultanés bornés. La réception est servie en pièce jointe, jamais affichée par la page.
4. Éteint par défaut ; activable par déploiement et par compte, envoi et réception séparément.
5. Refusé : suppression, renommage et changement de droits dans ce premier lot ; fichier gardé par la Gateway.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Le navigateur devient un chemin de sortie de données. La Gateway voit le contenu en transit. Les gros fichiers sollicitent sa mémoire et ses délais. Les fichiers envoyés ne sont pas analysés.

**Alternatives envisagées**

- **Clients natifs seuls** (état actuel) : aucun chemin nouveau, mais pas de transfert depuis un poste sans client.
- **SFTP côté navigateur dans le terminal web** : même problème que SSH en WebAssembly (ADR-0201).


## Précisions contractuelles — audit de transfert par fichier

Chaque transfert produit au minimum deux événements corrélés à l'identité vérifiée, à la session, au compte cible, au sens (`upload` / `download`) et à un identifiant d'opération : un événement d'intention/acquittement avant le premier octet, puis un événement de résultat après la fin ou l'interruption. L'événement préalable ne prétend pas connaître le SHA-256 du contenu complet. Le digest est calculé sur les octets effectivement transférés et ajouté à l'événement final uniquement lorsque le calcul est complet ; un transfert interrompu est marqué comme incomplet et ne reçoit pas un digest présenté comme celui du fichier intégral. Taille réelle, résultat, durée et éventuel digest sont ainsi distincts des valeurs annoncées par le client.

Les chemins et noms sont normalisés, bornés et traités comme des données non fiables ; traversée, chemins absolus hors racine, séparateurs ambigus et noms invalides sont refusés. L'enregistrement de session couvre le début, la fin et le résultat du transfert, sans enregistrer le contenu par défaut. Les quotas de taille, de concurrence et de durée sont appliqués côté serveur. Les octets temporaires ne sont pas conservés après la réponse.


## Mise en œuvre prévue — explorateur SFTP navigateur

1. **Incrément 1 — décision** : ADR accepté par le propriétaire le 14 décembre 2026 ; statut et index synchronisés.
2. **Incrément 2 — contrat de transport** : paquet partagé `pkg/sftpstream` ; sous-protocoles WebSocket SFTP dédiés, distincts du terminal ; limites de trames et contrat binaire commun. Aucun changement de comportement SSH natif.
3. **Incrément 3 — admission et rattachement** : rattachement `sftp` lié à l'identité vérifiée, à la session et au ticket Broker à usage unique ; canal conservé dans le registre partagé et chiffré dans Redis ; route de contrôle privée Gateway → SSH Proxy en mTLS ; aucune donnée d'accès dans l'URL, le navigateur ou les journaux. Réutilisation des limites de rattachement et des révocations inter-réplicas.
4. **Incrément 4 — moteur SFTP du proxy** : réutiliser le `Codec` et le `ModeSFTP` existants, le Vault, l'épinglage de clé hôte, l'admission de session et le Command Recorder. Le mode navigateur autorise seulement lister, télécharger et envoyer ; suppression, renommage, création de répertoires, liens et changements de droits sont refusés. La racine est le répertoire initial retourné par `REALPATH "."` pour le compte cible ; chaque chemin est résolu côté serveur, y compris les liens symboliques, avant l'opération ; une destination ambiguë ou hors racine est refusée. Limites initiales : 100 Mio par fichier, 1 000 entrées par répertoire, quatre handles ouverts, 16 lectures en attente au plus, 15 minutes par transfert, 30 minutes par rattachement et 1 Mio/s par sens par défaut (plafond configurable). Les écritures ne sont comptées qu'après acquittement du serveur cible ; les lectures ne sont comptées qu'après relais au navigateur.
5. **Incrément 5 — audit de bout en bout** : chaque transfert reçoit un identifiant d'opération et deux événements corrélés : intention acquittée avant l'ouverture et le premier octet, puis résultat acquitté après l'acquittement de fermeture côté cible ou l'interruption. Le SHA-256 porte uniquement sur les octets acquittés, en séquence, et n'est publié que si le transfert est complet. Une interruption produit un résultat incomplet sans digest intégral ; un refus du serveur cible produit un résultat en échec. Échec d'enregistrement : aucun nouvel octet n'est relayé ; le transfert est interrompu. Aucun contenu ni fichier temporaire n'est conservé.
6. **Incrément 6 — Gateway et API navigateur** : routes authentifiées et bornées pour créer un rattachement SFTP, obtenir un ticket d'attachement et ouvrir le WebSocket. La Gateway relaie les trames binaires sans les interpréter, vers le seul `proxyControlEndpoint` fourni par le Broker, avec mTLS. Contrôle de l'origine, cookie `HttpOnly`, `Secure`, `SameSite=Strict`, quotas de taille/durée/concurrence et fermeture immédiate à l'expiration, révocation ou perte du proxy.
7. **Incrément 7 — explorateur User Portal** : client SFTP v3 navigateur limité aux opérations admises ; navigation, liste, upload et download ; aucune prévisualisation du contenu, suppression, renommage ou modification de droits. Upload via sélection explicite d'un fichier ; download en pièce jointe. Interface française et anglaise, états de progression et erreurs non sensibles. Fonction désactivée par défaut, activable par déploiement et par compte, upload et download séparément.
8. **Incrément 8 — validation réelle et documentation** : tests unitaires/fuzz sur les paquets SFTP et chemins ; tests d'intégration avec SSH Proxy, Gateway, Vault, Command Recorder et cible SSH réels ; preuve de l'ordre audit/octets, empreintes exactes, refus des opérations interdites, limites, révocation et panne d'audit ; tests Vitest, typecheck, build, sécurité, Compose et PostgreSQL. Mettre à jour OpenAPI, guide utilisateur, guide d'exploitation et documentation de sécurité.

### État d'implémentation — incrément 7

Le User Portal dispose du client SFTP v3 limité à `OPENDIR`, `READDIR`, `OPEN`, `READ`, `WRITE` et `CLOSE`. Les requêtes sont séquentielles, les paquets sont bornés, les chemins à 256 octets (limite des détails Audit Service), les transferts sont découpés en trames de 64 Kio et en blocs de 32 Kio, les fichiers sont limités à 100 Mio et les listes à 1 000 entrées. Le client refuse les chemins relatifs ambigus et les noms invalides ; les liens et types de fichiers non reconnus ne sont pas ouverts. Il ne demande ni `REALPATH`, ni `STAT`, ni opérations de mutation supplémentaires : la racine et la résolution des chemins restent imposées par le proxy.

La Gateway retourne la politique de compte par direction (`browserSftpPolicy.uploadEnabled` / `downloadEnabled`). Le portail n'affiche que les commandes autorisées, et le proxy applique la même politique côté serveur. L'Admin UI expose deux cases à cocher indépendantes sur les comptes SSH, derrière la capacité `accounts.browserSFTPPolicy` ; le Vault revalide les rôles et audite avant persistance. Les trois interrupteurs de déploiement restent indépendants et désactivés par défaut : `VITE_OPENBASTION_WEB_SFTP`, `WEB_SSH_SFTP_ENABLED` et `SSH_WEB_SFTP_ENABLED`. La réception déclenche uniquement un téléchargement navigateur (`application/octet-stream`) ; aucun aperçu ni stockage local applicatif n'est créé.

Le SSH Proxy envoie également à l'Audit Service les événements `session.sftp_transfer_started`, `session.sftp_transfer_completed`, `session.sftp_transfer_failed` et `session.sftp_transfer_incomplete`. L'intention est acquittée avant le `OPEN` cible ; le résultat est acquitté avant la réponse `CLOSE` au navigateur. Les détails signés contiennent l'identifiant de transfert, le sens, le chemin, le statut, la taille, le SHA-256 et la durée, jamais le contenu. Les octets uploadés ne sont comptés et hachés qu'après acquittement de la cible ; les octets téléchargés ne sont comptés et hachés qu'après leur relais au navigateur. Un transfert complet publie son SHA-256 intégral ; un transfert échoué ou interrompu publie son statut et le nombre d'octets confirmés, sans présenter un digest partiel comme celui du fichier complet. Un échec de l'Audit Service bloque le transfert ou ferme le canal.

Une intégration avec un processus SSH Proxy réel et une cible SSH/SFTP réelle valide l'upload, le refus d'un download interdit par la politique de compte, la corrélation des événements et l'empreinte SHA-256 sans contenu. Les tests unitaires, de rattachement, de politique, de présentation et de cette intégration sont présents ; la validation complète de la matrice d'exploitation reste à l'incrément 8.

Chaque incrément est testé, signé DCO, commité et poussé sur la même branche. Une seule PR sera ouverte après le dernier incrément ; aucun merge n'est implicite.


## Validation — incrément 8

La validation locale de l'incrément couvre les parcours suivants :

- `TestTransferFlow_SFTPAndSCPThroughTheProxy_EachTransferRecordedWithItsHash` : huit processus réels, dont Gateway, Session Broker, SSH Proxy, Vault, Audit Service et Command Recorder ; le scénario navigateur traverse Gateway et Broker, reçoit un ticket à usage unique, transfère vers une cible SFTP réelle, puis vérifie la politique directionnelle, l'enregistrement et le SHA-256. Le même test protège les parcours natifs SFTP, SCP et rsync.
- `TestSSHWebSFTP_RealProxyProcessToRealTarget_EnforcesAccountDirectionAndAuditsHash` : SSH Proxy réel et cible SFTP réelle, avec vérification des événements d'audit, de l'ordre intention/résultat et de l'absence du contenu dans les enregistrements.
- `TestPostgresFlow_AccountSurvivesPasswordVaultProcessRestart` : la politique de compte survit au redémarrage du Password Vault avec PostgreSQL 16.
- `go test` et `go vet` sur les modules Go du workspace ; `go test -race` sur `pkg/sftpstream`, SSH Proxy, Gateway, Session Broker et Password Vault.
- Fuzzing ciblé de `FuzzValidateBinaryFrame`, `FuzzReadSFTPPacket` et `FuzzValidateBrowserSFTPPath` (10 secondes par cible, sans nouveau défaut détecté).
- Vitest : 306 tests User Portal et 507 tests Admin UI ; build de production et vérification TypeScript des deux applications.
- `buf lint`, vérification des licences et notices, budget de capacité PostgreSQL, et contrôles npm audit et `govulncheck` sur tous les modules du workspace avec Go 1.27.5.

La validation GitHub Actions complète reste la dernière porte avant clôture de l'incrément : notamment les parcours Compose, les tests d'intégration complets, PostgreSQL, les images et les contrôles de sécurité sur l'environnement CI épinglé.
