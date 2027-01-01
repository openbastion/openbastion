# Régler SCIM dans Entra ID et dans Okta

Ce guide complète [« Recevoir les départs par SCIM »](identity-providers.md#recevoir-les-départs-par-scim-adr-0244), qui dit ce que SCIM fait et ne fait pas (ADR-0244). Commencez par ses étapes 1 et 2 : `scim` déclaré, secret créé.

**Rien ici n'a été essayé contre un vrai tenant.** Les requêtes des deux fournisseurs sont éprouvées d'après leur documentation ; les noms des menus et les valeurs par défaut viennent de sources publiques et peuvent avoir changé. Faites l'essai de la dernière section avant de compter sur SCIM ; [`identity-provider-trial.md`](identity-provider-trial.md) le mène de bout en bout.

Deux réglages décident de tout :

- **l'`externalId`** de la personne est exactement ce que le fournisseur signe à la connexion ;
- **les groupes** annoncés sont ceux de la table des rôles, par leur identifiant ou par leur nom.

La Gateway doit être joignable en HTTPS depuis le fournisseur, avec un certificat d'une autorité publique.

## Microsoft Entra ID

### L'application

- **Connexion en SAML** : l'application d'entreprise de la connexion sert aussi à SCIM.
- **Connexion en OIDC** : une application faite par *App registrations* n'offre pas l'approvisionnement automatique. Créez à côté une application d'entreprise hors galerie (*Enterprise applications* > *New application* > *Create your own application*), et affectez-lui **les mêmes groupes** qu'à la première.

### L'approvisionnement

Dans l'application, *Provisioning*, mode *Automatic* :

| Champ | Valeur |
|---|---|
| *Tenant URL* | `https://<gateway>/scim/v2` |
| *Secret Token* | le secret montré par `scim create-token` |

Puis *Test Connection*. Le paramètre `aadOptscim062020`, qu'on trouve dans certains guides, change la forme des requêtes ; les deux formes sont acceptées, il n'est pas nécessaire.

### Les correspondances

Dans *Mappings*, pour les utilisateurs :

| Attribut de l'application | Attribut Entra ID | |
|---|---|---|
| `externalId` | **`objectId`** | **à changer** : la valeur proposée est en général `mailNickname`, avec laquelle aucun départ n'aurait d'effet |
| `userName` | `userPrincipalName` | à garder |
| `active` | `Switch([IsSoftDeleted], …)` | à garder : c'est le départ |

L'`objectId` vaut pour les deux connexions : c'est l'`oid` du profil `entra`, et l'attribut `objectidentifier` à mettre dans `subject_attribute` en SAML.

Pour les groupes, gardez `externalId` lié à `objectId` : c'est l'identifiant à écrire dans la table des rôles.

### La portée

*Settings*, *Scope* : *Sync only assigned users and groups*. Affectez les groupes à l'application (licence Entra ID P1 ou P2), puis *Start provisioning*. Entra ID n'annonce pas les membres d'un groupe placé dans un groupe affecté : affectez chaque groupe qui vaut un rôle.

Entra ID synchronise par cycles, de l'ordre de 40 minutes. Si vous voyez « Dernière requête » avancer même sans changement, `"silence_alert_hours": 4` dit une panne bien plus tôt que les 7 jours par défaut. *Provision on demand* envoie une personne tout de suite : utile pour l'essai. Si la plupart de ses appels échouent, il se met en quarantaine : ses cycles ralentissent jusqu'à un par jour, et **il s'arrête au bout de quatre semaines**. Corrigez la cause, puis *Restart provisioning*.

## Okta

### L'application

Dans l'application de connexion, *General*, activez *SCIM* comme mode de provisionnement. Si elle ne le propose pas, ajoutez une application du catalogue faite pour SCIM avec un jeton, et affectez-lui les mêmes groupes.

| Champ | Valeur |
|---|---|
| *SCIM connector base URL* | `https://<gateway>/scim/v2` |
| *Unique identifier field for users* | `userName` |
| *Supported provisioning actions* | *Push New Users*, *Push Profile Updates*, *Push Groups* |
| *Authentication Mode* | *HTTP Header*, avec le secret montré par `scim create-token` |

Puis, dans *Provisioning* > *To App*, activez *Create Users*, *Update User Attributes* et **_Deactivate Users_** : sans ce dernier, aucun départ n'est annoncé.

### L'identifiant

Okta envoie comme `externalId` l'identifiant Okta de la personne (`00u…`).

- **OIDC** : c'est aussi le `sub` du jeton. Rien à changer.
- **SAML** : ajoutez à l'application un attribut signé qui vaut `user.id`, et nommez-le dans `subject_attribute`. Un `NameID` fait d'une adresse est refusé à la connexion.

Changer `subject_attribute` change le compte de chacun : faites-le avant les premières connexions.

### Les groupes

Affectez les groupes à l'application, puis poussez-les dans *Push Groups*. Okta les annonce par leur nom : écrivez **le nom exact** dans la table des rôles. Renommer un groupe chez Okta retire alors les rôles qu'il valait.

Okta n'appelle que lorsqu'une personne ou un groupe change. Si l'alerte `no_request` part à tort, relevez `silence_alert_hours`.

Okta ne supprime pas une personne : il l'annonce inactive, ce qui suffit. **Il n'annonce pas une personne seulement suspendue** (*suspended*) : désactivez-la, retirez-la de l'application, ou coupez-la ici avec `openbastion-cli user disable`.

## Vérifier

1. **Le fournisseur appelle.** `Paramètres`, onglet `Identités & SSO`, carte « Départs annoncés par SCIM » : la dernière requête est récente, et les nombres de personnes et de groupes sont ceux attendus.
2. **La personne est reliée.** Connectez une personne d'essai, puis ouvrez son compte (`Accès privilégiés`, `Utilisateurs`, `Gérer`) : la ligne « Chez son fournisseur » dit **active**.
3. **Le départ coupe.** Retirez-la de l'application ou désactivez-la. Son compte dit **inactive**, et `auth.scim_user_revoked` est dans l'audit.
4. **Un groupe compte.** Retirez-la d'un groupe qui vaut un rôle : `auth.scim_roles_reduced`, ou `auth.scim_user_revoked` s'il ne lui reste rien.

| Ce que vous voyez | Cause probable |
|---|---|
| `SILENCIEUX` | [Un fournisseur qui n'appelle plus](identity-providers.md#un-fournisseur-qui-nappelle-plus) |
| Dernière requête : aucune | L'adresse, le secret, ou un pare-feu. Une requête au mauvais secret ne compte pas |
| **non annoncée**, alors que le nombre de personnes monte | L'`externalId` n'est pas la valeur signée. Avec Entra ID, aussi un compte plus ancien que SCIM : il se relie à sa prochaine connexion |
| **non annoncée**, et le nombre de personnes ne bouge pas | La personne n'est pas affectée à l'application |
| Quitter un groupe ne retire rien | Le groupe n'est pas dans la table des rôles sous le nom ou l'identifiant annoncé ; le journal de l'Authentication Service le dit à sa création |
| Le fournisseur reçoit `503` | Trop de départs à la fois : la carte dit « en attente » et donne la commande |

N'allumez `require_provisioned` qu'après ces quatre points.

## Sources

Ce guide a été écrit d'après des extraits de recherche et des guides de tiers, à relire face aux originaux. Seules la cadence d'Entra ID et sa quarantaine ont été relues chez Microsoft, le 1ᵉʳ janvier 2027.

- [Microsoft : créer un point SCIM pour Entra ID](https://learn.microsoft.com/en-us/entra/identity/app-provisioning/use-scim-to-provision-users-and-groups) et [écarts connus à la norme](https://learn.microsoft.com/en-us/entra/identity/app-provisioning/application-provisioning-config-problem-scim-compatibility)
- [Microsoft : la quarantaine](https://learn.microsoft.com/en-us/entra/identity/app-provisioning/application-provisioning-quarantine-status)
- [Google Cloud : SCIM depuis Entra ID](https://docs.cloud.google.com/iam/docs/configure-scim-ms-entra)
- [Optimizely : SCIM dans Entra ID](https://support.optimizely.com/hc/en-us/articles/24790806016269-Create-a-SCIM-provisioning-app-in-Microsoft-Entra-ID) et [dans Okta](https://support.optimizely.com/hc/en-us/articles/24494074021261-Create-a-SCIM-provisioning-app-in-Okta)
- [Okta : une personne suspendue n'est pas annoncée](https://support.okta.com/help/s/article/differentiate-scim-update-methods-for-okta-app-integration-wizard-and-okta-integration-network-applications)
- [Scalekit : SCIM avec Okta](https://www.scalekit.com/blog/scim-implementation-using-okta)
