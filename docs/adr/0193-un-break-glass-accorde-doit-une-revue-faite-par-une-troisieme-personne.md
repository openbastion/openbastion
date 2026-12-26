# ADR-0193 — Un break-glass accordé doit une revue, faite par une troisième personne

**Statut** `Accepté` · 10 décembre 2026 · referme la limite « pas de revue obligatoire après l'incident » d'ADR-0011 (`docs/security/known-limitations.md`, ligne du break-glass). Accepté par Bony Kiss le 10 décembre 2026 (« Oui, ADR-0193 accepté »).

**Contexte** — Depuis ADR-0011, un break-glass attend l'approbation d'une autre personne. ADR-0011 l'écrit pourtant : « une approbation à deux ne remplace pas la revue après l'incident ». Deux complices, ou un approbateur trop complaisant, obtiennent une session qui peut tourner sans enregistrement (ADR-0009). Personne n'est ensuite tenu de regarder ce qui s'est passé. Aujourd'hui, la seule défense est une consigne : relire `session.breakglass_*` après chaque usage. Rien ne dit qu'une revue manque, ni qui devait la faire.

Le Workflow Service (ADR-0126, ADR-0138) porte les approbations des sessions ordinaires. Il ne porte pas le break-glass, qui reste une transition gardée du Session Broker (ADR-0011). La dette de revue naît dans cette transition, donc elle vit au même endroit.

**Décision**

1. **Tout break-glass accordé doit une revue.** La dette naît au moment où la session devient `active` :
   - à l'approbation (ADR-0011, règle 6) ;
   - ou à la création, sous `BREAKGLASS_APPROVAL=disabled`. C'est là que la revue compte le plus, puisque personne n'a rien validé.

   Elle est écrite dans la même écriture atomique que l'octroi : aucune session break-glass ne devient active sans dette. Une demande rejetée ou périmée sans décision ne doit rien, puisque rien n'a été accordé. La dette existe que la dérogation d'enregistrement ait servi ou non : seul le proxy sait si elle a servi (`session.breakglass`), et la revue est justement le moment de le lire.

2. **La dette est sous le MAC de la ligne (ADR-0116).** `breakglass_review_owed`, `reviewed_by`, `reviewed_at` et `review_outcome` font partie des champs protégés. Ils sont ajoutés à la fin de la forme canonique, seulement quand la dette existe. Une ligne qui n'en a pas garde donc exactement la même forme qu'avant, et toutes les lignes existantes se vérifient sans ré-attestation.

   Ce que cela empêche : quelqu'un qui a la main sur la base ne peut ni effacer la dette, ni marquer une revue faite. La ligne ne se vérifierait plus, et le Broker refuse une ligne qui ne se vérifie pas (ADR-0116 §8).

3. **Une revue se fait après la fin de la session.** Elle n'est acceptée que lorsque la session n'est plus active : terminée, ou expirée, que l'expiration soit déjà écrite ou seulement constatée. On ne revoit pas un usage en cours.

4. **Une troisième personne, avec une autorité distincte.** Pour faire une revue, il faut une politique sur `breakglass-review:account:{accountId}`, avec l'action `session:review`. L'autorisation est refusée par défaut.
   - **Le relecteur n'est ni le demandeur ni l'approbateur.** Les identifiants sont comparés à ceux du jeton vérifié (ADR-0011, règle 4).
   - **Détenir la politique de demande ou d'approbation n'autorise pas à faire une revue**, et réciproquement.
   - **`breakglass-review:` rejoint les préfixes qui doivent être nommés (ADR-0191).** Un `allow` dont le motif ne commence pas par `breakglass-review:` n'accorde pas la revue, même s'il la couvre (`*`, `break*`). Ce point modifie la liste d'ADR-0191 ; une note datée y est ajoutée.

5. **La revue est une décision, auditée avant d'agir, prise une seule fois.**
   - **Corps** : `POST /sessions/{id}/review` avec `{"outcome": "justified" | "unjustified", "note": "…"}`. Le Gateway remplace l'identité par celle du jeton, comme pour `approve` (ADR-0011, règle 5).
   - **Note** : obligatoire, de 1 à 256 octets UTF-8, sans caractère de contrôle : la borne d'une valeur de détail de l'audit (ADR-0025). Elle va dans l'audit et n'est pas gardée dans la ligne.
   - **Audit avant d'agir** : `session.breakglass_reviewed` (`outcome`, `note`) est écrit avant que la ligne change. Si l'audit ne répond pas, la dette reste.
   - **Une seule fois** : le passage de la dette à la revue faite est une comparaison-échange. De deux revues simultanées, une seule gagne, et l'autre reçoit `409`.
   - **Refus audités** : un refus qui dit quelque chose de l'appelant (soi-même, approbateur, politique absente) est écrit en échec sous son nom.
   - **Réponses** :

     | Code | Cas |
     |---|---|
     | `200` | revue faite |
     | `400` | corps invalide |
     | `403` | appelant refusé |
     | `404` | session inconnue |
     | `409` | pas un break-glass accordé, revue déjà faite, session encore active |
     | `503` | une dépendance ne répond pas |

6. **Les revues dues se découvrent.** `GET /sessions?status=breakglass_review` liste les sessions dont la revue est due et que l'appelant pourrait revoir : session terminée, sans revue, pas la sienne, pas approuvée par lui, et une politique de revue sur le compte. Le comportement reprend celui de `pending_approval` (ADR-0012, ADR-0023) :
   - une page vide pour qui n'a aucune autorité ;
   - la plus ancienne fin en premier ;
   - chaque session servie est un événement `session.listed`, écrit avant que la page soit servie.

   La réponse d'une session porte `breakGlassReview` : `owed`, puis `reviewedBy`, `reviewedAt` et `outcome` une fois la revue faite.

7. **Une revue en retard se voit (incrément 2).** Après `BREAKGLASS_REVIEW_DUE_HOURS` (72 par défaut, de 1 à 720), le balayage du Broker écrit `session.breakglass_review_overdue`, sans acteur, une fois par session. Il prévient aussi par le webhook des approbateurs (ADR-0012), sous l'événement `breakglass.review_overdue`. L'Admin UI montre la file et le formulaire de revue (incrément 3).

8. **Une revue en retard ne bloque rien.** Un demandeur qui a des revues en attente peut toujours demander un break-glass. Bloquer l'urgence suivante parce que la revue de la précédente n'est pas faite retournerait le break-glass contre son objet (ADR-0009). L'obligation tient par la dette inaltérable, par l'alerte et par la file.

**Incréments**

1. **Incrément 1** : dette et revue.
   - Broker : domaine, forme canonique, migration, magasins mémoire et PostgreSQL, service, HTTP.
   - Préfixe nommé dans l'Authorization Service.
   - Routes de la Gateway et OpenAPI.
   - Test sur processus réels.
2. **Incrément 2** : alerte de retard.
3. **Incrément 3** : Admin UI.

**Conséquences**

- (+) Un break-glass ne peut plus passer sans qu'une troisième personne en rende compte, ou sans que son absence se voie. La dette ne s'efface pas sans laisser de trace, même par quelqu'un qui a la main sur la base.
- (+) Aucune ligne existante n'est réécrite. La forme canonique ne change que pour les lignes qui portent une dette : un test fige l'empreinte et le MAC d'une ligne sans dette, calculés par le code d'avant cet ADR.
- (+) **Prouvé, et mesuré (incrément 1)** :
  - tests du Broker sur le domaine, l'application, les deux magasins (mémoire et PostgreSQL 16 réel) et HTTP ; tests de la Gateway et d'Authorization ;
  - un sous-test sur huit processus réels (`TestBreakGlassApproval_…`) : la dette après l'approbation, `409` tant que la session tourne, la file, les refus du demandeur, de l'approbateur et d'un tiers, un corps qui nomme son relecteur (`400`), la revue sous le nom vérifié, `409` à la seconde. Rouge mesuré sans la route de la Gateway (`404`) ;
  - sans le préfixe nommé, les deux tests d'Authorization échouent ;
  - 26 mutations sur 26 tuées. Deux survivaient d'abord. La première : un relecteur retiré de la fin signée, que le test de couverture laissait passer parce qu'il sautait les changements sans effet sur l'encodage ; le test est corrigé. La seconde : une re-vérification en Go de la file PostgreSQL, redondante avec le SQL sur des colonnes signées ; elle est retirée.
- (−) **Les break-glass accordés avant cette version ne doivent rien.** Le passé n'est pas re-qualifié, puisqu'une ligne ne change pas sans nouvelle révision. Leur revue reste la consigne d'aujourd'hui.
- (−) **Trois personnes, pas trois humains.** Comme pour ADR-0011, les identifiants sont comparés, pas les personnes. Deux comptes tenus par le même humain restent la limite d'hygiène des identités.
- (−) **La revue est une déclaration, pas une preuve d'examen.** Le relecteur peut écrire `justified` sans avoir regardé l'enregistrement. L'audit dit qui l'a déclaré et quand ; il ne dit pas avec quel soin.
- (−) **Un relecteur qui détient aussi la politique de lecture d'enregistrement voit la session.** C'est voulu : on ne revoit pas sans regarder. Chaque lecture reste un événement (ADR-0021, ADR-0022).
- (−) **Pas de quorum.** Un seul relecteur suffit, comme un seul approbateur (ADR-0011).
- (−) **Une dette effacée en SQL sort de la file.** La ligne ne se vérifie plus, donc elle ne sera jamais lue, revue ni décidée. Mais la file, qui filtre sur `breakglass_review_owed` en SQL, ne la montre plus : l'effacement se voit à la prochaine lecture de la session, pas dans la file. Un champ de revue écrit sur une ligne encore due fait, lui, refuser la file entière (`503`), plutôt que de la servir incomplète. Contre-mesure indépendante : chaque octroi est un `session.breakglass_approved` (ou `session.create`) dans la chaîne d'audit, qu'on peut rapprocher de `session.breakglass_reviewed`.

**Alternatives envisagées**

- *Bloquer la demande suivante tant qu'une revue est en retard* : rejeté (point 8). Cette option pourra être une politique optionnelle plus tard, jamais un défaut.
- *Une table de revues à part, hors du MAC* : rejeté. Effacer une ligne de cette table effacerait la dette sans laisser de trace.
- *Une nouvelle version complète de la forme canonique* : rejeté. Il faudrait ré-attester toutes les lignes, et deux formes coexisteraient. La fin facultative laisse intactes les lignes existantes, et reste non ambiguë : une ligne avec dette est strictement plus longue qu'une ligne sans.
- *Déduire la dette des champs existants (`decided_at`, statut)* : impossible. Sous `BREAKGLASS_APPROVAL=disabled`, un break-glass accordé puis expiré et une demande périmée sans décision ne se distinguent par aucun champ fiable : même statut, aucun décideur, et `after_use_owed` s'efface une fois le Vault prévenu.
- *Confier la revue au Workflow Service* : rejeté pour cet incrément. Le break-glass n'y passe pas (ADR-0011), et la revue suit la session là où elle vit. Ce choix est à rouvrir si le break-glass y migre.
- *Laisser l'approbateur faire la revue* : rejeté. C'est la personne dont la revue doit pouvoir contester la décision.

**Note du 10 décembre 2026 (incrément 2, alerte de retard)** — Le point 7 est mis en œuvre :
- `BREAKGLASS_REVIEW_DUE_HOURS` (72 par défaut, de 1 à 720) ; le délai court depuis la fin : terminaison, expiration par le balayage, ou échéance accordée.
- La comptabilité de l'alerte vit dans deux colonnes **hors du MAC** (migration 011), comme `expiry_audited` d'ADR-0034. Une réplique réclame l'alerte dans une transaction (`FOR UPDATE SKIP LOCKED`), l'écrit à l'audit (sans acteur ; `requested_by`, `approved_by` s'il existe, `due_hours`), la note, puis prévient le webhook (`breakglass.review_overdue`). Une alerte réclamée et pas écrite est reprise après la grâce du balayage. La session est relue avant l'écriture : revue entre-temps, ou ligne invérifiable, elle n'écrit rien.
- Une ligne qui ne se vérifie pas est réclamée sans rien à écrire : une dette forgée ne déclenche pas d'alerte, et ne bloque pas la tête de la file des alertes.
- Limites : quelqu'un qui écrit en base peut faire taire une alerte en posant sa comptabilité ; la dette, sous le MAC, reste dans la file des relecteurs. L'alerte ne se répète pas. ~~L'alerte elle-même n'est pas éprouvée sur processus réels, faute d'horloge réglable dans le Broker et avec un délai d'au moins une heure : elle l'est par l'application et les deux magasins (dont PostgreSQL réel) ; le réglage, lui, l'est sur le vrai binaire.~~ Refermée le 23 décembre 2026 (note ci-dessous).

**Note du 10 décembre 2026 (incrément 3, Admin UI)** — La fin du point 7 est mise en œuvre :
- Capacité `sessions.reviewBreakGlass` au catalogue d'ADR-0131 (`breakglass-review:account:`, action `session:review`, préfixe) : distincte de `sessions.approve`, qui ne la couvre pas, ni l'inverse. Comme les autres préfixes à nommer, un `allow` sur `*` ne la fait pas apparaître (ADR-0191).
- Sessions, onglet `Revues d'urgence` (`/sessions/reviews`, ADR-0137), présent pour cette seule capacité : la file, puis un formulaire sans conclusion présélectionnée, dont la note est contrôlée comme le Broker la contrôle (octets UTF-8, caractères de contrôle). Le corps ne porte que `outcome` et `note`. Un `409` ferme le formulaire et relit la file.
- Limite : pendant le chargement des capacités, la page reste visible (ADR-0131) et peut lire la file une fois ; le Broker répond une liste vide, sans audit, à qui n'a pas de politique de revue.

**Note du 23 décembre 2026 (l'alerte de retard n'était jamais écrite)** — Le Broker envoyait les détails `requestedBy`, `approvedBy` et `dueHours`. L'Audit Service n'admet que `a-z 0-9 _ .` dans une clé de détail (ADR-0025) et répondait `400` : l'alerte restait réclamée sans être écrite, et le webhook, prévenu seulement après l'écriture, ne partait jamais. Les clés sont `requested_by`, `approved_by` et `due_hours`. Les champs JSON du webhook (`requestedBy`…) sont un autre contrat et ne changent pas. La décision (point 7) est inchangée. L'alerte est maintenant éprouvée sur un Broker, un Audit Service et un PostgreSQL réels, avec des sessions signées dont la fin est déjà passée (`test/integration/breakglass_review_overdue_test.go`).
