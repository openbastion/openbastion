# ADR-0151 — La souris relative RDP utilise MOUSEREL sans conversion absolue

**Statut** `Proposé` · 29 novembre 2026

## Contexte

Les ADR-0149 et ADR-0150 livrent les entrées Fast-Path clavier/souris absolue et les boutons latéraux, avec fallback slow-path lorsque Fast-Path Input2 n'est pas négocié. Le contrat ScreenStream ne transporte aujourd'hui que des coordonnées absolues (`InputPointer.X/Y`). Les applications qui capturent le pointeur — notamment les consoles 3D et les environnements de type KVM — ont besoin de deltas relatifs sans repositionnement du curseur à chaque événement.

MS-RDPBCGR définit un événement distinct `TS_RELPOINTER_EVENT` (`INPUT_EVENT_MOUSEREL`, `0x8004`) et sa variante Fast-Path `TS_FP_RELPOINTER_EVENT` (event code 5). Les deltas X/Y sont des entiers signés 16 bits. Le support client est annoncé par `INPUT_FLAG_MOUSE_RELATIVE` (`0x0080`) dans `TS_INPUT_CAPABILITYSET`. Microsoft précise que le serveur doit ignorer ce drapeau si la version protocolaire annoncée dans `TS_UD_CS_CORE` est inférieure à `0x00080011`.

Le client OpenBastion annonce actuellement `rdpClientVersion = 0x00080004`. L'activation de MOUSEREL implique donc une décision explicite sur cette version annoncée et une preuve d'interopérabilité Windows Server 2019/2022 ; il ne suffit pas d'ajouter un type d'événement. Les formats absolu, étendu (`MOUSEX`) et relatif ont des sémantiques distinctes et ne doivent pas être convertis silencieusement les uns dans les autres.

## Décision proposée

1. Ajouter un type ScreenStream distinct `InputPointerRelative`. Pour ce type uniquement, les champs `X` et `Y` du message fixe de 16 octets représentent respectivement `xDelta` et `yDelta` signés en complément à deux (`int16`). Ne pas modifier le format ni l'interprétation de `InputPointer` absolu.
2. Valider les deltas dans l'intervalle `[-32768, 32767]` par construction du champ wire, sans les comparer aux dimensions du framebuffer. Rejeter les événements relatifs contenant des champs clavier, `Wheel` non nul, des bits de bouton hors du sous-ensemble explicitement supporté, ou une combinaison incohérente. Un événement sans déplacement ni transition de bouton est un no-op et n'est pas transmis.
3. Limiter le premier incrément aux mouvements relatifs et aux trois boutons standards DOM (`Buttons` bits `0x01`, `0x02`, `0x04`). Les boutons latéraux 4/5 restent pris en charge par le chemin absolu `MOUSEX` ; ils sont refusés en mode relatif jusqu'à une décision dédiée. La molette reste portée par le chemin absolu existant ; aucune interprétation de `Wheel` n'est ajoutée à `MOUSEREL` dans cet incrément.
4. Représenter le mouvement par un type RDP dédié (`RDPInputMouseRelative`) avec deltas `int16` distincts de `X/Y` absolus. Représenter les boutons standards par les seuls `PTRFLAGS_BUTTON1/2/3` et `PTRFLAGS_DOWN`, associés à `xDelta/yDelta` dans le même événement. Refuser les flags inconnus et les mélanges avec `PointerFlags`/`PointerXFlags` absolus avant toute écriture réseau.
5. Annoncer `INPUT_FLAG_MOUSE_RELATIVE` (`0x0080`) uniquement avec une version `TS_UD_CS_CORE` au moins égale à `0x00080011`. La valeur `rdpClientVersion` ne doit pas être relevée sans tests de compatibilité sur toute la matrice Windows Server 2019/2022 et sans vérifier les autres chemins de négociation. Si cette version ne peut pas être annoncée sans régression, ne pas annoncer le drapeau et refuser le mode relatif.
6. Quand Fast-Path Input2 est disponible, sérialiser en `TS_FP_RELPOINTER_EVENT` avec `eventCode = FASTPATH_INPUT_EVENT_MOUSEREL` (5), `eventFlags = 0`, `pointerFlags`, `xDelta` et `yDelta`. Sinon, utiliser `TS_RELPOINTER_EVENT` (`INPUT_EVENT_MOUSEREL`, `0x8004`). Le fallback conserve exactement les deltas et l'ordre des événements ; il ne convertit jamais en coordonnées absolues.
7. L'entrée en mode relatif doit être explicite côté opérateur (capture/pointer lock du navigateur) et représentée par le type ScreenStream dédié. Ne jamais inférer ce mode d'un déplacement absolu, ni l'activer automatiquement à l'ouverture d'une session. La sortie du mode relatif revient au chemin absolu après libération des boutons maintenus.
8. Maintenir l'état des boutons dans l'adaptateur RDP et intégrer `InputReleaseAll` : à la perte de focus, à la sortie du pointer lock, à la révocation ou à la fermeture, émettre les relâchements nécessaires avant de réinitialiser l'état. Un échec d'émission conserve le comportement fail-closed déjà appliqué aux entrées RDP.
9. Pour l'enregistrement/replay (ADR-0091), conserver les deltas relatifs comme événements source horodatés. La position du pointeur rendue dans les images reste bornée aux dimensions du bureau et est calculée séparément ; ne pas réécrire les deltas enregistrés en coordonnées absolues. L'algorithme d'accumulation et son comportement aux bords doivent être testés de manière déterministe.
10. Ajouter des tests binaires slow-path/Fast-Path, signes et bornes int16, événements de boutons avec deltas nuls, rejet des flags inconnus, absence d'écriture sur lot invalide, fallback sans perte, concurrence, fuzzing et `InputReleaseAll`. Ajouter des tests d'interopérabilité Windows Server 2019/2022 pour déplacement relatif positif/négatif et appui/relâchement. Les tests Windows restent exclusivement dans la CI ; aucun test Windows sur LT209227.

## Conséquences

- (+) Les applications qui nécessitent un pointeur capturé reçoivent des deltas natifs, sans conversion approximative depuis des coordonnées absolues.
- (+) Le mode relatif reste opt-in et séparé du chemin absolu déjà éprouvé.
- (+) Fast-Path et slow-path transportent la même sémantique ; le fallback ne change pas le mouvement.
- (+) Les événements source restent rejouables et auditables sans perdre leur nature relative.
- (−) La compatibilité dépend de la version protocolaire annoncée dans `TS_UD_CS_CORE` ; le passage de `0x00080004` à `0x00080011` est un risque d'interopérabilité à mesurer.
- (−) Les boutons latéraux et la molette ne sont pas inclus dans le premier incrément relatif.
- (−) Le mode relatif exige une intégration explicite du pointer lock dans le client opérateur et une gestion rigoureuse de la perte de focus.

## Alternatives envisagées

- **Convertir les coordonnées absolues en deltas dans le proxy** : écartée, car la conversion perd la précision, amplifie le jitter et ne permet pas de représenter correctement un pointeur capturé.
- **Réutiliser `InputPointer` et changer l'interprétation de X/Y selon l'état UI** : écartée, car elle rend le contrat ambigu et expose les clients existants à une interprétation différente.
- **Convertir les deltas relatifs en coordonnées absolues comme fallback** : écartée, car cela change la sémantique et peut provoquer des sauts ou des blocages au bord du bureau.
- **Annoncer `INPUT_FLAG_MOUSE_RELATIVE` avec la version actuelle `0x00080004`** : écartée, car MS-RDPBCGR impose au serveur d'ignorer ce drapeau sous `0x00080011`.
- **Inclure les boutons étendus et la molette dans le premier incrément** : écartée, car leurs drapeaux et leurs règles de négociation doivent rester indépendants et être prouvés séparément.

## Références

- [MS-RDPBCGR — Input Capability Set](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/b3bc76ae-9ee5-454f-b197-ede845ca69cc)
- [MS-RDPBCGR — Relative Mouse Event](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/9af47964-8bfc-4f43-8a15-4339a89833fa)
- [MS-RDPBCGR — Fast-Path Relative Mouse Event](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/3b4ee59e-6049-45a9-9fcb-2e308defa3eb)
- [MS-RDPBCGR — Fast-Path Input Event](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/76c4dd59-7ba0-445d-a03c-885212ab80f6)
- [MS-RDPBCGR — Processing Fast-Path Input Event PDU](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/178aef78-2606-4e44-a94a-6ee6f6dc5cc6)
