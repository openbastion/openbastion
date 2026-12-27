# ADR-0237 — Une base de données s'interroge depuis la console : le navigateur envoie une requête, et seul le Database Proxy parle à la cible

**Statut** `Accepté` · proposé et accepté le 26 décembre 2026 par le propriétaire du projet (« Accepter ADR-0237 »), avec les cinq propositions de fin de document ; incréments (a) à (d) mis en œuvre le même jour, (e) à (j) le 27 décembre 2026 ; étendu ce jour-là aux clients natifs des autres moteurs, (g) à (j), à la demande du propriétaire. Demande d'origine : (« rédige l'ADR du Database Proxy avec : SQL workbench in the console, Redis Workbench in the console, Mongo workbench, etc. ») · catégorie : Proxy base de données

**Contexte** — GAP-002 : aucune session ne peut s'ouvrir vers une base de données. ADR-0139 (accepté) cadre un proxy pour les clients PostgreSQL natifs, ADR-0140 (jamais accepté) ses contrats. Relevé dans le code le 26 décembre 2026 :

- `services/proxy/database-proxy` contient un décodeur PostgreSQL, un client SCRAM, des tickets et deux routes internes. Il n'a **ni binaire, ni écouteur, ni connexion à une cible, ni enregistrement**.
- Le Password Vault et le Session Broker ne connaissent que `ssh`, `rdp` et `vnc` ; tout autre protocole est refusé.
- Le terminal web (ADR-0201) et l'écran distant (ADR-0071) ont déjà résolu le rattachement d'un navigateur : cookie, ticket à usage unique, WebSocket relayé par la Gateway.

Un atelier dans la console ne demande pas de proxy « natif ». Le proxy n'a pas à imiter un serveur de base de données : il reçoit une requête, l'enregistre, l'exécute avec un pilote et rend un résultat. Le même parcours sert donc à plusieurs moteurs.

**Ce qui a été mesuré avant d'écrire** (PostgreSQL 16.16, MariaDB 10.11.14, Redis 7.0.15, dans le conteneur de développement ; non mesuré : MySQL, MongoDB, SQL Server)

| Question | Constat |
|---|---|
| Une transaction PostgreSQL en lecture seule suffit-elle ? | Non pour un compte à privilèges. `DELETE` caché dans un `WITH` ou un `EXPLAIN ANALYZE` est refusé, mais `COPY t TO PROGRAM '…'` **exécute une commande système** et `pg_read_file` lit un fichier du serveur |
| Peut-on sortir de cette transaction ? | Oui par `SET TRANSACTION READ WRITE`, si c'est la première instruction ; non si le proxy a déjà lu quelque chose. Un `COMMIT` dans un bloc `DO` ou une procédure est refusé |
| Et sur MariaDB ? | La lecture seule ne tient pas : `CREATE TABLE`, `SELECT … INTO OUTFILE` et `SET GLOBAL` passent |
| Plusieurs instructions en un message ? | PostgreSQL les refuse lui-même par le protocole étendu, sans analyse de notre part |
| Le pilote PostgreSQL `pgx` par défaut ? | Il **se replie en clair** si le serveur refuse TLS, et lit `PGSSLMODE` et `PGOPTIONS` dans l'environnement. Un `COPY … FROM STDIN` le bloque sans fin |
| Les autres pilotes par défaut ? | `go-redis` réessaie trois fois une commande, le pilote MongoDB réessaie les écritures ; celui de SQL Server suit une redirection donnée par le serveur (lu dans leur code) |
| L'éditeur CodeMirror sous notre politique de contenu ? | Ses styles sont bloqués dans la page ; ils s'appliquent dans un *shadow root*, sans rien assouplir. 130 Kio compressés |

ADR et invariants touchés : ADR-0003, ADR-0008, ADR-0018, ADR-0039, ADR-0115, ADR-0139, ADR-0201, ADR-0218, ADR-0222, ADR-0223, ADR-0236. Aucun n'est assoupli.

**Décision**

*Le parcours*

1. **Le navigateur n'a jamais de protocole de base de données en main.** Il envoie du texte ou une commande structurée. La Gateway relaie, le Database Proxy enregistre puis exécute, la cible répond au proxy. Aucune adresse, aucun compte ni aucune base ne vient du navigateur : tout vient du compte du Vault.
2. **Une session de base de données est une session comme les autres** : même demande, mêmes droits (`session:create`), mêmes approbations, conditions, réévaluation, échéance et terminaison. Le rattachement est celui d'ADR-0201 : `POST /sessions/{id}/connect` avec `transport: workbench`, ticket à usage unique, puis `/sessions/{id}/workbench` (sous-protocole `openbastion.workbench.v1`, messages JSON bornés). Le demandeur seul y accède.
3. **Un onglet est une connexion à la cible**, quatre au plus par session. Fermer l'onglet annule la transaction en cours. Aucune reconnexion automatique.
4. **Un seul service, des moteurs éteints par défaut.** Tous les moteurs vivent dans `database-proxy` ; `DATABASE_ENGINES` nomme ceux qu'une instance sert (vide : aucun). Une installation peut ainsi isoler un moteur dans ses propres instances.

*Les ateliers*

5. **Trois ateliers, un par famille**, dans un paquet partagé `web/packages/workbench` (comme l'écran distant, ADR-0162), servi par le User Portal et par l'Admin UI :

   | Atelier | Moteurs | Ce qu'il offre |
   |---|---|---|
   | SQL | PostgreSQL, puis MySQL et MariaDB, puis SQL Server | arborescence des schémas, éditeur avec complétion, grille de résultats, structure d'une table, plan d'exécution, transaction ouverte et fermée par des boutons |
   | Redis | Redis, Valkey | parcours des clés par préfixe avec `SCAN`, vue selon le type (chaîne, hash, liste, ensemble, flux), durée de vie, ligne de commande |
   | MongoDB | MongoDB | bases et collections, recherche par filtre, projection et tri, étapes d'agrégation, index, plan |

   L'atelier MongoDB prend du JSON étendu, **pas du JavaScript** : ce n'est pas `mongosh`.
6. **L'explorateur n'est pas un canal à part.** Ses lectures sont des requêtes fixes, écrites dans le proxy, enregistrées comme les autres. Modifier une cellule ou une clé écrit une requête, la montre, et ne l'exécute qu'après confirmation.
7. **Le résultat est une donnée hostile** : affiché comme texte, jamais comme HTML, sans lien actif. Les grands entiers et les décimaux voyagent en texte pour ne pas être arrondis.

*Ce qui part vers la cible*

8. **Enregistrer, puis exécuter** (ADR-0008). Chaque requête est acquittée par le Command Recorder avant de partir, et son issue avant que le résultat soit montré. Sans acquittement de la requête, elle ne part pas. Sans acquittement de l'issue, le résultat n'est pas montré et la session est coupée.
9. **Le texte de la requête est enregistré, chiffré ; les résultats ne le sont pas.** C'est l'ADR que le point 5.3 d'ADR-0139 demandait avant toute capture du texte. L'enregistrement réutilise les entrées du Command Recorder : chiffrement par session, chaîne d'intégrité et points de contrôle (ADR-0218), relecture auditée, recherche (ADR-0080). Une entrée porte un type, `statement` ou `outcome`, couvert par la chaîne. L'issue contient l'état, la durée, le nombre de lignes et le code d'erreur du moteur, jamais son message, qui peut citer des données.
10. **Une requête par message, et c'est la cible qui le garantit** : protocole étendu de PostgreSQL, instructions multiples désactivées pour MySQL. Pour SQL Server, qui les accepte, le lot entier est une seule entrée. L'éditeur découpe pour le confort ; le proxy ne s'y fie pas.
11. **Aucun nouvel essai.** Si la connexion casse après l'envoi d'une requête, l'issue est `unknown`, dite à l'opérateur. Les nouveaux essais des pilotes sont coupés.
12. **Refusé** : `COPY … FROM STDIN` et `TO STDOUT`, `LOAD DATA LOCAL`, `MONITOR`, `SUBSCRIBE`, commandes Redis bloquantes, `AUTH`, `HELLO`, `RESET`, `CLIENT REPLY`, tunnel, adresse libre.

*Lecture seule ou écriture*

13. **Chaque compte porte un mode : `read_only`, par défaut, ou `read_write`.** Le mode est figé à la connexion et affiché en permanence. Le changer demande un droit propre (`vault:account:database-mode`) et s'écrit à l'audit avant d'avoir effet.
14. **`read_only` ne repose pas sur une lecture du SQL**, que les mesures ci-dessus contournent. À l'ouverture, le proxy vérifie le compte sur la cible et **refuse la connexion s'il peut trop** :

    | Moteur | Exigé | En plus |
    |---|---|---|
    | PostgreSQL | ni superutilisateur, ni membre, même indirect, d'un rôle qui lit, écrit ou exécute sur le serveur | chaque requête dans une transaction en lecture seule, déjà utilisée par le proxy avant elle |
    | MySQL, MariaDB | que des privilèges d'une liste fermée de lecture | transaction en lecture seule |
    | SQL Server | que des permissions d'une liste fermée de lecture | — |
    | Redis | — | liste fermée de commandes de lecture, tenue par le proxy ; `KEYS` et les scripts n'y sont pas |
    | MongoDB | — | liste fermée de commandes ; `$out`, `$merge`, `$where`, `$function` et `$accumulator` refusés |

15. **`read_write` ne filtre pas.** La vraie frontière est le droit donné au compte sur la cible, et l'écran d'administration le dit. Confirmer un `DROP` ou un `DELETE` sans `WHERE` est un confort de l'interface, pas un contrôle.

*Confiance dans la cible*

16. **TLS obligatoire, certificat épinglé** : empreinte et nom, comme RDP et VNC (ADR-0039, `pkg/tlspin`). Une cible sans TLS est refusée, sans option pour passer outre. La connexion passe par `pkg/targetdial` (ADR-0222), une seule adresse, sans découverte ni redirection : un nœud MongoDB ou Redis à la fois.
17. **Le pilote est configuré par le code seul.** L'environnement et les fichiers du système ne changent rien, et un test le prouve en les remplissant de valeurs hostiles. PostgreSQL : `SCRAM-SHA-256` seulement (ADR-0139). MySQL : jamais le mot de passe en clair ni un fichier local.
18. **Le Vault reste seul maître de l'identité de la cible.** Le Broker ne transmet que la session, l'octroi à usage unique et la durée restante. Le proxy reçoit du Vault l'adresse, le compte, la base, l'épinglage et le secret (point 1 d'ADR-0140, repris tel quel). Rien de tout cela ne revient à la Gateway.

*Bornes*

19. Valeurs par défaut, toutes finies et réglables :

    | Borne | Valeur |
    |---|---|
    | requête | 256 Kio |
    | résultat montré | 1 000 lignes et 4 Mio, puis « tronqué » |
    | cellule | 64 Kio |
    | durée d'une requête | 60 s, 15 min au plus |
    | transaction laissée ouverte | 5 min, puis annulée |
    | connexions | 256 par instance, 32 par cible, 8 par personne, 4 par session |
    | mémoire des résultats en cours | 512 Mio par instance ; au-delà, la requête attend ou est refusée |

20. **Annuler** passe par le mécanisme du moteur. Redis n'en a pas : la connexion est fermée, et l'issue est `unknown` pour une écriture.

*Hors de cette décision*

21. **Break-glass refusé** pour une base de données, comme pour un écran. **Pas d'export en fichier**, ni d'observation, ni de prise en main, ni de règles par requête (l'équivalent d'ADR-0228). La rotation automatique du secret reste impossible : ces comptes sont en `manual`.
22. **Un moteur de plus** (Oracle, Cassandra, ClickHouse, Elasticsearch…) demande un complément à cet ADR : son pilote et sa licence, sa façon d'épingler, ce que vaut sa lecture seule, ses commandes refusées, et un test sur un vrai serveur.

```mermaid
sequenceDiagram
    participant N as Navigateur
    participant G as Gateway
    participant P as Database Proxy
    participant V as Password Vault
    participant R as Command Recorder
    participant C as Base cible
    N->>G: ticket à usage unique
    G->>P: rattachement
    P->>V: octroi à usage unique
    V-->>P: cible, compte, épinglage, secret
    P->>C: TLS épinglé, authentification
    N->>P: requête, relayée par la Gateway
    P->>R: statement
    R-->>P: acquitté
    P->>C: exécution
    C-->>P: résultat
    P->>R: outcome
    R-->>P: acquitté
    P-->>N: résultat
```

**Ce que deviennent ADR-0139 et ADR-0140, par l'acceptation de celui-ci**

- **ADR-0139 reste valable** pour les clients natifs (`psql`, DBeaver), livrés en dernier. Son point 5.3, l'absence de texte SQL, cède au point 9 ci-dessus.
- **ADR-0140 est remplacé** : son point 1 est repris (point 18), ses points 2 à 4 (service et table à part, empreinte sans texte) ne seront pas construits. Il n'a jamais été accepté et rien n'en existe dans le code.

**Mise en œuvre, en six incréments**

| Incrément | Contenu | Preuve attendue |
|---|---|---|
| (a) | Le socle et PostgreSQL : Vault, Broker, binaire du proxy, enregistrement, Gateway, atelier SQL | vrai PostgreSQL 16 en TLS, processus réels sous mTLS, vrai navigateur ; recorder arrêté : la requête n'atteint pas la cible ; `COPY … TO PROGRAM` impossible en `read_only` |
| (b) | MySQL et MariaDB | vrais serveurs ; compte qui a `FILE` ou `CREATE` refusé en `read_only` ; `LOAD DATA LOCAL` demandé par un serveur hostile sans effet |
| (c) | Redis et Valkey, atelier Redis | vrais serveurs en TLS ; écriture coupée en vol : jamais rejouée |
| (d) | MongoDB, atelier MongoDB | vrai serveur ; aucune connexion vers un autre membre annoncé ; `$out` caché dans une étape imbriquée refusé |
| (e) | SQL Server | vrai serveur ; redirection demandée par le serveur refusée |
| (f) | Clients natifs PostgreSQL (ADR-0139) | `psql` et un pilote courant |

Dans chaque incrément : certificat d'une autre autorité refusé avant tout secret, secret canari absent de toutes les sorties, session révoquée pendant une requête, fuzzing des messages reçus.

**Conséquences**

- (+) Attendu, à mesurer : une base s'interroge sans logiciel sur le poste, sans mot de passe connu de l'opérateur et sans port ouvert entre son poste et la base.
- (+) L'enregistrement dit ce qui a été demandé, mot pour mot, et se cherche comme une commande SSH.
- (+) Ajouter un moteur ne change ni la Gateway, ni le Broker, ni l'enregistrement.
- (−) **Les données lues ne sont pas enregistrées.** On saura quelle requête a été faite et combien de lignes elle a rendues, pas lesquelles.
- (−) **Un secret écrit dans une requête est enregistré**, chiffré, comme dans une commande SSH : `ALTER ROLE … PASSWORD '…'`.
- (−) Les résultats traversent la Gateway en clair, comme un terminal ou un écran. Une Gateway compromise les lit.
- (−) Rien n'empêche de copier ce qui est affiché. L'absence d'export n'est pas une protection contre la fuite.
- (−) `read_only` ne couvre pas tout : une fonction installée sur la cible peut agir hors de la base, et une extension comme `dblink` peut écrire ailleurs. Une lecture lourde peut aussi ralentir la cible.
- (−) `read_only` refusera des comptes aujourd'hui trop puissants : il faudra créer un compte de lecture sur chaque base.
- (−) Une base sans TLS est inaccessible, ce qui est courant pour Redis.
- (−) Deux acquittements par requête : le Command Recorder et l'Audit Service deviennent nécessaires à chaque requête, et l'atelier est plus lent qu'un client direct.
- (−) Le proxy réunit plusieurs pilotes dans un processus qui tient des secrets : une faille de l'un expose les sessions des autres, sauf si les instances sont séparées (point 4).
- (−) Un cluster Redis ou un groupe MongoDB ne se voit qu'un nœud à la fois.
- (−) Cinq pilotes et un éditeur à tenir à jour.

**Alternatives envisagées**

- **Les clients natifs d'abord, comme le prévoyait ADR-0139** : le proxy devrait imiter un serveur, moteur par moteur (démarrage, annulation, requêtes préparées). L'atelier apporte l'usage demandé plus tôt et pour plusieurs moteurs.
- **Embarquer un outil existant** (pgAdmin, Adminer, RedisInsight, mongo-express) : il détiendrait le secret de la cible, ce qu'interdit ADR-0003, et rien ne passerait par notre enregistrement.
- **Un tunnel vers un outil web déjà installé** : aucun contrôle, aucune requête enregistrée.
- **Un service par moteur** : meilleure isolation, mais cinq services à déployer pour le même code autour du pilote. `DATABASE_ENGINES` permet la même séparation sans l'imposer.
- **Reconnaître une écriture en analysant le SQL** : les mesures montrent des écritures sous toutes les formes, et chaque moteur a sa grammaire. Un refus qu'on contourne donne une fausse assurance.
- **Ne garder qu'une empreinte de la requête** (ADR-0140) : elle protège les secrets écrits dans le SQL, mais un auditeur ne saurait pas ce qui a été fait.
- **Enregistrer aussi les résultats** : la preuve serait complète, mais l'enregistreur deviendrait une copie des données de production, avec leur durée de conservation et leurs lecteurs.
- **La table `database_operation_events` d'ADR-0140** : il faudrait refaire la chaîne, le chiffrement, la relecture et la recherche.
- **Un éditeur sans dépendance** (zone de texte) : pas de coloration ni de complétion, pour un gain de 130 Kio.
- **Accepter une cible sans TLS sur un réseau « sûr »** : le secret partirait en clair vers une cible non prouvée. C'est l'invariant d'ADR-0039.

**Questions tranchées par le propriétaire**

| Question | Réponse retenue |
|---|---|
| Livrer les ateliers d'abord, et les clients natifs (`psql`, DBeaver) en dernier ? | oui |
| Enregistrer le texte des requêtes, chiffré, sans les résultats ? | oui |
| Mettre `read_only` par défaut, et refuser une base sans TLS ? | oui |
| Accepter cinq dépendances : `pgx` (MIT), `go-sql-driver/mysql` (MPL-2.0), le pilote MongoDB (Apache-2.0), `go-mssqldb` (BSD-3-Clause) dans le proxy, CodeMirror 6 (MIT) dans la console ? `go-redis` est déjà utilisé. | oui ; la MPL-2.0 demande la revue de licence prévue par nos règles avant (b) |
| Tester contre un vrai MongoDB et un vrai SQL Server en CI, dans des images que nous ne distribuons pas ? Leurs licences (SSPL, propriétaire) demandaient son accord. | oui |

**Précisions apportées par la mise en œuvre de l'incrément (a)** (26 décembre 2026)

- **PostgreSQL n'utilise pas `pgx`** (point 17) : le dépôt avait déjà les messages du protocole et SCRAM, et un client écrit ici (`internal/pgclient`) ne peut ni se replier en clair ni lire l'environnement. Une dépendance de moins. Le mot de passe doit être en ASCII imprimable.
- **Le proxy reçoit aussi `actor_id`** du Broker (point 18) : il sert à la limite par personne, à rien d'autre.
- **Une session est bornée** (point 19) : 10 000 requêtes et 32 Mio de texte.
- **En `read_only`, chaque requête a sa transaction** (point 14) : un `SET` ne dure pas d'une requête à l'autre, et les boutons de transaction n'existent pas. Le contrôle du compte regarde aussi le droit d'exécuter les fonctions qui lisent ou écrivent un fichier du serveur.
- **Les connexions suivent la page** (point 3) : la quitter les ferme. Rouvrir l'atelier ouvre une connexion neuve.
- **Un arrêt demandé avant l'envoi** donne l'issue `refused`, montrée « Non envoyée ». La base n'a rien reçu.
- **Les deux consoles partagent les mots de l'atelier**, dans `web/packages/workbench`, au lieu de deux jeux de traductions.

**Précisions apportées par la mise en œuvre de l'incrément (b)** (26 décembre 2026)

Mesuré sur MySQL 8.0.46 et MariaDB 10.11.14 :

| Question | Constat |
|---|---|
| Dans une transaction en lecture seule, que refusent-ils ? | `DELETE`, `CREATE TABLE`, `TRUNCATE`, `SET PASSWORD` et `ALTER USER` (erreur 1792). Le relevé du début de ce document disait que `CREATE TABLE` passait sur MariaDB : nous ne l'avons pas retrouvé dans une transaction ouverte par `START TRANSACTION READ ONLY` |
| Que laissent-ils passer, si le compte en a le droit ? | `SELECT … INTO OUTFILE`, `LOAD_FILE` et `SET GLOBAL` |
| Un compte qui n'a que `SELECT` peut-il en sortir ? | **Oui sur MariaDB**, qui accepte un bloc d'instructions comme une seule : `BEGIN NOT ATOMIC COMMIT; … SET PASSWORD …; END` change le mot de passe du compte |

- **Un seul protocole, `mysql`, pour les deux** : mêmes messages, même client. L'écran les nomme « MySQL / MariaDB ».
- **Pas de `go-sql-driver/mysql`** (point 17). Sa licence conviendrait : la MPL-2.0 sans l'exclusion des licences secondaires se combine avec l'AGPL-3.0. Mais il assemble une ligne entière en mémoire avant de la rendre, sans borne, et ne dit pas si une transaction est ouverte. Le client est écrit ici (`internal/mysqlclient`). Aucune dépendance n'est ajoutée.
- **Droits admis en `read_only`** (point 14) : `USAGE`, `SELECT`, `SHOW VIEW` et `SHOW DATABASES`, lus par `SHOW GRANTS`. Une ligne que le proxy ne comprend pas, un rôle, ou plus de 1 000 lignes font refuser le compte.
- **Une cible qui accepte des blocs doit dire que la requête rend des lignes.** Le proxy lui demande de la préparer (`PREPARE`) ; si elle n'annonce aucune colonne, la requête n'est pas exécutée (`not_a_read`). La question « acceptes-tu un bloc ? » est posée à la cible à l'ouverture, pas déduite de son nom. MySQL, qui n'en accepte pas, n'est pas soumis à cette règle : il annonce zéro colonne pour `EXPLAIN` ou `SHOW GRANTS`.
- **Authentification** : `caching_sha2_password` et `mysql_native_password`. Quand le serveur n'a pas l'empreinte en mémoire, la première envoie le mot de passe lui-même. Il ne part alors que dans le TLS déjà épinglé, une seule fois. Le point 17 (« jamais le mot de passe en clair ») s'entend ainsi : jamais hors de TLS, et jamais par la méthode `mysql_clear_password`.
- **Deux connexions par onglet** (point 20) : MySQL n'arrête une requête que depuis une autre connexion authentifiée. Elle est ouverte en même temps que la première, vers la même adresse, pour ne pas garder le secret.
- **Le jeu de caractères est refixé avant chaque requête.** Un `SET NAMES` de l'opérateur ferait sinon lire à la cible un autre texte que celui qui est enregistré.
- **Les valeurs binaires sont montrées en `0x…`**, et l'écran les réécrit sous cette forme quand elles servent de clé.

**Précisions apportées par la mise en œuvre de l'incrément (c)** (26 décembre 2026)

Mesuré sur Redis 7.0.15 et Valkey 7.2.14, qui répondent de la même façon :

| Question | Constat |
|---|---|
| Un utilisateur `-@all +@read` peut-il ouvrir une connexion ? | Oui : `AUTH` et `HELLO` lui sont permis ; `SELECT`, `INFO` et `PING` ne le sont pas |
| `UNSUBSCRIBE a b` | deux réponses pour une commande : la suivante lirait la réponse d'une autre |
| `MULTI` dans une transaction, `WATCH` dans une transaction | une erreur, et la transaction reste valable |

- **Un seul protocole, `redis`, pour les deux.** Valkey 7.2 se présente lui-même comme `redis`. La base d'un compte est un numéro.
- **Pas de `go-redis`** (point 17) : il réessaie une commande et change de connexion sans le dire. Le client est écrit ici (`internal/redisclient`) : une commande est envoyée une fois, et ce qui est gardé d'une réponse est borné. Aucune dépendance n'est ajoutée.
- **Le proxy découpe la ligne comme `redis-cli`** et envoie les arguments, jamais la ligne : un saut de ligne ne fait pas une seconde commande. C'est la ligne tapée qui est enregistrée.
- **Refusées en plus de la liste du point 12** : `SYNC`, `PSYNC`, `REPLCONF`, la famille `UNSUBSCRIBE`, `QUIT`, `WAIT` et `WAITAOF`, ainsi que `XREAD` et `XREADGROUP` avec `BLOCK`.
- **Absentes de la liste de lecture**, bien qu'elles lisent : `PFCOUNT` et `TOUCH`, qui modifient la clé ou son ancienneté ; `KEYS` ; les scripts, même `*_RO` ; les commandes de modules.
- **Une commande arrêtée** (point 20) ferme la connexion : `cancelled` pour une lecture, `unknown` pour le reste.
- **Une valeur qui n'est pas du texte** est écrite comme l'argument d'une commande (`"\xff"`). L'écran peut ainsi nommer n'importe quelle clé, mais ne modifie ni une valeur binaire, ni une valeur coupée.
- **L'explorateur ne lit rien pendant une transaction** : la cible prendrait ses lectures pour des commandes de la transaction. Le proxy refuse aussi de les écrire.
- **Modifier depuis l'écran** écrit une commande, montrée avant de partir : `SET … KEEPTTL`, `HSET`, `HDEL`, `LSET`, `ZADD … XX`, `ZREM`, `SREM`, `XDEL`, `EXPIRE`, `PERSIST`, `UNLINK`.

**Précisions apportées par la mise en œuvre de l'incrément (d)** (26 décembre 2026)

Mesuré sur MongoDB 7.0.50 (serveur seul) et 8.0.40 (membre d'un replica set) :

| Question | Constat |
|---|---|
| Des étapes internes exécutent-elles du JavaScript ? | Oui : `$_internalJsEmit` et `$_internalJsReduce`, non documentées et ouvertes à tout compte |
| `explain` d'une suppression, avec `executionStats` | ne supprime rien |
| Une écriture multiple qui dépasse `maxTimeMS` | s'arrête, et garde ce qu'elle a déjà modifié |
| Une vue dont la définition contient `$function` | l'exécute quand on la lit ; la commande ne le montre pas |
| Un serveur qui exige un certificat client | ferme la connexion sans le dire |

- **Du pilote Go officiel, seul le paquet `bson` est utilisé** (`go.mongodb.org/mongo-driver/v2` v2.11.0, Apache-2.0). Le reste du pilote découvre les membres, s'y connecte et rejoue des commandes. Le client est écrit ici (`internal/mongoclient`) : une adresse, une connexion, une commande envoyée une fois.
- **`$_internal…` est refusé en `read_only`**, en plus de la liste du point 13, à cause du premier constat. Le refus porte sur le préfixe.
- **Le document lu est celui qui part** : le proxy lit le JSON étendu une fois, contrôle ce document, puis l'envoie. Un champ écrit deux fois au premier niveau, ou un texte après le document, est refusé.
- **Refusés dans les deux modes** : un champ de premier niveau qui commence par `$` (dont `$db`), les champs de session et de transaction, `hello`, `saslStart`, `logout`, `getMore`, `killCursors`. Il n'y a donc ni autre base, ni transaction sur plusieurs documents.
- **Un compte de la base `admin`, par `SCRAM-SHA-256`.** Une base par compte : l'écran liste des collections, pas des bases.
- **Un seul lot par résultat** : le curseur est fermé aussitôt. Pour la suite, l'opérateur change le nombre à passer.
- **Une commande arrêtée** ferme la connexion : `cancelled` pour une lecture, `unknown` pour le reste. Le proxy ajoute `maxTimeMS` un peu avant sa propre échéance, pour que la cible s'arrête d'elle-même.
- **Modifier depuis l'écran** remplace un document entier, montré par une recherche sans projection. Un document coupé, ou dont une chaîne n'est pas du texte, ne se modifie pas : le réécrire en perdrait une partie.
- **Sur un membre d'un replica set**, les lectures sont permises même s'il n'est pas primaire (`primaryPreferred`).

**Précisions apportées par la mise en œuvre de l'incrément (e)** (27 décembre 2026)

Mesuré sur SQL Server 2019 et 2025 (images Linux de Microsoft) :

| Question | Constat |
|---|---|
| Un compte de lecture peut-il agir par un serveur lié ? | Oui, par `OPENQUERY`, alors que `sys.linked_logins` ne lui montre rien |
| Que peut exécuter tout compte, sans qu'on lui donne rien ? | 1743 objets livrés dans `master`, 15 dans `msdb` |
| Que laisse un lot arrêté ? | Sa transaction ouverte et ses verrous, jusqu'à la remise à neuf de la connexion |
| TLS en enregistrements de taille variable (réglage par défaut de Go) | le serveur coupe un lot de plusieurs paquets |
| `SHOWPLAN` | n'est pas donné par `db_datareader` |

- **Le client est écrit ici** (`internal/tdsclient`, TDS 7.4), au lieu de `go-mssqldb`, accepté avec l'ADR. Ce pilote charge une cellule entière en mémoire, jusqu'à 2 Go, et suit une redirection. Une seule dépendance s'ajoute au proxy, `golang.org/x/text` v0.45.0, déjà utilisée par d'autres services, pour les pages de codes.
- **Une redirection demandée par le serveur est refusée**, à l'ouverture comme pendant un lot : le proxy n'ouvre jamais une seconde connexion.
- **TLS avant tout** : sans chiffrement complet, la connexion est refusée avant que le nom du compte parte. TLS 1.2, car TDS 7.4 n'en connaît pas d'autre ; TDS 8 strict n'est pas pris en charge.
- **`read_only`** : le proxy lit les droits du compte sur le serveur et dans chaque base accessible, et n'admet qu'une liste fermée de lectures. Ce qu'il ne connaît pas compte comme une écriture. À cause du premier constat, un serveur lié utilisable, ou `Ad Hoc Distributed Queries` actif, fait refuser le compte. Les objets livrés et ouverts à `public` sont admis, sauf une liste de procédures dangereuses.
- **Après chaque lot de `read_only`**, la connexion est remise à neuf : ni transaction, ni verrou, ni table temporaire, ni réglage, ni base choisie ne reste. Quand l'écran a tout ce qu'il peut montrer, le proxy demande l'arrêt du lot. En `read_write`, le lot va à son terme.
- **Un lot est une seule entrée de l'enregistrement.** Seul son premier résultat est montré. Une erreur ou un arrêt n'annule pas ce qu'il a déjà fait, sauf dans une transaction ; l'écran le dit.
- **`GO`** est un mot des outils, pas du serveur : l'éditeur découpe le texte sur ces lignes et envoie un lot à la fois.
- **Le plan** est demandé sous la forme `SET SHOWPLAN_ALL ON`, `GO`, puis le lot ; le proxy reconnaît ce début exact, demande le plan sans exécuter, puis remet le réglage.
- **SQL Server 2017 au moins** pour les index et les contraintes de l'explorateur (`STRING_AGG`).

**Précisions apportées par la mise en œuvre de l'incrément (f)** (27 décembre 2026)

Relevé en l'écrivant : PostgreSQL peut appeler une fonction `IMMUTABLE` dès `Bind`, pour préparer son plan, avant tout `Execute`. Enregistrer à l'exécution seulement laisserait donc un effet sans trace.

- **Une requête préparée est enregistrée avant `Bind`**, et son issue après `Execute`. Si elle n'est jamais exécutée, l'issue le dit (`not_executed`). Une requête seulement préparée (`Parse`) n'est pas enregistrée. Les valeurs des paramètres ne le sont jamais ; le texte l'est, selon le point 9.
- **Rien n'est relayé tel quel** : le proxy lit chaque message du client et écrit les siens vers la cible, sous des noms qu'il tire. Une requête simple passe par le protocole étendu : une seule par message.
- **Le ticket natif** dure cinq minutes et ne sert qu'une fois ; une session n'en a qu'un en attente. Il n'ouvre pas l'atelier, et celui de l'atelier n'ouvre pas cette porte. Il n'est demandé qu'après TLS 1.2 au moins.
- **Rôle et base** du client doivent être ceux du compte. Sinon, refus avant de joindre la cible, et audit (`session.database_identity_refused`). Au démarrage, seuls l'application, l'encodage UTF-8, le style de date ISO, le fuseau et `extra_float_digits` sont acceptés, une fois chacun et quelle que soit la casse ; `options`, `replication` et tout le reste sont refusés.
- **`read_only`** : chaque exécution a sa transaction en lecture seule, toujours annulée, et le client se voit toujours hors transaction. Une lecture par paquets, un curseur ou un `SET` ne durent donc pas.
- **`read_write`** : les transactions sont celles du client. Laissée ouverte plus longtemps que la borne, une transaction est annulée, le `ROLLBACK` est enregistré et la connexion fermée.
- **Bornes** : un résultat de 16 Mio au plus, qui n'est pas coupé mais refusé, car un pilote ne peut pas être prévenu d'un résultat partiel ; 1 000 requêtes préparées, 4 Mio de leur texte et 256 portails par connexion ; message du client de 1 Mio ; quatre connexions par session, atelier compris. Cela remplace les limites du profil d'ADR-0139.
- **`COPY` avec le client, l'appel de fonction par le protocole et la réplication** sont refusés.
- **Éteint par défaut** : `DATABASE_NATIVE_LISTEN` et `DATABASE_NATIVE_PUBLIC_ENDPOINT` nomment chaque moteur (`moteur=hôte:port`), pour que les suivants s'ajoutent sans rien renommer. Le certificat n'est pas celui de la PKI interne : les postes ne la connaissent pas.

Tous ces choix sont renversables, sauf l'enregistrement avant `Bind`, qui tient l'invariant.

**Complément du 27 décembre 2026 — clients natifs des autres moteurs**

Demandé par le propriétaire du projet (« Les autres clients natifs des autres protocoles doivent aussi être supportés »). L'incrément (f) n'en couvrait qu'un ; quatre s'ajoutent, un moteur à la fois :

| Incrément | Clients | Preuve attendue |
|---|---|---|
| (g) | Redis et Valkey | `redis-cli`, `valkey-cli` et un pilote courant |
| (h) | MySQL et MariaDB | `mysql`, `mariadb` et un pilote courant |
| (i) | MongoDB | `mongosh` et un pilote courant |
| (j) | SQL Server | `sqlcmd` et un pilote courant |

Les règles de (f) valent pour tous, et aucune n'est à rediscuter : ticket natif à usage unique demandé après TLS, identité du compte seulement, messages lus et réécrits, commande enregistrée avant son effet et issue avant la réponse, mêmes modes, mêmes bornes, éteint par défaut. Chaque incrément mesure sur de vrais serveurs et consigne ici ce que son protocole a de propre : la façon dont le client présente le ticket, les commandes refusées, ce que `read_only` lui interdit.

**Précisions apportées par la mise en œuvre de l'incrément (g)** (27 décembre 2026) — clients natifs Redis et Valkey

- **Le ticket est le mot de passe d'`AUTH`**, ou d'`AUTH` dans `HELLO`, et l'utilisateur est celui du compte. TLS vient d'abord : il n'y a pas de passage de clair à TLS dans ce protocole. Avant le ticket, seules des commandes courtes sont lues, huit au plus.
- **Un ticket nomme son moteur** : montré à la porte d'un autre moteur, il est refusé et reste utilisable à la sienne.
- **Version 2 du protocole seulement.** Un client qui demande la 3 est refusé (`NOPROTO`) avant que son ticket soit regardé : les pilotes essayés le remontrent alors en version 2. Les messages que la version 3 pousse sans qu'on les demande n'auraient pas de place dans l'enregistrement.
- **Chaque commande est enregistrée comme elle s'écrit dans `redis-cli`**, avec ses valeurs, puis envoyée ; son issue est enregistrée avant sa réponse. Une série envoyée d'un coup est traitée dans l'ordre, une commande à la fois. Au-delà de 256 Kio une fois écrite, une commande n'est pas envoyée.
- **Les mêmes listes que l'atelier** : en `read_only`, les commandes qui lisent et aucune autre ; dans les deux modes, ni abonnement, ni commande qui attend, ni `MONITOR`, ni changement de compte.
- **Répondues par le proxy sans être enregistrées**, parce que rien n'en part vers la cible : `QUIT`, `CLIENT SETINFO`, `CLIENT SETNAME`, un second `AUTH` ou `HELLO` (il pourrait contenir un ticket), et en `read_only` le `SELECT` de la base du compte.
- **Une réponse de plus de 16 Mio est remplacée par une erreur qui dit que la commande a été exécutée** : Redis n'annule pas une commande.
- **Une transaction laissée ouverte** plus longtemps que la borne : `DISCARD` enregistré et envoyé, connexion fermée.
- **`redis-cli` ne vérifie pas le nom du serveur**, seulement l'autorité qui a signé son certificat (mesuré avec `redis-cli` 7.0.15 et `valkey-cli` 7.2.4). La console le dit : `--cacert` avec la seule autorité du bastion.

Essayés : `redis-cli`, `valkey-cli`, `go-redis` 9.24.1 et `redis-py` 8.2.1, ces deux pilotes limités à une connexion. Tous ces choix sont renversables.

**Précisions apportées par la mise en œuvre de l'incrément (h)** (27 décembre 2026) — clients natifs MySQL et MariaDB

- **Le ticket est demandé par `caching_sha2_password`** : une fois dans TLS, le proxy demande au client le mot de passe entier. Un client qui commence par une autre méthode est invité à prendre celle-ci. Ce qu'il répond au sel ne prouve rien ici et n'est pas regardé.
- **Le serveur parle le premier, en clair** : son accueil dit une version fixe (`8.0.40-openbastion`), et un numéro de connexion qu'aucun serveur n'a donné. Un client qui continue sans TLS est refusé avant qu'on lui demande le ticket.
- **La base peut être tue à la connexion**, pas être une autre que celle du compte. Ensuite `USE` est permis : les droits du compte sur la cible sont la limite, comme dans l'atelier.
- **La réponse de la cible est rendue dans ses propres paquets**, après lecture complète et enregistrement de l'issue. Le proxy n'annonce au client que ce qu'il demande aussi à la cible ; plusieurs instructions par message et `LOAD DATA LOCAL` n'en sont pas.
- **Une instruction préparée est enregistrée à chaque exécution**, avec son texte et sans ses valeurs. La préparer n'exécute rien (prouvé avec des fonctions qui écrivent). Les curseurs sont ignorés : les lignes viennent d'un coup.
- **Le texte s'exécute tel qu'il est enregistré** : avant tout texte qui n'est pas de l'ASCII, la cible est remise en UTF-8. Sans cela, un client passé en GBK ferait lire à la cible autre chose que ce qui est enregistré ; une instruction préparée aussi, que la cible relit quand une table change.
- **`read_only`** : compte contrôlé et transaction en lecture seule comme dans l'atelier, mais les réglages du client durent, sinon aucun pilote ne fonctionne. Sur MariaDB, qui accepte des blocs, ce qui ne rend pas de lignes est refusé, sauf une liste fermée : `SET` (jamais `SET STATEMENT`, ni avec un commentaire), `USE`, `BEGIN`, `START TRANSACTION`, `COMMIT`, `ROLLBACK`.
- **Un résultat de plus de 16 Mio** arrête l'instruction (`KILL QUERY`) et devient une erreur, qui dit si l'instruction s'est terminée quand même.
- **`COM_RESET_CONNECTION`** est servi ; la transaction qu'il annulerait l'est par un `ROLLBACK` enregistré. Les autres commandes binaires (changement de compte, arrêt d'une connexion, liste de colonnes, réplication) sont refusées : elles n'ont pas de texte à enregistrer.
- **Vérifier le serveur est au client** : ni `mysql` ni `mariadb` ne le font si on ne le demande pas. La console donne la commande avec `VERIFY_IDENTITY`.

Essayés : `mysql` 8.0.46, `mariadb` 10.11.14, `go-sql-driver` 1.11.0, `PyMySQL` 1.2.4 et MariaDB Connector/J 3.5.1 sur les deux serveurs ; `mysql-connector-python` 26.10.0 et Connector/J 9.1.0 sur MySQL seulement : sur MariaDB, ils demandent des réglages qu'elle n'a pas. Tous ces choix sont renversables, sauf l'enregistrement avant l'envoi et la remise en UTF-8, qui tiennent l'invariant.

**Précisions apportées par la mise en œuvre de l'incrément (i)** (27 décembre 2026) — clients natifs MongoDB

- **Le ticket est demandé par le mécanisme `PLAIN`**, dans TLS, qui commence au premier octet. `SCRAM`, que les clients prennent sinon, ne donne pas le mot de passe au serveur : un ticket ne pourrait pas y être vérifié sans être gardé. Un client qui l'essaie reçoit une erreur qui nomme l'option à ajouter.
- **Une connexion de surveillance est servie sans ticket.** Un pilote en ouvre une seconde, qui ne s'authentifie jamais, et abandonne toutes les autres s'il la perd (mesuré avec `mongosh` et quatre pilotes). Elle n'obtient que l'accueil du bastion, identique pour tous, jamais rien de la cible. Au-delà des 15 secondes données à toute connexion pour montrer son ticket, elle ne reste ouverte que si la même adresse a une connexion authentifiée, quatre au plus pour chacune.
- **Écarté : `loadBalanced=true`**, qui supprime cette surveillance. Un curseur y occupe la connexion : avec une seule, le client se bloque.
- **L'accueil est celui d'un serveur seul**, d'une version fixe du protocole (21). Il n'annonce ni sessions, ni autres membres, ni compression, et demande des messages de 128 Kio au plus : un pilote découpe de lui-même une grosse écriture en commandes assez courtes pour être enregistrées.
- **Une commande est redécodée, et c'est ce document qui est inspecté, enregistré en JSON étendu, puis envoyé.** Un champ en double, une somme de contrôle, un message compressé ou trop profond ferment la connexion : la cible pourrait y lire autre chose. Les valeurs écrites sont enregistrées.
- **Les mêmes listes que l'atelier**, avec en plus `getMore` et `killCursors`, pour les seuls curseurs ouverts sur cette connexion : la cible, elle, laisserait lire ceux d'une autre connexion du même compte. 256 curseurs au plus, fermés au départ du client.
- **Une seule base**, celle du compte. `admin` n'est servie que pour `ping`, `buildInfo` et `connectionStatus`, que les clients y envoient d'eux-mêmes. Une commande pour une autre base est refusée, et enregistrée avec le nom de cette base : c'est une tentative qu'un auditeur doit voir.
- **Ni session, ni transaction, ni réessai automatique** des écritures.
- **Répondues par le proxy sans être enregistrées**, parce que rien n'en part vers la cible : `hello`, `endSessions`, une nouvelle authentification (elle pourrait contenir un ticket).
- **Une commande qui n'attend pas de réponse** (`w: 0`) est enregistrée et exécutée comme les autres ; seule sa réponse est omise, un refus compris.

Essayés, limités à une connexion, contre MongoDB 7.0 et 8.0 : `mongosh` 2.14.4, le pilote Go 2.11.0, PyMongo 4.20.3, Node.js 6.22.0 et Java 5.2.1. Tous ces choix sont renversables, sauf l'enregistrement avant l'envoi.

**Précisions apportées par la mise en œuvre de l'incrément (j)** (27 décembre 2026) — clients natifs SQL Server

- **Le ticket est le mot de passe de l'authentification SQL Server**, demandé une fois dans TLS. Les deux façons d'y entrer sont servies : TDS 7.4, qui annonce puis chiffre, et TDS 8.0 (« strict »), où TLS vient au premier octet. Un client plus ancien, l'authentification Windows, un jeton, un fichier à attacher et un changement de mot de passe sont refusés avant que le ticket soit regardé.
- **L'accueil est celui de la cible**, relu : version, langue, réglages. Un pilote s'y adapte. Le bastion n'accorde aucune des options que le client propose (reprise de session, chiffrement de colonnes…).
- **Une requête préparée ne devient jamais un numéro de la cible.** Un lot peut, par `sp_prepare`, faire prendre ce numéro à un autre texte, qui tournerait sous le nom du premier. Le proxy garde donc le texte (1 000 au plus, 4 Mio en tout) et le renvoie en entier par `sp_executesql` à chaque exécution : ce qui tourne est ce qui vient d'être enregistré. Préparer n'exécute rien ; un texte faux n'échoue donc qu'à l'exécution.
- **Plusieurs appels dans un message** sont enregistrés, exécutés et répondus un par un.
- **Les valeurs des paramètres ne sont pas enregistrées**, comme en (f) et (h). L'appel d'une procédure l'est par son nom et ses paramètres. Une valeur qui est elle-même du SQL échappe donc à l'enregistrement : c'est écrit dans les limites connues. Le texte et la déclaration des paramètres, eux, ne peuvent pas en cacher un autre (essayé sur les deux serveurs).
- **Une transaction demandée par un message du protocole** est enregistrée par son équivalent en T-SQL. L'identifiant de transaction que le client joint à chaque message est ignoré : il n'y en a qu'une, celle de la connexion.
- **Une connexion remise à neuf par un pilote** l'est aussi sur la cible ; la transaction que cela annule l'est par un `ROLLBACK` enregistré. De même pour une transaction laissée ouverte trop longtemps.
- **`read_only`** : compte contrôlé à l'ouverture comme dans l'atelier. Les réglages, la base courante et les tables temporaires durent, sinon aucun pilote ne fonctionne ; une transaction, non : elle est annulée après chaque requête, même si le client a posé `SET NOEXEC ON`. Le `BEGIN`, le `COMMIT` et le `ROLLBACK` qu'un pilote envoie seuls reçoivent leur réponse du proxy, et rien n'en part.
- **Une demande d'arrêt** arrive sur la même connexion et prend effet aussitôt. Le client reçoit deux réponses, celle de sa requête puis celle de l'arrêt : avec une seule, `tedious` et le pilote Java attendent sans fin (mesuré).
- **Un résultat de plus de 16 Mio** arrête le lot et devient une erreur, qui dit si le lot s'est terminé quand même.
- **Refusés** : curseurs du protocole, chargement en masse, paramètres de type table ou chiffrés, transactions distribuées, notifications.

Essayés contre SQL Server 2019 et 2025 : `sqlcmd` 18.4 et 18.7, `go-mssqldb` 1.12.0, `pymssql` 2.5.0, `python-tds` 1.17.1, `tedious` 20.6.0 et mssql-jdbc 12.8.1 ; les pilotes Go et Java aussi en « strict ». Tous ces choix sont renversables, sauf l'enregistrement avant l'envoi et le refus des numéros de la cible, qui tiennent l'invariant.
