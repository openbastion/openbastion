# ADR-0214 — Images Windows préinstallées exécutables comme services GitHub Actions

- **Statut** : Accepté — service runtime déployé en shadow, migration progressive en cours
- **Date** : 2026-12-16
- **Décideurs** : mainteneur OpenBastion
- **Périmètre** : CI Windows RDP et dépôt `openbastion/iso-windows`

## Contexte

La CI Windows actuelle lance `dockurr/windows` depuis `.github/workflows/windows-rdp.yml`, prépare à chaque exécution un répertoire hôte (`prepare.sh`), puis démarre la cible avec Docker Compose. Pour le scénario standard, ADR-0173 permet déjà de cloner un disque Windows préinstallé, distribué par GHCR sous forme d'archive OCI et décompressé par `image.sh`.

Le besoin cible est de déclarer directement la VM comme service GitHub Actions. Ce contrat est désormais implémenté dans `.github/workflows/windows-rdp-runtime-shadow.yml` et exécuté sur un runner GitHub réel :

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

## État de réalisation vérifié au 17 décembre 2026

- `openbastion/iso-windows#4` est fusionnée : l'image Windows Server 2022 préinstallée est publiée dans GHCR comme image OCI exécutable, avec digest immuable.
- `openbastion#528` est fusionnée : le pilote runtime Windows Server 2022 a validé le démarrage et le parcours RDP sur runner GitHub.
- `openbastion#531` est fusionnée : `.github/workflows/windows-rdp-runtime-shadow.yml` déclare réellement `jobs.pilot.services.windows`, récupère l'image par digest avec `GITHUB_TOKEN`, vérifie KVM, injecte la configuration éphémère et exécute `make test-rdp-windows`.
- Deux exécutions shadow sont maintenant vertes : [#50108479752](https://github.com/openbastion/openbastion/actions/runs/50108479752) et [#50114261686](https://github.com/openbastion/openbastion/actions/runs/50114261686). La seconde confirme également l'initialisation du service, l'accès KVM, le transfert puis le nettoyage des secrets éphémères et le test d'interopérabilité RDP. Ces exécutions valident le pilote technique, pas encore la parité complète.
- Le workflow historique `.github/workflows/windows-rdp.yml` et sa matrice restent conservés comme référence de parité. La migration globale n'est pas terminée.

## Conséquences

### Positives

- Suppression du téléchargement/dépaquetage manuel du disque depuis le runner.
- YAML lisible, déclaratif et directement aligné sur l'utilisation voulue.
- Artefacts versionnés, réutilisables et pinés par digest.
- Séparation nette entre construction de l'image préinstallée (dépôt `iso-windows`) et tests d'intégration (dépôt `openbastion`).

### Contraintes et risques à traiter avant bascule

- **Compatibilité GitHub Actions** : valider sur runner GitHub réel que le service accepte le device passthrough KVM et que le conteneur peut utiliser KVM. Ne pas déduire cette capacité de la seule présence de `/dev/kvm` sur l'hôte.
- **Disque persistant et démarrage** : définir comment l'image OCI embarque le disque et comment QEMU écrit les changements sans modifier la couche immuable de l'image. Le disque doit être copié vers un volume inscriptible par exécution.
- **Secrets éphémères** : définir un canal d'injection sûr compatible avec un service démarré avant les steps du job. Les secrets ne doivent jamais être passés dans des arguments de processus ou imprimés.
- **Readiness** : un port 3389 ouvert ne prouve pas que Windows a terminé son installation/configuration, que NLA fonctionne ni que le certificat attendu est présenté. La readiness doit vérifier le certificat épinglé et l'état attendu par le scénario.
- **Capacité de stockage** : mesurer taille compressée, extraction, espace disque temporaire et temps de démarrage sur les runners standard.
- **Licence Windows** : conserver les contraintes de licence et la provenance des médias ; ne pas redistribuer un média Microsoft si les droits ne le permettent pas. Faire valider juridiquement le mode de distribution du disque préinstallé.
- **Compatibilité de scénarios** : les cas console, AZERTY, 32 bpp, Kerberos et RDSH peuvent nécessiter des variantes ou une configuration au premier démarrage. Ils ne doivent pas être faussement annoncés comme couverts par la même image de base.

## Alternatives écartées

- **Conserver l'archive OCI et l'extraire sur le runner** : ne satisfait pas le contrat demandé d'un service déclaratif et conserve la logique de téléchargement/démarrage côté hôte.
- **Déclarer `dockurr/windows` directement comme service** : lance l'installation depuis ISO, mais ne consomme pas le disque Windows préinstallé publié dans les packages versionnés.
- **Faire déclarer le service par une action composite** : impossible par le modèle GitHub Actions ; les services appartiennent au job.
- **Mettre les secrets dans l'image** : interdit, car l'image est partagée et immuable.

## Plan de réalisation

1. [x] Produire et publier l'image OCI Windows Server 2022 préinstallée (`iso-windows#4`).
2. [x] Valider le démarrage runtime et le parcours RDP sur runner GitHub (`openbastion#528`).
3. [x] Déclarer le service `services.windows` dans le workflow shadow, avec digest immuable et contrôles côté runner (`openbastion#531`).
4. [ ] Continuer la stabilisation avec des exécutions indépendantes et planifiées ; deux exécutions shadow sont déjà vertes (#50108479752, #50114261686).
5. [ ] Démontrer la parité fonctionnelle avec la matrice historique pour les scénarios concernés (recording, navigateur, clipboard/transferts, diagnostics et sécurité).
6. [ ] Étendre l'image et le contrat aux variantes Windows Server 2019 et aux scénarios 32 bpp, console, fr-FR, Kerberos/RDSH selon validation.
7. [ ] Proposer dans une PR distincte le déplacement des scénarios vers le nouveau chemin canonique, puis retirer l'ancien chemin uniquement après preuve de parité.
