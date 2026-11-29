# ADR-0150 — Souris étendue Fast-Path RDP

**Statut** `Accepté` · 28 novembre 2026

## Contexte

L'ADR-0149 et la PR #333 livrent les entrées clavier et souris absolue standard en Fast-Path, avec négociation et fallback slow-path. Le profil actuel ne transporte pas les événements de souris étendue (`TS_POINTERX_EVENT` / `TS_FP_POINTERX_EVENT`) correspondant aux boutons latéraux 4 et 5.

MS-RDPBCGR définit `INPUT_FLAG_MOUSEX` (`0x0004`) dans `TS_INPUT_CAPABILITYSET`, envoyé par le client et le serveur. Le format Fast-Path dédié utilise `FASTPATH_INPUT_EVENT_MOUSEX` (code 2), distinct de `FASTPATH_INPUT_EVENT_MOUSE` (code 1). Les drapeaux `PTRXFLAGS_BUTTON1` et `PTRXFLAGS_BUTTON2` identifient les boutons latéraux ; `PTRXFLAGS_DOWN` distingue l'appui du relâchement. Le chemin slow-path possède le format équivalent `INPUT_EVENT_MOUSEX`.

Le support de `MOUSEX` est indépendant de la négociation Fast-Path Input (`INPUT_FLAG_FASTPATH_INPUT2`). Un serveur peut accepter la souris étendue en slow-path sans accepter Fast-Path Input. Les événements relatifs (`MOUSEREL`), QoE et autres événements non implémentés restent hors périmètre.

## Décision

1. Ajouter la prise en charge explicite des événements souris étendus pour les seuls boutons latéraux 4 et 5. Dans le contrat ScreenStream, ils correspondent aux bits DOM `buttons` `0x08` (back) et `0x10` (forward) ; le champ `Wheel` reste le seul chemin de molette. Ne pas modifier le comportement des boutons standard ni du mouvement absolu.
2. Représenter ces événements par un type d'entrée distinct (`RDPInputMouseExtended`) afin de ne pas confondre les bits de `TS_POINTER_EVENT` et ceux de `TS_POINTERX_EVENT`. Accepter uniquement `PTRXFLAGS_BUTTON1`, `PTRXFLAGS_BUTTON2` et `PTRXFLAGS_DOWN`, avec coordonnées absolues uint16 et validation stricte des combinaisons appui/relâchement. Refuser les bits inconnus et les combinaisons invalides avant toute écriture réseau.
3. Annoncer `INPUT_FLAG_MOUSEX` dans le `TS_INPUT_CAPABILITYSET` client uniquement lorsque l'implémentation prend effectivement en charge ces événements. Lire et conserver le drapeau correspondant dans le `TS_INPUT_CAPABILITYSET` serveur (Demand Active). Ne jamais déduire le support de `MOUSEX` du seul support Fast-Path.
4. Refuser un événement souris étendu avant toute écriture si le serveur n'a pas annoncé `INPUT_FLAG_MOUSEX`. Ne pas le convertir silencieusement en clic standard ni le perdre.
5. Lorsque le serveur annonce `INPUT_FLAG_MOUSEX` et `INPUT_FLAG_FASTPATH_INPUT2`, sérialiser l'événement en `TS_FP_POINTERX_EVENT` avec `eventCode = FASTPATH_INPUT_EVENT_MOUSEX` (2), `eventFlags = 0`, puis `pointerFlags`, `xPos` et `yPos` conformément à MS-RDPBCGR.
6. Lorsque le serveur annonce `INPUT_FLAG_MOUSEX` mais pas `INPUT_FLAG_FASTPATH_INPUT2`, utiliser le slow-path `TS_POINTERX_EVENT` (`INPUT_EVENT_MOUSEX`). Le fallback ne doit pas modifier l'ordre des événements ni leur sémantique.
7. Conserver les garanties de l'ADR-0149 : TLS comme protection externe, aucun chiffrement/MAC RDP interne ajouté, `writeMu`, deadlines, annulation, bornes de taille, fermeture fail-closed après écriture partielle et aucun octet écrit en cas de validation/sérialisation invalide.
8. Ajouter des tests binaires pour les deux boutons, appui/relâchement, coordonnées limites, flags interdits, négociation indépendante de Fast-Path, sélection Fast-Path/slow-path et refus sans écriture. Ajouter des tests de concurrence et de fuzzing sur la validation/sérialisation.
9. Étendre les tests d'interopérabilité Windows Server 2019/2022 en CI : boutons latéraux 4/5, appui et relâchement, coordonnées, serveur avec Fast-Path et fallback slow-path. Ne pas exécuter de tests Windows sur LT209227.
10. Ne pas implémenter `MOUSEREL`, QoE, souris supplémentaire, capture clipboard ou changement du contrat d'audit/session dans cet incrément. Chacun nécessite une décision et des preuves dédiées.

## Conséquences

- (+) Les boutons latéraux ScreenStream (`0x08`/`0x10`) sont transmis avec leur sémantique native et sans ambiguïté avec les drapeaux de la souris standard ; `Wheel` reste distinct.
- (+) La capacité `MOUSEX` est négociée indépendamment du transport Fast-Path ; les serveurs compatibles gardent le bénéfice Fast-Path et les autres utilisent le slow-path.
- (+) Les événements non pris en charge restent refusés explicitement plutôt que dégradés silencieusement.
- (−) La compatibilité dépend de l'annonce effective de `INPUT_FLAG_MOUSEX` par le serveur.
- (−) Les mouvements relatifs et QoE restent indisponibles.

## Alternatives envisagées

- **Réutiliser `RDPInputMouse` et ses `PointerFlags`** : écartée, car `TS_POINTER_EVENT` et `TS_POINTERX_EVENT` ont des espaces de drapeaux distincts ; un type séparé rend l'intention et la validation explicites.
- **Exiger Fast-Path pour `MOUSEX`** : écartée, car la capacité `INPUT_FLAG_MOUSEX` est indépendante de `INPUT_FLAG_FASTPATH_INPUT2` et le slow-path définit aussi `TS_POINTERX_EVENT`.
- **Dégrader les boutons 4/5 en boutons standard** : écartée, car cela change la sémantique de l'entrée et peut déclencher une action différente sur la cible.
- **Inclure `MOUSEREL` dans cet incrément** : écartée, car son format, sa capacité (`INPUT_FLAG_MOUSE_RELATIVE`) et ses règles de validation sont distincts.

## Références

- [MS-RDPBCGR — Input Capability Set](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/b3bc76ae-9ee5-454f-b197-ede845ca69cc)
- [MS-RDPBCGR — Fast-Path Input Event](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/76c4dd59-7ba0-445d-a03c-885212ab80f6)
- [MS-RDPBCGR — Extended Mouse Event](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/2ef7632f-2f2a-4de7-ab58-2585cedcdf48)
- [MS-RDPBCGR — Fast-Path Mouse Event](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/16a96ded-b3d3-4468-b993-9c7a51297510)
- [MS-RDPBCGR — Sending Fast-Path Input Event PDU](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/37879f07-d502-4426-b218-c6119f58349c)
