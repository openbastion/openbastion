# Sessions SSH par certificat (ADR-0226)

Un compte SSH peut s'ouvrir avec un certificat signé pour chaque session, valable 60 s, au lieu d'un mot de passe. Le Vault ne stocke alors aucun secret pour ce compte, et n'a rien à renouveler.

**Choisissez-le** pour une cible OpenSSH dont vous administrez `sshd`, avec OpenBao déjà en place. **Gardez un mot de passe** si la cible n'est pas OpenSSH, si l'installation n'a pas OpenBao, ou si vos opérateurs saisissent le mot de passe du compte dans `sudo` : sans mot de passe, il faut une règle `NOPASSWD`.

## Mise en place

1. **L'autorité**, une fois pour toutes les cibles : [clés de chiffrement](../security/key-management.md#lautorité-des-certificats-ssh-adr-0226). Le Vault refuse de démarrer si elle ne signe pas ce qu'il demande.

2. **Le compte** : dans l'Admin UI, `Accès privilégiés`, onglet `Comptes`, `Enregistrer un compte`, puis `Ouverture de la cible` : `certificat par session`. L'écran affiche ensuite la ligne à installer ; le bouton `Ligne à installer` du compte la redonne. Par l'API : [comptes privilégiés](privileged-accounts.md#compte-ssh-sans-mot-de-passe--un-certificat-par-session-adr-0226).

3. **La cible**, en root. L'exemple est pour l'utilisateur Unix `deploy` :

   ```sh
   install -d -m 755 -o root -g root /etc/ssh/openbastion
   install -m 644 -o root -g root /dev/stdin /etc/ssh/openbastion/deploy <<'EOF'
   restrict,pty,cert-authority,principals="openbastion-acc_web1" ssh-ed25519 AAAA…
   EOF
   ```

   À la **fin** de `/etc/ssh/sshd_config`, car un bloc `Match` court jusqu'au suivant :

   ```text
   Match User deploy
       AuthorizedKeysFile /etc/ssh/openbastion/%u
       AuthenticationMethods publickey
   ```

   Puis vérifiez avant de recharger, et gardez une session d'administration ouverte jusqu'à l'étape 4 :

   ```sh
   sshd -t && systemctl reload ssh        # sshd sur Red Hat et dérivés
   ```

   `AuthenticationMethods publickey` ferme les mots de passe pour cet utilisateur, et `AuthorizedKeysFile` ses clés personnelles : **plus personne n'entre sous ce nom sans passer par OpenBastion**. Ne le faites pas sur votre seul compte d'administration de la machine.

4. **Essayez** : ouvrez une session depuis OpenBastion. Le journal de `sshd` écrit `Accepted publickey for deploy … ID <identifiant de session>`, et l'audit d'OpenBastion `vault.ssh_certificate_issued`.

Pour plusieurs comptes OpenBastion sur le même utilisateur Unix, mettez une ligne par compte dans le même fichier.

## Convertir un compte à mot de passe

La conversion **efface du Vault le mot de passe du compte et toutes ses anciennes versions. C'est irréversible** : pour revenir en arrière, il faut enregistrer un nouveau compte avec un nouveau mot de passe. Dans cet ordre, le service ne s'interrompt pas :

1. **Installez la ligne sur la cible** comme à l'étape 3 ci-dessus, mais **sans `AuthenticationMethods publickey`** : le mot de passe doit encore marcher. La ligne est dans l'Admin UI, bouton `Passer en certificat` du compte, ou dans `sshAuthorityLine` par l'API.
2. **Convertissez** : cochez les deux cases, puis `Effacer et passer en certificat`. Par l'API :

   ```sh
   curl -X PUT https://bastion.example.com/api/v1/vault/accounts/acc_web1/ssh-authentication \
     -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
     -d '{"sshAuthentication": "certificate", "eraseStoredPassword": true}'
   ```

3. **Ouvrez une session** depuis OpenBastion.
4. **Coupez les mots de passe sur la cible** en ajoutant `AuthenticationMethods publickey`, puis `sshd -t` et rechargez. **Tant que ce n'est pas fait, l'ancien mot de passe ouvre toujours la cible** à qui le connaît : OpenBastion ne touche pas à la cible.

L'identité de l'administrateur est écrite dans l'audit avant l'effacement (`vault.ssh_authentication_set`) ; un refus de droit l'est aussi. Il faut la permission `vault:account:ssh-authentication` sur `vault:account-admin:<compte>` : **ajoutez-la à vos politiques**, aucune politique existante limitée à une action ne la contient.

Avant d'effacer, le Vault fait signer un certificat d'essai pour ce compte. Rien n'est effacé si l'autorité ou l'audit ne répond pas (`503`), ni dans ces cas :

| Réponse | Cause | Que faire |
|---|---|---|
| `409`, rotation en cours | Une rotation n'est pas terminée, ou n'a pas pu être vérifiée. | Relancez `Renouveler le secret`, qui la règle, puis convertissez. Si la cible ne prend plus aucun des deux mots de passe, enregistrez un nouveau compte. |
| `409`, compte de réconciliation | Un autre compte tourne avec le mot de passe de celui-ci. | Convertissez ou désactivez d'abord cet autre compte : son compte de réconciliation ne se change pas par l'API. |
| `409`, pas de clé d'hôte | La cible n'est pas épinglée. | Épinglez sa clé d'hôte. |
| `400` | Confirmation absente, compte VNC ou RDP, ou identifiant hors de `[A-Za-z0-9_-]{1,64}`. | Pour l'identifiant, enregistrez un nouveau compte. |
| `501` | Le Vault n'a pas d'autorité (`SSH_CA_*`). | [La configurer](../security/key-management.md#lautorité-des-certificats-ssh-adr-0226). |

La rotation planifiée, la rotation due et le compte de réconciliation du compte sont retirés avec le mot de passe. Les sessions ouvertes continuent. **Les sauvegardes de la base faites avant la conversion gardent le mot de passe, chiffré**, jusqu'à leur propre expiration : c'est une raison de plus de le couper sur la cible.

## Ce qu'il ne faut pas faire

- **`TrustedUserCAKeys`** : la cible accepterait un certificat au nom de l'utilisateur Unix, et un seul certificat `root` ouvrirait toutes ces cibles.
- **La ligne dans `~/.ssh/authorized_keys`** : l'utilisateur de la session pourrait y ajouter sa propre clé, puis entrer sans le bastion.
- **Retirer `principals="…"`** : la ligne accepterait alors un certificat au nom de l'utilisateur Unix.

## Changer d'autorité

À faire à une date choisie, ou **tout de suite** si l'autorité ou OpenBao a pu être compromis. Le Vault n'a qu'une autorité à la fois ; une cible peut en accepter deux.

1. Créez une seconde autorité dans OpenBao, sur un autre montage (`ssh-client-2`), avec le même rôle, et ajoutez `ssh-client-2/sign/openbastion` à la politique du Vault.
2. Sur **chaque cible**, ajoutez sous chaque ligne la même ligne avec la nouvelle clé publique. Les deux autorités marchent.
3. Pointez `SSH_CA_MOUNT` et `SSH_CA_PUBLIC_KEY_FILE` sur la nouvelle, redémarrez le Vault, et ouvrez une session sur chaque cible. `Ligne à installer` donne maintenant la nouvelle ligne.
4. Retirez l'ancienne ligne de chaque cible, puis l'ancien chemin de la politique et l'ancien montage. **Tant que l'ancienne ligne est là, l'ancienne autorité ouvre la cible.**

**En cas de compromission**, commencez par la fin : retirez l'ancienne ligne des cibles, et retirez `ssh-client/sign/openbastion` de la politique du Vault dans OpenBao. Les comptes `certificate` n'ouvrent plus rien jusqu'à la nouvelle autorité, et les comptes à mot de passe continuent. Si le jeton du Vault a pu être volé, remplacez-le aussi : ne le révoquez pas avant, il ouvre aussi tous les mots de passe stockés. Coupez aussi les sessions ouvertes : un certificat expiré n'arrête pas une session en cours.

## Retirer un compte

Désactivez le compte dans OpenBastion, puis retirez sa ligne de la cible. La désactivation suffit à refuser toute nouvelle session ; la ligne restée en place n'ouvre qu'à qui peut faire signer l'autorité.

## Ce qu'il faut surveiller

- **L'audit d'OpenBao**, à activer (`bao audit enable`) : chaque signature y est. Une signature sans `vault.ssh_certificate_issued` à la même heure dans OpenBastion a été demandée par un autre que le Vault, sauf celles nommées `startup-probe`, faite à chaque démarrage du Vault, et `conversion-probe`, faite avant chaque conversion d'un compte.
- **`vault.ssh_certificate_issued` en échec** : OpenBao ne répond pas, ou a rendu autre chose que ce qui était demandé. Le journal du Vault dit lequel.

## Quand une session ne s'ouvre pas

| Ce que vous voyez | Cause probable |
|---|---|
| `Certificate does not contain an authorized principal` dans le journal de `sshd` | La ligne est celle d'un autre compte. Reprenez-la avec `Ligne à installer`. |
| `Certificate invalid: expired` ou `not yet valid` | L'horloge de la cible : au plus 60 s d'avance, 30 s de retard. |
| `Authentication refused: bad ownership or modes` | Le fichier ou un de ses dossiers n'est pas à root, ou d'autres peuvent l'écrire. |
| Rien n'est accepté, et `sshd` ne cite pas de certificat | `sshd -T -C user=deploy,host=x,addr=<adresse du proxy>` montre le fichier et les méthodes réellement lus. |
| `vault.ssh_certificate_issued` en échec | OpenBao injoignable, jeton refusé, ou rôle changé. |
| `501` à l'enregistrement | Le Vault n'a pas d'autorité (`SSH_CA_*`). |

## Limites

- OpenBastion n'installe pas la ligne sur la cible.
- La conversion ne vérifie pas que la ligne est sur la cible : c'est vous qui le dites. Si elle manque, les sessions échouent jusqu'à ce que vous l'installiez.
- Pas de retour d'un certificat à un mot de passe sur le même compte.
- L'injection d'un secret dans la session répond `409` : ce compte n'en a pas.
