# ADR-0214 — Images Windows préinstallées exécutables comme services GitHub Actions

- **Statut** : Accepté — préparation de migration
- **Date** : 2026-12-16
- **Décideurs** : mainteneur OpenBastion
- **Périmètre** : CI Windows RDP et dépôt `openbastion/iso-windows`

## Contexte

La CI Windows actuelle lance `dockurr/windows` depuis `.github/workflows/windows-rdp.yml`, prépare à chaque exécution un répertoire hôte (`prepare.sh`), puis démarre la cible avec Docker Compose. Pour le scénario standard, ADR-0173 permet déjà de cloner un disque Windows préinstallé, distribué par GHCR sous forme d'archive OCI et décompressé par `image.sh`.

Le besoin cible est différent : déclarer directement la VM comme service GitHub Actions, sous cette forme :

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

Le tag illustratif `<version>` devra être remplacé dans les workflows par une référence immuable `@sha256:<digest>`. Le YAML ci-dessus exprime le contrat d'usage, pas encore un artefact exécutable disponible.

## Décision

1. **Le package GHCR devient une image OCI exécutable**, et non plus une archive de disque à extraire par `image.sh`. Son entrypoint lance le runtime `dockurr/windows`/QEMU-KVM et son disque système Windows préinstallé.
2. **Une image par version Windows** : Windows Server 2019 et 2022 ont des packages distincts, construits et publiés par `openbastion/iso-windows`. L'image inclut le disque de base préinstallé et les éléments non secrets nécessaires au démarrage.
3. **Aucun secret de test n'est intégré à l'image** : ni mot de passe opérateur, ni clé privée, ni certificat RDP propre à un run, ni jeton. Les identifiants et certificats restent générés par exécution. Le démarrage doit offrir un mécanisme explicite et borné pour injecter la configuration éphémère, sans publier de secret dans les logs.
4. **Le service est déclaré au niveau du job GitHub Actions** via `jobs.<job>.services.windows`. Une action composite ne peut pas déclarer un service de job ni ses privilèges Docker : elle ne remplace donc pas cette déclaration.
5. **L'action composite éventuelle est limitée au cycle côté runner** : vérification KVM et des ressources, attente de disponibilité Windows/RDP (pas seulement du port TCP), configuration éphémère autorisée, collecte des diagnostics et contrôles de fin. Les ports et options de sécurité restent visibles dans le workflow.
6. **Le réseau publié est limité au besoin du scénario**. Le port 3389 est publié pour les tests. Le port 8006/noVNC et UDP/3389 ne sont activés que pour les scénarios qui les utilisent ; aucune exposition non nécessaire.
7. **Migration progressive et couverture constante** : le workflow pilote est migré en premier. Les assertions RDP existantes, captures, traces, vérifications de certificat et contrôles de secrets sont conservés.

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

1. Faire évoluer `openbastion/iso-windows` pour produire une image OCI exécutable par version, avec disque de base immuable et démarrage QEMU/KVM.
2. Tester pull par digest, démarrage KVM, stockage inscriptible, readiness RDP, redémarrage et arrêt sur un runner GitHub Actions.
3. Dans `openbastion/openbastion`, ajouter le contrat d'action composite pour les contrôles côté runner et le job pilote avec `services.windows`.
4. Migrer les autres workflows/scénarios uniquement après validation du pilote et conserver l'ancien chemin tant que la parité n'est pas démontrée.
