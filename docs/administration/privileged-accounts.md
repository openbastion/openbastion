# Gestion des comptes privilégiés (Vault)

Onboarder un compte SSH cible :

```sh
curl -X POST https://bastion.example.com/api/v1/vault/accounts \
  -H "Authorization: Bearer $ADMIN_TOKEN" \
  -H "Content-Type: application/json" \
  -d '{
    "name": "prod-db-01-root",
    "targetHost": "10.0.4.12:22",
    "protocol": "ssh",
    "rotationPolicy": "post_use",
    "hostKey": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA…"
  }'
```

**La clé d'hôte de la cible est obligatoire (ADR-0039).** C'est la seule chose qui empêche une machine placée à l'adresse de la cible (ARP, DNS, route, machine arrêtée remplacée) de recevoir le mot de passe : le proxy et la rotation n'envoient le secret qu'au serveur qui présente **exactement** cette clé.

- **Relevez-la sur la cible elle-même** (console, outil de gestion de configuration, image qui l'a générée), pas par le réseau que l'épinglage doit protéger. Exemple sur la cible : `cat /etc/ssh/ssh_host_ed25519_key.pub`, et vérifiez son empreinte avec `ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub`. Une ligne de `known_hosts` est acceptée aussi : les noms d'hôtes sont retirés.
- `ssh-keyscan` depuis le bastion donne la clé que **le réseau** présente : c'est acceptable seulement si vous en comparez l'empreinte à celle relevée sur la cible.
- Le bastion négocie le type de clé épinglé : si la cible a plusieurs clés (`ed25519`, `ecdsa`, `rsa`), épinglez-en une, de préférence `ed25519`.
- `GET /vault/accounts/{id}` rend la clé et son empreinte (`hostKeyFingerprint`) ; l'Admin UI les affiche dans la liste des comptes.

**Ou une autorité de certificats SSH (ADR-0048).** Si votre organisation signe les clés d'hôte de ses serveurs (`ssh-keygen -s ca_hôtes -h -I cible -n cible.example -V +4w ssh_host_ed25519_key.pub`, puis `HostCertificate` dans `sshd_config`), un compte peut reconnaître sa cible par cette autorité plutôt que par sa clé : `hostKey` reçoit alors une ligne `@cert-authority <nom> <clé publique de l'autorité>`, par exemple `@cert-authority cible.example ssh-ed25519 AAAA…`. Une cible réinstallée et re-certifiée garde ses sessions, sans ré-épinglage.

- **Un compte a une clé ou une autorité, jamais les deux.** Passer de l'une à l'autre est un ré-épinglage (`PUT …/host-key`), réservé aux administrateurs du compte et audité.
- **Le nom** est celui que le certificat doit porter (`-n` de `ssh-keygen`) : un seul nom d'hôte ou une seule adresse, sans `*`, `?`, `!`, liste ni port. Ce n'est pas l'adresse de connexion : une cible jointe par `10.0.0.9:22` peut être certifiée `cible.example`.
- **Refusés** : un certificat d'utilisateur, d'une autre autorité, sans ce nom, avec une liste de noms vide (« tout hôte » pour OpenSSH), expiré ou pas encore valable, **sans date de fin**, ou avec une option critique ; une clé nue. Rien n'est envoyé, et l'audit écrit `session.host_key_mismatch`.
- **L'empreinte rendue** (`hostKeyFingerprint`) est celle **de l'autorité**.
- **Révoquer une clé d'hôte certifiée** (ADR-0054) : si la clé privée d'hôte d'une cible a pu être volée, ajoutez sous la ligne d'autorité une ligne `@revoked * <clé publique d'hôte>` (ou `@revoked <nom du compte> …`), par le même `PUT …/host-key`. Cette clé est refusée même avec un certificat valable ; les autres continuent de passer. Jusqu'à 64 lignes par compte ; révoquer l'autorité elle-même est refusé (ré-épinglez une autre autorité). Exemple :
  ```
  @cert-authority cible.example ssh-ed25519 AAAA…autorité
  @revoked * ssh-ed25519 AAAA…clé-volée
  ```
- **Ce que vous acceptez** : qui détient la clé privée de l'autorité peut se faire passer pour toutes les cibles qui lui font confiance. La révocation porte sur une clé d'hôte, compte par compte, pas sur un numéro de série de certificat. Préférez des certificats de courte durée, et une autorité réservée aux hôtes.

**Changer la clé** (réinstallation de la cible, rotation de ses clés d'hôte) — l'ancienne refuse les sessions jusque-là :

```sh
curl -X PUT https://bastion.example.com/api/v1/vault/accounts/{accountId}/host-key \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"hostKey": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA…"}'
# -> {"hostKeyFingerprint":"SHA256:…"}
```

Réservé aux administrateurs du compte, et écrit dans l'audit avant d'avoir lieu (`vault.host_key_set`, sous votre nom) ; le journal du Vault garde l'ancienne et la nouvelle empreinte. **Celui qui change une clé décide du serveur qui reçoit le secret** : une demande de changement non prévue est un incident, pas un ticket.

**Mise à jour vers ADR-0039** : les comptes enregistrés avant n'ont pas de clé. La migration `003_host_key.sql` les laisse vides, et ils n'ouvrent **aucune session** et ne sont **pas renouvelés** tant que vous ne les avez pas épinglés (`PUT …/host-key` ci-dessus, ou le bouton « Épingler la clé d'hôte » de l'Admin UI, qui les marque « non épinglée »). Épinglez-les avant la mise à jour si les sessions ne doivent pas s'interrompre.

## Créer et retirer un compte s'écrit d'abord à l'audit (ADR-0242)

La création (`vault.account_created`) et le retrait (`vault.account_withdrawn`) d'un compte sont écrits au journal d'audit, sous votre nom, **avant** d'avoir lieu. Sans Audit Service, l'API répond `503` et rien ne change. Si l'enregistrement échoue ensuite, un second événement en échec le dit.

## Adopter une cible déclarée dans Kubernetes (ADR-0242)

Pour une installation sur Kubernetes, une fois la lecture [activée](../deployment/kubernetes.md#9-déclarer-les-cibles-depuis-kubernetes). Sinon, l'onglet dit qu'aucun espace n'est autorisé.

Une équipe déclare une cible dans son espace de noms. OpenBastion la propose ; elle **n'ouvre aucun accès** tant que vous ne l'avez pas adoptée.

1. Ouvrez **Accès privilégiés → Cibles déclarées**. Chaque ligne dit quel espace l'a écrite. Le nom, l'adresse et la description viennent de l'équipe : rien n'en est vérifié.
2. Vérifiez l'adresse, puis **Adopter**. Il faut le droit de créer un compte.
3. Donnez ce que l'espace ne peut pas dire : le secret, et la clé d'hôte SSH, relevée sur la cible elle-même. Pour les autres protocoles, épinglez ensuite le certificat comme pour tout compte.
4. Donnez le droit de s'en servir par une politique, comme d'habitude.

**Écarter** une proposition la retire de la liste jusqu'à ce que l'équipe la modifie.

| Vous voyez | Ce que cela veut dire |
|---|---|
| « La déclaration a changé » en adoptant (`409`) | L'équipe l'a modifiée depuis votre lecture. Rien n'est créé ; relisez-la. |
| Modifiée depuis l'adoption | Le compte garde l'adresse que vous aviez adoptée. Adopter de nouveau crée **un autre** compte ; retirez l'ancien s'il ne sert plus. |
| Sans déclaration | L'équipe l'a retirée. **Le compte marche toujours** : c'est à vous de le retirer. |
| Refusée | La raison est affichée. L'équipe doit la corriger. |
| Un avertissement sur un espace | Il n'a pas pu être lu, ou déclare plus de 200 cibles. La liste montre son dernier état connu. |

## Compte dans un site isolé (ADR-0250)

Donnez `site` à la création d'un compte, quel que soit son protocole, pour que ses sessions et ses rotations passent par l'agent de ce site : voir [`remote-sites.md`](remote-sites.md). Sans `site`, OpenBastion joint la cible lui-même.

## Compte SSH sans mot de passe : un certificat par session (ADR-0226)

Avec `"sshAuthentication": "certificate"`, le Vault ne stocke aucun secret pour ce compte. Chaque session reçoit un certificat signé pour elle, valable 60 s, qui n'ouvre que la cible de **ce** compte. Il faut d'abord une [autorité SSH](../security/key-management.md#lautorité-des-certificats-ssh-adr-0226). Le choix se fait à la création du compte, dans l'Admin UI (`Ouverture de la cible`) ou par l'API ; un compte à mot de passe [se convertit](ssh-certificates.md#convertir-un-compte-à-mot-de-passe), et son mot de passe stocké est alors effacé. Le [guide des sessions par certificat](ssh-certificates.md) donne la mise en place sur la cible, le changement d'autorité et le dépannage.

```bash
curl -X POST http://localhost:8080/vault/accounts -H "Authorization: Bearer $TOKEN" -H 'Content-Type: application/json' -d '{
    "id": "acc_web1", "name": "web1-root", "username": "root", "targetHost": "10.0.4.12:22", "protocol": "ssh",
    "rotationPolicy": "manual", "sshAuthentication": "certificate", "hostKey": "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAA…"
  }'
```

`GET /vault/accounts/acc_web1` rend `sshAuthorityLine`, la ligne à installer sur la cible :

```text
restrict,pty,cert-authority,principals="openbastion-acc_web1" ssh-ed25519 AAAA…
```

- **Mettez-la dans un fichier possédé par root**, un par utilisateur Unix : `AuthorizedKeysFile /etc/ssh/openbastion/%u` dans `sshd_config`. Dans son propre `~/.ssh`, l'utilisateur de la session pourrait ajouter sa clé et se passer du bastion.
- **N'utilisez pas `TrustedUserCAKeys` à la place** : la cible accepterait alors un certificat qui porte le nom Unix.
- La ligne marchant, coupez les mots de passe du compte dans `sshd`.
- Le journal de `sshd` nomme la session OpenBastion (`ID <identifiant de session>`).
- **Refusés** (`400`) : un secret initial, une rotation, un compte de réconciliation, un identifiant hors de `[A-Za-z0-9_-]{1,64}`. Faire tourner le compte ou injecter son secret dans une session répond `409` : il n'y a pas de secret.
- `sudo` ne peut plus demander le mot de passe du compte : prévoyez une règle `NOPASSWD`, ou gardez un compte à mot de passe.
- L'horloge de la cible ne doit ni avancer de plus de 60 s, ni retarder de plus de 30 s.

## Rotation du secret

`rotationPolicy` accepte `manual`, `post_use` ou `scheduled` (`docs/architecture/data-architecture.md` §3). ~~**Attention — limite constatée le 30 octobre 2026** : aujourd'hui, une rotation ne change le secret que dans le Vault, pas sur la cible…~~ **Refermé par ADR-0037** : une rotation **change le mot de passe sur la cible**, par le **compte de réconciliation** du compte (`reconciliationAccountId` à l'enregistrement : un autre compte du Vault, **de la même cible**, `root` ou autorisé à `sudo chpasswd`). Le Vault pose le nouveau secret par SSH, **se connecte avec lui**, et seulement alors le rend courant ; la cible refuse : rien ne change. Un compte **sans** compte de réconciliation ne peut pas être renouvelé (`409`). `post_use` : le secret est renouvelé quand une session accordée se termine (terminaison ou expiration). ~~`scheduled` : enregistré, **exécuté par rien** (pas de Scheduler de rotation).~~ **Refermé par ADR-0040** : `scheduled` demande `rotationIntervalDays` (1 à 365) et un compte de réconciliation ; le Vault balaie toutes les `ROTATION_SWEEP_SECONDS` (300 par défaut, 1 à 86 400) et fait tourner chaque compte échu — son intervalle après sa dernière rotation, ou sa création —, au plus 20 par passage, comme une action du système dans l'audit (acteur vide). Plusieurs Vaults sur la même base : un seul prend un compte donné. Un échec est retenté une heure plus tard ; la réponse du compte donne `nextRotationAt`. À la mise à jour, les comptes `scheduled` existants reçoivent 30 jours et tournent au premier passage s'ils sont plus anciens. Le Vault ouvre des connexions SSH vers les cibles (à autoriser au pare-feu) et **ne vérifie pas leur clé d'hôte** (comme le proxy). Une rotation manuelle se déclenche via :

```sh
curl -X POST https://bastion.example.com/api/v1/vault/accounts/{accountId}/rotate \
  -H "Authorization: Bearer $ADMIN_TOKEN"
```

**Résultat inconnu (ADR-0127)** : si la cible ne confirme pas (connexion coupée, cible muette), le Vault ne dit ni « réussi » ni « échoué ». Il garde les deux secrets, l'Admin UI montre « résultat inconnu », et son balayage demande plus tard à la cible lequel ouvre. Il n'y change rien. L'audit le dit : `vault.rotate` en échec avec `outcome=unknown`, puis soit un `vault.rotate` réussi, soit `outcome=not_applied`.

**Responsable du compte (ADR-0127)** : le nom de la personne ou de l'équipe qui en répond, donné à l'enregistrement (`owner`) ou changé ensuite. Il est affiché, et ne donne aucun droit.

```sh
curl -X PUT https://bastion.example.com/api/v1/vault/accounts/{accountId}/owner \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"owner":"Équipe bases de données"}'
```

**Rappel** : l'API ne renvoie jamais le secret lui-même, à aucun moment, pour aucun rôle — cohérent avec ADR-0003. Un administrateur configure des comptes, il n'en consulte jamais les mots de passe.

## Transferts de fichiers : SFTP et SCP (ADR-0038)

Le proxy accepte, à côté du shell, le sous-système **SFTP** (et donc `scp` d'OpenSSH ≥ 9, qui passe par SFTP) et l'**ancien protocole SCP** (`scp -O`). Le ticket de connexion sert de mot de passe, comme pour le shell :

```sh
sftp -P 2222 operator@bastion        # puis le ticket
scp -P 2222 rapport.pdf operator@bastion:/srv/depot/
```

**Chaque transfert est enregistré avant d'être transmis**, dans l'enregistrement de la session (le même que les commandes, relu par `GET /sessions/{id}/recording`) : l'ouverture d'un fichier (`sftp open "…" for writing`), chaque modification (`remove`, `rename`, `mkdir`, `rmdir`, `setstat`, `symlink`, `hardlink`, requêtes étendues), et à la fermeture le sens, la taille et le **SHA-256** du contenu (`sftp upload "…" (n bytes, sha256 …)`). Le **contenu n'est pas gardé**. Si le Command Recorder n'acquitte pas, le paquet n'est pas transmis : il attend 30 secondes au plus, puis la session s'arrête (ADR-0246). Toute autre commande (`ssh bastion id`…) est refusée.

**Pendant l'attente**, un avis s'affiche après 2 secondes sur la sortie d'erreur du client : `openbastion: this transfer waits for its recording…`. Le transfert reprend seul. Fermer le client abandonne ce qui attend depuis plus d'une demi-seconde, et l'enregistrement le dit. Rien ne part alors vers la cible.

## Explorateur SFTP du User Portal (ADR-0202)

L'explorateur navigateur est distinct du SFTP/SCP natif décrit ci-dessus. Il est désactivé par défaut et nécessite les trois interrupteurs de déploiement :

- `WEB_SSH_TERMINAL_ENABLED=true` et `WEB_SSH_SFTP_ENABLED=true` sur la Gateway ;
- `SSH_WEB_SFTP_ENABLED=true` sur le SSH Proxy ;
- `VITE_OPENBASTION_WEB_TERMINAL=true` et `VITE_OPENBASTION_WEB_SFTP=true` dans le build du User Portal.

Voir [`deploy/docker-compose/README.md`](../../deploy/docker-compose/README.md) pour l'initialisation Redis et la recréation de la stack. Le terminal web doit être activé avant SFTP. Si un seul interrupteur manque, la fonction reste indisponible.

Dans l'Admin UI, ouvrez un compte **SSH** puis **« Transferts SFTP navigateur »**. Les deux autorisations sont indépendantes et désactivées par défaut :

- **Envoyer des fichiers vers la cible** (`uploadEnabled`) ;
- **Télécharger des fichiers depuis la cible** (`downloadEnabled`).

L'action est protégée par la capacité `accounts.browserSFTPPolicy` et par l'autorisation Vault `vault:account:browser-sftp-policy`. Le Vault revérifie les rôles et écrit l'événement d'audit avant de persister la politique. L'API équivalente est :

```sh
curl -X PUT https://bastion.example.com/api/v1/vault/accounts/{accountId}/browser-sftp-policy \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"browserSftpPolicy":{"uploadEnabled":true,"downloadEnabled":false}}'
```

La politique est appliquée une seconde fois dans le SSH Proxy : masquer un bouton dans le portail n'est jamais une autorisation. Chaque transfert utilise le ticket à usage unique de la session, passe par le proxy et produit des événements signés `session.sftp_transfer_started` puis `session.sftp_transfer_completed`, `session.sftp_transfer_failed` ou `session.sftp_transfer_incomplete`. L'intention est acquittée avant l'ouverture du fichier cible ; le résultat avant l'acquittement de fermeture au navigateur. Pendant une absence de l'Audit Service ou du Command Recorder, le début et la fin d'un transfert attendent, **30 secondes au plus** (ADR-0247) :

- rien ne part vers la cible tant que le début attend. Si la personne ferme l'explorateur, ou si la session est révoquée ou expire, le transfert est abandonné et le fichier de la cible garde son contenu ;
- un transfert abandonné dont le début est dans l'audit y reçoit `session.sftp_transfer_incomplete` avec le motif `not_transmitted` : rien n'a été transmis. Cet événement peut suivre la fin de la session ;
- après 30 secondes, la session est coupée.

Cette attente demande un Audit Service qui reconnaît un événement renvoyé. Devant une version plus ancienne, le proxy n'essaie qu'une fois et coupe tout de suite.

Limites par défaut : 100 Mio par fichier, 1 000 entrées par répertoire, 4 handles ouverts, 16 lectures en attente, 15 minutes par transfert, 30 minutes par rattachement, 256 octets par chemin et 1 Mio/s par direction (`SSH_WEB_SFTP_MAX_BYTES_PER_SECOND`). Les limites de handles, de lectures en attente, de taille, de durée et de chemin sont imposées par le SSH Proxy ; elles ne sont pas négociables par le navigateur. Le proxy ne conserve pas le contenu. Il ne propose ni suppression, ni renommage, ni création de répertoire, ni changement de permissions. Le SHA-256 intégral n'est publié que si le transfert est complet ; un transfert échoué ou interrompu garde son statut et le nombre d'octets confirmés sans hash intégral trompeur.

## Tunnels locaux SSH (ADR-0204)

Un compte SSH peut autoriser des tunnels TCP locaux vers une liste fermée de destinations. La liste est **vide par défaut**, limitée à 32 couples hôte/port exacts ; aucun joker, intervalle de ports ou destination libre. Dans l'Admin UI, ouvrez le compte SSH puis **« Tunnels SSH locaux »**. L'action exige `accounts.sshTunnelPolicy` et l'autorisation Vault `vault:account:ssh-tunnel-policy` sur `vault:account-admin:{id}`. Le seed `vault-admin` ajoute cette permission aux installations Base44 ; les autres déploiements doivent créer la politique correspondante.

Exemple d'administration :

```sh
curl -X PUT https://bastion.example.com/api/v1/vault/accounts/acc_prod_db/ssh-tunnel-policy \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"sshTunnelPolicy":{"destinations":[{"host":"db.internal","port":5432}]}}'
```

La politique du compte ne suffit pas à ouvrir un tunnel. L'opérateur doit aussi recevoir une autorisation distincte `session:tunnel:open` sur `ssh-tunnel:account:acc_prod_db`, en plus de `session:create` sur le compte Vault. Exemple de politique Authorization :

```json
{
  "name": "database-operator-tunnel-prod-db",
  "role": "database-operator",
  "resourcePattern": "ssh-tunnel:account:acc_prod_db",
  "actionPattern": "session:tunnel:open",
  "effect": "allow"
}
```

Après ouverture d'une session SSH, l'opérateur peut créer un tunnel local :

```sh
ssh -N -L 127.0.0.1:15432:db.internal:5432 -p 2222 operator@bastion
```

À l'invite de mot de passe SSH, fournir le `connection_ticket` à usage unique retourné par `POST /sessions/{id}/connect`. Ne pas placer ce ticket dans les arguments du processus, une URL ou un journal ; il est consommé au handshake SSH.

Chaque canal `direct-tcpip` est revalidé par le proxy : capacité signée de session, hôte et port exacts, résolution DNS côté serveur et validation de **toutes** les adresses résolues avant de composer la connexion vers une IP. Les loopback, link-local, multicast, plages réservées et adresses de métadonnées cloud sont refusées ; les IP privées ne sont joignables que si elles figurent explicitement dans la liste. Huit canaux concurrents maximum par session ; ils partagent les mêmes buckets de débit par sens, `SSH_SESSION_MAX_BYTES_PER_SECOND`. Ils expirent avec la session et sont fermés après cinq minutes sans trafic.

**Limite d'audit assumée :** le contenu du tunnel n'est ni enregistré ni inspecté. OpenBastion audite l'acteur, le compte, la destination, l'ouverture, la fermeture, les octets et la durée. L'ouverture est refusée si l'événement signé n'est pas acquitté. Si l'audit de fermeture échoue après coupure, l'échec apparaît dans les journaux du proxy mais n'est pas garanti par une outbox durable. Les transferts distants sont refusés ; `-D` reste borné à la même allowlist. Un opérateur peut utiliser une destination SSH explicitement autorisée comme saut `ProxyJump` : le protocole ne permet pas de distinguer ce flux TCP d'un autre sans inspecter son contenu. N'autorisez pas de serveur SSH dans l'allowlist si vous ne voulez pas cette possibilité. Une modification de politique s'applique aux tickets suivants ; révoquez la session pour couper un tunnel déjà ouvert.

## Politique de commande (ADR-0228)

Un compte SSH peut refuser ou signaler certaines commandes, ou les faire approuver par une autre personne. **C'est un garde-fou, pas une frontière de sécurité** : il arrête les erreurs et rend visible ce qui est sensible. Un opérateur décidé le contourne par un script déposé, un alias, `make`, un éditeur ou un interpréteur. Ce qui doit être impossible se retire au compte, sur la cible.

L'action exige l'autorisation Vault `vault:account:command-policy` sur `vault:account-admin:{id}`. Dans l'Admin UI : **Accès privilégiés**, onglet **Comptes**, bouton **Commandes** du compte, SSH ou Kubernetes. Par l'API :

```sh
curl -X PUT https://bastion.example.com/api/v1/vault/accounts/acc_prod_db/command-policy \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"commandPolicy":{"rules":[
        {"command":"reboot","outcome":"deny"},
        {"command":"systemctl stop","outcome":"deny"},
        {"command":"passwd","outcome":"alert"}],"otherwise":"allow"}}'
```

`rules` et `otherwise` sont obligatoires ; `{"rules":[],"otherwise":"allow"}` retire la politique. Une modification vaut pour les connexions suivantes ; terminez la session pour l'imposer tout de suite.

**Essayer avant d'enregistrer.** Le même écran prend jusqu'à 20 lignes et dit, pour chacune, si elle serait transmise, signalée, retenue pour approbation ou refusée, et par quelle règle. La réponse vient du code du proxy (`POST /vault/accounts/{id}/command-policy/trial`, même droit). Rien n'est exécuté, enregistré ni audité. N'y mettez pas de mot de passe : les lignes passent par la Gateway et le Vault, sans y être conservées. Les lignes sont lues à la suite, comme dans un terminal : `if true; then`, puis `reboot`. L'essai ne dit rien d'une invite de mot de passe, ni d'une ligne complétée par Tab ou rappelée de l'historique.

**Écrire une règle.** Un programme et, si besoin, ses premiers mots. `/sbin/reboot`, `'reboot'` et `re\boot` sont `reboot`. Les options ne se comparent pas : `rm` se refuse, `rm -rf` seul non ; `systemctl --now stop x` est reconnu par `systemctl stop`. Il n'y a pas de joker. Si plusieurs règles s'appliquent, la plus sévère l'emporte (`deny`, puis `review`, `alert` et `allow`). Avec `"otherwise":"deny"`, seules les commandes nommées passent, y compris les commandes internes du shell (`cd`, `exit`, `echo`) : il faut donc les lister.

**Ce que le proxy lit.** Chaque commande de la ligne : enchaînements, tubes, substitutions, fonctions, constructions sur plusieurs lignes. Il regarde aussi derrière ces lanceurs, et eux seuls : `sudo`, `doas`, `su -c`, `env`, `nohup`, `setsid`, `nice`, `ionice`, `chrt`, `timeout`, `stdbuf`, `time`, `xargs`, `watch`, `exec`, `command`, `builtin`, `busybox`, `chroot`, `flock`, `eval`, `trap`, `find` avec `-exec`, `-execdir`, `-ok` ou `-okdir`, et `sh`, `bash`, `dash`, `ash`, `zsh`, `ksh`, `mksh` avec `-c`. `fc`, qui rejoue l'historique, est illisible sauf `fc -l`. Un nom de commande que `xargs -I` ou `find` remplit (`xargs -I{} {}`, `find . -exec {} \;`) est illisible aussi.

| | Politique avec `deny` ou `review` | Politique avec seulement `alert` |
|---|---|---|
| Tab, flèches, historique, déplacement du curseur | non transmis, avec un signal sonore | transmis |
| `vi`, `less`, `mysql`, `python` interactifs | inutilisables | normaux |
| Lettre accentuée ou tout caractère hors ASCII, sauf à une invite de mot de passe | non transmis, avec un signal sonore ; la ligne est refusée | transmis |
| Ligne que le proxy ne sait pas lire (syntaxe invalide, `$X` à la place d'un programme, plus de 8 Kio) | refusée | transmise ; `session.command_unverified` une fois |
| Audit Service muet | une ligne refusée le reste ; une ligne en `alert` n'est pas transmise | une ligne en `alert` n'est pas transmise |

Un refus ne ferme pas la session : la ligne est effacée chez la cible et l'opérateur lit la règle. Dans un collage, tout ce qui suit un refus est abandonné. Le break-glass n'y échappe pas. SFTP, SCP, rsync et les tunnels ne sont pas concernés.

**Faire approuver une commande (`review`).** La ligne attend cinq minutes au plus qu'une autre personne l'approuve ; l'opérateur le lit dans son terminal, et Ctrl-C l'abandonne. Approuvée, elle s'exécute une fois. Rejetée, expirée, ou si un service manque, elle ne s'exécute pas et la session continue.

- **Qui approuve** : toute personne active qui tient l'action `command:review` sur `command-review:account:{id}`, sauf celle qui tient la session et celle qui l'a ouverte pour elle. Ce droit donne à lire les lignes en attente : il est distinct de `session-approve`. Sans personne pour approuver, `review` vaut `deny`.
- **Comment** : dans le User Portal, page « Approbations », ou dans l'Admin UI, **Sessions > Commandes à approuver** (onglet visible avec ce droit). « Lire la ligne », puis « Approuver » ou « Rejeter » : la lecture et la décision sont auditées. « Approuver » n'apparaît qu'après la lecture ; une ligne qui contient un caractère invisible ne peut qu'être rejetée. La liste est relue toutes les dix secondes. Ou par l'API :

```sh
curl -H "Authorization: Bearer $TOKEN" https://bastion.example.com/api/v1/command-reviews
curl -H "Authorization: Bearer $TOKEN" https://bastion.example.com/api/v1/command-reviews/$ID
curl -X POST -H "Authorization: Bearer $TOKEN" -H "Content-Type: application/json" \
  -d '{"revision":1}' https://bastion.example.com/api/v1/command-reviews/$ID/approve   # ou /reject
```

- **Être prévenu** : le webhook `BREAKGLASS_NOTIFY_URL` du Session Broker reçoit `command_review.requested`, avec le programme de la règle, jamais la ligne.
- **Ce qui est refusé sans demande** : une ligne tapée à une invite de mot de passe, et celle que l'enregistrement ne montrerait pas exactement (caractère non imprimable, ligne vide ou retrait dans une construction, plus de 64 lignes).
- Une construction tapée ligne à ligne peut demander deux approbations, pour la ligne puis pour l'ensemble. Tapez-la sur une seule ligne.
- N'écrivez pas de mot de passe dans une ligne à approuver : l'approbateur la lit.

**À savoir sous une politique avec `deny` ou `review` :**

- Après un Ctrl-C, le proxy attend 100 ms et met une espace devant la ligne suivante. Sans elle, bash 5.2 peut perdre le premier caractère de cette ligne : `xreboot`, permis, s'exécuterait comme `reboot`. Un mot de passe tapé juste après un Ctrl-C à une invite qui y a survécu reçoit donc cette espace, et sera refusé par la cible.
- Une ligne qui contient une lettre hors ASCII (`é`, `ü`, `“`) est refusée, même si la commande est permise : `Ctrl-U` ou `Ctrl-C` efface la ligne et permet d'en taper une autre. Là où un caractère tient sur un octet (locale `C` ou `POSIX`, celle d'un serveur où rien n'est réglé), bash prend ces octets pour des touches : `ü` rappelle la plus ancienne commande de l'historique, et l'Entrée l'exécute. Le proxy ne connaît pas la locale de la cible. Pour un nom de fichier accentué, employez un motif (`rm rapport-?t*.txt`) après l'avoir vérifié avec `ls`.
- Une ligne inachevée dont un morceau est déjà refusé ou illisible l'est tout de suite (`if true; then reboot`), sans attendre sa fin.
- Dans une construction ouverte (`cat <<FIN`, une apostrophe non fermée), l'injection d'un secret est refusée, sauf si la cible affiche une invite de mot de passe.
- Une ligne refusée, ou corrigée quand la première frappe était interdite, est jetée chez la cible par Ctrl-Z. À l'invite d'un shell, rien ne se voit. Si un programme tourne encore, il est **suspendu**, pas arrêté : `fg` le reprend.
- Une saisie destinée à un programme déjà lancé est jugée comme une commande : des refus à tort sont possibles.
- À une invite de mot de passe, les règles s'appliquent, mais ni `otherwise` ni le refus d'une ligne illisible : le refus ne cite que la règle.
- L'analyse suit bash. `fish`, `csh` ou la ligne de commande d'un équipement réseau seront mal lus : préférez `alert`, ou pas de politique.

**Audit.** `vault.command_policy_set` à la modification ; `session.command_alerted`, `session.command_refused` et `session.command_unverified` en session, avec le rang de la règle et le programme qu'elle nomme, jamais la ligne. La ligne elle-même est dans l'enregistrement, avec ses propres droits de lecture ; une ligne refusée y est suivie de `[the line above was refused and not run: …]`, sans ses lettres hors ASCII. Les deux premiers créent une alerte de session (sévérité haute et moyenne).

**Mise à jour.** Mettez à jour le Vault et tous les SSH Proxy avant ou avec le Session Broker : un nouveau Broker refuse toute connexion SSH tant que le Vault ne lui donne pas le champ `commandPolicy`, et toute connexion à un compte qui porte une politique si le proxy choisi ne sait pas l'appliquer.

## Compte de base de données (ADR-0237)

La procédure ci-dessous est celle de PostgreSQL. Pour MySQL et MariaDB, elle est la même, avec [quelques différences](#mysql-et-mariadb) ; de même pour [Redis et Valkey](#redis-et-valkey) , [MongoDB](#mongodb) et [SQL Server](#sql-server).

Les sessions de ce compte s'ouvrent dans l'atelier SQL de la console : l'opérateur n'a ni logiciel à installer, ni mot de passe à connaître.

1. **Sur la base, créez un compte de lecture dédié**, avec un mot de passe `SCRAM-SHA-256` fait de caractères ASCII imprimables. Ne prenez ni un superutilisateur, ni un membre des rôles `pg_read_server_files`, `pg_write_server_files` ou `pg_execute_server_program` : en lecture seule, la connexion serait refusée.
2. **Activez TLS sur la base.** Il n'y a pas de repli en clair. L'autorité du certificat doit être dans `TARGET_TLS_ROOTS_FILE` du Database Proxy.
3. **Enregistrez le compte** : onglet **Comptes** de l'Admin UI, ou par l'API. La base est obligatoire, et la rotation est `manual` : OpenBastion ne change pas ce mot de passe lui-même.

```sh
curl -X POST https://bastion.example.com/api/v1/vault/accounts \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d "{
    \"name\": \"prod-shop-lecture\", \"username\": \"shop_ro\",
    \"targetHost\": \"10.0.4.20:5432\", \"protocol\": \"postgresql\", \"databaseName\": \"shop\",
    \"rotationPolicy\": \"manual\", \"initialSecret\": \"$(printf %s "$MOT_DE_PASSE" | base64 -w0)\"
  }"
```

4. **Épinglez le certificat**, comme pour RDP et VNC : son empreinte SHA-256, relevée sur le serveur, et le nom qu'il porte.

```sh
openssl x509 -in server.crt -outform der | sha256sum        # sur le serveur de base de données
curl -X PUT https://bastion.example.com/api/v1/vault/accounts/{accountId}/tls-pin \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"tlsCertificateSha256": "<empreinte>", "targetDomain": "db.example.com"}'
```

**Lecture seule ou écriture.** Un compte est créé en `read_only`. Le bouton **Permettre l'écriture**, ou `PUT /vault/accounts/{accountId}/database-mode` avec `{"databaseMode": "read_write"}`, demande le droit `vault:account:database-mode` sur `vault:account-admin:{accountId}`. Le changement est inscrit à l'audit (`vault.database_mode_set`) avant d'avoir effet, et vaut pour les connexions suivantes : celles qui sont ouvertes gardent leur mode.

- **En `read_only`**, chaque requête s'exécute dans une transaction en lecture seule, puis est annulée. Un réglage fait par `SET` ne dure donc pas d'une requête à l'autre.
- **En `read_write`, OpenBastion ne filtre rien.** La limite est celle des droits du compte sur la base : donnez-lui seulement ce qu'il faut.

### Un compte par session (PostgreSQL, ADR-0240)

Par défaut, tous les opérateurs arrivent sur la base sous le même compte. Avec ce réglage, chaque connexion a le sien : le Vault le crée à l'ouverture, et le supprime à la fin de la session. La base sait donc à quelle session appartient chaque requête, et l'audit dit à qui était la session.

Trois noms à connaître :

- **le profil** : un rôle PostgreSQL qui ne peut pas se connecter, et qui porte les droits des opérateurs ;
- **le créateur** : le compte enregistré dans le Vault, qui crée les autres. Personne n'ouvre de session avec lui ;
- **le compte de session** : `ob_` suivi de 32 caractères, avec les droits du profil.

**Avant de commencer**

- PostgreSQL 16 ou plus récent (éprouvé sur 16, 17 et 18), joignable depuis le Vault.
- L'option est allumée ([configuration](../deployment/configuration.md)).
- Un utilisateur de la base réservé à cet usage, un par installation d'OpenBastion. **Le réglage est sans retour** : tout autre enregistrement de cet utilisateur sur ce serveur n'ouvrira plus de session. Pour garder un accès partagé, prenez un autre utilisateur.
- Le droit `vault:account:database-identity` sur `vault:account-admin:{accountId}`.

**Mise en place**

1. Enregistrez le compte et épinglez le certificat, comme ci-dessus.
2. Onglet **Comptes**, bouton **Un compte par session**. Saisissez le nom du profil : la page écrit le script des deux rôles.
3. Relisez ce script, choisissez les droits du profil (l'exemple lit le schéma `public`), puis faites-le exécuter sur la base par un superutilisateur. OpenBastion n'en exécute rien.
4. Cochez la confirmation et enregistrez. Le Vault interroge la base et refuse un compte ou un profil qui a trop de droits, ou pas assez. La page dit quoi corriger.
5. Ouvrez une session et exécutez `SELECT session_user, current_user;` : un compte `ob_…`, puis le profil.

Par l'API :

```sh
curl -X PUT https://bastion.example.com/api/v1/vault/accounts/{accountId}/database-identity \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"databaseIdentity": "per_session", "databaseProfile": "shop_lecture"}'
```

**Ce qui change**

- La lecture seule ou l'écriture se règle comme avant ; en écriture, la limite est les droits du profil.
- Un client natif donne le **nom du profil** comme utilisateur, avec le ticket.
- Ce qu'un opérateur crée appartient au profil et reste après la session.
- **Changer le profil** vaut pour les prochaines connexions ; celles qui sont ouvertes gardent l'ancien.
- Une session ouvre au plus 50 connexions, fermées comprises.

**Suivre les suppressions.** Le bouton **Comptes de session**, ou `GET /vault/accounts/{accountId}/session-accounts`, montre les comptes encore sur la base : nom, session, opérateur, état. Le Vault réessaie seul une suppression qui échoue, d'abord après 10 secondes, puis de plus en plus tard, jusqu'à 5 minutes. La liste des comptes privilégiés signale les échecs, et l'alerte `vault.database_account_stuck` part après 15 minutes ([alertes](notifications.md)).

| Cause affichée | Que faire |
|---|---|
| La base ne répond pas | Rétablissez-la, ou l'accès du Vault. Le compte n'accepte plus de nouvelle connexion par mot de passe après l'heure de fin de la session. |
| La base a refusé une étape | Lisez le journal du Vault. Souvent, le créateur a perdu un droit : rejouez la dernière partie du script. |
| Des connexions ne se ferment pas | Un superutilisateur les coupe : `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE usename = 'ob_…';` |
| Un objet, ou des droits, dans une autre base | Dans **cette autre base**, un superutilisateur exécute `REASSIGN OWNED BY "ob_…" TO "<profil>";` puis `DROP OWNED BY "ob_…";`. Pour l'éviter, retirez `CONNECT` à `PUBLIC` sur les autres bases du serveur. |

À dix suppressions en échec, plus aucune session ne s'ouvre avec ce compte. La raison est affichée en tête de la liste.

**Avant d'éteindre l'option, ou de désinstaller**, terminez les sessions et attendez une liste vide pour chaque compte : éteinte, l'option arrête aussi les suppressions.

### Se connecter à PostgreSQL avec `psql` ou DBeaver

L'installation doit servir les clients natifs ([configuration](../deployment/configuration.md)). Sur la page d'une session PostgreSQL active, **Utiliser mon client de base de données** montre l'adresse, le rôle, la base et un ticket. Le ticket sert de mot de passe, une seule fois et pendant cinq minutes : demandez-en un autre à chaque connexion.

```sh
psql "host=db.bastion.example.com port=15432 user=shop_ro dbname=shop sslmode=verify-full"
```

- **`sslmode=verify-full`** : sans lui, votre client ne vérifie pas qu'il parle au bastion. L'autorité du certificat doit être connue du poste (`sslrootcert`).
- **DBeaver** ouvre plusieurs connexions, et un ticket n'en ouvre qu'une. Dans les réglages de la connexion, *Metadata*, mettez *Open separate connection for metadata* à *Never*, et de même pour l'éditeur SQL.
- **Quatre connexions par session**, atelier de la console compris.
- **Refusés** : `COPY` depuis ou vers le client (donc `\copy` et `pg_dump`), plusieurs requêtes dans un même message, un autre rôle ou une autre base que ceux du compte, et la réplication.
- **En `read_only`**, chaque requête a sa propre transaction, annulée ensuite : `BEGIN`, `SET`, un curseur ou une lecture par paquets (*fetch size*) ne durent pas d'une requête à la suivante.
- **Un résultat de plus de 16 Mio est une erreur**, et ce que la requête a fait est annulé.

### Se connecter à MySQL ou MariaDB avec leur client

Même bouton, même ticket, demandé par `--password` :

```sh
mysql --host=db.bastion.example.com --port=13306 --user=shop_ro --database=shop --ssl-mode=VERIFY_IDENTITY --ssl-ca=autorite-du-bastion.pem --password
```

- **Avec `mariadb`**, remplacez `--ssl-mode=VERIFY_IDENTITY` par `--ssl-verify-server-cert`. Sans l'une de ces options, votre client ne vérifie pas qu'il parle au bastion et peut donner le ticket à un autre serveur.
- **Un logiciel** (DBeaver, un pilote) doit être limité à une connexion. Pour une cible MariaDB, prenez le pilote de MariaDB : ceux de MySQL demandent des réglages qu'elle n'a pas.
- **Refusés** : `LOAD DATA LOCAL`, plusieurs instructions dans un même message, un autre utilisateur ou une autre base à la connexion.
- **Arrêter une requête** : fermez le client, ou terminez la session. Ctrl-C demande une seconde connexion, que le ticket n'ouvre pas.
- **En `read_only`**, chaque instruction a sa propre transaction, annulée ensuite. Les réglages faits par `SET` durent, `SHOW WARNINGS` ne dit rien de l'instruction précédente.
- **Un résultat de plus de 16 Mio est une erreur** ; le message dit si l'instruction a été exécutée.

### Se connecter à Redis ou Valkey avec `redis-cli`

Même bouton, même ticket. `redis-cli` le demande à l'ouverture :

```sh
redis-cli --tls -h db.bastion.example.com -p 16379 --sni db.bastion.example.com --user cache_ro --askpass --cacert autorite-du-bastion.pem
```

- **`--cacert` avec l'autorité du bastion, et elle seule** : `redis-cli` vérifie qui a signé le certificat, mais pas le nom du serveur.
- **Un pilote** doit être limité à une connexion (`PoolSize: 1`, `max_connections=1`). La version 3 du protocole est refusée ; les pilotes essayés reviennent seuls à la 2.
- **Refusés** : les abonnements, les commandes qui attendent (`BLPOP`…), `MONITOR`, le changement de compte ; en `read_only`, tout ce qui n'est pas une lecture.
- **Chaque commande est enregistrée avec ses valeurs.** N'y écrivez pas de secret.
- **Une réponse de plus de 16 Mio est une erreur, mais la commande a été exécutée** : lisez par morceaux (`GETRANGE`, `HSCAN`…).

### Se connecter à MongoDB avec `mongosh`

Même bouton, même ticket. `mongosh` le demande à l'ouverture :

```sh
mongosh "mongodb://db.bastion.example.com:37017/shop?tls=true&maxPoolSize=1" --username=shop_ro --authenticationMechanism=PLAIN --tlsCAFile autorite-du-bastion.pem
```

- **Le certificat et son nom sont vérifiés par défaut.** `--tlsCAFile` n'est utile que si le poste ne connaît pas l'autorité. N'ajoutez jamais `--tlsAllowInvalidCertificates` : le ticket pourrait partir vers un autre serveur.
- **Un pilote** prend les mêmes réglages : `tls=true`, `authMechanism=PLAIN`, `maxPoolSize=1`.
- **Refusés** : les sessions et les transactions, une autre base que celle du compte, `noCursorTimeout` ; en `read_only`, tout ce qui n'est pas une lecture.
- **Au démarrage**, `mongosh` pose lui-même quelques questions (`buildInfo`, `getParameter`…). Elles apparaissent dans l'enregistrement sans que vous les ayez tapées ; celles qui visent la base `admin` y sont dites refusées.
- **Chaque commande est enregistrée avec ses valeurs.** N'y écrivez pas de secret.
- **Arrêter une commande** : fermez le client, ou terminez la session. Une écriture arrêtée peut avoir été faite en partie.

### Se connecter à SQL Server avec `sqlcmd`

Même bouton, même ticket. `sqlcmd` le demande à l'ouverture :

```sh
sqlcmd -S "tcp:db.bastion.example.com,11433" -U shop_ro -d shop -N
```

- **Le certificat et son nom sont vérifiés** : par défaut depuis la version 18, grâce à `-N` avant. Si le poste ne connaît pas l'autorité, installez-la. N'ajoutez jamais `-C` : le ticket pourrait partir vers un autre serveur.
- **Un pilote** demande l'authentification SQL Server, le chiffrement (`encrypt=true` ou `strict`) et la vérification du certificat (`trustServerCertificate=false`). Un ticket n'ouvre qu'une connexion.
- **Refusés** : `bcp` et les chargements en masse, les curseurs du protocole, les paramètres de type table, l'authentification Windows ou Entra.
- **En `read_only`**, chaque requête est seule : une transaction ne dure pas jusqu'à la suivante.
- **Les valeurs des paramètres ne sont pas enregistrées**, seulement le texte de la requête.
- **Arrêter une requête** : Ctrl-C ou l'annulation du pilote. Un arrêt n'annule pas ce que le lot a déjà fait.

### MySQL et MariaDB

Les deux ont le même protocole, `mysql`. L'instance du proxy doit le servir : `DATABASE_ENGINES=postgresql,mysql`.

```sql
CREATE USER 'shop_ro'@'10.0.4.%' IDENTIFIED BY '…' REQUIRE SSL;
GRANT SELECT, SHOW VIEW ON shop.* TO 'shop_ro'@'10.0.4.%';
SHOW GRANTS FOR 'shop_ro'@'10.0.4.%';
```

- **En `read_only`, seuls ces droits sont acceptés** : `USAGE`, `SELECT`, `SHOW VIEW` et `SHOW DATABASES`. Un autre droit, un rôle ou `WITH GRANT OPTION` fait refuser la connexion. MySQL et MariaDB laissent un compte puissant agir hors de la transaction : c'est donc la liste de ses droits qui le retient.
- **MariaDB donne parfois des droits à tout le monde sur la base `test`** (`TO PUBLIC`). Ils font refuser le compte : retirez-les avec `mariadb-secure-installation`.
- **Ne donnez pas la lecture de la base `mysql`** : elle contient les empreintes des mots de passe.
- **Authentification** : `caching_sha2_password` ou `mysql_native_password`. Les autres méthodes sont refusées.
- **Chaque onglet ouvre deux connexions**, la seconde servant à arrêter une requête. Comptez-les dans `MAX_USER_CONNECTIONS`.
- **Sur MariaDB en `read_only`**, seule une requête qui rend des lignes est exécutée : `SET` ou `USE` sont refusés. Écrivez `base.table` pour lire une autre base.

### Redis et Valkey

Les deux ont le même protocole, `redis`. L'instance du proxy doit le servir : `DATABASE_ENGINES=postgresql,mysql,redis`.

```text
ACL SETUSER shop_ro on >MOT_DE_PASSE ~shop:* resetchannels -@all +@read
ACL GETUSER shop_ro
```

- **La base est un numéro**, `0` le plus souvent. Pour une autre, l'utilisateur doit aussi avoir `+select`.
- **L'utilisateur est un utilisateur ACL** (Redis 6 ou plus, Valkey). Pour un serveur qui n'a que `requirepass`, écrivez `default`.
- **TLS sans certificat client** : le proxy n'en présente pas. Mettez `tls-auth-clients no` ou `optional`.
- **En `read_only`, le proxy n'envoie que des commandes de lecture**, choisies dans une liste fermée. `KEYS`, les scripts, `MULTI`, `SELECT` et les commandes de modules n'y sont pas. Le compte lui-même n'est pas contrôlé à l'ouverture : donnez-lui `-@all +@read`, pour que la cible refuse aussi.
- **Dans les deux modes, certaines commandes sont refusées** : celles qui attendent (`BLPOP`, `WAIT`, `XREAD … BLOCK`), qui s'abonnent (`SUBSCRIBE`, `MONITOR`) ou qui changent la connexion (`AUTH`, `HELLO`, `RESET`, `QUIT`, `CLIENT REPLY`).
- **Arrêter une commande ferme la connexion** : Redis n'a pas d'autre moyen. La cible termine ce qu'elle a commencé, et l'issue d'une écriture est « inconnue ». Elle n'est jamais renvoyée.
- **La suite d'un flux (`XRANGE`) demande Redis 6.2 ou plus.** Seul un nœud d'un cluster est joint : une redirection est montrée, pas suivie.

### MongoDB

Le protocole est `mongodb`, le port le plus souvent `27017`. L'instance du proxy doit le servir : `DATABASE_ENGINES=postgresql,mongodb`.

```javascript
use admin
db.createUser({
  user: "shop_ro", pwd: passwordPrompt(),
  roles: [{ role: "read", db: "shop" }],
  mechanisms: ["SCRAM-SHA-256"]
})
```

- **Créez l'utilisateur dans la base `admin`** : le proxy ne s'authentifie que là. La base du compte est celle où ses commandes s'exécutent ; une commande qui en nomme une autre est refusée.
- **`SCRAM-SHA-256` seulement**, avec un mot de passe en ASCII imprimable. X.509, LDAP et Kerberos ne sont pas acceptés.
- **TLS sans certificat client** : mettez `net.tls.allowConnectionsWithoutCertificates: true`, avec `net.tls.mode: requireTLS`.
- **Un seul membre est joint, celui de l'adresse.** Le proxy ne suit ni la liste des membres, ni une élection. Pour écrire, donnez l'adresse du primaire.
- **En `read_only`, le proxy n'envoie que des commandes de lecture** : `find`, `aggregate`, `count`, `distinct`, `explain`, les listes et les statistiques. Les étapes qui écrivent (`$out`, `$merge`) et le JavaScript (`$where`, `$function`, `$accumulator`) sont refusés, même imbriqués. Le compte lui-même n'est pas contrôlé à l'ouverture : donnez-lui le rôle `read`, pour que la cible refuse aussi.
- **Dans les deux modes, les transactions sur plusieurs documents sont refusées**, comme ce qui change la connexion (`saslStart`, `logout`, `hello`).
- **Si vous n'utilisez pas de JavaScript**, fermez-le sur la cible : `security.javascriptEnabled: false`.

### SQL Server

Le protocole est `sqlserver`, le port le plus souvent `1433`. L'instance du proxy doit le servir : `DATABASE_ENGINES=postgresql,sqlserver`.

```sql
CREATE LOGIN shop_ro WITH PASSWORD = '…';
GO
USE shop;
CREATE USER shop_ro FOR LOGIN shop_ro;
ALTER ROLE db_datareader ADD MEMBER shop_ro;
GRANT SHOWPLAN TO shop_ro;   -- facultatif : le plan d'exécution
```

- **Une connexion SQL Server avec mot de passe**, de 128 caractères au plus. Les comptes Windows et Microsoft Entra ne sont pas acceptés : le serveur doit permettre l'authentification mixte.
- **Le certificat du serveur** doit être émis par une autorité que le proxy connaît, au nom enregistré avec l'empreinte. Le certificat que SQL Server se fabrique seul est refusé. Le serveur doit accepter TLS 1.2 ; une instance qui exige le chiffrement strict de TDS 8 n'est pas prise en charge.
- **Une instance nommée** se joint par son port : le proxy n'interroge pas SQL Server Browser.
- **En `read_only`, ce sont les droits du compte qui protègent la base**, car SQL Server n'a pas de transaction en lecture seule. Le proxy les contrôle à l'ouverture, sur le serveur et dans chaque base où le compte peut entrer. Il refuse le compte s'il peut écrire, exécuter une procédure ou une fonction que vous avez créée, prendre l'identité d'un autre, ou s'il possède un objet.
- **Le proxy refuse aussi `read_only` quand le serveur a un serveur lié utilisable**, ou quand `Ad Hoc Distributed Queries` est actif : ce compte agirait ailleurs avec des droits que rien ne montre ici.
- **Seule la base du compte s'ouvre au départ**, mais une requête peut lire toute base où il a un droit.

Une base est refusée au break-glass, comme un écran. Ce que ce mode ne couvre pas est dans les [limites connues](../security/known-limitations.md).

## Compte Kubernetes (ADR-0238)

Une session de ce compte ouvre un shell dans **un conteneur d'un pod**. Le pod se désigne de deux façons :

- **par son nom exact**, à préférer : pour un pod à nom stable, comme celui d'un StatefulSet, `web-0` ;
- **par ses étiquettes**, pour un Deployment, dont les noms changent : voir plus bas « Choisir le pod par étiquettes ».

**Avant tout, regardez les droits du pod.** Qui entre dans un pod en obtient les droits, et peut copier son jeton. Si le pod n'en a pas besoin, mettez `automountServiceAccountToken: false`.

1. **Dans le cluster**, créez un compte de service qui ne peut que lire ce pod et y ouvrir un shell. Un jeton qui peut plus est refusé à l'ouverture.

```yaml
apiVersion: v1
kind: ServiceAccount
metadata: {name: openbastion, namespace: shop}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {name: openbastion-shell, namespace: shop}
rules:
  - {apiGroups: [""], resources: [pods], resourceNames: [web-0], verbs: [get]}
  - {apiGroups: [""], resources: [pods/exec], resourceNames: [web-0], verbs: [get, create]}
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata: {name: openbastion-shell, namespace: shop}
roleRef: {apiGroup: rbac.authorization.k8s.io, kind: Role, name: openbastion-shell}
subjects: [{kind: ServiceAccount, name: openbastion, namespace: shop}]
---
apiVersion: v1
kind: Secret
metadata:
  name: openbastion-token
  namespace: shop
  annotations: {kubernetes.io/service-account.name: openbastion}
type: kubernetes.io/service-account-token
```

2. **Relevez l'autorité et le jeton** :

```sh
kubectl -n shop get secret openbastion-token -o jsonpath='{.data.ca\.crt}' | base64 -d > ca.pem
JETON=$(kubectl -n shop get secret openbastion-token -o jsonpath='{.data.token}' | base64 -d)
```

3. **Enregistrez le compte** : onglet **Comptes** de l'Admin UI, protocole Kubernetes, ou par l'API. La rotation est `manual`.

```sh
jq -n --rawfile ca ca.pem --arg jeton "$(printf %s "$JETON" | base64 -w0)" '{
  name: "prod-web-0", username: "openbastion", targetHost: "10.0.5.10:6443", protocol: "kubernetes",
  rotationPolicy: "manual", initialSecret: $jeton,
  kubernetes: {certificateAuthority: $ca, serverName: "kubernetes.default.svc",
    namespace: "shop", pod: "web-0", container: "app", command: ["/bin/sh"]}}' |
curl -X POST https://bastion.example.com/api/v1/vault/accounts \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" -d @-
```

`serverName` est un nom, ou une adresse IP, que porte le certificat du serveur d'API ; `openssl s_client -connect 10.0.5.10:6443 </dev/null | openssl x509 -noout -ext subjectAltName` les montre.

**Choisir le pod par étiquettes.** Donnez `podSelector` à la place de `pod`, par exemple `"app=web,tier=front"` : de 1 à 8 étiquettes, toutes exigées. À chaque ouverture, la personne choisit dans la liste des pods qui les portent, 100 au plus. Un pod hors de la liste est refusé. Kubernetes ne sait pas limiter un droit à une étiquette ; le rôle vise donc tout le namespace :

```yaml
rules:
  - {apiGroups: [""], resources: [pods], verbs: [get, list]}
  - {apiGroups: [""], resources: [pods/exec], verbs: [get, create]}
```

**La vraie limite est alors le namespace, pas l'étiquette.** Un jeton volé ouvrirait tous ses pods, et qui peut étiqueter un pod peut l'ajouter à la liste. Mettez les pods sensibles dans un autre namespace.

**Ce qui se change ensuite.** L'autorité et le nom, par le bouton **Autorité du cluster** ou `PUT /vault/accounts/{accountId}/kubernetes-authority`. Le pod ou ses étiquettes, le conteneur, le shell et le jeton ne se changent pas : créez un autre compte.

**Conteneur qui atteint son nœud.** Mode privilégié, espaces ou répertoires du nœud, capacités comme `SYS_ADMIN` : la session est refusée. Le bouton **Permettre l'accès au nœud**, ou `PUT /vault/accounts/{accountId}/kubernetes-node-access` avec `{"nodeAccessAllowed": true}`, l'autorise. Il demande le droit `vault:account:kubernetes-node-access`, est inscrit à l'audit avant d'avoir effet, et vaut pour les connexions suivantes. **En sortir revient à prendre la machine.**

Un pod est refusé au break-glass. Ce que ces sessions ne couvrent pas est dans les [limites connues](../security/known-limitations.md).

**Limiter les commandes.** Le bouton **Commandes** pose la même [politique de commande](#politique-de-commande-adr-0228) qu'à un compte SSH.

## rsync (ADR-0082)

`rsync` passe par le proxy, dans les deux sens, avec le même ticket :

```sh
rsync -a -e 'ssh -p 2222' ./depot/ operator@bastion:/srv/depot/      # puis le ticket
rsync -a -e 'ssh -p 2222' operator@bastion:/srv/journaux/ ./journaux/
```

Le proxy n'accepte que le côté serveur de rsync, dans une grammaire fermée : un seul chemin, sans `..`, ni `~` en tête, ni caractère non ASCII. Les options qui écrivent ailleurs sur la cible sont refusées (`--log-file`, `--temp-dir`, `--partial-dir`, `--backup-dir`, `--link-dest`…), comme `--rsync-path`, `-s`/`--secluded-args`, `--remove-source-files` et le mode démon (`rsync://`). Un chemin relatif part du répertoire personnel du compte : écrire `dossier/`, pas `~/dossier/`.

**L'enregistrement de la session dit le transfert avant qu'il commence** : sens, chemin, options (`rsync upload to "…" (options …)`). À la fin, il dit le statut de sortie, la durée et les octets du flux dans chaque sens (`… ended: exit 0, 1.2s, stream …`). Si le Command Recorder n'acquitte pas le début, rsync ne démarre pas sur la cible. Début et fin attendent chacun 30 secondes au plus (ADR-0246). **Contrairement à SFTP et SCP, ni les noms ni les tailles ni les empreintes des fichiers ne sont enregistrés** : le proxy ne décode pas le protocole rsync, et les compteurs sont ceux du flux encodé.

## Débit d'une session SSH (ADR-0172)

Le proxy SSH peut borner le débit de chaque session, dans chaque sens, quel que soit le mode : shell, SFTP, scp ou rsync. Il se règle par `SSH_SESSION_MAX_BYTES_PER_SECOND`, en octets par seconde (voir `docs/deployment/configuration.md`). La valeur est commune à toutes les sessions de l'instance.

- Au-delà de la limite, un transfert **ralentit** : il n'est ni coupé ni refusé. Une seconde de débit peut passer d'un coup.
- Une révocation ou une expiration coupe la session sur-le-champ, même sous limite.
- L'enregistrement de chaque session commence par `session rate limit: <n> bytes/s each way`. Un auditeur sait donc pourquoi un transfert a pris son temps.
- Les canaux de tunnel local d'une même session partagent les mêmes buckets agrégés par sens ; plusieurs sessions d'un même utilisateur additionnent leurs débits. La limite ne varie pas d'un compte à l'autre.

## Comptes RDP d'un domaine qui ferme NTLM : Kerberos (ADR-0100)

Un domaine Active Directory qui refuse NTLM (stratégie « Restreindre NTLM ») ferme ses cibles RDP à NTLMv2. Pour un tel compte, donnez au Vault **son royaume et ses KDC** : ses sessions s'authentifient alors **par Kerberos seul**. NTLM n'est plus ni proposé ni envoyé, et si un KDC ou la cible refuse Kerberos, la session s'arrête : il n'y a **aucun repli**.

Dans l'Admin UI, bouton **« Kerberos »** d'un compte RDP (capacité `accounts.kerberos`). Par l'API :

```sh
curl -X PUT https://bastion.example.com/api/v1/vault/accounts/{accountId}/kerberos \
  -H "Authorization: Bearer $ADMIN_TOKEN" -H "Content-Type: application/json" \
  -d '{"kerberos": {"realm": "CORP.EXAMPLE.COM", "kdcs": ["dc1.corp.example.com", "dc2.corp.example.com:88"]}}'
# -> {"kerberos":{"realm":"CORP.EXAMPLE.COM","kdcs":["dc1.corp.example.com:88","dc2.corp.example.com:88"]}}
```

`{"kerberos": null}` (bouton « Revenir à NTLM ») retire les réglages. L'action est réservée aux administrateurs du compte (`vault:account:kerberos`) et écrite dans l'audit avant d'avoir lieu (`vault.kerberos_set`).

- **Le ticket est demandé pour `TERMSRV/<nom épinglé>`**, le nom contre lequel le certificat TLS de la cible est vérifié. Épinglez donc la cible **à son nom d'hôte**, pas à une adresse IP : un compte épinglé à une IP refuse Kerberos (`409`). Ce nom doit être un nom de service de la machine dans le domaine (Windows enregistre `TERMSRV/<son nom DNS>`) ; sinon, ajoutez-le avec `setspn -S TERMSRV/<nom épinglé> <machine>`.
- **L'utilisateur du compte est un nom du royaume** (`ops`), sans `DOMAINE\` ni `@royaume`.
- **Les KDC sont explicites** : un à quatre contrôleurs de domaine, `hôte` ou `hôte:port` (88 par défaut). Aucune découverte DNS n'est faite. **Le proxy RDP doit pouvoir les joindre en TCP** : c'est un flux réseau de plus, à ouvrir et à surveiller.
- **Seul AES est accepté** (RC4 et DES sont refusés). Un compte qui n'a pas de clé AES, par exemple un mot de passe jamais changé depuis une migration ancienne, doit changer de mot de passe.
- **Ce que voit l'opérateur** : un mot de passe refusé par le KDC donne `target_auth_failed`, comme en NTLM. Un KDC injoignable ou un ticket refusé par la cible donne `kerberos_failed` : vérifiez le royaume, les KDC du compte et le flux du proxy vers eux. NTLM n'est jamais tenté à la place.
- **Éprouvé** contre le KDC MIT et contre un Windows Server 2022 contrôleur de domaine qui refuse NTLM.

## Hôtes de sessions Bureau à distance (RDSH) et licences (ADR-0099)

Un hôte de sessions adossé à un serveur de licences mène l'échange de licences complet : le proxy y répond, garde la licence émise et la présente de nouveau à la connexion suivante vers la même cible pour le même utilisateur.

- **Mode par utilisateur seulement.** Les licences sont gardées **en mémoire**, le temps du processus du proxy. En mode par utilisateur, une licence perdue ne coûte rien. **En mode par appareil, chaque licence que le proxy perd (à chaque redémarrage, ou par instance du proxy) consomme une licence d'accès client de plus**, jusqu'à épuisement. Configurez vos hôtes en mode par utilisateur avant d'y faire passer le bastion.
- Un hôte qui refuse la licence (serveur de licences injoignable hors période de grâce, plus de licence disponible) refuse la session : l'opérateur voit `target_unreachable`.

