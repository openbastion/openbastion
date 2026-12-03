# ADR-0160 — Le premier rapport d'activité privilégiée est calculé sur la chaîne d'audit vérifiée

**Statut** `Accepté` · 3 décembre 2026 · proposé le 3 décembre 2026 (#358), accepté par le propriétaire du projet le 3 décembre 2026 (« Accepté »).

**Contexte**

- **Le manque, observé.**
  - La feuille de route met le Reporting en v0.0.2 (`docs/roadmap.md`, § 4).
  - Le backlog (§ 2.1) demande de « démarrer par des ADR et des contrats ».
  - L'onglet « Rapports » de l'écran Audit & conformité ne produit rien : son bouton est désactivé (`web/admin-ui/src/features/audit/AuditCompliance.tsx`), et le journal affiché est une maquette signalée comme simulée.
  - `GET /audit/events` figure dans `openapi.yaml`, mais la Gateway n'enregistre aucune route de ce nom (`NOTES_SANDBOX.md`, « Limite d'API constatée »).
  - Aujourd'hui, aucun exploitant ne peut obtenir une réponse chiffrée à la question « qu'est-ce qui s'est passé sur mes accès privilégiés le mois dernier ? ».
- **Les cadres déjà posés, sans contrat concret.**
  - ADR-0123 (`Proposé`) : toute projection d'audit publique est allowlistée, bornée, `no-store`, sous permission ressource + action. Aucune vue ne calcule de conformité ISO/SOC2/NIS2 sans catalogue de contrôles.
  - ADR-0128 (`Proposé`) : le risque et les anomalies relèvent d'un autre ADR. Le présent rapport ne calcule aucun score.
- **Le précédent qui fonctionne.**
  - ADR-0112 calcule une projection en lecture seule dans l'Audit Service, après avoir vérifié la chaîne, les ancres et chaque archive référencée.
  - ADR-0113 l'expose à l'Admin UI par une route Gateway, sous une permission dédiée.
  - ADR-0119 refuse d'exposer le verdict de `verify-chain`.
  - Le rapport reprend ce patron. Il n'invente aucune nouvelle frontière.
- **Les sources possibles.**
  - Les lignes `sessions` du Broker décrivent un état courant. Elles sont mutables, même attestées (ADR-0116) : une session ne garde que son dernier statut.
  - La chaîne d'audit est append-only, chaînée, ancrée hors de la base (ADR-0027, ADR-0028), et reste vérifiable après archivage (ADR-0032).
  - Les compteurs d'un rapport décrivent des faits passés : leur source est la chaîne.

**Décision**

1. **Le rapport.** Un seul rapport en incrément 1 : le *relevé d'activité privilégiée* sur une période fermée `[from, to)`. Ce sont des agrégats, sans liste nominative :
   - `by_action` : pour chaque nom d'action présent dans la période, le nombre d'événements réussis et en échec. Les noms d'action ne sont pas des secrets : ce sont les constantes des émetteurs, validées par `checkName`.
   - `sessions` : sessions créées, connectées, terminées et expirées, ventilées par protocole (`ssh`, `rdp`, `vnc`, `postgresql`…) quand l'événement porte `protocol` dans ses détails. Un événement sans `protocol` compte dans `unknown`, jamais dans un protocole deviné.
   - `approvals` et `break_glass` : demandes, approbations, refus et expirations.
   - `secret_use` : injections et collages, avec leur classement ADR-0112 (`completed`, `failed`, `outcome_unknown`) repris tel quel. Le rapport ne recalcule pas de classement.
   - `alerts` : alertes de session détectées et acquittées, par sévérité (ADR-0117).
   - `coverage` : `as_of`, `first_sequence` et `last_sequence`, nombre d'événements lus, `archived_months_included`. Le rapport le dit quand la période est vide : zéro événement n'est pas « rien à signaler ».
   - **Exclus** : identités d'acteurs, identifiants de comptes et de cibles, adresses, contenu des détails (hors `protocol`, `severity` et le classement ADR-0112), score de risque, verdict de conformité, verdict d'intégrité.
2. **Le calcul, dans l'Audit Service.**
   - L'Audit Service calcule le rapport, sans nouveau microservice. Le « Reporting Service » de la feuille de route n'est créé que si un rapport ultérieur l'exige (renversable).
   - Route interne : `POST /audit/v1/reports/privileged-activity`, corps `{from, to, actor_id}`. `POST` parce que la demande écrit un événement (§ 6), pas parce qu'elle crée une ressource.
   - Appelants : identités mTLS `admin-cli` et `api-gateway`. Toutes les autres sont refusées (`callers.go`).
   - `actor_id` est exigé de `api-gateway`, qui l'a tiré du jeton vérifié, comme pour l'acquittement d'une alerte (ADR-0117 § 8). Il est interdit à `admin-cli` : l'acteur y est l'identité mTLS elle-même.
   - L'Audit Service vérifie, avant de compter :
     - la chaîne : liens, HMAC, ancres et checkpoints ;
     - chaque archive dont la période recoupe `[from, to)`.
   - C'est le comportement d'ADR-0112 § 5 et § 7 : une chaîne non vérifiable ou une archive illisible rendent le rapport indisponible (`503`), jamais partiel.
   - La réponse ne contient aucun verdict d'intégrité (ADR-0119). Le rapport dit sur quelle plage de séquences il a été compté, pas que la chaîne « est saine ».
3. **Les bornes, refusées avant tout calcul.**
   - Paramètres :
     - `from` et `to` sont obligatoires, en RFC 3339 UTC ;
     - `from < to` ;
     - `to ≤ maintenant` : un rapport ne décrit pas l'avenir, et une période ouverte changerait d'une lecture à l'autre ;
     - la période dure 92 jours au plus.
   - Hors bornes : `400`.
   - Au-delà de 1 000 000 d'événements lus, le calcul s'arrête et répond `422 range_too_large`. Les deux bornes sont des valeurs de départ, à mesurer à l'incrément 2 avant d'être figées.
   - Réponse : `Cache-Control: no-store`, JSON uniquement. CSV et PDF sont des incréments ultérieurs.
4. **L'empreinte, pour qu'un rapport se vérifie hors ligne.**
   - `report_digest` vaut SHA-256 de la forme canonique du rapport : JSON aux clés triées, sans `report_digest`.
   - La forme canonique porte `first_sequence`, `last_sequence` et le hash de l'événement `last_sequence`.
   - Un auditeur muni de `admin-cli` vérifie la chaîne sur cette plage, recompte les événements et compare l'empreinte.
   - Le rapport n'a pas de signature propre : il n'introduit aucune nouvelle clé.
5. **L'exposition, par la Gateway.**
   - Route publique : `GET /reports/privileged-activity?from=…&to=…`.
   - La Gateway relaie uniquement `from` et `to`, et ajoute `actor_id` depuis le jeton vérifié. Le client ne fournit jamais l'acteur.
   - Autorisation (ADR-0114) : action `audit:activity-report:read` sur la ressource exacte `audit:activity-report:all`. Aucun rôle ne la reçoit implicitement.
   - Le compte `auditor` du seed la reçoit, comme il reçoit déjà la relecture (ADR-0070).
   - Écart avec ADR-0113, qui ne transmet aucune identité à l'Audit Service : ici l'Audit Service doit nommer le lecteur dans la chaîne. Le patron est celui d'ADR-0117, déjà accepté.
6. **La lecture d'un rapport est auditée : enregistrer ou refuser.**
   - L'Audit Service écrit `audit.activity_report.served` avant de répondre. L'émetteur est son propre certificat, l'acteur est `actor_id`. Les détails sont `from`, `to`, `report_digest` et `last_sequence`.
   - Si l'écriture échoue, il répond `503` et ne renvoie aucun rapport (ADR-0022 : servi seulement si enregistré).
   - Un refus de permission à la Gateway n'écrit rien dans cet incrément. Auditer ces refus exige un budget par identité (ADR-0020) : c'est une décision de l'incrément 3, à écrire ici avant d'être codée.
   - Différence avec ADR-0112, dont la projection n'écrit rien : la plage comptée n'est pas modifiée. L'événement de lecture s'ajoute après elle, à une séquence plus grande que `last_sequence`.
7. **Ce qui est refusé.**
   - Un rapport sans vérification préalable.
   - Un compteur extrapolé ou estimé.
   - Un protocole deviné.
   - Une période ouverte.
   - Un verdict de conformité ou d'intégrité.
   - Un relais générique vers les routes Audit.
   - Une route qui accepte d'autres paramètres que `from` et `to` : la Gateway valide strictement.

**Incréments**

1. Cet ADR. Le contrat public n'entre pas seul dans `openapi.yaml` : une route documentée sans code est l'écart déjà constaté pour `GET /audit/events`, et `.agents/rules/api-contracts.md` (règle 7) veut le contrat dans le même commit que le code. La route interne entre avec l'incrément 2, la route publique et le schéma `PrivilegedActivityReport` avec l'incrément 3.
2. Audit Service : calcul, bornes, empreinte, route interne. Tests unitaires et PostgreSQL réel, mesures de durée sur 100 000 et 1 000 000 d'événements.
3. Gateway et Authorization : route publique, permission, `actor_id` tiré du jeton, politique du seed.
4. Admin UI : l'onglet « Rapports » appelle la route, affiche la couverture et l'empreinte, et retire la mention simulée pour ce seul rapport.
5. Bout en bout sur processus réels : des sessions SSH réelles produisent les compteurs attendus. Une chaîne altérée donne `503`. Une archive retirée donne `503`.

**Validation exigée**

- **Classement** : chaque catégorie, `unknown` pour un protocole absent, période vide.
- **Bornes** : période inversée, future, trop longue, trop d'événements.
- **Refus fermés** : chaîne altérée, checkpoint ou archive illisible. Chaque cas donne `503` sans corps partiel.
- **Empreinte** : un événement ajouté ou retiré de la plage la change. Un recalcul indépendant dans `test/integration` la retrouve.
- **Autorisation** :
  - la ressource seule ne suffit pas, l'action seule non plus ;
  - `api-gateway` et `admin-cli` sont admis, toute autre identité mTLS est refusée.
- **Audit de lecture** : rapport non servi si l'écriture de l'événement échoue (`503`). `actor_id` refusé s'il vient de `admin-cli`, exigé s'il vient de `api-gateway`.
- **Divulgation** : la réponse ne contient aucun identifiant d'acteur, de compte, de cible ni d'adresse.
- **Contre-épreuves** : retirer la vérification préalable, le contrôle de `to`, la permission ou l'audit de lecture fait échouer un test nommé.

**Conséquences**

- (+) Le premier rapport réel remplace un onglet vide, sur une source vérifiable, sans nouvelle frontière : la route interne, la façade Gateway et la permission reprennent ADR-0112 et ADR-0113.
- (+) Un rapport se rapproche hors ligne de la chaîne par son empreinte et sa plage de séquences.
- (−) Le rapport compte des événements, pas des sessions. Une session sans événement terminal (proxy tombé) apparaît comme créée et connectée, mais jamais terminée. Le rapport ne corrige pas ce cas, il le montre.
- (−) Le rapport n'a pas de ventilation par utilisateur ni par cible. Elle exige une analyse de divulgation et une permission propres (ADR-0119 § 6). Ce sera un ADR ultérieur.
- (−) Vérifier toute la chaîne avant chaque rapport coûte. Ce coût n'est pas mesuré. L'incrément 2 le mesure ; s'il est trop élevé, une vérification incrémentale bornée se décide dans cet ADR, pas en silence.
- (−) Les bornes (92 jours, 1 000 000 d'événements) sont des valeurs de départ, pas des mesures.
- (−) Pas de rapport planifié, pas d'envoi, pas de CSV ni de PDF, pas de mise en correspondance avec un référentiel (ADR-0123 § 4 : `not_evaluated`).
- (−) Dépend d'ADR-0123, qui est `Proposé`. Accepter cet ADR revient à accepter, pour ce rapport, les règles d'ADR-0123 § 5.

**Alternatives envisagées**

- **Compter depuis la table `sessions` du Broker** : écartée. La table décrit l'état présent, pas l'historique : une session réapprouvée ou expirée a perdu ses états intermédiaires. Elle ne couvre ni le Vault ni les alertes.
- **Créer tout de suite un Reporting Service** : écartée pour l'incrément 1. Ce serait un microservice de plus, avec une identité mTLS, une base et des appels vers l'Audit Service, pour un seul rapport. Le besoin reste à démontrer.
- **Signer le rapport avec une clé dédiée** : écartée. Une clé de plus à gérer et à faire tourner, alors que l'empreinte, la plage de séquences et l'événement de lecture dans la chaîne suffisent à la vérification hors ligne.
- **Exposer `GET /audit/events`, puis agréger dans le navigateur** : écartée. Cela expose les événements bruts au navigateur, ce que refuse ADR-0123 § 2. Le calcul serait non borné et dépendrait du client.
- **Inclure une ventilation par utilisateur** : reportée. Un relevé nominatif de l'activité des personnes est une donnée personnelle et un outil de surveillance. Il demande une minimisation, une rétention et une permission propres.
