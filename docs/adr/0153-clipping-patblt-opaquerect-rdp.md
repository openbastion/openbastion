# ADR-0153 — PatBlt et OpaqueRect respectent les bornes de clipping RDP

**Statut** `Proposé` · 30 novembre 2026 · à accepter explicitement avant implémentation

## Contexte

L'ADR-0152 a étendu le rectangle `TS_BOUNDS` / `TS_ZERO_BOUNDS_DELTAS` partagé aux ordres PolygonCB et EllipseCB. Les ordres DstBlt, ScrBlt, MemBlt et Mem3Blt utilisent déjà ce même état de session. Le profil PatBlt/OpaqueRect (index de négociation 1, activé uniquement en 32 bpp) reste toutefois limité au rectangle géométrique et au clipping du bureau : son parseur rejette actuellement les indicateurs `TS_BOUNDS`.

Cette différence laisse deux consommateurs courants du profil graphique sans le clipping demandé par le serveur. Pour PatBlt, le rendu doit en outre préserver la phase de la brosse, y compris lorsque le bord gauche ou supérieur est coupé. Clipper uniquement le rectangle englobant sans conserver les coordonnées d'origine peut déplacer le motif et modifier les pixels produits par les ROP déjà supportés.

Le parseur reçoit des données distantes. Les bornes, dimensions, intersections et allocations doivent donc rester validées, transactionnelles et plafonnées. Le profil de négociation ne doit pas être élargi par cette décision.

## Décision proposée

1. Étendre uniquement les profils PatBlt et OpaqueRect déjà négociés sous l'index 1 pour accepter `TS_BOUNDS` et `TS_ZERO_BOUNDS_DELTAS`. Ne changer ni l'index, ni le profil 32 bpp, ni les champs PatBlt/OpaqueRect, ni les ROP ou styles de brosse annoncés.
2. Réutiliser exclusivement `rdpPrimaryOrderState.bounds` et `readRDPPrimaryBounds`. Un ordre avec `TS_BOUNDS` met à jour les bords encodés ; `TS_ZERO_BOUNDS_DELTAS` réutilise le dernier rectangle sans lire d'octet de bornes. Le drapeau zéro sans `TS_BOUNDS` est refusé. Un ordre sans `TS_BOUNDS` n'hérite pas du clipping précédent.
3. Appliquer le rectangle inclusif de clipping à la destination de PatBlt et OpaqueRect, après validation des coordonnées géométriques selon le profil existant et avant toute allocation de pixels. Intersecter avec le bureau ; une intersection vide est un no-op valide qui consomme l'ordre et commet son état protocolaire valide.
4. Pour OpaqueRect, ne générer que les pixels de l'intersection visible. Pour PatBlt, ne développer la brosse que sur l'intersection visible, mais calculer chaque pixel à partir de ses coordonnées absolues d'origine et de l'origine de brosse reçue. Le clipping ne translate ni la géométrie, ni la phase de motif ; les opérations ROP existantes s'appliquent uniquement aux pixels visibles.
5. Conserver le comportement actuel pour les ordres sans `TS_BOUNDS`. Ne pas appliquer implicitement les dernières bornes mémorisées à un ordre suivant qui n'a pas le drapeau.
6. Préserver l'atomicité : les bornes, champs et caches ne sont commis qu'après décodage complet de l'ordre et validation du rendu. Une troncature, une borne inversée, un delta hors plage, un indicateur invalide ou un dépassement de budget rejette toute la mise à jour et restaure l'état initial.
7. Borner le travail et la mémoire à la surface visible et aux plafonds existants (`maxRDPDesktopArea`, `maxRDPBitmapRects`, dimensions du bureau et limites du profil PatBlt). Le clipping ne doit pas autoriser des dimensions géométriques ou des calculs intermédiaires non bornés. Les additions et intersections sont calculées dans un type suffisamment large avant conversion.
8. Ajouter des tests de décodage pour bornes absolues, delta positif/négatif, bords inchangés, indicateurs absolu/delta simultanés (delta prioritaire), `TS_ZERO_BOUNDS_DELTAS`, ordre sans `TS_BOUNDS`, troncature, inversion et overflow. Ajouter des tests de rendu pixel par pixel pour PatBlt et OpaqueRect partiellement et totalement clippés, les quatre bords du bureau, ROP, brosses unies et mises en cache, phase de motif inchangée, limites de mémoire et rollback.
9. Ajouter ou étendre les scénarios d'interopérabilité Windows Server 2019 et 2022 en CI, sur le profil 32 bpp annoncé, pour vérifier que les deux ordres respectent les bornes et que les ordres sans indicateur ne réutilisent pas le clipping historique. Aucun test Windows ne doit être lancé sur LT209227.
10. Exclure explicitement MultiOpaqueRect, MultiPatBlt, MultiScrBlt, MultiDstBlt, Polyline, PolygonSC, EllipseSC, LineTo, coordonnées géométriques hors bureau, nouveaux styles de brosse et nouveaux ROP. Chacun nécessite un contrat indépendant, ses propres plafonds et preuves avant activation.

## Conséquences

- (+) Les deux ordres déjà annoncés respectent le rectangle de clipping du serveur sans modifier leur négociation.
- (+) PatBlt conserve la phase absolue de la brosse et ne développe que les pixels visibles.
- (+) L'état partagé reste isolé par session et les mises à jour restent transactionnelles.
- (+) Les intersections vides ne créent aucune opération framebuffer ni allocation de pixels.
- (−) Les ordres Multi* et les autres formes restent sans clipping étendu et doivent continuer à refuser les indicateurs non pris en charge.
- (−) Le profil reste limité à 32 bpp et aux champs, brosses et ROP déjà décodés ; cette décision n'élargit pas la compatibilité RDP revendiquée.

## Alternatives envisagées

- **Clipper après avoir développé la brosse sur le rectangle complet** : écartée, car cela conserve une allocation proportionnelle à la surface non visible et augmente inutilement le coût sur des entrées distantes.
- **Déplacer l'origine de la brosse vers le rectangle clippé** : écartée, car cela change la phase du motif et donc le résultat ROP attendu.
- **Appliquer le dernier clipping à tous les ordres suivants** : écartée, car le protocole exige `TS_BOUNDS` sur chaque ordre auquel les bornes s'appliquent.
- **Étendre en même temps les ordres Multi* et les formes non-CB** : écartée, car leurs structures de champs et leurs règles de géométrie demandent des parseurs, budgets et tests spécifiques.

## Références

- [MS-RDPEGDI — Primary Drawing Order](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/23f766d4-8343-4e6b-8281-071ddccc0272)
- [MS-RDPEGDI — PatBlt](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/bd4bf5e7-b988-45f9-8201-3b22cc9aeeb8)
- [MS-RDPEGDI — Primary Drawing Order](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/23f766d4-8343-4e6b-8281-071ddccc0272)
- [MS-RDPBCGR — Order Capability Set](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpbcgr/9f409c29-480c-4751-9665-510b8ffff294)
- [ADR-0144 — Activation du profil PatBlt et OpaqueRect](0144-activation-du-profil-patblt-et-opaquerect-rdp.md)
- [ADR-0152 — Clipping des ordres graphiques RDP](0152-clipping-des-ordres-graphiques-rdp.md)
