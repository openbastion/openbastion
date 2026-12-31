# ADR-0247 — L'explorateur de fichiers du portail attend le retour de l'audit, et l'Audit Service reconnaît un événement renvoyé

**Statut** `Accepté` · proposé et accepté le 31 décembre 2026 par le propriétaire du projet (« Accepter ADR-0247 »), avec les trois propositions de fin de document

**Contexte** — Dans un shell, un atelier de base de données ou un client `sftp`, une opération attend jusqu'à 30 secondes le retour de l'Audit Service (ADR-0245, ADR-0246). L'explorateur de fichiers du portail (ADR-0202) coupe encore sa session. Il écrit chaque début et chaque fin de transfert à deux endroits : d'abord **directement dans l'Audit Service**, en un seul essai, puis dans l'enregistrement de la session. Le premier ne reconnaît pas un événement renvoyé.

Les mesures viennent des vrais services en TLS mutuel, de PostgreSQL et d'un vrai serveur SFTP, à travers la Gateway. Le client est un client de test, sans le délai de 15 secondes de l'écran. « Avec attente » désigne un prototype jeté depuis : réessayer pendant 30 secondes, sans rien d'autre.

| Mesuré le 31 décembre 2026 | Aujourd'hui | Avec attente |
|---|---|---|
| 60 petits fichiers envoyés, l'Audit Service redémarre | coupé après 11 | 60 fichiers, 5,1 s au plus pour un fichier |
| Un envoi de 1 Mio dont la fin tombe pendant l'absence | le fichier est entier sur la cible, mais la personne voit un échec et l'audit dit « incomplet » | réussi, audit « terminé » |
| Lister un dossier pendant l'absence | fonctionne : une liste n'est pas enregistrée | pareil |
| **La réponse de l'Audit Service se perd** | coupé ; l'audit garde un début sans fin | envoyé, mais **deux débuts dans l'audit pour un seul transfert** |
| **L'explorateur est fermé pendant l'attente, l'envoi remplace un fichier** | — | **le fichier existant est vidé au retour de l'audit**, quand plus personne n'est là |
| **L'audit a noté le début, puis l'enregistrement de la session refuse** | rien ne part, mais **l'audit garde un début sans fin** | pareil |

Il faut donc trois choses : attendre, reconnaître un renvoi, et abandonner au départ. La dernière ligne est un défaut déjà présent : le proxy tente bien d'écrire l'échec, mais avec une empreinte que son propre contrôle refuse, et l'erreur est ignorée.

**Décision**

*L'Audit Service reconnaît un événement renvoyé*

1. **`POST /audit/v1/emit-event` accepte un `request_id` facultatif** de 128 bits, tiré par l'émetteur et gardé d'un essai à l'autre. Sans lui, rien ne change.
2. **Un même émetteur et un même identifiant n'écrivent qu'un événement.** L'émetteur est celui du certificat (ADR-0027) : un service ne peut pas occuper l'identifiant d'un autre. La clé est écrite dans la même transaction que l'événement, sous le verrou de la chaîne, dans une petite table nouvelle, comme pour les points de contrôle (ADR-0218).
3. **Un renvoi rend l'événement déjà écrit, après avoir vérifié sa signature et son contenu.** La table n'est pas signée : elle ne suffit pas à acquitter. Si l'événement manque ou diffère, la réponse est `409`, jamais un acquittement.
4. **Un renvoi ne déclenche rien une deuxième fois** : ni alerte, ni détection, ni export.
5. **L'Audit Service annonce qu'il connaît les identifiants**, par le même en-tête que le Command Recorder. Devant une version antérieure, le proxy garde un seul essai.

*Le proxy attend*

6. **Le début et la fin d'un transfert attendent 30 secondes au plus, en tout**, pour les deux écritures. Rien ne part vers la cible pendant l'attente du début. Un refus n'est jamais réessayé. Ensuite, la session est coupée comme aujourd'hui.
7. **Fermer l'explorateur abandonne un début qui attend**, tout comme une session terminée, révoquée ou expirée. Le fichier de la cible n'est pas touché. Le seuil d'une demi-seconde d'ADR-0246 vaut aussi ici.
8. **La fin n'est pas abandonnée** : les octets sont déjà passés. Elle est écrite même si la personne est partie. Pour un transfert interrompu, la connexion à la cible est fermée d'abord ; le bilan attend ensuite 30 secondes au plus, au lieu de 2.
9. **Un début noté dans l'audit reçoit toujours sa fin**, tant que l'Audit Service revient dans les 30 secondes : abandonné ou refusé, il est marqué « incomplet, non transmis ». Cela corrige le défaut de la dernière ligne du tableau.

*L'écran*

10. **Après 2 secondes sans réponse, l'écran le dit** : « En attente de réponse. L'enregistrement ou la cible ne répond pas encore. Fermer l'explorateur abandonne un envoi qui n'a pas commencé. » L'écran ne sait pas lequel des deux manque, il ne le prétend donc pas.
11. **L'écran attend 40 secondes au lieu de 15** avant d'abandonner une réponse. Plus court que l'attente du proxy, il la rendrait inutile.

**Ce qui ne change pas**

- Ouvrir une session pendant l'absence de l'Audit Service reste refusé.
- Aucun contenu gardé, aucune opération nouvelle, mêmes limites de taille et de durée.
- Les autres événements d'audit gardent un seul essai. Le champ leur est ouvert, sans être utilisé.
- L'ordre et la signature de la chaîne d'audit. Aucune ligne existante n'est réécrite.
- Aucune route publique, aucune variable, aucune dépendance nouvelle.

**Mise en œuvre** — Deux incréments, dans cet ordre.

- **(a)** L'Audit Service reconnaît un événement renvoyé : contrat interne, migration additive, annonce.
- **(b)** Le proxy attend et abandonne, l'écran prévient, les débuts sans fin sont corrigés, les guides le disent.

**Vérifications exigées**

- Test rouge d'abord : envoi et réception par la Gateway pendant un redémarrage de l'Audit Service. Fichiers intacts, un début et une fin par transfert.
- Une réponse perdue, puis seize envois simultanés du même événement à deux Audit Services : un seul événement, une chaîne qui se vérifie.
- Même identifiant et autre contenu : `409`. Même identifiant et autre émetteur : deux événements.
- **Attaque** : une ligne ajoutée à la main dans la table, qui désigne un événement absent, modifié ou d'un autre émetteur, n'obtient jamais d'acquittement.
- Une alerte renvoyée ne part qu'une fois.
- **L'explorateur fermé pendant l'attente, l'envoi remplaçant un fichier existant : le fichier garde son contenu.** Pareil pour une session révoquée et après 30 secondes.
- L'enregistrement de la session refuse après le début : l'audit porte un début et une fin « incomplet ».
- L'écran, dans un navigateur : l'avis paraît, disparaît, et le transfert aboutit.
- k3s à trois nœuds : des transferts du portail pendant une mise à jour complète, aucun coupé par l'Audit Service.
- Contre-épreuves : sans la clé unique, sans la vérification de l'événement, sans l'abandon au départ, ou avec le délai de 15 secondes, un test échoue.

**Conséquences**

- (+) Une mise à jour ne coupe plus aucun transfert de fichiers, tant que l'audit revient dans les 30 secondes.
- (+) Un fichier arrivé entier n'est plus annoncé comme échoué ni noté « incomplet ».
- (+) D'autres services pourront réessayer un événement d'audit sans doublon, par une décision à part.
- (−) **Une table de plus dans l'Audit Service**, la partie la plus sensible. Deux lignes par transfert du portail, jamais effacées, comme pour les points de contrôle.
- (−) **Un départ que le réseau n'a pas signalé n'annule rien** : une machine débranchée laisse partir l'envoi au retour de l'audit, dans les 30 secondes, enregistré.
- (−) Une cible lente à répondre sera attendue 40 secondes au lieu de 15 avant un message d'échec.
- (−) Après une absence de plus de 30 secondes, un début peut encore rester sans fin.

**Alternatives envisagées**

- **Réessayer sans identifiant** : mesuré ci-dessus, deux débuts pour un transfert. Dans une preuve d'audit, un doublon ne se distingue pas d'un deuxième transfert.
- **Reconnaître un renvoi par l'identifiant de transfert déjà présent dans l'événement**, sans table : la chaîne devrait chercher dans le détail de ses événements à chaque écriture, pour un seul type d'événement.
- **Ne plus écrire directement dans l'Audit Service**, et s'en tenir à l'enregistrement de la session, qui sait déjà attendre : le plus simple. Mais les transferts disparaîtraient du journal d'audit et de son export, ce qui retire une garantie d'ADR-0202.
- **Rouvrir la session toute seule après la coupure** : ouvrir une session est refusé pendant l'absence, et l'envoi en cours serait perdu quand même.
- **Garder la règle d'aujourd'hui** : une mise à jour coupe les transferts en cours, et un fichier arrivé entier peut être dit « incomplet ».

**Confirmé à l'acceptation**

| Question | Proposition |
|---|---|
| Ajouter une table à l'Audit Service pour reconnaître un renvoi ? | oui, additive, avec vérification de l'événement signé |
| Que faire quand la personne ferme l'explorateur pendant l'attente ? | l'envoi ou la réception qui n'a pas commencé est abandonné, et l'audit le dit |
| Les autres événements d'audit doivent-ils attendre aussi ? | non, pas dans cet ADR |

## Additif du 31 décembre 2026 — incrément (a) livré

L'Audit Service reconnaît un événement renvoyé. **L'explorateur coupe encore** : personne n'envoie d'identifiant avant (b).

- **L'annonce est sur `/healthz`**, pas sur `/readyz` comme au Command Recorder. Les proxys n'ont pas le droit de lire `/readyz` sur l'Audit Service, et cet ADR n'ouvre aucune route.
- **L'identifiant est signé avec l'événement**, dans le détail `request_id`. Une ligne ajoutée à la main ne peut donc pas désigner un vrai événement de même contenu, écrit par un autre envoi. Il paraît aussi dans l'export et les archives, et compte pour un des 16 détails.
- La table ne garde ni contenu ni empreinte : le contenu se compare à l'événement signé.
- La vérification porte sur l'événement lui-même, pas sur toute la chaîne : un renvoi ne coûte pas plus cher quand le journal grandit.
- Un événement archivé entre-temps répond `409`. Un renvoi suit de quelques secondes, l'archivage de plusieurs mois.
- Tous ces choix sont renversables.

## Additif du 31 décembre 2026 — incrément (b) livré

L'explorateur attend, abandonne et prévient comme décidé.

- **La fin due est écrite après la session.** Le proxy ferme d'abord la connexion à la cible et l'écran, puis renvoie ce qui n'a pas eu de réponse. Une révocation n'attend donc pas l'audit. Dans le journal, cette fin peut suivre celle de la session.
- **Le motif est `not_transmitted`** pour un transfert dont rien n'est parti vers la cible, avec le statut « incomplet ».
- Si un événement a déjà consommé ses 30 secondes, le proxy n'attend plus que 3 secondes à la fin de la session. **Après une absence plus longue, un début peut donc rester sans fin** : c'est la limite de cette règle.
- Un proxy qui s'arrête n'a que 5 secondes pour ces dernières écritures.
- Le proxy lit d'avance jusqu'à 8 messages de l'écran, pour voir son départ pendant l'attente. Un client qui remplit cette avance retarde la détection de son propre départ. L'écran du portail attend chaque réponse et n'est pas concerné.
- Une ligne d'enregistrement dont la réponse s'est perdue pendant une révocation peut paraître deux fois, sous le même identifiant de transfert. L'audit, lui, n'a jamais de doublon.
- **La Gateway n'attend pas.** Une mise à jour complète la remplace aussi, et ferme alors l'explorateur : la personne le rouvre. Cet ADR ne couvrait que l'absence de l'audit.
- **Deux défauts de l'écran, trouvés par l'essai dans un navigateur.** L'écran demandait à lire le fichier qu'il voulait envoyer, et le proxy le refusait : **aucun envoi depuis le portail n'aboutissait**, depuis ADR-0202. Et « Envoi terminé. » s'effaçait aussitôt. Les tests d'avant ne le voyaient pas : ceux de l'écran simulaient le serveur, ceux du proxy simulaient l'écran.
- Tous ces choix sont renversables.
