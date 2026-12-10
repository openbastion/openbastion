# ADR-0191 — Un `allow` n'accorde le break-glass que s'il le nomme

**Statut** `Accepté` · 10 décembre 2026 · referme la limite « la convention de nommage est la seule frontière » de `docs/security/known-limitations.md`. Précise ADR-0009 et ADR-0011 sans les remplacer : `breakglass:*` reste la politique des demandeurs, et elle n'approuve toujours pas. Mis en œuvre dans la même PR. Accepté par Bony Kiss le 10 décembre 2026 (« Oui, ADR-0191 accepté »).

**Contexte** — Le Session Broker contrôle le break-glass sur deux ressources à part :

- `breakglass:account:{id}`, avec l'action `session:breakglass`, pour la demande (ADR-0009) ;
- `breakglass-approve:account:{id}`, avec l'action `session:approve`, pour l'approbation (ADR-0011).

Ces ressources ne sont accordées à personne par défaut. Mais la seule frontière entre elles et le reste était leur nom. Une politique `allow` sur `*`, écrite pour donner « tout » à un rôle d'exploitation, les couvrait aussi. Il en allait de même pour `breakglass*`, qui accorde à la fois la demande et l'approbation et annule ainsi la double validation. La documentation disait seulement « évitez ces motifs ».

Mesuré sur processus réels, sans cette décision :

- un administrateur crée par la Gateway un `allow` sur `*`, `breakglass*` et `breakglass-*` pour le rôle `dba` : `201` ;
- un DBA demande ensuite une session break-glass et obtient `201`, puis une session `active`, `breakGlass: true`.

**Décision**

1. **Un `allow` nomme le break-glass, ou ne l'accorde pas.** Une ressource `breakglass:…` n'est accordée que par un `allow` dont le motif de ressource commence par `breakglass:` ; une ressource `breakglass-approve:…`, par un motif qui commence par `breakglass-approve:`.
   - Les motifs `breakglass:*`, `breakglass:account:*` et `breakglass:account:<id>` nomment la demande. L'ADR-0009 reste donc valable tel quel.
   - `breakglass:*` ne nomme pas l'approbation : l'ADR-0011 reste valable lui aussi.
2. **La création refuse** (`400`, `ErrBreakGlassNotNamed`, le corps dit pourquoi) un `allow` dont le joker couvrirait l'une de ces ressources sans en nommer le préfixe : `*`, `b*`, `breakglass*`, `breakglass-*`, `breakglass-approve*`. Rien n'est écrit. La Gateway relaie la réponse.
3. **L'évaluation ignore pour elles un tel `allow` déjà stocké**, écrit avant cette règle ou directement en base. Le point unique d'évaluation `decide()` le saute ; `CheckAccess` et `Capabilities` passent tous les deux par lui. `AllowsSomeUnder`, qui répond aux capacités par préfixe, applique la même règle. Le même `allow` continue d'accorder tout le reste de ce qu'il couvre.
4. **Un `deny` n'est pas concerné** : un `deny` sur `*` refuse toujours le break-glass. La règle ne fait que retirer des accords, jamais des refus.
5. **La règle porte sur la ressource, pas sur l'action** : un `allow` sur `*` avec l'action `session:create` est refusé lui aussi, bien qu'il n'accorde pas `session:breakglass`. Son motif de ressource couvre quand même le break-glass ; il suffirait d'élargir l'action plus tard pour qu'il l'accorde.

**Conséquences**

- (+) Mesuré, tests unitaires (`internal/application/breakglass_named_test.go`, `internal/interfaces/http_test.go`) :
  - **Rouge avant** : un `allow` sur `*` accordait la demande et l'approbation ; la création l'acceptait ; `Capabilities` montrait le break-glass ; la route répondait `503` au lieu de `400`.
  - **Vert après**.
  - **Mutations** : 11 sur 11 tuées. Elles portent sur le refus à la création, sur les filtres de `decide()` et de `AllowsSomeUnder` (chacun retiré), sur un `deny` filtré lui aussi, et sur `grantsByName` toujours vrai. Les suivantes concernent `AllowGrants` sans `grantsByName`, puis le cas « déjà nommé » de `CoversBreakGlassUnnamed` ignoré, ou son joker final non exigé : cette dernière survivait d'abord, et le cas d'un motif exact `breakglass`, accepté, la tue. S'y ajoutent le branchement HTTP retiré et les préfixes ramenés à `breakglass:account:`, ce qui casse la convention `breakglass:*` d'ADR-0009. Enfin, les préfixes sans `:` laissent passer `breakglass*`.
- (+) Mesuré sur processus réels (`TestBreakGlass_AnEmergencyAccessWithoutARecorder_AcrossEightRealProcesses`) : par la Gateway, `*`, `breakglass*` et `breakglass-*` sont refusés en `400`, un `deny` sur `*` est accepté, et le DBA n'obtient plus de break-glass (`403`). Rouge avant : `201` aux trois créations, puis une session break-glass active.
- (+) Le test mTLS (`TestMTLS_…`), qui tente de créer une politique sous une identité interdite, utilise maintenant `vault:account:*`. Sans ce changement, le refus de l'ADR-0191 aurait masqué une régression du contrôle par identité.
- (−) **Changement de comportement pour une installation existante** : une politique `allow` sur `*` (ou `breakglass*`) déjà en base n'accorde plus le break-glass après la mise à jour. Celui qui en dépendait perd l'accès d'urgence jusqu'à ce qu'il écrive une politique `breakglass:…` nommée. Ce changement est voulu. *(Complément du 10 décembre 2026, même PR : le démarrage d'Authorization nomme chaque politique concernée dans son journal, un avertissement par politique, avec son identifiant, son rôle et son motif. Mesuré sur le vrai binaire avec une politique `*` insérée directement en base ; deux mutations tuées. Aucune migration ne les modifie.)*
- (−) `breakglass:account:*` reste permis : il accorde l'urgence sur **tous** les comptes. C'est un nom, pas un joker caché ; la documentation recommande toujours un compte nommé.
- (−) Le refus ne regarde que la ressource (point 5). Un `allow` sur `*` limité à une action ordinaire, qui n'aurait jamais accordé le break-glass, est refusé lui aussi. Il faut l'écrire sur un préfixe (`vault:account:*`, etc.).
- (−) La liste des préfixes nommés est dans le code d'Authorization (`domain/breakglass.go`), en double des constantes du Session Broker. Un nouveau type de ressource d'urgence devra y être ajouté.

**Alternatives envisagées**

- **Refuser selon l'action** (seulement si l'action couvre `session:breakglass` ou `session:approve`) : un `allow` sur `*` limité à `session:create` passerait, mais il suffirait d'élargir l'action plus tard pour qu'il accorde le break-glass sans que personne n'ait écrit ce mot. Écarté : la ressource est la frontière qu'ADR-0009 a choisie.
- **Contrôle à la création seulement** : les politiques déjà stockées, ou écrites directement en base, continueraient d'accorder le break-glass. Écarté : la règle doit tenir à l'évaluation, où se prend la décision.
- **Préfixes nommés `breakglass:account:` et `breakglass-approve:account:`** : refuserait `breakglass:*`, la politique que prescrit ADR-0009. Écarté.
- **Garder la convention et l'avertissement** : c'était l'état d'avant, et le test sur processus réels montre qu'il laisse un DBA ouvrir une session d'urgence avec un `allow` sur `*`. Écarté.

**Note du 10 décembre 2026 (ADR-0193, `Proposé`)** — Un troisième préfixe rejoint la liste : `breakglass-review:`, la revue d'un break-glass terminé (action `session:review`). Un `allow` ne l'accorde que s'il le nomme, et la création refuse un joker qui le couvrirait sans le nommer (`breakglass-r*`, `breakglass-review*`). Les politiques `breakglass:*` et `breakglass-approve:*` ne l'accordent pas. Cette décision reste inchangée ; seule la liste s'allonge.
