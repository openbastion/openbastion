# Ouvrir, utiliser et terminer une session

## Se connecter à la session

```sh
openbastion session connect <session-id>
```

Cette commande ouvre votre connexion SSH normalement — vous retrouvez votre terminal habituel. Le mot de passe ou la clé du compte cible a été injecté automatiquement par OpenBastion ; vous n'avez rien à saisir pour ça.

## Depuis le User Portal

Le portail (`/portal/`, rubrique « Sessions ») liste vos sessions, les plus récentes d'abord, avec leur état et leur échéance.

- **Se connecter** (sessions SSH actives) : le portail affiche la commande (`ssh -p <port> <hôte>`) et un ticket. Donnez ce ticket quand le mot de passe est demandé. Il ne sert qu'une fois, pour cette session, jusqu'à l'heure affichée ; le portail l'oublie à son échéance ou quand vous quittez la page. Le mot de passe du compte cible ne vous est jamais montré.
- **Terminer** : le portail demande confirmation en nommant le compte. Si la réponse est « La session n'a pas été terminée : elle reste ouverte », réessayez dans un moment ; le portail ne réessaie pas tout seul.
- **Ouvrir l'écran** (sessions RDP et VNC actives) : l'écran de la cible s'affiche dans la page. Cliquez dessus pour saisir ; Ctrl+Alt+Maj+Échap rend le clavier à la page. Tout ce qui s'y passe est enregistré, et le presse-papiers ne fonctionne que si le compte l'autorise. Quand l'écran se ferme, le portail dit pourquoi et ne le rouvre pas tout seul : « Rouvrir l'écran » le rouvre si la session est encore active. La saisie protégée d'un mot de passe dans l'écran n'est offerte que dans l'Admin UI.

## Ouvrir un shell dans un pod Kubernetes (ADR-0238)

Pour une session Kubernetes active, **« Ouvrir le terminal »** affiche le shell dans la page, au portail comme dans l'Admin UI. Vous n'avez besoin ni de `kubectl`, ni d'un fichier `kubeconfig`.

- **Chaque ligne est enregistrée** avant d'être envoyée, y compris un mot de passe écrit dans une commande : évitez-le.
- **Plusieurs pods possibles ?** La page vous montre la liste. Choisissez dans la minute ; rien n'est ouvert avant.
- **Fermer le terminal ferme le shell.** Un programme mis en arrière-plan peut continuer dans le pod.
- **Une commande peut être refusée ou attendre une approbation**, si votre administrateur l'a décidé : le terminal le dit, et la session continue. Tab, flèches et historique peuvent alors être inactifs.
- **Si le shell ne s'ouvre pas**, la page dit pourquoi : pod absent ou remplacé, conteneur sans shell, cluster non reconnu, jeton trop large, accès au nœud non permis. Votre administrateur trouve le détail à l'audit.
- Pas de copie de fichiers, de redirection de port ni de journaux du pod.

## Interroger une base de données (atelier SQL, ADR-0237)

Pour une session PostgreSQL active, **« Ouvrir l'atelier »** affiche la base dans la page.

- **À gauche**, l'explorateur : schémas, tables, colonnes, index et contraintes.
- **Au centre**, l'éditeur. `Ctrl+Entrée` (`⌘+Entrée` sur Mac) exécute la requête où se trouve le curseur, ou la sélection. **Plan d'exécution** montre comment la base la traiterait ; **Arrêter** l'interrompt.
- **Le mode est affiché en permanence.** En « Lecture seule », rien ne peut être modifié. En « Lecture et écriture », vous pouvez ouvrir une transaction, la valider ou l'annuler, et modifier une cellule : la requête vous est montrée avant d'être exécutée.
- **Jusqu'à quatre connexions** par session, une par onglet de l'atelier.
- **Quitter la page ferme les connexions** et annule ce qui n'est pas validé. Une transaction laissée 5 minutes sans requête est annulée aussi.
- **Tout ce que vous exécutez est enregistré**, y compris un mot de passe écrit dans une requête : évitez-le. Les résultats ne le sont pas.
- **Limites par défaut** : 1 000 lignes et 4 Mio par résultat, 64 Kio par valeur, 60 secondes par requête (jusqu'à 15 minutes si vous le choisissez). Pas d'export en fichier ni de `COPY` depuis ou vers votre poste.

**Une requête simple qui dure anormalement** attend peut-être que l'enregistrement réponde, pendant une mise à jour d'OpenBastion par exemple. Elle part d'elle-même à son retour, ou jamais si vous l'arrêtez. Après 30 secondes, la session est coupée, et la requête n'a pas été exécutée.

**« Issue inconnue »** : la connexion s'est perdue après l'envoi. La requête a pu s'exécuter ; vérifiez avant de la refaire.

## Fichiers depuis le navigateur (explorateur SFTP, ADR-0202)

Pour une session SSH active, le bouton **« Parcourir les fichiers »** apparaît dans le User Portal uniquement si l'organisation a activé l'explorateur et si le compte cible vous autorise la direction concernée. Vous pouvez parcourir les répertoires, envoyer un fichier ou recevoir un fichier en pièce jointe. Les commandes disponibles dépendent des autorisations upload et download ; elles sont indépendantes.

- Le transfert passe exclusivement par le sous-système SFTP du SSH Proxy, dans la session déjà ouverte. Le navigateur ne se connecte jamais directement à la cible.
- Un fichier reçu est téléchargé par le navigateur (`application/octet-stream`) ; son contenu n'est jamais affiché dans la page. Les fichiers ne sont pas conservés par la Gateway.
- La suppression, le renommage, la création de répertoires et le changement de permissions ne sont pas proposés.
- Limites actuelles : 100 Mio par fichier, 1 000 entrées par répertoire, 4 handles ouverts au total, 16 lectures en attente au maximum, 15 minutes par transfert, 30 minutes par rattachement et 256 octets par chemin. Le débit est limité à 1 Mio/s par direction par défaut. Ces limites sont appliquées par le proxy, pas seulement par l'interface. Un transfert peut être interrompu à l'expiration de la session, ou si l'audit reste absent plus de 30 secondes.
- **« En attente de réponse »** paraît quand une réponse tarde plus de deux secondes, par exemple pendant une mise à jour de la plateforme. Vous n'avez rien à faire : l'avis disparaît et le transfert continue. Fermer l'explorateur abandonne un envoi qui n'a pas commencé, et le fichier de la cible ne change pas.
- Chaque transfert laisse une trace signée avec le chemin, le sens, la taille et son résultat. Le SHA-256 intégral n'est publié que pour un transfert complet ; un échec ou une interruption est explicitement marqué et ne reçoit pas un hash présenté comme celui du fichier entier. Le contenu n'est pas enregistré.

Si le bouton n'apparaît pas, le compte ou le déploiement n'autorise pas encore cette fonction : contactez l'administrateur plutôt que d'essayer un accès direct à la cible.

## Pendant la session

- Chaque commande que vous tapez est enregistrée avec son horodatage, avant d'être envoyée. Si l'enregistrement tarde plus de 2 secondes, le terminal le dit : la commande attend, et **Ctrl-C l'abandonne** ([Questions fréquentes](troubleshooting.md)).
- La session s'arrête automatiquement à l'expiration que vous avez demandée ([Demander une session](requesting-access.md)).
- Rien de tout cela n'est caché ni annoncé en cours de session — c'est le comportement normal du système, cohérent du premier au dernier jour d'utilisation.

## Terminer une session

Si vous avez fini avant l'expiration prévue, terminez-la plutôt que d'attendre :

```sh
openbastion session terminate <session-id>
```

Une session ouverte plus longtemps que nécessaire n'apporte rien et complique la relecture d'audit pour votre équipe sécurité.

**Qui peut terminer une session ?** Vous, pour **vos** sessions, sans rien demander à personne. Les sessions des autres, seulement si votre organisation vous en a donné le pouvoir pour ce compte (une politique « terminer », distincte de celle qui permet d'approuver une urgence). Sans ce pouvoir, la commande répond « refusé » et le refus est enregistré à votre nom. Terminer une session **la coupe sur le champ** (ADR-0018) : la connexion ouverte se ferme avec le message « session ended because it was terminated. » (sans dire qui l'a décidé), et la session ne peut plus être utilisée. Si le message de la commande est « 503 … la session n'a pas été terminée », la session **reste ouverte** : réessayez dans un moment, la commande est sans danger à répéter ; si l'urgence ne peut pas attendre, prévenez l'administrateur.

**Qui peut lire une session ?** Vous, pour **vos** sessions (celles que vous avez demandées), sans rien demander à personne. Une demande d'urgence que **vous** avez approuvée ou rejetée, vous pouvez la relire. Les sessions des autres, seulement si votre organisation vous a donné le pouvoir de les lire pour ce compte (une politique « lire », distincte de celles qui permettent d'approuver une urgence ou de terminer une session). Sans ce pouvoir, la lecture répond « refusé » et ne vous dit **rien** de la session — ni son demandeur, ni son compte, ni sa justification : être approbateur ne suffit pas, vous voyez les demandes que vous pouvez décider dans la liste des demandes en attente. **Ce refus est noté dans l'audit, à votre nom** (pas à celui du demandeur de la session) : essayer de lire une session qu'on ne peut pas lire laisse une trace, et votre équipe sécurité peut la relire. **Quand vous lisez une session qui n'est pas la vôtre grâce à ce pouvoir, cette lecture est notée elle aussi, à votre nom, avant de vous être servie** : si le journal d'audit est indisponible, la lecture vous répond « service indisponible » plutôt que de vous la servir sans trace — réessayez dans un instant. Lire **vos** sessions, ou celle que vous avez décidée, n'est pas noté et ne dépend pas de l'audit. Si la réponse est « service indisponible », réessayez dans un instant : ce n'est pas que la session n'existe pas. Lire une session ne montre pas ce qui s'y est tapé ; cela relève du rôle d'audit.
