# Conformité de licence et provenance du benchmark

> Statut : **analyse à relire**. Applique la politique [`licensing-agpl-3.0.md`](../../.agents/policies/licensing-agpl-3.0.md) et la section [`docs/licensing/`](../licensing/README.md) aux neuf dépôts de l'[analyse](repository-analysis.md). Ce document n'est pas un avis juridique ; il identifie ce qui exigerait une revue avant toute reprise.

## 1. Règle appliquée

1. **Aucun code des dépôts de référence n'entre dans OpenBastion par ce benchmark.** Toutes les capacités retenues sont des *concepts* à réimplémenter indépendamment, à partir de leur description fonctionnelle et de nos propres ADR. Les dépôts ont été lus dans un répertoire de travail hors de l'arbre, puis ne sont pas cités au-delà de chemins de fichiers.
2. Une reprise directe de code, même minime, suit la procédure de la section 5 **avant** tout commit, et exige l'accord du propriétaire.
3. Aucun asset (logo, icône, police, capture, gabarit d'écran) n'est repris ; aucune interface n'est reproduite à l'identique.
4. Les noms de produits sont cités pour l'analyse seulement, jamais dans l'interface ou la documentation utilisateur d'OpenBastion.

## 2. Licences constatées

| Dépôt | Licence (fichier `LICENSE`) | Titulaire indiqué | CLA / DCO | Marque | Édition fermée | Compatibilité d'une reprise dans OpenBastion (AGPL-3.0-only) |
|---|---|---|---|---|---|---|
| Orion Belt | AGPL-3.0-only | non indiqué (aucun en-tête) ; contributeurs listés dans `docs/CONTRIBUTING.md` | aucun | aucune | non | compatible, avec notices. **Attention** : relicencié en AGPL à la v1.5.0 (`docs/ROADMAP.md:20`), donc le code antérieur a une autre licence |
| Casvisor | Apache-2.0 | « The casbin Authors » (en-têtes) | aucun | aucune | non (README : « no enterprise edition ») | compatible (Apache-2.0 → GPLv3/AGPLv3), en conservant LICENSE et en-têtes ; pas de fichier NOTICE |
| Vauban | BSD-2-Clause | Richard Ben Aleya | aucun | logos dans `docs/logos/`, statut inconnu | non | compatible, en conservant l'avis et la clause de non-garantie ; langage différent (Rust), reprise improbable |
| BastionOS Community | AGPL-3.0-only (depuis 1.5.2) | Lefeuvre IT Systems (en-têtes SPDX vérifiés en CI) | **CLA** v1.1 : licence au titulaire « under any license terms, including … commercial editions » | **oui** (`TRADEMARKS.md`) : « BastionOS » et logo interdits à un fork, produit ou service | oui (dépôt privé `bastionos-premium`) | compatible pour le code ≥ 1.5.2 seulement, sans le nom. **Jamais** de 1.3.0 à 1.5.1 (BSL 1.1, clause anti-concurrence) |
| Werbot | AGPL-3.0-only (cœur) ; Apache-2.0 pour `web/`, `sdk/`, `proto/` | non indiqué | DCO | non constatée | oui (`werbot-ee`, absent du dépôt) | compatible pour le cœur et les parties Apache, avec notices ; l'édition fermée est hors d'atteinte |
| RustGuac | Apache-2.0 | | | | non | compatible avec notices. **Mais** : `guacamole-common-js` (ASF) est embarqué sans fichier NOTICE, et le guacd construit lie `libvncclient` (GPL-2.0+), SPICE (LGPL) et FFmpeg : ne rien reprendre de la chaîne guacd |
| Warpgate | Apache-2.0 | « Warpgate contributors » | aucun | aucune | non | compatible avec notices. Les dépendances embarquées dans `vendor/` sont MIT/Apache, sauf `winscard` dont la licence n'est pas visible : ne pas la reprendre |
| JumpServer | GPL-3.0 (README : « GPLv3 », © FIT2CLOUD) ; pas de mention « or later » constatée | FIT2CLOUD | aucun fichier | non constatée | oui (X-Pack, dépôt privé) | combinaison possible (GPLv3 §13 / AGPLv3 §13), le code repris restant sous GPLv3 ; dépend d'Ansible (GPL-3.0). Reprise déconseillée |
| OneTerm | AGPL-3.0 (sans « only » ni « or later ») | non indiqué | aucun | aucune | non, mais dépend de services veops externes (`acl-api` en image, ITSM) | compatible avec notices. **Incohérence** : le badge du README annonce Apache-2.0 (`README.md:6`) ; c'est le fichier LICENSE qui fait foi |

## 3. Points de vigilance par composant tiers

| Composant vu | Où | Licence | Risque pour OpenBastion |
|---|---|---|---|
| `gordp` (RDP Go) | Casvisor | non vérifiable hors ligne | ADR-0081 en assure déjà la veille ; ne rien reprendre sans vérification |
| noVNC 1.4 | Casvisor | MPL-2.0 (copyleft par fichier) | compatible, mais un fichier modifié reste MPL ; OpenBastion a son propre visualiseur (`@openbastion/screen`) |
| `guacamole-common-js`, guacd | RustGuac, OneTerm, BastionOS | Apache-2.0 ; builds de guacd liés à des bibliothèques GPL-2.0+ | OpenBastion n'utilise pas guacd (ADR-0071) ; à maintenir |
| OpenH264 compilé depuis les sources | Vauban (fork AVX2) | BSD-2 ; **pas de couverture de brevets** H.264 hors binaire Cisco | ne pas introduire d'encodage H.264 sans revue de brevets (ADR-0101 : codecs sans perte) |
| IronRDP, sspi, picky | Vauban, Warpgate | MIT ou Apache-2.0 | utilisable comme bibliothèque Rust seulement ; sans objet pour le RDP Go d'OpenBastion |
| Base de géolocalisation `17monipdb.dat` | Casvisor | licence de données inconnue | ne pas reprendre |
| Pilote Dameng (`gitee.com/chunanyong/dm`) | Casvisor | non vérifiable | sans objet |
| `mvdan.cc/sh` | Werbot | BSD-3-Clause | candidat pour F11 : dépendance nouvelle à faire accepter (ADR-0223) |
| `cedar-go`, Casbin | Werbot, Casvisor, Vauban | Apache-2.0 | écartés par choix d'architecture, pas par licence |
| Moteur SSH d'OpenBao | Werbot, Warpgate, JumpServer, BastionOS | MPL-2.0 (OpenBao) | déjà dans la pile d'OpenBastion ; aucune nouvelle licence (ADR-0222) |
| Polices « Space Grotesk », « Barlow », « Work Sans » | Orion Belt, BastionOS, Warpgate | OFL-1.1 | sans objet : OpenBastion a Inter et IBM Plex Mono (ADR-0194) |
| Système « miso-ui » « recréé du langage visuel Miso » | Werbot (`tokens.css`) | provenance du langage visuel non établie | ne rien en reprendre, même comme inspiration de palette |

## 4. BastionOS : trois risques distincts

```mermaid
timeline
    title Licence du depot BastionOS (d'apres README et ADR-0112, ADR-0118 du depot)
    1.0.0 a 1.2.x : licence anterieure non analysee
    1.3.0 a 1.5.1 : Business Source License 1.1 (anti-concurrence, Change Date a 4 ans)
    1.5.2 et suivantes : AGPL-3.0-only, CLA au profit du titulaire, marque protegee
```

1. **Version source.** Seul le code des versions 1.5.2 et suivantes est sous AGPL. Une reprise depuis une étiquette 1.3.0–1.5.1 est exclue.
2. **CLA.** Le CLA concerne les contributeurs *vers* BastionOS, pas OpenBastion. Il signale toutefois que le code peut être relicencié par son titulaire. Une reprise chez nous resterait sous AGPL, avec le copyright du titulaire.
3. **Marque.** Le nom « BastionOS » ne peut apparaître dans aucune surface d'OpenBastion (UI, documentation utilisateur, paquets), même dans une phrase « compatible avec ».

## 5. Procédure si une reprise directe était proposée

```mermaid
flowchart TD
    A["Fragment candidat"] --> B{"Licence du fichier et de la version<br/>verifiee a la source ?"}
    B -- non --> X["Refus : reimplementer"]
    B -- oui --> C{"Compatible AGPL-3.0-only ?<br/>(GPL-3.0, MIT, BSD, ISC, Apache-2.0 ; MPL/LGPL = revue)"}
    C -- non --> X
    C -- oui --> D{"Marque, CLA, brevet, edition fermee ?"}
    D -- oui --> X
    D -- non --> E["DEMANDE au proprietaire"]
    E -- refus --> X
    E -- accord --> F["Provenance : URL, commit, auteurs, licence, modifications"]
    F --> G["Notice dans THIRD_PARTY_NOTICES.md et docs/licensing/,<br/>en-tete d'origine conserve"]
    G --> H["make license-check vert, commit dedie"]
```

Aucune des capacités du [catalogue](feature-comparison-matrix.md) n'en a besoin : chacune est décrite à un niveau qui permet de la concevoir à partir de nos propres contrats.

## 6. Interfaces

Les motifs d'écran retenus dans l'[analyse UX](frontend-ux-analysis.md) sont des fonctions (une boîte d'approbations triée par échéance, une liste de commandes qui positionne la relecture), pas des mises en page. Les écrans d'OpenBastion restent dessinés avec ses tokens, ses composants et sa grille (ADR-0166, ADR-0194). Aucune capture des produits de référence n'est versionnée dans le dépôt.

## 7. Dépendances nouvelles que le plan pourrait introduire

| Dépendance | Pour | Licence | Statut |
|---|---|---|---|
| `mvdan.cc/sh` | F11, analyse shell | BSD-3-Clause | à décider (ADR-0223) |
| aucune autre pour P0–P1 | F01, F02, F05, F06, F07, F08, F10, F14, F15, F16, F21, F22 : bibliothèque standard Go et briques existantes (Transit, outbox, PostgreSQL) ; F03 : moteur SSH d'OpenBao, déjà présent | — | — |

Toute dépendance retenue passera par `govulncheck`, le SBOM et la vérification de licence existants (ADR-0052, ADR-0094).
