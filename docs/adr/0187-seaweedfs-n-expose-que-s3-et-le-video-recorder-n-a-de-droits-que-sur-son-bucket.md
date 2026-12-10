# ADR-0187 — SeaweedFS n'expose que S3 au réseau, et le Video Recorder n'a de droits que sur les objets de son bucket

**Statut** `Accepté` · 10 décembre 2026 · referme la limite « identité S3 `Admin` » de `docs/security/known-limitations.md`, et un écart plus large trouvé en la mesurant. Mis en œuvre dans la même PR. Accepté par Bony Kiss le 10 décembre 2026 (« Oui, ADR-0187 accepté »).

**Contexte** — Le profil Compose `recording` lance `weed server` (SeaweedFS 4.56), qui stocke les segments vidéo chiffrés.

La limite écrite était celle-ci : l'identité S3 du Video Recorder a `Admin`, parce qu'il crée son bucket au démarrage (`S3_CREATE_BUCKET=true`). Un Recorder compromis pouvait donc supprimer ou reconfigurer les buckets.

**Mesuré** le 10 décembre 2026, sur le binaire officiel 4.56, avec les options de Compose sans TLS :

- l'identité actuelle crée un bucket étranger (`200`) et le supprime (`204`) ;
- l'écart est plus large que la limite écrite. Master (9333), volume (8080) et filer (8888), avec leurs ports gRPC, écoutent sur l'adresse réseau du conteneur, et leurs API HTTP ne demandent **aucun identifiant**. Depuis une autre adresse, `DELETE /buckets/openbastion-recordings?recursive=true` sur le filer supprime le bucket et tous ses enregistrements (`204`).

En Compose, chaque service du réseau `internal` pouvait donc effacer toutes les vidéos, sans compromettre le Recorder. Les segments restent chiffrés : la confidentialité tient, mais la preuve disparaît. Invariants touchés : « enregistrer ou refuser », et l'intégrité de la preuve d'audit.

**Décision**

1. **Seul S3 écoute sur le réseau.** Master, volume et filer, HTTP et gRPC compris, n'écoutent que sur la boucle locale du conteneur : `-ip=127.0.0.1 -ip.bind=127.0.0.1`. S3 écoute sur toutes les interfaces : `-s3.ip.bind=0.0.0.0`. Il reste en HTTPS et vérifie toujours le certificat client (`-s3.tlsVerifyClientCert=true`).
2. **Le bucket est créé par SeaweedFS lui-même.** L'entrée du conteneur, `deploy/docker-compose/seaweedfs-start.sh`, procède ainsi :
   - elle lance `weed`, puis crée le bucket par `weed shell` (`s3.bucket.create`) sur la boucle locale ;
   - un bucket qui existe déjà est accepté ; un autre échec, ou deux minutes sans réponse du master, arrête le conteneur ;
   - `SIGTERM` est transmis à `weed`.
   Le nom du bucket, `SEAWEEDFS_BUCKET`, accepte de 3 à 63 caractères : minuscules, chiffres et tirets intérieurs. Le contrôle de santé exige que le bucket existe.
3. **Le Video Recorder n'a de droits que sur les objets de son bucket** : `Read:<bucket>`, `Write:<bucket>` et `List:<bucket>`, sans `Admin`. Il ne peut ni créer, ni supprimer, ni reconfigurer un bucket, et ne voit aucun autre bucket. `S3_CREATE_BUCKET` passe à `false` dans les deux fichiers Compose. Son `/readyz`, qui vérifie l'existence du bucket, reste permis.
4. **Mise à jour d'une installation existante** : le job de configuration réécrit `s3.json` à chaque `up`, et un bucket déjà présent est accepté. Aucun geste n'est demandé ; les données restent dans `seaweedfs-data`.

**Conséquences**

- (+) **Mesuré, avant / après**, sur le binaire 4.56 et avec la même sonde, en HTTP faute de certificats ici :
  - avant : création et suppression de buckets permises (`200`, `204`), et master, volume et filer joignables depuis le réseau (curl sort avec 0) ;
  - après : l'identité lit son bucket (`200`), mais ne crée pas de bucket étranger et ne supprime pas le sien (`403`, `403`). Le bucket existe toujours ensuite (`200`). Les six ports refusent la connexion depuis le réseau (curl sort avec 7). Une mauvaise clé reçoit `403`.
- (+) L'entrée a été éprouvée sur ce binaire, avec un HOME non inscriptible comme dans le conteneur en lecture seule :
  - premier démarrage : le bucket est créé ;
  - redémarrage : le bucket existant est accepté ;
  - `SIGTERM` arrête `weed` en 11 s, puis l'entrée elle-même ;
  - un nom de bucket invalide est refusé.
- (+) Le test Compose réel (`TestCompose_AVNCSession…`, joué par la CI) sonde la pile depuis un conteneur du réseau interne, avec les identifiants du Recorder :
  - les six ports refusent la connexion, alors que S3 reste joignable, ce qui sert de témoin ;
  - `HEAD` sur le bucket donne `200`, une création `403`, une suppression `403`, puis `HEAD` de nouveau `200`.
  Le parcours VNC du même test prouve que l'enregistrement s'écrit et se relit avec les droits restreints.
- (−) **Non joué ici** : la pile Compose elle-même (Docker absent du sandbox). Seule la CI la joue.
- (−) N'importe quel certificat de l'autorité interne passe le TLS de S3 ; ce sont les clés S3 qui séparent les droits. C'était déjà le cas.
- (−) Un processus qui obtient un shell dans le conteneur SeaweedFS garde tous les droits. La décision protège contre le réseau et contre le Recorder, pas contre SeaweedFS lui-même.
- (−) Le Recorder peut toujours écraser ou supprimer des objets de son bucket (`Write` comprend la suppression). Une rétention en écriture unique (WORM) serait une autre décision.

**Alternatives envisagées**

- **Garder `Admin` et séparer seulement le réseau** : le Recorder compromis garde le droit de tout supprimer ; écarté.
- **Une identité S3 `Admin` pour un job de création** : des identifiants administrateur de plus, dans `.env` ; `weed shell` sur la boucle locale n'en demande aucun ; écarté.
- **Les jetons JWT et le mTLS gRPC de SeaweedFS (`security.toml`)** : protègent master, volume et filer sans changer leur écoute, mais demandent des clés et des certificats de plus pour un service qui n'a pas à être joint. À reconsidérer pour un SeaweedFS en plusieurs nœuds, où ces ports doivent sortir du conteneur.
- **Un réseau Compose réservé à SeaweedFS et au Recorder** : retire les autres services, mais pas le Recorder, de la portée de master, volume et filer ; écarté au profit de la boucle locale.
