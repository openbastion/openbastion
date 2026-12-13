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


## Précisions contractuelles — transport WebSocket

Le rattachement WebSocket est authentifié et autorisé côté Gateway à partir de l'identité vérifiée ; aucun identifiant fourni par le navigateur ne peut se substituer à cette identité. La Gateway vérifie l'origine contre une liste autorisée, la session active, le demandeur, le protocole et le droit de rattachement avant d'ouvrir le flux vers le proxy SSH. L'ADR doit préciser le mécanisme d'authentification compatible avec l'API WebSocket du navigateur avant implémentation ; aucun jeton Bearer, ticket de session ou secret ne doit être placé dans l'URL, les paramètres de requête ou les journaux. Si un ticket de rattachement dédié est nécessaire, il doit être éphémère, à usage unique, lié à la session et au protocole, et consommé côté Gateway.

Les limites de connexions simultanées, de taille de message, de débit entrant et sortant sont imposées côté serveur et configurables ; elles ne reposent pas sur le seul client. Les messages hors du sous-ensemble terminal / saisie / redimensionnement sont rejetés et ferment le rattachement. La déconnexion, révocation, expiration ou perte de l'enregistrement coupe le WebSocket. Aucun secret cible ni ticket réutilisable n'est envoyé au navigateur.
