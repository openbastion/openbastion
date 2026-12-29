# ADR-0127 — Les secrets dynamiques restent confinés au Vault et au proxy autorisé

**Statut** `Accepté` · proposé le 18 novembre 2026, accepté le 29 décembre 2026 par le propriétaire du projet (« Implémente l'ADR-0127 et GAP-007… ») et mis en œuvre le même jour. Le texte de la décision n'a pas changé ; ce qui a été livré et constaté est dans la dernière section.

**Invariant Zero Trust** — Aucun écran, navigateur, SDK ou client ne communique directement avec un microservice interne. Toute requête opérateur passe par l'API Gateway publique, avec authentification, autorisation Authorization sur ressource ET action (ADR-0114), limitation de débit, validation de schéma et journalisation. Les appels interservices restent privés, TLS mutuel, identités de workload dédiées, audiences et permissions minimales. Aucun certificat mTLS interne n'est distribué à l'Admin UI, au User Portal, au Desktop Client ou aux SDK. Refus par défaut ; panne d'identité, d'autorisation, de preuve ou de dépendance requise = échec fermé. Les routes internes ne sont jamais documentées comme API utilisateur et ne sont jamais exposées par ingress, NodePort, LoadBalancer ou reverse proxy public.

**Contexte** — v0.0.1 ajoute Secrets Manager et rotation planifiée/post-usage. L'écran ne doit jamais devenir un navigateur de secrets.

**Décision**
1. Secrets Manager et Password Vault restent propriétaires des valeurs ; API Gateway, Workflow, UI, notifications, logs, traces et événements ne transportent que des références opaques et métadonnées minimales.
2. Une injection est réalisée par le proxy autorisé dans le flux cible. Aucun secret n'est retourné au navigateur, SDK, Desktop Client, clipboard, variable de formulaire ou URL.
3. Les routes de lecture/rotation sont Gateway-only, permissionnées par ressource/action, et ne renvoient jamais le secret. Les opérations internes Vault restent mTLS, identités workload dédiées.
4. Les secrets dynamiques ont TTL, portée, audience, cible, session, révocation et rotation bornés. Pas de secret statique « exportable » pour faciliter l'UI.
5. Rotation après usage est confirmée uniquement après résultat source vérifié ; état inconnu reste inconnu et déclenche procédure de réconciliation, jamais un succès optimiste.
6. Les écrans affichent alias, propriétaire, politique, expiration et statut de rotation, jamais valeur, empreinte réversible ou URI d'accès contenant un secret.

**Validation** — tests canary pour fuite dans API/logs/traces/crash dumps, SSRF, privilèges croisés, révocation, TTL, rotation concurrente et injection sans exposition.

**Conséquences**

- (+) Les écrans deviennent vérifiables et cohérents avec les frontières Zero Trust.
- (+) Les routes internes et les identités mTLS restent confinées aux workloads autorisés.
- (−) Les fonctionnalités non livrées restent explicitement indisponibles jusqu’à implémentation et validation.

**Alternatives rejetées** — Appels directs depuis le navigateur, proxy générique de routes internes, données synthétiques présentées comme réelles, autorisation uniquement côté frontend, confiance implicite dans le réseau ou dans un rôle global.

**Mise en œuvre (29 décembre 2026)**

*Où vivent les secrets dynamiques.* Dans le Password Vault, sur réponse du propriétaire (« Dans le Password Vault »). Aucun service n'est ajouté. Le Secrets Manager, qui n'existe pas dans le code, reste réservé aux secrets des applications ; la précision est notée dans ADR-0005.

*Ce qui existait déjà et répond à la décision*

| Point | Réponse |
|---|---|
| 2. Injection par le proxy seul | Scope Vault à usage unique, lié au proxy, au compte et à la session (ADR-0003, ADR-0035) |
| 3. Lecture et rotation par la Gateway | Droit par compte et par action (ADR-0114), secret jamais rendu |
| 4. Secret dynamique borné | Certificat SSH par session (ADR-0226) : signé pour une session, un compte et une cible, quelques minutes de validité, rien de stocké |
| Vidages mémoire | `RLIMIT_CORE=0` et `PR_SET_DUMPABLE=0` (ADR-0115) |
| SSRF | Adresses de cibles refusées par défaut (ADR-0222) |

Les comptes de base de données créés pour une session sont une décision à part, avec son propre ADR.

*Ce qui manquait au point 5, et deux défauts trouvés.* Chaque défaut a été montré par un test rouge avant d'être corrigé ; chacun pouvait rendre un compte inutilisable.

1. **Réponse perdue.** Connexion coupée pendant `chpasswd` : le Vault concluait « la cible a refusé, rien n'a changé » et jetait le nouveau secret, alors que la cible l'avait pris. Désormais, le secret n'est jeté que si rien n'a été envoyé, ou si la commande a échoué et que l'ancien secret ouvre encore. Dans tous les autres cas, le résultat est dit inconnu : secret conservé, `vault.rotate` en échec avec `outcome=unknown`.
2. **Deux rotations à la fois.** La seconde réglait le secret en attente de la première, encore en cours. Une rotation tient maintenant son secret en attente deux minutes (`rotation_held_until`, migration 024), et s'arrête d'elle-même trente secondes avant.

Le balayage du Vault règle ensuite les résultats inconnus, comptes manuels compris. Il interroge la cible, puis rend courant le nouveau secret ou jette l'attente ; il n'y change jamais un mot de passe. Si aucun des deux secrets n'ouvre, l'échec est compté et l'alerte `vault.rotation_overdue` part (ADR-0041).

*Point 6.* Un compte porte un **responsable** : un texte de 128 caractères au plus, affiché seulement, qui ne donne aucun droit. Il se donne à l'enregistrement ou par `PUT /vault/accounts/{id}/owner`, sous le droit `vault:account:owner`. L'écran montre aussi « résultat inconnu » depuis la dernière rotation non confirmée.

*Validation demandée*

| Épreuve | Test |
|---|---|
| Fuite dans API, journaux, audit, base ; vidage mémoire | `TestPostgresFlow_ASecretNeverLeavesTheVaultAndTheProxy_…` : huit processus réels, PostgreSQL, vraie connexion SSH ; valeurs témoins cherchées en clair, hexadécimal, base64 et encodage d'URL |
| Traces | Sans objet : aucun service n'émet de traces |
| SSRF | `TestSSHTargetChanger_ARefusedAddressReceivesNothing`, `pkg/targetdial` |
| Privilèges croisés, usage unique | `TestFetchCredential_RejectsWrongProxyIdentity`, `TestFetchCredential_ScopeTokenIsSingleUse`, et leurs équivalents PostgreSQL |
| Révocation | `TestDisableAccount_BlocksAuthorizeScope` |
| Rotation concurrente, réponse perdue | `rotation_unknown_test.go`, `TestPostgresStore_APendingVersionIsHeldByOne` |

*Choix renversables* : bail de deux minutes ; responsable en texte libre, non lié à un compte OpenBastion ; règlement par le balayage existant, sans nouveau réglage.

*Limites*

- Une cible qui applique le changement plus de deux minutes après une réponse perdue, alors que l'ancien secret ouvrait encore, peut faire jeter le bon secret.
- Un compte planifié ou « après usage » au résultat inconnu peut attendre une heure avant d'être réglé ; l'ancien secret est injecté entre-temps, et la session échoue s'il n'ouvre plus.
- Quand aucun secret n'ouvre, le Vault fait jusqu'à deux connexions refusées par heure sur la cible. Une politique de verrouillage très stricte peut y réagir.
