# ADR-0246 — Un transfert de fichiers SSH attend le retour de l'audit au lieu de couper la session

**Statut** `Accepté` · proposé et accepté le 31 décembre 2026 par le propriétaire du projet (« Accepter ADR-0246 »), avec les trois propositions de fin de document

**Contexte** — Chaque ouverture, modification et fermeture de fichier est enregistrée avant d'être transmise à la cible (ADR-0038), et rsync l'est à son début et à sa fin (ADR-0082). Une commande de shell et une requête de base attendent le retour de l'Audit Service jusqu'à 30 secondes (ADR-0245). Un transfert, lui, garde deux essais à 0,1 s d'écart : il coupe sa session à chaque redémarrage de l'Audit Service, environ 5 secondes.

Les mesures ci-dessous viennent des vrais services en TLS mutuel, de PostgreSQL et de vrais clients (OpenSSH 9.6, rsync 3.2.8). « Avec attente » désigne un prototype jeté depuis : la même attente que pour une commande, sans rien d'autre.

| Mesuré le 31 décembre 2026 | Aujourd'hui | Avec attente |
|---|---|---|
| `sftp`, 400 fichiers, audit absent 7 s | coupé après 31 fichiers, `Connection closed` | 400 fichiers intacts, 800 entrées, aucun doublon |
| `sftp` avec `ServerAliveInterval=2`, `ServerAliveCountMax=2`, audit absent 20 s | coupé après 30 fichiers | 400 fichiers intacts : le proxy répond aux signaux de vie pendant l'attente |
| `scp -O -r`, 300 fichiers, audit absent 6 s | non mesuré | 300 fichiers dans les deux sens |
| `rsync` qui finit pendant l'absence | les 400 fichiers sont arrivés, mais le client annonce un échec (code 255) | réussi, y compris avec `--timeout=5` et environ 9 s d'attente |
| `rsync` lancé pendant l'absence | refusé ; le client affiche `protocol version mismatch -- is your shell clean?` | refusé de même : l'ouverture d'une session n'attend pas |
| `rm` retenu, puis la session est révoquée | — | le fichier reste |
| `rm` retenu, l'audit absent plus de 30 s | — | le fichier reste, la session est coupée |
| **`rm` retenu, puis la personne quitte son client** | — | **le fichier est supprimé au retour de l'audit**, quand plus personne n'est là |

La dernière ligne interdit de se contenter d'allonger l'attente. Dans un shell, Ctrl-C abandonne une ligne. Un client de transfert n'a pas cette touche : y renoncer, c'est fermer le client. Il faut donc que ce départ annule ce qui attend.

**Décision**

*Attendre*

1. **Tout événement d'un transfert SFTP, SCP ou rsync attend son enregistrement 30 secondes au plus**, avec le mécanisme d'ADR-0245 : même identifiant à chaque essai, une seule entrée, un refus jamais réessayé. Un Command Recorder qui ne connaît pas les identifiants garde deux essais.
2. **Rien n'est transmis à la cible pendant l'attente.** Après 30 secondes, la session est coupée comme aujourd'hui.
3. **Les demandes suivantes de la même connexion attendent leur tour**, dans l'ordre. Un client SFTP en envoie plusieurs à l'avance ; les laisser passer devant changerait l'ordre des opérations.

*Y renoncer*

4. **Le départ du client annule ce qui attend.** Dès que son canal ou sa connexion se ferme, l'opération retenue et celles qui la suivent ne partent jamais. La simple fin de son entrée (EOF) n'est pas un départ : un client peut avoir tout envoyé et attendre la réponse.
5. **Une session terminée, révoquée ou expirée annule l'attente** de la même façon.
6. **L'enregistrement le dit** : après un départ, une ligne indique que l'opération n'a pas été transmise, comme pour une commande abandonnée.

*La fin d'un transfert*

7. **La fermeture d'un fichier et la fin d'un rsync attendent aussi**, avant que le client l'apprenne. Un transfert réussi n'est donc plus annoncé comme échoué. Si la fin n'est toujours pas enregistrée après 30 secondes, le client reçoit un échec, comme aujourd'hui.
8. **Après une coupure**, le bilan du rsync garde son délai court de 2 secondes : personne n'attend plus.

*Prévenir*

9. **Après 2 secondes, un avis part sur la sortie d'erreur** du canal : le transfert attend son enregistrement, fermer le client l'abandonne. Jamais sur la sortie standard, qui porte le protocole.
10. **Les autres messages du proxy à un transfert passent aussi par la sortie d'erreur** : enregistrement indisponible, session révoquée, expirée ou proxy en arrêt. C'est ce qui remplace `is your shell clean?`.

**Ce qui ne change pas**

- Ouvrir une session pendant l'absence de l'Audit Service reste refusé.
- Le contenu des fichiers n'est toujours pas gardé, et le break-glass garde ses règles.
- **L'explorateur de fichiers du portail** (ADR-0202) coupe encore. Il écrit chaque transfert **directement** dans l'Audit Service, sans identifiant : un renvoi y laisserait un doublon. L'écran abandonne d'ailleurs une réponse après 15 secondes.
- Aucune route, aucune table, aucune variable, aucune dépendance nouvelle.

**Mise en œuvre** — Un seul incrément, dans le SSH Proxy et le Recording Tap partagé.

**Vérifications exigées**

- Test rouge d'abord : `sftp`, `scp`, `scp -O` et `rsync` pendant un redémarrage de l'Audit Service. Fichiers intacts, une entrée par événement.
- **Le départ pendant l'attente** : `rm`, renommage, ouverture en écriture et `scp -O` n'atteignent jamais la cible ; rsync aussi, à son début. Même chose pour une session révoquée et après 30 secondes.
- Plusieurs demandes envoyées d'avance, puis le départ : aucune ne part.
- Un client qui ferme son entrée sans partir reçoit sa réponse.
- Une réponse perdue après écriture : une seule entrée, une seule opération.
- L'avis arrive sur la sortie d'erreur, et le transfert reste intact.
- k3s à trois nœuds : des transferts pendant une mise à jour complète, aucun coupé par l'Audit Service.
- Contre-épreuves : sans l'annulation au départ, sans l'attente à la fermeture, ou avec l'avis sur la sortie standard, un test échoue.

**Conséquences**

- (+) Un redémarrage de l'Audit Service ne coupe plus un transfert ; il le retarde d'autant.
- (+) Un rsync réussi pendant l'absence n'est plus annoncé comme échoué.
- (−) **Une opération peut partir jusqu'à 30 secondes après sa demande**, si le client est resté connecté.
- (−) **Un départ que le réseau n'a pas signalé n'annule rien** : une machine débranchée ne ferme pas sa connexion. L'opération peut alors partir au retour de l'audit, dans les 30 secondes. Elle est enregistrée.
- (−) Pendant l'attente, toute la connexion SFTP s'arrête, listes de fichiers comprises.
- (−) Un client dont le propre délai est plus court que l'attente abandonne quand même. Les bibliothèques SFTP autres qu'OpenSSH ne sont pas mesurées.
- (−) L'avis peut s'intercaler dans la barre de progression, ou apparaître dans la sortie d'erreur d'un script.
- (−) Une absence de plus de 30 secondes coupe toujours : l'Audit Service reste un point unique.

**Alternatives envisagées**

- **Allonger l'attente sans surveiller le départ** : la mesure ci-dessus montre un fichier supprimé après le départ de la personne.
- **Répondre un échec SFTP pour la seule opération, et garder la session** : un client enchaîne souvent après un échec, un script encore plus ; des opérations manqueraient au milieu d'un transfert. SCP et rsync n'ont pas d'équivalent.
- **Laisser passer les lectures et les listes pendant l'attente** : change l'ordre vu par le client, pour quelques secondes de gain.
- **Transmettre d'abord, enregistrer ensuite** : contraire à « enregistrer ou refuser » (ADR-0008).
- **Couvrir l'explorateur du portail dans le même ADR** : il faudrait un identifiant et une clé unique dans l'Audit Service, dont la chaîne de preuve est la partie la plus sensible. C'est une décision à part.
- **Garder la règle d'aujourd'hui** : c'est ce que dit le guide Kubernetes. Un transfert long, justement celui qu'on ne veut pas reprendre, a le plus de chances de tomber sur une mise à jour.

**Confirmé à l'acceptation**

| Question | Décision |
|---|---|
| Que faire quand la personne ferme son client pendant l'attente ? | tout ce qui attend est abandonné, et l'enregistrement le dit |
| Faut-il un avis pendant l'attente ? | oui, après 2 secondes, sur la sortie d'erreur |
| L'explorateur de fichiers du portail aussi ? | non, pas dans cet ADR : il coupe encore, et reste au backlog |

**Mise en œuvre, 31 décembre 2026**

- Fait, en un seul incrément : l'attente dans le Recording Tap (`RecordTransfer`), son usage par SFTP, SCP et rsync, l'avis et les messages sur la sortie d'erreur.
- **Le départ n'abandonne qu'une opération qui attend depuis une demi-seconde.** Un client peut envoyer sa dernière demande et se fermer aussitôt : ce n'est pas y renoncer. Précise le point 4.
- **La fin d'un rsync n'est pas abandonnée par le départ du client** : tout est déjà passé, et l'enregistrement doit le dire. Elle attend 30 secondes au plus. Précise le point 7.
- La marque d'une fermeture abandonnée dit que le contenu est passé et que seule sa fin ne l'a pas été.
- Une session révoquée ou expirée pendant l'attente ne laisse pas de marque, comme pour une commande (ADR-0245).
- **Un transfert coupé se termine par un échec** (code 255). SFTP annonçait un succès au niveau du canal.
- Corrigé au passage : un téléchargement `scp -O` dont l'enregistrement échoue ferme aussi la commande de la cible. Elle attendait une réponse qui ne venait jamais, et la session restait ouverte.
- Un départ qui coïncide avec l'acquittement, à la milliseconde près, laisse partir l'opération, enregistrée.
- Tous ces choix sont renversables.
- Mesuré sur k3s à trois nœuds, pendant une mise à jour de tous les services : quatre clients SFTP ont déposé 273 fichiers à la suite, aucun n'est coupé, le dépôt le plus lent a pris 9,1 secondes.
