# ADR-0156 — MultiScrBlt respecte les bornes de clipping RDP

**Statut** `Proposé` · 1 décembre 2026

## Contexte

Les ADR-0152 à ADR-0155 définissent et étendent le clipping des ordres primaires RDP : état `rdpPrimaryOrderState.bounds` isolé par session, décodage partagé de `TS_BOUNDS` / `TS_ZERO_BOUNDS_DELTAS`, rectangle inclusif, intersection avec le bureau et validation transactionnelle. Le contrat couvre PolygonCB, EllipseCB, PatBlt, OpaqueRect, MultiOpaqueRect et MultiPatBlt.

`MultiScrBlt` est déjà décodé dans un sous-ensemble strict : SRCCOPY uniquement, ancre de destination, origine source, nombre borné d'entrées et liste `DELTA_RECTS`. Le format normatif comporte neuf champs, deux octets de field flags et une longueur maximale encodée de 399 octets ; le ROP doit dépendre uniquement des bits source et destination. Chaque rectangle de destination est reconstruit dans les coordonnées cumulatives d'origine ; son origine source est translatée du même déplacement par rapport à l'ancre de destination. Le framebuffer vérifie ensuite que la région source tient dans le bureau et copie les pixels avec un tampon temporaire pour préserver le comportement en cas de recouvrement.

Le clipping ne peut donc pas se limiter à rogner la destination : il doit conserver la correspondance pixel à pixel entre source et destination. Une coupe sur le bord gauche ou supérieur de la destination impose de déplacer l'origine source du même nombre de pixels. Inversement, si la région source dépasse le bureau, la destination doit être réduite de façon correspondante ; une région source vide rend l'entrée invisible. Enfin, les rectangles delta suivants doivent continuer à être calculés à partir des rectangles de destination non clippés, jamais à partir de leur intersection.

Les champs et coordonnées proviennent du serveur distant. Les listes, calculs de coordonnées, régions source/destination et allocations temporaires doivent rester strictement bornés. Cette décision étend le contrat de clipping à `MultiScrBlt` sans activer son index de négociation ni élargir les opérations prises en charge.

## Décision proposée

1. Étendre uniquement le traitement de `MultiScrBlt` pour accepter `TS_BOUNDS` et `TS_ZERO_BOUNDS_DELTAS`, uniquement lorsque le profil `MultiScrBlt` correspondant est effectivement négocié et activé. Ne modifier aucun index, octet de capacité, profondeur de couleur ou condition d'annonce. Un profil non négocié reste indisponible.
2. Réutiliser exclusivement `rdpPrimaryOrderState.bounds` et `readRDPPrimaryBounds`, avec les règles communes : rectangle inclusif, bords absolus ou deltas signés, delta prioritaire si les indicateurs absolu et delta sont présents simultanément, et `TS_ZERO_BOUNDS_DELTAS` sans octets de bornes supplémentaires. Refuser `TS_ZERO_BOUNDS_DELTAS` sans `TS_BOUNDS`.
3. Un ordre sans `TS_BOUNDS` n'applique aucune borne mémorisée. Les bornes de session ne sont réutilisées que si l'ordre courant porte explicitement `TS_BOUNDS` et `TS_ZERO_BOUNDS_DELTAS`.
4. Décoder et valider intégralement les champs fixes, le nombre et la longueur encodée, ainsi que toute la liste `DELTA_RECTS`, avant de produire une opération framebuffer. Reconstruire chaque rectangle dans les coordonnées originales cumulatives ; le rectangle non clippé demeure la base du suivant, y compris si l'entrée courante est invisible.
5. Pour chaque rectangle, calculer d'abord la destination théorique et l'origine source correspondante à partir de l'ancre initiale et du déplacement du rectangle. Ne jamais dériver la source d'une destination déjà clippée. Les calculs intermédiaires sont signés et suffisamment larges ; toute conversion vers les types de sortie est contrôlée.
6. Intersecter la destination avec les bornes explicitement demandées, puis avec le bureau. Toute coupe à gauche ou en haut translate l'origine source du même décalage horizontal ou vertical ; toute coupe à droite ou en bas réduit uniquement la dimension correspondante. Préserver strictement l'association `source(x + dx, y + dy) → destination(x, y)` pour chaque pixel conservé.
7. Vérifier ensuite que la région source correspondante est elle-même dans le bureau. Si elle dépasse à gauche ou en haut, décaler destination et source ensemble vers l'intérieur ; si elle dépasse à droite ou en bas, réduire les deux dimensions ensemble. Une intersection source/destination vide est un no-op valide. Aucun pixel ne peut être lu hors du framebuffer ni écrit hors de la destination clippée.
8. Conserver SRCCOPY comme unique ROP supporté dans cet incrément. Ne pas introduire d'autres ROP, profils de champs, profondeurs de couleur, encodages ou variantes de `DELTA_RECTS`.
9. Préserver l'ordre des entrées et la sémantique de copie existante, notamment le tampon source temporaire qui évite qu'un chevauchement source/destination ne propage les écritures à l'intérieur d'une même opération. Ne pas fusionner ni réordonner les rectangles ; les rectangles successifs peuvent dépendre des pixels écrits par les précédents.
10. Préparer et valider l'ensemble des opérations avant toute modification du framebuffer ou validation de l'état des bornes. Toute troncature, champ invalide, borne inversée, delta hors plage, débordement, source/destination impossible ou limite dépassée rejette l'ordre entier sans écriture partielle et restaure l'état protocolaire initial.
11. Un ordre valide dont toutes les régions destination/source sont invisibles est consommé comme un no-op framebuffer ; les mises à jour explicites et valides de l'état des bornes sont commises. Les entrées invisibles restent comptabilisées dans les limites de décodage.
12. Conserver les plafonds existants de nombre d'entrées, taille encodée, dimensions du bureau et surface rasterisée. Borner également la mémoire temporaire de copie par la surface effectivement visible, avec vérification des multiplications et additions avant allocation.
13. Ajouter des tests de décodage des bornes absolues/delta, `TS_ZERO_BOUNDS_DELTAS`, absence d'héritage, troncature, inversion, overflow et rollback. Ajouter des tests pixel par pixel pour les quatre bords de destination et de source, les coupes simultanées source/destination, les intersections vides, les rectangles delta suivants après un élément invisible, le déplacement source lors du clipping gauche/haut, les recouvrements, l'ordre d'application, les limites mémoire et l'absence d'écriture partielle. Ajouter des seeds et tests de fuzzing adaptés.
14. Ajouter ou étendre les scénarios d'interopérabilité Windows Server 2019 et 2022 en CI, uniquement sur le profil 32 bpp et l'index déjà négociés. Vérifier des listes multi-rectangles, des bornes absolues et delta, les quatre bords, les coupes de la source, les recouvrements et l'absence d'héritage sans `TS_BOUNDS`. Aucun test Windows ne doit être lancé sur LT209227.
15. Exclure explicitement `MultiDstBlt`, `Polyline`, `PolygonSC`, `EllipseSC`, `LineTo`, les autres ROP de `MultiScrBlt`, les géométries hors bureau non couvertes et toute nouvelle négociation. Chacun exige un contrat, des plafonds et des preuves indépendants.

## Conséquences

- (+) `MultiScrBlt` partage les règles de clipping des autres ordres primaires sans changer son profil négocié.
- (+) Les coordonnées delta et la correspondance source/destination restent exactes après clipping.
- (+) Les lectures source et écritures destination restent dans le framebuffer ; les zones invisibles ne déclenchent pas d'allocation inutile.
- (+) Les erreurs tardives ne laissent ni framebuffer partiellement modifié ni état de bornes partiellement commis.
- (−) La validation source/destination est plus complexe qu'un simple clipping de destination et doit être couverte par des tests de bord dédiés.
- (−) Aucun autre ROP, ordre Multi* ou index de capacité n'est activé.

## Alternatives envisagées

- **Clipper uniquement la destination** : écartée, car l'origine source ne suivrait plus la correspondance pixel à pixel et pourrait lire une mauvaise région.
- **Clipper la destination puis recalculer les DELTA_RECTS suivants depuis la géométrie visible** : écartée, car cela corromprait la base cumulative du protocole.
- **Refuser toute région source partiellement hors bureau** : écartée, car une intersection source/destination valide peut être conservée en translatant ou réduisant les deux régions ensemble sans lire hors limites.
- **Copier immédiatement chaque rectangle pendant son décodage** : écartée, car une erreur dans une entrée ultérieure laisserait un framebuffer partiellement modifié.
- **Réordonner ou fusionner les rectangles** : écartée, car les opérations successives peuvent lire des pixels écrits par les opérations précédentes.
- **Activer d'autres ROP ou ordres Multi* dans le même incrément** : écartée, car leurs sémantiques et budgets nécessitent des contrats séparés.

## Références

- [MS-RDPEGDI — MultiScrBlt](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/31b79b49-15b7-4709-bbc2-d58ce0362292)
- [MS-RDPEGDI — Primary Drawing Orders](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/23f766d4-8343-4e6b-8281-071ddccc0272)
- [MS-RDPBCGR — Order Capability Set](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/9f409c29-480c-4751-9665-510b8ffff294)
- [ADR-0152 — Clipping des ordres graphiques RDP](0152-clipping-des-ordres-graphiques-rdp.md)
- [ADR-0153 — Clipping PatBlt/OpaqueRect](0153-clipping-patblt-opaquerect-rdp.md)
- [ADR-0154 — Clipping MultiOpaqueRect](0154-clipping-multiopaquerect-rdp.md)
- [ADR-0155 — Clipping MultiPatBlt](0155-clipping-multipatblt-rdp.md)
