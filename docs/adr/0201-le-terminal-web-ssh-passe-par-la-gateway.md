# ADR-0201 — Le terminal web SSH passe par la Gateway et le proxy SSH, avec le même enregistrement

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

**Contexte** — SSH ne s'utilise qu'avec un client natif et un ticket à usage unique (ADR-0134). Le navigateur n'a un flux interactif que pour RDP et VNC (ADR-0071). Touche ADR-0008 (enregistrer ou refuser). Écran [11](../ui/proposition-ui-ux/ecrans/11-portail-terminal-ssh.md).

**Décision**

1. La Gateway expose un rattachement WebSocket propre à une session SSH active de l'appelant et le relaie au proxy SSH, qui reste le seul à joindre la cible et à injecter le secret.
2. Mêmes règles que le client natif : demandeur seul, ticket à usage unique obtenu par `POST /sessions/{sessionId}/connect`, MFA, commandes enregistrées, coupure à l'échéance, à la révocation ou à la perte de l'enregistrement.
3. Le rattachement n'accepte que terminal, saisie et redimensionnement. Messages et débit bornés ; le nombre de connexions par session est plafonné côté serveur, valeur à fixer à la mise en œuvre.
4. Route `/sessions/:sessionId/terminal` : un onglet par session, 2 à 4 volets, une connexion par volet. Collage multiligne confirmé. Aucune reconnexion automatique.
5. Éteint par défaut par une variable de déploiement.
6. Refusé : connexion du navigateur à la cible ou au proxy, hôte saisi à la main, saisie diffusée à plusieurs sessions, secret remis au navigateur.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Une bibliothèque de terminal tierce est nécessaire, soumise à l'accord du propriétaire au moment du choix. Les séquences d'échappement de la cible sont interprétées dans la page : surface d'attaque nouvelle, à borner (liens, titre, presse-papiers). L'accessibilité d'un terminal reste limitée. La Gateway porte un trafic long.

**Alternatives envisagées**

- **Client natif seul** : sûr et livré, mais impose un logiciel sur le poste.
- **SSH dans le navigateur (WebAssembly)** : le navigateur détiendrait la session SSH et il faudrait lui ouvrir un tunnel vers le proxy.


## Précisions contractuelles — authentification WebSocket combinée

Ce mécanisme est le modèle commun des rattachements WebSocket initiés par un navigateur, y compris les flux d'écran RDP/VNC et le terminal SSH ; le premier message applicatif et les droits vérifiés restent spécifiques au protocole. Le navigateur utilise une authentification à deux niveaux, sans transmettre de bearer token ni de ticket dans l'URL :

1. **Handshake HTTP Upgrade :** la connexion WebSocket est de même origine et transporte automatiquement un cookie opaque de rattachement HttpOnly, Secure, SameSite=Strict, limité au chemin /sessions/ de la Gateway. Il est émis par la Gateway après une authentification HTTPS existante ; il ne contient pas le bearer token et ne le remplace pas pour les autres routes REST. La Gateway valide le cookie, l'état de la session d'authentification, la politique CSRF applicable et l'en-tête Origin contre une liste exacte d'origines autorisées. Les connexions inter-origines et les origines absentes ou non reconnues sont refusées. Le cookie n'est pas lisible par JavaScript.
2. **Autorisation du rattachement :** après le handshake, le premier message applicatif doit contenir un ticket de rattachement opaque obtenu par une requête HTTPS authentifiée distincte. Ce ticket est à usage unique, à durée très courte (30 secondes au plus), lié côté serveur à l'utilisateur vérifié, à la session OpenBastion, au protocole SSH, au type de canal et à l'appareil logique. Sa consommation est atomique ; un ticket expiré, déjà consommé, révoqué ou lié à un autre contexte ferme le rattachement avant tout accès au proxy.

Le ticket de rattachement n'est pas le credential cible et ne remplace pas le ticket de connexion géré par le Session Broker. Il ne peut être utilisé qu'après validation du cookie de handshake ; il n'est accepté ni dans une query string, ni dans un sous-protocole WebSocket, ni dans un en-tête journalisé, ni dans les traces. La Gateway ne journalise que l'identifiant de corrélation et le résultat, jamais le ticket ou le cookie. Le contrat de l'endpoint HTTPS qui délivre le ticket de rattachement est publié dans OpenAPI avant implémentation. Le schéma OpenAPI ScreenAttach existant, qui ne décrit actuellement que le cookie, est mis à jour avant implémentation pour documenter explicitement les deux étapes ; aucun contrat cookie-seul divergent ne doit subsister.

La Gateway vérifie également la session active, le demandeur, le protocole et le droit de rattachement avant d'ouvrir le flux vers le proxy SSH. Les limites de connexions simultanées, de taille de message, de débit entrant et sortant sont imposées côté serveur et configurables. Les messages hors du sous-ensemble terminal / saisie / redimensionnement sont rejetés et ferment le rattachement. La déconnexion, révocation, expiration du cookie, invalidation de la session ou perte de l'enregistrement coupe le WebSocket. Aucun secret cible ni ticket réutilisable n'est envoyé au navigateur.
