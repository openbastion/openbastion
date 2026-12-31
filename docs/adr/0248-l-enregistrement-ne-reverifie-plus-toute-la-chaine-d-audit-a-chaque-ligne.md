# ADR-0248 — L'enregistrement ne revérifie plus toute la chaîne d'audit à chaque ligne

**Statut** `Accepté` · proposé et accepté le 31 décembre 2026 par le propriétaire du projet (« Accepter et commencer »), avec les trois décisions de fin de document

**Contexte** — Chaque ligne enregistrée reçoit une preuve signée dans la chaîne d'audit (ADR-0218). Avant de la signer, l'Audit Service relit et revérifie **toute** la chaîne, archives comprises. Le coût d'une commande grandit donc avec l'âge de l'installation.

Mesuré le 31 décembre 2026 sur PostgreSQL 16, 4 cœurs, avec des preuves d'enregistrement comme événements, sans archive :

| Événements dans la chaîne | Une ligne enregistrée | Une page de relecture | Un événement ordinaire, seul | Le même, derrière une ligne en cours |
|---|---|---|---|---|
| 1 000 | 17 ms | 9 ms | 1,8 ms | 10 ms |
| 40 000 | 329 ms | 312 ms | 2,1 ms | 301 ms |
| 100 000 | 754 ms | 751 ms | 1,9 ms | 788 ms |
| 300 000 | 2,1 s | 2,4 s | 2,9 ms | 2,0 s |
| 1 000 000 | **7,7 s** | **8,2 s** | 2,4 ms | **7,8 s** |

- **Le coût est partagé par toute l'installation.** La vérification tient le verrou de la chaîne : les lignes de toutes les sessions passent une par une, et une connexion ou une ouverture de session attend derrière elles. À 100 000 événements, l'installation entière n'enregistre guère plus d'une ligne par seconde.
- **À un million d'événements, plus rien ne marche.** Le Command Recorder n'attend une preuve que 10 secondes : deux commandes simultanées suffisent à en faire échouer une. La relecture d'un écran, qui n'attend que 5 secondes, est refusée à chaque fois.
- **La mémoire suit** : 3,3 Gio alloués par ligne et 1,5 Gio réservés, à un million d'événements.
- Ce volume n'est pas lointain. Cent personnes qui tapent cent commandes par jour l'atteignent en cent jours. La rétention (ADR-0032) n'y change rien : les archives sont relues aussi.

Ce que ce contrôle apporte : **l'enregistrement s'arrête dès qu'un ancien événement est modifié ou supprimé dans la base.** Il ne tourne toutefois que s'il y a une session : une installation au repos ne vérifie rien.

**Décision**

*Écrire une ligne*

1. **L'Audit Service garde un repère en mémoire** : le dernier événement qu'il a vérifié, avec son hash.
2. **Avant chaque preuve, il vérifie que le repère est encore dans la base, inchangé, puis tout ce qui le suit** : signatures, enchaînement, clés. Le coût ne dépend plus que des événements arrivés depuis. Lire le repère et trois événements prend 0,3 ms, à 1 000 comme à un million.
3. **Un repère absent ou différent ne donne jamais de preuve** : le service refait d'abord une vérification complète.

*Vérifier toute la chaîne, en continu*

4. **Une vérification complète tourne en arrière-plan toutes les 5 minutes**, archives, ancres et points signés compris, même sans session. Elle lit un instantané, événement par événement, sans tenir le verrou de la chaîne.
5. **Si elle échoue, plus aucune ligne n'est enregistrée et plus aucune relecture n'est servie**, comme aujourd'hui, jusqu'à ce qu'une vérification complète réussisse. Elle est alors retentée toutes les 10 secondes.
6. **Une alerte part** : `audit.chain_unverified`, une fois par épisode, par le webhook d'ADR-0045. Aujourd'hui, personne n'est prévenu.
7. **Pas de vérification complète réussie depuis trois fois le délai : le service refuse aussi.** Une base illisible ou une tâche bloquée ne laisse donc pas la porte ouverte.
8. Le délai se règle par `AUDIT_FULL_CHECK_SECONDS`, 300 par défaut, de 60 à 3600, arrêt du service hors bornes. Entre deux vérifications, le service attend au moins dix fois la durée de la précédente, et le journal dit cette durée.

*Relire un enregistrement*

9. **Le service retient, en mémoire, la dernière preuve vérifiée de chaque enregistrement** et la compare à ce que présente le Recorder. Il rattrape d'abord les nouveaux événements, comme au point 2. Supprimer une preuve de la base ne trompe donc pas une relecture. Mesuré : 159 Mio pour un million d'enregistrements.
10. **Un renvoi de la même ligne** vérifie l'événement signé lui-même, comme l'incrément (a) d'ADR-0247, au lieu de relire toute la chaîne.

*Au démarrage*

11. **Le premier repère est la dernière ancre** (ADR-0028), signée et gardée hors de la base. L'écriture reprend dès que la suite de cette ancre est vérifiée. La relecture attend la première vérification complète. Sans ancre utilisable, l'écriture l'attend aussi.

**Ce que cette décision affaiblit**

Il faut pouvoir écrire dans la base d'audit pour en profiter ; personne ne peut forger une signature sans la clé.

| Altération dans la base | Aujourd'hui | Avec cette décision |
|---|---|---|
| Fin de chaîne coupée, événement récent modifié, événement forgé à la suite | refus à la ligne suivante | pareil |
| Preuve d'un enregistrement supprimée pour cacher une coupure | relecture refusée | pareil |
| **Ancien événement modifié ou supprimé** | refus à la ligne suivante | **refus au plus tard à la vérification complète suivante : environ 5 minutes, 15 au pire** |
| La même, sans aucune session | vue à la prochaine session ou vérification manuelle | vue en environ 5 minutes, avec une alerte |

Pendant ce délai, des preuves peuvent être signées après l'altération. Elles restent justes, et l'altération reste visible : la chaîne ne se répare pas.

**Ce qui ne change pas**

- Une ligne n'est acquittée qu'après sa preuve signée (ADR-0218). Un audit absent fait attendre, puis coupe (ADR-0245).
- Le format, l'ordre et les signatures de la chaîne. Aucune ligne réécrite, aucune table, aucune route, aucune dépendance.
- Les journaux, rapports et exports, et `admin-cli` : ils vérifient tout ce qu'ils lisent, au même coût qu'aujourd'hui.

**Mise en œuvre** — Deux incréments, dans cet ordre.

- **(a)** L'écriture : repère, vérification complète en arrière-plan, alerte, réglage, démarrage par l'ancre.
- **(b)** La relecture : dernière preuve de chaque enregistrement en mémoire, commandes et écrans.

**Vérifications exigées**

- Mesure avant et après, aux mêmes tailles : une ligne ne coûte pas plus cher à un million d'événements qu'à mille, et un événement ordinaire n'attend plus derrière elle.
- **Attaques sur une vraie PostgreSQL**, chaque ligne du tableau ci-dessus : modifier, supprimer, insérer, permuter, couper la fin, supprimer une preuve puis la même fin d'enregistrement. Chacune est refusée dans le délai annoncé, et ce délai est mesuré.
- Vérification complète empêchée au-delà de trois délais : refus. Chaîne rétablie : reprise sans redémarrage. Une seule alerte par épisode.
- Archivage d'un mois pendant une vérification complète, et repère archivé : aucun faux refus.
- Deux Audit Services pendant une mise à jour : chacun rattrape ce que l'autre a écrit, et la chaîne se vérifie.
- Redémarrage : écriture reprise depuis l'ancre, relecture refusée jusqu'à la première vérification complète ; ancre falsifiée ou absente, l'écriture attend aussi.
- Contre-épreuves : sans le contrôle du repère, sans la vérification de la suite, sans le refus après un échec ou sans l'âge maximal, un test échoue.

**Conséquences**

- (+) L'enregistrement ne ralentit plus avec l'âge de l'installation, et n'arrête plus les connexions.
- (+) Une altération est cherchée même au repos, et quelqu'un est prévenu.
- (−) **Un ancien événement altéré peut passer inaperçu environ 5 minutes**, au lieu d'une ligne.
- (−) Une lecture complète de la base toutes les 5 minutes : 5,5 s pour un million d'événements, sans compter le calcul des signatures, avec 11 Mio de mémoire. À dix millions, le point 8 espace les vérifications au-delà de 5 minutes, et le délai de détection suit.
- (−) La relecture attend la fin de la première vérification après chaque redémarrage : de l'ordre de 8 secondes par million d'événements.
- (−) Le journal, les rapports et `admin-cli` restent lents sur une grande chaîne.
- (−) La mémoire des preuves grandit avec le nombre d'enregistrements et ne se purge pas, archives comprises.

**Alternatives envisagées**

- **Garder la vérification complète, et l'accélérer** (lecture en flux, plusieurs cœurs) : le coût reste proportionnel à la chaîne. On repousse le mur, sans l'enlever.
- **Ne vérifier que le dernier événement avant de signer** : le plus rapide, mais une altération ne serait plus vue que par une vérification manuelle.
- **Signer une preuve pour plusieurs lignes** : moins de preuves, mais chaque preuve coûte toujours plus cher, et une commande attendrait celles des autres.
- **Acquitter la ligne avant sa preuve** : écarté par ADR-0218, un arrêt entre les deux laisserait une ligne sans preuve.
- **Garder le repère dans la base** : celui qui altère la base le déplacerait.
- **Archiver plus tôt** : les archives sont relues à chaque ligne, et la relecture en a besoin.

**Confirmé à l'acceptation**

| Question | Décision |
|---|---|
| Accepter qu'un ancien événement altéré soit vu en environ 5 minutes, et non à la ligne suivante ? | oui : c'est le prix d'un coût constant |
| Que faire quand la vérification complète échoue ? | plus d'enregistrement, donc les sessions se coupent, comme aujourd'hui, avec une alerte en plus |
| Après un redémarrage, écrire avant la première vérification complète ? | oui, depuis la dernière ancre signée ; la relecture, elle, attend |

## Additif du 31 décembre 2026 — incrément (a) livré

Une ligne enregistrée ne revérifie plus toute la chaîne. La relecture, elle, le fait encore : c'est (b).

Mêmes tailles et même machine qu'avant (PostgreSQL 16, 4 cœurs), 200 essais par case :

| Événements | Une ligne, avant | Une ligne, après | Événement ordinaire derrière une ligne, avant | après | Vérification complète | Mémoire réservée |
|---|---|---|---|---|---|---|
| 1 000 | 17 ms | 2,0 ms | 10 ms | 3,4 ms | 9 ms | 11 Mio |
| 40 000 | 329 ms | 2,2 ms | 301 ms | 3,5 ms | 357 ms | 11 Mio |
| 100 000 | 754 ms | 1,8 ms | 788 ms | 3,9 ms | 864 ms | 15 Mio |
| 300 000 | 2,1 s | 2,5 ms | 2,0 s | 3,5 ms | 2,5 s | 15 Mio |
| 1 000 000 | 7,7 s | 2,0 ms | 7,8 s | 3,5 ms | 7,8 s | 15 Mio |

Pendant une vérification complète, une ligne coûte 3,0 ms au plus en moyenne, et 11,9 ms au pire. Les archives n'étaient pas dans la mesure : elles sont lues un mois à la fois, en mémoire.

Ce que l'écriture a précisé :

- **Un repère disparu sans archive qui l'explique est une coupure**, et arrête l'enregistrement. C'est plus strict qu'avant : une fin coupée puis poursuivie reste refusée jusqu'à la restauration de la base, ou jusqu'à un redémarrage, où seules les ancres et les points signés en témoignent encore.
- **Une base illisible n'est pas un verdict.** Seule, elle n'arrête l'enregistrement qu'au bout de trois délais. Tout autre échec l'arrête aussitôt, fichier d'ancres illisible compris.
- **La limite de trois délais suit le délai réel** : sur un très grand journal, où il s'allonge, la limite s'allonge aussi.
- L'alerte part aussi dans ce second cas, avec le motif `late` au lieu d'`altered`. Une base entièrement injoignable ne la laisse pas partir : une alerte s'écrit d'abord dans la chaîne.
- Les événements ordinaires s'écrivent toujours sur une chaîne altérée, comme avant : seul l'enregistrement s'arrête.
- Tous ces choix sont renversables.

## Additif du 31 décembre 2026 — incrément (b) livré

Relire un enregistrement ne revérifie plus toute la chaîne. **ADR-0248 est complet.**

| Événements | Relecture, avant | Relecture, après | Première vérification complète |
|---|---|---|---|
| 1 000 | 9 ms | 0,3 ms | 13 ms |
| 40 000 | 312 ms | 0,2 ms | 379 ms |
| 100 000 | 751 ms | 0,2 ms | 1,1 s |
| 300 000 | 2,4 s | 0,2 ms | 2,9 s |
| 1 000 000 | 8,2 s | 0,2 ms | 8,8 s |

- **Mémoire mesurée : 200 Mio pour un million d'enregistrements**, et non 159 comme estimé plus haut.
- **La première vérification complète construit cette mémoire**, archives comprises. Les suivantes ne la reconstruisent pas : elle suit les événements au fil de leur vérification.
- **Une exception** : si le dernier événement vérifié est parti aux archives avec son mois, le service relit tout une fois de plus. Cela n'arrive qu'à une installation restée sans événement depuis des mois, ou après l'archivage par un autre Audit Service.
- Une relecture demandée avant la fin de la première vérification l'attend. Le Recorder abandonne au bout de 5 ou 10 secondes : la relecture est alors refusée, et il faut la redemander.
- Tous ces choix sont renversables.

## Note du 31 décembre 2026 — les alertes de session bloquent encore

« N'arrête plus les connexions » ne vaut que pour l'enregistrement. Une alerte de session (commande refusée ou signalée, injection échouée, break-glass) revérifie toujours toute la chaîne en tenant son verrou : 8,1 s à un million d'événements, pendant lesquelles tout attend. Trouvé en mesurant [ADR-0249](0249-les-lectures-de-l-audit-ne-verifient-que-ce-qu-elles-servent.md), qui propose de le corriger. Corrigé le même jour par son incrément (a).
