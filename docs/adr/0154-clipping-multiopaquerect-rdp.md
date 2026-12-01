# ADR-0154 — MultiOpaqueRect respecte les bornes de clipping RDP

**Statut** `Proposé` · 1 décembre 2026 · à accepter explicitement avant implémentation

## Contexte

L'ordre primaire `MultiOpaqueRect` (`0x12`) est déjà décodé et rendu par le proxy RDP Go. Son index de négociation dédié `TS_NEG_MULTIOPAQUERECT_INDEX` (18) est annoncé indépendamment dans le profil 32 bpp. Chaque ordre contient une couleur opaque et une liste bornée de rectangles delta (`DELTA_RECTS`). Le rendu actuel valide les coordonnées et les dimensions de chaque rectangle contre le bureau, mais ne consomme pas le rectangle partagé `TS_BOUNDS` / `TS_ZERO_BOUNDS_DELTAS`.

Les ordres PolygonCB/EllipseCB (ADR-0152) et PatBlt/OpaqueRect (ADR-0153) utilisent maintenant l'état de clipping partagé par session. Laisser MultiOpaqueRect en dehors de ce contrat créerait une différence visible pour un ordre déjà annoncé et utilisé pour peindre plusieurs rectangles. Comme les rectangles sont encodés en deltas cumulatifs, le clipping doit être appliqué après reconstruction et validation de chaque rectangle, sans modifier l'état delta utilisé pour décoder le suivant.

Les données proviennent du serveur distant. Le nombre de rectangles, les dimensions, les calculs de coordonnées et le coût de rendu doivent rester strictement bornés. Cette décision ne change pas la négociation, le format DELTA_RECTS ni le sous-ensemble de rectangles supporté.

## Décision proposée

1. Étendre uniquement `MultiOpaqueRect`, déjà négocié à l'index 18 et limité au profil 32 bpp, pour accepter `TS_BOUNDS` et `TS_ZERO_BOUNDS_DELTAS`. Ne modifier ni l'index ni le profil de négociation.
2. Réutiliser exclusivement `rdpPrimaryOrderState.bounds` et `readRDPPrimaryBounds`, avec les mêmes règles que les autres ordres : bornes absolues ou deltas, priorité du delta lorsque les deux indicateurs sont présents, et `TS_ZERO_BOUNDS_DELTAS` sans octets supplémentaires. Refuser le drapeau zéro sans `TS_BOUNDS`. Un ordre sans `TS_BOUNDS` ne réutilise pas implicitement les dernières bornes.
3. Décoder et valider intégralement chaque rectangle `DELTA_RECTS` selon les règles actuelles avant de calculer son intersection avec les bornes courantes et le bureau. Les coordonnées cumulatives du rectangle précédent restent celles du rectangle décodé non clippé ; le clipping d'un élément ne modifie jamais la base delta de l'élément suivant.
4. Appliquer le rectangle de clipping inclusif indépendamment à chaque rectangle. Une intersection vide est un élément no-op valide ; elle ne doit ni interrompre la liste ni modifier le décodage des éléments suivants. Ne générer des pixels que pour les intersections non vides.
5. Préserver la couleur opaque et les dimensions/coordonnées d'origine pour la sémantique du décodage. Le clipping ne translate pas les rectangles et ne modifie pas les coordonnées cumulatives. Un ordre dont tous les rectangles sont entièrement clippés reste un ordre valide sans écriture framebuffer.
6. Préserver l'atomicité : l'état des bornes et tout état d'ordre ne sont commis qu'après décodage complet, validation de tous les rectangles et validation des budgets. Toute troncature, borne inversée, delta hors plage, indicateur invalide ou dépassement de budget rejette l'ordre entier et restaure l'état initial ; aucun sous-ensemble de rectangles ne doit être appliqué.
7. Borner le travail et la mémoire avec les limites existantes (`maxRDPBitmapRects`, `maxRDPDesktopArea`, dimensions du bureau et taille encodée de `DELTA_RECTS`). Le coût rasterisé doit être compté selon la surface réellement rendue, sans permettre aux rectangles clippés de contourner les plafonds de décodage ou de validation. Effectuer additions et intersections dans un type suffisamment large avant conversion.
8. Ajouter des tests de décodage pour bornes absolues, delta positif/négatif, bords inchangés, indicateurs simultanés (delta prioritaire), `TS_ZERO_BOUNDS_DELTAS`, ordre sans `TS_BOUNDS`, troncature, inversion, overflow et rollback. Ajouter des tests pixel par pixel pour plusieurs rectangles partiellement et totalement clippés, les quatre bords, intersection vide, couleur opaque, cumul delta inchangé après clipping, liste mixte visible/invisible, budget et absence d'écriture partielle.
9. Ajouter ou étendre les scénarios d'interopérabilité Windows Server 2019 et 2022 en CI, sur le profil 32 bpp où l'index 18 est annoncé. Vérifier plusieurs rectangles, des bornes qui coupent des rectangles et l'absence d'héritage lorsque `TS_BOUNDS` manque. Aucun test Windows ne doit être lancé sur LT209227.
10. Exclure explicitement MultiPatBlt, MultiScrBlt, MultiDstBlt, Polyline, PolygonSC, EllipseSC, LineTo et les géométries hors bureau. Leurs contrats, structures, opérations et budgets restent indépendants.

## Conséquences

- (+) MultiOpaqueRect respecte le même clipping serveur que les autres ordres primaires déjà couverts.
- (+) Le décodage delta reste stable : les intersections n'influencent jamais les coordonnées de référence des rectangles suivants.
- (+) Les listes mixtes visibles et invisibles sont traitées sans écriture partielle ni allocation inutile.
- (+) La négociation et le sous-ensemble fonctionnel existants restent inchangés.
- (−) Les autres ordres Multi* ne bénéficient pas de ce contrat et continuent de refuser les indicateurs non pris en charge.

## Alternatives envisagées

- **Clipper les rectangles avant de calculer le rectangle delta suivant** : écartée, car cela changerait la base de coordonnées cumulative et corromprait la liste.
- **Ignorer les rectangles hors bornes sans valider leur encodage** : écartée, car un élément invisible pourrait masquer une troncature ou un delta malformé.
- **Appliquer le clipping à tous les ordres Multi* simultanément** : écartée, car leurs opérations, champs et coûts de rendu diffèrent ; chaque famille exige un contrat et des tests propres.

## Références

- [MS-RDPEGDI — MultiOpaqueRect](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/74e46cd9-d649-4bbe-9f8a-f4200f23302e)
- [MS-RDPEGDI — Primary Drawing Order](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/23f766d4-8343-4e6b-8281-071ddccc0272)
- [MS-RDPBCGR — Order Capability Set](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/9f409c29-480c-4751-9665-510b8ffff294)
- [ADR-0145 — Négociation de MultiOpaqueRect](0145-negociation-de-multiopaquerect-rdp.md)
- [ADR-0152 — Clipping des ordres graphiques RDP](0152-clipping-des-ordres-graphiques-rdp.md)
- [ADR-0153 — Clipping PatBlt/OpaqueRect](0153-clipping-patblt-opaquerect-rdp.md)
