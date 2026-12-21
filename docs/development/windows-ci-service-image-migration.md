# Migration CI Windows vers les images GHCR préinstallées

Ce document suit la migration vers une VM Windows déclarée comme service GitHub Actions. Il complète ADR-0217. Au 21 décembre 2026, les services Windows Server 2019 et 2022 sont promus dans le workflow canonique `windows-rdp.yml` pour les profils préinstallés (Server 2019 en 16 bpp ; Server 2022 en 16 et 32 bpp, sans session au démarrage, clavier en-US). Le profil clavier fr-FR dispose d’une image runtime dédiée Server 2022 (16 bpp, sans session), publiée et démarrée avec succès sous KVM dans [iso-windows run #50763687985](https://github.com/openbastion/iso-windows/actions/runs/50763687985), digest `sha256:0413ac337a957c4c849977bd8a6884fca8212211372f8d76fd635ae223844d22` ([PR #5](https://github.com/openbastion/iso-windows/pull/5)). Son parcours RDP sur le service natif est en cours de validation ; seule la session console reste dans `windows-extended`. Les rôles Kerberos/RDSH restent temporairement sur le chemin historique ; ils ne sont pas déclarés migrés.

## Bascule canonique progressive — 21 décembre 2026

La branche `ci/windows-vm-lifecycle` promeut le contrat déjà validé du shadow dans le workflow canonique :

- `windows-runtime` déclare nativement `jobs.<job>.services.windows` pour Server 2019 et 2022 (y compris la variante fr-FR Server 2022), avec les digests immuables de `runtime-image.ref` et les permissions `packages: read` / `GITHUB_TOKEN`.
- Le job conserve la préparation par run, le transfert et la synchronisation du partage, la capture réseau, les tests RDP, recording/replay, les parcours navigateur, les tests extended mouse, les clients de référence FreeRDP/gopher-rdp, le logoff final, le nettoyage des secrets et les diagnostics.
- Le job historique `windows-extended` ne conserve que le profil qui n’est pas représenté par une image runtime : session console. Le clavier fr-FR utilise désormais une image dédiée issue du même bootstrap OEM ; le digest est publié et le smoke test KVM est réussi. La validation RDP sur le service natif reste à confirmer. Les jobs Kerberos et RDSH restent eux aussi sur le bootstrap historique, car leurs rôles AD DS / Session Host sont configurés pendant l’installation et ne sont pas encore pris en charge par le bootstrap du runtime préinstallé.
- Le workflow `windows-rdp-runtime-shadow.yml` devient un canari manuel/hebdomadaire ; il ne duplique plus les validations PR du workflow canonique.

Cette étape ne prétend donc pas à la parité complète. La suppression des chemins historiques est bloquée jusqu’à la publication et à la validation d’images runtime adaptées aux profils étendus et aux rôles Kerberos/RDSH, puis à la preuve de parité de leurs assertions.

## État de réalisation

| Étape | Preuve | État |
|---|---|---|
| Image OCI Windows Server 2022 préinstallée | `openbastion/iso-windows#4` fusionnée ; image publiée par digest | Terminée |
| Image OCI Windows Server 2019 préinstallée | [iso-windows run #50656490752](https://github.com/openbastion/iso-windows/actions/runs/50656490752), digest `sha256:ebf59482686a0135bd8aca48cefe8ef9fa01985e8f8b692d02098cca6cd6b858` | Terminée |
| Image OCI Windows Server 2022 fr-FR | [iso-windows run #50763687985](https://github.com/openbastion/iso-windows/actions/runs/50763687985), smoke test KVM réussi, digest `sha256:0413ac337a957c4c849977bd8a6884fca8212211372f8d76fd635ae223844d22` | Image publiée ; RDP à valider |
| Shadow runtime Server 2019 + 2022 | PR #526, commit `cc9fb708`; deux jobs matrix et validation de provenance ; CI générale #50680704170, Windows RDP #50680704251 et runtime shadow #50680704152 | Réussie |
| Pilote runtime sur runner GitHub | `openbastion#528` fusionnée ; démarrage Windows/RDP validé | Terminée |
| Déclaration native `jobs.<job>.services.windows` | `openbastion#531` fusionnée ; workflow shadow actif | Terminée |
| Première exécution shadow | Run [#50108479752](https://github.com/openbastion/openbastion/actions/runs/50108479752) | Réussie |
| Deuxième exécution shadow initiale | Run [#50114261686](https://github.com/openbastion/openbastion/actions/runs/50114261686) | Réussie |
| Shadow étendu : recording/replay et navigateur | Runs [#50369182756](https://github.com/openbastion/openbastion/actions/runs/50369182756) et [#50369182712](https://github.com/openbastion/openbastion/actions/runs/50369182712) | Réussis |
| Validation après stabilisation Windows et fusion de la PR #532 | [Windows RDP #50645799325](https://github.com/openbastion/openbastion/actions/runs/50645799325), [runtime shadow #50645799321](https://github.com/openbastion/openbastion/actions/runs/50645799321), [CI générale #50645799372](https://github.com/openbastion/openbastion/actions/runs/50645799372), commit `154970ae` | Réussie |
| Parité complète et migration des autres scénarios | Comparaison avec `.github/workflows/windows-rdp.yml` | À faire |

Les deux exécutions initiales [#50108479752](https://github.com/openbastion/openbastion/actions/runs/50108479752) et [#50114261686](https://github.com/openbastion/openbastion/actions/runs/50114261686) ont validé le pilote. Le lot shadow étendu a ensuite réussi sur deux exécutions indépendantes : [#50369182756](https://github.com/openbastion/openbastion/actions/runs/50369182756) (dispatch manuel) et [#50369182712](https://github.com/openbastion/openbastion/actions/runs/50369182712) (événement PR). Le run manuel valide la provenance de l'image, le logoff, l'enregistrement/rejeu RDP avec PostgreSQL, le resize navigateur, le clipboard, l'operator paste, le graphics pipeline, le screen choice, ainsi que le nettoyage des secrets et la collecte des diagnostics. Cela confirme ce périmètre shadow, mais pas la parité de toute la matrice historique.

L'image Windows Server 2022 de ce lot est épinglée par digest `ghcr.io/openbastion/iso-windows/windows-server-2022@sha256:cca61aab7e435ddb6dc72d4701e18dfc42db88af705deb48f41340e86ac4b9d1`, construite depuis le commit source `0bca5900f6ea4b7260c6c12308248c453c010410` dans [iso-windows run #50364065352](https://github.com/openbastion/iso-windows/actions/runs/50364065352). L'image Windows Server 2019 a ensuite été reconstruite depuis le commit OpenBastion `45b5942fcb0f7ab2f1f6ac86c0b1e56fbe9fdcf4` dans [iso-windows run #50656490752](https://github.com/openbastion/iso-windows/actions/runs/50656490752). Le digest publié est `ghcr.io/openbastion/iso-windows/windows-server-2019@sha256:ebf59482686a0135bd8aca48cefe8ef9fa01985e8f8b692d02098cca6cd6b858` (tag `2019-45b5942fcb0f-service`).

Après les corrections de bootstrap et l'attente de la stratégie de groupe machine, l'image Server 2022 a été reconstruite dans [iso-windows run #50632348883](https://github.com/openbastion/iso-windows/actions/runs/50632348883), depuis le commit source `fe9428b905a49804f601d2907bccf1cbb09658a6`. Le digest courant épinglé par la PR #532 est `ghcr.io/openbastion/iso-windows/windows-server-2022@sha256:b42fada60ab79fd8bef41a4e11f2e1574e9564a82db2f3c6afccd0f66ff75dfb`. Le shadow consomme désormais ces deux images par digest ; le contrôle de provenance vérifie pour chacune le commit source et l'absence de modification ultérieure des fichiers OEM.

La PR #532 a depuis été fusionnée dans `main` (`45b5942fcb0f7ab2f1f6ac86c0b1e56fbe9fdcf4`). Sa validation finale sur `154970ae` est verte pour le workflow historique Windows RDP ([#50645799325](https://github.com/openbastion/openbastion/actions/runs/50645799325)), le runtime shadow ([#50645799321](https://github.com/openbastion/openbastion/actions/runs/50645799321)) et la CI générale ([#50645799372](https://github.com/openbastion/openbastion/actions/runs/50645799372)). Le scénario Kerberos passe ; les assertions de session effective restent actives. Les anciens runs #50380788272 et #50380788306 ne constituent plus l'état de validation courant.

Le workflow shadow déclare `services.windows` via une matrice qui lance en parallèle Windows Server 2019 (`sha256:ebf59482686a0135bd8aca48cefe8ef9fa01985e8f8b692d02098cca6cd6b858`) et Server 2022 (`sha256:b42fada60ab79fd8bef41a4e11f2e1574e9564a82db2f3c6afccd0f66ff75dfb`). Le job de validation vérifie séparément le digest, la version et la provenance OEM des deux images avant leur récupération. Chaque cible utilise `GITHUB_TOKEN`, vérifie KVM, prépare les identifiants/certificats par exécution, transfère le matériel éphémère vers le service et lance `make test-rdp-windows`, puis les suites recording/replay et navigateur. Le workflow historique n'est pas remplacé.

## État actuel audité

| Élément | Emplacement | Responsabilité actuelle |
|---|---|---|
| Préparation du run | `test/integration/testdata/rdp/windows/prepare.sh` | Génère CA/certificat RDP, mots de passe et fichiers propres au run ; prépare aussi le partage `/shared` pour le service natif |
| Image runtime préinstallée | `test/integration/testdata/rdp/windows/runtime-image.ref` | Référence les images OCI exécutables par version + profil clavier (`en-US` / `fr-FR`), digest immuable et commit source OEM |
| Service Windows canonique | `.github/workflows/windows-rdp.yml` → `windows-runtime.services.windows` | Démarre directement l'image runtime, injecte les éléments éphémères, synchronise `/shared`, attend la readiness et exécute les tests |
| Profils d'installation résiduels | `.github/workflows/windows-rdp.yml` → `windows-extended`, `kerberos`, `rdsh` | Conserve temporairement Docker Compose pour la session console et les rôles AD DS / Session Host |
| Canari indépendant | `.github/workflows/windows-rdp-runtime-shadow.yml` | Vérification manuelle/hebdomadaire des images runtime et du parcours RDP de base |

La préparation actuelle produit des données par run. En particulier, `prepare.sh` ne peut pas être supprimé en bloc : son rôle de génération de secrets/certificat et de configuration doit être conservé, même si son mécanisme de transport vers la VM change.

## Isolation des workflows et concurrence

Les deux workflows ont des groupes de concurrence volontairement distincts :

- Workflow canonique `.github/workflows/windows-rdp.yml` : `windows-rdp-${{ github.ref }}`, `cancel-in-progress: true`.
- Workflow shadow `.github/workflows/windows-rdp-runtime-shadow.yml` : `windows-rdp-runtime-shadow-${{ github.ref }}`, `cancel-in-progress: false`.

Cette séparation évite qu'un nouveau run du workflow canonique annule un run canari, ou l'inverse. Les changements de stabilisation des profils encore installés restent cantonnés aux jobs `windows-extended`, `kerberos` et `rdsh` et aux tests concernés.

## Écart de couverture entre shadow et workflow historique

Le canari shadow continue d'exécuter les profils Windows Server 2019 et 2022 en 16 bpp, sans session et clavier en-US. Le workflow canonique a depuis repris ces profils et ajoute Windows Server 2022 en 32 bpp : `prepare.sh` place la profondeur dans `shared/run/color-depth` et `run-setup.ps1` applique la stratégie avant le redémarrage de TermService. Les profils qui restent hors du service sont la session console et les parcours spécialisés Kerberos/RDSH. Le clavier fr-FR est représenté par une image runtime dédiée ; le service réutilise le même transfert de secrets éphémères et les mêmes contrôles de readiness.

**Conséquence :** les preuves historiques #532 validaient le pilote shadow ; la nouvelle validation canonique doit encore confirmer le parcours complet sur le service pour Server 2019/2022 et 32 bpp. Le profil fr-FR a son image publiée et épinglée ; son parcours RDP sur runner reste à valider ; la session console et les rôles Kerberos/RDSH ne seront déplacés qu'après adaptation de leur bootstrap et preuve de parité de leurs assertions.

## Contrat cible du workflow

Le workflow déclarera la VM directement comme service :

```yaml
jobs:
  windows:
    runs-on: ubuntu-24.04
    permissions:
      contents: read
      packages: read
    services:
      windows:
        image: ghcr.io/openbastion/iso-windows/windows-server-${{ matrix.version }}@sha256:<digest>
        env:
          RAM_SIZE: 6G
          CPU_CORES: 4
          DISK_SIZE: 40G
        ports:
          - 8006:8006
          - 3389:3389/tcp
          - 3389:3389/udp
        options: >-
          --device=/dev/kvm
          --device=/dev/net/tun
          --device=/dev/vhost-net
          --cap-add NET_ADMIN
          --stop-timeout 120
```

Les valeurs de ressources et ports ci-dessus sont un exemple de contrat à valider avec les scénarios. Le pilote devra limiter les ports publiés au strict nécessaire. L'image devra être accessible avec le `GITHUB_TOKEN` et le package devra accorder explicitement l'accès Actions au dépôt consommateur.

## Répartition des responsabilités

### Image OCI (dépôt `openbastion/iso-windows`)

- Fournir un entrypoint documenté qui démarre QEMU/KVM.
- Embarquer le disque Windows préinstallé et la configuration système non sensible.
- Copier le disque de base vers un espace inscriptible propre au conteneur/run avant le démarrage.
- Exposer des healthchecks déterministes : processus QEMU actif, état de la VM, puis readiness RDP.
- Ne contenir aucun secret, certificat de test privé ou compte opérateur propre à un run.
- Publier des tags de version informatifs et des digests OCI immuables.
- Fournir SBOM, provenance de build, scan de vulnérabilités et preuve de démarrage sur runner GitHub.

### Workflow / action composite (dépôt `openbastion/openbastion`)

- Garder `services.windows` dans le YAML du job : une action composite ne peut pas créer ce service.
- Vérifier `/dev/kvm`, les permissions effectives, l'espace disque et les ports.
- Attendre une readiness fonctionnelle : certificat TLS/RDP attendu, puis authentification de test et signal de configuration invitée si le scénario le requiert. Un simple `nc -z` est insuffisant.
- Générer les secrets du run avec les mécanismes existants ; les injecter par un canal éphémère documenté, sans les exposer dans les logs.
- Conserver les assertions, variables `RDP_WINDOWS_*`, captures et journaux existants.
- Collecter les journaux du conteneur et de Windows même après échec/annulation, dans la mesure permise par les hooks GitHub Actions.
- Vérifier qu'aucun secret n'est resté dans le canal d'injection ou le partage après le démarrage.

## Séquence de migration

1. **[Terminé] Image 2022** — `iso-windows#4` : image OCI préinstallée publiée et épinglée par digest.
2. **[Terminé] Pilote runtime** — `openbastion#528` : démarrage réel Windows Server 2022 et parcours RDP validés sur runner GitHub.
3. **[Terminé] Service GitHub Actions** — `openbastion#531` : job shadow utilisant `services.windows`, sans modifier le workflow historique.
4. **[Terminé] Promotion des profils de base** — `windows-rdp.yml` exécute Server 2019/2022 comme services natifs pour 16 bpp, sans session, en-US ; la validation PR devient canonique. Le shadow reste manuel/hebdomadaire.
5. **[Terminé pour le lot #532] Stabilisation historique** — le workflow Windows RDP et le scénario Kerberos sont verts sur le run #50645799325 ; poursuivre la parité des variantes Server 2019/2022.
6. **[À faire] Parité** — comparer explicitement certificat, NLA, écran, clavier, commandes, enregistrements, navigateur, clipboard/transferts, journaux et absence de secrets résiduels.
7. **[En cours] Extensions** — image runtime fr-FR publiée et smoke-test KVM réussi ; valider le parcours RDP dans la matrice de service. Concevoir ensuite le cycle de démarrage conservant une session console, puis les images/bootstrap des rôles Kerberos/RDSH. Migrer chaque profil seulement après une validation réelle sur runner GitHub.
8. **[À faire] Généralisation** — déplacer progressivement les scénarios vers le nouveau chemin canonique, sans retirer d'assertions avant preuve de parité.

## Critères d'acceptation du pilote

- [ ] Le service GHCR est récupéré par digest avec le `GITHUB_TOKEN`, sans PAT.
- [ ] Le conteneur utilise réellement KVM sur le runner GitHub.
- [ ] Le disque de base n'est pas modifié ; chaque run dispose d'une copie inscriptible isolée.
- [ ] La VM atteint un état Windows prêt, pas seulement un port TCP ouvert.
- [ ] Le certificat RDP présenté correspond à l'empreinte connue avant connexion.
- [ ] NLA et les contrôles d'authentification existants restent actifs.
- [ ] Les tests existants passent sans réduction de couverture.
- [ ] Les journaux sont disponibles en cas d'échec.
- [ ] Aucun secret de run n'est inclus dans l'image, les logs ou un stockage partagé résiduel.
- [ ] La durée et l'espace disque sont mesurés et acceptables.

## État des workflows au moment de la révision

| Workflow | Exécution | État observé |
|---|---|---|
| Windows RDP historique | [#50645799325](https://github.com/openbastion/openbastion/actions/runs/50645799325) sur `154970ae` | Réussi |
| Windows RDP runtime shadow (Server 2022) | [#50645799321](https://github.com/openbastion/openbastion/actions/runs/50645799321) sur `154970ae` | Réussi |
| Windows RDP runtime shadow (Server 2019 + 2022) | [#50669404609](https://github.com/openbastion/openbastion/actions/runs/50669404609) sur `7741f68d` | En cours |
| CI générale | [#50645799372](https://github.com/openbastion/openbastion/actions/runs/50645799372) sur `154970ae` | Réussi |

Ces états sont un instantané au moment de la mise à jour documentaire. Le run #50669404609 est en cours : ne pas le transformer en preuve de succès ou d'échec définitif avant sa conclusion.

## Hors périmètre de cette préparation

- Aucune migration immédiate des workflows.
- Aucune suppression de `prepare.sh`, `image.sh` ou Docker Compose avant parité.
- Aucune prétention que les packages GHCR actuels sont déjà des images exécutables de service.
- Aucun changement des tests RDP ni de leurs assertions.
