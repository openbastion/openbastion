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

- **L'audit d'OpenBao**, à activer (`bao audit enable`) : chaque signature y est. Une signature sans `vault.ssh_certificate_issued` à la même heure dans OpenBastion a été demandée par un autre que le Vault, sauf celle nommée `startup-probe`, faite à chaque démarrage du Vault.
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
- Un compte à mot de passe existant ne se convertit pas encore : enregistrez un second compte, puis désactivez le premier.
- L'injection d'un secret dans la session répond `409` : ce compte n'en a pas.
