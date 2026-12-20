# Analyse de conformité des licences — références OpenBastion

**Date :** 20 décembre 2026  
**Dépôt cible :** `openbastion/openbastion`  
**Licence cible constatée :** AGPL-3.0  
**Statut :** pré-audit documentaire ; ne constitue pas un avis juridique ni un audit exhaustif de dépendances.

## 1. Objectif

Évaluer les conditions de réutilisation éventuelle des références PAM et définir une méthode de provenance pour toute fonctionnalité inspirée de leurs concepts.

La licence actuellement déclarée dans le dépôt OpenBastion est AGPL-3.0. Ce document ne propose pas de changement de licence. Toute évolution de licence exigerait une décision distincte du propriétaire et une analyse de l'ensemble des contributions et dépendances.

## 2. Licences des dépôts de référence

| Dépôt | Licence identifiée dans les métadonnées / fichiers consultés | Conséquence prudente |
|---|---|---|
| orion-belt-dev/orion-belt | AGPL-3.0 | Ne pas copier de code ; analyse conceptuelle seulement sans revue juridique |
| casvisor/casvisor | Apache-2.0 | Réutilisation de code potentiellement possible sous conditions, après audit fichier/dépendance |
| rbenaley/Vauban | BSD-2-Clause | Réutilisation potentiellement possible sous conditions d'attribution et de conservation des notices |
| su2626/bastionos-community | AGPL-3.0 | Ne pas copier de code ; analyse conceptuelle seulement |
| werbot/werbot | AGPL-3.0 annoncée pour le dépôt ; composants spécifiques à vérifier | Ne pas supposer que tous les sous-projets sont Apache-2.0 |
| sol1/rustguac | Apache-2.0 | Examiner séparément guacd, dépendances et assets |
| warp-tech/warpgate | Apache-2.0 | Vérifier les fichiers vendoriés, modifications et notices |
| jumpserver/jumpserver | GPL-3.0 | Ne pas incorporer de code sans analyse de compatibilité et avis juridique |
| veops/oneterm | AGPL-3.0 selon LICENSE et métadonnées consultés ; badge README divergent | Traiter comme AGPL-3.0 jusqu'à clarification officielle |

Cette table est un relevé de premier niveau. Elle ne certifie pas les licences de chaque fichier, sous-module, binaire, asset, dépendance ou version publiée.

## 3. Règle de réutilisation

### 3.1 Par défaut : implémentation indépendante

OpenBastion peut étudier :
- les protocoles et standards publics ;
- les patterns d'architecture génériques ;
- les modèles de menace ;
- les workflows métier ;
- les approches UX générales ;
- les comportements documentés par des spécifications ouvertes.

L'implémentation doit être écrite indépendamment, avec des noms, structures, commentaires, tests et documentation originaux. Une ressemblance fonctionnelle issue d'un standard ou d'un pattern courant ne justifie pas la copie de code, de documentation expressive ou d'assets.

### 3.2 Réutilisation de code sous licence permissive

Une éventuelle réutilisation depuis Apache-2.0 ou BSD-2-Clause nécessite :
- vérification de la licence au commit exact ;
- vérification du copyright et des notices ;
- conservation de LICENSE/NOTICE applicables ;
- identification des modifications ;
- inventaire des dépendances transitives ;
- validation de compatibilité avec AGPL-3.0 ;
- analyse des brevets et conditions Apache-2.0 ;
- approbation explicite avant import.

Aucun code de ces projets n'a été importé dans le cadre de cet audit.

### 3.3 GPL / AGPL

Pour les dépôts GPL-3.0 ou AGPL-3.0, aucune copie, dérivation, vendoring ou adaptation ne doit être entreprise avant une analyse juridique spécifique de la compatibilité avec la licence cible et des obligations de distribution/network use applicables.

La présence d'une licence AGPL dans un projet ne signifie pas que son architecture ou ses idées générales sont interdites d'étude ; elle impose de distinguer soigneusement les idées, les interfaces publiques et l'expression protégée.

## 4. Audit des dépendances OpenBastion à effectuer

Le présent audit n'a pas inspecté exhaustivement :
- tous les `go.mod` et `go.sum` ;
- tous les `package.json` et lockfiles npm ;
- tous les manifestes Cargo ;
- les dépendances indirectes et leurs licences ;
- les assets, polices, icônes, captures et illustrations ;
- les fichiers vendoriés et patches locaux ;
- les composants générés à partir de spécifications externes.

Étapes nécessaires avant toute intégration :
1. générer un SBOM par image et par package ;
2. identifier chaque dépendance directe et transitive ;
3. associer licence SPDX, URL et version immuable ;
4. détecter les licences absentes, incompatibles ou personnalisées ;
5. examiner les exceptions et fichiers NOTICE ;
6. documenter les assets non logiciels ;
7. valider le résultat avec la politique de licence du dépôt.

## 5. Contrôle de provenance obligatoire

Pour toute nouvelle dépendance ou code généré, conserver :
- nom et version exacte ;
- URL du dépôt source ;
- commit/tag immuable ;
- licence SPDX ;
- hash du contenu ;
- notices et copyright ;
- raison technique de l'ajout ;
- propriétaire de maintenance ;
- résultat du contrôle de compatibilité ;
- SBOM mis à jour.

Pour toute fonctionnalité inspirée d'une référence, conserver une note de conception qui décrit le besoin et les standards utilisés, sans copier la structure interne ou les commentaires de l'implémentation de référence.

## 6. Contrôles CI recommandés

- SBOM CycloneDX ou SPDX pour Go, npm, images et binaires.
- Scanner de licences sur lockfiles et dépendances transitives.
- Allowlist/denylist documentée et révisée.
- Échec CI sur licence inconnue ou non autorisée, avec mécanisme d'exception traçable.
- Vérification des notices dans les images distribuées.
- Contrôle des assets et polices.
- Vérification de provenance et attestations de build.

Ces contrôles doivent être alignés sur les workflows CI existants et ne pas introduire de faux positifs non maîtrisés.

## 7. Conclusion

La stratégie sûre pour OpenBastion est l'implémentation originale des concepts retenus. Les licences Apache-2.0 et BSD-2-Clause peuvent permettre une réutilisation sous conditions, mais aucune intégration de code n'est recommandée avant un audit fichier par fichier et dépendance par dépendance.

Les projets AGPL/GPL restent des références fonctionnelles et architecturales, pas des sources de code à copier.
