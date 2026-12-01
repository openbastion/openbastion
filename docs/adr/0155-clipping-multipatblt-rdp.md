# ADR-0155 — MultiPatBlt respecte les bornes de clipping RDP

**Statut** `Accepté` · 1 décembre 2026 (validation explicite du propriétaire du projet)

## Contexte

Les ADR-0152 à ADR-0154 établissent un contrat de clipping partagé pour les ordres graphiques primaires RDP : état `rdpPrimaryOrderState.bounds` isolé par session, décodage commun de `TS_BOUNDS` / `TS_ZERO_BOUNDS_DELTAS`, rectangle inclusif, intersection avec le bureau et mise à jour transactionnelle. Ce contrat couvre notamment les ordres PolygonCB, EllipseCB, PatBlt, OpaqueRect et MultiOpaqueRect.

`MultiPatBlt` applique une opération de type PatBlt à une liste de rectangles delta. Il combine donc deux propriétés qui rendent le clipping sensible : les coordonnées des rectangles sont cumulatives et le rendu dépend du ROP, des couleurs et de la phase de la brosse. Clipper un rectangle avant de reconstruire le suivant corromprait la base delta ; déplacer l'origine de la brosse vers l'intersection modifierait les pixels calculés. À l'inverse, développer chaque rectangle complet avant clipping ferait dépendre les allocations et le coût de rendu de surfaces qui ne sont pas visibles.

Les champs et rectangles proviennent du serveur distant. Le nombre d'éléments, les additions de coordonnées, les dimensions, le coût de décodage et la surface rasterisée doivent rester bornés. Cette décision étend le contrat de clipping à `MultiPatBlt` sans élargir implicitement la négociation RDP, les styles de brosse, les ROP ou les autres ordres Multi*.

## Décision

1. Étendre uniquement le traitement de `MultiPatBlt` pour accepter `TS_BOUNDS` et `TS_ZERO_BOUNDS_DELTAS`, lorsque le profil correspondant est effectivement négocié et activé. Ne modifier aucun index de négociation, condition d'annonce, profondeur de couleur ou capacité annoncée dans le cadre de cette décision. Un profil non négocié reste indisponible.
2. Réutiliser exclusivement l'état `rdpPrimaryOrderState.bounds` et le décodeur commun `readRDPPrimaryBounds`. Appliquer les mêmes règles que les ADR-0152 à ADR-0154 : rectangle inclusif, bords absolus ou deltas signés, delta prioritaire si les indicateurs absolu et delta sont simultanément présents, et `TS_ZERO_BOUNDS_DELTAS` sans octets de bornes supplémentaires. Refuser `TS_ZERO_BOUNDS_DELTAS` sans `TS_BOUNDS`.
3. Un ordre sans `TS_BOUNDS` n'applique aucune borne historique, même si un rectangle reste mémorisé dans l'état de session. Les bornes mémorisées ne sont réutilisées que lorsque l'ordre courant porte explicitement `TS_BOUNDS` avec `TS_ZERO_BOUNDS_DELTAS`.
4. Décoder et valider intégralement l'en-tête et la liste de rectangles `DELTA_RECTS` selon le format `MultiPatBlt` avant tout rendu. Reconstruire chaque rectangle dans les coordonnées originales cumulatives ; le rectangle décodé non clippé reste la base de calcul du suivant. Le clipping d'un élément ne modifie jamais les coordonnées delta ni l'ordre des éléments.
5. Intersecter indépendamment chaque rectangle reconstruit avec les bornes courantes, puis avec le bureau. Les intersections sont inclusives et calculées dans un type suffisamment large avant toute conversion. Une intersection vide est un élément no-op valide : elle ne doit ni interrompre la liste ni modifier la base delta du rectangle suivant.
6. Appliquer le ROP, les couleurs et la brosse uniquement aux pixels de l'intersection visible. Préserver les coordonnées absolues d'origine et l'origine/phase de la brosse pour chaque pixel rendu ; le clipping ne translate ni le rectangle ni le motif. Ne pas développer la brosse ou allouer un tampon proportionnel à la surface non visible.
7. Préserver l'atomicité de l'ordre entier. Décoder tous les champs et rectangles, valider leurs dimensions et leurs budgets, puis préparer les opérations visibles avant de modifier le framebuffer ou de commettre l'état des bornes. Toute troncature, valeur invalide, borne inversée, delta hors plage, calcul débordant ou limite dépassée rejette l'ordre entier : aucun rectangle précédent ne doit avoir été rendu et l'état protocolaire initial doit être restauré.
8. Un ordre valide dont tous les rectangles sont entièrement clippés est consommé comme un no-op framebuffer ; son état protocolaire valide, y compris les bornes explicitement mises à jour, est commis. Une liste mêlant rectangles visibles, partiellement visibles et invisibles conserve l'ordre d'application et la sémantique ROP existante pour les seuls pixels visibles.
9. Conserver les limites existantes de décodage et de rendu, notamment le nombre maximal de rectangles, la taille encodée de la liste, les dimensions du bureau et le budget de surface. Le clipping ne doit pas permettre de contourner les plafonds de décodage ou de validation : les rectangles entièrement invisibles comptent toujours dans le budget d'entrée. Le budget rasterisé est calculé sur les surfaces réellement rendues, avec des additions et multiplications contrôlées avant allocation.
10. Ne pas élargir le sous-ensemble fonctionnel de `MultiPatBlt`. Les ROP, styles de brosse, formats de couleurs et champs non déjà supportés restent inchangés ; un champ ou indicateur non pris en charge est refusé explicitement, sans interprétation permissive.
11. Ajouter des tests de décodage pour les bornes absolues, deltas positifs et négatifs, bords inchangés, indicateurs simultanés (delta prioritaire), `TS_ZERO_BOUNDS_DELTAS`, ordre sans `TS_BOUNDS`, troncature, inversion, overflow et rollback de l'état. Ajouter des tests de rendu pixel par pixel pour les quatre bords, les rectangles partiellement et totalement clippés, une liste mixte visible/invisible, les coordonnées delta cumulatives après clipping, ROP et phase de brosse inchangés, intersection vide, absence d'écriture partielle et plafonds mémoire/CPU. Ajouter des tests de fuzzing sur le parseur et les calculs de coordonnées.
12. Ajouter ou étendre les scénarios d'interopérabilité Windows Server 2019 et 2022 en CI, uniquement sur les profils et profondeurs de couleur effectivement annoncés. Vérifier des listes de plusieurs rectangles, des bornes absolues et delta, des rectangles coupés sur chaque bord, la phase de brosse et l'absence d'héritage sans `TS_BOUNDS`. Aucun test Windows ne doit être lancé sur LT209227.
13. Exclure explicitement `MultiScrBlt`, `MultiDstBlt`, `Polyline`, `PolygonSC`, `EllipseSC`, `LineTo` et toute autre famille d'ordres. Leur structure, leurs opérations, leur négociation et leurs budgets nécessitent des décisions indépendantes.

## Conséquences

- (+) `MultiPatBlt` suit le même contrat de clipping partagé que les autres ordres primaires déjà couverts.
- (+) Les coordonnées delta restent exactes, même lorsque des rectangles précédents sont partiellement ou totalement invisibles.
- (+) La phase de brosse et la sémantique ROP sont préservées, sans rasteriser les zones hors clipping.
- (+) Une erreur dans un élément ne laisse ni rendu partiel ni état de bornes partiellement commis.
- (+) Les limites de décodage s'appliquent à toute la liste, y compris aux rectangles invisibles.
- (−) Cette décision n'active pas à elle seule une capacité non négociée et n'élargit pas les profils, ROP, brosses ou profondeurs de couleur.
- (−) Les autres ordres Multi* et géométries restent hors périmètre et ne doivent pas accepter implicitement ces indicateurs.

## Alternatives envisagées

- **Clipper chaque rectangle avant de calculer le delta suivant** : écartée, car le rectangle clippé deviendrait une mauvaise base pour les coordonnées cumulatives et déformerait tous les éléments suivants.
- **Développer la brosse sur le rectangle complet puis jeter les pixels hors clipping** : écartée, car les allocations et le coût CPU seraient proportionnels à une surface qui ne sera jamais affichée.
- **Rebaser l'origine de la brosse sur l'intersection visible** : écartée, car la phase du motif et les résultats des ROP changeraient aux bords coupés.
- **Rendre chaque rectangle dès son décodage** : écartée, car une erreur tardive dans la liste laisserait un framebuffer partiellement modifié.
- **Appliquer automatiquement les dernières bornes à tout ordre suivant** : écartée, car l'application des bornes doit être explicitement demandée par les indicateurs de l'ordre courant.
- **Étendre tous les ordres Multi* dans le même incrément** : écartée, car leurs formats et coûts diffèrent et doivent être validés par des contrats et tests propres.

## Références

- [MS-RDPEGDI — Primary Drawing Orders](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/23f766d4-8343-4e6b-8281-071ddccc0272)
- [MS-RDPEGDI — MultiPatBlt](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/3b4e2a8b-3a5f-4b1f-8b5a-8f5d6b7d7a8a)
- [MS-RDPBCGR — Order Capability Set](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/9f409c29-480c-4751-9665-510b8ffff294)
- [ADR-0152 — Clipping des ordres graphiques RDP](0152-clipping-des-ordres-graphiques-rdp.md)
- [ADR-0153 — Clipping PatBlt/OpaqueRect](0153-clipping-patblt-opaquerect-rdp.md)
- [ADR-0154 — Clipping MultiOpaqueRect](0154-clipping-multiopaquerect-rdp.md)
