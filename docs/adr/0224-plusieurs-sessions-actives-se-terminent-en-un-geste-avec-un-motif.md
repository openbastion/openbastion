# ADR-0224 — Plusieurs sessions actives se terminent en un geste, avec un motif et un résultat par session

**Statut** `Accepté, mis en œuvre` · proposé et accepté le 23 décembre 2026 par le propriétaire du projet (« Accepter ADR-0224 »), avec les trois propositions de fin de document. Serveur et Admin UI livrés le même jour.

**Contexte** — GAP-015. Un responsable qui doit couper plusieurs sessions (compte compromis, départ, incident sur une cible) les termine une par une dans l'Admin UI.

Relevé dans le code le 23 décembre 2026 :

- `DELETE /sessions/{id}` coûte un jeton du budget d'actions : 10 d'un coup, puis 6 par minute par défaut (ADR-0016, ADR-0017). **Trente sessions prennent plus de trois minutes**, pendant lesquelles elles restent ouvertes. ADR-0017 a noté cette limite et renvoyé la question au jour où le besoin apparaîtrait.
- Le même budget sert à `connect`, `approve` et `reject` : couper dix sessions empêche ensuite d'approuver une urgence.
- **Aucun motif n'est demandé ni gardé.** L'audit dit qui a coupé, pas pourquoi, et rien ne relie les coupures d'un même incident.
- La liste existe déjà : `GET /sessions/search?status=active` (ADR-0080, ADR-0198), 50 sessions par page.

Invariants touchés : ADR-0016 (budget), ADR-0017 (qui termine, et l'audit d'une réduction d'accès), ADR-0018 (couper avant d'écrire), ADR-0044 (dette de rotation), ADR-0046 (toutes les instances), ADR-0116 (lignes attestées), ADR-0212 (champs servis par le journal).

**Décision**

1. **Une route de plus : `POST /sessions/terminate`**, corps `{ "sessionIds": [...], "reason": "..." }`.
   - De 1 à 50 identifiants, sans doublon : une page de la liste.
   - Motif obligatoire : au moins 10 caractères une fois les espaces de bord retirés, au plus 256 octets (la borne d'un détail d'audit), sans caractère de contrôle.
   - Champ inconnu, borne dépassée ou doublon : `400`, et rien n'est terminé.
   - `DELETE /sessions/{id}` ne change pas, et reste sans motif : son contrat est public.
2. **Des identifiants, jamais un filtre.** « Toutes les sessions de ce compte » n'est pas accepté : la personne coupe ce qu'elle a vu et coché, pas ce qui s'est ouvert depuis.
3. **Chaque session suit le chemin d'ADR-0017 et d'ADR-0018, sans raccourci** : ligne attestée, droit de l'appelant (demandeur, ou `session:terminate` sur `session-terminate:account:{id}`), état, révocation chez toutes les instances du proxy, compare-and-swap, dette de rotation. Aucun droit « de masse » n'est créé, et l'identité vient du jeton.
4. **Pas de tout ou rien.** Un refus ou une panne sur une session n'empêche pas de couper les autres. La réponse est `200` dès que le lot a été traité, avec un `batchId` et un résultat par identifiant, dans l'ordre reçu :

   | Résultat | Sens | Équivalent `DELETE` |
   |---|---|---|
   | `terminated` | coupée | `200` |
   | `forbidden` | pas le droit, quel que soit l'état | `403` |
   | `not_found` | inconnue | `404` |
   | `not_active` | déjà finie, ou finie par quelqu'un d'autre | `409` |
   | `unavailable` | rien n'est confirmé ; la session reste active | `503` |
   | `revocation_pending` | terminée au Broker, mais la révocation partagée du terminal web a échoué à la Gateway | `503` |

   Un `200` ne dit donc pas que tout est coupé : c'est écrit au contrat, et l'interface compte les échecs. Un résultat ne porte ni compte, ni demandeur, ni cause technique.
5. **Bornes de travail.** Huit sessions à la fois, 15 s au plus par révocation, 60 s pour le lot : ce qui n'a pas commencé à temps revient `unavailable`. Le lot continue si le navigateur se ferme. Renvoyer le même lot est sans danger : ce qui est coupé répond `not_active`.
6. **Le budget suit le coût (ADR-0016).** Un lot coûte **un jeton par tranche de 10 sessions entamée**, dans le seau d'actions existant : un jeton avant de lire le corps, le reste avant d'appeler le Broker. Un lot de 50 coûte 5 jetons ; avec les défauts, 100 sessions partent d'un coup, puis 60 par minute. Un lot ne coûte jamais plus que la capacité du seau, pour rester possible avec un réglage strict. Budget insuffisant : `429`, rien n'est terminé.
7. **Un événement par session, pas un par lot.** `session.terminate` garde son sens (succès ou échec, au nom de l'appelant) et gagne deux détails : `reason` et `batch_id`, tiré au hasard par le Broker. Le rapport d'activité (ADR-0160) compte donc comme avant. L'événement reste émis **après** la coupure, au mieux : une panne de l'audit n'empêche pas de réduire un accès (ADR-0017, règle 4). Les `404` et `409` n'écrivent toujours rien.
8. **Le motif se lit dans le détail d'un événement du journal.** ADR-0212 ne sert aucun détail. La liste blanche passe en version 2 et ajoute `terminationReason` et `terminationBatchId`, au détail seulement et pour `session.terminate` seulement. Un motif que personne ne peut relire ne servirait à rien.
9. **Admin UI**, sur la liste d'ADR-0198 :
   - une case par ligne et une case pour la page affichée, jamais pour « toutes les pages » ;
   - la sélection se vide quand la recherche ou la page change ;
   - la confirmation donne le nombre, les comptes touchés et les sessions break-glass, et demande le motif, avec un avertissement : ne pas y écrire de secret ;
   - ensuite, un résultat par session ; seules les `unavailable` restent cochées, pour réessayer.

```mermaid
sequenceDiagram
    participant U as Admin UI
    participant G as API Gateway
    participant B as Session Broker
    participant Z as Authorization
    participant P as Proxys (toutes les instances)
    participant A as Audit Service
    U->>G: POST /sessions/terminate (ids, motif)
    G->>G: budget, 1 jeton par tranche de 10
    G->>B: ids, motif, identite et roles du jeton
    loop chaque session, 8 a la fois
        B->>Z: session:terminate, sauf pour le demandeur
        B->>P: revoke-session
        P-->>B: 200 de chaque instance
        B->>B: terminated (compare-and-swap)
        B->>A: session.terminate (motif, batch_id)
    end
    B-->>G: un resultat par session
    G->>G: revocation des terminaux web
    G-->>U: batchId et resultats
```

**Vérifications exigées avant `Accepté, mis en œuvre`**

- Processus réels, deux instances du proxy SSH : un lot de trois sessions dont une sans droit ferme les deux shells permis ; la troisième reste ouverte, son refus est audité.
- Un corps qui porte `callerId` ou des rôles : `400`, rien n'est terminé.
- Une instance du proxy arrêtée : `unavailable`, sessions actives ; le même lot aboutit à son retour.
- Deux lots simultanés sur les mêmes sessions : une seule coupure et un seul événement de succès par session.
- Client déconnecté en cours de lot : le lot se termine.
- Audit arrêté : les sessions sont coupées.
- Budget : 50 sessions coûtent 5 jetons ; un lot refusé en `429` n'atteint pas le Broker.
- Journal : le motif sort au détail d'un `session.terminate`, jamais dans la liste ni pour une autre action.
- Durée mesurée d'un lot de 50, proxys répondant puis muets. Mutations sur chaque garantie.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre. Attendu : trente sessions coupées en un appel et trois jetons.
- (−) **Un jeton volé coupe plus vite** : 100 sessions d'un coup au lieu de 10, dans les limites de ses politiques. C'est un déni d'accès, pas une élévation ; remède : politiques étroites et révocation du jeton.
- (−) Un appelant sans droit peut faire écrire 100 refus à l'audit d'un coup au lieu de 10, puis 60 par minute.
- (−) **Un motif peut se perdre** : si l'audit est en panne au moment de la coupure, l'événement manque, motif compris. La dette d'événement d'ADR-0223 n'est pas reprise : sa table n'est pas signée, et un acteur y serait falsifiable.
- (−) Le motif est un texte libre dans une chaîne qui ne s'efface pas : un secret ou une donnée personnelle qu'on y écrit y reste.
- (−) Couper une session n'empêche pas d'en rouvrir une. Pour cela, il faut retirer le droit ou désactiver le compte (ADR-0223).
- (−) La sélection s'arrête à une page de 50, et la liste n'est pas exhaustive (ADR-0198).
- (−) Si la connexion se perd, la personne ne reçoit pas les résultats : elle relit la liste.
- (−) Les bornes du point 5 sont choisies, pas mesurées.

**Alternatives envisagées**

- **L'Admin UI enchaîne des `DELETE`** : aucun contrat nouveau, mais le budget bloque au dixième, sans motif ni lien entre les coupures.
- **Relever `SESSION_ACTION_BURST`** : possible aujourd'hui, mais relâche aussi `connect` et `approve`, et demande un redémarrage en plein incident.
- **Couper par filtre** (compte, demandeur) : plus rapide, mais coupe des sessions que personne n'a vues. Pourra faire l'objet d'un autre ADR.
- **Tout ou rien** : une session injoignable laisserait les autres ouvertes.
- **Écrire l'audit avant de couper**, comme le proposait l'analyse : contredit ADR-0017 ; une panne de l'audit garderait les accès ouverts.
- **Un traitement asynchrone avec suivi** : une table, un état et une route de plus pour 50 sessions.
- **Un seul événement pour le lot** : fausserait le rapport d'activité et cacherait quelles sessions ont résisté.

**Décidé par le propriétaire le 23 décembre 2026**

| Question | Réponse |
|---|---|
| Un lot coûte-t-il un jeton par tranche de 10 sessions ? | oui ; un jeton par session garderait la lenteur actuelle |
| Le motif se lit-il dans le détail du journal (ajout à la liste blanche d'ADR-0212) ? | oui ; sinon il n'est lisible que dans la chaîne elle-même |
| Faut-il redemander un second facteur avant de couper un lot ? | non : l'action réduit des accès, et un incident ne doit pas attendre un code |

## Mise en œuvre — 23 décembre 2026, partie serveur

Points 1 à 8 livrés. Les vérifications exigées sont passées sur processus réels (`TestSessionTerminateBatch_AcrossRealProcesses`), avec deux instances du proxy SSH.

**Mesuré** (conteneur cloud, magasins en mémoire, sessions SSH sans connexion ouverte) : un lot de 50 prend 28 et 42 ms quand les deux proxys répondent (2 mesures), et 30,0 s quand l'une des instances est figée (1 mesure) : les 50 sessions reviennent `unavailable` et restent actives.

Choix renversables :

- **60 s pour le lot** : une session n'est plus commencée après 30 s, et chacune a 30 s au plus, dont 15 pour la révocation.
- **`Retry-After` d'un lot refusé** compte le jeton déjà pris : après ce délai, le lot entier passe.
- **Le motif n'est servi que s'il vient avec un lot.** Les coupures d'ADR-0223 portent aussi un détail `reason`, qui n'est pas un motif humain : il n'est pas servi.

**Limite.** La Gateway refuse une version du journal qu'elle ne connaît pas : pendant une mise à jour où elle et l'Audit Service diffèrent, `GET /audit/events` répond `503`.

## Mise en œuvre — 23 décembre 2026, Admin UI

Point 9 livré, dans « Sessions actives que vous pouvez consulter ». Le détail d'un événement de l'onglet Journal montre aussi le motif et le lot.

Choix renversables :

- **Une case n'est cochable que si la personne peut avoir le droit** : c'est sa session, ou `sessions.terminate` est ouvert pour au moins un compte. Le serveur décide ensuite compte par compte, d'où des lignes « Refusée ».
- **La liste est relue une fois après le lot**, à la même page : c'est une lecture auditée de plus.
- **Résultat inconnu** (réseau, `5xx`, réponse hors contrat) : l'écran dit que des sessions ont pu être coupées et garde le motif saisi, pour renvoyer le même lot.
