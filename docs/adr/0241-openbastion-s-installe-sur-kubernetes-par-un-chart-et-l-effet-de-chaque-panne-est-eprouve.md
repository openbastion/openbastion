# ADR-0241 — OpenBastion s'installe sur Kubernetes par un chart Helm, et l'effet de chaque panne est éprouvé

**Statut** `Accepté` · 30 décembre 2026 · accepté par le propriétaire du projet le même jour (« Accepter ADR-0241 »), avec les trois choix recommandés en fin de document. Mise en œuvre complète le 30 décembre 2026, voir en fin de document.

**Contexte** — GAP-011, et un critère de sortie de la v0.0.1 (`docs/roadmap.md` §3) : une installation Kubernetes en haute disponibilité. Le dépôt n'a ni chart ni manifeste. Seule existe la pile Docker Compose, déconseillée en production au-delà d'un pilote. `docs/deployment/high-availability.md` décrit une cible qu'aucun essai sur un cluster ne prouve.

*Mesuré le 30 décembre 2026, par des sondes non livrées*

| Ce qui a été essayé | Résultat |
|---|---|
| Deux Audit Services sur la même base, écritures simultanées (vrai PostgreSQL) | **La chaîne se brise.** 440 événements, aucun refusé, 193 têtes prolongées deux fois ; `verify-chain` répond `409` |
| Les mêmes, l'un après l'autre (20 écritures chacun) | `200` : seule la simultanéité casse |
| Un Secret monté dans un pod sous l'utilisateur 65532, `defaultMode: 0400`, avec `fsGroup` (vrai k3s 1.34) | Le fichier est en `0440 root:65532` |
| Le même sans `fsGroup` | `0400 root:root` : illisible pour le service |
| Le Session Broker avec une clé en `0440` | Il refuse de démarrer, comme prévu par ADR-0116 |
| Un Secret modifié, vu depuis le pod | 63 s, une seule mesure |

Aucune forme de Secret monté ne donne donc un fichier accepté par nos services. Et deux Audit Services se recouvrent justement pendant la mise à jour ordinaire d'un `Deployment`, qui démarre le nouveau pod avant d'arrêter l'ancien.

*Relevé dans le code*

- **Le Broker connaît ses proxys par une liste fixe**, 16 au plus par famille (ADR-0046). Une terminaison doit être confirmée par **toutes** les instances de la famille. Ajouter ou retirer une instance peut aussi changer le proxy attribué à une session ouverte, car il est calculé sur cette liste.
- **Un ticket ne vaut que sur l'instance qui l'a émis** : pas d'équilibreur devant les ports SSH, chaque instance a sa propre adresse publique.
- **Le proxy SSH coupe ses sessions dès qu'il reçoit l'ordre de s'arrêter.** Une mise à jour ferme donc tous les shells ouverts.
- **La Gateway garde en mémoire les ouvertures d'écrans et d'ateliers de bases de données.** Avec deux Gateways, une ouverture commencée sur l'une échoue sur l'autre, sauf affinité de l'entrée. Les terminaux SSH, l'observation et la prise en main ont déjà un registre Redis (ADR-0215).
- **La Gateway ne sait écouter qu'en HTTP clair** (ADR-0010, règle 8). Sur un cluster, l'entrée et la Gateway peuvent être sur deux nœuds : les jetons des utilisateurs traverseraient le réseau en clair.
- **Déjà prêt** : une sonde par service, sous son identité (ADR-0190) ; migrations sous verrou, au démarrage (ADR-0030) ; certificats relus sans redémarrage ; balayages répartis entre réplicas par des verrous PostgreSQL ; image sans shell, utilisateur 65532 ; nom d'installation (ADR-0239).

**Décision**

*1. Le chart*

1. **Un seul chart, `deploy/helm/openbastion`**, pour tous les services. Pas un chart par service : les versions des services avancent ensemble, et une seule version se teste.
2. **Il n'installe que les services d'OpenBastion.** PostgreSQL, Redis, le stockage objet, Transit et le contrôleur d'entrée sont à l'exploitant, qui donne leurs adresses. Le chart refuse de se rendre s'il manque une valeur obligatoire, et la nomme.
3. **Aucun secret dans les valeurs.** Le chart ne prend que des noms de `Secret` existants. Une valeur qui ressemble à un secret n'a pas de champ où s'écrire.
4. **L'image est donnée par son empreinte** (`image.repository` et `image.digest`, obligatoires). Une étiquette seule est refusée (ADR-0051).
5. **Un client, une installation, un namespace** (ADR-0239) : `installationName` est obligatoire.

*2. Sécurité dans le cluster*

6. **Le profil `restricted` de Pod Security**, sans exception : utilisateur non privilégié, racine en lecture seule, aucune capacité, `seccomp` par défaut. Aucun pod ne reçoit de jeton de l'API Kubernetes ; le Kubernetes Proxy utilise le compte scellé dans le Vault, jamais celui de son pod.
7. **Les clés que nos services exigent privées sont copiées au démarrage** par un conteneur d'initialisation, de la même image, du `Secret` vers un volume en mémoire, en `0400`. La règle `0600`/`0400` des services ne s'assouplit pas. Changer une telle clé demande donc un redémarrage du pod. Les certificats mTLS restent montés directement, pour être relus à chaud.
8. **Deux sources de certificats, au choix** : des `Secret` fournis par l'exploitant (défaut), ou des objets `Certificate` de cert-manager, si l'exploitant l'a installé et nomme son émetteur. Chaque certificat porte un seul SAN URI, celui d'ADR-0010. Le chart ne contient ni ne tire jamais une clé d'autorité.
9. **Le réseau est fermé par défaut.** Des `NetworkPolicy` n'ouvrent que les flux des tables d'appelants d'ADR-0010, plus PostgreSQL, Redis, stockage et Transit pour ceux qui s'en servent. Seuls les proxys et le Vault joignent les cibles, dans des plages que l'exploitant donne. Les plages des pods et des services du cluster vont dans `TARGET_DENIED_CIDRS` : un compte ne doit pas pouvoir viser la base d'OpenBastion.
10. **Le chemin de l'entrée à la Gateway est chiffré.** La Gateway reçoit un écouteur public TLS, facultatif ailleurs, obligatoire dans le chart. L'adresse du client n'est crue que depuis `TRUSTED_PROXY_CIDRS`, comme aujourd'hui.

*3. Ce qui tourne en plusieurs exemplaires*

| Composant | Forme | Exemplaires par défaut |
|---|---|---|
| Gateway, Authentication, Authorization, Broker, Workflow, Vault, Command Recorder, Video Recorder | `Deployment`, un nœud différent si possible | 2 |
| Proxys SSH, écran, bases de données, Kubernetes | `StatefulSet`, un nom stable par instance | 2, pour les familles allumées |
| **Audit Service** | `StatefulSet` | **1, non réglable** |

11. **Le chart écrit la liste des proxys du Broker** à partir du nombre d'exemplaires. Pas d'ajustement automatique de ce nombre : changer la liste demande de terminer d'abord les sessions de la famille.
12. **Chaque proxy joint par un client natif a sa propre adresse publique**, donnée par l'exploitant et portée par un `Service` par instance. L'adresse d'origine du client est gardée.
13. **Un `PodDisruptionBudget` par service à plusieurs exemplaires.** Aucun pour l'Audit : il bloquerait l'entretien d'un nœud.
14. **Le chart vérifie le budget de connexions PostgreSQL** (ADR-0135) avec ses exemplaires, y compris ceux en trop pendant une mise à jour.

*4. Ce que les services doivent changer d'abord*

15. **La chaîne d'audit se prolonge sous un verrou de la base.** Lire la tête et ajouter l'événement deviennent une seule transaction, sous le verrou consultatif qui existe déjà pour les alertes. Un second processus, voulu ou non, ne peut plus la briser. L'Audit Service reste à un exemplaire pour ses ancres et ses archives, qui sont sur un disque (ADR-0028, ADR-0032).
16. **Les ouvertures d'écrans et d'ateliers vont dans le registre Redis** (ADR-0215). Avec plus d'une Gateway, le registre partagé est obligatoire ; jamais de repli en mémoire.
17. **Un proxy qu'on arrête cesse d'abord d'accepter.** Il refuse les nouvelles sessions, laisse finir les ouvertes pendant `PROXY_DRAIN_SECONDS` (0 à 3600), puis coupe ce qui reste. Pendant ce temps il répond toujours aux terminaisons, qui restent immédiates. Défaut du service : 0, comme aujourd'hui ; défaut du chart : 300.

*5. L'effet attendu de chaque panne*

| Panne | Effet attendu | Retour |
|---|---|---|
| Un pod d'un service en deux exemplaires | Aucun refus durable ; un appel en vol peut échouer | Automatique |
| Un pod de proxy | Ses sessions sont coupées, les autres continuent. Les terminaisons de cette famille répondent `503` tant qu'il n'est pas revenu | Automatique |
| L'Audit Service | Nouvelles sessions refusées, jamais d'action non tracée (fail-closed) | Automatique, le temps d'un redémarrage |
| Un nœud perdu, portant un proxy ou l'Audit | Comme ci-dessus, **jusqu'à ce qu'une personne confirme que le nœud est arrêté** | **Manuel** |
| PostgreSQL, stockage objet ou Transit | Refus des opérations qui en dépendent | Dès leur retour |

18. **La perte d'un nœud reste une décision humaine.** Kubernetes ne remplace pas seul le pod d'un `StatefulSet` sur un nœud muet, car le nœud tourne peut-être encore. C'est aussi notre règle : un proxy coupé du réseau peut encore relayer une session (ADR-0018). Le guide dira comment marquer le nœud hors service, et comment vérifier avant.

*6. La preuve*

19. **Un banc sur un vrai cluster**, en CI : k3s à trois nœuds, le chart installé, PostgreSQL et les autres dépendances à côté. Le banc joue une session SSH et une session d'écran de bout en bout, puis chaque ligne du tableau ci-dessus. Il relève les durées de retour : elles seront écrites mesurées, jamais promises avant.
20. **Contre-épreuves** : sans chacune des règles 7, 9, 15, 16 et 17, un test échoue.

*7. Incréments*

| | Contenu |
|---|---|
| (a) | Les services : verrou de la chaîne d'audit, registre partagé des écrans et ateliers, arrêt progressif des proxys, écouteur TLS de la Gateway, copie des clés |
| (b) | Le chart, en un exemplaire de chaque, ses refus et son installation sur k3s en CI |
| (c) | Plusieurs exemplaires, règles réseau, budgets, cert-manager |
| (d) | Le banc de pannes à trois nœuds, les durées mesurées, le guide d'installation et d'exploitation |

La règle 15 corrige un défaut qui existe déjà hors de Kubernetes : elle passe en premier.

**Conséquences attendues**

- (+) OpenBastion s'installe en production sur un cluster, avec des effets de panne écrits et rejoués à chaque changement.
- (+) Une mise à jour ne coupe plus d'office les sessions en cours.
- (+) La chaîne d'audit résiste à deux processus, même par erreur d'exploitation.
- (−) **L'Audit Service reste un point unique.** Pendant son absence, aucune nouvelle session ne s'ouvre. Le mettre en deux exemplaires demande de sortir ses ancres et ses archives du disque : un autre ADR, à partir d'ADR-0230.
- (−) **Un proxy absent bloque les terminaisons de sa famille**, même pour une session qu'il n'a jamais portée. Lever cette règle demanderait qu'un proxy isolé se coupe lui-même : un autre ADR.
- (−) La perte d'un nœud demande une personne.
- (−) Une session ne passe pas d'un proxy à un autre : elle est à rouvrir (ADR-0003).
- (−) L'arrêt progressif allonge une mise à jour, jusqu'à une heure par instance de proxy au réglage maximal.
- (−) Les limites de débit de la Gateway sont par exemplaire : deux Gateways, deux fois le budget (ADR-0014).
- (−) La haute disponibilité des dépendances (PostgreSQL, Redis, stockage, Transit) n'est pas prouvée ici : elle est à l'exploitant.
- (−) Les `NetworkPolicy` ne valent que si le réseau du cluster les applique. Le chart ne peut pas le vérifier ; le guide donnera un essai.
- (−) Qui administre le cluster lit ses `Secret` : il est dans le périmètre de confiance.
- (−) k3s est la seule distribution éprouvée. OpenShift, qui impose ses propres identifiants d'utilisateur, n'est pas revendiqué.
- (−) Un outil de plus en CI, Helm, épinglé par empreinte comme les autres.

**Alternatives envisagées**

- **Des manifestes simples ou Kustomize** : aucun outil de plus, mais la liste des proxys, les contrôles de valeurs et le budget de connexions se feraient à la main.
- **Un opérateur Kubernetes** : un programme de plus à écrire, avec des droits étendus sur le cluster. Trop tôt.
- **Un chart par service et un chart qui les rassemble**, prévu dans `docs/development/repository-structure.md` : treize versions à accorder, pour des services qui ne se déploient pas séparément.
- **Installer PostgreSQL, Redis et le stockage avec le chart** : plus simple à essayer, mais ces composants deviendraient ceux qu'on garde en production, sans sauvegarde ni bascule éprouvées.
- **Accepter les clés en `0440 root:groupe`** : évite la copie, mais assouplit une règle de sécurité partout, y compris hors de Kubernetes.
- **L'affinité de l'entrée au lieu du registre partagé** : dépend du contrôleur d'entrée, et ne survit pas à l'arrêt d'une Gateway. ADR-0215 l'a déjà écartée pour les terminaux.
- **Un `Deployment` pour l'Audit Service** : deux processus se recouvrent à chaque mise à jour.
- **Un maillage de services pour le chiffrement** : perd l'identité de l'appelant, voir ADR-0010.

**Confirmé par le propriétaire du projet, 30 décembre 2026**

1. **Dépendances à la charge de l'exploitant** : le chart n'installe ni PostgreSQL, ni Redis, ni stockage, ni Transit.
2. **Où trouver l'image.** Rien n'est publié aujourd'hui, et ADR-0094 réserve la publication au propriétaire du projet. Pour l'instant, l'exploitant construit l'image et la pousse dans son registre. Publier des images signées ferait l'objet d'une étape à part.
3. **L'Audit Service en un seul exemplaire** pour cette version : une panne arrête les nouvelles sessions le temps de son retour.

**Mise en œuvre**

*30 décembre 2026 — incrément (a), première partie : le verrou de la chaîne d'audit (règle 15)*

- Les six chemins qui prolongent la chaîne prennent le même verrou, relisent la tête dans la même transaction, et refusent un événement signé sur une autre tête. L'événement est alors signé à nouveau, 50 fois au plus.
- **Prouvé** : deux vrais Audit Services écrivent 200 événements chacun en même temps ; les 400 sont là, aucune tête n'est prolongée deux fois, et chacun des deux répond `200` à `verify-chain`. Les mêmes écritures brisaient la chaîne avant.
- **Un processus figé ne garde pas le verrou** : PostgreSQL le reprend après 10 s sans commande. Sans ce délai, un nœud perdu au mauvais instant aurait arrêté l'audit jusqu'à ce que le serveur remarque la connexion morte.
- **Coût mesuré** : un ajout passe de 0,32 à 0,65 ms en médiane, base sur la même machine. Avec une base distante, compter quatre allers-retours de plus.
- **Mutations** : 10, toutes tuées. Une avait d'abord survécu (la tête non relue à la fin d'une détection) ; le test la couvre maintenant.
- **Limite** : un Audit Service d'avant cette version ne prend pas le verrou. L'arrêter avant de démarrer le nouveau.
- **Choix renversables** : les 10 s, les 50 essais.

*30 décembre 2026 — incrément (a), deuxième partie : le registre partagé des écrans et des ateliers (règle 16)*

- `WEB_SCREEN_ATTACH_STORE=redis` met ces ouvertures dans Redis, avec une identité, un espace de noms et une clé à elles. Redis choisi et injoignable arrête le démarrage ; muet ensuite, il fait répondre `503`. Il n'y a pas de repli.
- **Prouvé** : deux Gateways qui ne partagent que Redis, en TLS 1.3 avec certificat client et les droits exacts de Compose, se relaient à chaque étape d'une ouverture. Un ticket présenté 30 fois en même temps à trois registres n'est dépensé qu'une fois. Les tests du registre en mémoire passent, inchangés dans leurs attentes, sur les deux.
- **Une place est un bail de 30 s**, renouvelé toutes les 10 s : une Gateway tuée ne garde pas la place d'une session. Un flux ouvert survit à une panne de Redis, car le proxy le coupe sans lui.
- **Mutations** : 27, toutes tuées. Deux avaient d'abord survécu ; un test couvre maintenant chacune.
- **Limite** : le défaut reste `memory`, pour les installations à une Gateway. Une seconde Gateway laissée ainsi n'est pas détectée ; le chart imposera `redis`.
- **Choix renversables** : le défaut `memory`, les 30 s, une identité Redis de plus plutôt que celle des terminaux.

*30 décembre 2026 — incrément (a), troisième partie : l'arrêt progressif des proxys (règle 17)*

- Les quatre proxys suivent la même règle, dans leur registre commun des sessions ouvertes : pas de nouvelle session, une session ouverte garde le droit d'ouvrir un onglet ou un tunnel de plus, départ avec la dernière. Un second signal met fin à l'attente.
- **Prouvé sur de vrais processus** pour SSH, PostgreSQL (atelier et `psql`), VNC et un vrai cluster k3s : nouvelle session refusée, la session ouverte continue, puis coupure dite à l'opérateur. Pour SSH, en plus : terminaison immédiate pendant l'attente, départ avec la dernière session, coupure à la fin du délai, et arrêt immédiat sans délai.
- **Deux défauts trouvés par ces essais, corrigés.** Le Database Proxy partait avant d'avoir dit au navigateur pourquoi sa connexion finissait ; chaque proxy attend maintenant que ce soit dit. Un écran coupé ainsi annonçait « cible injoignable » ; un code de fin de plus, 16 `proxy_stopping`, dit le redémarrage.
- **Même sans délai, l'arrêt est plus propre** : SSH et écrans finissent leur audit avant que le processus parte, 5 s au plus.
- **Mutations** : 25, toutes tuées. Une avait d'abord survécu (une attente rendue deux fois) ; un test la couvre.
- **Limites** : pendant l'arrêt, une session attribuée à ce proxy ne s'ouvre nulle part ailleurs, car le Broker choisit le proxy d'après l'identifiant de la session, sans repli. RDP suit le même code que VNC, mais n'a pas eu son propre essai.
- **Choix renversables** : l'onglet de plus pour une session ouverte, le second signal, les 5 s, le motif `proxy_stopping`.

*30 décembre 2026 — incrément (a), quatrième partie : l'écouteur TLS de la Gateway (règle 10) et la copie des clés (règle 7). L'incrément (a) est complet.*

- **La Gateway sert en TLS** avec `PUBLIC_TLS_CERT_FILE` et `PUBLIC_TLS_KEY_FILE`, les deux ou aucune. Elle relit le certificat sans redémarrage, par le même code que les identités internes. TLS 1.2 reste accepté, contrairement aux appels entre services : des proxys inverses courants ne parlent pas TLS 1.3 à ce qui est derrière eux.
- **Chaque service a une commande `copy-keys`**, pour le conteneur d'initialisation. Les contrôles `0600`/`0400` des services n'ont pas changé.
- **Prouvé sur de vrais processus** : connexion d'un utilisateur en TLS, refus en clair, certificat renouvelé servi sans redémarrage, démarrage refusé sur un réglage incomplet ; une clé en `0440` refusée par le Session Broker, puis acceptée une fois copiée.
- **Mutations** : 26. Une avait d'abord survécu (fichiers rechargés à chaque intervalle) ; un contrôle la tue. Une survit parce qu'elle ne change rien : permettre TLS 1.0 est sans effet, les suites retenues n'existent qu'à partir de TLS 1.2.
- **Pas encore éprouvé** : la copie depuis un vrai `Secret`, et une vraie entrée devant la Gateway en TLS. L'incrément (b) le fera avec le chart.
- **Choix renversables** : les noms des variables et de la commande, TLS 1.2, la limite de 1 Mio.

*30 décembre 2026 — incrément (b) : le chart, ses refus, l'installation sur k3s*

- `deploy/helm/openbastion` : un chart, dont `services.yaml` est la table de tous les services (appels, variables, secrets). Il refuse de s'installer sur une valeur manquante ou dangereuse, et la nomme : image sans empreinte, secret écrit dans les valeurs, Gateway sans TLS, plusieurs Gateways sans Redis, budget PostgreSQL dépassé. `deploy/helm/admin-cli.sh` lance une commande d'administration dans un pod éphémère.
- **Prouvé sur un vrai k3s** : installation sous Pod Security `restricted`, clés copiées depuis de vrais `Secret`, utilisateur créé par la CLI, session SSH enregistrée, chaîne d'audit vérifiée, mise à jour qui garde les données. Aucun secret dans les pods ni dans les journaux.
- **La table est comparée au code** : les flux ouverts à la liste des appelants de chaque service, et chaque variable à celles que le programme lit.
- **Trouvé** : un pod peut démarrer avant que le cluster applique ses règles réseau, et sa première connexion est refusée. La CLI réessaie pendant 20 s ; un service redémarre.
- **Limite** : k3s seulement, sans vrai contrôleur d'entrée devant la Gateway.

*30 décembre 2026 — incrément (c) : plusieurs exemplaires, règles réseau, budgets, cert-manager*

- Deux exemplaires par défaut, répartis sur les nœuds, avec un budget d'interruption ; une adresse publique par instance de proxy ; l'Audit Service n'a pas de réglage du nombre.
- **Prouvé sur un vrai cluster** : l'espace de noms est fermé dans les deux sens, et seuls les flux de la table passent. Sur trois nœuds, six écrans ouverts à travers deux Gateways et leur vidéo relue.
- **Les sondes interrogent `/healthz`, pas `/readyz`** : `/readyz` parle de dépendances communes à toutes les instances, et les retirerait toutes en même temps. Les proxys l'interrogent eux-mêmes avant chaque session.
- **Limite** : cert-manager lui-même n'a pas tourné, ses images ne sont pas joignables d'ici. Les certificats demandés sont comparés, un par un, à ceux de l'autorité de développement.
- **Choix renversables** : la répartition est une préférence, pas une obligation ; `/healthz`.

*30 décembre 2026 — incrément (d) : le banc de pannes. ADR-0241 est complet.*

- Chaque ligne du tableau des pannes, sauf la perte de Transit, est jouée en CI sur un k3s à trois nœuds (`helm.yml`), et les durées sont affichées. Celles du guide, [`kubernetes.md`](../deployment/kubernetes.md) §7, viennent d'un passage sur une machine à 4 cœurs.
- **Mise à jour** : une session SSH et un écran ouverts avant continuent pendant l'arrêt progressif. Le trou le plus long sans nouvelle session est de 7,8 s, avec 20 s d'attente par proxy.
- **Nœud perdu** : la session au repos de l'autre nœud continue ; rien ne s'ouvre ni ne se termine tant que personne n'a marqué le nœud, puis les sessions s'ouvrent à nouveau et la chaîne d'audit est entière.
- **Trois faits que ce texte ne disait pas** :
  - avec un seul DNS de cluster, la perte de son nœud arrête toute l'installation : le guide en exige deux ;
  - pendant l'absence de l'Audit Service, une commande tapée n'est pas exécutée et sa session est coupée, car le Command Recorder veut un point de contrôle confirmé ; `high-availability.md` disait le contraire, c'est corrigé ;
  - une commande tapée avant que le cluster retire le nœud perdu peut couper une session de l'autre nœud, si le Command Recorder joint était dessus.
- **Contre-épreuves (règle 20)** : 32, toutes détectées : 29 règles retirées une à une d'une copie du chart, vues par les tests de rendu, et trois rejouées sur un vrai cluster — sans règles réseau, le Vault se joint de partout (règle 9) ; avec les écrans en mémoire, le ticket est refusé (règle 16) ; sans attente, les sessions ouvertes sont coupées par la mise à jour (règle 17). Trois avaient d'abord survécu ; les tests les couvrent. La règle 15 avait la sienne en (a).
- **Limites** : la haute disponibilité des dépendances, la perte de Transit, l'arrêt progressif d'une session RDP et un autre réseau que celui de k3s ne sont pas éprouvés.
- **Choix renversables** : 300 s d'attente par défaut, le banc à chaque changement plutôt qu'une fois par semaine.

**Additif du 30 décembre 2026 — un pod reçoit un jeton du cluster (ADR-0242)**

La règle 6 disait qu'aucun pod n'en reçoit. **`target-discovery`, éteint par défaut, est la seule exception.** Son jeton dure une heure, est lié à son pod et ne permet que de lister les `OpenBastionTarget` des espaces nommés : un `Role` par espace, aucun `ClusterRole`. Il a son propre compte de service ; les autres pods gardent le leur, sans droit et sans jeton. Le profil `restricted` s'applique à lui comme aux autres.

**Additif du 31 décembre 2026 — les fichiers que nomme `IDENTITY_PROVIDERS_FILE`**

- **Le manque** : le chart montait ce fichier et refusait ceux qu'il nomme (certificat SAML, table des rôles, secret d'un client OIDC, mot de passe d'un annuaire). Plusieurs fournisseurs, SAML et SCIM ne pouvaient donc pas être activés dans un cluster.
- **La règle** : `services.authentication.identityProviders` les nomme, `files` depuis la `ConfigMap` et `secrets` depuis le `Secret`, avec les mêmes contrôles et la même copie des clés (règle 7) que les autres. Ce sont des noms choisis par l'administrateur, en minuscules : ils ne peuvent pas désigner une clé que le chart connaît, comme `DATABASE_URL`.
- **Prouvé sur un vrai k3s** à un nœud : un fournisseur SAML avec SCIM et un annuaire activés par une mise à jour ; un départ annoncé à travers la Gateway ; un nom de fichier erroné, que le cluster signale sans arrêter ce qui tourne. 17 contre-épreuves, toutes détectées.
- **Écarté** : que le chart lise le JSON pour en déduire les noms. Il faudrait l'écrire dans les valeurs, et le chart ne crée ni `ConfigMap` ni `Secret`.
- **Limites** : le chart ne redémarre pas le service quand le contenu change ; aucune connexion SAML n'a été menée au bout dans le cluster, faute d'un fournisseur sur ce banc.
- **Choix renversables** : le nom du réglage, `/files` et `/keys`, les minuscules.
- **Précision sur l'effet d'une mise à jour complète** : une session SSH continue **au repos**. Une commande tapée pendant que l'Audit Service redémarre coupe sa session, comme lors d'une panne : environ cinq secondes mesurées. Le banc joue désormais la mise à jour des seuls proxys, où une commande doit passer, puis la complète.
