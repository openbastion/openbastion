# ADR-0196 — Le portail accueille par la reprise de session, les ressources et des favoris locaux

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

**Contexte** — Le portail liste le catalogue (`GET /me/accounts` : `id`, `name`, `protocol`, `approvalRequired`, `truncated`, 500 au plus) et les sessions (`GET /me/sessions`). Reprendre un travail demande de passer par la liste des sessions ; rien ne met en avant les comptes habituels. Le navigateur ne garde que des préférences non sensibles (thème, langue). Touche ADR-0161 (lectures en libre-service), ADR-0183 (routes), ADR-0184 (catalogue FR/EN). Écrans [01](../ui/proposition-ui-ux/ecrans/01-portail-accueil.md) et [02](../ui/proposition-ui-ux/ecrans/02-portail-ressources.md).

**Décision**

1. `/` montre les sessions actives triées par échéance, avec ticket (SSH), écran (RDP, VNC) et terminaison confirmée, puis les demandes en attente et les favoris. Le temps restant est recalculé toutes les 30 s dans le navigateur.
2. `/resources` offre cartes ou tableau, recherche et filtres portés par l'URL (`protocol`, `favorites`, `q`). Une action par compte : Reprendre, Voir la demande ou Demander l'accès.
3. Les favoris sont stockés dans le navigateur, sous une clé versionnée propre au `sub` du jeton, **identifiants de comptes seuls**. Un favori n'est purgé que si le catalogue est complet. Stockage refusé : mémoire seule, et l'écran le dit.
4. Aucun contrat serveur nouveau.
5. Refusé : connexion en un clic sans justification, fichier `.rdp`, adresse de la cible, jeton ou ticket dans l'URL ou le stockage.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Les favoris ne suivent pas l'utilisateur d'un poste à l'autre. Une personne qui a accès au profil du navigateur apprend quels identifiants de comptes sont favoris, y compris après déconnexion. L'état et la latence des cibles restent absents (ADR-0211).

**Alternatives envisagées**

- **Favoris côté serveur** : pas de fuite locale et synchronisation, mais une route, une table et des règles d'accès nouvelles. À reprendre si le stockage local est jugé trop exposé.
- **Stocker les noms des comptes** : plus lisible hors catalogue, mais renseigne davantage.
- **Connexion directe en un clic** : contournerait la justification et la durée.
