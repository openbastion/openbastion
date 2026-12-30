# ADR-0240 — Un compte de base de données peut être créé pour une session, puis supprimé

**Statut** `Accepté` · 29 décembre 2026 · demandé par le propriétaire du projet (« rédige l'ADR des comptes de base de données temporaires »), qui l'a accepté le même jour (« Accepter ADR-0240 »). Mise en œuvre commencée : incréments (a), (b), (c) et (d) livrés : l'ADR est mis en œuvre.

**Contexte** — ADR-0237 ouvre les bases de données avec un compte enregistré dans le Vault, le même pour tous les opérateurs. La base ne sait donc pas qui agit, et ce compte existe en permanence. ADR-0207 (point 14) avait renvoyé ce sujet à un ADR séparé, après ADR-0127, livré depuis.

Un compte temporaire se fabrique avec un autre compte, capable de créer des rôles : le **créateur**. Tout l'enjeu est de savoir ce que ce créateur peut faire, et ce qui reste si la suppression échoue.

*Mesuré le 29 décembre 2026 sur PostgreSQL 16.16*

| Question | Résultat |
|---|---|
| Un créateur (`CREATEROLE`, administrateur d'un seul rôle « profil ») peut-il donner un autre rôle ? | Non : refusé, y compris pour `pg_execute_server_program` |
| Peut-il devenir superutilisateur, ou changer le mot de passe d'un compte qu'il n'a pas créé ? | Non |
| Peut-il lire les données du profil ? | Pas d'emblée, mais **il peut s'en donner le droit** |
| Le compte temporaire peut-il prolonger sa validité ou son nombre de connexions ? | Non |
| Peut-il changer **son propre mot de passe** ? | **Oui**, et s'en resservir jusqu'à sa suppression |
| `VALID UNTIL` coupe-t-il une session ouverte ? | **Non** : il n'empêche que les nouvelles connexions par mot de passe |
| `DROP ROLE` coupe-t-il une session ouverte ? | **Non** : la session continue et lit encore les données |
| `DROP ROLE` réussit-il si le compte possède un objet ? | Non : il est refusé |
| Le créateur peut-il couper les sessions du compte ? | Seulement après s'en être donné les droits |
| Faut-il envoyer le mot de passe à la base pour créer le compte ? | Non : elle accepte un vérificateur SCRAM déjà calculé |

Avant PostgreSQL 16, la documentation dit qu'un compte `CREATEROLE` peut donner presque n'importe quel rôle : il vaut un superutilisateur.

**Décision**

*Périmètre*

1. **PostgreSQL 16 ou plus récent d'abord.** Une version plus ancienne est refusée à l'enregistrement et à l'ouverture. Chaque autre moteur demandera ses propres mesures et un ajout daté ici.
2. **C'est un choix par compte**, éteint par défaut : `per_session` au lieu de `shared`. Le changer demande un droit propre et s'écrit à l'audit avant d'avoir effet. Un compte `per_session` n'a **aucun repli** sur le compte partagé : si la création échoue, la session ne s'ouvre pas.
3. **Sur la base, l'administrateur prépare deux rôles** : un profil sans connexion, qui porte les droits, et le créateur. OpenBastion n'écrit jamais les droits du profil ; il fournit le script à relire.

*Qui fait quoi*

4. **Le Password Vault crée et supprime**, par la connexion épinglée et gardée (`pkg/tlspin`, `pkg/targetdial`) déjà exigée des cibles. Le secret du créateur ne quitte jamais le Vault. Le Database Proxy ne reçoit que le compte temporaire. Aucun nouveau service.
5. **Le créateur est contrôlé à chaque ouverture** : ni superutilisateur, ni `CREATEDB`, `REPLICATION` ou `BYPASSRLS`, membre d'aucun autre rôle que le profil et les comptes temporaires en cours. Le profil passe, dans les deux modes, le contrôle qu'ADR-0237 fait en `read_only`. Sinon, refus.
6. **Personne n'ouvre de session avec le créateur** : un compte marqué créateur est refusé par le Broker et par le Vault, accès d'urgence compris.

*Création*

7. **Au moment où le proxy échange son scope à usage unique**, pas avant : un ticket jamais utilisé ne crée rien.
8. **Écrire, auditer, puis créer.** Le Vault enregistre le nom à créer et obtient l'acquittement de l'audit, puis agit. Un arrêt entre les deux laisse une trace à réconcilier, jamais un compte inconnu.
9. **Le nom est `ob_` suivi d'un identifiant aléatoire**, sans nom de personne : les journaux de la base circulent plus largement que l'audit. L'audit relie ce nom à la session et à l'opérateur.
10. **Le mot de passe est tiré par le Vault, envoyé sous forme de vérificateur SCRAM**, et n'est jamais écrit en base. Il n'apparaît donc pas en clair dans les journaux du serveur cible.
11. **Le compte est borné par la base** : une seule connexion, `VALID UNTIL` à la fin de la session plus deux minutes, calculé sur l'horloge de la cible, et le profil comme rôle par défaut, pour que ce qu'il crée appartienne au profil.

*Suppression*

12. **À la fin de la session, dans cet ordre** : interdire la connexion, couper les sessions restantes, rendre au profil les objets possédés, retirer les droits, supprimer le rôle, puis **vérifier qu'il n'existe plus**. L'ordre vient des mesures : supprimer d'abord laisserait vivante une connexion ouverte avec un mot de passe changé.
13. **Une suppression non confirmée n'est jamais dite réussie** (ADR-0127, point 5). Elle est retentée avec un délai croissant et affichée sur la page du compte, avec le nom du rôle et la cause. Au-delà de 15 minutes, elle notifie les administrateurs.
14. **La suppression n'attend pas l'audit.** S'il est en panne, l'événement reste dû et repart ensuite : retarder la fermeture d'un accès serait le mauvais choix.
15. **Le balayage ne supprime que ce que le Vault a inscrit.** Un rôle `ob_…` inconnu est signalé, jamais supprimé : il peut appartenir à une autre installation (ADR-0239).
16. **Un compte aux suppressions en attente reste utilisable jusqu'à 10 rôles**, puis refuse les ouvertures.

**Preuve attendue** — sur de vrais PostgreSQL, chacune avec sa contre-épreuve :

- mot de passe changé pendant la session, puis connexion directe : coupée à la fin ;
- Vault tué entre chaque étape de la création et de la suppression ;
- cible coupée pendant la suppression, puis revenue ;
- créateur trop puissant, profil trop puissant, version 15 : refusés ;
- mot de passe absent des journaux de la cible, du Vault, de l'audit et de la base ;
- deux sessions simultanées du même compte, isolées l'une de l'autre.

**Incréments** : (a) schéma, contrats et contrôle du créateur ; (b) création et suppression dans le Vault, réconciliation comprise ; (c) raccord du Broker et du proxy, éprouvé de bout en bout ; (d) écrans et guide d'administration. L'option ne s'active qu'après (c).

**Conséquences**

- (+) La base distingue enfin les sessions, et ses propres journaux mènent à l'opérateur par l'audit.
- (+) Hors session, aucun compte d'accès aux données n'est actif, sauf le créateur.
- (−) **Le Vault détient un compte plus sensible qu'avant.** Le créateur peut se donner les droits du profil : qui le vole lit et modifie ce que le profil atteint. Sa rotation reste manuelle dans cette décision.
- (−) Le Vault ouvre des connexions PostgreSQL vers les cibles : il lui faut un accès réseau aux bases.
- (−) Une cible qui ne répond plus à la fin d'une session garde un rôle. `VALID UNTIL` ferme les nouvelles connexions, mais une connexion directe déjà ouverte vit jusqu'au retour du Vault.
- (−) En écriture, ce que l'opérateur a créé reste, au nom du profil : une fonction ou un déclencheur survit à sa session. Un objet créé dans une autre base du même serveur bloque la suppression, qui reste signalée.
- (−) Chaque ouverture ajoute une connexion et plusieurs commandes à la cible. Le temps sera mesuré à l'incrément (b).

**Alternatives envisagées**

- **Le Database Proxy crée le compte** : il recevrait le secret du créateur, alors qu'il lit des données hostiles.
- **Un superutilisateur comme créateur** : plus simple et valable sur toutes les versions, mais un vol donnerait tout le serveur.
- **Se fier à `VALID UNTIL`** : ne coupe aucune session ouverte et laisse un rôle par session.
- **Un compte par opérateur, conservé** : il distingue les personnes, mais multiplie les comptes permanents.
- **Garder un compte partagé et annoncer l'opérateur dans `application_name`** : utile et peu coûteux, mais l'opérateur peut le changer par `SET`. Ne remplace pas cette décision.
- **`SET ROLE` depuis un compte partagé** : l'opérateur reviendrait au compte partagé par `RESET ROLE`.

**Questions tranchées à l'acceptation** — l'ADR a été accepté sans réserve : chaque réponse proposée est retenue.

1. PostgreSQL 16 au minimum ? *Oui ; en dessous, le créateur vaut un superutilisateur.*
2. Le Vault peut-il se connecter aux bases ? *Oui ; il est déjà seul à détenir le secret.*
3. Que faire quand la suppression échoue ? *Signaler et réessayer, puis bloquer à 10 rôles en attente.*
4. Les objets créés restent-ils au nom du profil ? *Oui ; les supprimer détruirait le travail de l'opérateur.*

**Précisions de l'incrément (a), 29 décembre 2026** — livré : colonnes, route, contrôle du créateur, refus de le donner à une session. Aucun compte temporaire n'est encore créé : **un compte `per_session` n'ouvre aucune session**. L'option est éteinte par défaut (`DATABASE_PER_SESSION_ACCOUNTS`).

Choix renversables :

- **Un seul enregistrement** : le compte du Vault est le créateur, et `database_profile` nomme le profil. Pas de second enregistrement à garder d'accord avec le premier.
- **`per_session` est sans retour.** Revenir à `shared` donnerait le créateur à tous ceux qui peuvent ouvrir une session. Pour un accès partagé, il faut enregistrer un autre compte. Le profil, lui, se change en rappelant la route.
- **Le créateur est refusé sous n'importe quel enregistrement** (point 6) : même utilisateur sur le même serveur, reconnu à son adresse **ou** à son certificat épinglé, compte désactivé compris. Le refus vaut aussi pour un scope déjà émis. Deux noms différents pour un même serveur, avec deux certificats, ne sont pas reconnus.
- **Le Vault refuse, le Broker répète la cause** (`creator_never_given`, `409`). Le refus dès la demande de session viendra avec (c), qui change de toute façon ce que le Broker demande.
- **Le profil est contrôlé avec tous les rôles qu'il peut prendre**, pas seulement ceux dont il hérite : `SET ROLE` les lui donnerait. Il ne peut avoir ni attribut d'administration, ni accès aux fichiers ou aux programmes du serveur.
- **Un rôle créé à la main par le créateur le fait refuser** : PostgreSQL l'en rend membre, et le Vault ne connaît pas ce rôle.
- **Le client PostgreSQL du Database Proxy devient `pkg/pgclient`**, partagé avec le Vault. Aucune dépendance nouvelle.

**Pas encore prouvé** : un vrai PostgreSQL 15. Le refus de version est éprouvé sur PostgreSQL 16 en relevant la borne. La requête de contrôle lit des colonnes présentes avant la version 16, mais cela n'a pas été exécuté là.

**Précisions de l'incrément (b), 30 décembre 2026** — livré : le Vault crée le compte quand le proxy échange son scope, le supprime à la fin de la session, et reprend seul ce qui est resté en suspens. Le Session Broker ne le demande pas encore : **un compte `per_session` n'ouvre toujours aucune session**.

**Mesuré** : une ouverture attend son compte 28 ms en médiane, 33 ms au plus sur 20 (Vault, audit et PostgreSQL 16 sur la même machine, sous mTLS). Un réseau réel y ajoute ses allers-retours.

Choix renversables :

- **Le scope porte l'opérateur et la fin de la session**, deux champs ajoutés à `AuthorizeScope`. Sans eux, le compte reste refusé (`creator_never_given`).
- **La fin de la session arrive par la notification qui existe déjà** (`rotate-after-use`, ADR-0044), que le Broker redit jusqu'à ce qu'elle soit notée. Pas de nouvelle route. Si elle n'arrive jamais, le Vault supprime le compte à l'heure de fin.
- **Un scope d'une session finie ne crée plus rien**, même émis avant et jamais échangé.
- **Création en une transaction sur la cible** : ou bien le rôle existe complet, ou bien il n'existe pas. Si la réponse se perd, le Vault le suppose créé et le supprime.
- **Le compte prend le profil à la connexion** (`ALTER ROLE … SET role`). Ce que l'opérateur crée appartient donc au profil dès le départ. S'il quitte ce rôle, ses objets sont donnés au profil à la fin.
- **Pour couper les connexions, le créateur se rend membre du compte ; pour transférer ses objets, il prend le profil le temps de la transaction de suppression.** PostgreSQL l'exige. La première attribution disparaît avec le compte ; la seconde n'est jamais visible hors de la transaction.
- **Balayage toutes les 10 s.** Une suppression en échec est retentée après 10 s, puis de plus en plus tard, jusqu'à 5 minutes. L'alerte `vault.database_account_stuck` part après 15 minutes, puis toutes les 24 heures.
- **Changer le profil n'attend pas la fin des sessions** : chaque compte garde le profil du jour de sa création.
- **Un rôle `ob_…` que ce Vault n'a pas créé fait refuser l'ouverture.** Son nom est dans l'audit et le journal du Vault, jamais dans la réponse. Deux installations ne peuvent donc pas partager un créateur.

**Trouvé en le faisant** : PostgreSQL ne laisse pas un créateur sans privilège couper les sessions d'un rôle qu'il a créé, ni donner des objets à un profil dont il n'a que l'administration. D'où les deux attributions temporaires ci-dessus, vérifiées sur la version 16.

**Limites** : éteindre l'option arrête aussi les suppressions en attente ; le Vault dit au démarrage combien de comptes restent. La liste des comptes en attente n'est pas encore lisible par l'API (incrément (d)). Toujours pas éprouvé sur un vrai PostgreSQL 15, 17 ou 18.

**Précisions de l'incrément (c), 30 décembre 2026** — livré : le Session Broker dit au Vault à qui est la session et quand elle finit, et le Database Proxy ouvre la base avec le compte créé. **Un compte `per_session` ouvre maintenant des sessions**, dans le workbench et par un client natif. L'option reste éteinte par défaut.

Choix renversables :

- **Un client natif donne le nom du profil.** Le compte de la session est tiré au sort pendant la connexion : personne ne peut le nommer d'avance. Le Vault rend les deux noms (`client_user`, champ ajouté à `FetchCredentialResponse`). Le nom du créateur est refusé et n'est pas montré.
- **Un compte par connexion, pas par session.** Un ticket ouvre une connexion et échange un scope : chaque onglet du workbench et chaque client a le sien. L'audit les relie tous à la session.
- **50 comptes au plus par session**, connexions fermées comprises : sinon, une boucle de reconnexions remplirait la base de rôles. Au-delà, il faut une autre session (`session_accounts_limit`).
- **Le refus vient dès la demande de session.** Le Vault dit, en rendant un compte, qu'aucune session ne s'ouvre avec lui (`sessionRefusal`) : le second enregistrement d'un créateur, ou tout compte `per_session` quand l'option est éteinte. Personne n'est donc invité à approuver une session impossible. Le refus au moment du scope reste.
- **L'opérateur lit pourquoi la connexion n'ouvre pas** : compte non créé, trop de suppressions en attente, ou trop de connexions. La cause venue de la base reste dans le journal du Vault.
- **Avec Docker Compose, l'option est un fichier à part** (`docker-compose.database-accounts.yml`) : une installation qui ne s'en sert pas ne change pas.

**Prouvé de bout en bout**, de l'API publique à un PostgreSQL 16 (`TestSessionAccounts_AcrossTheWholePlatform`) : deux sessions isolées, lecture seule respectée, `psql` par le profil, et mot de passe changé par l'opérateur puis connexion directe, coupée à la fin de la session.

**Limites** : une connexion fermée garde son compte jusqu'à la fin de la session. Les écrans ne montrent encore ni le réglage, ni les suppressions en attente (incrément (d)).

**Précisions de l'incrément (d), 30 décembre 2026** — livré : l'Admin UI règle un compte par session, montre les comptes encore sur la base, et le guide d'administration est écrit. L'ADR est entièrement mis en œuvre ; l'option reste éteinte par défaut.

Choix renversables :

- **Une route de lecture, `GET /vault/accounts/{accountId}/session-accounts`** : 200 comptes au plus, ceux dont la suppression échoue d'abord, et le total à côté. Elle nomme des opérateurs et leurs sessions : il faut donc le droit de régler le créateur (`vault:account:database-identity`), pas celui de lister les comptes.
- **Un compte désactivé garde sa liste lisible par l'API** : ce qu'il a créé peut y être encore.
- **La liste des comptes privilégiés ne dit qu'un nombre** (`stuckSessionAccounts`), les suppressions en échec : c'est ce qui demande une action.
- **Le script est écrit dans la page, avec les noms saisis.** Il crée les deux rôles et ne donne aucun droit au profil : l'exemple reste en commentaire. OpenBastion n'en exécute rien. Un nom qui contient un saut de ligne ne produit pas de script.
- **Aucun bouton ne supprime un compte.** Le Vault réessaie seul ; un bouton n'enlèverait aucune des quatre causes d'échec.

**Prouvé dans Chromium**, de l'Admin UI à un PostgreSQL 16 par processus réels sous mTLS (`TestSessionAccounts_InTheAdminUI`) : refus de la base expliqué, script de la page exécuté tel quel puis accepté, compte de session affiché, suppression bloquée par un objet d'une autre base, puis faite seule une fois l'objet retiré.

**Limites** : pour un compte désactivé, la liste ne se lit que par l'API. Toujours pas éprouvé sur un vrai PostgreSQL 15, 17 ou 18.

**Éprouvé sur d'autres versions, 30 décembre 2026** — sur de vrais serveurs PostgreSQL 15.20, 17.12 et 18.7, ce qui lève la limite dite aux incréments (a), (b) et (d).

- **15 : refusé pour sa version**, au contrôle comme à l'ouverture, et aucun compte n'est créé. Sans la borne, le contrôle l'accepterait et la création échouerait sur `GRANT … WITH INHERIT`, que cette version ne connaît pas.
- **17 et 18 : tout ce que fait la 16.** Mêmes 29 paires de créateur et de profil, création, suppression, suppression bloquée, huit créations à la fois ; puis, par processus réels sous mTLS, le Vault tué pendant la création et la suppression, et le parcours de l'API publique à la base. L'Admin UI a été parcourue une fois sur chacune.
- **Trouvé, sans lien avec les comptes** : PostgreSQL 18 range les `NOT NULL` parmi les contraintes, et l'explorateur du workbench les montrait une seconde fois. Il ne les liste plus.
- **En CI** : un job rejoue ces suites à chaque PR sur des images officielles fixées par empreinte, sauf l'Admin UI, qui reste jouée sur la 16.
