# Essayer SAML et SCIM avec un vrai Entra ID ou un vrai Okta

Ce guide fait, dans l'ordre, l'essai que personne n'a encore fait : une connexion et un départ avec un vrai fournisseur. Comptez une heure, puis une journée d'attente pour la dernière mesure.

Faites-le sur une **installation d'essai**, avec des **personnes d'essai**. La répétition est automatique : `TestCompose_AnIdentityProviderAddedToAnInstallation` fait les étapes 2 à 5 sur cette même pile, avec un vrai Keycloak et des requêtes SCIM écrites par le test.

## Ce qu'il vous faut

| | |
|---|---|
| Une machine avec Docker | OpenBastion y tourne : [`deploy/docker-compose/README.md`](../../deploy/docker-compose/README.md) |
| Un nom public, ici `bastion.example` | qui mène à cette machine, ports 80 et 443 ouverts. **Pour SCIM seulement** : la connexion SAML passe par votre navigateur, et n'a besoin que d'une adresse HTTPS qu'il atteint |
| **Entra ID** : un tenant d'essai | avec le droit d'administrer les applications. **Affecter un groupe à une application demande une licence P1 ou P2** ([Microsoft](https://learn.microsoft.com/en-us/entra/identity/enterprise-apps/assign-user-or-group-access-portal)) ; une licence d'essai suffit |
| **Ou Okta** : une organisation d'essai | avec le droit d'administrer les applications et le provisionnement SCIM. Nous n'avons pas pu vérifier quelles offres gratuites le comprennent |
| Deux personnes et un groupe d'essai | `essai-1` et `essai-2`, membres directs du groupe `bastion-essai` |

## 1. L'adresse HTTPS

La pile n'écoute que sur `127.0.0.1:8080`, en clair. Mettez devant elle un proxy inverse qui **n'ouvre au monde que `/scim/`**. Avec [Caddy](https://caddyserver.com), qui obtient lui-même son certificat, le `Caddyfile` :

```text
bastion.example {
	@scim path /scim/*
	@vous remote_ip 203.0.113.7
	handle @scim {
		reverse_proxy 127.0.0.1:8080
	}
	handle @vous {
		reverse_proxy 127.0.0.1:8080
	}
	respond 403
}
```

`203.0.113.7` est l'adresse publique d'où vous naviguez. Vérifiez, **depuis une autre connexion** (un téléphone en 4G) :

```sh
curl -s -o /dev/null -w '%{http_code}\n' https://bastion.example/scim/v2/Users   # 401 : joignable, et fermé sans secret
curl -s -o /dev/null -w '%{http_code}\n' https://bastion.example/ui/             # 403 : le reste ne l'est pas
```

## 2. L'application chez le fournisseur

Identifiant de l'entrée dans cet essai : `essai`. Les deux adresses à donner :

| | |
|---|---|
| Nom d'OpenBastion (*Entity ID*, *Audience*) | `https://bastion.example` |
| Adresse de réponse (*Reply URL*, *Single sign-on URL*) | `https://bastion.example/auth/saml/essai/acs` |

- **Entra ID** : une application d'entreprise hors galerie, réglée comme le dit [« Régler Microsoft Entra ID »](identity-providers.md#régler-microsoft-entra-id). Affectez-lui `bastion-essai`. Sans licence P1, affectez les deux personnes une à une et envoyez *Security groups* au lieu des groupes affectés : la connexion s'essaie, pas l'annonce des groupes.
- **Okta** : une application *SAML 2.0* ; affectez-lui `bastion-essai`. Ajoutez deux attributs signés : `uid`, qui vaut `user.id`, et un attribut de **groupes** nommé `groups`, filtré sur `bastion-essai`. Assertion signée en SHA-256, non chiffrée.

Relevez l'identificateur du fournisseur, son adresse de connexion, et son certificat en PEM (Base64).

## 3. La déclaration

Dans un dossier à part, **hors du dépôt**, trois fichiers :

```sh
sudo mkdir -p /etc/openbastion/identity && cd /etc/openbastion/identity
# idp.pem : le certificat du fournisseur
# roles.json : {"<groupe>": ["operator"]}   Entra ID : l'identifiant d'objet du groupe ; Okta : bastion-essai
# providers.json : ci-dessous
sudo chmod 644 idp.pem roles.json providers.json
```

Les chemins **écrits dans** `providers.json` sont toujours ceux du conteneur, `/etc/openbastion/identity/…`.

**Entra ID** :

```json
{"saml": [{"id": "essai", "label": "Essai Entra ID",
  "entity_id": "https://sts.windows.net/<tenant>/", "sso_url": "https://login.microsoftonline.com/<tenant>/saml2",
  "certificate_file": "/etc/openbastion/identity/idp.pem",
  "sp_entity_id": "https://bastion.example", "acs_url": "https://bastion.example/auth/saml/essai/acs",
  "subject_attribute": "http://schemas.microsoft.com/identity/claims/objectidentifier",
  "groups_attribute": "http://schemas.microsoft.com/ws/2008/06/identity/claims/groups",
  "role_map_file": "/etc/openbastion/identity/roles.json", "scim": {}}]}
```

**Okta** :

```json
{"saml": [{"id": "essai", "label": "Essai Okta",
  "entity_id": "<Identity Provider Issuer>", "sso_url": "<Identity Provider Single Sign-On URL>",
  "certificate_file": "/etc/openbastion/identity/idp.pem",
  "sp_entity_id": "https://bastion.example", "acs_url": "https://bastion.example/auth/saml/essai/acs",
  "subject_attribute": "uid", "groups_attribute": "groups",
  "role_map_file": "/etc/openbastion/identity/roles.json", "scim": {}}]}
```

Puis, à la racine du dépôt :

```sh
echo 'IDENTITY_PROVIDERS_DIR=/etc/openbastion/identity' >> deploy/docker-compose/.env
C="docker compose -f deploy/docker-compose/docker-compose.yml -f deploy/docker-compose/docker-compose.identity-providers.yml"
$C up -d --build --wait
```

Un réglage refusé arrête `authentication`, qui dit lequel : `$C logs authentication`. Après un changement dans ces fichiers : `$C restart authentication`.

Gardez un compte local d'administration ([« The first users »](../../deploy/docker-compose/README.md#the-first-users)) : il sert à lire l'audit et l'écran SCIM.

## 4. La connexion

Ouvrez `https://bastion.example/ui/` et connectez-vous avec le bouton du fournisseur, en `essai-1`.

Une connexion SAML compte trois essais sur les cinq que la Gateway accorde d'un coup à une adresse, rendus un par minute. Derrière ce proxy, tout le monde partage la même : **laissez trois minutes entre deux connexions**, sinon `429`.

Si elle est refusée, l'audit dit pourquoi, `auth.login_refused` :

| `reason` | À regarder |
|---|---|
| `signature_refused` | l'assertion n'est pas signée, pas en SHA-256, ou `idp.pem` n'est pas le bon certificat |
| `assertion_refused` | `entity_id`, `sp_entity_id` ou `acs_url` diffèrent d'un caractère, `subject_attribute` manque, ou l'heure de la machine est fausse |
| `response_malformed` | l'assertion est chiffrée : éteignez le chiffrement chez le fournisseur |
| `no_role` | le groupe n'arrive pas, ou `roles.json` ne le nomme pas comme le fournisseur |

Le détail est dans `$C logs authentication`.

## 5. Le départ

Créez le secret, montré une fois, valable sept jours :

```sh
$C run --rm -T cli scim create-token -authn unix:///run/openbastion/authentication/internal.sock -provider essai -days 7
```

Réglez l'approvisionnement comme le dit [`scim-entra-okta.md`](scim-entra-okta.md) : adresse `https://bastion.example/scim/v2`, ce secret, et pour Entra ID **`externalId` lié à `objectId`**. Puis faites les quatre points de sa section [« Vérifier »](scim-entra-okta.md#vérifier), en coupant `essai-1` pendant qu'elle est connectée.

## 6. La mesure que nous attendons

**Entra ID appelle-t-il quand rien ne change ?** Une fois la première synchronisation finie, ne touchez plus à rien pendant trois heures, et relevez « Dernière requête » (`Paramètres`, `Identités & SSO`) toutes les heures. Si elle avance, le délai d'alerte de sept jours peut descendre à quelques heures pour Entra ID.

## 7. Ce qu'il faut rapporter

Recopiez ce tableau. **N'y mettez ni secret SCIM, ni réponse SAML, ni jeton, ni nom réel** ; une capture d'écran en montre souvent.

| Question | Entra ID | Okta |
|---|---|---|
| La connexion passe, avec quel réglage changé ? | | |
| Le nom du compte finit par l'`objectId`, ou par l'identifiant `00u…` ? | | |
| `essai-1` est dite **active** « chez son fournisseur » ? | | |
| Son départ la coupe, au bout de combien de minutes ? | | |
| Quitter le groupe retire le rôle ? | | |
| Réactivée, elle peut se reconnecter ? | | |
| « Dernière requête » avance sans changement ? | | |
| Un menu ou une valeur par défaut qui diffère du guide ? | | |

## 8. Ranger

Arrêtez l'approvisionnement et supprimez l'application chez le fournisseur, révoquez le secret (`scim tokens`, puis `scim revoke-token -id …`), et fermez les ports 80 et 443. `$C down -v` **efface toute l'installation** : seulement si elle ne sert qu'à cet essai.
