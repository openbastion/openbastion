# ADR-0231 — Une politique se retire par l'API et l'écran ; retirer un refus demande un second facteur

**Statut** `Accepté, mis en œuvre` · 24 décembre 2026. Accepté par avance par le propriétaire le même jour : « Rédiger l'ADR pour retirer une politique. Tu l'implémentera automatiquement avec fusion automatique si tout est vert ».

**Contexte** — GAP-017, question 4 d'ADR-0225. Relevé dans le code le 24 décembre 2026 :

- `PolicyRepository` ne sait que créer et lire. Une politique créée par erreur reste, et un `deny` l'emporte sur tout `allow` ajouté ensuite : seul un accès SQL à la base l'enlève, hors du produit et hors de l'audit.
- Un accès donné par un `allow` ne se reprend qu'en ajoutant un `deny`, plus large que nécessaire et tout aussi définitif. Les politiques s'accumulent.
- Les deux retraits ne se valent pas. Retirer un `allow` **prend** un accès ; retirer un `deny` en **rend** un, souvent celui qu'un incident a fait couper.
- Deux administrateurs qui se refusent l'un l'autre le droit au même instant passent tous deux : la vérification du droit et l'écriture ne sont pas liées. Le retrait ajouterait d'autres façons de n'avoir plus personne qui puisse créer une politique.

ADR et invariants touchés : ADR-0017 (l'audit ne retarde pas une coupure), ADR-0097 et ADR-0229 §9 et §10 (second facteur lié au geste, audit avant l'effet), ADR-0114 (droit d'administrer les politiques), ADR-0191, ADR-0223 (sessions réévaluées), ADR-0225. Policy `data-protection` : aucune donnée n'est effacée.

**Décision**

1. **Une politique se retire, elle ne se modifie pas.** `POST /policies/{policyId}/withdraw`, corps `{reason, proof?}`, rend `200` et la politique retirée. Changer une politique reste en créer une autre, puis retirer la première : chaque étape a son auteur et son événement.
2. **Le retrait a son propre droit** : `authz:policy:withdraw` sur `authz:policy-admin`, **en plus** de `authz:policy:create`. Retirer un `deny` peut autant que créer un `allow`. L'amorçage ne le donne pas : l'administrateur se crée la politique. Sans ces droits, `403`, et rien ne dit si la politique existe. Ce refus est écrit à l'audit.
3. **L'auteur du retrait garde ses deux droits, et l'on ne peut pas en sortir à deux.** Un retrait qui lui ôterait l'un des deux est refusé, `409 locks_author_out`. Il reste donc toujours quelqu'un qui peut créer et retirer, et jamais zéro politique : l'amorçage, qui n'agit que sur une base vide, ne peut pas rejouer. Les droits sont vérifiés une seconde fois sous un verrou de transaction que prennent tous les retraits et toutes les créations de `deny`.
4. **Un motif est obligatoire**, dans les bornes d'ADR-0224 et d'ADR-0229 : 10 caractères au moins une fois les espaces de bord retirés, 256 octets au plus, sans caractère de contrôle.
5. **Retirer un `allow` est une coupure.**
   - Pas de second facteur ; l'événement d'audit est écrit, dû, dans la même transaction, puis envoyé jusqu'à acceptation (ADR-0225 §9) : l'audit en panne ne retarde rien.
   - Le Session Broker est prévenu par la même boîte d'envoi (ADR-0223 §4) : les sessions que cette politique permettait sont coupées à leur réévaluation.
6. **Retirer un `deny` rend un accès.**
   - Un second facteur, à chaque fois, lié à l'auteur, à cette politique et à ce motif : la première demande reçoit `428` et un défi, la même demande avec `proof` agit. Les échecs comptent contre l'auteur (ADR-0181).
   - Puis l'événement est accepté par l'Audit Service **avant** la validation de la transaction. Sans audit : `503`, et le refus tient toujours. La preuve est alors consommée ; il en faut une autre.
   - Sans second facteur dans l'installation, ou pour cet auteur : `403`, et le `deny` reste.
7. **C'est Authorization qui exige la preuve, pas la Gateway.** Elle la fait vérifier par Authentication, `POST /auth/v1/internal/policy-proof`, ouverte au seul certificat `authorization`. Une Gateway compromise ne peut pas s'en passer. Authorization reçoit `AUTHENTICATION_URL` ; elle n'en a besoin ni pour démarrer, ni pour décider, ni pour créer.
8. **Rien n'est effacé.** Dans une seule instruction SQL, la ligne quitte `policies` pour `policies_withdrawn`, avec l'auteur, la date et le motif. Aucune décision ne lit cette table, et aucun réplica d'une version antérieure n'applique une politique retirée, ce qu'une colonne « retirée » n'aurait pas assuré. La même politique peut être créée à nouveau, sous un autre identifiant.
9. **Le retrait s'essaie d'abord.** `POST /policies/simulate` prend `withdraw`, l'identifiant d'une politique en vigueur, **ou** `policy`. Même droit de lecture, même réponse, même audit : `refusal` (dont `not_found`), la politique qui fait déjà la même chose (`redundant` : la retirer ne changerait rien), les politiques contraires (ce que le `deny` retenait), et la réponse avant et après.
10. **Dans l'Admin UI**, un bouton « Retirer » sur chaque politique, grisé sans la capacité `policies.withdraw`. Il ouvre une confirmation qui montre l'essai, dit si un accès est pris ou rendu, demande le motif, puis, pour un `deny`, le second facteur.
11. **Événement** : `authz.policy_withdrawn`, avec les détails d'une création et le motif.

```mermaid
sequenceDiagram
    participant G as Gateway
    participant Z as Authorization
    participant I as Authentication
    participant U as Audit Service
    participant B as Session Broker
    G->>Z: withdraw (identite et roles du jeton, motif, preuve ?)
    Z->>Z: droits, politique, l'auteur garde les siens
    opt deny
        Z->>I: policy-proof (auteur, politique, motif, preuve ?)
        I-->>Z: 428 et defi, ou 204
    end
    Z->>Z: verrou, droits verifies a nouveau, ligne deplacee
    alt deny
        Z->>U: authz.policy_withdrawn, puis validation
    else allow
        Z->>Z: evenement du et changement d'acces, puis validation
        Z-->>U: evenement, jusqu'a acceptation
        Z-->>B: reevaluate-sessions
    end
```

**Refus**

| Cas | Réponse |
|---|---|
| Motif absent ou hors bornes, champ inconnu, corps de plus de 64 Kio | `400` |
| Un des deux droits manque | `403` |
| Second facteur absent de l'installation, non enrôlé, refusé | `403` `second_factor_unavailable`, `second_factor_not_enrolled`, `second_factor_refused` |
| Politique inconnue, ou déjà retirée | `404 no_such_policy` |
| L'auteur perdrait un de ses droits | `409 locks_author_out` |
| Second facteur à fournir | `428` et le défi |
| Trop d'échecs de second facteur | `429 second_factor_locked`, `Retry-After` |
| Audit muet pour un `deny`, Authentication ou base muettes | `503`, rien n'est retiré |

**Conséquences**

- (+) Une erreur se corrige dans le produit, avec un auteur, un motif et un événement. Un incident clos rend l'accès sans SQL.
- (+) Deux administrateurs ne peuvent plus se sortir l'un l'autre au même instant, à la création d'un `deny` comme au retrait.
- (−) **Sans second facteur, un `deny` ne se retire toujours pas** : il n'y a pas de commande de secours. Seul SQL le fait, comme avant.
- (−) Créer un `allow` ne demande toujours pas de second facteur, alors qu'il donne aussi un accès. Le contrat de `POST /policies` est public ; l'exiger est une autre décision.
- (−) `policies_withdrawn` ne se lit par aucune route. L'audit dit qui, quand, quoi et pourquoi.
- (−) L'effet d'un retrait sur une session ouverte arrive à sa réévaluation : aussitôt si le Broker répond, au balayage sinon (60 s par défaut).
- (−) Le verrou ne lie que les réplicas de cette version. Pendant une mise à jour progressive, un réplica antérieur crée encore un `deny` sans lui.
- (−) La garde porte sur l'auteur du geste. Si son compte est ensuite désactivé, plus personne n'a peut-être le droit : ADR-0229 empêche d'agir sur soi, pas de désactiver le dernier.
- (−) Une dépendance de plus d'Authorization vers Authentication : quand elle est muette, aucun `deny` ne se retire.

**Vérifications exigées avant `Accepté, mis en œuvre`**

- Un `deny` ne part pas sans preuve, ni avec la preuve d'un autre geste, d'un autre motif ou d'une autre politique, ni deux fois avec la même ; ni quand l'audit est arrêté.
- Un `allow` part, l'audit arrêté ; son événement arrive une fois, et le Broker est prévenu.
- Deux administrateurs qui se retirent mutuellement leur droit en même temps : un seul passe, sur PostgreSQL.
- Seul le certificat `authorization` ouvre `policy-proof` ; l'identité vient du jeton.
- Le parcours entier sur processus réels, mTLS et PostgreSQL ; chaque garde tuée par une mutation.

**Alternatives envisagées**

- **`DELETE /policies/{id}`** : le motif et la preuve seraient dans un corps que beaucoup d'intermédiaires jettent, et le nom promettrait un effacement.
- **Une colonne `withdrawn_at`** : chaque lecture devrait l'exclure ; une seule oubliée, ou un réplica de la version précédente, rendrait un accès retiré.
- **Désactiver puis réactiver** : réactiver un `allow` donne un accès, et demanderait les mêmes règles que créer. Créer suffit.
- **Le second facteur pour les deux effets** : retarder une coupure pour prouver qui coupe est ce qu'ADR-0017 refuse.
- **La preuve vérifiée par la Gateway** : elle serait la seule à dire qu'une preuve a eu lieu.
- **Une approbation par une seconde personne** : utile pour un `deny` d'incident, mais une installation à un administrateur ne pourrait plus rien retirer. À décider à part.
- **Une commande CLI sans second facteur** (comme ADR-0229 §11) : le certificat `admin-cli` n'atteint pas Authorization aujourd'hui ; lui ouvrir la racine des droits est une autre décision.
