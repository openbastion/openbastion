# ADR-0189 — PostgreSQL n'accepte du réseau que TLS, et chaque service le vérifie par son nom

**Statut** `Accepté` · 10 décembre 2026 · referme une limite écrite dans ADR-0033 et dans `deploy/docker-compose/README.md`. Mis en œuvre dans la même PR. Accepté par Bony Kiss le 10 décembre 2026 (« Oui, ADR-0189 accepté »).

**Contexte** — Dans le déploiement Compose, tous les services se parlent en mTLS (ADR-0010, ADR-0033), sauf avec PostgreSQL. Les huit `DATABASE_URL` portaient `sslmode=disable`, et ADR-0033 l'avait écrit comme limite : « acceptable pour un hôte unique ». Conséquences sur le réseau interne :

- chaque service envoie à `postgres:5432` son rôle et sa preuve SCRAM, puis toutes ses requêtes et leurs résultats, en clair. Cela comprend les métadonnées de session, la chaîne d'audit et les enveloppes chiffrées du coffre ;
- un conteneur compromis sur ce réseau, ou tout ce qui peut répondre au nom `postgres`, lit ce trafic ou se fait passer pour la base. Aucun service ne vérifie à qui il parle, alors qu'il le fait pour tous ses autres pairs ;
- les autres conteneurs du même réseau n'ont pas besoin de la base, mais rien ne les empêche de s'y connecter sans chiffrement.

**Décision**

1. **Une identité `postgres`** dans l'autorité interne : `mtls.PostgreSQL`, ajoutée à `pki.StandardServices`. Son certificat porte, comme les autres, le SAN URI SPIFFE et les noms DNS `postgres` et `localhost`. Le job `pki` le copie dans `/pki/postgres/`, propriété de l'utilisateur 999 (celui du serveur dans l'image), clé en mode `0600`. PostgreSQL refuse une clé lisible par d'autres.
2. **Le serveur** démarre avec `ssl=on`, ce certificat et `ssl_min_protocol_version=TLSv1.3`. Son `pg_hba.conf` (`deploy/docker-compose/postgres/pg_hba.conf`) admet :
   - `local all all trust` : la socket Unix, interne au conteneur, comme dans l'image d'origine. Les scripts d'initialisation et `postgres-start.sh` (ADR-0188) l'utilisent ;
   - `hostssl all all all scram-sha-256` : le réseau, en TLS seulement ;
   - `host all all all reject` : toute connexion réseau sans TLS est refusée avant l'authentification.
3. **Chaque service** se connecte en `sslmode=verify-full&sslrootcert=/pki/ca.pem`. Il vérifie que le certificat est émis par l'autorité interne et qu'il est valide pour le nom `postgres`. Une autre autorité, un autre nom ou un serveur sans TLS : la connexion échoue (fail-closed).
4. **Renouvellement** : le job `pki` renouvelle les certificats à chaque `up` (ADR-0033). Les services Go les rechargent d'eux-mêmes (`pkg/mtls`), mais PostgreSQL ne relit le sien qu'au démarrage ou sur `SIGHUP`. `postgres-start.sh` surveille donc une empreinte du certificat et de la clé (contenu, propriétaire, mode), relevée toutes les 60 s. Il envoie `SIGHUP` quand l'empreinte a changé puis est restée la même pendant un relevé entier. Une copie à moitié écrite n'est jamais rechargée, et une clé pas encore rendue à PostgreSQL non plus. Un rechargement qui ne peut pas lire les fichiers garde l'ancien certificat, et le changement suivant d'empreinte relance un rechargement.
5. **`postgres` dépend de `pki`** (terminé avec succès) : sans certificat, il ne démarre pas.
6. **Base44 ne change pas** : sa base de prévisualisation, aux mots de passe de développement écrits dans le fichier compose, reste en clair sur son réseau.

**Conséquences**

- (+) Mesuré sur PostgreSQL 16, avec le certificat émis par `openbastion-pki` et ce `pg_hba.conf` :
  - le pilote des services (`lib/pq`, `openPool`) en `verify-full` se connecte en TLS 1.3 ;
  - `sslmode=disable` est refusé (« pg_hba.conf rejects connection … no encryption ») ;
  - un certificat d'une autre autorité donne « unknown authority » ;
  - un autre nom d'hôte donne « valid for postgres, localhost, not wrongname » ;
  - `pg_isready`, le contrôle de santé, reste vrai : il ne s'authentifie pas.
- (+) Le renouvellement est mesuré avec le numéro de série servi (`openssl s_client -starttls postgres`) et la boucle de `postgres-start.sh`, à intervalle réduit :
  - certificat renouvelé : le nouveau numéro est servi, et `verify-full` passe en TLS 1.3 ;
  - copie tronquée laissée en place : l'ancien certificat reste servi et les connexions passent ; une fois la copie réparée, le nouveau est servi ;
  - clé illisible pour PostgreSQL pendant plusieurs relevés, puis rendue : le rechargement échoue une fois, puis le nouveau certificat est servi.
  - **Contre-épreuves** :
    - sans la boucle, le certificat renouvelé n'est pas servi tant qu'aucun `SIGHUP` n'arrive ;
    - avec une empreinte limitée au contenu (mutant), la clé rendue plus tard n'est jamais rechargée, et l'ancien certificat reste servi.
- (+) `TestCompose_TheMVPJourneyOnARealDockerComposeStack`, sur Docker réel en CI :
  - aucune connexion de service à PostgreSQL n'est en clair, et elles sont en TLS 1.3 (`pg_stat_ssl`) ;
  - depuis un autre conteneur, sans TLS : refus ; en `verify-full` : connexion ;
  - après un nouveau passage du job `pki`, PostgreSQL sert le certificat renouvelé (numéro de série), et `verify-full` passe encore ;
  - le volume `/pki` contient l'identité `postgres`.
- (−) **Non joué ici** : l'image réelle et la pile Compose (Docker absent du sandbox). Seule la CI les joue. Le test lit les numéros de série avec le binaire `openssl` de l'image PostgreSQL. Je suppose qu'il y est, tiré sous Debian par `postgresql-common` via `ssl-cert`, sans l'avoir vérifié : la CI le confirme ou le dément.
- (−) **Le client n'est pas authentifié par certificat** : un service prouve son rôle par mot de passe SCRAM, dans le canal TLS vérifié. Un mot de passe volé reste utilisable depuis le réseau interne.
- (−) Le renouvellement prend jusqu'à deux relevés (120 s) après le passage du job `pki`. Les certificats durent 720 h : l'écart est sans effet. Si `up` n'est pas relancé avant l'expiration, PostgreSQL expire avec tous les autres services, comme aujourd'hui.
- (−) `postgres-start.sh` reste le processus 1 et garde un fils de surveillance, qui lit la clé privée du serveur. Il tourne dans le même conteneur, avec les mêmes droits.
- (−) Base44 reste en clair (point 6).

**Alternatives envisagées**

- **Garder le clair et isoler le réseau** : un réseau Compose propre à la base ne change rien pour les services qui doivent l'atteindre, et ce sont eux qui transportent les secrets ; écarté.
- **Certificat client exigé (`hostssl … cert`, `clientcert=verify-full`)** : il faudrait relier chaque identité SPIFFE à un rôle PostgreSQL (`pg_ident.conf`), et donner à `lib/pq` le certificat et la clé de chaque service. C'est un second facteur utile, mais un changement de plus pour chaque service. Il reste possible, au-dessus de cette décision.
- **`sslmode=require`** : chiffre sans vérifier le serveur ; un usurpateur sur le réseau recevrait encore la preuve SCRAM ; écarté.
- **Redémarrer PostgreSQL à chaque passage du job `pki`** : Compose ne recrée pas un service dont seule une dépendance a tourné, et un redémarrage coupe toutes les connexions ; écarté au profit du `SIGHUP`, sans coupure.
