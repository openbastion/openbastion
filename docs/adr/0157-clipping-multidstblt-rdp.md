# ADR-0157 — MultiDstBlt respecte les bornes de clipping RDP

**Statut** `Proposé` · 2 décembre 2026

## Contexte

Les ADR-0152 à ADR-0156 définissent le clipping partagé des ordres primaires RDP : état `rdpPrimaryOrderState.bounds` isolé par session, décodage de `TS_BOUNDS` / `TS_ZERO_BOUNDS_DELTAS`, rectangle inclusif, intersection avec le bureau et mise à jour transactionnelle. Le contrat couvre désormais PolygonCB, EllipseCB, PatBlt, OpaqueRect, MultiOpaqueRect, MultiPatBlt et MultiScrBlt.

`MultiDstBlt` (`orderType=0x0F`, index de négociation 15) est déjà décodé dans un profil strict : une liste bornée de 1 à 45 rectangles `DELTA_RECTS` et les seuls ROP destination-only `BLACKNESS`, `WHITENESS` et `DSTINVERT`. Le décodeur actuel valide chaque rectangle contre le bureau avant le rendu. Il ne consomme pas `TS_BOUNDS` / `TS_ZERO_BOUNDS_DELTAS` ; une région partiellement hors des bornes ne peut donc pas être réduite à sa partie visible.

Les coordonnées des rectangles sont cumulatives. Un clipping appliqué avant la reconstruction de l'entrée suivante changerait la base delta et pourrait déplacer tous les rectangles suivants. Les rectangles et leurs dimensions viennent du serveur distant : les additions, surfaces et opérations framebuffer doivent rester bornées. L'index 15 est suivi indépendamment mais n'est pas annoncé dans Confirm Active ; cette décision ne doit pas l'activer.

## Décision proposée

1. Étendre uniquement le traitement de `MultiDstBlt` pour accepter `TS_BOUNDS` et `TS_ZERO_BOUNDS_DELTAS`, uniquement lorsque le profil `MultiDstBlt` correspondant est effectivement négocié et activé. Ne modifier aucun index, octet de capacité, profondeur de couleur, condition d'annonce ni garde d'activation. Un profil non négocié reste indisponible.
2. Réutiliser exclusivement `rdpPrimaryOrderState.bounds` et `readRDPPrimaryBounds`, avec les règles communes : rectangle inclusif, bords absolus ou deltas signés, delta prioritaire si les indicateurs absolu et delta sont présents simultanément, et `TS_ZERO_BOUNDS_DELTAS` sans octets de bornes supplémentaires. Refuser `TS_ZERO_BOUNDS_DELTAS` sans `TS_BOUNDS`.
3. Un ordre sans `TS_BOUNDS` n'applique aucune borne mémorisée. Les bornes de session ne sont réutilisées que si l'ordre courant porte explicitement `TS_BOUNDS` et `TS_ZERO_BOUNDS_DELTAS`.
4. Décoder et valider intégralement les champs fixes, le compte, la longueur encodée et toute la liste `DELTA_RECTS` avant de préparer le rendu. Reconstruire chaque rectangle dans les coordonnées cumulatives d'origine ; le rectangle non clippé reste la base de calcul du suivant, même si l'entrée courante est invisible.
5. Adapter le décodage propre à `MultiDstBlt` afin de conserver les coordonnées signées et les rectangles partiellement ou totalement hors bureau nécessaires au clipping. Cette adaptation ne doit pas relâcher les validations des autres ordres. Les dimensions nulles, les deltas hors plage, les calculs débordants, les champs invalides et les données résiduelles restent refusés. Effectuer les additions et calculs de bords dans un type signé suffisamment large avant toute conversion.
6. Pour chaque rectangle reconstruit, calculer l'intersection avec les bornes explicitement demandées, puis avec le bureau. Une intersection vide est un élément no-op valide. Le clipping ne modifie ni les coordonnées cumulatives utilisées par l'entrée suivante, ni l'ordre d'application des rectangles.
7. Appliquer le ROP destination-only existant uniquement aux pixels de l'intersection visible. Conserver strictement la whitelist actuelle `BLACKNESS` (`0x00`), `WHITENESS` (`0xFF`) et `DSTINVERT` (`0x55`). Ne pas introduire de ROP source/pattern, de nouveau profil de champs, ni de nouvelle profondeur de couleur.
8. Préparer et valider l'ensemble des opérations avant toute modification du framebuffer ou validation de l'état des bornes. Toute troncature, champ invalide, borne inversée, delta hors plage, débordement ou limite dépassée rejette l'ordre entier sans écriture partielle et restaure l'état protocolaire initial.
9. Un ordre valide dont tous les rectangles sont invisibles est consommé comme un no-op framebuffer ; les mises à jour explicites et valides des bornes sont commises. Une liste mixte conserve l'ordre d'application et la sémantique ROP existante pour les seuls pixels visibles.
10. Conserver les plafonds existants : 45 rectangles au maximum, longueur encodée maximale de 395 octets, dimensions du bureau, budget de surface et limites du framebuffer. Les rectangles invisibles comptent toujours dans les limites de décodage. Calculer le budget de rendu sur les seules intersections visibles et vérifier additions/multiplications avant allocation.
11. Ajouter des tests de décodage pour les bornes absolues et delta, `TS_ZERO_BOUNDS_DELTAS`, absence d'héritage, champs et listes tronqués, borne inversée, deltas signés, coordonnées hors bureau et overflow. Ajouter des tests pixel par pixel pour les quatre bords, les intersections partielles et vides, une liste mixte, les coordonnées cumulatives après un rectangle invisible, chacun des trois ROP, le rollback sur erreur tardive, l'absence d'écriture partielle et les plafonds mémoire/CPU. Ajouter des seeds et tests de fuzzing dédiés.
12. Couvrir le profil par des tests de parseur, framebuffer et session TLS avec négociation simulée de l'index 15. Les suites Windows Server 2019/2022 existantes restent des contrôles de non-régression en CI ; elles ne doivent pas être présentées comme une preuve d'interopérabilité Windows de `MultiDstBlt` tant que cet ordre n'est pas annoncé par le client. Aucun test Windows ne doit être lancé sur LT209227.
13. Exclure explicitement toute annonce de `MultiDstBlt` dans Confirm Active, toute activation runtime/route, les autres ROP, les autres ordres Multi*, Polyline, PolygonSC, EllipseSC, LineTo et les géométries hors bureau non couvertes. Chaque extension exige une décision, des plafonds et des preuves indépendants.

## Conséquences

- (+) `MultiDstBlt` suit le contrat de clipping partagé sans modifier sa négociation ni sa whitelist de ROP.
- (+) Les coordonnées `DELTA_RECTS` restent cumulatives et exactes après clipping, y compris après un élément invisible.
- (+) Les opérations ne touchent que les pixels compris dans les bornes et le bureau ; les régions invisibles ne déclenchent pas de rendu inutile.
- (+) Une erreur tardive ne laisse ni framebuffer partiellement modifié ni état de bornes partiellement commis.
- (−) Le décodeur doit distinguer validation de géométrie et validation contre le bureau pour accepter les rectangles qui seront ensuite clippés.
- (−) L'ordre reste non annoncé et indisponible en production ; cette décision n'est pas une activation de capacité.

## Alternatives envisagées

- **Clipper les coordonnées pendant le décodage delta** : écartée, car le rectangle visible remplacerait la géométrie d'origine et fausserait la base cumulative du rectangle suivant.
- **Refuser toute géométrie partiellement hors bureau** : écartée, car elle empêche le clipping utile et cohérent avec les autres ordres primaires.
- **Appliquer chaque rectangle dès son décodage** : écartée, car une entrée invalide ultérieure laisserait un framebuffer partiellement modifié.
- **Annoncer l'index 15 dans le même incrément** : écartée, car l'activation d'une capacité nécessite un contrat distinct et des preuves d'interopérabilité propres.
- **Étendre tous les ordres Multi* ensemble** : écartée, car leurs structures, opérations source/destination et budgets diffèrent.

## Références

- [MS-RDPEGDI — MultiDstBlt](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/aaae7840-3eb4-4038-9204-b95f87b44534)
- [MS-RDPEGDI — Delta-Encoded Rectangles](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/b89f2058-b180-4da0-9bd1-aa694c87768c)
- [MS-RDPEGDI — Primary Drawing Orders](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/23f766d4-8343-4e6b-8281-071ddccc0272)
- [MS-RDPBCGR — Order Capability Set](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/9f409c29-480c-4751-9665-510b8ffff294)
- [ADR-0152 — Clipping des ordres graphiques RDP](0152-clipping-des-ordres-graphiques-rdp.md)
- [ADR-0154 — Clipping MultiOpaqueRect](0154-clipping-multiopaquerect-rdp.md)
- [ADR-0155 — Clipping MultiPatBlt](0155-clipping-multipatblt-rdp.md)
- [ADR-0156 — Clipping MultiScrBlt](0156-clipping-multiscrblt-rdp.md)
