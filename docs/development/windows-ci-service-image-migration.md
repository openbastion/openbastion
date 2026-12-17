# Migration CI Windows vers les images GHCR préinstallées

Ce document suit la migration vers une VM Windows déclarée comme service GitHub Actions. Il complète ADR-0214. Au 17 décembre 2026, le service Windows Server 2022 est opérationnel dans un workflow shadow ; la matrice historique reste active et la bascule générale n'a pas eu lieu.

## État de réalisation

| Étape | Preuve | État |
|---|---|---|
| Image OCI Windows Server 2022 préinstallée | `openbastion/iso-windows#4` fusionnée ; image publiée par digest | Terminée |
| Pilote runtime sur runner GitHub | `openbastion#528` fusionnée ; démarrage Windows/RDP validé | Terminée |
| Déclaration native `jobs.<job>.services.windows` | `openbastion#531` fusionnée ; workflow shadow actif | Terminée |
| Première exécution shadow | Run [#50108479752](https://github.com/openbastion/openbastion/actions/runs/50108479752) | Réussie |
| Deuxième exécution shadow | Run [#50114261686](https://github.com/openbastion/openbastion/actions/runs/50114261686) | Réussie |
| Parité complète et migration des autres scénarios | Comparaison avec `.github/workflows/windows-rdp.yml` | À faire |

Deux exécutions shadow indépendantes sont désormais réussies : [#50108479752](https://github.com/openbastion/openbastion/actions/runs/50108479752) et [#50114261686](https://github.com/openbastion/openbastion/actions/runs/50114261686). Cela confirme la répétabilité initiale du démarrage et du parcours RDP, sans constituer une preuve de parité fonctionnelle.

Le workflow shadow déclare déjà `services.windows` avec l'image épinglée par digest `sha256:37cc790c5a654e4c9a38d4db3de613ce0b9b49a5d175f0fa8b0ea0d0a4be9481`. Il récupère l'image avec `GITHUB_TOKEN`, vérifie KVM, prépare les identifiants/certificats par exécution, transfère le matériel éphémère vers le service et lance `make test-rdp-windows`. Le workflow historique n'est pas remplacé.

## État actuel audité

| Élément | Emplacement | Responsabilité actuelle |
|---|---|---|
| Préparation du run | `test/integration/testdata/rdp/windows/prepare.sh` | Génère CA/certificat RDP, mots de passe, répertoires OEM/partagé et fichiers d'environnement propres au run |
| Image préinstallée | `test/integration/testdata/rdp/windows/image.sh` | Télécharge et extrait l'archive GHCR dans le stockage runner |
| Déclaration du conteneur | `test/integration/testdata/rdp/windows/docker-compose.yml` | Lance dockurr/windows, fournit KVM/TUN, configuration, volumes et port RDP |
| Orchestration CI | `.github/workflows/windows-rdp.yml` | Choisit installation ou clone, lance le conteneur, exécute les tests et collecte les diagnostics |
| Configuration invitée | `test/integration/testdata/rdp/windows/oem/*` | Configure RDP, certificat, session, clavier et collecte des journaux Windows |

La préparation actuelle produit des données par run. En particulier, `prepare.sh` ne peut pas être supprimé en bloc : son rôle de génération de secrets/certificat et de configuration doit être conservé, même si son mécanisme de transport vers la VM change.

## Écart de couverture entre shadow et workflow historique

L'audit des deux workflows montre que le shadow ne couvre pour l'instant qu'un profil fixe : Windows Server 2022, 16 bpp, aucune session, clavier en-US, avec `make test-rdp-windows`. Le workflow historique conserve une couverture plus large : Server 2019 et 2022, session console, clavier fr-FR, tests 32 bpp, ainsi que des parcours spécialisés Kerberos et RDSH. Il orchestre aussi les suites navigateur Admin UI (dont clipboard et rendu graphique), les tests de recording et les dépendances PostgreSQL correspondantes.

**Conséquence :** deux exécutions shadow vertes valident la stabilité initiale du service et du parcours RDP ciblé, mais ne permettent pas de déplacer les tests historiques. La prochaine étape d'ingénierie est d'étendre le shadow par lots fonctionnels, en conservant chaque assertion et les diagnostics : d'abord le parcours d'enregistrement et les suites navigateur/clipboard/graphics/choice, puis les variantes de matrice et les scénarios Kerberos/RDSH. Chaque lot devra avoir ses propres preuves CI avant toute bascule.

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
        image: ghcr.io/openbastion/iso-windows/windows-server-2022@sha256:<digest>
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
4. **[En cours] Stabilisation shadow** — accumuler plusieurs exécutions vertes (PR et planifiées), surveiller les échecs et comparer les durées/diagnostics.
5. **[À faire] Parité** — comparer explicitement certificat, NLA, écran, clavier, commandes, enregistrements, navigateur, clipboard/transferts, journaux et absence de secrets résiduels.
6. **[À faire] Extensions** — ajouter les variantes 2019, 32 bpp, session console, fr-FR et les scénarios Kerberos/RDSH selon compatibilité démontrée.
7. **[À faire] Généralisation** — déplacer progressivement Resize, Reconnect, Security et Full Journey dans des PR distinctes, sans retirer d'assertions avant preuve de parité.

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

## Hors périmètre de cette préparation

- Aucune migration immédiate des workflows.
- Aucune suppression de `prepare.sh`, `image.sh` ou Docker Compose avant parité.
- Aucune prétention que les packages GHCR actuels sont déjà des images exécutables de service.
- Aucun changement des tests RDP ni de leurs assertions.
