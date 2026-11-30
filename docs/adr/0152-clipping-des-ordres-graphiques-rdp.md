# ADR-0152 — Le clipping des ordres graphiques RDP est partagé et borné

**Statut** `Proposé` · 30 novembre 2026

## Contexte

Le moteur graphique RDP possède déjà un état de bornes de clipping partagé par session. Les profils DstBlt, ScrBlt, MemBlt et Mem3Blt décodent `TS_BOUNDS` et `TS_ZERO_BOUNDS_DELTAS`, puis intersectent leur destination avec le bureau et le rectangle de clipping. Les profils PolygonCB et EllipseCB, ajoutés ensuite avec leurs brosses mises en cache et leurs coordonnées delta (ADR-0146 à ADR-0148), refusent encore `TS_BOUNDS` et ne limitent donc pas leur rendu à la région de clipping demandée par le serveur.

MS-RDPEGDI définit les bornes comme un rectangle inclusif partagé entre les ordres primaires. `TS_BOUNDS` (0x04) indique que le rectangle doit être appliqué ; `TS_ZERO_BOUNDS_DELTAS` (0x20), utilisable uniquement avec `TS_BOUNDS`, réutilise le rectangle précédent. Chaque bord peut être absolu, delta signé sur un octet ou inchangé. Un ordre sans `TS_BOUNDS` ne reçoit pas implicitement les bornes précédentes.

Les ordres et les rectangles proviennent de la cible distante. Une erreur de décodage, un état de bornes partagé entre sessions ou un clipping appliqué seulement au rectangle englobant — au lieu des pixels réellement tracés — peut produire une image incorrecte, dépasser les limites du framebuffer ou transformer un flux hostile en consommation CPU/mémoire non bornée. Le clipping doit donc être défini comme une règle de rendu, avec état transactionnel, géométrie inclusive et budget explicite.

## Décision proposée

1. Étendre uniquement les profils déjà négociés PolygonCB (index 21) et EllipseCB (index 26) pour accepter `TS_BOUNDS` et `TS_ZERO_BOUNDS_DELTAS`. Corriger dans le même incrément la priorité des indicateurs dans le décodeur partagé des bornes, afin que le delta prévale lorsque les deux formes sont présentes. Ne modifier ni les index de négociation, ni les conditions d'annonce, ni les formats de coordonnées, ni les profils de brosse/ROP2.
2. Réutiliser l'état partagé `bounds` de `rdpPrimaryOrderState` et le décodeur commun `readRDPPrimaryBounds`. Les quatre composantes restent des coordonnées signées 16 bits et les bords non présents conservent leur valeur précédente (initialement `(0, 0, 0, 0)`). Si les indicateurs absolu et delta sont tous deux présents pour un même bord, l’encodage delta prévaut conformément à MS-RDPEGDI ; une paire de bornes inversée est rejetée.
3. Accepter `TS_ZERO_BOUNDS_DELTAS` uniquement en présence de `TS_BOUNDS`. Dans ce cas, réutiliser exactement le dernier rectangle de clipping de la session, sans lire d'octet de bornes. Sans `TS_BOUNDS`, aucun clipping historique n'est appliqué à l'ordre, même si un rectangle reste mémorisé pour un ordre ultérieur.
4. Intersecter le rectangle de clipping inclusif avec le bureau avant le rendu. Une intersection vide est un no-op valide. Dans ce premier incrément, les coordonnées de la géométrie PolygonCB/EllipseCB restent soumises aux validations actuelles et doivent appartenir au bureau ; l'ADR n'autorise pas les sommets ou rectangles géométriques hors framebuffer.
5. Appliquer le clipping à la géométrie rasterisée, pas uniquement à son rectangle englobant : pour PolygonCB, limiter chaque span horizontal à l'intervalle X du clipping et ne conserver que les lignes Y comprises dans l'intervalle ; appliquer la même règle aux spans d'EllipseCB. Aucun pixel situé hors du bureau ou du rectangle de clipping ne peut atteindre le framebuffer.
6. Conserver les coordonnées de la géométrie et l'origine de brosse d'origine pendant le clipping. Le clipping ne translate ni les points, ni la phase de motif ; les ROP2 et les couleurs ne s'appliquent qu'aux pixels visibles. Une forme entièrement clippée ne crée aucune opération visible ni nouvelle image, mais son état protocolaire valide est commis.
7. Maintenir l'isolation par session : l'historique des quatre bords vit uniquement dans l'état primaire de la session RDP. Ne pas partager les bornes entre connexions, clients, canaux ou framebuffers. Une réactivation RDP réinitialise l'état selon les règles existantes des caches d'ordres.
8. Préserver l'atomicité existante : les nouvelles bornes et les autres champs d'ordre ne sont validés/commis qu'après décodage complet de la mise à jour. Un ordre tronqué, une borne delta hors int16, un rectangle inversé ou une erreur de rasterisation rejette la mise à jour sans laisser d'état partiel réutilisable ; la session suit le comportement fail-closed du parseur.
9. Conserver et rendre explicites les plafonds : dimensions du bureau, `maxRDPPrimaryOrders`, `maxRDPBitmapRects`, `maxRDPPolygonPoints`, `maxRDPPolygonBytes` et `maxRDPDesktopArea` continuent de borner le travail et la sortie. Le clipping ne doit jamais servir à contourner les limites de décodage/rasterisation ni déclencher une allocation proportionnelle à des coordonnées non bornées. Les additions de coordonnées et calculs de surfaces sont effectués dans un type signé/suffisamment large avant toute conversion.
10. Ajouter des tests de décodage pour bornes absolues, delta positif/négatif, bords inchangés, présence simultanée des indicateurs absolu/delta (delta prioritaire), `TS_ZERO_BOUNDS_DELTAS`, ordre sans `TS_BOUNDS`, inversion, troncature et overflow. Ajouter des tests de rendu pixel par pixel pour polygon/ellipse partiellement et totalement clippés, clipping aux quatre bords du bureau, phase de brosse inchangée, ROP2 et absence de pixels hors région. Vérifier l'isolation de session, le rollback sur erreur, les limites de rectangles/pixels, le fuzzing et les chemins Orders slow/fast-path qui partagent le parseur.
11. Ajouter des scénarios d'interopérabilité Windows Server 2019 et 2022 en CI, sur les profils 32 bpp déjà annoncés, avec des scènes qui produisent des bornes partielles et réutilisées sur PolygonCB/EllipseCB. Comparer les pixels visibles et vérifier qu'aucune opération ne fuit hors du rectangle demandé. Les tests Windows restent exclusivement dans GitHub Actions ; aucun test Windows ne doit être lancé sur LT209227.
12. Ne pas inclure dans cet incrément les autres ordres primaires non encore pris en charge, les coordonnées géométriques hors bureau, les formes Multi*, les nouveaux styles de brosse, les variantes ROP, ni une activation de nouveaux index. Chaque extension de profil exige son propre contrat, ses plafonds et ses preuves avant annonce.

## Conséquences

- (+) PolygonCB et EllipseCB respectent le rectangle de clipping partagé défini par MS-RDPEGDI, sans altérer leur géométrie ni leur phase de brosse.
- (+) Le rendu est limité au framebuffer et à la région demandée ; les intersections vides restent des no-op déterministes.
- (+) Les bornes restent isolées par session et sont commises avec les autres états d'ordre de façon transactionnelle.
- (+) Les profils annoncés restent inchangés ; aucune capacité graphique nouvelle n'est revendiquée.
- (−) Les formes dont la géométrie sort du bureau restent refusées dans ce premier incrément, même si leur partie visible pourrait théoriquement être clippée.
- (−) Le clipping n'est pas encore généralisé aux ordres primaires futurs ou non pris en charge ; ceux-ci doivent continuer à refuser les contrôles inconnus.

## Alternatives envisagées

- **Clipper uniquement le rectangle englobant** : écartée, car cela ne suffit pas pour polygon/ellipse ; le rasteriseur doit empêcher chaque pixel hors région d'être rendu.
- **Réinitialiser les bornes à chaque ordre** : écartée, car `TS_ZERO_BOUNDS_DELTAS` et les composantes non encodées reposent sur l'état partagé précédent défini par le protocole.
- **Appliquer automatiquement les dernières bornes à tous les ordres suivants** : écartée, car le protocole exige le drapeau `TS_BOUNDS` pour qu'un ordre soit soumis au rectangle mémorisé.
- **Accepter des coordonnées de géométrie hors framebuffer dès maintenant** : écartée, car cela élargirait simultanément les règles de rasterisation et de clipping ; ce cas nécessite un contrat distinct et des budgets de calcul dédiés.
- **Décoder les bornes dans un cache global ou dans le framebuffer** : écartée, car les bornes sont un état protocolaire de session et doivent rester isolées des autres sessions et de la couche de rendu.

## Références

- [MS-RDPEGDI — Primary Drawing Order](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/23f766d4-8343-4e6b-8281-071ddccc0272)
- [MS-RDPEGDI — Primary Drawing Orders](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/a8a67fe1-4117-453d-9ea2-ab67bc1c10ef)
- [MS-RDPEGDI — PolygonCB](https://learn.microsoft.com/en-us/openspecs/windows_protocols/ms-rdpegdi/24f4e229-1f9f-4633-b9be-66d7579ba36d)
