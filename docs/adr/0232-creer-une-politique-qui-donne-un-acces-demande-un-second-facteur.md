# ADR-0232 — Créer une politique qui donne un accès demande un second facteur

**Statut** `Proposé` · 25 décembre 2026. Rédigé à la demande du propriétaire du projet (« Rédiger cet ADR »). Rien n'est codé : les quatre questions de la fin attendent sa réponse.

**Contexte** — Limite écrite dans ADR-0231. Relevé dans le code le 25 décembre 2026 :

- Créer un compte, lui donner un rôle ou retirer un `deny` demande un second facteur (ADR-0229 §9, ADR-0231 §6). Créer un `allow` demande le jeton et le droit `authz:policy:create`, rien d'autre. Le test `test/integration/policy_withdraw_test.go` le montre : le même administrateur, second facteur enrôlé, reçoit `201` pour un `allow` et `428` pour le retrait d'un `deny`.
- **Cela contourne la garde d'ADR-0229.** Un jeton volé à un administrateur des politiques ne peut pas donner un rôle, mais il peut donner tous les droits à un rôle que cet administrateur porte déjà. Une seule requête suffit.
- L'identité et les rôles viennent de la Gateway. Compromise, elle peut créer n'importe quel `allow` au nom de n'importe qui.
- Le second facteur est désactivé par défaut. L'exiger partout empêcherait une installation neuve de créer sa première politique : l'amorçage ne donne que le droit d'en créer, et la CLI n'atteint pas Authorization.
- Un compte OIDC n'a pas de second facteur dans OpenBastion (ADR-0062) : son fournisseur s'en charge à la connexion, et seulement là.

ADR et invariants touchés : ADR-0062, ADR-0097, ADR-0181, ADR-0225, ADR-0229 §9, ADR-0231 §7. **Le comportement de `POST /policies`, route publique, change** : c'est pourquoi la décision revient au propriétaire.

**Décision proposée**

1. **Tout `allow` demande un second facteur, à chaque création**, dès que l'installation en a un. La première demande reçoit `428` et un défi ; la même demande avec `proof` crée. Le corps gagne ce seul champ, facultatif.
2. **Un `deny` n'en demande pas.** Il coupe un accès, et rien ne retarde une coupure (ADR-0017). Son chemin ne change pas.
3. **La preuve est liée à l'auteur et à la politique exacte** : empreinte du nom, du rôle, des deux motifs et de l'effet. Elle sert une fois, pendant deux minutes au plus. Changer un seul de ces champs en demande une autre. Les échecs comptent contre l'auteur, avec ceux des autres gestes d'administration (ADR-0181).
4. **Authorization l'exige, pas la Gateway**, par la route interne d'ADR-0231, `POST /auth/v1/internal/policy-proof`, qui prend une politique à créer **ou** un retrait. Le certificat `authorization` reste seul admis.
5. **L'ordre des contrôles ne renseigne personne et ne gaspille pas de preuve** : forme de la politique, droit de l'auteur, politique déjà présente (`409`), puis second facteur, puis audit accepté, puis écriture. Le droit est vérifié à chaque demande, donc de nouveau avec la preuve. Rejouer une installation déjà faite répond `409` sans rien demander.
6. **Sans second facteur dans l'installation, la création reste possible.** Seule Authentication peut dire qu'il n'y en a pas (`second_factor_unavailable`) : ni l'appelant ni la Gateway ne peuvent le prétendre. L'événement `authz.policy_created` porte alors `second_factor=none`, sinon `second_factor=verified`.
7. **Tout autre cas refuse** : auteur non enrôlé, preuve fausse, Authentication muette ou réponse inconnue. « Non enrôlé » ne vaut jamais « pas de second facteur ».
8. **`AUTHENTICATION_URL` devient nécessaire pour créer un `allow`.** Authorization démarre, décide et crée un `deny` sans elle.
9. **Dans l'Admin UI**, le formulaire de création montre le second facteur comme le retrait le fait déjà. Le formulaire est figé pendant la preuve.
10. **L'amorçage ne change pas** : il n'agit que sur une base vide, au démarrage, sans utilisateur.

```mermaid
sequenceDiagram
    participant G as Gateway
    participant Z as Authorization
    participant I as Authentication
    participant U as Audit Service
    G->>Z: politique (identite et roles du jeton, preuve ?)
    Z->>Z: forme, droit, doublon
    alt deny
        Z->>Z: ecriture et evenement du
    else allow
        Z->>I: policy-proof (auteur, politique, preuve ?)
        alt aucun second facteur dans l'installation
            I-->>Z: 403 second_factor_unavailable
        else preuve a fournir
            I-->>Z: 428 et defi, rendu a l'appelant
        else preuve juste
            I-->>Z: 204
        end
        Z->>U: authz.policy_created (second_factor)
        Z->>Z: validation
    end
```

**Réponses nouvelles de `POST /policies`**, pour un `allow` seulement

| Cas | Réponse |
|---|---|
| Second facteur à fournir | `428` et le défi |
| Auteur non enrôlé, ou preuve refusée | `403` `second_factor_not_enrolled`, `second_factor_refused` |
| Trop d'échecs | `429 second_factor_locked`, `Retry-After` |
| Authentication muette | `503`, rien n'est créé |

**Conséquences attendues**

- (+) Un jeton volé ne suffit plus pour se donner un accès, ni par un rôle ni par une politique.
- (+) Une Gateway compromise ne peut plus créer un `allow` sans qu'un administrateur réponde à un défi.
- (−) **Elle peut encore tromper celui qui répond** : lui montrer une politique et en soumettre une autre. Ni un code ni une clé de sécurité n'affiche ce qui est signé. La même limite vaut déjà pour ADR-0231.
- (−) **Un script qui crée des politiques cesse de marcher** là où le second facteur est actif. Il reçoit `428`.
- (−) **Créer beaucoup de politiques avec un code à six chiffres est lent** : un code ne sert qu'une fois, soit environ deux créations par minute. Les 18 politiques de la démonstration Base44 prendraient environ neuf minutes (calculé, non mesuré). Une clé de sécurité n'a pas cette attente.
- (−) **Un administrateur OIDC ne peut plus créer d'`allow`** si l'installation a un second facteur pour ses autres comptes. Il faut un administrateur local ou d'annuaire. Si l'installation n'en a aucun, il crée comme aujourd'hui.
- (−) Sans second facteur, rien n'est mieux protégé qu'aujourd'hui. L'audit le dit à chaque création.
- (−) Une panne d'Authentication empêche de donner un accès durable. Le break-glass ne passe pas par là.
- (−) Pendant une mise à jour progressive, un ancien réplica d'Authorization crée encore sans preuve. Authentication se met à jour en premier, sinon créer un `allow` répond `503`.

**Vérifications exigées avant `Accepté, mis en œuvre`**

- Un `allow` ne se crée pas sans preuve, ni avec la preuve d'une autre politique, d'un autre auteur ou d'un retrait, ni deux fois avec la même ; ni quand l'audit ou Authentication est arrêté.
- Un auteur non enrôlé est refusé ; une installation sans second facteur crée, avec `second_factor=none` dans l'audit.
- Un `deny` se crée sans preuve, Authentication arrêtée.
- Un auteur sans droit reçoit `403`, un doublon `409`, et aucun défi n'est émis.
- Le parcours entier sur processus réels, mTLS et PostgreSQL ; chaque garde tuée par une mutation.

**Alternatives envisagées**

- **L'exiger partout, même sans second facteur configuré** : une installation neuve ne pourrait créer aucune politique. Il faudrait ouvrir Authorization à la CLI, donc un second chemin vers la racine des droits.
- **Une variable pour l'activer ou non** : une installation qui a un second facteur pourrait le laisser inutilisé sans le savoir. Avoir un second facteur suffit comme réglage.
- **Seulement pour les `allow` sensibles** (administration, break-glass, motifs larges) : il faudrait une liste, qu'un nouveau droit oublierait. Un accès à un seul compte de production est déjà sensible.
- **Une preuve valable quelques minutes pour toute création** : un jeton volé pendant ces minutes crée ce qu'il veut. C'est l'attaque visée.
- **Une preuve pour un lot de politiques** : utile pour installer, mais c'est une nouvelle route et un nouveau contrat. À décider si l'attente gêne en pratique.
- **Une seconde personne qui approuve** : écartée dans ADR-0231, pour la même raison : une installation à un administrateur serait bloquée.
- **Vérifier dans la Gateway** : compromise, elle s'en passerait.

**Questions au propriétaire**

| Question | Proposition |
|---|---|
| `POST /policies` peut-elle répondre `428` là où elle répondait `201`, au risque d'arrêter des scripts ? | oui, seulement si l'installation a un second facteur |
| Sans second facteur dans l'installation, peut-on encore créer un `allow` ? | oui, avec la mention dans l'audit ; sinon une installation neuve est inutilisable |
| Un administrateur OIDC est-il refusé quand l'installation a un second facteur ? | oui ; l'exempter laisserait passer un jeton OIDC volé |
| Faut-il tout de suite une preuve pour un lot de politiques ? | non ; à revoir si l'attente gêne |
