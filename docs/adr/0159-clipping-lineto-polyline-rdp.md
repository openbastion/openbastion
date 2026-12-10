# ADR-0159 — LineTo et Polyline respectent les bornes de clipping RDP

**Statut** `Accepté` · 3 décembre 2026

## Contexte

Le moteur RDP Go décode déjà les ordres primaires `LineTo` (type `0x09`, index de négociation 8) et `Polyline` (type `0x16`, index 22). Les deux profils sont volontairement stricts : champs explicites, coordonnées et points validés dans le bureau, rasterisation bornée, ROP2 supportés et ordre de rendu conservé. Ils ne consomment toutefois pas `TS_BOUNDS` / `TS_ZERO_BOUNDS_DELTAS` et ne limitent donc pas leurs pixels à la région de clipping demandée par le serveur.

Les ADR-0152 à ADR-0158 ont étendu le contrat de clipping aux ordres rectangles, Multi*, PolygonCB/EllipseCB et PolygonSC/EllipseSC. Le parseur possède déjà un état de bornes partagé par session et des helpers communs pour décoder les rectangles absolus, delta et zero-delta. Les lignes sont rasterisées en listes ordonnées de pixels avant application du ROP2 dans le framebuffer. Ce chemin permet un clipping précis des pixels sans modifier les extrémités, les deltas de Polyline, ni l'ordre des segments.

`LineTo` et `Polyline` sont deux ordres déjà négociés indépendamment. Le présent incrément ne doit pas modifier leur annonce, leurs index, leurs champs, leurs coordonnées, leurs profils ROP2 ou leur sémantique de rasterisation. Le clipping de rendu ne doit pas devenir une autorisation d'accepter des coordonnées ou des points hors bureau.

## Décision

1. Étendre uniquement les profils déjà pris en charge de `LineTo` et `Polyline` pour accepter `TS_BOUNDS` et `TS_ZERO_BOUNDS_DELTAS`. Ne modifier ni les index 8/22, ni les conditions d'annonce, ni les valeurs par défaut de `lineToEnabled` / `polylineEnabled`, ni les gardes de session.
2. Pour les deux ordres, décoder les `fieldFlags` selon le profil strict existant, puis lire les bornes si `TS_BOUNDS` est présent et si `TS_ZERO_BOUNDS_DELTAS` ne l'est pas. Réutiliser `readRDPPrimaryBounds` et `resolveRDPPrimaryOrderClip`, avec la même priorité delta, les mêmes contrôles de troncature/inversion et la même intersection avec le bureau que les autres ordres.
3. Exiger `TS_BOUNDS` lorsque `TS_ZERO_BOUNDS_DELTAS` est présent. Dans ce cas, réutiliser exactement les bornes mémorisées par la session sans consommer d'octets de bornes. Un ordre sans `TS_BOUNDS` n'hérite jamais du clipping précédent.
4. Refuser les bits de contrôle inconnus et continuer à refuser `TS_DELTA_COORDINATES` dans les profils stricts actuels. Les coordonnées de départ/fin de `LineTo` restent absolues ; `Polyline` conserve son encodage `DELTA_PTS_FIELD` et ses règles de décodage. Aucun champ d'ordre absent, supplémentaire ou résiduel ne devient implicitement acceptable.
5. Préserver les validations géométriques actuelles : extrémités `LineTo`, point initial `Polyline` et tous les points delta décodés doivent rester dans le bureau. Les deltas hors limites, débordements, séquences invalides, points dégénérés actuellement refusés et géométries hors bureau restent refusés, même si une partie de la ligne aurait intersecté le rectangle de clipping.
6. Rasteriser chaque segment avec `rasterizeRDPLine` sur sa géométrie d'origine, puis ne conserver que les pixels dont X et Y sont dans le rectangle inclusif résolu. Ne pas remplacer cette opération par le clipping du seul rectangle englobant ou par le déplacement des extrémités : le résultat doit correspondre au sous-ensemble exact des pixels produits par le rasteriseur existant.
7. Préserver la sémantique de ligne actuelle : pixel de départ inclus et pixel final exclus pour `LineTo`, ordre des segments `Polyline`, points de jonction, couleur, ROP2 et ordre relatif des opérations. Le clipping ne doit ni ajouter ni dupliquer de pixel ; les ROP2 ne s'appliquent qu'aux pixels visibles, dans l'ordre initial.
8. Pour `Polyline`, traiter chaque segment indépendamment après rasterisation et clipping. Un segment sans pixel visible n'ajoute aucune opération framebuffer ; les autres segments restent dans leur ordre d'origine. Une polyline valide dont tous les segments sont invisibles devient un no-op valide. Pour `LineTo`, une ligne valide entièrement invisible suit la même règle.
9. Une intersection vide ou une ligne entièrement clippée ne doit pas créer d'opération de rendu. L'ordre valide et l'état de bornes sont néanmoins consommés et commis. Le chemin d'appel doit traiter une mise à jour sans rectangle comme un no-op, sans demander au framebuffer d'encoder une image vide.
10. Les plafonds s'appliquent à la géométrie complète, avant clipping : nombre de points delta, octets encodés, longueur de chaque segment, nombre de segments/opérations et budget global de pixels rasterisés. Le clipping ne doit pas permettre de contourner `maxRDPLinePixels`, `maxRDPPolylinePoints`, `maxRDPPolylineBytes`, `maxRDPBitmapRects` ou `maxRDPDesktopArea`, ni réduire artificiellement le coût CPU comptabilisé.
11. Préserver l'atomicité de `parseRDPOrdersUpdateDataAt` : bornes, champs d'ordre et marqueurs d'utilisation (`lineToUsed`, `polylineUsed`) sont validés ensemble. Une troncature, une borne invalide, un segment mal formé, un dépassement de budget ou une erreur tardive restaure l'état initial et ne laisse aucune opération partielle.
12. Ajouter des tests de décodage pour bornes absolues, delta positif/négatif, bords inchangés, indicateurs absolu/delta simultanés (delta prioritaire), `TS_ZERO_BOUNDS_DELTAS`, ordre sans `TS_BOUNDS`, `TS_ZERO_BOUNDS_DELTAS` sans `TS_BOUNDS`, contrôles inconnus, troncature, inversion, overflow et rollback. Ajouter des tests pixel par pixel pour les quatre bords, lignes partiellement et totalement clippées, plusieurs segments, jonctions, extrémité finale exclusive de `LineTo`, tous les ROP2 déjà autorisés, absence de fuite hors région et ordre des opérations.
13. Couvrir les chemins parser, framebuffer et session TLS avec les booléens `lineToEnabled` et `polylineEnabled` explicitement activés dans les tests. Conserver les tests de négociation qui prouvent que les index 8/22 restent indépendants et que les capacités désactivées refusent toujours les ordres. Les scénarios Windows Server 2019/2022 restent exécutés exclusivement en CI ; aucun test Windows ne doit être lancé sur LT209227.
14. Exclure de cet incrément les autres ordres primaires non pris en charge, les géométries hors bureau, les styles de brosse, les variantes ROP, les changements de sémantique de rasterisation et toute nouvelle annonce de capacité. Chacun nécessite un contrat et des preuves distincts.

## Conséquences

- (+) `LineTo` et `Polyline` respectent le même état de bornes partagé que les autres ordres primaires déjà traités.
- (+) Le framebuffer ne reçoit que les pixels de ligne réellement visibles dans l'intersection, sans modifier la géométrie ni les ROP2.
- (+) Les lignes entièrement invisibles sont des no-op valides ; l'état protocolaire valide reste transactionnel.
- (+) Les capacités et profils annoncés restent inchangés.
- (−) Les extrémités et points hors bureau restent refusés, même si une partie de la ligne pourrait être visible après clipping.
- (−) Les plafonds de rasterisation continuent de porter sur la ligne complète, y compris les portions ensuite clippées.

## Alternatives envisagées

- **Clipper seulement le rectangle englobant de la ligne** : écartée, car cela ne garantit pas l'ensemble exact des pixels et peut changer le résultat des lignes diagonales.
- **Clamper ou déplacer les extrémités avant rasterisation** : écartée, car le rasteriseur peut alors choisir une séquence de pixels différente, ce qui modifie les ROP2 et les jonctions.
- **Réduire le budget au nombre de pixels visibles** : écartée, car un flux hostile pourrait imposer un coût de décodage/rasterisation important tout en ne rendant presque rien.
- **Appliquer automatiquement les dernières bornes à chaque ligne** : écartée, car seul `TS_BOUNDS` demande l'application du rectangle mémorisé à l'ordre courant.
- **Activer ou modifier les index 8/22 dans cet incrément** : écartée, car le clipping n'est ni une preuve d'interopérabilité ni une décision d'élargissement des capacités.

## Note du 10 décembre 2026 (mise en œuvre)

Mis en œuvre par la PR #368 (fusionnée le 4 décembre 2026), sans que le suivi le dise jusqu'ici. Vérifié le 10 décembre : 26 tests `LineTo`/`Polyline` de `pkg/rdp` (bornes absolues et delta, zero-delta, ordre sans bornes, contrôles inconnus, troncature, inversion, rollback, pixels conservés après rasterisation) ; 7 mutations : retirer le clipping, dessiner une ligne invisible ou ne plus compter le budget avant clipping, pour chacun des deux ordres, sont tuées ; accepter `TS_ZERO_BOUNDS_DELTAS` sans `TS_BOUNDS` dans le contrôle des drapeaux est équivalent, `resolveRDPPrimaryOrderClip` refusant le même cas. Les sept cibles Windows de la CI sont vertes sur ce code (PR #455).

## Références

- [MS-RDPEGDI — Primary Drawing Order](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/23f766d4-8343-4e6b-8281-071ddccc0272)
- [MS-RDPEGDI — Polyline (exemple annoté avec TS_BOUNDS)](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/16f94ad3-3add-4e4d-a212-85ec36d1cf77)
- [MS-RDPBCGR — Order Capability Set](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/9f409c29-480c-4751-9665-510b8ffff294)
- [ADR-0152 — Clipping partagé des ordres graphiques RDP](0152-clipping-des-ordres-graphiques-rdp.md)
- [ADR-0158 — Clipping PolygonSC/EllipseSC](0158-clipping-polygonsc-ellipsesc-rdp.md)
