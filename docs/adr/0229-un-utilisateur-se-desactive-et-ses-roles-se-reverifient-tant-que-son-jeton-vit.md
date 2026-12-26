# ADR-0229 — Un utilisateur se crée, change de rôles et se désactive par l'API publique ; un compte désactivé n'entre plus, et ses rôles se revérifient tant que son jeton vit

**Statut** `Accepté` · proposé et accepté le 23 décembre 2026 par le propriétaire du projet (« Accepter ADR-0229 »), avec les cinq propositions de fin de document. **Incréments (a) et (b) mis en œuvre le même jour, (c) et (d) le lendemain**, voir la fin du document.

**Contexte** — GAP-021. Aucune commande ne désactive un utilisateur. Un départ ou un compte compromis se traite aujourd'hui en SQL, dans la base d'Authentication.

Relevé dans le code le 23 décembre 2026 :

- **La désactivation n'arrête pas la connexion.** La colonne `users.disabled_at` existe (ADR-0138). Le Workflow Service, le Session Broker, la connexion par passkey et la liste des appareils la lisent ; la connexion par mot de passe, LDAP et OIDC, non. Mesuré par un essai sur les magasins en mémoire : un compte local désactivé se connecte avec son mot de passe, et `/auth/v1/verify` accepte son jeton avec tous ses rôles. Pour LDAP et OIDC, c'est lu dans le code, pas essayé.
- **Un jeton vaut une heure, avec les rôles du jour de la connexion.** `verify` contrôle la signature et la date, jamais la base. Un rôle retiré garde donc son effet jusqu'à une heure sur tout ce qui n'est pas une session (coffre, politiques, enregistrements, journal). Les sessions, elles, sont coupées (ADR-0223).
- **Un groupe retiré dans l'annuaire n'a d'effet qu'à la connexion suivante.** Les rôles sont recalculés à ce moment-là seulement (ADR-0035, ADR-0061). Une session ouverte reste donc ouverte.
- **Un utilisateur se crée par la CLI seulement**, avec un mot de passe que l'administrateur connaît et que le titulaire ne peut pas changer : aucune route ne le permet. **La création n'est pas écrite à l'audit.** Les rôles d'un compte local ne se changent qu'en SQL.
- **Le mapping des groupes existe déjà** : une table de groupes vers rôles par fournisseur (`role_map_file`). L'analyse de GAP-021 disait le contraire ; elle est corrigée avec cet ADR.

Invariants touchés : ADR-0016 (budget), ADR-0017 (réduire un accès n'attend pas l'audit), ADR-0035, ADR-0061 et ADR-0076 (rôles tirés du fournisseur), ADR-0062 (code d'administrateur), ADR-0064 (pas de jeton sans audit), ADR-0097 (preuve liée à une action), ADR-0212 (journal), ADR-0214 (`GET /directory/users`), ADR-0223 (réévaluation).

**Décision**

*Un compte désactivé n'entre plus*

1. **Toutes les connexions refusent un compte désactivé**, quel que soit le fournisseur et à chaque étape du second facteur. Le contrôle est au point unique où un jeton est émis, et de nouveau avant d'ouvrir un défi. La réponse est celle d'un mauvais mot de passe ; l'audit reçoit `auth.login_refused` avec `reason=account_disabled`.
2. **Chaque vérification de jeton relit la ligne de l'utilisateur**, par sa clé primaire.
   - Compte absent ou désactivé : `401`.
   - Jeton émis avant la dernière désactivation : `401`, même si le compte a été réactivé depuis.
   - Rôles rendus : **ceux du jeton qui sont encore ceux du compte**. Un rôle retiré cesse aussitôt. Un rôle gagné attend une nouvelle connexion, parce qu'il peut exiger un second facteur que ce jeton n'a pas prouvé.
   - Base muette : `503`, et la Gateway refuse la requête. Pas de cache : il rouvrirait la fenêtre que ce point ferme.

*Les gestes d'administration*

3. **Routes publiques, par la Gateway** ; l'acteur vient du jeton. `GET /directory/users?ids=` (ADR-0214) ne change pas.

   | Route | Effet | Droit : ressource, action |
   |---|---|---|
   | `GET /directory/users/search`, `GET /directory/users/{id}` | nom, fournisseur, rôles, état ; 50 par page | `directory:user-admin`, `directory:user:read` |
   | `POST /directory/users` | crée un compte **local** | `directory:user-admin`, `directory:user:create` |
   | `PUT /directory/users/{id}/roles` | remplace les rôles d'un compte **local** | `directory:user-admin`, `directory:user:update` |
   | `POST /directory/users/{id}/disable` | désactive, tout fournisseur | `directory:user-admin`, `directory:user:disable` |
   | `POST /directory/users/{id}/enable` | réactive | `directory:user-admin`, `directory:user:enable` |
   | `POST /directory/users/{id}/activation-code` | donne un nouveau code d'activation à un compte **local** | `directory:user-admin`, `directory:user:reset` |

   Chaque écriture demande un motif, avec les bornes d'ADR-0224 (10 caractères à 256 octets), et la révision lue : une révision périmée donne `409`. Les écritures prennent un jeton du budget d'actions. Les rôles d'un compte LDAP ou OIDC viennent de son fournisseur : les changer ici donne `409`.
4. **Donner un rôle est un droit par rôle.** Chaque rôle ajouté ou retiré exige `directory:role:assign` sur `directory:role:{rôle}`. Réactiver un compte ou lui donner un code d'activation l'exige pour **chaque rôle qu'il porte**, car celui qui remet le code peut s'en servir. Sans cela, gérer les utilisateurs suffirait pour se fabriquer un administrateur.
5. **Personne n'agit sur son propre compte** (`403`). L'acteur d'une désactivation reste donc actif ; seuls deux administrateurs qui se désactivent en même temps peuvent n'en laisser aucun. La CLI est le recours.
6. **Désactiver coupe tout, dans une seule transaction** : l'état, l'événement d'ADR-0223 (sessions coupées avec la cause `user_inactive`), les défis, les appareils de confiance, les approbations de connexion et les preuves d'action en cours. Les clés de sécurité, passkeys et TOTP restent, pour la réactivation.
7. **Aucun utilisateur ne s'efface.** L'audit, les politiques et les approbations citent son identifiant. Son nom de connexion n'est pas réutilisable.
8. **Un administrateur ne connaît plus le mot de passe d'un autre.** Créer un compte ne prend pas de mot de passe et rend un **code d'activation** montré une fois, valable 24 h et à usage unique, comme le code d'enrôlement d'ADR-0062. Le titulaire l'échange contre un mot de passe de son choix sur `POST /auth/activate`, soumise au verrou d'ADR-0181. Un code ne lève jamais un second facteur. S'en servir invalide les jetons déjà émis.

*Second facteur et audit*

9. **Ce qui donne un accès redemande un second facteur ; ce qui en retire, non.** Créer, réactiver, ajouter un rôle ou donner un code exigent une preuve à usage unique (ADR-0097), étendue à ces actions et liée à l'utilisateur visé et à l'empreinte de la demande. Si l'installation n'a pas de second facteur, ces quatre gestes restent à la CLI et la route répond `403`. Désactiver ou seulement retirer des rôles passe sans code, comme en ADR-0224.
10. **L'audit suit le même partage.** Pour ce qui donne un accès, l'événement est écrit **avant** : audit muet, rien n'est fait. Pour ce qui en retire, l'événement est **dû**, écrit dans la même transaction puis envoyé jusqu'à acceptation : une panne de l'audit n'empêche pas de couper.
    - Événements : `auth.user_created`, `auth.user_roles_changed`, `auth.user_disabled`, `auth.user_enabled`, `auth.user_activation_code_issued`, `auth.user_activated`, `auth.user_directory_revoked`.
    - Détails : rôles ajoutés et retirés, motif. Jamais le code, ni un mot de passe.
11. **La CLI garde tous ces gestes** sur l'écoute interne, avec son certificat, sans second facteur : amorçage et secours. Elle est auditée de la même façon. `user create` avec un mot de passe reste possible, et est désormais écrite à l'audit.

*L'annuaire relu entre deux connexions*

12. **Les comptes LDAP et Active Directory sont relus toutes les 15 minutes** (`DIRECTORY_RESYNC_INTERVAL`, de 5 min à 24 h), par leur identifiant stable et avec le compte de service, comme le fait déjà la connexion par passkey (ADR-0176).
    - Les rôles qui changent sont écrits et signalés au Broker (ADR-0223).
    - Entrée absente ou désactivée, ou plus aucun groupe déclaré : le compte n'a **plus aucun rôle**, et ses jetons ne valent plus rien. `disabled_at` n'est pas touché : il dit une décision prise ici, pas celle de l'annuaire.
    - Annuaire muet : rien ne change, une alerte. Une panne n'est pas un départ.
    - **Garde contre une erreur de configuration** : si une passe devait retirer tous leurs rôles à plus de la moitié des comptes d'un annuaire, et à 10 au moins, elle n'applique rien et alerte. Une base de recherche mal écrite ne doit pas couper toute l'exploitation.
    - Une seule réplique relit un annuaire à la fois.
13. **Un compte OIDC n'est pas relu.** Il faudrait garder un jeton de rafraîchissement par personne, ou un accès à l'API de chaque fournisseur. Son départ prend effet à la connexion suivante, ou aussitôt par `disable`.
14. **Pas de table de groupes.** L'analyse en proposait une. Un rôle est déjà ce que portent plusieurs personnes et ce que visent les politiques ; un groupe local serait un second nom pour la même chose, et un détour de plus pour savoir qui a quel droit.

```mermaid
sequenceDiagram
    participant U as Administrateur
    participant G as API Gateway
    participant Z as Authorization
    participant A as Authentication
    participant B as Session Broker
    participant J as Audit Service
    U->>G: POST /directory/users/{id}/disable (motif, revision)
    G->>A: verify : compte actif, roles encore valides
    G->>Z: directory:user:disable
    G->>A: disable, acteur tire du jeton
    A->>A: une transaction : etat, defis, appareils, signalement, evenement du
    A-->>U: 200
    A->>B: reevaluer les sessions de cet utilisateur
    B->>B: coupe, cause user_inactive
    A->>J: auth.user_disabled, du jusqu'a acceptation
```

**Mise en œuvre**, une PR par incrément :

- **(a)** points 1, 2, 5 à 7, 10 et 11 : le refus partout, et `user disable`, `user enable`, `user set-roles` par la CLI. C'est ce qui ferme le défaut.
- **(b)** points 12 et 13 : l'annuaire relu.
- **(c)** points 3, 4, 8 et 9 : les routes publiques, le code d'activation, la preuve de second facteur.
- **(d)** l'écran de l'Admin UI, sans donnée simulée (ADR-0195).

**Vérifications exigées**

- Rouge d'abord : un compte désactivé est refusé par mot de passe, LDAP, OIDC, passkey, code de récupération, appareil de confiance et approbation, et quand la désactivation tombe entre le mot de passe et le second facteur.
- Un jeton émis avant la désactivation est refusé à la requête suivante, puis encore après réactivation. Un rôle retiré n'agit plus ; un rôle gagné n'apparaît pas dans un vieux jeton.
- Processus réels : désactiver coupe une session ouverte ; audit arrêté, la coupure a lieu et l'événement arrive ensuite, une fois.
- Attaques : se donner un rôle, donner un rôle sans en avoir le droit, réactiver ou réinitialiser un administrateur sans ce droit, agir sur soi, rejouer une preuve ou un code, s'en servir pour un autre utilisateur.
- Annuaire : groupe retiré, entrée effacée, désactivée, annuaire arrêté, base de recherche fausse, deux répliques. OpenLDAP et Samba réels, en CI.
- Coût mesuré de la lecture ajoutée à chaque requête. Mutations sur chaque garantie.

**Conséquences**

- (+) Attendu, rien n'est mis en œuvre : un départ se traite en un geste, et prend effet à la requête suivante partout.
- (−) **La base d'Authentication devient nécessaire à chaque requête authentifiée**, et plus seulement à la connexion : si elle tombe, tout s'arrête. La lecture ajoutée n'est pas mesurée.
- (−) **Un départ chez un fournisseur OIDC ne coupe pas une session ouverte** tant que personne ne désactive le compte ici.
- (−) Un groupe retiré de l'annuaire garde son effet jusqu'à un intervalle, 15 min par défaut, et plus longtemps si l'annuaire est muet ou si la garde du point 12 joue. La garde protège l'exploitation contre une erreur, au prix d'un vrai départ massif à confirmer à la main.
- (−) Une politique `allow` sur `*` couvre aussitôt ces nouvelles ressources. Son titulaire peut déjà créer des politiques ; à relire quand même avant la mise à jour.
- (−) Au premier démarrage, seule la CLI peut agir : il faut écrire des politiques pour ouvrir ces routes.
- (−) L'événement dû est gardé dans la base d'Authentication, non signée. Qui peut y écrire peut le falsifier, mais il peut déjà se donner n'importe quel rôle.
- (−) Celui qui remet un code d'activation peut s'en servir à la place du titulaire. L'audit le montre ; le point 4 borne ce qu'il y gagne.
- (−) Le motif est un texte libre dans une chaîne qui ne s'efface pas.
- (−) Les bornes (15 min, 24 h, la moitié, 10 comptes) sont choisies, pas mesurées.

**Alternatives envisagées**

- **Raccourcir le jeton à quelques minutes** : réduit la fenêtre sans la fermer, et demande un jeton de rafraîchissement, donc une base relue quand même.
- **Une liste de jetons révoqués** : la même lecture à chaque requête, avec un état de plus à tenir.
- **Rendre les rôles actuels au lieu de l'intersection** : un rôle gagné servirait sans le second facteur qu'il exige.
- **Des groupes locaux et leurs appartenances** : voir le point 14. Pourra revenir si des politiques doivent viser des équipes.
- **Effacer un utilisateur** : l'audit citerait un identifiant que plus rien n'explique, et un nom libéré pourrait être repris par un autre.
- **SCIM** : le fournisseur pousserait les départs, y compris pour OIDC. C'est la bonne suite du point 13, mais c'est une surface publique de plus, à décider à part.
- **Un mot de passe provisoire choisi par l'administrateur** : deux personnes le connaissent, et rien n'oblige à le changer.

**Décidé par le propriétaire le 23 décembre 2026**

| Question | Réponse |
|---|---|
| La suppression d'un utilisateur est-elle seulement logique ? | oui : désactivé, jamais effacé, nom non réutilisable |
| Chaque requête authentifiée relit-elle la base, au prix d'une dépendance de plus ? | oui ; sinon un compte désactivé agit encore jusqu'à une heure |
| Sans second facteur configuré, créer un compte ou donner un rôle reste-t-il à la CLI ? | oui ; sinon un jeton volé suffit pour créer un administrateur |
| Une passe qui retirerait leurs rôles à plus de la moitié d'un annuaire s'arrête-t-elle ? | oui, avec une alerte ; sinon une erreur de configuration coupe tout le monde |
| Renoncer à la table de groupes proposée par l'analyse ? | oui |

**Incrément (a) mis en œuvre le 23 décembre 2026**

Les points 1, 2, 5 à 7, 10 et 11 suivent la décision, par la CLI. Le point 5 n'a pas encore d'objet : la CLI agit sous un certificat, pas sous un compte. Ce que le code précise :

- **Un refus est aussi compté comme un mauvais mot de passe.** Sans cela, le verrou d'ADR-0181 aurait distingué un compte désactivé dont le mot de passe est bon. Derrière un verrou, la réponse reste celle du verrou.
- **« Avant la dernière désactivation » est un compteur, pas une date** : `users.token_epoch`, recopié dans le jeton. Une date de jeton n'a qu'une seconde de précision. Le compteur avance aussi à la réactivation : un compte désactivé à la main en SQL garde ainsi ses vieux jetons refusés.
- **Personne n'est déconnecté par la mise à jour** : un jeton sans compteur vaut zéro, comme les comptes.
- **Désactiver deux fois coupe deux fois**, et garde la première date. C'est voulu : la première a pu être faite à la main.
- **Un changement de rôles qui en donne et en retire attend l'audit en entier.** Le couper en deux laisserait un état que personne n'a demandé.
- **La Gateway ne prend que `401` pour un refus du jeton.** Avant, une panne d'Authentication répondait `401`, et un client jetait un jeton encore bon. C'est maintenant `503`.
- **Une longue liste de rôles tient en plusieurs détails** (`roles_added`, `roles_added_2`…), jamais tronquée ; au-delà de cinq détails par liste, la commande est refusée.
- **Les événements dus partent un par un.** Celui que l'Audit Service refuse passe derrière les autres. Une réplique tuée entre l'envoi et sa note l'écrit deux fois, comme en ADR-0034.
- **Le compte de démonstration** (hors production) est créé sans audit : le service doit pouvoir démarrer seul en développement.

**Mesuré** (conteneur de développement, 4 processeurs, PostgreSQL local, 50 000 comptes, trois passages)

| | Médiane | 99e centile | Débit |
|---|---|---|---|
| Signature seule, comme avant | 0,006 à 0,008 ms | 0,03 à 0,04 ms | — |
| Signature et compte relu | 0,16 à 0,18 ms | 0,55 à 0,57 ms | environ 5 000 par seconde, un appel à la fois |
| Le même, 50 appels à la fois, 20 connexions à la base | 1,4 à 1,5 ms | 8,3 à 9,4 ms | 22 700 à 24 500 par seconde |

Une base sur un autre hôte ajoute un aller-retour réseau par requête : non mesuré.

**Vérifié**

- Sur processus réels, en mTLS et PostgreSQL, par la vraie CLI : Audit Service arrêté, un compte désactivé perd son jeton et sa connexion, sa session est coupée en 0,2 s, et l'événement arrive une seule fois au retour de l'audit.
- Une désactivation placée après chacune des lectures du compte, pour cinq façons de se connecter : jamais de jeton, toujours le refus ordinaire.
- 86 mutations, 85 détectées. La dernière est équivalente : valider une transaction déjà en échec l'annule.

**Pas prouvé ici** : LDAP et OIDC sont éprouvés sur des fournisseurs simulés, pas contre un vrai annuaire.

**Incrément (b) mis en œuvre le 23 décembre 2026**

Les points 12 et 13 suivent la décision. Ce que le code précise :

- **Tout est lu avant que rien ne soit appliqué.** Un seul compte illisible arrête la passe, qui est retentée une minute plus tard : une réponse partielle ne se distingue pas d'un départ.
- **La garde compte les comptes actifs qui ont encore un rôle.** Des départs successifs ne s'additionnent donc jamais. Désactiver les comptes réellement partis les sort du compte : c'est ainsi qu'on confirme un départ massif. Moins de 10 départs s'appliquent toujours, même s'ils sont tout l'annuaire.
- **Un verrou temporaire n'est pas un départ.** `pwdAccountLockedTime` est rempli aussi après de mauvais mots de passe. Le prendre pour une désactivation aurait permis à n'importe qui de couper un administrateur en se trompant exprès de mot de passe à sa place. Seule la valeur du verrou permanent (`000001010000Z`) retire les rôles. La connexion par passkey refuse toujours les deux.
- **L'alerte `auth.directory_resync_failed`** part au premier échec, puis toutes les 24 heures tant qu'il dure. Elle porte `reason` : `directory_unavailable` ou `mass_revocation`.
- **Un échange de groupes fait deux événements** : ce qui est retiré l'est aussitôt et son événement est dû ; ce qui est donné attend l'audit. L'incrément (a) ne coupe pas en deux un geste de l'administrateur ; ici, c'est l'annuaire qui décide, et la passe suivante finit le travail.
- **Une connexion pendant la passe l'emporte** : ses rôles sont plus récents que ceux qui viennent d'être lus.
- **Un compte qui perd tout perd aussi ses appareils de confiance**, comme une désactivation. S'il revient dans son groupe, ses rôles reviennent à la passe suivante, ses anciens jetons restent refusés.

**Mesuré** (conteneur de développement, 4 processeurs, OpenLDAP 2.6 local, 5 000 personnes dans un groupe, deux passages) : durée de la lecture d'une passe.

| Comptes relus | `entryUUID` indexé | Sans cet index |
|---|---|---|
| 100 | 0,08 s | 0,5 s |
| 1 000 | 0,8 s | 5,2 à 5,3 s |
| 5 000 | 4,0 à 4,2 s | 25,8 à 26,1 s |

Il y a deux requêtes par compte, l'une après l'autre : un annuaire distant y ajoute deux allers-retours par compte, non mesurés.

**Vérifié**

- Sur processus réels, PostgreSQL et un vrai OpenLDAP, avec deux répliques : groupe retiré, entrée effacée, groupe ajouté, annuaire en pause, base de recherche des comptes au mauvais endroit, base des groupes inexistante.
- 67 mutations, toutes détectées, dont deux après l'ajout de tests. L'une montrait que rien n'éprouvait que des départs successifs ne s'additionnent pas dans la garde.
- **En CI seulement, faute de Docker ici** : un vrai Active Directory (Samba), avec un compte désactivé et un groupe imbriqué.

**Incrément (c) mis en œuvre le 24 décembre 2026**

Les points 3, 4, 8 et 9 suivent la décision. Ce que le code précise :

- **La preuve se demande sur place.** Pas de route « démarrer » : la demande envoyée sans preuve reçoit `428` et un défi, et la même demande se renvoie avec la réponse. Authentication calcule elle-même l'empreinte de ce qui est demandé, les deux fois. Une preuve pour `alice` et `dba` ne sert donc ni pour un autre compte, ni pour un autre rôle, ni pour un autre motif.
- **Aucun grant n'est émis** pour un geste sur un compte. Le Session Broker, qui peut demander des preuves de session, ne peut pas en obtenir une ici.
- **La révision se calcule**, sans colonne : rôles, désactivation et `token_epoch`. Aucune écriture ne peut oublier de la faire avancer.
- **Ajouter un rôle annule le code d'activation en attente.** Sinon, celui qui l'a donné pour `dba` prendrait aussi le rôle ajouté ensuite, qu'il n'avait peut-être pas le droit de donner. Désactiver le compte l'annule aussi.
- **Retirer un rôle demande aussi le droit sur ce rôle** (point 4), mais pas de second facteur.
- **Le droit du geste se vérifie avant de lire le compte** : sans lui, un compte qui existe et un qui n'existe pas donnent la même réponse.
- **L'activation ne rend pas de jeton.** Le titulaire se connecte ensuite, avec son second facteur s'il en a un. Elle efface aussi ses connexions en cours et ses appareils de confiance, admis sous l'ancien mot de passe.
- **Une connexion commencée avec l'ancien mot de passe n'obtient pas de jeton** si le titulaire le remplace pendant qu'il est vérifié. Trouvé en relisant, prouvé par un test, corrigé dans `issueWith`.
- **Des preuves fausses verrouillent les gestes de l'administrateur, pas sa connexion** (ADR-0181) ; il peut encore désactiver un compte.
- **Les lectures et les refus sont écrits à l'audit au mieux** : il faut lire un compte pour le désactiver, et l'audit muet ne doit pas l'empêcher (point 10).

**Trouvé au passage et corrigé** : sur PostgreSQL, les contraintes des migrations 008 et 009 refusaient l'action `session:observe`. Le second facteur d'une observation (Shadow, ADR-0205) échouait donc toujours ; le magasin en mémoire, lui, l'acceptait. La migration 021 l'admet, et un test joue désormais chaque action de session sur les deux magasins.

**Mesuré** (conteneur de développement, 4 processeurs, PostgreSQL local, 50 000 comptes) : une page de recherche demande 59 à 67 ms à la base quand un texte est donné, 26 à 29 ms pour la dernière page sans texte. Il n'y a pas d'index de recherche : chaque recherche lit toute la table.

**Vérifié**

- Sur processus réels, en mTLS et PostgreSQL, par l'API publique et la vraie CLI : création, activation, rôles, code, désactivation ; preuve et code rejoués ; rôle donné sans le droit ; collègue administrateur visé par un code ; geste sur soi ; Audit Service arrêté.
- 131 mutations, 130 détectées, dont plusieurs après l'ajout de tests. La dernière ôte une garde doublée : un code TOTP ne sert qu'une fois par compte, quel que soit le défi.

~~**Pas encore là** : l'écran (incrément (d)), et les droits de ces gestes dans `/auth/me/capabilities`.~~ : livrés, section suivante.

## Incrément (d) mis en œuvre (24 décembre 2026)

**Livré**

- **Admin UI, `Accès privilégiés`, onglet `Utilisateurs`** (`/access/users`) : chercher, lire, créer, changer les rôles, désactiver, réactiver, donner un code d'activation. Aucune donnée simulée (ADR-0195).
- **Sept capacités** dans `GET /auth/me/capabilities` (ADR-0131) : `users.read`, `.create`, `.update`, `.disable`, `.enable`, `.reset`, et `users.assignRoles`, vraie dès qu'une politique permet de donner un rôle. La route du geste décide toujours, rôle par rôle.
- **`J'ai un code d'activation`** sur la page de connexion des deux applications (`@openbastion/auth-ui`), pour le titulaire.

**Décisions prises en l'écrivant**, toutes renversables :

- **L'onglet est à côté de la hiérarchie d'approbation**, pas dans les paramètres : ce sont les mêmes personnes, et les paramètres n'écrivent rien.
- **La page d'activation est dans les deux applications** : un titulaire qui n'a que le portail n'ouvre pas l'Admin UI.
- **La preuve part avec la demande exacte qui l'a fait demander.** Le formulaire n'est plus modifiable entre les deux.
- **Une réponse perdue n'est ni un succès ni un échec** : l'écran le dit et relit le compte. Pour une création, il demande de chercher le compte avant de recommencer.
- **Le code ne se ferme que par son bouton**, pas par Échap ni par un clic à côté. La page ne le copie pas, ne le garde pas et ne le journalise pas.
- **Les rôles se saisissent** : aucune route ne liste les rôles existants. Une faute de frappe donne donc un rôle que rien n'ouvre ; l'écran montre ce qui sera donné et retiré avant l'envoi.

**Trouvé dans le navigateur, pas par les tests** : `/access` ouvrait toujours sur `Ressources`. Qui n'avait que le droit sur les utilisateurs, ou seulement sur les politiques, recevait « Accès refusé ». Une destination s'ouvre désormais sur le premier onglet permis.

**Vérifié**

- Dans Chromium, contre Gateway, Authentication, Authorization et Audit Service réels, en mTLS et PostgreSQL : création avec second facteur, activation par le titulaire, sa connexion, refus d'un compte changé entre-temps, désactivation.
- 63 mutations (42 dans les écrans, 21 dans le catalogue de la Gateway), toutes détectées, dont deux après un test ajouté ou resserré.

**Limites** : la clé de sécurité n'est éprouvée que par des tests avec une clé simulée ; pas d'export ni de geste sur plusieurs comptes.
