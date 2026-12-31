# Politique d'enregistrement

Chaque proxy lit `RECORDING_POLICY` :

| Valeur | Comportement |
|---|---|
| `required` (défaut) | Une session qui ne peut pas être enregistrée n'a pas lieu : refusée si le Command Recorder n'est pas prêt, terminée si une commande n'a pas pu y être enregistrée (la commande n'est alors **pas** exécutée sur la cible). |
| `best-effort` | La session continue si l'enregistrement échoue ; des commandes sont perdues. **Développement uniquement.** Le proxy le signale par un avertissement au démarrage. |

En mode `required`, `RECORDER_URL` (adresse du Command Recorder) est obligatoire : sans elle, le proxy refuse de démarrer. Une valeur de `RECORDING_POLICY` inconnue est une erreur fatale, pas un repli. Le recorder expose `GET /healthz` (le processus tourne) et `GET /readyz` (il pourrait écrire : base joignable et inscriptible) ; c'est `/readyz` que doivent sonder l'orchestrateur et la supervision, car un recorder dont la base est passée en lecture seule est « vivant » mais bloque en pratique tous les accès privilégiés.

**Lire un enregistrement SSH** : le proxy enregistre ce que l'opérateur tape, pas ce que le shell exécute. L'entrée `[keys the proxy cannot follow were used: the command run may differ]` signale une ligne passée par l'historique, la complétion ou un déplacement du curseur : le texte qui la précède, s'il y en a un, peut différer de la commande exécutée. Elle apparaît aussi pendant l'usage de `vi` ou `less`, sans rien d'anormal. Avant le 25 décembre 2026, une commande rappelée sans rien taper ne laissait aucune entrée.

`[given up before it was recorded, and not run: …]` : l'enregistrement ne répondait pas, et l'opérateur a abandonné la commande (ADR-0245). Elle n'a pas été exécutée, que la commande elle-même figure ou non juste avant. Vaut aussi pour un shell Kubernetes.

`[the client left before this was recorded, and it did not reach the target: …]` : la même chose pour un transfert SFTP, SCP ou rsync, dont le client s'est fermé pendant l'attente (ADR-0246). `… and its content went through, its end did not: …` : le contenu du fichier était déjà passé, seule sa fermeture n'a pas été transmise.

## Sessions de base de données (ADR-0237)

Chaque requête est enregistrée **mot pour mot**, chiffrée, avant de partir vers la base ; son issue l'est avant que le résultat soit montré. Celles de l'explorateur aussi.

- **L'issue** dit : terminée, refusée par la base, arrêtée, non envoyée ou inconnue ; la durée ; le nombre de lignes ; le code d'erreur SQL. Le message de la base n'y est jamais : il peut citer des données.
- **Les données lues ne sont pas enregistrées.** On sait quelle requête a été faite et combien de lignes elle a rendues, pas lesquelles.
- **Un secret écrit dans une requête est enregistré**, chiffré, comme dans une commande SSH.
- **« Issue inconnue »** : la connexion s'est perdue après l'envoi. La requête a pu s'exécuter ; vérifiez sur la base.
- **« Non envoyée »** : la requête a été arrêtée avant d'atteindre la base, par exemple pendant qu'elle attendait le retour de l'enregistrement, 30 secondes au plus (ADR-0245). Une dernière requête **sans issue** a pu s'exécuter ou non : la session s'est terminée avant que l'un ou l'autre soit écrit ; vérifiez sur la base.
- Une session garde 10 000 requêtes et 32 Mio de texte au plus. Au-delà, il faut une autre session.
- **Un client natif** (`psql`, `mysql`, DBeaver, `redis-cli`, `mongosh`, `sqlcmd` ; ADR-0139) est enregistré de la même façon. Une commande Redis ou MongoDB est écrite avec ses valeurs ; pour MongoDB, c'est la commande que le client envoie, en JSON étendu, et non le JavaScript tapé dans `mongosh`. D'une requête préparée, on garde le texte, pas les valeurs de ses paramètres ; de même, l'appel d'une procédure SQL Server par un pilote dit son nom et ses paramètres, pas ce qu'ils valent. « Non envoyée » avec le code `not_executed` : elle a été préparée avec ses valeurs, puis abandonnée avant d'être exécutée.
- `RECORDING_POLICY` ne s'applique pas ici : l'enregistrement est toujours exigé.

La relecture, ses droits et son audit sont ceux des sessions SSH, comme [la recherche](audit-and-compliance.md) (`GET /recordings/search`).

## Sessions Kubernetes (ADR-0238)

Même enregistrement que le terminal SSH : chaque ligne est chiffrée et acquittée avant que l'Entrée parte vers le pod. La première entrée dit où le shell s'est ouvert. `RECORDING_POLICY` ne s'applique pas : l'enregistrement est toujours exigé.

- **Ce qu'un script lance n'est pas enregistré**, seulement la ligne qui l'a lancé.
- **Une ligne refusée par la politique de commande** est enregistrée, suivie d'une marque de refus : elle n'a pas été exécutée.
- **Pour rapprocher les deux journaux** : l'audit du cluster porte l'identifiant de session dans son `auditID` et dans l'agent client.
- **`session.process_may_remain`** : la session est coupée, mais le cluster n'a pas confirmé la fin du shell. Un programme peut tourner encore dans le pod et le conteneur nommés. Seul le cluster peut l'arrêter.

## Enregistrement graphique (ADR-0070)

Le Video Recorder est un service séparé. Il stocke des segments d'images PNG chiffrés dans un stockage objet S3-compatible et leurs métadonnées dans PostgreSQL. La clé de données est enveloppée par Transit en déploiement ; une KEK locale explicite n'est admise que pour le développement. Authorization décide `recording:session:read` et l'Audit Service reçoit `recording.read` avant chaque segment servi.

Le contrat d'ingestion gRPC bidirectionnel est réservé à l'identité mTLS `rdp-vnc-proxy`, qui enregistre les sessions VNC, et RDP sauf si `RDP_ENABLED=false` (allumé par défaut depuis le 13 novembre 2026, ADR-0088). En RDP comme en VNC, le pointeur est dessiné dans chaque image enregistrée, avec la forme que la cible lui donne et à la position de l'opérateur (`SCREEN_DRAW_POINTER`, allumé par défaut, ADR-0091). L'auditeur voit donc où l'opérateur a pointé et cliqué. Éteint, l'enregistrement est sans pointeur. Les enregistrements antérieurs n'en ont pas. En RDP comme en VNC, `SCREEN_PARTIAL_FRAMES` (allumé par défaut, ADR-0092 ; `false` pour des images entières) enregistre, entre deux images clés, seulement les rectangles qui changent. Contre Windows, cela divise par 20 à 300 le volume enregistré en frappe ou quand seul le pointeur bouge. Une image clé revient au moins toutes les 10 s ou 300 images : la relecture se positionne n'importe où en repartant de l'image clé qui précède. Le replay REST est disponible via `GET /sessions/{sessionId}/recording/video/segments/{firstSequence}`. L'Admin UI le relit dans la page « Enregistrements » (« Relire l'écran ») : les images dans l'ordre, au rythme enregistré (écarts bornés entre 40 ms et 2 s, vitesse ×1, ×2 ou ×4), image par image ou par le curseur. Les segments sont lus au fil de la relecture, jamais d'avance au-delà de cinq images, et chacun est un événement `recording.read` au nom de l'auditeur. La relecture s'arrête au-delà de 256 Mio chargés, sur un segment invalide (PNG, horodatage, nombre d'images) ou sur un refus, et dit si l'enregistrement a été scellé ou interrompu. En RDP, `SCREEN_RESIZE` (allumé par défaut depuis le 13 novembre 2026, ADR-0095) laisse l'opérateur redimensionner le bureau de la cible à la taille de sa fenêtre : chaque redimensionnement est enregistré comme une image clé de la nouvelle taille, et l'auditeur voit le bureau changer de taille au même moment. En RDP, `SCREEN_CLIPBOARD` (allumé par défaut depuis le 13 novembre 2026, `false` pour le fermer, ADR-0096) ouvre le presse-papiers, texte seulement, dans les sens que la session a reçus du Broker (`clipboard:to-target:<compte>`, `clipboard:from-target:<compte>`, refusés par défaut). Chaque transfert est limité à 10 par minute et par session. Il est audité (`session.clipboard` : le sens, la taille et l'empreinte SHA-256, jamais le texte), puis enregistré dans la suite des images (codec `clipboard-text-v1`, chiffré avec la session) et acquitté avant d'être livré. Un transfert refusé (borne, audit indisponible, texte hors contrat) est audité en échec, et la session continue. Le texte est dans l'enregistrement : un mot de passe collé y sera, chiffré (voir ADR-0097 pour la saisie sans enregistrement). La relecture parcourt ces entrées sans changer l'écran ; elle les montrera à l'incrément 4. En RDP, `SCREEN_RDPGFX` (allumé par défaut, ADR-0101) propose à la cible le pipeline graphique. Une cible qui l'ouvre dessine son écran en 32 bpp, sans stratégie de sa part. Ses images sont décodées par le proxy (ClearCodec, NSCodec, RemoteFX progressif, ce dernier avec perte), et c'est l'image décodée qui est montrée et enregistrée, à l'identique.

En RDP, l'écran passe par le pipeline graphique (`SCREEN_RDPGFX`, allumé par défaut depuis le 20 novembre 2026, ADR-0101) : codecs sans perte, et RemoteFX progressif enregistré tel qu'il a été montré. Le proxy convertit ses trames en images ordinaires : l'enregistrement, la relecture et les images partielles ne changent pas. `SCREEN_RDPGFX=false` revient, pour toutes les sessions du proxy, aux mises à jour bitmap de l'ancien protocole. À la fermeture d'une session, le proxy journalise si la cible a ouvert le pipeline et combien de trames il a portées.

Pour l'installation Compose, les services SeaweedFS et Video Recorder sont activés par `--profile recording`. Le profil requiert un Transit HTTPS joignable, `VIDEO_RECORDER_TRANSIT_ADDR`, `VIDEO_RECORDER_TRANSIT_KEY`, un fichier de jeton lisible par l'UID 65532 en mode 0400 (`VIDEO_RECORDER_TRANSIT_TOKEN_FILE`) et le certificat CA (`VIDEO_RECORDER_TRANSIT_CA_FILE`). `deploy/docker-compose/init.sh` génère les identifiants S3 dédiés, limités aux objets du bucket des enregistrements ; SeaweedFS crée ce bucket à son propre démarrage, et seul son S3 est joignable depuis le réseau (ADR-0187). Le profil de prévisualisation Base44 utilise au contraire une KEK de développement explicite.

## Qui a saisi (ADR-0206)

À la relecture d'un écran RDP ou VNC, `Auteurs des saisies` dit qui a produit la dernière entrée avant l'image affichée et liste les plages de saisie de la session : personne, qualité (demandeur, administrateur, OpenBastion), mode de prise en main, nombre d'entrées. Sur la cible, toutes s'exécutent sous le même compte ; seule cette trace les distingue.

`Exporter les auteurs (CSV)` crée un fichier avec les identifiants et les numéros d'entrée, sans rien de ce qui a été tapé. Le fichier est complet ou n'est pas créé (limite : 200 pages de lecture). Chaque page lue est un événement `recording.read` au nom du lecteur ; l'export n'a pas d'événement distinct.
