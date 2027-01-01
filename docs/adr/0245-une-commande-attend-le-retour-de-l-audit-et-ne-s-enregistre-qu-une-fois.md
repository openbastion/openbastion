# ADR-0245 — Une commande attend le retour de l'audit au lieu de couper la session, et ne s'enregistre qu'une fois

**Statut** `Accepté` · proposé et accepté le 31 décembre 2026 par le propriétaire du projet (« Accepter ADR-0245 »), avec les trois propositions de fin de document

**Contexte** — Une commande n'est envoyée à la cible qu'une fois enregistrée (ADR-0008), et l'enregistrement n'est acquitté que si l'Audit Service confirme son point de contrôle (ADR-0218). L'Audit Service est seul (ADR-0241). Quand il redémarre, qui tape une commande perd sa session.

| Mesuré ou lu le 31 décembre 2026 | Résultat |
|---|---|
| Une session par seconde pendant une mise à jour complète, sur k3s à trois nœuds | toute commande tapée entre la 2e et la 7e seconde environ coupe sa session (`503 external recording checkpoint was not confirmed`) ; parfois encore juste après, quand un nœud ne joint pas encore l'Audit Service |
| Combien de temps le proxy réessaie | deux essais, à 0,1 s d'écart. ADR-0008 s'y limite, car le Command Recorder ne reconnaît pas une commande renvoyée |
| La même commande envoyée trois fois au vrai PostgreSQL, l'Audit Service absent les deux premières | **trois entrées dans l'enregistrement**. Le deuxième essai d'aujourd'hui écrit donc déjà un doublon |
| L'arrêt du Command Recorder et de l'Audit Service | immédiat : une requête en cours est perdue |

Réessayer plus longtemps sans rien d'autre remplirait l'enregistrement de commandes qui n'ont eu lieu qu'une fois. Il faut les deux : attendre, et reconnaître.

**Décision**

*Reconnaître une commande renvoyée*

1. **Chaque envoi porte un identifiant** de 128 bits, tiré par le proxy et gardé d'un essai à l'autre : le champ `request_id` de `POST /recorder/v1/command-entries`, facultatif.
2. **Le Command Recorder n'écrit qu'une fois** pour une session et un identifiant. La clé unique vit dans la même transaction que les entrées. Un renvoi retrouve les entrées déjà écrites, redemande la confirmation du **même** point de contrôle, que l'Audit Service reconnaît déjà, puis rend le même rang.
3. **Le même identifiant avec un autre contenu est refusé** (`409`), et la session est coupée. Le contenu se compare par une empreinte faite avec la clé de la session : une empreinte simple laisserait deviner une commande courte.
4. **Rien ne change à l'acquittement** : pas de confirmation de l'Audit Service, pas de `202`, pas de commande envoyée.

*Attendre*

5. **Le proxy réessaie pendant 30 secondes au plus**, à intervalles de 0,1 s puis jusqu'à 1 s. Il réessaie aussi quand la réponse s'est perdue : l'identifiant le rend sûr. Un refus (`400`, `403`, `409`) n'est jamais réessayé.
6. **La commande n'est pas envoyée pendant l'attente.** Après 30 secondes, la session est coupée comme aujourd'hui.
7. **Après 2 secondes, la personne est prévenue** dans son terminal : la commande attend son enregistrement, Ctrl-C l'abandonne.
8. **Ctrl-C abandonne la ligne et garde la session**, par le mécanisme qui retient déjà une ligne en revue (ADR-0228). Les autres touches tapées pendant l'attente sont ignorées, pour qu'aucune ne parte après coup. L'enregistrement dit ensuite que la commande n'a pas été exécutée.
9. **Une session qui se termine, est coupée ou perd ses droits n'attend pas** : la ligne retenue ne part jamais.
10. **Les trois proxys qui enregistrent des commandes** suivent cette règle : SSH, Kubernetes et bases de données. Pour une base, la requête attend avant d'être envoyée, et son issue attend après. **Aucune requête n'est envoyée deux fois à la cible** (ADR-0237, point 11).

*S'arrêter proprement*

11. **Le Command Recorder et l'Audit Service finissent leurs requêtes en cours** à l'arrêt, 20 secondes au plus, sans en prendre de nouvelle.

*Pendant la mise à jour qui apporte ce changement*

12. **Un proxy n'attend que si le Command Recorder dit connaître les identifiants**, dans sa réponse à `/readyz`. Avec un ancien Command Recorder, il garde ses deux essais.

**Ce qui ne change pas** — L'ouverture d'une session pendant l'absence de l'Audit Service reste refusée. Un écran (RDP, VNC) s'enregistre autrement et n'est pas concerné. Le break-glass garde ses règles.

**Mise en œuvre**

- **(a)** l'identifiant, la clé unique (migration idempotente du Command Recorder) et l'arrêt propre des deux services ;
- **(b)** l'attente dans les proxys SSH et Kubernetes, avec l'avis et Ctrl-C ;
- **(c)** l'attente dans le Database Proxy, et la mise à jour complète rejouée sur k3s.

**Vérifications exigées**

- PostgreSQL réel : la même commande envoyée trois fois, puis en parallèle à deux Command Recorders, laisse une entrée, un rang et un point de contrôle ; la chaîne d'intégrité se vérifie.
- Attaques : même identifiant avec un autre contenu ; identifiant d'une autre session ; identifiant malformé.
- Processus réels : l'Audit Service arrêté puis relancé, une commande tapée entre-temps s'exécute **une** fois, après son retour ; arrêté plus de 30 secondes, elle n'atteint jamais la cible et la session est coupée ; Ctrl-C, puis une session révoquée pendant l'attente, et la commande n'arrive jamais.
- Réponse perdue après écriture : une seule entrée, une seule exécution.
- k3s à trois nœuds : une session par seconde pendant une mise à jour complète, aucune coupée. C'est le test rouge d'aujourd'hui.
- Contre-épreuves : sans la clé unique, sans la comparaison du contenu, sans l'annulation de l'attente, un test échoue.

**Conséquences**

- (+) Attendu, rien n'est mesuré : une mise à jour ou un redémarrage de l'Audit Service ne coupe plus qui travaille ; la commande prend quelques secondes de plus.
- (+) Les doublons d'aujourd'hui disparaissent, réponse perdue comprise.
- (−) **Une commande peut partir jusqu'à 30 secondes après l'Entrée.** L'avis et Ctrl-C sont là pour cela.
- (−) **Une panne plus longue coupe toujours** : nœud perdu, base arrêtée. L'Audit Service reste un point unique.
- (−) L'avis s'écrit dans le terminal. Dans un programme en plein écran, comme un éditeur, il dérange l'affichage jusqu'au prochain rafraîchissement.
- (−) Si la session est coupée pendant l'attente, l'enregistrement peut montrer une commande jamais exécutée, sans le dire. C'est déjà le cas aujourd'hui (ADR-0008).
- (−) Une requête de base dont l'issue attend garde ses verrous sur la cible pendant ce temps, 30 secondes au plus.
- (−) Pendant la seule mise à jour qui apporte ce changement, un essai peut encore tomber sur un ancien Command Recorder et laisser un doublon.

**Alternatives envisagées**

- **Réessayer plus longtemps, sans identifiant** : chaque essai écrirait une entrée de plus.
- **Reconnaître une commande à son heure et à son texte** : deux commandes identiques collées d'un bloc portent la même heure ; l'une disparaîtrait.
- **Acquitter dès l'écriture en base, et confirmer l'audit ensuite** : la confirmation existe déjà en différé. Mais une commande s'exécuterait sans preuve hors du Command Recorder, ce qu'ADR-0218 interdit.
- **Deux Audit Services** : supprimerait la cause, mais ses ancres et ses archives vivent sur un disque : il faudrait d'abord les en sortir (ADR-0241). C'est une décision bien plus lourde ; celle-ci reste utile dans tous les cas.
- **Mettre l'Audit Service à jour en dernier ou à part** : déplace la coupure, ne la retire pas.
- **Garder la règle d'aujourd'hui et prévenir** : c'est ce que dit le guide depuis la PR 770.

**Confirmé à l'acceptation**

| Question | Décision |
|---|---|
| Combien de temps attendre ? | 30 secondes, fixes : l'absence mesurée est de 5 à 7 secondes, plus sur une machine lente |
| Ctrl-C pendant l'attente ? | abandonne la ligne et garde la session |
| Les bases de données aussi ? | oui, avec la même durée |

**Mise en œuvre de (a), 31 décembre 2026**

- Fait : l'identifiant, envoyé par les trois proxys ; la migration `006` du Command Recorder ; l'arrêt propre des deux services. Les proxys font toujours deux essais : l'attente est (b) et (c).
- Le Command Recorder dit connaître les identifiants par un en-tête de `/readyz`, `Openbastion-Request-Ids: 1`, présent aussi quand il répond `503` : c'est justement là que le proxy en a besoin. Choix renversable.
- Sans base de données, le Command Recorder de développement ne reconnaît rien et ne l'annonce pas.
- Docker Compose laisse maintenant 30 secondes à ces deux services pour s'arrêter ; il les tuait après 10. Le chart en laissait déjà 30.

**Mise en œuvre de (b), 31 décembre 2026**

- Fait : une ligne tapée dans un shell SSH ou Kubernetes attend, avec ou sans politique de commande. L'attente et la lecture du clavier sont dans le code partagé (`pkg/proxycore`, `pkg/cmdguard`).
- **Seule une ligne tapée attend.** Un transfert SFTP, SCP ou rsync, un secret injecté et les marques écrites par le proxy gardent deux essais : personne ne peut y renoncer par Ctrl-C.
- **Les touches tapées avant l'avis de 2 secondes sont gardées**, dans l'ordre : c'est la frappe ordinaire. Quand l'avis paraît, elles sont oubliées avec les suivantes. Précise le point 8.
- **Ctrl-C n'abandonne la ligne qu'après une demi-seconde d'attente.** Avant, il part après elle : il est destiné au programme qu'elle lance.
- La marque d'abandon répète la commande (1 024 octets au plus), car personne ne sait si le Command Recorder a la ligne elle-même. Elle s'écrit avec la ligne suivante, ou à la fin de la session.
- Sans politique de commande, Ctrl-C part aussi vers la cible, pour effacer le début de la ligne.
- Fermer son terminal abandonne la ligne. La seule fin de l'entrée ne le fait pas : `echo id | ssh …` attend sa réponse.
- Tous ces choix sont renversables.

**Mise en œuvre de (c), 31 décembre 2026**

- Fait : une requête de base de données attend 30 secondes au plus que sa ligne soit enregistrée, dans l'atelier et avec un client natif, pour les cinq moteurs. Son issue attend autant avant que le résultat soit montré. ADR-0245 est complet.
- **Arrêtée pendant l'attente, la requête ne part jamais.** « Arrêter » dans l'atelier, une demande d'annulation de PostgreSQL ou de SQL Server suffisent. La réponse ne vient qu'au retour de l'enregistrement, avec l'issue « non envoyée », et la session continue. Précise le point 7.
- Un client MySQL, Redis ou MongoDB ne peut renoncer qu'en se déconnectant : chez eux, arrêter passe par une autre commande, qui serait elle aussi enregistrée.
- **La session qui se termine n'attend pas** : la requête est abandonnée en une seconde. L'issue de ce qui a tourné garde huit secondes, comme avant.
- L'attente ne compte pas dans le temps accordé à la requête.
- **Pas d'avis après 2 secondes** : l'atelier affiche déjà depuis quand la requête est en cours et le bouton « Arrêter ». Une page ouverte avant la mise à jour ne connaîtrait pas ce nouveau message et fermerait sa connexion.
- Tous ces choix sont renversables.
- Rejoué sur un k3s à trois nœuds, une commande de shell tapée chaque seconde pendant une mise à jour de tous les services : aucune des douze sessions n'est coupée, l'attente la plus longue est de 8,7 secondes.
