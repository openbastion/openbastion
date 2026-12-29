# `@openbastion/terminal`

Un volet de terminal web, partagé par le User Portal et l'Admin UI : SSH (ADR-0201) et shell dans un pod Kubernetes (ADR-0238). Le navigateur ne voit qu'un flux ; le proxy qui le sert est choisi par la Gateway.

- `contract.ts` tient chaque réponse de la Gateway à son contrat : rattachement, ticket à usage unique, accusé. Un champ inconnu est refusé.
- `pane.ts` est un volet : un terminal, une connexion, une utilisation. Il ne se reconnecte jamais seul, et demande confirmation avant de coller un texte qui pourrait s'exécuter.
- Pour un compte Kubernetes par étiquettes, le volet passe par l'état `choosing` : l'application montre `offer.pods`, et `choosePod` envoie le choix. Le proxy le vérifie.
- `ends.ts` explique la fin d'un terminal Kubernetes, à partir de la liste fermée de `pkg/terminalstream`. Le texte du proxy ou du cluster n'est jamais affiché.

Le paquet n'a ni route, ni jeton, ni stockage : l'application lui donne ses deux requêtes et ses mots (`TerminalSource`). Il est chargé à la demande, avec xterm. Ses tests vivent dans les deux applications.
