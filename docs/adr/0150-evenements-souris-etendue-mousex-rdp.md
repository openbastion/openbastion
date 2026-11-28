# ADR-0150 — Événements de souris étendue MouseX RDP

**Statut** `Proposé` · 28 novembre 2026

## Contexte

L'ADR-0149 a livré l'entrée Fast-Path pour les scancodes, Unicode, la souris absolue standard (boutons 1 à 3 et molette verticale) et la synchronisation. Les événements de souris étendue restent exclus. Le modèle `RDPInputEvent` et les sérialiseurs slow-path/Fast-Path ne représentent aujourd'hui que `TS_POINTER_EVENT` / `TS_FP_POINTER_EVENT`.

MS-RDPBCGR définit `TS_POINTERX_EVENT` et `TS_FP_POINTERX_EVENT` pour les boutons étendus 4 et 5 (`XBUTTON1` et `XBUTTON2`). La capacité correspondante est `INPUT_FLAG_MOUSEX` (`0x0004`) dans le `TS_INPUT_CAPABILITYSET` envoyé par le client. Cette capacité client ne doit pas être confondue avec `INPUT_FLAG_FASTPATH_INPUT2` (`0x0020`), que le serveur annonce pour indiquer qu'il accepte Fast-Path Input.

OpenBastion doit conserver un seul chemin d'entrée audité (`SendInput`), avec le même ordre d'événements, la même validation stricte et le même repli slow-path lorsque Fast-Path n'est pas négocié. Annoncer une capacité sans prendre en charge les deux encodages déclarés ferait accepter au serveur des événements que le client ne sait pas émettre.

## Décision proposée

1. Ajouter un type explicite `RDPInputMouseX` à `RDPInputEvent`, distinct de `RDPInputMouse`. Il représente exclusivement les boutons étendus 4 et 5 en coordonnées absolues ; les flags MouseX ne sont jamais acceptés dans un événement souris standard.
2. Prendre en charge exclusivement `PTRXFLAGS_BUTTON1`, `PTRXFLAGS_BUTTON2` et `PTRXFLAGS_DOWN`. Un événement de pression doit désigner exactement un bouton étendu ; un événement de relâchement doit désigner exactement un bouton étendu sans `PTRXFLAGS_DOWN`. Refuser les combinaisons ambiguës, les bits réservés et tout champ sans rapport avec le type.
3. Sérialiser le type dans les deux transports :
   - slow-path : `TS_INPUT_EVENT` de type `INPUT_EVENT_MOUSEX` (`0x8002`) et corps `TS_POINTERX_EVENT` ;
   - Fast-Path : `TS_FP_POINTERX_EVENT`, `eventCode = FASTPATH_INPUT_EVENT_MOUSEX` (`2`), `eventFlags = 0`, puis `pointerFlags`, `xPos` et `yPos` conformément à MS-RDPBCGR.
   Le choix du transport reste celui de l'ADR-0149 : Fast-Path uniquement après annonce serveur `INPUT_FLAG_FASTPATH_INPUT2`, sinon slow-path.
4. Ajouter `INPUT_FLAG_MOUSEX` (`0x0004`) au `TS_INPUT_CAPABILITYSET` client (Confirm Active) uniquement lorsque les deux sérialiseurs et leurs tests sont livrés. Ne jamais modifier ni recopier le bit serveur `INPUT_FLAG_FASTPATH_INPUT2` dans les capacités client.
5. Préserver le contrat `SendInput`, l'ordre total, la borne de 128 événements, l'atomicité de la sérialisation (aucun octet écrit si un événement est invalide), `writeMu`, les deadlines, l'annulation et la fermeture fail-closed après une écriture partielle.
6. Conserver les événements MouseX dans le même pipeline de proxy et d'audit que les autres entrées. Aucun canal d'entrée direct, aucune route publique supplémentaire et aucun accès hors session autorisée ne sont introduits.
7. Ajouter des tests binaires de référence pour pression/relâchement XBUTTON1 et XBUTTON2, les deux transports, les lots mixtes, les flags invalides, les champs étrangers, la capacité annoncée et l'absence d'écriture sur erreur. Ajouter des tests d'interopérabilité Windows Server 2019/2022 en CI pour vérifier que les deux boutons atteignent la session distante.
8. Ne pas inclure dans cet incrément : souris relative (`INPUT_FLAG_MOUSE_RELATIVE` / `TS_RELPOINTER_EVENT`), molette horizontale (`TS_INPUT_FLAG_MOUSE_HWHEEL`), QoE, autres flags, événements inconnus ou modification de l'interface opérateur. Chacun nécessite un contrat et des preuves dédiés.

## Conséquences

- (+) Les boutons latéraux de souris sont représentables sans détourner les flags de la souris standard.
- (+) Le fallback slow-path préserve la compatibilité avec les serveurs qui n'annoncent pas Fast-Path Input.
- (+) La capacité `INPUT_FLAG_MOUSEX` reflète exactement ce que le client sait encoder dans les deux transports.
- (−) La molette horizontale et le mode relatif restent indisponibles ; l'interface ne propose pas encore de commande opérateur pour produire ces événements.
- (−) La validation finale dépend de scénarios Windows réels exécutés exclusivement par CI.

## Alternatives envisagées

- **Réutiliser `RDPInputMouse` et ses flags** : écartée, car les événements standard et étendus ont des codes et des espaces de flags distincts ; les mélanger rendrait la validation ambiguë.
- **N'implémenter MouseX qu'en Fast-Path** : écartée, car les événements seraient inutilisables avec le fallback slow-path de l'ADR-0149.
- **Annoncer `INPUT_FLAG_MOUSEX` avant de livrer les deux encodeurs** : écartée, car cela annoncerait une capacité non réellement prise en charge.
- **Inclure souris relative et molette horizontale** : écartée pour garder un incrément testable avec des sémantiques et capacités distinctes.

## Références

- [MS-RDPBCGR — Fast-Path Extended Mouse Event](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/c1d16633-3633-4868-b8ab-2b7e5f6d002a)
- [MS-RDPBCGR — Extended Mouse Event](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/2ef7632f-2f2a-4de7-ab58-2585cedcdf48)
- [MS-RDPBCGR — Input Capability Set](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/b3bc76ae-9ee5-454f-b197-ede845ca69cc)
- [MS-RDPBCGR — Fast-Path Input Event](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/76c4dd59-7ba0-445d-a03c-885212ab80f6)
