# ADR-0173 — La CI Windows démarre d'une image préinstallée, versionnée et maîtrisée, clonée pour chaque job

**Statut** `Accepté` · 6 décembre 2026 · étude demandée par le propriétaire du projet le 6 décembre 2026, reprise le même jour avec ses deux réponses (licence, stockage : section « Décisions du propriétaire »). Acceptée sur son go du 6 décembre 2026 (« Go, passe ADR-0173 en Accepté et étends le clone »), après le prototype mesuré (#412). Mise en œuvre et écarts : section « Mise en œuvre ». Le nom du fichier garde le conditionnel de l'étude, pour ne pas casser les liens.

**Contexte**

- **Ce que coûte l'installation aujourd'hui** : mesuré le 6 décembre 2026 avec l'attente instrumentée (#403). Pour Windows Server 2022, environ 1 min de téléchargement de l'ISO, puis environ 5 min d'installation et de configuration, soit 6 min de la commande `up` à la cible prête. Windows Server 2019 est plus lent : son étape « RDP contre Windows » dure 13 min 31 s contre 8 à 10 min pour 2022 (#406). Sept jobs par exécution installent chacun leur Windows.
- **Ce que l'installation prouve** : chaque job part d'une installation neuve. Elle exécute `oem/install.bat` et `rdp-setup.ps1`, et selon le job `kerberos-dc.ps1` ou `rdsh-setup.ps1`. Une erreur dans ces scripts se voit donc à chaque exécution.
- **Ce que chaque exécution génère** (`prepare.sh`) : l'autorité de test, le certificat RDP (`rdp.pfx` et son mot de passe), le mot de passe de l'utilisateur `operator`, et pour le contrôleur de domaine les mots de passe Kerberos. L'installation les consomme : `rdp-setup.ps1` importe le certificat puis efface `rdp.pfx`.
- **Ce que dockur sait faire** (v6.06, `src/install.sh`) : si `/storage` contient déjà un disque installé et l'état qui l'accompagne (`windows.*`), il démarre ce disque sans rien installer. Le dossier `/oem` ne sert qu'à l'installation. Le partage `/shared` (`\\host.lan\Data`) est disponible à chaque démarrage.
- **Les ordres de grandeur** : à la fin d'une installation, `storage` occupe 13,1 Go, dont l'ISO (4,8 Go). Le disque installé occupe donc environ 8 à 9 Go, avant compression. Le cache d'Actions est limité à 10 Go par dépôt, et l'ISO 2022 en prend déjà 5 (ADR-0171).

**Proposition**

1. **Une image de base par version de Windows** (2022, puis 2019), construite par un workflow dédié. Il installe Windows comme aujourd'hui, mais avec un `oem/` de base sans secret : pas de certificat RDP, et un mot de passe aléatoire jeté à la fin de la construction. Le disque est ensuite arrêté proprement et compressé.
2. **L'image est versionnée par ce qui la détermine** : l'empreinte de l'ISO (ADR-0171), la version épinglée de dockur, et l'empreinte de `oem/`. Un changement de l'un des trois reconstruit l'image. Le job qui la construit prouve donc encore `oem/`, à chaque changement et chaque semaine.
3. **Chaque job clone l'image** dans son propre `storage`, puis la démarre. Les jobs ne partagent rien : chaque machine virtuelle est jetée en fin de job, comme aujourd'hui.
4. **Les secrets restent générés à chaque exécution, jamais dans l'image.** Au démarrage, une tâche planifiée de l'image (le contenu de `rdp-setup.ps1`) lit dans le partage ce que `prepare.sh` vient de générer :
   - elle change le mot de passe d'`operator` ;
   - elle importe le certificat RDP et le lie à RDP-Tcp ;
   - elle efface ces fichiers du partage, puis écrit `rdp-ready.txt`.
   L'attente du test reste la même : la cible n'est prête que lorsqu'elle présente le certificat épinglé **de cette exécution**. Un clone qui garderait l'ancien certificat échoue donc fermé.
5. **Le contrôleur de domaine Kerberos et l'hôte de session RDS restent installés à neuf.** Une image de contrôleur de domaine figerait la clé `krbtgt` et les secrets du domaine d'une exécution à l'autre. Les re-générer au démarrage reviendrait à refaire la promotion. Les licences RDS sont liées à l'installation du rôle. Seuls des jobs de la matrice clonent l'image, et pas tous : voir « Mise en œuvre ».
6. **L'image est un artefact OCI privé, dans un dépôt dédié** : les packages versionnés de `ghcr.io/openbastion/iso-windows`, construits par le dépôt `openbastion/iso-windows` :
   - Windows Server 2019 : `ghcr.io/openbastion/iso-windows/windows-server-2019` ;
   - Windows Server 2022 : `ghcr.io/openbastion/iso-windows/windows-server-2022`.
   - **Écriture séparée** : seul le workflow de construction de `openbastion/iso-windows` pousse ces packages (`packages: write`). Le dépôt principal n'a qu'un accès en lecture, accordé dans les réglages de chaque package, et ses workflows ne demandent que `packages: read`. Un job compromis du dépôt principal ne peut donc pas remplacer l'image.
   - **Épinglée par empreinte** : le dépôt principal référence chaque image par le digest de son manifeste (`ghcr.io/openbastion/iso-windows/windows-server-<version>@sha256:…`), comme toute image tirée d'un registre (ADR-0051). Un tag réécrit n'est jamais suivi. Changer d'image est un changement relu du dépôt principal.
   - **Format** : une image de conteneur qui ne contient que des fichiers (`FROM scratch`). Le stockage installé (disque creux de 40 Go, dont 8 à 9 Go écrits, et l'état `windows.*` de dockur, sans l'ISO ni `tmp/`) passe par `tar --sparse | zstd`, puis est découpé en parties de 1,9 Go au plus, une couche par partie, pour rester sous la taille de couche que le registre accepte. `docker build` et `docker push` suffisent : aucun outil de plus, ni `oras` ni autre. Les étiquettes de l'image portent l'empreinte de l'ISO, la version de dockur et le commit du dépôt principal dont viennent les scripts de base de `oem/`. Le job qui clone tire l'image par son empreinte, en copie les parties (`docker create`, `docker cp`) et les déroule dans son stockage (`image.sh unpack`), qui refuse une référence non épinglée par empreinte.
   - **Construction** : dans `openbastion/iso-windows`, sur un runner Ubuntu avec KVM comme aujourd'hui, à partir des scripts de base de `oem/` pris à un commit épinglé du dépôt principal. Elle tourne chaque semaine et à chaque changement de l'un des trois éléments du point 2.
   - **Toujours privé** : le dépôt et le paquet ne sont jamais rendus publics.
   - **L'ISO d'ADR-0171 peut y aller aussi**, sous la même discipline. Elle quitterait alors le cache d'Actions, limité à 10 Go et évincé après 7 jours sans usage.

**Gain attendu, non mesuré**

L'installation (environ 5 min) serait remplacée par la récupération et la décompression de l'image (8 à 9 Go, peut-être 4 à 6 Go compressés), un démarrage de Windows, puis la tâche de démarrage. L'ordre de grandeur est de 2 à 4 min gagnées par job de la matrice, davantage pour 2019. **À mesurer sur un prototype avant toute décision.** Une partie du gain pourrait être reperdue dans le transfert de l'image.

**Décisions du propriétaire** (6 décembre 2026)

1. **La licence** : selon le propriétaire du projet, Microsoft autorise de garder une version d'évaluation. L'image ne sert qu'à la CI de l'organisation et reste privée (point 6). La version d'évaluation expire (180 jours pour Windows Server) : la reconstruction hebdomadaire en tient compte.
2. **Le stockage** : un artefact OCI privé de GitHub, depuis un dépôt dédié `openbastion/iso-windows` (point 6). Écartés : le cache d'Actions (10 Go en tout, déjà à moitié pris par l'ISO, éviction après 7 jours) et un stockage hors GitHub (un service et des identifiants de plus à protéger).

**Reste à mesurer** : le gain réel, sur un prototype qui clone l'image pour un job de la matrice, avant d'étendre aux cinq.

**Mesuré sur le prototype** (6 décembre 2026, PR #412, Windows Server 2022, 16 bpp, sans session ; le même commit pour les deux jobs) :

| | Job de la matrice (installe Windows) | Job `clone` |
|---|---|---|
| Début du job → cible prête | 8 min 40 s | 4 min 50 s |
| « Start Windows » → cible prête | 6 min 15 s | 1 min environ |
| Image : tirée et déroulée | — | 96 s, 8,8 Go sur le disque |
| `make test-rdp-windows` | vert, 622 s | vert, 533 s |

- Environ **3 min 50 s de moins par job** jusqu'à la cible prête. Le téléchargement (96 s) et la préparation du disque (1 à 2 min) deviennent le chemin critique.
- Les secrets de l'exécution sont bien ceux que la cible présente. Le clone répond d'abord avec le certificat de l'image, que l'attente refuse (« certificate is not valid »). Il passe ensuite au certificat de l'exécution, et les trois cas de `TestRDPWindows_CredSSP` passent : le mot de passe de l'exécution est accepté, un mauvais mot de passe est refusé, et l'épinglage d'un imposteur s'arrête avant tout octet CredSSP.
- Construire l'image prend 15 min, une fois par semaine ou par changement, dans `openbastion/iso-windows`.
- **Pas encore fait** :
  - le test qui échoue si l'image contient `rdp.pfx`, un mot de passe connu ou un fichier du partage d'une exécution ;
  - les étapes navigateur et d'enregistrement sur le clone ;
  - Windows Server 2019 ;
  - l'extension aux jobs de la matrice.

**Mise en œuvre** (6 décembre 2026)

- **Qui clone** : dans la matrice, les cibles sans session et au clavier en-US, pour chaque version qui a une ligne dans `base-image.ref` : 2022 en 16 et en 32 bpp, puis 2019. La profondeur se pose au démarrage du clone (`run-setup.ps1`, même stratégie que `rdp-setup.ps1`). La session ouverte à la console et le clavier fr-FR se font pendant l'installation : ces deux jobs restent installés. Avec Kerberos et l'hôte RDS, ce sont eux qui prouvent encore à chaque exécution le chemin d'installation de `oem/`.
- **Aucun secret dans l'image** :
  - `TestWindowsPrepare_TheBaseImageGetsNoSecret` exige qu'une base ne mette dans `oem/` ni certificat, ni mot de passe de certificat, ni le mot de passe de l'installation ;
  - `TestWindowsPrepare_EachCloneGetsItsOwnSecrets_OnTheShareAlone` exige que chaque clone reçoive des secrets neufs, sur le partage seulement ;
  - le job vérifie, une fois la cible prête, que le clone a retiré ses secrets du partage.
  - L'intérieur du disque n'est pas analysé. Le mot de passe aléatoire de la construction peut y subsister dans des blocs libérés ; il ne sert plus, puisque chaque clone pose le sien avant de se dire prêt.
- **Écart avec le point 2** : la reconstruction est hebdomadaire et à la demande (`build.yml`, avec la version et le commit). Un changement de `oem/`, de l'ISO ou de dockur ne la déclenche pas encore tout seul ; la nouvelle empreinte s'épingle par une PR du dépôt principal. L'empreinte de l'ISO portée par l'image est mesurée sur le fichier que dockur a téléchargé.
- **Un clone qui ne se dit pas prêt** (7 décembre 2026) : sur 2019, un clone a présenté le certificat épinglé, puis n'a jamais écrit `rdp-ready.txt`, et le job a attendu 67 min (#414). `run-setup.ps1` écrit maintenant son journal dans `rdp-events`, que la boucle d'export copie vers le partage et que la CI garde quand un job échoue : chaque étape, et l'erreur qui l'arrête. Un clone qui présente le certificat sans être prêt arrête l'attente au bout de 10 min (`RDP_WINDOWS_READY_GRACE`). Ce délai court depuis la première présentation du certificat, qui peut disparaître le temps du redémarrage du service. Une installation complète n'est pas bornée ainsi : sur un contrôleur de domaine, le certificat peut précéder de loin la tâche qui déclare la cible prête.
- **Les versions** : `base-image.ref` donne une ligne par version, et `TestWindowsImage_TheRepositorysPinsAreWellFormed` vérifie sa forme. Une version sans ligne est installée par chaque exécution, comme avant.

**Alternatives écartées**

- **Un instantané de la machine en marche** (QEMU `savevm`) : il garderait la mémoire de Windows, donc les secrets de la session qui l'a produit. C'est contraire au point 4.
- **Partager une machine Windows entre les jobs** : un job hériterait de l'état d'un autre, et une machine perdue ferait tomber plusieurs jobs (ADR-0071).
- **Un runner auto-hébergé avec Windows installé** : une machine permanente à durcir et à mettre à jour, hors du périmètre actuel de la CI.

**Conséquences si elle est acceptée**

- Un workflow de construction d'image, hebdomadaire et à chaque changement de `oem/`, de l'ISO ou de dockur.
- `rdp-setup.ps1` est scindé en deux : la partie de base, exécutée à la construction, et la partie par exécution, exécutée au démarrage. Le test d'attente vérifie toujours le certificat de l'exécution.
- Un test qui échoue si l'image contient `rdp.pfx`, un mot de passe connu ou un fichier du partage d'une exécution.
- ADR-0171 (le cache de l'ISO) ne sert plus qu'à la construction de l'image, plus à chaque job.
- Un dépôt privé `openbastion/iso-windows`, son workflow de construction, et un paquet privé dont seul le dépôt principal a la lecture.
- Un test du dépôt principal qui échoue si l'image n'est pas référencée par son empreinte.
- Le coût du stockage du paquet privé, au-delà de ce que le plan de l'organisation inclut. Le téléchargement depuis Actions n'est pas facturé.

**Mise à jour d'implémentation — session console runtime (21 décembre 2026)**

La session console n'est plus une raison de conserver le chemin d'installation à chaque run. Le profil Windows Server 2022, 16 bpp, en-US clone désormais l'image préinstallée ; `prepare.sh` transmet `session=console` dans le partage éphémère. Le démarrage runtime suit deux phases :

1. Au premier démarrage, `run-setup.ps1` consomme le mot de passe propre au run, installe le certificat épinglé et redémarre `TermService`. Pour `session=console`, il configure ensuite `AutoAdminLogon` avec ce mot de passe, `AutoLogonCount=1`, puis redémarre Windows.
2. Au second démarrage, la même tâche attend que WTS expose la station `Console` et que Notepad soit présent dans cette session. Elle désactive `AutoAdminLogon`, supprime `DefaultPassword` et `AutoLogonCount`, vérifie le certificat lié à `RDP-Tcp`, `TermService` et TCP 3389, puis seulement écrit `rdp-ready.txt`.

Le secret n'est donc ni dans l'image, ni dans un artefact : il ne vit que dans le partage par run, la mémoire du script et le registre Winlogon de la VM éphémère jusqu'à l'ouverture du bureau. Le nettoyage des sessions laissées par les sondes d'isolation accepte désormais `logoff-exclude-console` : il ferme les sessions RDP de sonde sans fermer la session opérateur que les tests doivent reprendre. Le clavier fr-FR reste un profil d'installation et utilise toujours une image dédiée.

Cette évolution conserve les exigences de l'ADR : image immuable, secret propre à chaque run, readiness après vérification du listener et aucun état utilisateur partagé entre jobs. Elle doit être validée par le rebuild des images runtime et le parcours RDP complet sur runner GitHub avant d'être considérée comme terminée.
