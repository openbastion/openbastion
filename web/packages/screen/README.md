# @openbastion/screen

Le client du protocole d'écran de la Gateway ([ADR-0162](../../../docs/adr/0162-le-visualiseur-d-ecran-est-un-paquet-partage-entre-l-admin-ui-et-le-user-portal.md)), partagé par l'Admin UI et le User Portal.

- `protocol.ts` : encodage et décodage des messages (ADR-0071, ADR-0092, ADR-0095, ADR-0096, ADR-0133).
- `keys.ts` : clavier en keysym (VNC) et en scancode (RDP), boutons.
- `ScreenView` : le canvas, les entrées, le redimensionnement, le presse-papiers et la fin d'écran.

## Ce que le paquet ne fait pas

- **Aucune route** : l'application lui donne le chemin d'attachement que `POST /sessions/{id}/connect` a rendu. `attachUrl` refuse tout ce qui n'est pas un chemin `/sessions/…` de l'origine de la page.
- **Un ticket à usage unique** (ADR-0201) : l'application donne `requestTicket`, appelée juste avant l'ouverture de la socket. L'écran dit le ticket dans son premier message, `{"type":"attach","ticket":"…"}`, et ne le garde pas. Un ticket refusé n'ouvre aucune socket.
- **Aucun jeton, cookie ni stockage** : le ticket reste côté Gateway, dans le cookie `HttpOnly` que le navigateur rend seul au WebSocket.
- **Aucun texte propre** : l'application passe `text` (`ScreenText`), avec ses mots et sa langue, et dit ce que signifie chaque code de fin.
- **Pas de collage de secret** : une application qui l'offre (l'Admin UI, ADR-0133) le rend par `renderPaste`.

Le paquet est consommé en source, comme `@openbastion/ui` : ses tests tournent dans les applications qui l'utilisent (`web/admin-ui/src/pages/screen/screen.test.tsx`).
