# Migration CI Windows vers les images GHCR préinstallées

Ce document suit la migration vers une VM Windows déclarée comme service GitHub Actions. Il complète ADR-0217. La PR #569 a été fusionnée dans `main` le 21 décembre 2026 (`d41ed2bff3165f53aad1fbf9398115eddce96724`) après succès de la CI générale [#50797289389](https://github.com/openbastion/openbastion/actions/runs/50797289389) et du workflow Windows RDP [#50797289354](https://github.com/openbastion/openbastion/actions/runs/50797289354). Le workflow canonique couvre désormais sur services natifs Server 2019/2022, 16/32 bpp, en-US/fr-FR et la session console Server 2022 ; le parcours console est validé. Les images runtime utilisées par cette PR ont été reconstruites depuis le commit OpenBastion `cc8d38874fb44ae20c60f63437d71b15a8f00899` dans les runs [#50789249404](https://github.com/openbastion/iso-windows/actions/runs/50789249404), [#50789254669](https://github.com/openbastion/iso-windows/actions/runs/50789254669) et [#50789260774](https://github.com/openbastion/iso-windows/actions/runs/50789260774) ; leurs digests sont consignés dans `runtime-image.ref`. Le nettoyage post-isolation préserve la session Console et ne ferme que les sessions RDP de sonde. Le lot suivant migre Kerberos vers une image de contrôleur de domaine préinstallée ; RDSH/licensing reste le dernier rôle spécialisé sur le bootstrap historique.

## Bascule canonique progressive — 21 décembre 2026

La branche `ci/windows-vm-lifecycle` promeut le contrat déjà validé du shadow dans le workflow canonique :

- `windows-runtime` déclare nativement `jobs.<job>.services.windows` pour Server 2019 et 2022, les variantes clavier en-US/fr-FR, les profondeurs 16/32 bpp et la session console Server 2022, avec les digests immuables de `runtime-image.ref` et les permissions `packages: read` / `GITHUB_TOKEN`.
- Le job conserve la préparation par run, le transfert et la synchronisation du partage, la capture réseau, les tests RDP, recording/replay, les parcours navigateur, les tests extended mouse, les clients de référence FreeRDP/gopher-rdp, le logoff final, le nettoyage des secrets et les diagnostics.
- Le job historique `windows-extended` est supprimé : la session console est désormais créée au démarrage du service avec un secret propre au run, une ouverture automatique unique, puis suppression du mot de passe Winlogon avant readiness. Le profil fr-FR conserve son image dédiée issue du même bootstrap OEM. Les jobs Kerberos et RDSH restent sur le bootstrap historique, car leurs rôles AD DS / Session Host sont configurés pendant l’installation et ne sont pas encore pris en charge par le bootstrap runtime.
- Le workflow `windows-rdp-runtime-shadow.yml` devient un canari manuel/hebdomadaire ; il ne duplique plus les validations PR du workflow canonique.

Cette étape ne prétend donc pas à la parité complète. La suppression des chemins historiques est bloquée jusqu’à la publication et à la validation d’images runtime adaptées aux profils étendus et aux rôles Kerberos/RDSH, puis à la preuve de parité de leurs assertions.

## État de réalisation

| Étape | Preuve | État |
|---|---|---|
| Image OCI Windows Server 2022 préinstallée | `openbastion/iso-windows#4` fusionnée ; image publiée par digest | Terminée |
| Image OCI Windows Server 2019 préinstallée | [iso-windows run #50789249404](https://github.com/openbastion/iso-windows/actions/runs/50789249404), digest `sha256:9e1c950876cfc27b97940bc82a30beaaa894938edca859d4190169fe0216e17b` | Reconstruite avec le bootstrap console ; validation RDP en cours |
| Image OCI Windows Server 2022 en-US | [iso-windows run #50789254669](https://github.com/openbastion/iso-windows/actions/runs/50789254669), digest `sha256:14dae1c3627f058700cddbb26e0089bd0ba9b900ec5f10c25228c2940ac82978` | Reconstruite avec le bootstrap console ; validation RDP en cours |
| Image OCI Windows Server 2022 fr-FR | [iso-windows run #50789260774](https://github.com/openbastion/iso-windows/actions/runs/50789260774), digest `sha256:450f59272c172cf939cb9a84dca1fc8ced0fe590edcd9da35adb803e711f89cc` | Reconstruite avec le bootstrap console ; validation RDP en cours |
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

Le workflow shadow déclare `services.windows` via une matrice qui lance en parallèle Windows Server 2019 (`sha256:ebf59482686a0135bd8aca48cefe8ef9fa01985e8f8b692d02098cca6cd6b858`) et Server 2022 (`sha256:b42fada60ab79fd8bef41a4e11f2e1574e9564a82db2f3c6afccd0f66ff75dfb`) dans la version historique de cette étape ; les digests actuels sont ceux des images reconstruites et consignées dans `runtime-image.ref`. Le job de validation vérifie séparément le digest, la version et la provenance OEM des deux images avant leur récupération. Chaque cible utilise `GITHUB_TOKEN`, vérifie KVM, prépare les identifiants/certificats par exécution, transfère le matériel éphémère vers le service et lance `make test-rdp-windows`, puis les suites recording/replay et navigateur. Le workflow historique n'est pas remplacé.

## État actuel audité

| Élément | Emplacement | Responsabilité actuelle |
|---|---|---|
| Préparation du run | `test/integration/testdata/rdp/windows/prepare.sh` | Génère CA/certificat RDP, mots de passe et fichiers propres au run ; prépare aussi le partage `/shared` pour le service natif |
| Image runtime préinstallée | `test/integration/testdata/rdp/windows/runtime-image.ref` | Référence les images OCI exécutables par version + profil clavier (`en-US` / `fr-FR`), digest immuable et commit source OEM |
| Service Windows canonique | `.github/workflows/windows-rdp.yml` → `windows-runtime.services.windows` | Démarre directement l'image runtime, injecte les éléments éphémères, synchronise `/shared`, attend la readiness et exécute les tests |
| Profil Kerberos | `.github/workflows/windows-rdp.yml` → `kerberos-runtime` (en préparation) et `kerberos` (legacy) | Le nouveau bootstrap prépare l'image AD DS sans compte secret ; le job service attend la publication du digest avant activation. Le job legacy reste la référence de parité. |
| Profil RDSH | `.github/workflows/windows-rdp.yml` → `rdsh` | Conserve Docker Compose et le bootstrap historique jusqu'au lot suivant. |
| Canari indépendant | `.github/workflows/windows-rdp-runtime-shadow.yml` | Vérification manuelle/hebdomadaire des images runtime et du parcours RDP de base |

La préparation actuelle produit des données par run. En particulier, `prepare.sh` ne peut pas être supprimé en bloc : son rôle de génération de secrets/certificat et de configuration doit être conservé, même si son mécanisme de transport vers la VM change.

## Isolation des workflows et concurrence

Les deux workflows ont des groupes de concurrence volontairement distincts :

- Workflow canonique `.github/workflows/windows-rdp.yml` : `windows-rdp-${{ github.ref }}`, `cancel-in-progress: true`.
- Workflow shadow `.github/workflows/windows-rdp-runtime-shadow.yml` : `windows-rdp-runtime-shadow-${{ github.ref }}`, `cancel-in-progress: false`.

Cette séparation évite qu'un nouveau run du workflow canonique annule un run canari, ou l'inverse. Les changements de stabilisation des profils encore installés restent cantonnés aux jobs `kerberos` et `rdsh` et aux tests concernés.

## Écart de couverture entre shadow et workflow historique

Le canari shadow continue d'exécuter les profils Windows Server 2019 et 2022 en 16 bpp, sans session et clavier en-US. Le workflow canonique ajoute Windows Server 2022 en 32 bpp, le clavier fr-FR et la session console. `prepare.sh` place la profondeur et le profil de session dans `shared/run`; `run-setup.ps1` crée la session console avec le secret éphémère du run, puis retire ce secret de Winlogon avant readiness. Seuls les parcours spécialisés Kerberos/RDSH restent hors du service.

**Conséquence :** les preuves historiques #532 validaient le pilote shadow ; la validation canonique couvre désormais Server 2019/2022, 32 bpp, fr-FR et la session console. La session console reste soumise à une preuve réelle sur runner après rebuild des images avec le nouveau `run-setup.ps1`. Les rôles Kerberos/RDSH ne seront déplacés qu'après adaptation de leur bootstrap et preuve de parité de leurs assertions.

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
7. **[Terminé] Session console** — profil migré vers le service par AutoAdminLogon éphémère, suppression du secret Winlogon et cleanup qui préserve la session ; parcours validé et PR #569 fusionnée.
8. **[En cours] Kerberos** — préparer une image Server 2022 avec AD DS promu pendant le build, aucun mot de passe de compte intégré, et injection d'un secret `krbop` par run. Reconstruire aussi les trois images génériques dont le bootstrap commun a changé, puis valider la parité sur runner.
9. **[À faire] RDSH/licensing** — préparer l'image Session Host/serveur de licences et migrer ses assertions après le lot Kerberos.
10. **[À faire] Généralisation** — retirer les anciens chemins uniquement après preuve de parité complète.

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
| Windows RDP canonique — PR #569 | [#50797289354](https://github.com/openbastion/openbastion/actions/runs/50797289354) sur le head de PR #569 | Réussi ; 8 jobs terminés |
| CI générale — PR #569 | [#50797289389](https://github.com/openbastion/openbastion/actions/runs/50797289389) sur le head de PR #569 | Réussie |
| Windows RDP historique — snapshot PR #532 | [#50645799325](https://github.com/openbastion/openbastion/actions/runs/50645799325) sur `154970ae` | Réussi |
| Windows RDP runtime shadow (Server 2022) | [#50645799321](https://github.com/openbastion/openbastion/actions/runs/50645799321) sur `154970ae` | Réussi |
| Windows RDP runtime shadow (Server 2019 + 2022) | [#50669404609](https://github.com/openbastion/openbastion/actions/runs/50669404609) sur `7741f68d` | En cours |
| CI générale | [#50645799372](https://github.com/openbastion/openbastion/actions/runs/50645799372) sur `154970ae` | Réussi |

Ces états sont un instantané au moment de la mise à jour documentaire. Le run #50669404609 est en cours : ne pas le transformer en preuve de succès ou d'échec définitif avant sa conclusion.

## Garde-fous pour les lots restants

- Ne supprimer ni `prepare.sh`, ni `image.sh`, ni Docker Compose avant la preuve de parité de chaque rôle.
- Ne supprimer aucune assertion RDP/Kerberos/RDSH pour faciliter la migration.
- Ne jamais intégrer un secret opérateur, Kerberos, certificat ou jeton dans une image OCI.
- Conserver les jobs historiques en parallèle jusqu'à validation des nouveaux jobs runtime sur runners GitHub.


## Lot suivant — migration Kerberos vers le service runtime (en cours)

La session console est validée par la PR #569. Le travail se poursuit sur `ci/windows-kerberos-runtime` (OpenBastion) et `ci/windows-kerberos-runtime-image` (`iso-windows`). Le périmètre est volontairement limité au contrôleur de domaine Server 2022 en-US :

- La construction de l'image promeut AD DS et crée le domaine `openbastion.test`, configure le SPN `TERMSRV` et refuse le NTLM entrant. Le build attend la fin de la stratégie machine avant d'empaqueter le disque.
- Aucun mot de passe du compte `krbop` n'est intégré à l'image. Le job clone génère un secret par run, le place dans `/shared/run/kerberos-password`, puis `run-setup.ps1` crée/réinitialise le compte et consomme le secret avant `rdp-ready.txt`.
- Le KDC TCP/88 est publié au job. Les assertions existantes restent intactes : authentification Kerberos, session interactive via le proxy, refus NTLM, échec explicite si le KDC est inaccessible et refus d'un mot de passe erroné.
- Les modifications du bootstrap commun (`prepare.sh`, `rdp-setup.ps1`, `run-setup.ps1`) invalident aussi les trois images génériques actuelles : Server 2019 en-US, Server 2022 en-US et Server 2022 fr-FR doivent être reconstruites et repinnées avec l'image Kerberos.

État : tests Go ciblés et validation YAML locaux réussis ; les images n'ont pas encore été construites/publiées et aucun digest Kerberos n'est encore activé. RDSH/licensing sera migré dans un lot distinct après preuve de parité Kerberos.
