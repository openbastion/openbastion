# ADR-0233 — Une connexion RDP que l'opérateur quitte ne se ferme qu'une fois la session Windows ouverte

**Statut** `Accepté, mis en œuvre` · proposé et accepté le 25 décembre 2026 par le propriétaire du projet (« Passe l'ADR-0232 à Accepté »). Il portait alors le numéro 0232, pris entre-temps sur `main` par un autre ADR.

**Contexte** — Sur Windows Server 2022, une session Windows peut rester entièrement noire pour toutes les connexions suivantes, jusqu'à sa fermeture. C'est ce qui faisait échouer par intermittence `TestRDPWindows_Clipboard` puis `TestRDPWindows_ScreenThroughTheGraphicsPipeline` : 9 jobs sur 151 en 2022, 0 sur 38 en 2019, d'après les journaux de CI.

La cause est mesurée par `TestRDPWindows_EarlyCloseLeavesTheSessionUsable`, sur de vrais Windows Server 2022, dans un ordre tiré au hasard : une connexion fermée **avant** que Windows annonce que la session de l'utilisateur est ouverte (Save Session Info, reçu 300 ms après la première image en médiane, 1 560 ms au plus sur 290 mesures).

| Fermeture de la première connexion | [Run 51716595773](https://github.com/openbastion/openbastion/actions/runs/51716595773), 1 invité | [Run 51726654240](https://github.com/openbastion/openbastion/actions/runs/51726654240), 4 invités | [Run 51736818646](https://github.com/openbastion/openbastion/actions/runs/51736818646), 3 invités |
|---|---|---|---|
| Avant l'annonce, redimensionnement en cours | 15 noires sur 69 | 54 sur 220 | 52 sur 162 |
| Avant l'annonce, sans redimensionnement | 1 sur 73 | 11 sur 219 | 13 sur 165 |
| Après l'annonce, redimensionnée à l'ouverture | 0 sur 71 | 0 sur 219 | 0 sur 163 |
| Après l'annonce, redimensionnement en cours | 0 sur 70 | 0 sur 219 | 0 sur 161 |

Toutes connexions confondues : 198 noires sur 1 118 fermées avant l'annonce, 0 sur 1 457 fermées après. Un neuvième invité s'est éteint au 26e cycle, cause inconnue, sans écran noir dans les cas garantis ; il n'est pas compté, faute de totaux. Le redimensionnement seul n'est donc pas la cause ; il rend la panne bien plus fréquente. Se reconnecter 20 s, changer de taille ou envoyer Ctrl+Alt+Suppr ne rend pas l'écran ; fermer la session Windows, si.

Un opérateur peut la provoquer : le navigateur demande sa taille dès l'ouverture (ADR-0095), et fermer ou recharger l'onglet à cet instant ferme la connexion au pire moment.

**Décision**

1. Quand c'est **l'opérateur** qui part (onglet fermé, réseau perdu côté navigateur, affichage impossible), le relais appelle `ScreenLeaver.Leave` avant de fermer la cible. Le moteur RDP attend l'annonce de Windows, au plus jusqu'à 5 s après l'ouverture. Une session plus ancienne se ferme sans attendre.
2. Pendant cette attente, rien n'agit sur la cible : saisie, secret du Vault, texte du presse-papiers et nouvelle taille sont refusés. Les images reçues sont jetées, ni montrées ni enregistrées.
3. Une révocation ou une expiration coupe toujours la cible **aussitôt**, y compris pendant cette attente (ADR-0018). Un enregistrement perdu et une entrée invalide aussi.
4. Les connexions à un même compte Windows (certificat épinglé et utilisateur, sans tenir compte de la casse) **s'ouvrent l'une après l'autre** : la suivante attend que la session de la précédente soit annoncée, que celle-ci soit finie ou que ses 5 s soient passées, et 10 s au plus en tout. Windows donne en effet la session à la nouvelle connexion et évince la précédente. Une session révoquée pendant l'attente n'atteint jamais la cible.

Aucune route, aucun message, aucune table ni variable ne change.

**Conséquences**

- (+) Départ simple de l'opérateur : 0 noire sur 382, contre 106 sur 382 pour la même fermeture sans attente, sur les mêmes sept invités.
- (+) Onglet rechargé : le point 1 seul ne suffisait pas, 52 noires sur 217 dans le même run, toutes évincées avant l'annonce. Avec le point 4 : 0 sur 165 (run 51736818646), alors que la fermeture sans attente y laissait encore 52 noires sur 162.
- (+) 35 mutations du code, toutes tuées, dont une après un test ajouté.
- (−) Une **révocation**, une expiration, un enregistrement perdu, un arrêt du proxy ou une coupure réseau vers la cible, dans les premiers instants, peuvent toujours laisser la session noire. La garantie de coupure immédiate passe avant. Remède : fermer la session Windows de l'utilisateur.
- (−) La file du point 4 est propre à un processus : deux répliques du proxy ne se voient pas. Un client RDP qui n'est pas OpenBastion non plus.
- (−) Une rafale de rechargements peut dépasser les 10 s : la connexion suivante s'ouvre alors quand même. Une panne d'écran est préférée à un compte bloqué.
- (−) Ce qui s'affiche entre le départ et la fermeture, 5 s au plus, n'est pas enregistré. L'opérateur ne le voit pas et ne peut rien envoyer.
- (−) Une cible qui n'annonce jamais la session coûte ces 5 s à qui part tôt, ou à la connexion suivante ouverte aussitôt.
- (−) L'annonce est arrivée 3 043 ms au plus après l'ouverture, sur sept invités. Une toute première ouverture de session plus lente que 5 s n'est pas mesurée.

**Alternatives envisagées**

- **Attendre aussi avant une révocation** : écarté, ce serait affaiblir ADR-0018.
- **Ne corriger que le test** : écarté, un opérateur rencontre la même panne.
- **Retarder le premier redimensionnement jusqu'à l'annonce** : insuffisant, 25 connexions sur 457 fermées sans redimensionnement ont aussi laissé la session noire.
- **Fermer la session Windows à la place de l'utilisateur** : écarté, il perdrait son travail en cours.
- **Refuser la seconde connexion au lieu de la retenir** : écarté, recharger un onglet doit marcher.
