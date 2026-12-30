# ADR-0186 — Les refus d'une connexion fédérée sont écrits à l'audit, sous un nom que l'attaquant ne choisit pas

**Statut** `Accepté` · 10 décembre 2026 · étend la question 2 d'ADR-0064 (« les refus sont écrits, dans un budget », acceptée le 1ᵉʳ novembre 2026) à la connexion fédérée, qu'ADR-0169 §6 avait laissée de côté (« un sujet à part »). Mis en œuvre dans la même PR. Accepté par Bony Kiss le 10 décembre 2026 (« Oui, ADR-0186 accepté »).

**Contexte** — Un mot de passe faux, un code refusé, un annuaire qui refuse s'écrivent `auth.login_refused` (ADR-0064). Un retour OIDC refusé n'écrit rien : ni un `state` inventé, ni un code que le fournisseur refuse, ni un jeton d'identité qui ne vérifie pas, ni une identité qu'aucun groupe de la table ne couvre. Seul le journal du service, effaçable, garde un `401` ou un `403`. **Mesuré** sur `c5ad2da` :
- trois tests de service sur quatre échouent (`oidc_refusals_test.go` : aucun `auth.login_refused` écrit) ;
- sur processus réels avec PostgreSQL, `TestPostgresFlow_FederatedLoginWithOIDC_…` échoue : un retour rejoué, un retour forgé et une identité sans rôle ne laissent rien dans l'audit.

ADR-0169 §6 notait la difficulté : un refus avant toute identité n'a pas de nom sous lequel l'écrire. Invariants touchés : audit fail-closed ; aucun secret dans l'audit ; une donnée choisie par l'attaquant reste bornée.

**Décision**

1. **Chaque refus d'un retour OIDC** s'écrit `auth.login_refused` (`success: false`, ressource `login`). Comme les autres refus, l'écriture se fait au mieux, dans le budget par nom (`pkg/refusalbudget`, ADR-0064 §5). L'audit en panne ne change ni la réponse ni son code.
2. **Le nom ne vient jamais du retour** :
   - avant que la tentative soit trouvée, c'est `oidc` ; les retours forgés partagent donc un seul budget ;
   - une fois la tentative trouvée, c'est `oidc:<fournisseur>`, le fournisseur de la tentative, déjà enregistré en base ;
   - une fois l'identité vérifiée par le fournisseur (aucun rôle), c'est le nom qu'aurait son compte (`oidc:<sub>` ou `oidc:<fournisseur>:<sub>`).
3. **Les détails** : `identity_source: oidc`, `reason`, et quand ils sont connus `identity_provider` et `application`. La raison prend une valeur d'une liste fermée :

   | `reason` | Cas |
   |---|---|
   | `malformed_callback` | retour sans code ou sans `state` |
   | `unknown_attempt` | `state` inconnu, déjà pris ou rejoué |
   | `expired_attempt` | tentative de plus de 10 min |
   | `wrong_application` | retour reçu par l'autre application (ADR-0169), qui est ajoutée sous `callback_application`, ou `unknown` si elle n'est pas l'une des deux |
   | `provider_removed` | fournisseur retiré de la configuration depuis le début de la tentative |
   | `exchange_refused` | code refusé par le fournisseur |
   | `id_token_refused` | jeton d'identité qui ne vérifie pas |
   | `no_role` | identité qu'aucun groupe de la table ne couvre |

4. **Jamais écrits** : le code, le `state`, le nonce, le vérificateur PKCE, le jeton d'identité, le texte d'erreur du fournisseur, le nom affiché ou les groupes de l'identité.
5. **Non écrits** :
   - une erreur d'infrastructure (base, réseau), qui n'est pas un refus et donne `503` ;
   - un retour alors qu'OIDC est désactivé (`404`) ;
   - une collision de nom à la création du compte (ADR-0076), qui reste une erreur.

**Conséquences**

- (+) **Mesuré, après** : quatre tests de service.
  - Chaque raison est écrite sous son nom, avec ses seuls détails, sans rien de ce que le retour portait. Une application inconnue est écrite `unknown`.
  - Une connexion réussie n'écrit aucun refus, et l'audit en panne ne change pas la réponse.
  - Vingt retours forgés n'écrivent que la rafale du budget, soit 3.
  - Sur processus réels avec PostgreSQL, un retour rejoué et un retour forgé donnent exactement deux refus sous `oidc`, et rien sous ce que le retour portait. L'identité sans rôle donne un refus sous `oidc:<sub>`.
- (+) **14 contre-épreuves, 14 tuées** : chaque écriture retirée (une par raison), la désinfection de l'application, le nom de l'identité, le suffixe du fournisseur, `callback_application`, la raison, le contournement du budget.
- (−) Le budget est par processus et par nom. Un attaquant qui forge des retours peut épuiser le budget `oidc` et masquer d'autres retours forgés. Il ne masque pas les refus nommés par une tentative ou une identité. C'est la limite d'ADR-0064, appliquée ici.
- (−) Une collision de nom à la première connexion n'est pas un refus écrit (point 5).
- (−) Le refus ne dit pas l'adresse du client : l'Authentication Service ne la reçoit pas sur ce chemin, et la Gateway journalise les `401` et `403`.

**Alternatives envisagées**

- **Nommer le refus par le `state` ou le code reçu** : une chaîne choisie par l'attaquant, et un `state` vivant est un élément de la tentative ; écarté.
- **Un budget par fournisseur seulement** : un retour forgé ne connaît pas de fournisseur, sauf celui que le retour prétend ; écarté pour la même raison.
- **Écrire le refus dans la Gateway** : elle ne sait pas pourquoi le service refuse ; écarté comme dans ADR-0064.
- **Rendre ces refus fail-closed** : refuser un refus ne protège rien (ADR-0064) ; écarté.

**Complété le 30 décembre 2026 par ADR-0243** : une raison de plus, `wrong_browser`, pour un retour qui n'apporte pas le secret de l'onglet qui a commencé la connexion.

**Complété le 30 décembre 2026 par ADR-0243 (b)** : les mêmes règles pour SAML, sous la source `saml`, avec cinq raisons de plus : `response_malformed`, `signature_refused`, `certificate_expired`, `assertion_refused`, `provider_refused`.
