# Migration CI Windows vers les images GHCR préinstallées

Ce document retrace la migration vers des VM Windows préinstallées déclarées comme services GitHub Actions. **État au 22 décembre 2026 : migration terminée pour les profils génériques, Kerberos et RDSH/licensing.** Le workflow canonique `.github/workflows/windows-rdp.yml` utilise les images OCI préinstallées épinglées par digest ; les bootstraps historiques Kerberos et RDSH ont été retirés par les PR #588 et #586. La PR `iso-windows#8` a livré l'image RDSH ; la PR OpenBastion #589 a supprimé le workflow pilote redondant. Le workflow `windows-rdp-runtime-shadow.yml` reste un canari manuel/hebdomadaire indépendant et n'est pas un chemin de validation PR concurrent.

## Bascule canonique et migration des rôles — 22 décembre 2026

La branche `ci/windows-vm-lifecycle` promeut le contrat déjà validé du shadow dans le workflow canonique :

- `windows-runtime` déclare nativement `jobs.<job>.services.windows` pour Server 2019 et 2022, les variantes clavier en-US/fr-FR, les profondeurs 16/32 bpp et la session console Server 2022, avec les digests immuables de `runtime-image.ref` et les permissions `packages: read` / `GITHUB_TOKEN`.
- Le job conserve la préparation par run, le transfert et la synchronisation du partage, la capture réseau, les tests RDP, recording/replay, les parcours navigateur, les tests extended mouse, les clients de référence FreeRDP/gopher-rdp, le logoff final, le nettoyage des secrets et les diagnostics.
- Le job historique `windows-extended` est supprimé : la session console est créée au démarrage du service avec un secret propre au run, une ouverture automatique unique, puis suppression du mot de passe Winlogon avant readiness. Le parcours console a été validé sur runner dans la PR #569. Le profil fr-FR conserve son image dédiée issue du même bootstrap OEM.
- Le rôle Kerberos utilise `kerberos-runtime` avec image AD DS dédiée publiée par digest ; la PR #588 retire le job de bootstrap historique après validation d'interopérabilité et de parité sur runner.
- Le workflow `windows-rdp-runtime-shadow.yml` devient un canari manuel/hebdomadaire ; il ne duplique plus les validations PR du workflow canonique.

- Le rôle RDSH/licensing utilise `rdsh-runtime` et l'image publiée par `iso-windows#8` ; la PR #586 retire le bootstrap Docker Compose spécialisé après validation du service Session Host/Licensing.
- La PR #589 retire le workflow manuel `windows-rdp-runtime-pilot.yml`, devenu redondant avec le workflow canonique.
- Le workflow Shadow reste actif comme canari indépendant manuel/hebdomadaire ; il n'est pas supprimé et ne remplace pas la matrice canonique.

## Clôture — 22 décembre 2026

- `iso-windows#8` : image Windows Server 2022 RDSH publiée, rôles Session Host/Licensing préinstallés, smoke test KVM réussi (digest `sha256:fad1418451bc39c62669f4c27e6ebe729b04dff129f9d7bb1f65f1398cb546d2`).
- `openbastion#586` : migration RDSH vers `rdsh-runtime`, pin par digest et validation de provenance ; bootstrap historique retiré.
- `openbastion#588` : retrait du job Kerberos legacy ; `kerberos-runtime` reste le chemin canonique.
- `openbastion#589` : retrait du workflow pilote redondant ; le workflow Shadow reste intact comme canari manuel/hebdomadaire.

La migration des profils Windows est terminée. Ne pas supprimer `windows-rdp-runtime-shadow.yml` : il conserve une fonction de canari indépendant.

## État de réalisation — preuves historiques et clôture

| Étape | Preuve | État |
|---|---|---|
| Image OCI Windows Server 2022 préinstallée | `openbastion/iso-windows#4` fusionnée ; image publiée par digest | Terminée |
| Images OCI Windows Server 2019/2022 (en-US, fr-FR, Kerberos) | Runs [#50834861786](https://github.com/openbastion/iso-windows/actions/runs/50834861786), [#50834870142](https://github.com/openbastion/iso-windows/actions/runs/50834870142), [#50834876891](https://github.com/openbastion/iso-windows/actions/runs/50834876891), [#50834883031](https://github.com/openbastion/iso-windows/actions/runs/50834883031) ; source `fb1f6db9a56d2d71575902f6d50ce7f30ddb1598` | Quatre builds et smoke tests KVM réussis ; digests immuables actuels consignés dans `runtime-image.ref` |
| Shadow runtime Server 2019 + 2022 | PR #526, commit `cc9fb708`; deux jobs matrix et validation de provenance ; CI générale #50680704170, Windows RDP #50680704251 et runtime shadow #50680704152 | Réussie |
| Pilote runtime sur runner GitHub | `openbastion#528` fusionnée ; démarrage Windows/RDP validé | Terminée |
| Déclaration native `jobs.<job>.services.windows` | `openbastion#531` fusionnée ; workflow shadow actif | Terminée |
| Première exécution shadow | Run [#50108479752](https://github.com/openbastion/openbastion/actions/runs/50108479752) | Réussie |
| Deuxième exécution shadow initiale | Run [#50114261686](https://github.com/openbastion/openbastion/actions/runs/50114261686) | Réussie |
| Shadow étendu : recording/replay et navigateur | Runs [#50369182756](https://github.com/openbastion/openbastion/actions/runs/50369182756) et [#50369182712](https://github.com/openbastion/openbastion/actions/runs/50369182712) | Réussis |
| Validation après stabilisation Windows et fusion de la PR #532 | [Windows RDP #50645799325](https://github.com/openbastion/openbastion/actions/runs/50645799325), [runtime shadow #50645799321](https://github.com/openbastion/openbastion/actions/runs/50645799321), [CI générale #50645799372](https://github.com/openbastion/openbastion/actions/runs/50645799372), commit `154970ae` | Réussie |
| Profils spécialisés Kerberos et RDSH migrés | OpenBastion PR #588 et #586 ; iso-windows PR #8 ; run Windows RDP #50991910308 | Terminée |
| Retrait du workflow pilote historique | OpenBastion PR #589 ; `windows-rdp-runtime-shadow.yml` conservé | Terminé |
| Canari indépendant Shadow | Workflow manuel/hebdomadaire Server 2019/2022, recording/replay et navigateur | Conservé volontairement |

Les deux exécutions initiales [#50108479752](https://github.com/openbastion/openbastion/actions/runs/50108479752) et [#50114261686](https://github.com/openbastion/openbastion/actions/runs/50114261686) ont validé le pilote. Le lot shadow étendu a ensuite réussi sur deux exécutions indépendantes : [#50369182756](https://github.com/openbastion/openbastion/actions/runs/50369182756) (dispatch manuel) et [#50369182712](https://github.com/openbastion/openbastion/actions/runs/50369182712) (événement PR). Le run manuel valide la provenance de l'image, le logoff, l'enregistrement/rejeu RDP avec PostgreSQL, le resize navigateur, le clipboard, l'operator paste, le graphics pipeline, le screen choice, ainsi que le nettoyage des secrets et la collecte des diagnostics. Cela confirme ce périmètre shadow, mais pas la parité de toute la matrice historique.

L'image Windows Server 2022 de ce lot est épinglée par digest `ghcr.io/openbastion/iso-windows/windows-server-2022@sha256:cca61aab7e435ddb6dc72d4701e18dfc42db88af705deb48f41340e86ac4b9d1`, construite depuis le commit source `0bca5900f6ea4b7260c6c12308248c453c010410` dans [iso-windows run #50364065352](https://github.com/openbastion/iso-windows/actions/runs/50364065352). L'image Windows Server 2019 a ensuite été reconstruite depuis le commit OpenBastion `45b5942fcb0f7ab2f1f6ac86c0b1e56fbe9fdcf4` dans [iso-windows run #50656490752](https://github.com/openbastion/iso-windows/actions/runs/50656490752). Le digest publié est `ghcr.io/openbastion/iso-windows/windows-server-2019@sha256:ebf59482686a0135bd8aca48cefe8ef9fa01985e8f8b692d02098cca6cd6b858` (tag `2019-45b5942fcb0f-service`).

Après les corrections de bootstrap et l'attente de la stratégie de groupe machine, l'image Server 2022 a été reconstruite dans [iso-windows run #50632348883](https://github.com/openbastion/iso-windows/actions/runs/50632348883), depuis le commit source `fe9428b905a49804f601d2907bccf1cbb09658a6`. Le digest courant épinglé par la PR #532 est `ghcr.io/openbastion/iso-windows/windows-server-2022@sha256:b42fada60ab79fd8bef41a4e11f2e1574e9564a82db2f3c6afccd0f66ff75dfb`. Le shadow consomme désormais ces deux images par digest ; le contrôle de provenance vérifie pour chacune le commit source et l'absence de modification ultérieure des fichiers OEM.

La PR #532 a depuis été fusionnée dans `main` (`45b5942fcb0f7ab2f1f6ac86c0b1e56fbe9fdcf4`). Sa validation finale sur `154970ae` est verte pour le workflow historique Windows RDP ([#50645799325](https://github.com/openbastion/openbastion/actions/runs/50645799325)), le runtime shadow ([#50645799321](https://github.com/openbastion/openbastion/actions/runs/50645799321)) et la CI générale ([#50645799372](https://github.com/openbastion/openbastion/actions/runs/50645799372)). Le scénario Kerberos passe ; les assertions de session effective restent actives. Les anciens runs #50380788272 et #50380788306 ne constituent plus l'état de validation courant.

Le workflow shadow déclare `services.windows` via une matrice qui lance en parallèle Windows Server 2019 (`sha256:ebf59482686a0135bd8aca48cefe8ef9fa01985e8f8b692d02098cca6cd6b858`) et Server 2022 (`sha256:b42fada60ab79fd8bef41a4e11f2e1574e9564a82db2f3c6afccd0f66ff75dfb`) dans la version historique de cette étape ; les digests actuels sont ceux des images reconstruites et consignées dans `runtime-image.ref`. Le job de validation vérifie séparément le digest, la version et la provenance OEM des deux images avant leur récupération. Chaque cible utilise `GITHUB_TOKEN`, vérifie KVM, prépare les identifiants/certificats par exécution, transfère le matériel éphémère vers le service et lance `make test-rdp-windows`, puis les suites recording/replay et navigateur. Le workflow Shadow reste un canari indépendant ; le workflow canonique a depuis remplacé les chemins spécialisés historiques.

## État actuel audité

| Élément | Emplacement | Responsabilité actuelle |
|---|---|---|
| Préparation du run | `test/integration/testdata/rdp/windows/prepare.sh` | Génère CA/certificat RDP, mots de passe et fichiers propres au run ; prépare aussi le partage `/shared` pour le service natif |
| Image runtime préinstallée | `test/integration/testdata/rdp/windows/runtime-image.ref` | Référence les images OCI exécutables par version + profil (`en-US`, `fr-FR`, `kerberos`), digest immuable et commit source OEM |
| Service Windows canonique | `.github/workflows/windows-rdp.yml` → `windows-runtime.services.windows` | Démarre directement l'image runtime, injecte les éléments éphémères, synchronise `/shared`, attend la readiness et exécute les tests |
| Profil Kerberos | `.github/workflows/windows-rdp.yml` → `kerberos-runtime` | Image AD DS épinglée par digest ; provenance vérifiée ; secret `krbop` propre au run ; job legacy retiré par PR #588. |
| Profil RDSH | `.github/workflows/windows-rdp.yml` → `rdsh-runtime` | Image Server 2022 avec Session Host/Licensing préinstallés ; digest et provenance vérifiés ; bootstrap historique retiré par PR #586. |
| Canari indépendant | `.github/workflows/windows-rdp-runtime-shadow.yml` | Vérification manuelle/hebdomadaire des images runtime et du parcours RDP de base |

La préparation actuelle produit des données par run. En particulier, `prepare.sh` ne peut pas être supprimé en bloc : son rôle de génération de secrets/certificat et de configuration doit être conservé, même si son mécanisme de transport vers la VM change.

## Isolation des workflows et concurrence

Les deux workflows ont des groupes de concurrence volontairement distincts :

- Workflow canonique `.github/workflows/windows-rdp.yml` : `windows-rdp-${{ github.ref }}`, `cancel-in-progress: true`.
- Workflow shadow `.github/workflows/windows-rdp-runtime-shadow.yml` : `windows-rdp-runtime-shadow-${{ github.ref }}`, `cancel-in-progress: false`.

Cette séparation évite qu'un nouveau run du workflow canonique annule un run canari, ou l'inverse. Les profils spécialisés sont désormais exécutés par `kerberos-runtime` et `rdsh-runtime` ; aucun job de bootstrap spécialisé legacy n'est conservé.

## Mesure à la demande : l'écran noir après une fermeture trop tôt (ADR-0233)

Lancé à la main avec l'entrée `early_close_cycles`, le workflow canonique ne joue que le job `early-close` : quatre invités Windows Server 2022 ouvrent, ferment et rouvrent la session pendant une heure au plus. `EARLY-CLOSE`, dans le journal, donne le nombre d'écrans noirs par façon de fermer. Seules les façons que le proxy garantit font échouer le job ; les coupures brutes servent de témoin.

Un autre lancement sur la même branche annule la mesure en cours.

## Écart de couverture entre le canari Shadow et le workflow canonique

Le canari Shadow exécute volontairement un sous-ensemble stable : Server 2019 et 2022 en 16 bpp, sans session, clavier en-US, avec recording/replay PostgreSQL et parcours navigateur. Le workflow canonique couvre en plus les variantes 32 bpp, fr-FR, console, Kerberos et RDSH/licensing. `prepare.sh` reste nécessaire pour générer les secrets/certificats propres au run ; il ne constitue pas un bootstrap d'installation Windows.

**Conséquence :** le workflow canonique est l'autorité de validation fonctionnelle complète. Shadow est un canari indépendant à couverture volontairement réduite, utile pour vérifier périodiquement que les images et le chemin service restent opérationnels sans dépendre d'un changement de code ou d'une PR.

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
6. **[Terminé] Parité** — profils génériques, variantes de session/clavier/profondeur, Kerberos et RDSH validés dans les workflows runtime ; assertions et contrôles de secrets conservés.
7. **[Terminé] Session console** — profil migré vers le service par AutoAdminLogon éphémère, suppression du secret Winlogon et cleanup qui préserve la session ; parcours validé et PR #569 fusionnée.
8. **[Terminé] Kerberos** — image Server 2022 AD DS publiée par digest ; `kerberos-runtime` validé sur runner avec secret `krbop` par run ; job bootstrap historique retiré par PR #588.
9. **[Terminé] RDSH/licensing** — image Session Host/Licensing publiée par `iso-windows#8`, smoke test KVM réussi, job `rdsh-runtime` validé et bootstrap historique retiré par PR #586.
10. **[Terminé] Généralisation** — anciens chemins spécialisés retirés après preuve de parité (PR #586 et #588) ; workflow pilote retiré par PR #589 ; canari Shadow conservé.

## Critères d'acceptation du pilote (PR #569)

- [x] Le service GHCR est récupéré par digest avec le `GITHUB_TOKEN`, sans PAT.
- [x] Le conteneur utilise réellement KVM sur le runner GitHub.
- [x] Le disque de base reste immuable ; chaque run dispose d'un espace inscriptible isolé.
- [x] La VM atteint une readiness Windows fonctionnelle, pas seulement un port TCP ouvert.
- [x] Le certificat RDP présenté correspond à l'empreinte connue avant connexion.
- [x] NLA et les contrôles d'authentification existants restent actifs.
- [x] Les tests RDP, recording/replay et navigateur passent sans réduction de couverture.
- [x] Les journaux et diagnostics sont disponibles en cas d'échec.
- [x] Aucun secret de run ne reste dans l'image, les logs ou le partage invité après consommation.
- [ ] Continuer à mesurer la durée et l'espace disque sur les exécutions planifiées.

## État des workflows au moment de la révision

| Workflow | Exécution | État observé |
|---|---|---|
| Windows RDP canonique — PR #569 | [#50797289354](https://github.com/openbastion/openbastion/actions/runs/50797289354) sur le head de PR #569 | Réussi ; 8 jobs terminés |
| CI générale — PR #569 | [#50797289389](https://github.com/openbastion/openbastion/actions/runs/50797289389) sur le head de PR #569 | Réussie |
| Windows RDP historique — snapshot PR #532 | [#50645799325](https://github.com/openbastion/openbastion/actions/runs/50645799325) sur `154970ae` | Réussi |
| Windows RDP runtime shadow (Server 2022) | [#50645799321](https://github.com/openbastion/openbastion/actions/runs/50645799321) sur `154970ae` | Réussi |
| CI générale | [#50645799372](https://github.com/openbastion/openbastion/actions/runs/50645799372) sur `154970ae` | Réussi |

Les lignes précédentes conservent les preuves historiques de stabilisation ; les preuves de migration finale des rôles spécialisés sont récapitulées dans la section « Clôture — 22 décembre 2026 ».

## Garde-fous permanents

- Conserver `prepare.sh` tant qu’il génère les identifiants/certificats propres au run ; auditer séparément les anciens helpers et fixtures Compose avant toute suppression.
- Ne supprimer aucune assertion RDP/Kerberos/RDSH pour faciliter la migration.
- Ne jamais intégrer un secret opérateur, Kerberos, certificat ou jeton dans une image OCI.
- Ne pas réintroduire de bootstrap Windows spécialisé dans les jobs canoniques ; toute évolution doit conserver les contrôles de provenance, de readiness et de consommation des secrets.


## Audit final des chemins de construction et des secrets runtime — 22 décembre 2026

- Le workflow canonique ne conserve plus de job d'installation Windows legacy : les profils génériques, Kerberos et RDSH démarrent comme services depuis des images préinstallées. Le workflow pilote a été supprimé par #589 ; le Shadow reste le canari manuel/hebdomadaire.
- `prepare.sh` reste nécessaire : `iso-windows/.github/workflows/build.yml` l'appelle en mode `WINDOWS_IMAGE=base` pour construire les images, avec `compose.env`, les fichiers Compose (générique/Kerberos/RDSH) et `image.sh pack`. Ces fichiers ne sont donc pas des résidus supprimables sans modifier d'abord le contrat de build.
- Les jobs runtime appellent `prepare.sh` avec `WINDOWS_IMAGE=clone`. Dans ce mode, Docker Compose n'est pas utilisé ; le mot de passe opérateur est transmis dans `/shared/run`. Le script OEM `prepare.sh` reste inchangé pour préserver la provenance des images ; les workflows runtime suppriment immédiatement `compose.env` après l'appel au script et avant le transfert du partage. Un test d'intégration vérifie cette suppression pour les workflows canonique et Shadow. Le mode `base` continue à produire `compose.env` pour le constructeur `iso-windows`.
- Ne pas supprimer `prepare.sh`, `image.sh`, `docker-compose.yml`, `docker-compose.kerberos.yml` ou `docker-compose.rdsh.yml` isolément : ils restent dans la chaîne de construction des images. Leur retrait nécessiterait une migration distincte du workflow `iso-windows` et une nouvelle preuve de provenance.

### Procédure de rollback opérationnelle

1. Restaurer depuis l'historique le digest GHCR et le commit source OEM du dernier profil validé ; modifier ensemble le pin du workflow et la ligne correspondante de `runtime-image.ref`.
2. Garder le contrôle de provenance avant pull, les smoke tests KVM de construction et les tests d'interopérabilité du workflow canonique.
3. Pour une régression de code, faire un revert Git explicite ; ne pas réactiver les bootstraps Kerberos/RDSH retirés ni le workflow pilote.
4. Rejouer le profil affecté puis le Shadow indépendant. Garder les tests en échec, les diagnostics et les contrôles de suppression des secrets : aucune assertion ne doit être désactivée pour obtenir un résultat vert.

## Diagnostic du scénario vidéo 32 bpp — 22 décembre 2026

Le job Server 2022 32 bpp de la tentative 2 du workflow Windows RDP (`#51000268567`, job `157513597445`) a échoué dans `TestRDPWindows_Measure/whole-frames` : la mesure client n'a observé aucune frame vidéo pendant sa fenêtre fixe de 12 secondes. Les artefacts invités montrent pourtant que `rdp-video.ps1` a bien exécuté la scène et enregistré 204 frames ; le scénario en images partielles a ensuite capturé 138 frames. La readiness Windows, l'authentification CredSSP attendue, le resize et le clipboard ont été exercés : cet artefact ne démontre pas une panne de démarrage de l'image ni une régression d'authentification.

La cause retenue est une course de synchronisation : le démarrage à froid de PowerShell/WinForms peut retarder l'affichage de la fenêtre au-delà du délai fixe utilisé par la mesure. Le correctif `d1d9b82c` attend désormais une nouvelle ligne `played: N frame(s)` dans le statut invité avant de terminer la mesure. Il conserve le seuil d'au moins 50 frames et borne l'attente à 60 secondes ; il ne modifie aucun fichier OEM embarqué et ne nécessite donc pas de reconstruire les images. Le helper est couvert par un test unitaire exécuté dix fois localement. La validation sur runner du correctif reste requise dans la PR qui le porte.

## Lot Kerberos — clôturé le 22 décembre 2026

La session console est validée par la PR #569. Le travail se poursuit sur `ci/windows-kerberos-runtime` (OpenBastion) et `ci/windows-kerberos-runtime-image` (`iso-windows`). Le périmètre est volontairement limité au contrôleur de domaine Server 2022 en-US :

- La construction de l'image promeut AD DS et crée le domaine `openbastion.test`, configure le SPN `TERMSRV` et refuse le NTLM entrant. Le build attend la fin de la stratégie machine avant d'empaqueter le disque.
- Aucun mot de passe du compte `krbop` n'est intégré à l'image. Le job clone génère un secret par run, le place dans `/shared/run/kerberos-password`, puis `run-setup.ps1` crée/réinitialise le compte et consomme le secret avant `rdp-ready.txt`.
- Le KDC TCP/88 est publié au job. Les assertions existantes restent intactes : authentification Kerberos, session interactive via le proxy, refus NTLM, échec explicite si le KDC est inaccessible et refus d'un mot de passe erroné.
- Les modifications du bootstrap commun (`prepare.sh`, `rdp-setup.ps1`, `run-setup.ps1`) invalident aussi les trois images génériques actuelles : Server 2019 en-US, Server 2022 en-US et Server 2022 fr-FR doivent être reconstruites et repinnées avec l'image Kerberos.

État final : le job `kerberos-runtime` a été exécuté sur runner GitHub avec les assertions d'interopérabilité Kerberos, le contrôle du KDC, le refus NTLM et la consommation du secret par run. La preuve de validation conjointe avec les profils génériques et RDSH figure dans le run Windows RDP #50991910308. La PR #588 a ensuite retiré le job de bootstrap historique. RDSH/licensing a été migré séparément par `iso-windows#8` et OpenBastion#586.


### Reconstruction des images après correction PowerShell (21 décembre 2026)

Les quatre images runtime ont été reconstruites depuis le commit OpenBastion `fb1f6db9a56d2d71575902f6d50ce7f30ddb1598`, après correction des guillemets typographiques dans `run-setup.ps1`. Les quatre workflows iso-windows ont confirmé explicitement ce commit comme source et terminé avec succès, y compris les smoke tests KVM. Digests repinnés : Server 2019 en-US `sha256:81944644610bf50fbf1b4160651dd699c4ac76dc2814508d86435ddd9714bc56` ([#50834861786](https://github.com/openbastion/iso-windows/actions/runs/50834861786)) ; Server 2022 en-US `sha256:8826468a6a99bf9b7f34d34e45ba352c65efd7e55c3588428c4aca2660a60b22` ([#50834870142](https://github.com/openbastion/iso-windows/actions/runs/50834870142)) ; Server 2022 fr-FR `sha256:694b979455d7f878a9d10e7de8df7f4b1974af6d5a41fe41f3eea5bfe0f7286e` ([#50834876891](https://github.com/openbastion/iso-windows/actions/runs/50834876891)) ; Server 2022 Kerberos `sha256:f06db42d6782ff008db0d374e8a36f88900c23726f3ff4bbcb6f216dbf7e4585` ([#50834883031](https://github.com/openbastion/iso-windows/actions/runs/50834883031)). Ces digests remplacent les références précédentes dans les workflows canonique et shadow ainsi que dans `runtime-image.ref`.


### Rebuild après correction du bootstrap Kerberos — 21 décembre 2026

Le validateur de provenance de la PR #571 a correctement bloqué les images construites depuis `fb1f6db9` après la modification de `run-setup.ps1` dans `c2f83b86e13f83c6b3cb992d008a01b2bcdd3fd1`. Les quatre images ont donc été reconstruites depuis ce commit, publiées et validées par smoke tests KVM : Server 2019 en-US [#50862031691](https://github.com/openbastion/iso-windows/actions/runs/50862031691), Server 2022 en-US [#50862038910](https://github.com/openbastion/iso-windows/actions/runs/50862038910), Server 2022 fr-FR [#50862046356](https://github.com/openbastion/iso-windows/actions/runs/50862046356) et Server 2022 Kerberos [#50862054352](https://github.com/openbastion/iso-windows/actions/runs/50862054352). Les nouveaux digests et le commit source sont consignés dans `runtime-image.ref`; les workflows canonique/shadow et le pin de base Server 2022 ont été repointés vers ces manifestes. Le profil Kerberos confirme également le démarrage AD DS et l'écoute KDC TCP/88.


### Reconstruction ciblée de l’image Kerberos après correction du compte de test — 21 décembre 2026

La correction de `kerberos-clone-setup.ps1` livrée dans OpenBastion `f45193e9a7b2ec27232395f232c2d715e1d83cb6` impose de reconstruire le profil Kerberos (les trois profils génériques ne sont pas affectés). Le premier build a été annulé après constat du manque d’espace sur le runner. Le workflow `iso-windows` a ensuite été corrigé dans la PR #7 (nettoyage disque préalable, précontrôle de capacité et timeouts bornés du smoke test), puis le run [#50907282805](https://github.com/openbastion/iso-windows/actions/runs/50907282805) a terminé avec succès : installation Windows, empaquetage, build, smoke test KVM et publication GHCR. Nouveau digest Kerberos : `sha256:83714658893a1afdc2ed9e2ee7fbb81cce0c4e89243608f1fcbdb7adf71a9748`.
