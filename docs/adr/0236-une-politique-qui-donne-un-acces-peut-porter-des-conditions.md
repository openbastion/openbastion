# ADR-0236 — Une politique qui donne un accès peut porter des conditions : horaire, réseau, second facteur

**Statut** `Accepté, mis en œuvre` · proposé et accepté le 26 décembre 2026 par le propriétaire du projet (« Accepter ADR-0236 »), avec les cinq propositions de fin de document. Mis en œuvre le même jour ; précisions en fin de document.

**Contexte** — GAP-006. Une politique lie un rôle, une ressource et une action, et rien d'autre. « Les astreintes ouvrent la production la nuit », « la production ne s'ouvre que depuis le réseau d'administration » ou « jamais sans second facteur » ne peuvent pas s'écrire.

Relevé dans le code le 26 décembre 2026 :

- **`check-access` ignore le contexte.** Essai jetable sur le service : la même question, avec puis sans `"context":{"source_address":…,"second_factor":"none"}`, reçoit deux fois `allowed: true`. Un champ inconnu n'est pas refusé.
- **Le jeton ne dit pas comment la personne s'est connectée.** Il porte l'identifiant, le nom, les rôles et l'époque du compte. L'audit distingue `push` et `trusted_device` ; le jeton, non. Un jeton vaut une heure.
- **L'adresse du client s'arrête à la Gateway.** Elle sert aux limites de débit (ADR-0015) et à l'approbation d'une connexion. Le Broker ne la reçoit pas. Sans `TRUSTED_PROXY_CIDRS`, derrière une arête, c'est l'adresse de l'arête, la même pour tous.
- **Le break-glass demande aussi `session:create`**, avant son propre droit. Une condition d'horaire sur `session:create` fermerait donc l'accès d'urgence la nuit, quand on en a besoin.
- **Une session est réévaluée sans son titulaire** (ADR-0223) : le balayage n'a ni requête, ni jeton, ni adresse.
- La documentation annonçait déjà des « attributs contextuels (heure, IP, score de risque) ». C'était faux ; elle est corrigée avec cette proposition.

ADR et invariants touchés : ADR-0009 et ADR-0191 (break-glass), ADR-0010 (appelants), ADR-0015 (adresse du client), ADR-0062 (second facteur), ADR-0114, ADR-0116 (lignes de session attestées), ADR-0161 (comptes utilisables), ADR-0207 (session pour autrui), ADR-0223, ADR-0225, ADR-0231, ADR-0232.

**Décision**

*Le modèle*

1. **Seul un `allow` porte des conditions.** Elles ne peuvent que restreindre ce qu'il donne. Un `deny` reste absolu. Tout ce qui manque (un fait, un service à jour, une condition lue) donne donc moins d'accès, jamais plus.
2. **Trois conditions, toutes facultatives.** Dans une politique, toutes doivent être remplies ; entre politiques, une seule suffit, comme aujourd'hui.

   | Condition | Contenu | Bornes |
   |---|---|---|
   | `time` | jours, heure de début, heure de fin, fuseau IANA | 1 à 7 jours ; début différent de la fin ; une fin avant le début passe minuit et appartient au jour du début ; un fuseau inconnu est refusé |
   | `networks` | réseaux CIDR, IPv4 ou IPv6 | 1 à 16 ; ni `/0`, ni bits d'hôte, comme en ADR-0015 |
   | `secondFactor` | `required` | une seule valeur |

3. **Deux actions seulement** : `session:create` et `session:breakglass`, écrites exactement. Sur toute autre action, ou avec un joker d'action, une condition est refusée à la création (`400`). L'administration de la plateforme n'est pas concernée : on ne peut pas s'enfermer dehors par un horaire.

*D'où viennent les faits*

4. **Aucun fait ne vient du navigateur.** Chacun a une source, et son absence est une condition non remplie.

   | Fait | Source | Absent quand |
   |---|---|---|
   | Heure | horloge d'Authorization ; jamais envoyée par un appelant | jamais |
   | Adresse | la Gateway, par la règle d'ADR-0015, adresse entière | l'opérateur n'a pas déclaré son arête (point 5), ou la chaîne ne contient que des arêtes déclarées |
   | Second facteur | le jeton signé par Authentication | connexion sans second facteur, appareil de confiance, compte OIDC, jeton d'avant cette version |

5. **Une adresse douteuse n'est pas une adresse.** Une arête non déclarée ferait passer tout le monde pour elle, souvent dans un réseau interne autorisé. La Gateway n'envoie donc une adresse que si `TRUSTED_PROXY_CIDRS` est renseignée. Une installation sans arête le dit par la valeur `none`, nouvelle.
6. **Un appareil de confiance ne vaut pas un second facteur ici.** Il dispense du geste ; la condition demande le geste. TOTP, clé de sécurité, passkey et approbation d'une connexion comptent. Le fournisseur OIDC fait peut-être mieux, mais rien ne le dit à OpenBastion.

*Dans la vie d'une session*

7. **Les faits sont pris à la création et à chaque `connect`**, sur la requête du titulaire. Le Broker les garde dans la ligne attestée de la session (ADR-0116). `connect` depuis un autre réseau est jugé sur ce réseau.
8. **L'approbation et le balayage reposent la question** avec les derniers faits gardés et l'heure du moment. Une demande approuvée hors horaire est donc refusée.
9. **La fin d'un horaire est connue d'avance.** Authorization rend `allowed_until`, et la session n'expire jamais après. L'opérateur voit donc l'échéance dès l'ouverture, au lieu d'être coupé par surprise. Si deux politiques se relaient, il rouvre une session.
10. **Le break-glass passe outre les conditions de `session:create`, et d'elles seules.** Quand la réponse est « conditions non remplies », le Broker continue si `session:breakglass` est accordé, avec ses propres conditions s'il en a. Aucune politique, ou un `deny`, refuse toujours. L'audit le dit (`conditions_waived`), et la revue après l'incident reste due (ADR-0193). L'échéance du point 9 ne s'y applique pas.
11. **Pour autrui** (ADR-0207), la création accepte une condition non remplie : le bénéficiaire n'est pas là. Son `connect` la vérifie sur lui.

*Contrats*

12. **`POST /policies`** prend `conditions`, facultatif. Sans lui, rien ne change. La politique et ses conditions forment une seule règle : le même `allow` avec un autre horaire est une autre politique.
13. **`check-access` et `capabilities`** prennent `context: {source_address, second_factor}`, facultatif. La réponse gagne `outcome` (avec `conditions_not_met`), `unmet` (les sortes de conditions, sans leurs valeurs) et `allowed_until`. Un appelant qui ne lit que `allowed` reste juste.
14. **L'utilisateur lit pourquoi, sans le détail** : `403`, code `access_conditions_not_met` et la sorte (`time`, `network`, `second_factor`). Ni horaire, ni réseau, ni nom de politique (ADR-0225 §11).
15. **`explain` et `simulate`** (ADR-0225) prennent un contexte supposé, heure comprise. Une politique y gagne l'état `unmet`. `simulate` prévient quand un `allow` sans condition couvre déjà la candidate : ses conditions ne serviraient à rien.
16. **La preuve d'ADR-0232 couvre les conditions.** Authorization les envoie à Authentication dans un champ de demande nouveau, et non en plus des anciens : une version antérieure ignorerait un champ ajouté et signerait une politique sans ses conditions. Avec un nom nouveau, elle répond `400`, et rien n'est créé.
17. **Les politiques à conditions ont leur propre table**, `policies_conditional`. Un réplica d'avant ne la lit pas, donc n'accorde rien. Une colonne de plus dans `policies` lui ferait accorder l'accès sans condition. `policies_withdrawn` reçoit les conditions d'une politique retirée.
18. **L'audit** : les conditions sont dans `authz.policy_created` et `authz.policy_withdrawn`. L'adresse et le second facteur ne sont écrits avec `session.create` et `connect` que si une politique à conditions a compté dans la décision : une adresse est une donnée personnelle.

```mermaid
sequenceDiagram
    participant U as Utilisateur
    participant G as Gateway
    participant B as Session Broker
    participant Z as Authorization
    U->>G: POST /sessions (jeton)
    G->>G: second facteur du jeton, adresse si arete declaree
    G->>B: identite, roles, contexte
    B->>Z: check-access (roles, ressource, action, contexte)
    Z->>Z: domain.Evaluate, a l'heure d'Authorization
    alt remplies
        Z-->>B: allowed, allowed_until
        B->>B: session, echeance bornee, faits attestes
    else non remplies
        Z-->>B: conditions_not_met, sortes
        B-->>U: 403 access_conditions_not_met
    end
    Note over B,Z: balayage : meme question, faits du dernier connect, heure du moment
```

**Refus**

| Cas | Réponse |
|---|---|
| Conditions sur un `deny`, une autre action ou un joker d'action ; objet vide, champ inconnu, valeur hors bornes | `400`, rien n'est créé |
| Fait absent ou illisible | condition non remplie |
| Conditions stockées illisibles pour cette version | la politique n'accorde rien, et le journal du service le dit |
| Politiques illisibles | `503`, comme aujourd'hui |

**Conséquences attendues** (rien n'est mesuré, sauf le relevé du contexte)

- (+) Un mot de passe ou un jeton volé, utilisé d'ailleurs, n'ouvre pas une cible réservée à un réseau.
- (+) Un accès d'astreinte se ferme seul, sans que personne y pense.
- (+) Une installation qui n'écrit aucune condition ne voit aucun changement.
- (−) **Une condition ne retire rien.** Un `allow` sans condition sur le même compte la rend inutile. Il faut remplacer les politiques existantes, une par une ; `simulate` le signale.
- (−) **« Jamais depuis l'extérieur, pour personne » ne s'écrit pas en une politique**, faute de `deny` conditionnel.
- (−) **Le réseau jugé est celui de la requête à la Gateway**, pas celui du client SSH qui présente ensuite le ticket sur le port 2222. Quelqu'un d'autorisé peut faire suivre son ticket, à usage unique, vers une autre machine.
- (−) Une adresse dit d'où l'on vient, pas qui l'on est. Un VPN ou un rebond dans le réseau autorisé passe.
- (−) **Changer de réseau pendant une session ouverte ne la coupe pas** : le balayage ne connaît que le dernier `connect`.
- (−) Un second facteur prouvé à la connexion compte jusqu'à la fin du jeton, une heure. Ce n'est pas une preuve par session.
- (−) Un compte OIDC ne remplit jamais `secondFactor`, et une installation sans second facteur non plus.
- (−) L'heure est celle de l'hôte d'Authorization : son horloge devient une entrée de sécurité.
- (−) Le break-glass permet de sortir d'un horaire. C'est voulu, visible à l'audit et soumis à revue.
- (−) Pendant une mise à jour progressive, un Broker ou une Gateway d'avant n'envoie pas de faits : les conditions de réseau et de second facteur y refusent, et son balayage coupe les sessions qu'elles ont ouvertes. Créer ces politiques après la mise à jour complète.
- (−) Remplacer un `allow` par un `allow` à conditions coupe, à la réévaluation, les sessions ouvertes qui ne les remplissent pas.

**Vérifications exigées avant `Accepté, mis en œuvre`**

- Processus réels, mTLS et PostgreSQL : chaque condition ouvre et refuse ; un shell ouvert se ferme à la fin de l'horaire, à l'échéance annoncée.
- Un en-tête `X-Forwarded-For` forgé, une arête non déclarée, un contexte écrit par le client dans le corps : refusés ou sans effet.
- Un jeton d'avant, un appareil de confiance et un compte OIDC ne remplissent pas `secondFactor`.
- Break-glass : ouvert hors horaire, et refusé par un `deny` ou sans `session:create` du tout.
- Horaires : minuit, changement d'heure dans les deux sens, fuseau différent de celui du serveur.
- Un réplica d'avant n'accorde rien d'une politique à conditions. Une version antérieure d'Authentication ne prouve pas sa création.
- `check-access`, `capabilities`, `explain` et `simulate` donnent la même réponse sur des politiques et des contextes tirés au hasard ; chaque garde est tuée par une mutation.

**Alternatives envisagées**

- **Des conditions sur les `deny` aussi** : « tout refuser hors du réseau » s'écrirait une fois. Mais un fait absent devrait alors appliquer le refus, donc une arête mal déclarée couperait toute la plateforme, et la règle d'absence serait inverse de celle des `allow`. À reprendre si le remplacement des politiques pèse trop.
- **Un langage (Cedar, OPA) ou des expressions libres** : plus puissant, mais une dépendance, une réécriture des politiques et des règles qu'un administrateur ne relit pas d'un coup d'œil. Trois conditions fermées se vérifient et s'expliquent.
- **ReBAC** (droits tirés de relations entre objets) : aucun besoin relevé ici ne le demande. Les groupes de comptes viendraient avant.
- **Un score de risque, la posture de l'appareil** : aucune source digne de confiance n'existe dans OpenBastion.
- **Juger les conditions dans la Gateway ou le Broker** : un second point de décision, ce que l'architecture refuse.
- **Une colonne `conditions` dans `policies`** : un réplica d'avant accorderait l'accès sans la condition.
- **L'horaire ne vaut qu'à l'ouverture** : plus doux, mais une session ouverte à 17 h 59 durerait toute la soirée.

**Découpage**

- **(a)** Le modèle et l'horaire : règle, table, preuve, `check-access`, `explain`, `simulate`, échéance et break-glass dans le Broker. `networks` et `secondFactor` sont refusés à la création.
- **(b)** Les faits : second facteur dans le jeton, adresse par la Gateway, ligne attestée, `connect` et balayage. Les deux autres conditions s'ouvrent.
- **(c)** Les écrans : conditions dans le formulaire et la liste, contexte supposé dans « Pourquoi cet accès ? », et, dans le User Portal, un compte sous conditions reste visible avec la mention qu'il n'est pas ouvert maintenant.

**Décidé par le propriétaire** (26 décembre 2026 : les cinq propositions sont retenues)

| # | Question | Réponse retenue |
|---|---|---|
| 1 | Les conditions restent-elles réservées aux `allow` ? | oui ; un fait manquant ne peut alors que refuser |
| 2 | Une session ouverte s'arrête-t-elle à la fin de l'horaire ? | oui, avec l'échéance annoncée dès l'ouverture |
| 3 | Le break-glass passe-t-il outre les conditions de `session:create` ? | oui, audité et revu ; sinon il ne sert plus la nuit |
| 4 | Un appareil de confiance remplit-il `secondFactor` ? | non |
| 5 | L'utilisateur refusé lit-il quelle sorte de condition a manqué ? | oui, sans l'horaire ni le réseau ; qui a volé un jeton l'apprend aussi |

**Précisions apportées par la mise en œuvre** (26 décembre 2026)

- **Les faits ne sont gardés avec la session que s'ils servent** (points 7 et 8) : quand une politique à conditions a compté dans la décision, quand la session est ouverte pour autrui, ou quand elle en gardait déjà. Une adresse est une donnée personnelle, et un Broker d'avant ne sait pas vérifier une ligne qui en porte une : sans condition, rien ne change pour lui. Conséquence : rendre conditionnelle une politique qui ne l'était pas coupe les sessions ouvertes sous elle dès qu'elle exige un réseau ou un second facteur, puisque leurs faits sont inconnus.
- **Les faits voyagent dans un en-tête**, `X-Openbastion-Access-Context`, et non dans le corps : une Gateway d'avant relaie le corps d'un client, jamais ses en-têtes. Pendant une mise à jour, un client ne peut donc pas parler à la place de la Gateway.
- **La création passe par une route interne à part**, `POST /authz/v1/policies/conditional` : une Authorization d'avant ignorerait un champ de plus et créerait la politique sans ses conditions.
- **Un code de récupération ne remplit pas `secondFactor`** (point 6) : il remplace un facteur perdu.
- **`capabilities` d'une version d'avant refuse le champ `context`** : Authorization se met à jour avant le Vault, sinon le catalogue des comptes répond `503`.
- **`unmet` réunit ce qui manque à toutes les politiques qui ouvriraient**, et non à la plus proche. `unknown` désigne une condition écrite par une version plus récente.
- **Les nouveaux champs de réponse ne vont qu'à qui envoie un `context`** (point 13) : la Gateway et le Workflow Service refusent un champ inconnu dans la réponse de `check-access`. Les rendre à tous arrêtait l'approbation et la hiérarchie (`503`).
