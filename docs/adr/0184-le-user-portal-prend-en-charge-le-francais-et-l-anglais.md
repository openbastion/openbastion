# ADR-0184 — Le User Portal prend en charge le français et l'anglais, avec une préférence locale

**Statut** `Accepté` · 7 décembre 2026 · sur instruction du propriétaire du projet (« Le User Portal doit être multi-lang comme pour Admin UI »).

**Contexte**

- Le User Portal ne proposait que des textes français centralisés dans `shared/text.ts`, alors que l'Admin UI dispose du français et de l'anglais, d'un sélecteur sur la connexion et dans l'application, et d'une préférence locale.
- Les textes sont transmis au paquet partagé `@openbastion/auth-ui` par l'application (ADR-0165) : l'application reste propriétaire de ses traductions.
- Les dates, heures, recherches insensibles à la casse et libellés accessibles doivent suivre la langue choisie, pas seulement les titres visibles.

**Décision**

1. **Langues livrées** : français (`fr`) par défaut et anglais (`en`). Le français est la langue de référence ; chaque chaîne statique du catalogue français doit avoir une traduction anglaise. Le catalogue anglais référence les chaînes sources françaises, et le test de parité force la mise à jour des traductions lors d'un changement de texte. Les messages calculés (pluriels, durées, erreurs, noms d'étapes et fins de session) sont traduits avec leurs paramètres.
2. **Préférence navigateur** : `openbastion.user-portal.language.v1` dans `localStorage`, avec validation stricte de `fr` ou `en`. Une valeur absente, invalide ou inaccessible retombe sur `fr`. Cette préférence est purement locale : elle n'est ni liée au compte ni envoyée au serveur.
3. **Changement immédiat** : un sélecteur accessible est présent sur la connexion et dans la coque authentifiée. Le changement ne recharge pas la page, met à jour `document.documentElement.lang` et provoque le rendu de toutes les pages dans la langue active.
4. **Périmètre** : connexion locale, annuaire et OIDC, passkeys, MFA et enrôlement, navigation, ressources, demandes, approbations, sessions, écran distant, presse-papiers, transferts, activité, profil, erreurs, états vides et attributs d'accessibilité.
5. **Formatage** : les dates et heures utilisent `fr-FR` ou `en-GB`; la recherche locale utilise la locale active. Les identifiants, noms de ressources, valeurs fournies par le serveur et données d'audit ne sont pas traduits.
6. **Contrôle de parité** : les tests échouent si une chaîne statique française n'a pas d'entrée anglaise ; ils couvrent également le changement de langue, la persistance locale, les messages dynamiques et les deux surfaces de connexion/application.

**Conséquences**

- (+) L'utilisateur peut utiliser le portail entier en français ou en anglais, sans déconnexion ni rechargement lors du changement de langue.
- (+) La langue ne devient pas une donnée d'identité ou de profil et n'élargit aucun accès.
- (+) Les composants partagés restent indépendants de la langue : le portail leur transmet les textes dans la langue active.
- (−) Deux catalogues doivent être maintenus. Le test de parité empêche les omissions statiques, mais une traduction peut rester sémantiquement incorrecte ; la revue humaine reste nécessaire.
- (−) La préférence est propre au navigateur et à cette application ; elle ne se synchronise pas entre appareils ni avec l'Admin UI.
- (−) L'anglais livré est `en-GB`. Aucun autre dialecte ou langue n'est annoncé comme pris en charge.

**Alternatives envisagées**

- **Déduire la langue du navigateur à chaque visite** : écarté ; le portail doit rester prévisible et suivre le choix explicite de l'utilisateur.
- **Stocker la langue dans le profil serveur** : écarté ; ce réglage de présentation ne justifie ni endpoint ni donnée personnelle supplémentaire.
- **Traduire seulement la navigation et la connexion** : écarté ; les messages d'erreur, les sessions et les actions sensibles doivent rester compréhensibles dans la langue sélectionnée.


**État de mise en œuvre**

- Catalogues de référence `src/shared/i18n/locales/fr.ts` et `en.ts`; la parité des chaînes statiques est vérifiée automatiquement. Les messages calculés et les raisons de fin de session ont des tests dédiés.
- `language.ts` gère la préférence locale et l'abonnement React ; `LanguageSwitcher` est rendu sur la connexion, le retour OIDC et la coque authentifiée.
- Le formatage localisé des dates/heures et la recherche du catalogue suivent `fr-FR` ou `en-GB`.
- Validation locale : `make ui-test` (Admin UI 433/433, User Portal 244/244) et `make ui-build` (Admin UI et User Portal réussis).

**Mise en œuvre** (7 décembre 2026, commit `371cb1e`, PR openbastion/openbastion#435)

- Catalogues `web/user-portal/src/shared/i18n/locales/fr.ts` et `en.ts`, préférence `openbastion.user-portal.language.v1`, sélecteur `LanguageSwitcher`.
- **Preuves** : `i18n.test.tsx` (parité des catalogues, changement de langue, persistance, messages calculés) ; le même test en navigateur réel qu'ADR-0183.
