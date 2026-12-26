# Demander une session

```sh
openbastion session request \
  --account prod-db-01-root \
  --protocol ssh \
  --justification "Investigation incident INC-4821" \
  --duration 60
```

- `--account` est le nom du compte cible, communiqué par votre administrateur (vous ne choisissez pas un serveur au hasard — seuls les comptes pour lesquels vous avez un droit vous seront acceptés).
- `--justification` est obligatoire et doit être utile à la relecture — « accès » n'aide personne, « Investigation incident INC-4821 » si.
- `--duration` est en minutes ; demandez ce dont vous avez réellement besoin, pas une marge large « au cas où ».

L'accès est accordé immédiatement si vous en avez le droit et que le compte n'exige pas d'approbation. Si le compte l'exige, la demande attend la décision d'une autre personne, en général votre responsable (ADR-0067, ADR-0138), qui décide dans le portail ([décider une demande](approving-requests.md)). **L'accès d'urgence « break-glass »** attend lui aussi l'accord d'une autre personne (voir la FAQ §8).

## Dans l'Admin UI

**Sessions → En direct → Nouvelle demande** propose les comptes sur lesquels vos politiques vous permettent d'ouvrir une session (`GET /me/accounts`, ADR-0161).

- Chaque compte est présenté par son nom, son identifiant, son protocole, et la mention « approbation requise » s'il le faut. Choisir un compte fixe le protocole.
- La liste ne montre ni l'adresse de la cible ni l'identifiant de connexion.
- Un compte que des conditions ferment en ce moment reste dans la liste, avec la raison : l'horaire, le réseau d'où vous venez, ou l'absence de second facteur à votre connexion.
- Figurer dans la liste ne garantit pas l'accès. La demande peut encore être refusée : cible non épinglée, quota, approbation.
- Vous pouvez toujours saisir un identifiant (« Saisir un identifiant »). C'est le seul moyen quand la liste est vide, tronquée à 500 comptes ou indisponible.

**Sessions → Mes sessions** liste les sessions que vous avez demandées, les plus récentes d'abord, avec leur statut, y compris celles qui ont été refusées (`GET /me/sessions`). « Ouvrir » affiche une session dans la vue « En direct ».

Un administrateur peut ouvrir une session pour vous (ADR-0207). Elle apparaît dans « Mes sessions » avec la mention « Ouverte par un administrateur ». Personne d'autre que vous ne peut s'y connecter ; vous pouvez aussi y mettre fin sans l'utiliser.

Si une de vos sessions ne peut pas être vérifiée, la page indique que vos sessions ne peuvent pas être affichées. Aucune liste partielle n'est montrée : signalez-le à votre administrateur.

## Dans le User Portal

La rubrique **Demandes** du portail (`/portal/`) propose le même catalogue. Un compte fermé en ce moment y est marqué, avec la raison.

- **Choix du compte** : choisissez un compte, dites pourquoi (10 caractères au moins), indiquez une durée de 1 à 480 minutes.
- **Référence d'approbation** : si le compte exige une approbation, le portail demande sa référence (numéro de ticket ou de changement). N'y mettez jamais de secret.
- **Réponse** : l'accès est accordé tout de suite, ou la demande attend la décision de votre responsable avant une échéance que le portail affiche.
- **Une réponse incertaine** (pas de réponse, erreur inattendue) : le portail ne renvoie pas la demande de lui-même. Il dit de regarder « Mes demandes » avant de réessayer, pour ne pas la doubler.
- **« Mes demandes »** : vos demandes en attente, refusées, ou toutes. Chacune a ses étapes : demande enregistrée, décision (avec sa date quand le serveur l'a donnée), puis active, échue ou terminée. La date de la demande elle-même n'est pas fournie par l'API ; elle n'est pas affichée.
- **Ce que le portail ne fait pas** : la dérogation d'urgence (« break-glass »), et la saisie d'un identifiant qui n'est pas dans votre catalogue. Ces deux cas restent dans l'Admin UI.

### Transférer des fichiers (ADR-0170)

Quand vous cliquez sur « Se connecter » pour une session SSH, le panneau du ticket donne aussi les commandes de transfert, sur le même hôte et le même port :

- `sftp -P <port> <hôte>` pour une session interactive ;
- `scp -P <port> <fichier> <hôte>:<chemin>` pour envoyer, et l'inverse pour récupérer ;
- `rsync -a -e 'ssh -p <port>' <dossier>/ <hôte>:<chemin>/` pour synchroniser un dossier.

Le ticket est le mot de passe, comme pour `ssh`. Il ne sert qu'une connexion : pour transférer pendant qu'un terminal est ouvert, cliquez de nouveau sur « Se connecter ».

Avant qu'un fichier parte, son nom, sa taille et son empreinte (SHA-256) sont enregistrés avec la session. Pour rsync, ce sont le dossier, les options, puis le résultat, sans le détail des fichiers. Le contenu n'est jamais gardé. Un auditeur peut relire ces transferts ; ils ne figurent pas dans « Mon activité ».

Une session RDP ou VNC n'offre pas de transfert de fichiers : demandez une session SSH.

### Votre activité et votre profil (ADR-0163)

- **Activité** : ce que vous avez fait sur les 7 derniers jours, ou 30 au choix, et les connexions refusées sous votre nom de connexion, les plus récentes d'abord (200 au plus). C'est lu sur la chaîne d'audit vérifiée : si elle ne peut pas l'être, la page le dit et n'affiche rien.
  - Vous n'y voyez pas les gestes d'autres personnes sur vos demandes et vos sessions, comme une décision d'approbation ou une terminaison par un administrateur. Leur état est dans « Demandes » et « Sessions ».
  - Les connexions refusées sont enregistrées dans une limite par nom : elles n'y sont pas toutes.
  - Une connexion refusée sous votre nom que vous ne reconnaissez pas : prévenez votre administrateur.
- **Profil** : votre nom, votre identifiant, la source de votre identité, vos rôles, et votre second facteur. Pour chaque clé de sécurité, vous voyez sa date d'ajout et de dernière connexion.
  - Le portail ne modifie rien ici. L'enrôlement passe par le code qu'un administrateur vous remet, la révocation par un administrateur.
  - Une date de dernière connexion qui ne vous dit rien : prévenez votre administrateur.
