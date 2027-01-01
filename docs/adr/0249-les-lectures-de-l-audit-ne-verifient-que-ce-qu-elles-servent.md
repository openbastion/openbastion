# ADR-0249 — Une lecture de l'audit ne vérifie plus toute la chaîne, seulement ce qu'elle sert

**Statut** `Accepté` · proposé et accepté le 31 décembre 2026 par le propriétaire du projet (« Accepter et commencer »), avec les trois décisions de fin de document

**Contexte** — [ADR-0248](0248-l-enregistrement-ne-reverifie-plus-toute-la-chaine-d-audit-a-chaque-ligne.md) a rendu constant le coût d'une ligne enregistrée et d'une relecture. Le reste vérifie encore toute la chaîne, archives comprises, à chaque demande : le journal, le détail d'un événement, « Mon activité », le relevé, la liste des injections. **Et les alertes de session, ce qu'ADR-0248 n'avait pas vu.**

Mesuré le 31 décembre 2026 sur PostgreSQL 16, 4 cœurs, 10 000 événements par jour, sans archive :

| Événements dans la chaîne | Journal, 7 jours | Détail d'un événement | Mon activité, 7 jours | Relevé, 31 jours | Injections | Une alerte de session | Un événement ordinaire derrière elle |
|---|---|---|---|---|---|---|---|
| 1 000 | 12 ms | 10 ms | 8 ms | 9 ms | 8 ms | 14 ms | 11 ms |
| 100 000 | 0,74 s | 0,82 s | 0,72 s | 0,75 s | 0,76 s | 0,72 s | 0,71 s |
| 300 000 | 2,3 s | 2,4 s | 2,2 s | 2,3 s | 2,3 s | 2,2 s | 2,2 s |
| 1 000 000 | **7,8 s** | **7,7 s** | **7,8 s** | **7,3 s** | **7,4 s** | **8,1 s** | **8,1 s** |

- **Le plus grave est l'alerte.** Une commande refusée ou signalée par la politique d'un compte (ADR-0228), une injection échouée ou un break-glass en déclenche une. L'Audit Service revérifie alors toute la chaîne **en tenant son verrou** : connexions, ouvertures de session et lignes enregistrées de toute l'installation attendent. Le Command Recorder n'attend une preuve que 10 secondes.
- **Une personne peut le provoquer.** À un million d'événements, taper en boucle une commande refusée suffit à bloquer presque continuellement l'enregistrement de tous. Lu dans le code et mesuré pour une alerte ; la boucle n'a pas été jouée.
- **Les lectures, elles, ne bloquent personne**, mais chaque page tournée recommence tout. La Gateway abandonne au bout de 30 secondes (journal, activité) ou 60 (relevé) : par extrapolation, vers quatre millions d'événements le journal ne répondrait plus.
- **La mémoire** : 3,2 Gio alloués par lecture, à un million d'événements. Deux lectures de chaque sorte peuvent tourner ensemble.

**Décision**

*Le principe*

1. **L'Audit Service garde en mémoire un index de la chaîne vérifiée. L'index dit où lire, jamais quoi répondre.** Tout ce qui est servi est relu dans la base ou l'archive, et vérifié à chaque demande.
2. **La chaîne est découpée en blocs** de 1 000 événements au plus, coupés aussi à chaque changement de mois. Pour chacun, l'index retient son premier événement, les hash qui le précèdent et le terminent, et ses heures extrêmes. Un mois archivé est un bloc.
3. **La vérification complète d'ADR-0248 construit l'index**, puis chaque événement vérifié ensuite le prolonge.

*Servir une période (journal, « Mon activité », relevé)*

4. **Le service vérifie d'abord les événements arrivés depuis la dernière lecture**, comme avant une ligne enregistrée.
5. **Il lit ensuite les seuls blocs qui touchent la période**, dans un même instantané, et vérifie chaque événement : signature, enchaînement, et hash de début et de fin attendus. **Un événement modifié, supprimé, inséré ou déplacé dans ces blocs fait refuser la lecture aussitôt**, comme aujourd'hui.
6. **Une archive n'est lue que si la période touche son mois.** Elle est alors vérifiée entière, comme aujourd'hui.
7. **Si la dernière vérification complète a échoué, ou date de plus de trois délais, tout est refusé** (`503`), comme pour l'enregistrement.

*Servir un événement ou une injection*

8. **Le détail d'un événement** relit et vérifie son bloc. S'il n'est pas dans la base, les archives sont lues une à une, de la plus récente à la plus ancienne. « Inconnu » (`404`) n'est répondu qu'après une vérification complète : une ligne supprimée ne passe jamais pour un événement qui n'a pas existé.
9. **Une injection se classe avec toutes ses preuves**, même hors de la période. L'index retient dans quels blocs elles se trouvent, et ces blocs sont relus et vérifiés.

*Les alertes de session*

10. **Une alerte ne vérifie plus toute la chaîne.** Le service vérifie les événements récents, puis la signature de l'événement qui la déclenche. Le verrou n'est tenu que pour les événements récents. Une chaîne refusée au point 7 laisse l'alerte en attente, comme aujourd'hui.

*Ce qui continue de tout vérifier*

11. **`admin-cli audit verify-chain`** reste une vérification complète, commencée après la demande. Elle lit au fil de l'eau, sans charger la chaîne en mémoire. **L'archivage d'un mois** fait de même avant d'archiver, puis ne charge que ce mois.

**Ce que la sonde a donné** — Lecture et vérification des seuls blocs utiles, mêmes données, sans le reste du traitement :

| Événements dans la chaîne | 1 jour | 7 jours | 31 jours |
|---|---|---|---|
| 100 000 | 78 ms | 0,56 s | 0,91 s (toute la chaîne) |
| 300 000 | 82 ms | 0,55 s | 2,3 s (toute la chaîne) |
| 1 000 000 | **91 ms** | **0,63 s** | **2,8 s** |

- **Le coût suit la période demandée, plus l'âge de l'installation.** Il reste réel : 31 jours font ici 310 000 événements.
- Des blocs de 4 000 événements ne changent rien de net.
- **La lecture doit être bornée dans la requête SQL.** Interrompre une requête ouverte jusqu'à la fin de la chaîne transfère quand même le reste : 2,6 s pour un bloc ancien. Bornée à 1 000 lignes, la même requête prend 0,8 ms en base.

**Ce que cette décision affaiblit**

Il faut pouvoir écrire dans la base d'audit ou dans les archives pour en profiter ; personne ne peut forger une signature sans la clé.

| Altération | Aujourd'hui | Avec cette décision |
|---|---|---|
| Dans la période servie, ou à la fin de la chaîne | lecture refusée | pareil |
| Événement supprimé pour qu'il manque au journal ou au relevé | lecture refusée | pareil |
| Preuve d'injection supprimée, même hors période | relevé refusé | pareil |
| Archive modifiée, dont le mois est servi | lecture refusée | pareil |
| **Événement ou archive modifié hors de ce qui est servi** | lecture refusée | **lecture servie, juste ; toutes refusées à la vérification complète suivante, environ 5 minutes, 15 au pire** |

**Ce qui ne change pas**

- La lecture est écrite dans la chaîne avant d'être servie, là où elle l'est aujourd'hui (ADR-0160, ADR-0212). Jamais de réponse partielle.
- Les droits, les périodes maximales, les tailles de page, la limite de deux lectures à la fois.
- L'empreinte d'un relevé : la même période redonne la même.
- Aucune table, aucune route, aucune dépendance, aucun réglage.

**Un champ change de sens** : `scanned_events` et `archived_events` compteront les événements lus pour cette réponse, et non plus toute l'histoire ; `coverage` ne nommera les archives que si elles ont été lues. Ces champs sont hors de l'empreinte du relevé.

**Mise en œuvre** — Trois incréments, dans cet ordre.

- **(a)** Les alertes de session, `verify-chain` et l'archivage. Le premier supprime le blocage, sans attendre l'index.
- **(b)** L'index ; le journal, le détail d'un événement et « Mon activité ».
- **(c)** Les injections, puis le relevé, qui en dépend.

**Vérifications exigées**

- Mesure avant et après, aux mêmes tailles, **avec des mois archivés** cette fois, et la mémoire de l'index.
- Une commande refusée en boucle à un million d'événements : une connexion et une ligne enregistrée n'attendent plus derrière elle.
- **Attaques sur une vraie PostgreSQL**, chaque ligne du tableau ci-dessus : modifier, supprimer, insérer, permuter, changer l'heure d'un événement pour le sortir de la période, aux bords d'un bloc comme en son milieu.
- Détail d'un événement supprimé de la base : `503`, jamais `404`.
- Relevé d'une période dont les preuves d'injection débordent avant et après : même classement et même empreinte que l'ancien calcul, sur la même chaîne.
- Horloge qui recule, mois archivé pendant une lecture, deux Audit Services pendant une mise à jour : ni événement manquant, ni compté deux fois, ni faux refus.
- Contre-épreuves : sans le hash de fin d'un bloc, sans celui de début, sans le refus après un échec, ou avec un bloc oublié, un test échoue.

**Conséquences**

- (+) Une commande refusée ne bloque plus toute l'installation.
- (+) Le journal, l'activité et le relevé restent utilisables quel que soit l'âge de l'installation, tant que la période est raisonnable.
- (+) La mémoire d'une lecture suit la période, et non toute l'histoire.
- (−) **Une altération hors de la période servie n'arrête plus cette lecture**, mais les suivantes, en 5 minutes environ.
- (−) Après un redémarrage, les lectures attendent la première vérification complète : environ 9 secondes par million d'événements, archives non mesurées. Les alertes aussi, sans ancre utilisable.
- (−) Une longue période reste lente : environ 9 secondes par million d'événements **dans la période**. Une période qui touche un mois archivé lit tout ce mois.
- (−) Un événement archivé, ou un identifiant inconnu, reste aussi lent à chercher qu'aujourd'hui.
- (−) L'index occupe de la mémoire : peu pour les blocs (un millier par million d'événements), davantage pour les injections. Garder leur contenu coûterait 36 Mio pour 100 000 injections ; garder seulement leur place doit coûter moins, à mesurer en (c).

**Alternatives envisagées**

- **Servir depuis des filtres SQL sans relire les blocs entiers** : le plus rapide, mais un événement supprimé ou modifié manquerait en silence. ADR-0160, ADR-0163 et ADR-0212 l'ont déjà refusé.
- **Se fier à la dernière vérification complète et ne rien vérifier à la lecture** : une altération dans la période serait servie comme un fait pendant 5 minutes.
- **Garder la dernière vérification complète en cache et servir depuis la mémoire** : toute l'histoire en mémoire en permanence, plusieurs Gio.
- **Garder l'index dans la base** : celui qui altère la chaîne altérerait l'index.
- **Une table de journal dédiée à la lecture** : une copie de plus à protéger, qui n'est pas la preuve.
- **Ne corriger que les alertes** : supprime le blocage, mais le journal cesse de répondre un jour. C'est l'incrément (a), utile seul.
- **Accélérer la vérification complète** (plusieurs cœurs) : elle est enchaînée événement par événement, et le coût resterait celui de toute l'histoire.

**Confirmé à l'acceptation**

| Question | Décision |
|---|---|
| Accepter qu'une altération **hors** de ce qui est servi n'arrête plus la lecture, mais soit vue en environ 5 minutes ? | oui : ce qui est servi reste vérifié à chaque fois, et ADR-0248 a pris le même délai |
| Accepter que `scanned_events` compte ce qui a été lu, et non plus toute l'histoire ? | oui : le chiffre dit alors ce qui a vraiment été vérifié pour cette réponse |
| Livrer d'abord les alertes, dans leur propre PR ? | oui : c'est un blocage de toute l'installation, le reste n'est qu'une lenteur |

## Additif du 31 décembre 2026 — incrément (a) livré

Une alerte de session ne vérifie plus toute la chaîne. `verify-chain` et l'archivage la lisent au fil de l'eau. Le journal, l'activité, le relevé et les injections vérifient encore tout : c'est (b) et (c).

Mêmes données, même machine, avant et après :

| Événements | Une alerte | Événement ordinaire derrière elle | `verify-chain` | Mémoire de `verify-chain` |
|---|---|---|---|---|
| 1 000 | 32 → 2,7 ms | 30 → 1,0 ms | 20 → 8 ms | 6 → moins de 1 Mio |
| 100 000 | 678 → 2,6 ms | 664 → 1,5 ms | 0,74 → 0,66 s | 155 → 4 Mio |
| 1 000 000 | **6,7 s → 2,9 ms** | **6,7 s → 1,8 ms** | 7,1 → 7,4 s | **1 505 → 7 Mio** |

**La commande refusée en boucle, cette fois jouée**, 20 secondes à un million d'événements, pendant que quelqu'un d'autre travaille :

| | Avant | Après |
|---|---|---|
| Connexions auditées et lignes enregistrées par l'autre personne | 11 de chaque | 746 de chaque |
| La plus longue attente d'une connexion | 6,9 s | 38 ms |

Ce que l'écriture a précisé :

- **Le verrou est rendu entre deux alertes**, au lieu d'être tenu pour tout le lot.
- **L'événement qui déclenche l'alerte doit porter une signature.** Un événement réécrit dans un ancien format sans clé ne correspondait à aucune règle : l'alerte aurait été jetée en silence. Elle reste en attente.
- **L'archivage vérifie le mois en le lisant** pour l'archiver. Avant, il vérifiait, puis relisait : une altération entre les deux aurait été archivée.
- **`verify-chain` répond `503`, et non `409`, quand la base ne répond pas** : ce n'est pas une altération.
- Les ancres et l'instantané lus par `verify-chain` sont ceux de la vérification de fond : un mois archivé pendant la vérification ne la fait plus échouer.
- Tous ces choix sont renversables.

Limites : l'archivage charge toujours le mois qu'il archive ; le service traite 32 alertes par seconde au plus, comme avant.

## Additif du 31 décembre 2026 — incrément (b) livré

Le journal, le détail d'un événement et « Mon activité » ne lisent et ne vérifient plus que ce qu'ils servent. Le relevé et les injections vérifient encore tout : c'est (c).

Un million d'événements sur 100 jours, PostgreSQL 16, 4 cœurs, avant et après, puis après archivage de septembre et octobre :

| Lecture | Avant | Après | Avant, avec archives | Après, avec archives |
|---|---|---|---|---|
| Journal, 1 jour | 6,7 s | **93 ms** | 7,9 s | **0,10 s** |
| Journal, 7 jours | 7,0 s | **0,49 s** | 8,0 s | **0,53 s** |
| Journal, 31 jours | 6,9 s | **2,2 s** | 8,0 s | **2,3 s** |
| Journal, un jour il y a 80 jours | 6,9 s | **78 ms** | 8,2 s | 3,6 s (tout le mois archivé est lu) |
| Mon activité, 7 jours | 6,8 s | **0,49 s** | 7,8 s | **0,52 à 0,54 s** |
| Détail d'un événement en base | 6,7 s | **10 ms** | 8,0 s | **10 ms** |
| Identifiant inconnu | 6,6 s | 7,0 s | 8,1 s | 8,8 s |

- La mémoire allouée par une lecture de 7 jours passe de 3,2 Gio à 218 Mio.
- **L'index occupe 344 Kio** par million d'événements.

Ce que l'écriture a précisé :

- **La base ne peut pas cacher qu'un mois est archivé.** Remettre dans la base la dernière ligne d'un mois archivé aurait pu faire sauter son archive. Seuls les points de contrôle signés et l'index en décident.
- **Une ligne ajoutée juste avant ou juste après la période est vue** : la lecture va un événement plus loin de chaque côté.
- **Un mois archivé n'est pas un bloc de l'index** : son point de contrôle, signé, dit déjà ce que l'index retiendrait.
- **« Inconnu » n'est répondu qu'une fois les archives, la base et la fin de la chaîne vérifiées après la demande**, même si une vérification de fond tournait déjà.
- **Le hash de début d'un bloc n'ajoute rien** : retiré, aucun test n'échoue, contrairement à ce que ce document demandait. Chaque événement signe le hash du précédent ; celui de fin fixe donc tout le bloc.
- **Une lecture qui déclenche une vérification complète et la voit échouer écrit `audit.chain_unverified`**, comme pour l'enregistrement.
- Tous ces choix sont renversables.

Limites : une archive est lue pendant qu'une transaction de lecture reste ouverte dans la base ; après un redémarrage, la première lecture attend la vérification complète, et la Gateway abandonne au bout de 30 secondes, soit vers quatre millions d'événements.

## Additif du 31 décembre 2026 — incrément (c) livré, ADR complet

Le relevé et la liste des injections ne lisent et ne vérifient plus que ce qu'ils servent. Plus aucune lecture ne charge toute la chaîne.

Un million d'événements sur 100 jours, PostgreSQL 16, 4 cœurs, avant et après, puis après archivage de septembre et octobre :

| Lecture | Avant | Après | Avant, avec archives | Après, avec archives |
|---|---|---|---|---|
| Relevé, 1 jour | 6,7 s | **74 ms** | 7,7 s | **69 ms** |
| Relevé, 7 jours | 6,4 s | **0,44 s** | 8,0 s | **0,52 s** |
| Relevé, 31 jours | 6,1 s | **2,0 s** | 7,8 s | **2,0 s** |
| Relevé, un jour il y a 80 jours | 6,8 s | **70 ms** | 8,1 s | 3,3 s (tout le mois archivé est lu) |
| 100 injections, les plus récentes | 6,5 s | **71 ms** | 7,6 s | **76 ms** |

- La mémoire allouée par un relevé de 7 jours passe de 3,2 Gio à 225 Mio.
- **La place des injections occupe 12 Mio** pour 100 000 injections de deux événements, 133 Mio pour un million.

Ce que l'écriture a précisé :

- **L'index retient les heures des preuves**, et non des numéros de blocs : une heure désigne aussi bien un bloc qu'un mois archivé, et reste juste quand le mois est archivé.
- **Une injection commencée avant la période ne doit pas être comptée d'après sa seule fin.** Seul l'index le sait, puisque le début n'est pas lu.
- **Le nombre de preuves relues est comparé à celui de l'index** : un écart est un refus, jamais un autre classement.
- **Un mois archivé pendant la vérification complète est vu deux fois**, dans la base et dans l'archive : ses preuves ne comptent qu'une fois.
- **Le reçu d'une ligne enregistrée dont le mois est archivé** se cherche comme le détail d'un événement. Avant, toute l'histoire était chargée.
- **Un curseur mal formé est refusé avant toute lecture.**
- Tous ces choix sont renversables.

Comparé à l'ancien calcul sur six chaînes tirées au hasard, dont l'horloge recule et dont les mois sont archivés, avec des preuves manquantes ou en double : 120 relevés sur 120 ont la même empreinte, et les listes d'injections sont identiques.

Limites : le relevé d'une période qui contient une injection finie bien plus tard lit aussi le bloc ou le mois archivé de cette fin ; une page d'injections très dispersées peut lire beaucoup de blocs.
