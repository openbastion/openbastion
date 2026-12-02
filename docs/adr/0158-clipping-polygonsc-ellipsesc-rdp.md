# ADR-0158 — PolygonSC et EllipseSC respectent les bornes de clipping RDP

**Statut** `Proposé` · 2 décembre 2026

## Contexte

Les ordres `PolygonSC` (`orderType=0x14`, index de négociation 20) et `EllipseSC` (`orderType=0x19`, index 25) sont déjà décodés et rendus par le moteur RDP Go. Leur profil strict accepte les champs explicites, les coordonnées absolues dans le bureau, les modes de remplissage et les opérations ROP2 actuellement supportés. En revanche, leurs branches de décodage ne consomment pas `TS_BOUNDS` / `TS_ZERO_BOUNDS_DELTAS` et ne transmettent pas de rectangle de clipping au framebuffer.

Les ADR-0152 à ADR-0157 ont étendu le contrat de clipping aux variantes CB, aux ordres bitmap simples et aux quatre ordres Multi* déjà pris en charge. Le framebuffer sait déjà rasteriser les formes Polygon/Ellipse en spans horizontaux puis limiter ces spans à un rectangle inclusif, sans déplacer la géométrie ni modifier la phase des motifs. Le parseur SC reste donc le point d'intégration manquant.

Les index PolygonSC et EllipseSC sont suivis indépendamment, mais restent non annoncés et désactivés par défaut. Cet ADR ne doit pas les activer. Il ne doit pas non plus confondre le clipping de la région de rendu avec l'acceptation de géométries hors bureau : les coordonnées des formes et les sommets restent soumis aux validations strictes existantes.

## Décision proposée

1. Étendre uniquement les branches de décodage `PolygonSC` et `EllipseSC` pour accepter `TS_BOUNDS` et `TS_ZERO_BOUNDS_DELTAS`, sans modifier les index 20/25, les octets de capacité, les conditions d'annonce, les valeurs par défaut de `polygonSCEnabled` / `ellipseSCEnabled`, ni les gardes de session. Les deux ordres restent indisponibles en production tant qu'une décision distincte n'autorise pas leur négociation.
2. Accepter uniquement les drapeaux de contrôle déjà nécessaires au profil SC, auxquels s'ajoutent `TS_BOUNDS` et `TS_ZERO_BOUNDS_DELTAS`. Refuser les bits inconnus et `TS_DELTA_COORDINATES` : le point de départ de PolygonSC et le rectangle d'EllipseSC restent absolus ; le `CodedDeltaList` de PolygonSC conserve sa sémantique propre.
3. Lire les sept champs SC complets et explicites avec le mécanisme de field flags partagé. Rejeter les champs omis, supplémentaires, tronqués ou les données résiduelles incompatibles avec le profil strict. Traiter les bornes dans le même ordre que les profils CB : décoder les field flags, lire ensuite `TS_BOUNDS` si nécessaire, puis résoudre l'intersection avec le bureau au moyen de `readRDPPrimaryBounds` et `resolveRDPPrimaryOrderClip`.
4. Exiger `TS_BOUNDS` lorsque `TS_ZERO_BOUNDS_DELTAS` est présent. Avec `TS_ZERO_BOUNDS_DELTAS`, réutiliser exactement le rectangle mémorisé par la session sans consommer d'octets de bornes. Un ordre sans `TS_BOUNDS` ne reçoit aucune borne implicite, même si un rectangle précédent est mémorisé.
5. Préserver les validations géométriques actuelles : PolygonSC conserve son point initial et tous ses points décodés dans le bureau ; EllipseSC conserve ses coordonnées inclusives absolues, ordonnées et dans le bureau. Les coordonnées négatives, inversées, hors bureau, les deltas de points invalides et les formes dégénérées déjà refusées le restent. L'acceptation de géométries hors bureau est explicitement exclue.
6. Pour chaque forme valide, rasteriser la géométrie d'origine avec les limites actuelles, puis appliquer le rectangle de clipping aux spans horizontaux. Le clipping doit limiter les lignes Y et les intervalles X réellement rendus ; il ne suffit pas de clipper le rectangle englobant. Conserver les coordonnées absolues de la forme, le remplissage `ALTERNATE`, la couleur, le ROP2 et l'ordre des opérations.
7. Transmettre `clipBounds` et `hasClipBounds` dans l'opération framebuffer uniquement si l'intersection contient au moins un pixel de la forme. Une forme entièrement clippée est un no-op framebuffer valide : elle ne crée aucune opération visible, mais les bornes et l'état d'ordre valides sont commis. Une borne entièrement hors bureau suit la même règle après résolution de l'intersection.
8. Ne pas modifier les opérations ROP2 supportées par le profil SC. Les ROP2 continuent de s'appliquer au framebuffer courant, uniquement sur les pixels visibles. Le canal alpha reste opaque conformément au modèle RGBA existant ; aucune couleur ni aucun pixel ne doit être écrit hors de l'intersection.
9. Conserver les plafonds existants (`maxRDPPrimaryOrders`, `maxRDPBitmapRects`, `maxRDPPolygonPoints`, `maxRDPPolygonBytes`, `maxRDPPolygonSpans` et `maxRDPDesktopArea`). Le budget de décodage/rasterisation continue de compter la géométrie complète, même si une partie ou la totalité est ensuite clippée ; le clipping ne permet pas de contourner les limites CPU/mémoire. Toute addition et tout calcul de surface restent vérifiés avant conversion ou allocation.
10. Préserver l'atomicité de `parseRDPOrdersUpdateDataAt` : un champ incomplet, une borne invalide, un débordement, un ordre mal formé ou une erreur tardive restaure l'état initial et ne produit aucune opération framebuffer partielle. L'état des bornes demeure dans `rdpPrimaryOrderState`, isolé par session ; aucune donnée n'est partagée entre connexions.
11. Ajouter des tests indépendants PolygonSC/EllipseSC pour les bornes absolues, deltas signés, bords inchangés, indicateurs absolu et delta simultanés (delta prioritaire), `TS_ZERO_BOUNDS_DELTAS`, absence d'héritage, `TS_ZERO_BOUNDS_DELTAS` sans `TS_BOUNDS`, contrôles inconnus, coordonnées delta interdites, troncature, inversion, overflow et rollback. Ajouter des tests framebuffer pixel par pixel pour les quatre bords, les intersections partielles et vides, plusieurs formes dans un PDU, tous les ROP2 déjà autorisés, l'absence de pixels hors région et l'isolation de session ; conserver les seeds et le fuzzing.
12. Couvrir les chemins parser, framebuffer et session TLS avec les booléens SC explicitement activés dans les tests. Les suites Windows Server 2019/2022 restent exécutées exclusivement en CI et servent ici de non-régression générale : puisque les index 20/25 restent non annoncés, elles ne constituent pas une preuve d'interopérabilité Windows de ces ordres. Aucun test Windows ne doit être lancé sur LT209227.
13. Exclure de cet incrément l'annonce ou l'activation des index 20/25, les coordonnées géométriques hors bureau, les formes `PolygonCB` / `EllipseCB`, `Polyline`, `LineTo`, les ordres Multi*, les nouveaux modes de remplissage, les styles de brosse et toute extension ROP2. Chaque extension exige son propre contrat et ses preuves.

## Conséquences

- (+) Les deux variantes SC suivent le même contrat de clipping `TS_BOUNDS` que les variantes CB et les autres ordres primaires déjà traités.
- (+) Le framebuffer n'écrit que les pixels réellement visibles dans l'intersection ; la géométrie et les ROP2 ne sont pas altérés.
- (+) Les formes entièrement invisibles sont consommées comme no-op, sans opération de rendu ni état de bornes partiellement validé.
- (+) Aucun index de négociation n'est annoncé et aucun profil de production n'est élargi.
- (−) Les formes dont les coordonnées sortent du bureau restent refusées, même si leur intersection avec les bornes serait visible.
- (−) Les tests Windows existants ne prouvent pas l'interopérabilité SC tant que les index restent non annoncés ; une activation future exigera un ADR et des preuves dédiées.

## Alternatives envisagées

- **Clipper seulement le rectangle englobant** : écartée, car cela ne garantit pas que les pixels rasterisés restent dans les bornes ; le clipping doit agir sur les spans.
- **Réutiliser automatiquement les dernières bornes pour chaque ordre** : écartée, car le protocole exige `TS_BOUNDS` sur chaque ordre auquel le rectangle mémorisé s'applique.
- **Accepter des points ou rectangles hors bureau** : écartée, car cela élargirait les validations géométriques et les coûts de rasterisation ; ce sujet doit faire l'objet d'un contrat séparé.
- **Annoncer les index PolygonSC/EllipseSC en même temps** : écartée, car le clipping n'est pas une preuve d'interopérabilité ni une décision d'activation de capacité.

## Références

- [MS-RDPEGDI — Primary Drawing Order](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/23f766d4-8343-4e6b-8281-071ddccc0272)
- [MS-RDPEGDI — PolygonSC](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/22e1117f-d40d-41df-9709-59389ac1f8dc)
- [MS-RDPEGDI — EllipseSC](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/5146fab3-c43f-44d7-b541-04666a80e33b)
- [MS-RDPEGDI — Delta-Encoded Points](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/6c7b2a52-103c-4a7d-a2a9-997416d4a475)
- [ADR-0152 — Clipping des ordres graphiques RDP](0152-clipping-des-ordres-graphiques-rdp.md)
- [ADR-0157 — Clipping MultiDstBlt](0157-clipping-multidstblt-rdp.md)
