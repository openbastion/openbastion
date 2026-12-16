# Migration CI Windows vers les images GHCR préinstallées

Ce document prépare la migration vers une VM Windows déclarée comme service GitHub Actions. Il complète ADR-0214 et ne constitue pas encore la bascule des workflows.

## État actuel audité

| Élément | Emplacement | Responsabilité actuelle |
|---|---|---|
| Préparation du run | `test/integration/testdata/rdp/windows/prepare.sh` | Génère CA/certificat RDP, mots de passe, répertoires OEM/partagé et fichiers d'environnement propres au run |
| Image préinstallée | `test/integration/testdata/rdp/windows/image.sh` | Télécharge et extrait l'archive GHCR dans le stockage runner |
| Déclaration du conteneur | `test/integration/testdata/rdp/windows/docker-compose.yml` | Lance dockurr/windows, fournit KVM/TUN, configuration, volumes et port RDP |
| Orchestration CI | `.github/workflows/windows-rdp.yml` | Choisit installation ou clone, lance le conteneur, exécute les tests et collecte les diagnostics |
| Configuration invitée | `test/integration/testdata/rdp/windows/oem/*` | Configure RDP, certificat, session, clavier et collecte des journaux Windows |

La préparation actuelle produit des données par run. En particulier, `prepare.sh` ne peut pas être supprimé en bloc : son rôle de génération de secrets/certificat et de configuration doit être conservé, même si son mécanisme de transport vers la VM change.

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

1. **Préparation du package** — dépôt `iso-windows` : image OCI exécutable 2022 en premier, puis 2019 ; pull par digest et test KVM sur GitHub.
2. **Pilote** — dépôt `openbastion` : scénario RDP Integration le plus simple (2022, 16 bpp, session none, en-US), service déclaré dans le job.
3. **Parité** — comparer le nouveau chemin avec le chemin actuel : certificat, NLA, écran, clavier, commandes, captures, journaux, absence de secrets résiduels et durée.
4. **Extensions** — ajouter les variantes 2019, 32 bpp, session console, fr-FR, puis les scénarios spécialisés Kerberos/RDSH selon leur compatibilité démontrée.
5. **Généralisation** — migrer Resize, Reconnect, Security et Full Journey sans retirer d'assertions.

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
