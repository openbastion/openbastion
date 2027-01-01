# ADR-0244 — Un fournisseur pousse les départs par SCIM, et ne donne jamais un accès

**Statut** `Accepté` · proposé et accepté le 30 décembre 2026 par le propriétaire du projet (« Accepter les deux ADR »), avec les trois propositions de fin de document

**Contexte** — Un compte OIDC n'est pas relu entre deux connexions (ADR-0229, règle 13), et un compte SAML ne le serait pas non plus (ADR-0243). Quelqu'un qui quitte l'entreprise garde donc sa session ouverte et son jeton, une heure au plus, tant que personne ne le désactive ici. Les annuaires LDAP, eux, sont relus toutes les 15 minutes. ADR-0229 désignait SCIM comme « la bonne suite », à décider à part.

SCIM 2.0 (RFC 7643 et 7644) renverse le sens : le fournisseur (Entra ID, Okta) appelle OpenBastion quand une personne arrive, change de groupe ou part. C'est une route publique de plus, tenue par un secret permanent gardé chez un tiers. Ce qu'un voleur de ce secret pourrait faire décide de toute la conception.

**Décision**

*Ce que SCIM peut faire*

1. **SCIM retire, il ne donne jamais.** Il coupe un accès aussitôt ; il n'ajoute aucun rôle à un compte. Un rôle gagné attend la connexion suivante, où le fournisseur l'atteste dans un jeton ou une assertion signés. Un secret SCIM volé permet donc de couper des accès, pas d'en ouvrir un.
2. **Une personne annoncée n'est pas un compte.** Elle est gardée dans une table à part : identifiant, nom, état, groupes. Le compte est toujours créé à la première connexion.
3. **Le lien se fait à la connexion**, par une valeur que le fournisseur signe : l'`oid` pour Entra ID, dont le `sub` est propre à chaque application, le `sub` sinon, l'identifiant stable en SAML. Elle doit être égale à l'`externalId` annoncé. Jamais par le nom ou l'adresse e-mail.

*Effets*

| Le fournisseur annonce | Effet ici |
|---|---|
| personne inactive ou supprimée | tous ses rôles retirés, jetons sans valeur, sessions coupées (ADR-0223), connexion refusée |
| groupe retiré | les rôles que seul ce groupe donnait sont retirés, les sessions réévaluées |
| groupe ajouté | rien avant la prochaine connexion |
| personne de nouveau active | elle peut se reconnecter |

4. **Une désactivation faite ici l'emporte.** SCIM ne réactive jamais un compte désactivé par un administrateur : `disabled_at` ne change pas (ADR-0229, règle 12).
5. **Une suppression laisse une marque.** La personne reste refusée jusqu'à ce que le fournisseur l'annonce de nouveau. Aucun compte ne s'efface.
6. **`require_provisioned`**, faux par défaut : vrai, seule une personne annoncée et active peut se connecter par ce fournisseur.
7. **La garde contre une erreur de masse** d'ADR-0229 est reprise : si les coupures d'une heure atteignent la moitié des comptes d'un fournisseur, et 10 au moins, les suivantes attendent un administrateur et une alerte part. La réponse au fournisseur est `503`, pour qu'il réessaie.

*La route*

8. **`/scim/v2/`, publique, par la Gateway**, pour les fournisseurs `oidc` et `saml` qui le déclarent. Sinon `404`. Elle a son propre budget de requêtes et des corps de 64 Kio au plus.
9. **Un secret par fournisseur**, de 256 bits, tiré ici, montré une fois, gardé par sa seule empreinte. Il expire : un an au plus, avec une alerte 30 jours avant. Deux peuvent coexister, le temps d'un remplacement. Il n'ouvre aucune autre route, et ne voit que les personnes de son fournisseur. Il se crée et se révoque par la CLI.
10. **Le strict nécessaire de SCIM** : `Users` et `Groups` (créer, lire, remplacer, `PATCH`, supprimer), les filtres `eq` sur `userName`, `externalId` et `displayName`, la pagination, et les trois routes de description. Ni recherche libre, ni envoi groupé, ni mot de passe : un attribut `password` est ignoré et jamais gardé.
11. **L'audit** : un retrait est **dû** et n'attend pas l'Audit Service (ADR-0229, règle 10) ; `auth.scim_user_revoked`, `auth.scim_roles_reduced`, `auth.scim_token_created`, `auth.scim_token_revoked`. L'acteur est `scim:<fournisseur>`. Un changement sans effet n'écrit rien.

**Mise en œuvre**

- **(a)** personnes, secret, coupure et connexion refusée ;
- **(b)** groupes, rôles réduits et garde de masse ;
- **(c)** dans l'Admin UI, l'état SCIM d'un compte et la dernière synchronisation de chaque fournisseur ; le guide pour Entra ID et Okta.

**Vérifications exigées**

- Processus réels et PostgreSQL : une session SSH ouverte est coupée par un `PATCH` ; l'Audit Service arrêté, elle l'est quand même et l'événement arrive ensuite, une fois.
- Attaques : un secret volé n'ajoute aucun rôle et ne réactive personne ; le secret d'un fournisseur ne voit ni ne touche un autre ; expiré ou révoqué, il est refusé ; il est refusé sur les autres routes, et un jeton d'utilisateur l'est ici ; deux personnes au même `externalId` ; filtre malformé ; coupure de masse.
- Les échanges qu'Entra ID et Okta documentent, rejoués tels quels.

**Conséquences**

- (+) Attendu, rien n'est mesuré : un départ prend effet dès que le fournisseur l'annonce, pour OIDC et SAML.
- (−) **Le délai est celui du fournisseur** : Entra ID synchronise par cycles, et non à la seconde. Une coupure urgente reste `disable`, ici.
- (−) **Un secret SCIM volé peut couper des accès**, jusqu'à la garde de la règle 7. Break-glass ne contourne pas une désactivation : il faut un compte local d'administration pour réparer.
- (−) Des groupes sont désormais gardés, ce qu'ADR-0229 (règle 14) évitait. Ce sont ceux du fournisseur : ils ne se modifient pas ici et aucune politique ne les vise.
- (−) Un compte créé avant SCIM n'est lié qu'à sa connexion suivante ; d'ici là, son départ n'est pas vu.
- (−) Non éprouvé contre un vrai Entra ID ni un vrai Okta, faute de tenant.

**Alternatives envisagées**

- **Créer le compte et ses rôles dès l'annonce** : plus courant, mais le secret SCIM suffirait alors pour se faire donner `platform-admin`.
- **Interroger l'API de chaque fournisseur** : un client par fournisseur, et un secret qui lit tout son annuaire.
- **Garder un jeton de rafraîchissement par personne** : autant de secrets que de personnes, et rien pour SAML.
- **La bibliothèque `elimity-com/scim`** : sans version publiée, pour un sous-ensemble que la bibliothèque standard couvre.
- **SCIM pour LDAP** : inutile, l'annuaire est déjà relu.

**Décidé par le propriétaire le 30 décembre 2026**

| Question | Réponse |
|---|---|
| SCIM ne donne jamais un rôle, il attend la connexion suivante ? | oui |
| `require_provisioned` faux par défaut ? | oui : l'allumer trop tôt fermerait la porte à tous |
| La garde de masse retient aussi un vrai départ massif, à confirmer à la main ? | oui |

**Livré (a), le 30 décembre 2026.** Personnes, secret, coupure et connexion refusée. Choix pris en l'écrivant, tous renversables :

- **Pas encore de garde de masse** (règle 7, incrément b) : d'ici là, un secret volé peut couper tous les accès de son fournisseur. `/Groups` répond `404`.
- Une connexion par un fournisseur qui déclare SCIM est refusée si le jeton ne porte pas la valeur de lien (`scim_no_identifier`) : sans elle, un départ ne serait jamais vu.
- Hors Entra ID, un compte d'avant SCIM est relié par son `sub` ou son identifiant SAML sans attendre sa prochaine connexion. Pour Entra ID, dont le `sub` n'est pas l'`oid`, il faut une connexion, comme prévu.
- Un `PUT` qui ne dit rien d'`active` ne change pas l'état : l'oubli d'un fournisseur ne réactive personne.
- Un attribut qu'on ne garde pas est accepté et oublié, au lieu d'être refusé : un refus retiendrait le départ envoyé avec lui.
- Une action de plus que la règle 11 : `auth.scim_token_expiring`, poussée comme alerte.
- Le budget par adresse est de 1 500 requêtes par minute, 100 d'un coup (`SCIM_REQUEST_*`).
- Les formes de requête d'Entra ID et d'Okta sont éprouvées d'après leur documentation lue par un moteur de recherche ; les pages elles-mêmes n'étaient pas joignables. Les échanges ne sont donc **pas** rejoués « tels quels », comme l'ADR l'exige : c'est à faire avec le guide, en (c).

**Livré (b), le 30 décembre 2026.** Groupes, rôles réduits et garde de masse. Choix pris en l'écrivant, tous renversables :

- **Un groupe est reconnu dans la table des rôles** par son `externalId` ou par son `displayName`. S'il n'y est sous aucun des deux, le journal le dit à sa création : le quitter ne retire rien.
- **Seul un départ du groupe agit.** Les rôles perdus sont ceux que la personne avait par ce groupe et par aucun autre groupe annoncé. Un rôle signé sans que son groupe soit annoncé n'est pas touché.
- **Un rôle perdu ne revient pas pendant 15 minutes** par une connexion : elle a pu commencer avant. Remettre la personne dans le groupe lève ce délai. Une connexion à qui il ne reste rien est refusée (`scim_roles_withheld`).
- **La garde ne se rouvre pas avec le temps.** Une fenêtre glissante d'une heure laisserait passer une erreur de masse morceau par morceau, puisque le fournisseur réessaie. Après un refus, seul un administrateur la libère : `openbastion-cli scim confirm-departures`, de 1 à 24 heures, ou `-hours 0` pour garder la garde et repartir de zéro.
- **Elle compte les comptes qui perdent tous leurs rôles**, par un départ ou par un groupe, hors comptes désactivés. Une perte partielle n'est pas comptée.
- Une demande qui passerait la limite est annulée entière, jamais faite à moitié.
- Un `PUT` qui ne dit rien des membres n'en retire aucun. Un `PATCH` répond `204`, sans la liste des membres.
- Deux actions de plus que la règle 11 : `auth.scim_departures_held`, poussée comme alerte, et `auth.scim_departures_confirmed`.

**Livré (c), le 30 décembre 2026.** L'état SCIM dans l'Admin UI, et le guide [`scim-entra-okta.md`](../administration/scim-entra-okta.md). Choix pris en l'écrivant, tous renversables :

- **« Dernière synchronisation » est la dernière requête faite avec un secret valable**, à la minute près : SCIM ne dit pas quand un cycle finit. Si cette date ne peut pas être écrite, le départ passe quand même.
- **L'état d'un compte se lit sur son détail, pas dans la liste** : actif, inactif, supprimé ou non annoncé. « Non annoncé » rend visible un `externalId` mal réglé, qui était jusque-là muet.
- **L'écran ne fait que lire.** Laisser passer des départs retenus reste à la CLI ; la carte en donne la commande.
- `GET /directory/scim` demande le droit de lire les utilisateurs et n'est pas inscrit à l'audit : il ne nomme personne. Les groupes d'une personne ne sont pas montrés.
- **Pas d'alerte quand un fournisseur cesse d'appeler** : cela se voit à l'écran seulement.
- **Les échanges ne sont toujours pas rejoués « tels quels »** depuis les pages de Microsoft et d'Okta, injoignables. Le guide le dit et cite ses sources ; un essai contre un vrai tenant reste à faire.
