# ADR-0214 — Les demandeurs de session sont résolus par une lecture d'annuaire bornée et auditée

**Statut** `Proposé` · 14 décembre 2026 · soumis au propriétaire ; cet ADR n'autorise pas à lui seul l'implémentation.

**Contexte** — L'ADR-0198 livre la liste des sessions actives et le tiroir d'inspection. Le Session Broker expose `requestedBy` comme identifiant stable, pas comme nom d'affichage. Les écrans 05, 06, 12 et 13 de la proposition UI montrent un nom de demandeur, mais aucune route d'annuaire publique ne permet de le résoudre. `GET /me/profile` (ADR-0163) ne résout que l'identité de l'appelant connecté ; il ne doit pas être détourné pour lire les profils d'autres utilisateurs. Le navigateur ne doit ni contacter Authentication directement ni recevoir de capacité mTLS interne (ADR-0010, ADR-0123). L'ADR-0198 prévoit explicitement que la résolution du demandeur fasse l'objet d'un ADR distinct.

**Décision**

1. **Une projection dédiée, pas un annuaire de recherche.** La Gateway expose `GET /directory/users?ids=<id>&ids=<id>...`. Elle accepte de 1 à 50 identifiants distincts par appel, chacun borné à 256 octets. Les paramètres inconnus, les identifiants vides, les doublons, les contrôles et les listes dépassant 50 sont refusés en `400`. Aucun filtre libre, recherche par nom, pagination d'annuaire, export ou énumération globale n'est ajouté.
2. **Permission propre.** La Gateway exige une décision Authorization explicite sur la ressource `directory:users:*` et l'action `directory:users:read`, à partir de l'identité vérifiée du Bearer token. Refus : `403`. Aucun rôle codé en dur ni capacité UI ne remplace cette décision serveur. La permission est distincte de `accounts.list`, des permissions de session et de `audit:events:read`.
3. **Source de vérité Authentication.** La Gateway appelle une route interne dédiée de résolution en lot, accessible uniquement à la Gateway sous mTLS. Authentication retourne uniquement les profils actifs correspondant aux identifiants demandés. La réponse publique est une projection allowlistée : `id` et `displayName` non vide. Aucun email, nom de connexion, rôle, groupe, état MFA, fournisseur d'identité, attribut LDAP/AD, jeton ou donnée de sécurité ne sort. Les profils inconnus, supprimés ou désactivés sont omis sans distinguer ces cas.
4. **Pas de N+1.** Une seule requête en lot est émise par résolution UI, avec au plus 50 identifiants. Les identifiants répétés sont normalisés avant l'appel ; la réponse ne contient pas de doublon et ne promet aucun ordre autre que celui documenté par le contrat. La Gateway valide strictement la réponse amont, sa taille et l'appartenance de chaque ID à l'ensemble demandé ; une réponse inattendue ou mal formée vaut `503` sans résultat partiel.
5. **Lecture auditée avant réponse.** La Gateway écrit l'événement `directory.users.read` dans la chaîne d'audit avant de retourner les noms. L'événement attribue l'acteur vérifié et indique le nombre d'identifiants demandés ; il ne copie ni nom, ni email, ni attribut de profil. Si l'écriture d'audit échoue, la réponse est `503` sans nom. Cette lecture n'est pas assimilée à la lecture du journal d'audit de l'ADR-0212.
6. **Fail-closed et confidentialité HTTP.** La route renvoie `Cache-Control: no-store`. Elle n'accepte que `GET`, ne redirige pas, n'expose aucune route interne et ne renvoie jamais de profil partiel en cas de panne Authentication, d'erreur mTLS, de dépassement de délai ou de réponse hors contrat. Les réponses et erreurs ne révèlent pas si un identifiant demandé existe.
7. **Comportement Admin UI.** La liste active et le tiroir résolvent en une seule requête les identifiants `requestedBy` présents dans la page affichée. Si `directory:users:read` n'est pas accordé (`403`), si la route est indisponible (`503`) ou si un profil est absent, l'interface conserve les sessions autorisées et affiche l'identifiant stable à la place du nom. Elle ne conserve pas de nom périmé, ne tente pas de recherche alternative et ne réessaie qu'à la prochaine actualisation explicite. Le nom n'est jamais utilisé comme clé, filtre d'autorisation ou identité d'acteur.
8. **Contrat public et preuves.** OpenAPI décrit la route, ses limites, sa permission, son schéma strict et ses réponses `400`, `403` et `503`. Les tests couvrent les bornes, la déduplication, l'identité d'acteur forgée, l'absence de champs sensibles, les identifiants inconnus/inactifs, l'audit avant réponse, l'échec d'audit, les réponses amont mal formées et l'absence d'appel direct depuis le navigateur à Authentication.

**Conséquences**

- (+) Les noms d'affichage proviennent de la source d'identité active et sont résolus en lot ; aucune copie de profil n'est ajoutée à PostgreSQL ou au Session Broker.
- (+) La permission, l'identité de l'acteur, la preuve d'audit et la frontière mTLS restent côté serveur. Un opérateur non autorisé continue de voir les sessions qu'il peut lire, mais uniquement avec les identifiants.
- (+) La suppression ou désactivation d'un utilisateur ne laisse pas un nom mis en cache dans l'interface ; l'identifiant stable reste le repli explicite.
- (−) La résolution ajoute un appel Gateway → Authentication et un événement d'audit. Elle peut donc être indisponible indépendamment de la liste de sessions ; cette indisponibilité ne doit pas masquer les sessions.
- (−) Le nom affiché est celui connu d'Authentication au moment de la résolution, pas une preuve de l'identité historique au moment de la session. L'identifiant immuable demeure la référence d'audit.
- (−) Cette projection ne fournit ni recherche d'annuaire, ni gestion des utilisateurs, ni affichage des attributs de fédération. Ces besoins exigeraient des décisions et permissions distinctes.

**Alternatives envisagées**

- **Réutiliser `GET /me/profile`** : rejeté, cette route ne concerne que l'appelant vérifié et ne doit pas devenir un accès au profil d'un tiers.
- **Résoudre les noms dans le navigateur via Authentication** : rejeté, cela contournerait la Gateway et exposerait une frontière interne.
- **Ajouter `displayName` au Session Broker ou dupliquer les noms dans PostgreSQL** : rejeté, cela couple le cycle de vie des sessions à celui des identités et rend les noms obsolètes.
- **Renvoyer le profil complet ou permettre une recherche libre** : rejeté, la liste des sessions ne justifie pas une capacité d'énumération de l'annuaire.
- **Faire une requête par utilisateur** : rejeté, cela crée un N+1 non borné et multiplie les événements d'audit et les points de panne.
- **Masquer toute la liste si la résolution échoue** : rejeté, le nom est une amélioration de présentation, pas une condition d'autorisation de lecture de session.

**Validation attendue avant acceptation** — tests unitaires Gateway et Authentication, tests HTTP de contrat, tests mTLS de l'appel interne, tests Authorization ressource+action, tests d'audit fail-closed, test de charge sur une page de 50 sessions (un seul appel d'annuaire), tests Admin UI pour les replis `403`/`503`/profil absent, et vérification qu'aucune donnée de profil n'est mise en cache.
