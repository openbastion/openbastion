# ADR-0082 — rsync distant passe par le proxy SSH, sans shell arbitraire

- **Statut** : Accepté, le 6 décembre 2026, sur le go du propriétaire du projet (« ADR-0082, accepté »)
- **Date** : 2026-11-08
- **Décideurs** : Mainteneurs OpenBastion
- **Périmètre** : SSH Proxy, Session Broker, Command Recorder, documentation d'administration et tests d'intégration

## Contexte

Le proxy SSH prend déjà en charge le shell interactif, le sous-système SFTP et l'ancien protocole SCP (scp -O). ADR-0038 impose l'enregistrement des opérations de transfert avant leur transmission. Le chemin actuel est volontairement strict : le proxy n'accepte qu'un sous-ensemble précis de requêtes SSH et refuse les autres commandes exec.

Le refus est explicite dans docs/administration/privileged-accounts.md (« rsync… refusée ») et couvert par TestParseSCPCommand_OnlyTheLegacySinkOrSource_NothingAShellCouldReadOtherwise dans services/proxy/ssh-proxy/internal/sshcodec/transfer_test.go, qui vérifie que rsync --server . n'est pas accepté.

Le mode distant de rsync s'appuie sur SSH exec : le client démarre un processus distant rsync --server (avec --sender pour un téléchargement depuis la cible), puis échange le protocole rsync binaire sur le canal standard. Ce flux n'est ni SFTP ni SCP. Il contient des métadonnées et des blocs différentiels dont l'interprétation varie selon les versions et les options rsync. Le relayer comme un shell ou le traiter comme un flux SCP serait incorrect et dangereux.

Le mode daemon rsync:// est un protocole distinct et n'est pas nécessaire au premier périmètre.

## Décision

1. **Ajouter un mode de session SSH dédié rsync**, sélectionné uniquement après validation d'une requête SSH exec correspondant au protocole distant rsync. Le mode est distinct de ModeShell, ModeSFTP et ModeSCP.
2. **N'accepter que le rôle serveur rsync** : la commande distante doit être une invocation rsync --server conforme à une grammaire documentée et testée. --sender détermine le sens distant :
   - avec --sender, la cible envoie les données vers le client (download/pull) ;
   - sans --sender, le client envoie les données vers la cible (upload/push).
3. **Analyser la commande sans interpréteur shell** :
   - parser la chaîne SSH exec avec un tokenizer dédié, borné et testé ; ne jamais exécuter sh -c, bash -c, eval ou une expansion shell côté proxy ;
   - valider --server, les options de protocole admises, le séparateur de chemin . et le chemin distant selon une politique explicite ;
   - reconstruire une commande canonique à partir des arguments validés, avec échappement POSIX correct, avant l'appel à ssh.Session.Start ;
   - refuser les options inconnues, les options qui changent le mode d'exécution, les commandes multiples, les métacaractères non interprétables sans ambiguïté, les chemins non conformes et les formes qui masquent le chemin dans le flux (--secluded-args / -s) dans le premier incrément.
4. **N'autoriser aucun shell générique** : toute commande autre que le sous-ensemble rsync explicitement admis reste refusée. Le mode daemon rsync://, les tunnels arbitraires, les options --rsync-path libres et les commandes distantes personnalisées restent hors périmètre.
5. **Enregistrer avant d'exécuter** : avant session.Start, le Command Recorder doit acquitter un événement contenant au minimum l'identité de session, le sens, la cible, le chemin distant validé, la version/les options rsync reconnues lorsqu'elles sont disponibles et le fait qu'il s'agit d'un transfert rsync. En cas de refus ou d'absence d'acquittement, le processus distant ne démarre pas et aucun octet de transfert n'est relayé.
6. **Enregistrer le résultat** : à la fin, écrire un événement de clôture indiquant le statut de sortie, la durée et les compteurs d'octets reçus/envoyés par le proxy. Le flux doit être relayé en streaming, avec limites de débit/temps et annulation immédiate sur révocation, expiration ou erreur fatale.
7. **Ne pas prétendre à une inspection fichier par fichier dans le premier incrément** :
   - les compteurs et empreintes éventuelles du flux sont des métriques du flux rsync encodé au niveau applicatif, jamais des tailles ou SHA-256 des fichiers ;
   - les noms, attributs, suppressions et résultats par fichier ne sont annoncés que si un décodeur rsync versionné les extrait et les fait acquitter avant les octets correspondants ;
   - aucune capture du contenu des fichiers n'est conservée par défaut.
8. **Préserver les invariants existants** :
   - secret cible obtenu uniquement dans le chemin de données du proxy, jamais dans le control plane (ADR-0003) ;
   - clé d'hôte cible vérifiée avant authentification (ADR-0039 et ADR-0048) ;
   - session admise, enregistrée ou refusée ; révocation et expiration coupent le flux (ADR-0008, ADR-0018) ;
   - événements de transfert échappés, bornés et associés à la session ; l'échec d'enregistrement avant démarrage bloque le transfert (ADR-0008, ADR-0025, ADR-0068) ;
   - aucun accès direct à la cible n'est ajouté au client : l'unique connexion cible reste celle établie par le SSH Proxy.
9. **Activer la fonctionnalité par défaut uniquement après validation de bout en bout** avec des versions rsync déclarées, clients OpenSSH réels et cible SSH réelle. Tant que les tests ne sont pas verts, rsync reste refusé et la documentation doit le dire.

## Contrat de première version

| Élément | Contrat |
|---|---|
| Transport | SSH session channel, requête exec |
| Commande distante | Sous-ensemble validé de rsync --server |
| Upload | --server sans --sender |
| Download | --server --sender |
| Données | Flux binaire bidirectionnel, streaming, sans shell interactif |
| Audit préalable | Sens, chemin distant validé, options reconnues, session et cible |
| Audit final | Statut de sortie, durée et octets par direction |
| Enregistrement | Obligatoire selon ADR-0008 ; refus avant démarrage si non acquitté |
| Non inclus | rsync://, daemon, --rsync-path libre, --secluded-args, inspection fichier par fichier et capture du contenu |

Les noms des événements d'audit et leurs champs exacts seront fixés dans les contrats du SSH Proxy/Command Recorder au moment de l'implémentation, sans introduire une nouvelle API publique si le mécanisme RecordEvent existant suffit.

## Conséquences

### Positives

- Les opérations rsync distantes passent par le même point de contrôle et d'audit que les autres sessions SSH.
- Les transferts volumineux et différentiels sont relayés en streaming, sans bufferiser les fichiers en mémoire.
- Le périmètre exec reste une allow-list fermée, sans ouverture d'un shell arbitraire.
- Les administrateurs ne reçoivent jamais le secret de la cible.

### Limites et coûts

- La première version ne fournit pas la même visibilité par fichier que SFTP/SCP : elle audite l'intention et le résultat global du transfert.
- Les options et syntaxes rsync évoluent ; la grammaire admise doit être versionnée, bornée et testée contre plusieurs versions supportées.
- Le support de chemins contenant espaces ou caractères spéciaux exige un tokenizer et un échappement testés ; aucune interprétation shell approximative n'est acceptable.
- La reprise après interruption dépend du comportement de rsync et des options autorisées ; elle doit être validée, pas supposée.
- Les compteurs de flux ne prouvent ni le nombre d'octets écrits sur disque ni l'intégrité finale des fichiers.
- Le protocole daemon rsync:// et les redirections de chemin personnalisées ne sont pas couverts.

## Plan de validation requis avant activation

1. Tests unitaires positifs : upload, download, chemins relatifs/absolus autorisés, options supportées, tokenizer et reconstruction canonique.
2. Tests négatifs : sh -c, --rsync-path, --secluded-args, options inconnues, injection par guillemets, substitutions, séparateurs, nouvelles lignes, chemins .., commandes multiples et arguments surdimensionnés.
3. Tests d'intégration avec deux versions rsync supportées au minimum et un serveur OpenSSH réel : fichier simple, arborescence, delta après modification, suppression si autorisée, compression, gros fichier, interruption et reprise.
4. Tests d'ordre : événement de démarrage acquitté avant session.Start ; aucun octet envoyé si l'acquittement échoue ; événement de fin écrit avec le code de sortie réel.
5. Tests de sécurité et de résilience : limites mémoire, débit, durée, backpressure, annulation, révocation, expiration, cible à clé d'hôte incorrecte, recorder indisponible, fuzzing du tokenizer et des options.
6. Mise à jour de docs/security/known-limitations.md, docs/administration/privileged-accounts.md, docs/roadmap.md et des exemples uniquement après les validations correspondantes.

## Mise en œuvre (6 décembre 2026)

- **Grammaire** (`sshcodec.ParseRsyncCommand`, `rsync.go`) : `rsync --server [--sender] -<drapeaux>[e<capacités>] [options longues] . <chemin>`.
  - Le découpage est fait sur des espaces simples. Une barre oblique inverse n'est admise que devant une espace : c'est ainsi que rsync ≥ 3.2.4 protège un chemin. Les guillemets, les métacaractères, les caractères de contrôle et l'UTF-8 invalide sont refusés, ainsi qu'une commande de plus de 4096 octets.
  - Drapeaux courts admis : `vqlogDtprzcnHAXuSWxdROJEkKLmyIi`, chacun une fois au plus. `s` (`--secluded-args`), `b` (sauvegardes) et `T` (répertoire temporaire) sont refusés.
  - Les capacités qui suivent `e` sont un numéro de protocole facultatif, un point, puis des lettres.
  - Options longues : une liste fermée, valeur vérifiée pour chacune (`--delete*`, `--partial`, `--inplace`, `--append`, `--compress-level=0..9`, `--bwlimit=<chiffres>`, `--log-format=X`…).
  - Tout ce qui nomme un autre fichier sur la cible est refusé : `--log-file`, `--temp-dir`, `--partial-dir`, `--backup-dir`, `--*-dest`, `--files-from`. `--remove-source-files` et `--rsync-path` aussi, puisqu'une autre commande que `rsync` est refusée.
  - Le chemin : un seul, alphabet `a-z A-Z 0-9 ._/-+@~,=:` plus l'espace, sans composant `..`, sans `-` ni `~` en tête, 1024 octets au plus.
  - La cible exécute une ligne **canonique**, chaque mot entre apostrophes : `'rsync' '--server' … '.' '<chemin>'`.
- **Relais** (`codec.go`, `ModeRsync`) :
  - `rsync upload to|download from "<chemin>" (options …)` est acquitté **avant** `session.Start`. Sans acquittement, la cible ne démarre pas et aucun octet n'est relayé.
  - Le flux est relayé tel quel et compté dans chaque sens. L'erreur standard de la cible va au client.
  - À la fin, `… ended: exit <statut>, <durée>, stream <n> bytes client to target, <m> bytes target to client` est acquitté **avant** que le client reçoive le statut. Si cette fin ne peut pas être enregistrée, le client reçoit 255 au lieu de 0.
  - Révocation et expiration coupent la connexion à la cible, comme pour une autre session.
- **Preuves** :
  - Tests de grammaire : 19 commandes capturées de vrais clients rsync, et 70 formes refusées. Fuzzing (`FuzzParseRsyncCommand`) : 146 000 exécutions, aucune ligne acceptée ne contient hors apostrophes autre chose que des espaces.
  - Tests d'ordre au niveau du codec : enregistrement, puis `exec`, puis fin avec le vrai statut ; un refus d'enregistrement fait que la cible ne voit aucun `exec`.
  - Mutations : 19 sur 20 tuées. La survivante est le filtre des métacaractères du découpage, une défense en profondeur que les vérifications suivantes couvrent : mutant équivalent, dit dans le code.
  - `transfer_flow_test.go` : rsync à travers huit processus réels.
  - `rsync_interop_test.go` (`make test-rsync-interop`, dans le workflow d'intégration) : un **vrai sshd OpenSSH** en Docker, sur Debian bookworm (rsync 3.5.0, protocole 32) et sur Alpine 3.21 (rsync 3.5.2, protocole 33), avec le client rsync 3.2.8 (protocole 31). Le scénario couvre :
    - un envoi d'arborescence avec un chemin contenant une espace ;
    - un delta : 7 045 octets envoyés pour un fichier de 1,9 Mo modifié ;
    - une réception compressée ;
    - un échec réel (statut 23), rendu au client et enregistré ;
    - quatre refus (`--rsync-path`, `-s`, `--log-file` passé par `--remote-option`, `..`), sans aucune trace sur la cible ;
    - la relecture par l'auditeur.
  - Contre-épreuve : sans l'acceptation dans `ssh_server.go`, l'envoi échoue (statut 255).
- **Révocation et reprise** (6 décembre 2026, deuxième lot), sur les deux cibles OpenSSH réelles :
  - un envoi de 24 Mio aléatoires, ralenti à 1 Mo/s, est coupé par la terminaison de la session (`DELETE /sessions/{id}`) ;
  - le client échoue 6 à 13 ms après (statut 255) ;
  - la cible garde ce que `--partial` a reçu (environ 3 Mio) ;
  - la session terminée ne donne plus de ticket ;
  - une nouvelle session reprend : 22,0 Mo envoyés au lieu de 25,2, et le SHA-256 du fichier sur la cible est le bon.
- **Défaut trouvé et corrigé** : coupé, un transfert n'avait que sa ligne de début. Sa fin était écrite sur le contexte de la session, déjà annulé.
  - Elle est maintenant écrite sur un contexte à elle, borné à 2 s : `rsync upload to "…" cut by the end of the session, after <durée>, stream <n> bytes client to target, <m> bytes target to client`. Il n'y a pas de statut de sortie, puisque le rsync de la cible a été arrêté et non terminé.
  - Le vrai Command Recorder accepte cette ligne après la terminaison. L'auditeur lit environ 3 Mo partis avant la coupure.
  - Test rouge d'abord, au niveau du codec : `TestRsync_ACutTransfer_ItsEndIsStillRecorded_SaidCut`, avec un enregistreur qui refuse un contexte annulé, comme le vrai.
- **Très gros fichier** (7 décembre 2026, troisième lot), sur la cible Debian :
  - 2 Gio incompressibles (AES-CTR) envoyés en 37,7 s (57 Mo/s) puis récupérés en 40,1 s (54 Mo/s), à travers le proxy, sur une machine de développement (WSL) ; SHA-256 juste des deux côtés ;
  - les fins enregistrées comptent au moins 2 Gio de flux dans chaque sens ;
  - **la mémoire résidente maximale du proxy** (`VmHWM`) passe de 16 à 22 Mio : la même croissance de 6 Mio pour 256 Mio et pour 2 Gio. Le proxy relaie en flux, sans garder le fichier. Le test échoue au-delà de 64 Mio de croissance ;
  - contre-épreuve : une limite abaissée à 1 Mio fait échouer le test ;
  - la taille se règle par `RSYNC_LARGE_BYTES`. En CI, le scénario ajoute environ 110 s au workflow d'intégration et demande environ 6 Gio de disque.
- **Écart au plan de validation** qui reste : pas de limite de débit propre au proxy (`--bwlimit` reste celui du client). C'est [ADR-0172](0172-le-proxy-ssh-borne-le-debit-de-chaque-session.md), accepté et mis en œuvre le 7 décembre 2026 : la limite se pose par `SSH_SESSION_MAX_BYTES_PER_SECOND`.
- **Limites, comme le prévoit le § 7** : aucun nom de fichier, aucune taille ni empreinte par fichier ; les compteurs sont ceux du flux encodé. Les chemins non ASCII sont refusés, comme pour `scp` (renversable). rsync est accepté pour toute session SSH : aucune politique par compte, comme SFTP et SCP.

## Alternatives envisagées

- **Autoriser toutes les commandes SSH exec** : rejeté, car cela transforme le proxy en shell distant et contourne la politique d'allow-list.
- **Lancer rsync dans un shell local au proxy** : rejeté, car cela déplace l'exécution et les privilèges hors de la cible et crée un second chemin d'accès.
- **Traiter le flux rsync comme SCP** : rejeté, car les formats de contrôle et de données sont différents.
- **Implémenter immédiatement un décodeur complet du protocole rsync** : différé ; sa complexité/versionnalité ne doit pas bloquer un premier transport contrôlé, mais l'absence de visibilité par fichier doit rester explicite.
- **Supporter rsync:// dès le départ** : rejeté pour ce périmètre ; il s'agit d'un protocole et d'une surface d'exposition distincts.

## Références

- [ADR-0003 — Les secrets ne traversent jamais le control plane](0003-les-secrets-ne-traversent-jamais-le-control-plane.md)
- [ADR-0008 — Enregistrer ou refuser](0008-enregistrer-ou-refuser-une-session-qui-ne-peut-pas-etre.md)
- [ADR-0018 — Terminaison effective d'une session](0018-rendre-la-terminaison-reelle-cote-proxy-le-broker-fait.md)
- [ADR-0025 — Forme et taille des événements d'audit](0025-l-audit-service-ne-prend-dans-la-trace-que-ce-qu-un-emetteur.md)
- [ADR-0038 — SFTP et SCP à travers le proxy](0038-sftp-et-scp-a-travers-le-proxy-chaque-transfert-est.md)
- [ADR-0039 — Clé d'hôte épinglée](0039-la-cle-d-hote-de-chaque-cible-est-epinglee-au-vault-et.md)
- [ADR-0048 — Autorité de certificats SSH](0048-une-cible-peut-etre-reconnue-par-une-autorite-de-certificats-ssh.md)
- [ADR-0068 — Détails d'audit bornés et protégés](0068-les-details-d-un-evenement-d-audit-sont-bornes-et-proteges-par-le-hash.md)
- [Limites connues](../security/known-limitations.md)
- [Documentation des comptes privilégiés](../administration/privileged-accounts.md)
