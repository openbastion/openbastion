# ADR-0201 — Le terminal web SSH passe par la Gateway et le proxy SSH, avec le même enregistrement

**Statut** `Accepté` · 14 décembre 2026. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)). Le propriétaire a autorisé la mise en œuvre le 14 décembre 2026.

**Contexte** — SSH ne s'utilise qu'avec un client natif et un ticket à usage unique (ADR-0134). Le navigateur n'a un flux interactif que pour RDP et VNC (ADR-0071). Touche ADR-0008 (enregistrer ou refuser). Écran [11](../ui/proposition-ui-ux/ecrans/11-portail-terminal-ssh.md).

**Décision**

1. La Gateway expose un rattachement WebSocket propre à une session SSH active de l'appelant et le relaie au proxy SSH, qui reste le seul à joindre la cible et à injecter le secret.
2. Mêmes règles que le client natif : demandeur seul, ticket à usage unique obtenu par `POST /sessions/{sessionId}/connect`, MFA, commandes enregistrées, coupure à l'échéance, à la révocation ou à la perte de l'enregistrement.
3. Le rattachement n'accepte que terminal, saisie et redimensionnement. Messages et débit bornés ; le nombre de connexions par session est plafonné côté serveur, valeur à fixer à la mise en œuvre.
4. Route `/sessions/:sessionId/terminal` : un onglet par session, 2 à 4 volets, une connexion par volet. Collage multiligne confirmé. Aucune reconnexion automatique.
5. Éteint par défaut par une variable de déploiement.
6. Refusé : connexion du navigateur à la cible ou au proxy, hôte saisi à la main, saisie diffusée à plusieurs sessions, secret remis au navigateur.
7. La bibliothèque de terminal retenue est `@xterm/xterm`, avec les extensions officielles `@xterm/addon-fit`, `@xterm/addon-attach`, `@xterm/addon-clipboard`, `@xterm/addon-program-status`, `@xterm/addon-web-fonts`, `@xterm/addon-web-links` et `@xterm/addon-search`. Toutes sont sous licence MIT ; les versions sont épinglées dans `web/user-portal/package.json` et son lockfile.
8. Les extensions ne contournent jamais le protocole de sécurité OpenBastion : `addon-attach` n'est activé qu'après validation du premier message d'attachement et ne construit ni URL ni ticket ; `addon-clipboard` passe par un fournisseur contrôlé par OpenBastion et les opérations sensibles restent soumises à la politique et à l'audit ; `addon-program-status` ne produit que des indications UI non fiables, jamais des décisions d'autorisation ; `addon-web-fonts` charge exclusivement des polices locales empaquetées, sans URL distante ; `addon-web-links` n'ouvre aucun lien automatiquement et impose une validation des destinations ; `addon-search` ne recherche que dans le tampon local du terminal ; `addon-fit` ne provoque que des demandes de redimensionnement bornées et limitées en fréquence.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (+) L'écosystème xterm.js apporte rendu terminal, attachement WebSocket, adaptation de taille, presse-papiers, état de programme, polices, liens et recherche, sans réimplémenter l'émulation VT.
- (−) Les extensions sont tierces et leur comportement doit rester encadré par les politiques OpenBastion. Les séquences d'échappement de la cible sont interprétées dans la page : surface d'attaque à borner (liens, titre, presse-papiers, état de programme). L'accessibilité d'un terminal reste limitée. La Gateway porte un trafic long.
- (−) `@xterm/addon-program-status` et `@xterm/addon-web-fonts` déclarent une dépendance peer sur `@xterm/xterm` 6.1.0-beta ; le User Portal épingle donc `@xterm/xterm` à `6.1.0-beta.340` pour satisfaire ces contrats. Cette préversion est un risque de stabilité explicite : elle devra être remplacée par une version stable compatible dès sa publication, après validation des tests du terminal.

**Alternatives envisagées**

- **Client natif seul** : sûr et livré, mais impose un logiciel sur le poste.
- **SSH dans le navigateur (WebAssembly)** : le navigateur détiendrait la session SSH et il faudrait lui ouvrir un tunnel vers le proxy.


## Précisions contractuelles — authentification WebSocket combinée

Ce mécanisme est le modèle commun des rattachements WebSocket initiés par un navigateur, y compris les flux d'écran RDP/VNC et le terminal SSH ; le premier message applicatif et les droits vérifiés restent spécifiques au protocole. Le navigateur utilise une authentification à deux niveaux, sans transmettre de bearer token ni de ticket dans l'URL :

1. **Handshake HTTP Upgrade :** la connexion WebSocket est de même origine et transporte automatiquement un cookie opaque de rattachement HttpOnly, Secure, SameSite=Strict, limité au chemin /sessions/ de la Gateway. Il est émis par la Gateway après une authentification HTTPS existante ; il ne contient pas le bearer token et ne le remplace pas pour les autres routes REST. La Gateway valide le cookie, l'état de la session d'authentification, la politique CSRF applicable et l'en-tête Origin contre une liste exacte d'origines autorisées. Les connexions inter-origines et les origines absentes ou non reconnues sont refusées. Le cookie n'est pas lisible par JavaScript.
2. **Autorisation du rattachement :** après le handshake, le premier message applicatif doit contenir un ticket de rattachement opaque obtenu par une requête HTTPS authentifiée distincte. Ce ticket est à usage unique, à durée très courte (30 secondes au plus), lié côté serveur à l'utilisateur vérifié, à la session OpenBastion, au protocole SSH, au type de canal et à l'appareil logique. Sa consommation est atomique ; un ticket expiré, déjà consommé, révoqué ou lié à un autre contexte ferme le rattachement avant tout accès au proxy.

Le ticket de rattachement n'est pas le credential cible et ne remplace pas le ticket de connexion géré par le Session Broker. Il ne peut être utilisé qu'après validation du cookie de handshake ; il n'est accepté ni dans une query string, ni dans un sous-protocole WebSocket, ni dans un en-tête journalisé, ni dans les traces. La Gateway ne journalise que l'identifiant de corrélation et le résultat, jamais le ticket ou le cookie. Le contrat de l'endpoint HTTPS qui délivre le ticket de rattachement est publié dans OpenAPI avant implémentation. Le schéma OpenAPI ScreenAttach existant, qui ne décrit actuellement que le cookie, est mis à jour avant implémentation pour documenter explicitement les deux étapes ; aucun contrat cookie-seul divergent ne doit subsister.

La Gateway vérifie également la session active, le demandeur, le protocole et le droit de rattachement avant d'ouvrir le flux vers le proxy SSH. Les limites de connexions simultanées, de taille de message, de débit entrant et sortant sont imposées côté serveur et configurables. Les messages hors du sous-ensemble terminal / saisie / redimensionnement sont rejetés et ferment le rattachement. La déconnexion, révocation, expiration du cookie, invalidation de la session ou perte de l'enregistrement coupe le WebSocket. Aucun secret cible ni ticket réutilisable n'est envoyé au navigateur.


## Contrat de rattachement WebSocket

Le contrat commun est à deux niveaux et s'applique aux flux écran RDP/VNC existants comme au terminal SSH :

1. `POST /sessions/{sessionId}/connect` reste l'action qui ouvre la connexion auprès du Session Broker. Pour SSH, le client natif conserve le contrat `ConnectionTicket`. Le client navigateur demande `transport: web_terminal` ; la Gateway conserve alors le ticket proxy et ne renvoie que `TerminalAttach`. Pour RDP/VNC, la réponse reste `ScreenAttach`. Dans les deux cas, la Gateway pose `ob_session_attach`, cookie opaque `HttpOnly`, `Secure`, `SameSite=Strict`, limité à `/sessions/{sessionId}`. Il est lié à l'utilisateur vérifié et à la session ; il n'est jamais lisible par JavaScript et ne contient aucun bearer token.
2. `POST /sessions/{sessionId}/attach-ticket`, authentifié par Bearer et accompagné automatiquement du cookie, délivre un ticket de rattachement opaque. Le corps nomme l'`attachId` opaque généré par la Gateway pour la connexion ouverte par le `POST /connect` correspondant. Chaque volet effectue son propre `POST /connect` et reçoit son propre `attachId` ; la Gateway conserve le ticket proxy associé. Elle vérifie le propriétaire, l'état actif de la session, le protocole, le cookie et le canal lié à cet `attachId`. Le ticket expire au plus tard 30 secondes après son émission, est consommé atomiquement une seule fois et est lié à l'utilisateur, la session, le protocole, le canal et l'`attachId`. La réponse est `Cache-Control: no-store`.
3. Le navigateur ouvre ensuite `/sessions/{sessionId}/screen` ou `/sessions/{sessionId}/terminal` sur la même origine. Le handshake HTTP Upgrade utilise le cookie ; l'en-tête `Origin` est comparé à la liste exacte des origines autorisées. Après l'Upgrade, le premier message applicatif est un message texte JSON `{"type":"attach","ticket":"…"}`. La Gateway valide et consomme le ticket avant tout appel au proxy. Le ticket n'est jamais accepté dans une URL, un sous-protocole ou un en-tête, et n'est jamais journalisé ni placé dans une trace.

Le cookie ne suffit jamais à ouvrir un flux : chaque volet doit présenter son propre ticket à usage unique. Le cookie est stable pour le couple utilisateur/session pendant la durée de la session ; les connexions individuelles et leurs tickets restent distincts. Le serveur limite à quatre rattachements SSH simultanés par session ; la limite est appliquée avant le dial du proxy. Le flux terminal utilise ensuite le sous-protocole `openbastion.terminal.v1` et n'autorise que les messages terminal, saisie et redimensionnement. Le contrat binaire détaillé du flux terminal et les limites exactes de débit/taille seront figés avant l'implémentation du relais SSH.

Le client ne tente aucune reconnexion automatique. Une nouvelle connexion exige une nouvelle action de l'opérateur, un ticket de connexion valide et un nouveau ticket de rattachement.
