# ADR-0160 — Le premier rapport d'activité privilégiée est calculé sur la chaîne d'audit vérifiée

**Statut** `Accepté` · 3 décembre 2026 · proposé le 3 décembre 2026 (#358), accepté par le propriétaire du projet le 3 décembre 2026 (« Accepté »). Mis en œuvre le 4 décembre 2026, incréments 2 à 5 (#360 à #364).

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
   - `approvals` et `break_glass` : demandes, approbations et refus, d'après les événements `session.*` du Broker. Les événements `workflow.*` restent dans `by_action`, pour ne pas compter deux fois une même demande. *(Précisé à l'incrément 2 : pas d'expirations, que le Broker n'écrit pas.)*
   - `secret_injections` : les injections, avec leur classement ADR-0112 (`completed`, `failed`, `outcome_unknown`) repris tel quel, attribuées à la période de leur première preuve. Le rapport ne recalcule pas de classement. *(Précisé à l'incrément 2 : les collages d'ADR-0133 n'ont pas de classement, ils ne sont visibles que dans `by_action`.)*
   - `alerts` : alertes de session détectées et acquittées, par sévérité (ADR-0117).
   - Couverture : `events_in_period`, `first_event_id`, `last_event_id` et `last_event_hash` dans le rapport ; `as_of`, `coverage`, `scanned_events` et `archived_events` à côté de lui. Le rapport le dit quand la période est vide : zéro événement n'est pas « rien à signaler ». *(Précisé à l'incrément 2 : la chaîne n'a pas de numéro de séquence ; ses bornes sont les identifiants et le hash des événements.)*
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
   - `report_digest` vaut SHA-256 de l'encodage JSON de l'objet `report`, dans l'ordre fixe des champs de sa `version`. *(Précisé à l'incrément 2 : un ordre fixe plutôt que des clés triées, parce que les listes y sont déjà triées et que les autres champs sont des structures fixes.)*
   - `report` porte `first_event_id`, `last_event_id` et `last_event_hash`. Il ne contient que ce qui dépend des événements de la période : `as_of` et les compteurs de lecture sont hors de l'empreinte, si bien que la même période redonne la même empreinte, plus tard et après archivage.
   - Un auditeur muni de `admin-cli` vérifie la chaîne sur cette plage, recompte les événements et compare l'empreinte.
   - Le rapport n'a pas de signature propre : il n'introduit aucune nouvelle clé.
5. **L'exposition, par la Gateway.**
   - Route publique : `GET /reports/privileged-activity?from=…&to=…`.
   - La Gateway relaie uniquement `from` et `to`, et ajoute `actor_id` depuis le jeton vérifié. Le client ne fournit jamais l'acteur.
   - Autorisation (ADR-0114) : action `audit:activity-report:read` sur la ressource exacte `audit:activity-report:all`. Aucun rôle ne la reçoit implicitement.
   - Le compte `auditor` du seed la reçoit, comme il reçoit déjà la relecture (ADR-0070).
   - Écart avec ADR-0113, qui ne transmet aucune identité à l'Audit Service : ici l'Audit Service doit nommer le lecteur dans la chaîne. Le patron est celui d'ADR-0117, déjà accepté.
6. **La lecture d'un rapport est auditée : enregistrer ou refuser.**
   - L'Audit Service écrit `audit.activity_report.served` avant de répondre. L'émetteur est son propre certificat, l'acteur est `actor_id`. Les détails sont `from`, `to`, `report_digest`, `events_in_period` et `last_event_id`.
   - Si l'écriture échoue, il répond `503` et ne renvoie aucun rapport (ADR-0022 : servi seulement si enregistré).
   - Un refus de permission à la Gateway n'écrit rien dans cet incrément. Auditer ces refus exige un budget par identité (ADR-0020) : c'est une décision de l'incrément 3, à écrire ici avant d'être codée.
   - Différence avec ADR-0112, dont la projection n'écrit rien : la plage comptée n'est pas modifiée. L'événement de lecture s'ajoute après elle, horodaté à `as_of`, donc à `to` ou après.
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
2 bis. Session Broker : écrire `protocol` dans les détails de `session.create` et `session.connect`. *(Ajouté à l'incrément 2 : aucun événement de session ne le portait, tout comptait sous `unknown`. Livré le 4 décembre 2026, étendu à `session.terminate` et `session.expire`.)*
3. Gateway et Authorization : route publique, permission, `actor_id` tiré du jeton, politique du seed. *(Livré le 4 décembre 2026, avec le plafond de rapports simultanés.)*
4. Admin UI : l'onglet « Rapports » appelle la route, affiche la couverture et l'empreinte, et retire la mention simulée pour ce seul rapport. *(Livré le 4 décembre 2026.)*
5. Bout en bout sur processus réels : des sessions SSH réelles produisent les compteurs attendus. Une chaîne altérée donne `503`. Une archive retirée donne `503`. *(Livré le 4 décembre 2026.)*

**Incrément 2 — livré le 3 décembre 2026 (Audit Service)**

- **Route** : `POST /audit/v1/reports/privileged-activity`, pour `admin-cli` et `api-gateway` seulement. Contrat dans `docs/api/internal/audit-service.md`.
- **Une seule lecture vérifiée** : `VerifyChain` et la projection lisaient la chaîne deux fois, et la seconde lecture pouvait contenir des événements ajoutés entre-temps, donc jamais vérifiés. La vérification rend désormais la lecture qu'elle a vérifiée (`verifiedRetained`), et la projection d'ADR-0112 compte sur cette même lecture.
- **Défaut trouvé par le test d'archives, corrigé** : la lecture des archives ne rendait que les événements d'injection, ce qui suffisait à ADR-0112. Après archivage, le rapport ne comptait plus que les mois retenus (2 événements au lieu de 7 dans le test). Elle rend maintenant tous les événements vérifiés, et chaque projection filtre ce qu'elle compte.
- **Le temps** : l'heure `as_of` est lue sous le verrou d'ajout. Tout événement horodaté avant elle est donc déjà dans la chaîne, et une période qui finit au plus à `as_of` ne peut plus gagner d'événement une fois comptée. Cela vaut pour une instance unique ; plusieurs instances qui écrivent la même chaîne n'existent pas aujourd'hui.
- **Tests** :
  - unitaires : comptage par catégorie, `unknown`, échecs comptés seulement dans `by_action`, bornes, lecteur invalide, chaîne altérée, écriture de la lecture impossible ;
  - archives : même empreinte avant et après archivage, archive modifiée refusée ;
  - HTTP : lecteur selon le certificat, `405`, `400`, `503` sans corps partiel ;
  - règles d'appelants ;
  - PostgreSQL réel, dans un schéma isolé : comptage, lecture écrite en base, même empreinte à la seconde lecture.
- **Contre-épreuves** : 8 mutations, 8 tuées :
  - vérification préalable retirée ;
  - période future admise ;
  - période sans borne ;
  - lecture non écrite ;
  - échecs comptés dans les catégories ;
  - protocole vide non ramené à `unknown` ;
  - `admin-cli` qui nomme un autre lecteur ;
  - archives non comptées.
- **Mesures**, PostgreSQL 16 local en Docker sous WSL2, un rapport sur toute la chaîne :

  | Événements dans la chaîne | Durée du rapport |
  |---|---|
  | 10 000 | 127 ms |
  | 100 000 | 1,42 s |
  | 1 000 000 | **non mesuré** |

  Écrire 100 000 événements par le service a pris 8 min 17 s ; 1 000 000 en aurait pris environ 80, et je n'ai pas fait cette mesure. En extrapolant linéairement, on obtient environ 14 s : c'est une estimation, pas une mesure. La durée dépend de la taille de toute la chaîne retenue et des archives, pas de la période demandée, et la mémoire tient toute l'histoire pendant le calcul.
- **Limites ouvertes, à trancher à l'incrément 3** :
  - aucun plafond de rapports concurrents : un porteur de la permission peut en lancer plusieurs, et chacun relit toute la chaîne ;
  - la borne de 1 000 000 d'événements par période ne borne pas le coût, qui est celui de toute la chaîne ;
  - une vérification incrémentale bornée (depuis le dernier checkpoint ou ancre vérifié) se décidera dans cet ADR si la mesure à 1 000 000 la rend nécessaire.

**Incrément 2 bis — livré le 4 décembre 2026 (Session Broker)**

- **Les quatre événements que le rapport ventile** portent `protocol` dans leurs détails : `session.create`, `session.connect`, `session.terminate` et `session.expire`, réussis comme refusés. L'ADR n'en nommait que deux. Sans les deux autres, les fins et expirations seraient restées sous `unknown` (extension renversable).
- **Le protocole n'est jamais un texte libre de l'appelant** :
  - à la création, le protocole demandé est d'abord passé par le registre des proxys (`proxies.Select`), avant tout événement ;
  - ensuite, il est relu dans la ligne signée de la session (ADR-0116).
- **Expirations en attente** : une expiration que l'audit n'a pas pu écrire garde son protocole jusqu'à la tentative suivante. Une expiration laissée par une autre réplique le relit dans la ligne de la session.
- **Le port `AuditEmitter` exige l'émission avec détails.** Un émetteur sans détails ne compile plus. Auparavant, il refusait à l'exécution, et la création de session aurait échoué (fermé) faute de pouvoir écrire le protocole.
- **L'histoire n'est pas réécrite** : les événements écrits avant ce changement restent sous `unknown`. Le rapport ne devine aucun protocole.
- **Tests** : création, connexion, fin refusée puis faite, en SSH et VNC ; refus de création (sans politique, compte d'un autre protocole) ; expirations directes, retentées et reprises d'une autre réplique, en SSH et VNC.
- **Contre-épreuves** : 8 mutations, 8 tuées :
  - protocole retiré de la création réussie ;
  - protocole retiré de la création refusée ;
  - protocole retiré de la connexion ;
  - protocole retiré de la fin réussie ;
  - protocole retiré de la fin refusée ;
  - protocole retiré de l'expiration ;
  - protocole oublié par l'expiration en attente ;
  - clé renommée.

**Incrément 3 — livré le 4 décembre 2026 (Gateway, Authorization, seed)**

- **Route publique** : `GET /reports/privileged-activity?from=…&to=…`, contrat `ServedPrivilegedActivityReport` dans `openapi.yaml`.
  - La Gateway n'accepte que `from` et `to`, chacun une fois, en RFC 3339 et 64 octets au plus. Elle les normalise en UTC.
  - Elle demande `audit:activity-report:read` sur la ressource exacte `audit:activity-report:all` avec les rôles du jeton (`POST /authz/v1/capabilities`, comme ADR-0113).
  - Elle transmet `actor_id` = l'utilisateur du jeton.
  - Elle ne relaie aucun texte de l'Audit Service : `400`, `422 range_too_large` et `429 report_busy` ont un texte fixe ; tout autre statut donne `503`.
  - Elle refuse (`503`) une réponse sans `Cache-Control: no-store`, du JSON invalide, ou une réponse de plus de 1 Mio.
  - Elle attend l'Audit Service 60 s au plus.
- **Décision : plafond de rapports simultanés.**
  - Le plafond est dans l'Audit Service, là où se paie le coût, et il vaut aussi pour `admin-cli`.
  - Il vaut 2 rapports à la fois par instance (`MaxConcurrentActivityReports`, renversable).
  - Le rapport en trop est refusé, pas mis en file : `429 report_busy`, `Retry-After: 10`. Rien n'est écrit dans la chaîne.
  - Les refus bon marché (lecteur, période) passent avant le plafond.
  - Écarté : un plafond dans la Gateway, qui laisserait `admin-cli` libre ; une file d'attente, qui retiendrait des requêtes sans borne de durée.
- **Décision : les refus de permission ne sont pas écrits dans la chaîne.**
  - La Gateway n'a pas d'émetteur d'audit. Les autres façades de lecture (ADR-0113) n'écrivent pas leurs refus.
  - Un refus ne lit rien : aucun compteur n'est calculé, l'Audit Service n'est pas appelé.
  - Écarté : donner un émetteur d'audit à la Gateway avec un budget par identité (ADR-0020). C'est une nouvelle capacité d'écriture pour le service exposé à Internet, disproportionnée pour une lecture d'agrégats sans donnée nominative.
  - Renversable : si un exploitant exige ces refus, l'ADR qui donnera un émetteur à la Gateway les couvrira toutes ensemble.
- **Pas de budget par utilisateur propre à cette route.** Le budget de requêtes par adresse de la Gateway s'applique, et le plafond de l'Audit Service borne le coût (renversable).
- **La capacité d'interface `audit.activityReport`** (ADR-0131) entre avec l'Admin UI à l'incrément 4, qui en a l'usage.
- **Seed** : la politique `session-auditor-activity-report` donne la permission au rôle `session-auditor` du compte `auditor`, et à lui seul. Le seed est idempotent : relancé sur un volume existant, il ajoute la politique.
- **Tests** :
  - Gateway : lecteur et rôles tirés du jeton, seuls `from` et `to` relayés et normalisés ; un `actor_id` forgé, un paramètre en double, une date sans heure ou un paramètre trop long donnent `400` sans appel à personne ; sans politique, `403` sans appel à l'Audit Service ; défaillances fermées (Authorization, chaîne, `Cache-Control`, JSON, taille, statut inattendu) ; `Retry-After` borné ; `GET` seulement.
  - Audit Service : deux rapports en cours, le troisième refusé sans rien écrire, les places rendues après un rapport servi et après un refus (avec `-race`), et `429` par HTTP.
  - Processus réels sous mTLS : l'auditeur obtient le rapport, l'opérateur reçoit `403`, et le rapport suivant compte la lecture précédente.
- **Contre-épreuves** : 15 mutations, 15 tuées.
  - Gateway : acteur pris de la requête, autorisation ignorée, paramètres en trop admis, paramètre en double admis, question d'autorisation par préfixe, `no-store` non vérifié, borne de taille retirée, diagnostic relayé, `Retry-After` non borné, période non normalisée.
  - Audit Service : plafond retiré, place non rendue, place gardée par un refus, `Retry-After` absent, refus en `503`.

**Incrément 4 — livré le 4 décembre 2026 (Admin UI)**

- **Écran « Audit & conformité », onglet « Rapports »** : le relevé d'activité privilégiée (`web/admin-ui/src/features/audit/ActivityReport.tsx`).
  - L'utilisateur choisit deux jours, tous deux inclus, en UTC. La page demande `[du 00:00Z, lendemain du au 00:00Z)`.
  - Si cette fin est dans le futur, la période s'arrête 5 s avant l'horloge du navigateur, à la seconde : c'est l'horloge du serveur qui décide si la période est close.
  - Une période inversée, vide ou de plus de 92 jours est refusée sans appel au serveur. Une date future n'est pas soumise (le champ a pour `max` aujourd'hui).
- **Affichage** :
  - la période effective, le nombre d'événements, la couverture (chaîne retenue, ou archives vérifiées et chaîne), les événements vérifiés et archivés, l'heure du calcul, l'empreinte et le dernier événement compté ;
  - une période vide est dite comme un constat sur la chaîne vérifiée ;
  - les sessions par protocole, `unknown` étant nommé comme « événement sans protocole » ;
  - les approbations et le break-glass, les injections, les alertes par sévérité, et toutes les actions.
- **Ce que la page n'affiche pas** :
  - une réponse qui n'a pas la forme d'un rapport de version 1 : empreinte non hexadécimale, couverture inconnue, compteur négatif, archives plus nombreuses que les événements vérifiés, champ manquant ;
  - le texte du serveur : chaque refus (`400`, `403`, `422`, `429`, `503`) a son message fixe.
- **Capacité d'interface `audit.activityReport`** (ADR-0131), la même question que la route (ressource exacte `audit:activity-report:all`, action `audit:activity-report:read`).
  - Sans elle, l'onglet dit quelle permission manque, et le bouton d'en-tête « Générer un rapport » reste grisé avec cette raison.
  - Avec elle, le bouton ouvre l'onglet. C'est la mention « aucune route publique ne génère de rapport » qui disparaît.
  - Le journal et les autres onglets restent tels quels.
- **Sandbox** : le relais Vite relaie `/reports` vers la Gateway.
- **Tests** :
  - relevé affiché tel que compté, période demandée exacte, sans corps ;
  - période vide ;
  - six réponses malformées refusées ;
  - un message fixe par refus, sans texte du serveur ;
  - période trop longue ou inversée refusée sans appel ;
  - onglet absent sans la capacité ;
  - bouton d'en-tête grisé ou ouvrant l'onglet ;
  - `periodOf` aux bornes ;
  - côté Gateway et sur processus réels sous mTLS, la capacité est vraie pour l'auditeur et fausse pour l'opérateur.
- **Contre-épreuves** : 9 mutations, 9 tuées :
  - validation de la réponse retirée ;
  - marge d'horloge retirée ;
  - borne de 92 jours retirée ;
  - onglet non conditionné ;
  - texte du serveur relayé ;
  - borne archives ≤ vérifiés retirée ;
  - période inversée admise ;
  - bouton d'en-tête non conditionné ;
  - message `429` retiré.
- **Non fait** : un export CSV ou PDF (incrément ultérieur, § 3), et la vérification de l'empreinte dans le navigateur, que la page ne peut pas faire sans relire la chaîne.

**Incrément 5 — livré le 4 décembre 2026 (bout en bout)**

- **Neuf processus réels sous mTLS** (`TestMTLS_TheWholeProductOverMutualTLS…`) :
  - une vraie session SSH passe par la Gateway, le Broker et le proxy. Le relevé de la période compte exactement `[{ssh 1 1 0 0}]` : la session est créée et connectée, et rien n'est sous `unknown`, ce qui prouve l'incrément 2 bis de bout en bout ;
  - le break-glass refusé n'est compté que dans `by_action`, en échec. L'alerte acquittée est comptée une fois ;
  - l'empreinte est recalculée dans le test : SHA-256 des octets de `report` tels que servis. La même période, relue plus tard, redonne la même empreinte ;
  - la réponse ne contient ni l'identifiant de l'opérateur, ni celui du lecteur, ni le compte, ni la cible, ni la session ;
  - la ressource sans l'action, l'action sans la ressource, et aucune des deux : `403`. Un `actor_id` dans la requête : `400`. Une fin de période dans une heure : `400` ;
  - devant l'Audit Service : le Command Recorder est refusé (`403`) ; `admin-cli` qui nomme un lecteur reçoit `400` ; la Gateway sans lecteur reçoit `400` ; `admin-cli` seul, `200` ;
  - les lectures de l'auditeur et de `admin-cli` sont toutes deux comptées dans la période suivante.
- **PostgreSQL réel, archives** (`TestPostgresFlow_OldMonthsAreArchived…`) :
  - après archivage de janvier et février 2025, le relevé de ces deux mois compte les 5 événements, tous archivés, avec la couverture `verified_archives_and_retained_chain`. Le `session.connect` sans protocole est compté sous `unknown`, et les injections sont comptées ;
  - sans l'archive de janvier : `503`, sans rapport. Un événement retenu altéré : `503`, sans rapport ;
  - une fois tout restauré, la même empreinte qu'avant les refus.
- **Contre-épreuves de bout en bout** : 6 mutations du code de production, 6 tuées par ces deux tests :
  - vérification préalable retirée ;
  - lecture non inscrite dans la chaîne ;
  - Command Recorder admis sur la route ;
  - permission ignorée par la Gateway ;
  - protocole retiré des événements du Broker ;
  - contrôle de `to` retiré.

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
