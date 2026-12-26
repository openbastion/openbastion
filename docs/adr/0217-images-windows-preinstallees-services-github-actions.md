# ADR-0217 — Images Windows préinstallées exécutables comme services GitHub Actions

- **Statut** : Accepté — migration des rôles Windows RDP vers les services runtime canoniques terminée ; workflow Shadow conservé comme canari indépendant
- **Date** : 2026-12-16
- **Décideurs** : mainteneur OpenBastion
- **Périmètre** : CI Windows RDP et dépôt `openbastion/iso-windows`

## Contexte

La CI Windows utilise désormais des images OCI Windows préinstallées déclarées directement comme services GitHub Actions dans `.github/workflows/windows-rdp.yml`. `prepare.sh` génère toujours les secrets et certificats propres à chaque exécution ; il ne réinstalle pas Windows. Les images sont construites et publiées par `openbastion/iso-windows`, épinglées par digest et contrôlées par provenance avant leur utilisation.

Le besoin cible est de déclarer directement la VM comme service GitHub Actions. Ce contrat est implémenté dans le workflow canonique `.github/workflows/windows-rdp.yml` et dans le canari indépendant `.github/workflows/windows-rdp-runtime-shadow.yml` :

```yaml
services:
  windows:
    image: ghcr.io/openbastion/iso-windows/windows-server-2022:<version>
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

Le workflow shadow utilise une référence immuable par digest. L'exemple ci-dessus décrit le contrat ; la configuration effective (ports, volumes, credentials et options) est celle du workflow versionné.

## Décision

1. **Le package GHCR devient une image OCI exécutable**, et non plus une archive de disque à extraire par `image.sh`. Son entrypoint lance le runtime `dockurr/windows`/QEMU-KVM et son disque système Windows préinstallé.
2. **Une image par version Windows** : Windows Server 2019 et 2022 ont des packages distincts, construits et publiés par `openbastion/iso-windows`. L'image inclut le disque de base préinstallé et les éléments non secrets nécessaires au démarrage.
3. **Aucun secret de test n'est intégré à l'image** : ni mot de passe opérateur, ni clé privée, ni certificat RDP propre à un run, ni jeton. Les identifiants et certificats restent générés par exécution. Le démarrage doit offrir un mécanisme explicite et borné pour injecter la configuration éphémère, sans publier de secret dans les logs.
4. **Le service est déclaré au niveau du job GitHub Actions** via `jobs.<job>.services.windows`. Une action composite ne peut pas déclarer un service de job ni ses privilèges Docker : elle ne remplace donc pas cette déclaration.
5. **L'action composite éventuelle est limitée au cycle côté runner** : vérification KVM et des ressources, attente de disponibilité Windows/RDP (pas seulement du port TCP), configuration éphémère autorisée, collecte des diagnostics et contrôles de fin. Les ports et options de sécurité restent visibles dans le workflow.
6. **Le réseau publié est limité au besoin du scénario**. Le port 3389 est publié pour les tests. Le port 8006/noVNC et UDP/3389 ne sont activés que pour les scénarios qui les utilisent ; aucune exposition non nécessaire.
7. **Migration progressive et couverture constante** : le workflow pilote est migré en premier. Les assertions RDP existantes, captures, traces, vérifications de certificat et contrôles de secrets sont conservés.

## État de réalisation — historique au 20 décembre 2026

- `openbastion/iso-windows#4` est fusionnée : l'image Windows Server 2022 préinstallée est publiée dans GHCR comme image OCI exécutable, avec digest immuable.
- `openbastion#528` est fusionnée : le pilote runtime Windows Server 2022 a validé le démarrage et le parcours RDP sur runner GitHub.
- `openbastion#531` est fusionnée : `.github/workflows/windows-rdp-runtime-shadow.yml` déclare réellement `jobs.pilot.services.windows`, récupère l'image par digest avec `GITHUB_TOKEN`, vérifie KVM, injecte la configuration éphémère et exécute `make test-rdp-windows`.
- Deux exécutions shadow sont maintenant vertes : [#50108479752](https://github.com/openbastion/openbastion/actions/runs/50108479752) et [#50114261686](https://github.com/openbastion/openbastion/actions/runs/50114261686). La seconde confirme également l'initialisation du service, l'accès KVM, le transfert puis le nettoyage des secrets éphémères et le test d'interopérabilité RDP. Ces exécutions valident le pilote technique, pas encore la parité complète.
- Le workflow historique `.github/workflows/windows-rdp.yml` et sa matrice restent conservés comme référence de parité. La migration globale n'est pas terminée.
- Le workflow shadow a étendu sa couverture au-delà du pilote initial : images Windows Server 2019 et 2022 préinstallées épinglées par digest, interopérabilité RDP, cycle de vie des sessions, recording/replay avec PostgreSQL et parcours navigateur (resize, clipboard, operator paste, graphics pipeline et screen choice).
- La PR #526 valide désormais le shadow Windows Server 2019/2022 sur le commit `cc9fb7080058f4718ed9d1f6848f4415c34cb1dd` : CI générale [#50680704170](https://github.com/openbastion/openbastion/actions/runs/50680704170), Windows RDP [#50680704251](https://github.com/openbastion/openbastion/actions/runs/50680704251) et runtime shadow [#50680704152](https://github.com/openbastion/openbastion/actions/runs/50680704152) sont réussis. La migration reste progressive et la PR #526 demeure ouverte ; la parité complète n’est pas encore démontrée.
- La PR #532 a été fusionnée dans `main` le 20 décembre 2026 (`45b5942fcb0f7ab2f1f6ac86c0b1e56fbe9fdcf4`). Sur son commit final `154970ae5fccee4b3c87438903536c876b0980e7`, les trois validations PR sont vertes : [CI générale #50645799372](https://github.com/openbastion/openbastion/actions/runs/50645799372), [Windows RDP #50645799325](https://github.com/openbastion/openbastion/actions/runs/50645799325) et [Windows RDP runtime shadow #50645799321](https://github.com/openbastion/openbastion/actions/runs/50645799321). Le shadow confirme donc le périmètre étendu sur ce commit ; cela ne démontre toujours pas la parité complète avec la matrice historique.
- L’image Windows Server 2022 a été reconstruite après les corrections de bootstrap et de stratégie de groupe : [iso-windows run #50632348883](https://github.com/openbastion/iso-windows/actions/runs/50632348883), source OpenBastion `fe9428b905a49804f601d2907bccf1cbb09658a6`, digest `sha256:b42fada60ab79fd8bef41a4e11f2e1574e9564a82db2f3c6afccd0f66ff75dfb`.
- Deux exécutions du shadow sur le commit `1d9516a053018ac45835aebe3b69b80d7569602c` ont réussi : [run manuel #50369182756](https://github.com/openbastion/openbastion/actions/runs/50369182756) et [run PR #50369182712](https://github.com/openbastion/openbastion/actions/runs/50369182712). Le premier valide explicitement le contrôle de provenance de l'image, le logoff, l'enregistrement/rejeu, les parcours navigateur et le nettoyage des secrets.
- L'isolation des exécutions est explicite : le workflow historique utilise `windows-rdp-legacy-${{ github.ref }}` avec `cancel-in-progress: true`, tandis que le shadow utilise `windows-rdp-runtime-shadow-${{ github.ref }}` avec `cancel-in-progress: false`. Les groupes sont distincts ; un run legacy ne peut donc pas annuler un run shadow, et inversement.
- La validation finale de la PR #532 couvre également le workflow historique : le parcours Windows RDP, dont le scénario Kerberos, est vert sur le run #50645799325. Les tests de session et d’interopérabilité restent exécutés avec leurs assertions ; aucune réduction de couverture ni désactivation de NTLM n’a été introduite pour obtenir ce résultat.

## Clôture de la migration runtime — 22 décembre 2026

Les lots spécialisés sont désormais migrés et les anciens chemins de bootstrap correspondants sont retirés :

- **Kerberos** : la PR #588 retire le job de bootstrap historique. `kerberos-runtime` reste le chemin canonique, avec image AD DS immuable, provenance vérifiée, secret `krbop` propre au run et assertions d'interopérabilité conservées.
- **RDSH/licensing** : `iso-windows#8` publie l'image Server 2022 avec les rôles Session Host/Licensing préinstallés ; OpenBastion#586 remplace le bootstrap Docker Compose par `rdsh-runtime`, épinglé par digest et contrôlé par provenance. Le smoke test KVM vérifie le service de licences.
- **Workflow pilote** : OpenBastion#589 supprime `windows-rdp-runtime-pilot.yml` et ses contrôles spécifiques devenus inutiles.
- **Workflow canonique** : `windows-rdp.yml` porte désormais les profils génériques, Kerberos et RDSH, avec images runtime préinstallées, digests immuables et contrôles de secrets par exécution.
- **Canari Shadow** : `windows-rdp-runtime-shadow.yml` est conservé. Il reste manuel/hebdomadaire, indépendant du chemin de validation PR, et couvre Server 2019/2022, recording/replay PostgreSQL et parcours navigateur. Il n'est pas supprimé : sa valeur est la détection indépendante de régressions runtime dans le temps, pas la duplication de la matrice canonique.

La migration des rôles spécialisés et le retrait des bootstraps historiques Kerberos/RDSH sont terminés. Le Shadow reste volontairement un canari complémentaire ; son périmètre plus réduit n'est pas présenté comme une parité complète de la matrice canonique.

## Conséquences

### Positives

- Suppression du téléchargement/dépaquetage manuel du disque depuis le runner.
- YAML lisible, déclaratif et directement aligné sur l'utilisation voulue.
- Artefacts versionnés, réutilisables et pinés par digest.
- Séparation nette entre construction de l'image préinstallée (dépôt `iso-windows`) et tests d'intégration (dépôt `openbastion`).

### Contraintes résiduelles et garanties en place

- **Compatibilité GitHub Actions** : le passthrough KVM et l'exécution des profils runtime ont été validés sur runners GitHub réels pour les profils génériques, Kerberos et RDSH.
- **Disque persistant et démarrage** : l'image de base reste immuable ; chaque exécution utilise son clone inscriptible isolé.
- **Secrets éphémères** : les identifiants et certificats sont générés par run, transférés via le partage dédié et vérifiés comme consommés/supprimés ; aucun secret n'est intégré à l'image.
- **Readiness** : les jobs runtime attendent l'état Windows attendu et exécutent les assertions RDP propres à chaque rôle ; l'ouverture du port seule ne constitue pas un critère de succès.
- **Capacité de stockage** : mesurer taille compressée, extraction, espace disque temporaire et temps de démarrage sur les runners standard.
- **Licence Windows** : conserver les contraintes de licence et la provenance des médias ; ne pas redistribuer un média Microsoft si les droits ne le permettent pas. Faire valider juridiquement le mode de distribution du disque préinstallé.
- **Compatibilité de scénarios** : les profils 32 bpp, fr-FR et console sont couverts par le workflow canonique. Les rôles Kerberos et RDSH/licensing disposent chacun d'une image dédiée et d'un job service validé sur runner ; les bootstraps historiques correspondants ont été retirés par les PR #588 et #586.

## Exploitation et rollback

### Reconstruction et mise à jour des images

- Toute modification d'un fichier OEM contrôlé par `.github/scripts/check-windows-runtime-image-ref.sh` invalide la provenance des profils concernés. Reconstruire ces profils dans `openbastion/iso-windows`, attendre le smoke test KVM, puis mettre à jour ensemble le digest du workflow et l'enregistrement correspondant de `runtime-image.ref`.
- Le contrôle de provenance doit rester exécuté avant tout pull : il vérifie le digest exact, le profil, le commit source complet et son appartenance à l'historique du checkout.
- Les fichiers de construction historiques ne sont pas tous des chemins d'exécution CI. `iso-windows/.github/workflows/build.yml` utilise encore `prepare.sh` en mode `WINDOWS_IMAGE=base`, `compose.env`, les fixtures Compose spécialisées et `image.sh pack` pour fabriquer les images. Ils doivent être conservés tant que ce contrat de build existe. En revanche, les clones runtime (`WINDOWS_IMAGE=clone`) ne doivent pas conserver ni transférer `compose.env` : les workflows le suppriment immédiatement après `prepare.sh`, avant le transfert du partage `/shared/run`. Le script OEM `prepare.sh` reste inchangé afin de préserver la provenance des images.

### Retour arrière

1. Revenir au dernier couple **digest immuable + commit source OEM** connu comme valide, à partir de l'historique Git ; ne jamais remplacer le digest par un tag mutable.
2. Réaligner le pin du workflow et la ligne de `runtime-image.ref`, puis laisser le job `validate` confirmer la cohérence avant le démarrage des services.
3. Si la régression provient du code ou du workflow, utiliser un revert Git traçable plutôt que réintroduire les anciens jobs d'installation Kerberos/RDSH ou le workflow pilote supprimé.
4. Rejouer le workflow canonique pour le profil concerné, puis le canari Shadow indépendant. Conserver les assertions d'authentification, de session, de readiness, de provenance et de consommation des secrets ; ne pas rendre un rollback vert en désactivant un scénario.

En cas d'échec, conserver les artefacts du job (état invité, journaux Windows et conteneur, capture réseau, mesures et état du partage) avant toute nouvelle tentative. Un échec de mesure doit être distingué d'un échec de démarrage ou d'authentification Windows.

## Alternatives écartées

- **Conserver l'archive OCI et l'extraire sur le runner** : ne satisfait pas le contrat demandé d'un service déclaratif et conserve la logique de téléchargement/démarrage côté hôte.
- **Déclarer `dockurr/windows` directement comme service** : lance l'installation depuis ISO, mais ne consomme pas le disque Windows préinstallé publié dans les packages versionnés.
- **Faire déclarer le service par une action composite** : impossible par le modèle GitHub Actions ; les services appartiennent au job.
- **Mettre les secrets dans l'image** : interdit, car l'image est partagée et immuable.

## Plan de réalisation

1. [x] Produire et publier l'image OCI Windows Server 2022 préinstallée (`iso-windows#4`).
2. [x] Valider le démarrage runtime et le parcours RDP sur runner GitHub (`openbastion#528`).
3. [x] Déclarer le service `services.windows` dans le workflow shadow, avec digest immuable et contrôles côté runner (`openbastion#531`).
4. [x] Étendre le shadow au recording/replay, à PostgreSQL et aux parcours navigateur ; validations PR #532 réussies (CI générale #2088, Windows RDP #685, runtime shadow #130). Poursuivre les exécutions planifiées pour mesurer la stabilité dans le temps.
5. [x] Démontrer la couverture de la matrice historique dans le workflow canonique : variantes de session, clavier, profondeur de couleur, Kerberos et RDSH validés sur runner GitHub (run Windows RDP #50991910308 et validation de la migration RDSH PR #586).
6. [x] Ajouter Server 2019 au shadow avec son digest immuable et le même parcours que Server 2022 (PR #526, commit `7741f68d`). [x] Promouvoir Server 2022 32 bpp vers le service runtime canonique. [x] Construire et publier l’image runtime fr-FR dédiée (`iso-windows#5`, run #50763687985, digest `sha256:0413ac337a957c4c849977bd8a6884fca8212211372f8d76fd635ae223844d22`). [x] Ajouter le profil fr-FR à la matrice de service. [x] Implémenter le cycle de session console avec un secret éphémère, AutoAdminLogon limité à un démarrage et suppression du mot de passe Winlogon avant readiness. [x] Rebuilder les images avec le bootstrap console (iso-windows runs #50789249404, #50789254669 et #50789260774 ; digests consignés dans `runtime-image.ref`). [x] Valider le parcours console sur runner et fusionner la PR #569 (CI générale #50797289389, Windows RDP #50797289354). [x] Construire et publier les quatre profils depuis le bootstrap mis à jour (trois profils génériques et un rôle Kerberos), puis repinner leurs digests (iso-windows runs #50825115227, #50825159343, #50825165478 et #50825171514). [x] Valider sur runner GitHub le job Kerberos `services.windows` avec secret de compte par run et démontrer la parité avec le job historique (run #50991910308 ; PR #588). [x] Migrer RDSH/licensing après le lot Kerberos (iso-windows#8, OpenBastion#586).
7. [x] Déplacer les scénarios vers le chemin canonique et retirer les bootstraps spécialisés historiques après preuve de parité (PR #586 et #588). Retirer le workflow pilote devenu redondant (PR #589) ; conserver le workflow Shadow comme canari indépendant.

## Mise à jour d’implémentation — instantané historique du 21 décembre 2026

> Les états « prochain lot » de cette section décrivent la situation avant les migrations Kerberos et RDSH du 22 décembre ; la clôture actuelle est documentée plus haut.

La PR #569 a été fusionnée dans `main` le 21 décembre 2026 (`d41ed2bff3165f53aad1fbf9398115eddce96724`). La CI générale [#50797289389](https://github.com/openbastion/openbastion/actions/runs/50797289389) et le workflow Windows RDP [#50797289354](https://github.com/openbastion/openbastion/actions/runs/50797289354) sont verts. Les cinq profils de service (Server 2019/2022, 16/32 bpp, en-US/fr-FR et session console) ainsi que les scénarios historiques Kerberos et RDSH ont passé leurs jobs. La session console est donc migrée et validée : AutoAdminLogon est limité à un démarrage, le mot de passe Winlogon est retiré après vérification du bureau, et le nettoyage des sondes préserve la session Console.

Le lot suivant porte sur Kerberos. Le bootstrap sépare la promotion AD DS (faite lors de la construction de l'image) du compte de test : l'image ne contient aucun mot de passe `krbop`; chaque clone reçoit un nouveau secret via `/shared/run`, crée ou réinitialise le compte avant readiness, et consomme le secret. Le SPN `TERMSRV` et le refus NTLM restent configurés et vérifiés. Les trois images génériques et l'image Kerberos dédiée ont été reconstruites depuis le commit OpenBastion `8a735b6eeab0d8b72029b9e4750afcff746c92bc` et publiées dans GHCR : [Server 2019 en-US #50825159343](https://github.com/openbastion/iso-windows/actions/runs/50825159343), [Server 2022 en-US #50825165478](https://github.com/openbastion/iso-windows/actions/runs/50825165478), [Server 2022 fr-FR #50825171514](https://github.com/openbastion/iso-windows/actions/runs/50825171514), [Server 2022 Kerberos #50825115227](https://github.com/openbastion/iso-windows/actions/runs/50825115227). Les quatre digests immuables sont consignés dans `runtime-image.ref`; les quatre smoke tests KVM sont verts, dont le contrôle KDC TCP/88 pour Kerberos. Le job runtime Kerberos est préparé dans `windows-rdp.yml`; la validation d'interopérabilité complète sur runner GitHub reste à faire dans la PR OpenBastion. RDSH/licensing demeure sur le bootstrap historique et sera traité après Kerberos. Le workflow shadow reste un canari manuel/hebdomadaire et n’est plus un doublon de validation PR.


### Rebuild des profils après correction du bootstrap PowerShell

Les quatre profils ont été reconstruits depuis le commit OpenBastion `fb1f6db9a56d2d71575902f6d50ce7f30ddb1598`, qui contient la correction de `run-setup.ps1`. Les jobs iso-windows ont confirmé ce commit source et terminé avec succès, smoke tests KVM inclus : [Server 2019 en-US #50834861786](https://github.com/openbastion/iso-windows/actions/runs/50834861786), [Server 2022 en-US #50834870142](https://github.com/openbastion/iso-windows/actions/runs/50834870142), [Server 2022 fr-FR #50834876891](https://github.com/openbastion/iso-windows/actions/runs/50834876891), [Server 2022 Kerberos #50834883031](https://github.com/openbastion/iso-windows/actions/runs/50834883031). Les digests courants sont repinnés dans les workflows et `runtime-image.ref`.


Mise à jour du 21 décembre 2026 — après correction du compte `operator` dans le bootstrap Kerberos, les quatre images runtime ont été reconstruites depuis `c2f83b86e13f83c6b3cb992d008a01b2bcdd3fd1` et publiées avec succès : [Server 2019 en-US #50862031691](https://github.com/openbastion/iso-windows/actions/runs/50862031691), [Server 2022 en-US #50862038910](https://github.com/openbastion/iso-windows/actions/runs/50862038910), [Server 2022 fr-FR #50862046356](https://github.com/openbastion/iso-windows/actions/runs/50862046356), [Server 2022 Kerberos #50862054352](https://github.com/openbastion/iso-windows/actions/runs/50862054352). Les quatre digests immuables sont mis à jour dans `runtime-image.ref`; le job de provenance doit maintenant être relancé avant la validation d'interopérabilité Kerberos.


### Reconstruction ciblée de l’image Kerberos après correction du compte de test — 21 décembre 2026

La correction de `kerberos-clone-setup.ps1` livrée dans OpenBastion `f45193e9a7b2ec27232395f232c2d715e1d83cb6` impose de reconstruire le profil Kerberos (les trois profils génériques ne sont pas affectés). Le premier build a été annulé après constat du manque d’espace sur le runner. Le workflow `iso-windows` a ensuite été corrigé dans la PR #7 (nettoyage disque préalable, précontrôle de capacité et timeouts bornés du smoke test), puis le run [#50907282805](https://github.com/openbastion/iso-windows/actions/runs/50907282805) a terminé avec succès : installation Windows, empaquetage, build, smoke test KVM et publication GHCR. Nouveau digest Kerberos : `sha256:83714658893a1afdc2ed9e2ee7fbb81cce0c4e89243608f1fcbdb7adf71a9748`.
