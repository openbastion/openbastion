# Gestion des clés de chiffrement

Le Password Vault scelle chaque secret, et le Command Recorder protège chaque enregistrement, sous une clé maîtresse. Cette clé peut être tenue de deux façons (ADR-0049) :

| | Clé locale (`KMS_KEY_HEX`) | Transit (OpenBao ou HashiCorp Vault) |
|---|---|---|
| Où est la clé | Dans la mémoire du processus, venue d'une variable d'environnement | Dans le serveur Transit ; elle n'en sort jamais |
| Ce que le service envoie | Rien | Une clé de données de 32 octets à envelopper ou désenvelopper, liée à des données associées ; jamais un secret ni une commande |
| Qui lit tout avec la base | Qui lit la variable (environnement, disque, sauvegarde de la configuration) | Qui tient le jeton **pendant qu'il est valable**, et peut joindre Transit |
| Révoquer | Impossible : la clé se copie | Révoquer le jeton ; chaque usage est dans l'audit d'OpenBao |
| Rotation de la clé maîtresse | Non | `bao write -f transit/keys/<clé>/rotate` : rien de ce qui existe n'est invalidé |
| Disponibilité | Celle du service | Transit devient une dépendance de tier 0 : sans lui, aucun secret n'est livré ni aucun enregistrement écrit |

## Mettre Transit en place

Sur OpenBao (les mêmes commandes avec `vault` pour HashiCorp Vault), une clé et un jeton **par service** :

```sh
bao secrets enable transit
bao write -f transit/keys/openbastion-vault type=aes256-gcm96
bao policy write openbastion-vault - <<'EOF'
path "transit/encrypt/openbastion-vault" { capabilities = ["update"] }
path "transit/decrypt/openbastion-vault" { capabilities = ["update"] }
path "auth/token/lookup-self" { capabilities = ["read"] }
path "auth/token/renew-self" { capabilities = ["update"] }
EOF
bao token create -policy=openbastion-vault -no-default-policy -period=24h -field=token > vault-transit.token
chmod 600 vault-transit.token
```

Faites de même pour le Command Recorder avec sa propre clé (`openbastion-recorder`) et son propre jeton. **Créez la clé avant** : avec un jeton plus large que cette politique, Transit crée une clé inconnue au premier chiffrement, au lieu de refuser.

Puis, pour chaque service :

| Variable | Rôle |
|---|---|
| `TRANSIT_ADDR` | `https://openbao.example:8200` ; `http` seulement vers une adresse de bouclage (développement). Ni identifiants, ni chemin. |
| `TRANSIT_KEY` | Le nom de la clé (`openbastion-vault`, `openbastion-recorder`). |
| `TRANSIT_TOKEN_FILE` | Le fichier du jeton, lisible par son seul propriétaire (`0600` ou `0400`) : un fichier lisible par le groupe ou les autres est refusé. Le jeton n'est jamais pris dans une variable d'environnement, ni écrit dans un journal. |
| `TRANSIT_ROLE_ID_FILE`, `TRANSIT_SECRET_ID_FILE` | **À la place de `TRANSIT_TOKEN_FILE`** (ADR-0058) : les fichiers du `role_id` et du `secret_id` d'un rôle AppRole, même règle que le jeton (`0600` ou `0400`, une valeur sur une ligne). Ensemble, et jamais avec `TRANSIT_TOKEN_FILE`. |
| `TRANSIT_APPROLE_MOUNT` | Le montage d'AppRole, `approle` par défaut. |
| `TRANSIT_MOUNT` | Le montage, `transit` par défaut. |
| `TRANSIT_CA_FILE` | Facultatif : l'autorité qui signe le certificat du serveur Transit. |

`TRANSIT_ADDR`, `TRANSIT_KEY` et une façon de se connecter — le fichier du jeton, ou les deux fichiers d'AppRole — vont ensemble. Au démarrage, le service enveloppe puis désenveloppe une valeur d'essai : une adresse injoignable, un jeton refusé, une clé absente ou interdite au jeton, et le service **refuse de démarrer**, en disant pourquoi sans répéter le jeton. Il annonce ensuite la clé utilisée (`transit:<montage>/<clé>`) et l'hôte, jamais le jeton.

**Le jeton se renouvelle de lui-même** (ADR-0053) : le service lit sa durée de vie au démarrage et le renouvelle à mi-vie, puis à mi-vie de chaque nouvelle durée ; un échec est retenté au quart du temps restant (au moins toutes les 5 s) et écrit au journal. Il lui faut les deux derniers chemins de la politique ci-dessus. Un jeton sans fin (racine) ou non renouvelable n'est pas renouvelé, et le démarrage le dit. Un jeton qui a atteint sa durée maximale (`explicit_max_ttl`), ou révoqué, ne se renouvelle plus : remplacez-le dans le fichier, **sans redémarrer** (ADR-0056). Le fichier est relu toutes les `TRANSIT_TOKEN_RELOAD_SECONDS` (30 par défaut) ; un nouveau jeton n'est pris qu'une fois accepté par Transit (`lookup-self`), sinon l'ancien reste et le journal le dit. **L'ordre sûr** : écrivez le nouveau jeton, attendez la ligne « the token file changed: the new token, accepted by Transit, is used from now on », puis révoquez l'ancien.

**Par AppRole** (ADR-0058), le service se connecte lui-même et n'a plus besoin qu'on lui écrive un jeton. Un rôle par service, de la même politique :

```sh
bao auth enable approle
bao write auth/approle/role/openbastion-vault token_policies=openbastion-vault token_no_default_policy=true \
    token_ttl=1h token_max_ttl=24h
bao read -field=role_id auth/approle/role/openbastion-vault/role-id > vault-transit.role-id
bao write -f -field=secret_id auth/approle/role/openbastion-vault/secret-id > vault-transit.secret-id
chmod 600 vault-transit.role-id vault-transit.secret-id
```

Le service se connecte au démarrage (une connexion refusée l'empêche de démarrer), renouvelle son jeton à mi-vie, et **se reconnecte** quand le renouvellement est refusé ou rend moins que la vie qu'avait le jeton — il a atteint `token_max_ttl` : « transit: AppRole: a new token is logged in ». Une connexion qui échoue est retentée au quart du temps restant et dite (« no new token »), le jeton en usage restant valable jusqu'à sa fin. Les deux fichiers sont relus à chaque connexion : pour changer de `secret_id`, écrivez le nouveau dans le fichier. Le jeton précédent n'est pas révoqué : il finit à sa date. Un `secret_id` à usage limité (`secret_id_num_uses`) s'épuise au fil des reconnexions ; un `secret_id` emballé (*response wrapping*) n'est pas déballé par le service.

## La clé qui signe les points de contrôle de l'audit (ADR-0230)

Une clé `ed25519` à part, non exportable, que l'Audit Service fait signer sans jamais la lire :

```sh
bao write transit/keys/openbastion-audit-points type=ed25519
bao policy write openbastion-audit-points - <<'EOF'
path "transit/sign/openbastion-audit-points" { capabilities = ["update"] }
path "auth/token/lookup-self" { capabilities = ["read"] }
path "auth/token/renew-self" { capabilities = ["update"] }
EOF
bao read -format=json transit/keys/openbastion-audit-points |
  jq -r '.data.keys | to_entries[] | "\(.key) \(.value.public_key)"' > audit-points.pub
```

- `audit-points.pub` est `AUDIT_POINT_KEYS_FILE`. Il n'est pas secret, mais **qui le remplace choisit à qui le service fait confiance** : il s'exporte avec un compte d'administrateur, jamais avec le jeton du service, et un auditeur l'obtient sans passer par l'hôte.
- **Rotation** : `bao write -f transit/keys/openbastion-audit-points/rotate`, puis exporter de nouveau. Sans redémarrage. Entre les deux, aucun point n'est publié, et le journal nomme la version manquante. **Gardez toutes les versions dans le fichier** : les anciens points se vérifient avec la leur.
- Aucun essai de signature au démarrage : Transit absent n'arrête pas l'audit.

## L'autorité des certificats SSH (ADR-0226)

Facultatif : un compte SSH `certificate` s'ouvre avec un certificat signé pour chaque session, sans mot de passe stocké. Le Vault le fait signer par le moteur SSH du **même OpenBao, avec la même connexion** que `TRANSIT_*` ; sans Transit, cette fonction n'existe pas.

```sh
bao secrets enable -path=ssh-client ssh
bao write ssh-client/config/ca generate_signing_key=true key_type=ssh-ed25519
bao write ssh-client/roles/openbastion - <<'EOF'
{"key_type": "ca", "allow_user_certificates": true, "allow_host_certificates": false,
 "allowed_users": "*", "allowed_extensions": "permit-pty", "allowed_critical_options": "source-address",
 "allow_user_key_ids": true, "max_ttl": "300s"}
EOF
bao read -field=public_key ssh-client/config/ca > ssh-ca.pub
```

Ajoutez à la politique `openbastion-vault` ci-dessus, et rien de plus :

```hcl
path "ssh-client/sign/openbastion" { capabilities = ["update"] }
```

| Variable du Vault | Rôle |
|---|---|
| `SSH_CA_MOUNT`, `SSH_CA_ROLE` | Le montage et le rôle (`ssh-client`, `openbastion`). |
| `SSH_CA_PUBLIC_KEY_FILE` | La clé publique de l'autorité (`ssh-ca.pub`), Ed25519. Le Vault refuse un certificat signé par une autre. |
| `SSH_CA_TTL_SECONDS` | Facultatif : 60 par défaut, de 30 à 300. Un certificat ne dépasse jamais la fin de la session. |
| `SSH_CA_SOURCE_ADDRESSES` | Facultatif : adresses et réseaux (`10.0.0.5,10.1.0.0/24`) d'où la cible accepte le certificat. À mettre si la cible voit l'adresse du proxy ; derrière un NAT, celle du NAT. |

Les trois premières vont ensemble. Au démarrage, le Vault fait signer une clé jetable et vérifie le résultat ; une configuration partielle, un rôle interdit au jeton ou une autre clé, et il **refuse de démarrer**.

- **L'autorité ouvre toutes les cibles qui lui font confiance.** Activez l'audit d'OpenBao : c'est la seule trace d'une signature demandée avec un jeton volé.
- `allowed_users` vaut `*` parce qu'OpenBao ne connaît pas les préfixes. Le nom est imposé par le Vault, et par la ligne installée sur la cible.
- La cible, le changement d'autorité et le dépannage : [guide des sessions par certificat](../administration/ssh-certificates.md).
- Sans OpenBao, aucune session ne s'ouvre sur ces comptes. Une session déjà ouverte continue.

## Passer de la clé locale à Transit

Rien de ce qui a été chiffré avant ne devient illisible, à condition de garder la clé locale le temps qu'il faut :

1. Configurez Transit **et gardez `KMS_KEY_HEX`**. Les nouveaux secrets et les nouveaux enregistrements vont à Transit ; ceux d'avant se lisent avec la clé locale, qui ne scelle plus rien. Le démarrage le dit (« still read (KMS_KEY_HEX); nothing new is sealed under it »).
2. Chaque ligne nomme la clé qui l'a protégée (`vault_secrets.encryption_key_id`, `session_recording_keys.kek_id`) : `local-dev-key-v1` et `local-recorder-kek-v1` pour la clé locale.
3. Retirez `KMS_KEY_HEX` quand le journal l'annonce (ou quand plus aucune ligne utile ne la nomme). Une ligne qui nomme une clé que le service ne tient plus est refusée (`503` à qui la demande, la cause au journal du service) ; elle redevient lisible dès qu'on redonne la clé.

**Le ré-enveloppement est automatique** (ADR-0055) : tant que `KMS_KEY_HEX` est gardé, le Vault rescelle sous Transit chaque version qu'il protège encore (courante, en attente, ancienne ; chaque rescellement écrit `vault.secret_rewrapped` à l'audit avant d'être fait), et le Recorder renveloppe la clé de chaque session — une passe toutes les `KEY_REWRAP_SWEEP_SECONDS` (60 par défaut), par pages de 50. Quand une passe ne trouve plus rien, le journal le dit : « nothing is sealed under local-dev-key-v1 any more: KMS_KEY_HEX can be removed » (et `local-recorder-kek-v1` pour le Recorder). Une ligne qui ne s'ouvre pas avec la clé tenue est sautée, comptée et signalée : la clé ne peut pas partir tant qu'elle existe.

## Quand Transit ne répond pas

Rien n'est scellé ni ouvert sous Transit : `fetch-credential` et l'enregistrement d'un compte répondent `503`, une session ne s'ouvre pas, une commande ne s'enregistre pas — et, comme le Command Recorder est une dépendance de toute session (ADR-0008), aucune session ne s'ouvre. Ce qui a été scellé sous une clé locale encore tenue reste lisible. Revenu, tout reprend sans redémarrage.
