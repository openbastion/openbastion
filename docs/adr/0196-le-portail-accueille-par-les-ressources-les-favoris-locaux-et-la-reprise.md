# ADR-0196 — Le portail accueille par la reprise de session, les ressources et des favoris locaux

**Statut** `Accepté` · 12 décembre 2026. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; le propriétaire a autorisé la mise en œuvre le 12 décembre 2026.

**Contexte** — Le portail liste le catalogue (`GET /me/accounts` : `id`, `name`, `protocol`, `approvalRequired`, `truncated`, 500 au plus) et les sessions (`GET /me/sessions`). Reprendre un travail demande de passer par la liste des sessions ; rien ne met en avant les comptes habituels. Le navigateur ne garde que des préférences non sensibles (thème, langue). Touche ADR-0161 (lectures en libre-service), ADR-0183 (routes), ADR-0184 (catalogue FR/EN), ADR-0213 (profils natifs et lancement sécurisé). Écrans [01](../ui/proposition-ui-ux/ecrans/01-portail-accueil.md) et [02](../ui/proposition-ui-ux/ecrans/02-portail-ressources.md).

**Décision**

1. `/` montre les sessions actives triées par échéance, avec ticket (SSH), écran (RDP, VNC) et terminaison confirmée, puis les demandes en attente et les favoris. Le temps restant est recalculé toutes les 30 s dans le navigateur.
2. `/resources` offre cartes ou tableau, recherche et filtres portés par l'URL (`protocol`, `favorites`, `q`). Une action par compte : Reprendre, Voir la demande ou Demander l'accès.
3. Les favoris sont stockés dans le navigateur, sous une clé versionnée propre au `sub` du jeton, **identifiants de comptes seuls**. Un favori n'est purgé que si le catalogue est complet. Stockage refusé : mémoire seule, et l'écran le dit.
4. Aucun contrat serveur nouveau.
5. **Profils de connexion natifs — clarification par ADR-0213.** Le refus initial du téléchargement de profils `.rdp` est remplacé par les règles de l'ADR-0213. Depuis la fiche d'une ressource autorisée, le portail peut proposer le téléchargement d'un profil natif non secret, uniquement pour une combinaison protocole / client / système déclarée compatible et testée :
   - OpenSSH : `ssh_config` dirigé vers le SSH Proxy ;
   - PuTTY : fichier d'import Windows `.reg`, créant une session PuTTY nommée dirigée vers le SSH Proxy ;
   - RDP : fichier `.rdp` dirigé exclusivement vers le RDP Proxy ;
   - Remmina : fichier `.remmina` pour les protocoles et versions testés, via le proxy correspondant ;
   - VNC : profil Remmina ou lancement par le Desktop Client, uniquement selon le chemin proxy effectivement validé ;
   - OpenBastion : conteneur déclaratif versionné `.obconn`, sans capacité d'accès ni exécution par défaut.
   
   Un profil ne contient jamais de mot de passe, clé privée, credential cible, jeton, ticket, cookie, grant MFA ou secret réutilisable. Il ne contient aucune adresse de cible ni endpoint arbitraire : l'endpoint provient de la configuration serveur. Le téléchargement d'un profil ne crée pas de session et ne vaut pas autorisation de connexion. Chaque lancement repasse par les parcours d'autorisation existants et par le Session Broker, qui émet un ticket à usage unique au moment du lancement. Pour RDP, aucun ticket ni identifiant n'est placé dans `password 51:` ou dans un champ d'identifiants mémorisés ; le lancement natif reste masqué tant que l'échange de ticket de bout en bout n'est pas testé. Les règles détaillées, les formats, les limites d'interopérabilité et l'audit sont définis par ADR-0213.
6. Refusé : connexion en un clic qui contourne la justification, l'approbation, la durée de session ou le Session Broker ; connexion directe à la cible ; stockage d'un secret ou d'un ticket dans un profil, une URL, le stockage navigateur, les arguments de processus ou l'environnement.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Les favoris ne suivent pas l'utilisateur d'un poste à l'autre. Une personne qui a accès au profil du navigateur apprend quels identifiants de comptes sont favoris, y compris après déconnexion. L'état et la latence des cibles restent absents (ADR-0211).
- (+) Les profils OpenSSH, PuTTY `.reg`, RDP `.rdp`, Remmina `.remmina` et OpenBastion `.obconn` peuvent être téléchargés sans exposer de credential ; le lancement demeure soumis au Broker et aux contrôles décrits par ADR-0213.
- (−) La disponibilité de chaque profil dépend des tests d'interopérabilité et de la capacité réelle du proxy ; un fichier téléchargeable ne signifie pas que le lancement natif est activé.

**Alternatives envisagées**

- **Favoris côté serveur** : pas de fuite locale et synchronisation, mais une route, une table et des règles d'accès nouvelles. À reprendre si le stockage local est jugé trop exposé.
- **Stocker les noms des comptes** : plus lisible hors catalogue, mais renseigne davantage.
- **Connexion directe en un clic** : contournerait la justification et la durée.


## Précisions contractuelles — profils natifs (alignement ADR-0213)

Le point 4 (« Aucun contrat serveur nouveau ») concerne le catalogue, les favoris et la navigation de cet ADR ; il ne supprime pas le contrat de téléchargement de profil explicitement prévu par ADR-0213. Ce téléchargement porte sur une session existante dont la création et l'autorisation ont déjà été acceptées par le Session Broker. Une simple visibilité de la ressource ou le libellé « Autorisé » ne constitue pas à lui seul une session ni un droit de connexion.

Le profil est un artefact de configuration non secret ; il ne contient ni ticket ni identifiant de session réutilisable comme capacité d'accès. Le téléchargement est distinct de « Accès immédiat », qui déclenche le parcours de lancement et l'émission d'un nouveau ticket éphémère. Le contrat de téléchargement utilise la route générique GET /sessions/{sessionId}/profile?format={format} ; le paramètre format sélectionne un format autorisé dans une liste blanche, sans constituer une donnée d'autorisation. Le portail ne présente les actions que si la combinaison protocole / client / système est déclarée compatible ; une combinaison non validée reste indisponible.
