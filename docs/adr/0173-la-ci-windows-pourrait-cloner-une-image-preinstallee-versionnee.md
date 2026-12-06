# ADR-0173 — La CI Windows pourrait démarrer d'une image préinstallée, versionnée et maîtrisée, clonée pour chaque job

**Statut** `Proposé` · 6 décembre 2026 · étude demandée par le propriétaire du projet le 6 décembre 2026. `Accepté` seulement avec son go, cité avec sa date, après réponse aux deux questions de la section « À décider ».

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
5. **Le contrôleur de domaine Kerberos et l'hôte de session RDS restent installés à neuf.** Une image de contrôleur de domaine figerait la clé `krbtgt` et les secrets du domaine d'une exécution à l'autre. Les re-générer au démarrage reviendrait à refaire la promotion. Les licences RDS sont liées à l'installation du rôle. Seuls les cinq jobs de la matrice clonent l'image.

**Gain attendu, non mesuré**

L'installation (environ 5 min) serait remplacée par la récupération et la décompression de l'image (8 à 9 Go, peut-être 4 à 6 Go compressés), un démarrage de Windows, puis la tâche de démarrage. L'ordre de grandeur est de 2 à 4 min gagnées par job de la matrice, davantage pour 2019. **À mesurer sur un prototype avant toute décision.** Une partie du gain pourrait être reperdue dans le transfert de l'image.

**À décider (le propriétaire)**

1. **La licence** : l'ISO d'évaluation de Windows Server est fournie par Microsoft pour évaluation, sous ses conditions. Garder un disque installé, même dans un registre privé de l'organisation, revient à stocker et redistribuer une copie installée du logiciel de Microsoft. Est-ce compatible avec ces conditions ? La question est juridique, pas technique, et la politique de licence du projet demande de s'arrêter ici.
2. **Le lieu de stockage** :
   - **le cache d'Actions** : gratuit, mais 10 Go en tout, déjà occupés à moitié par l'ISO, et évincé après 7 jours sans usage ;
   - **un paquet privé GHCR** (artefact OCI) : plus de place, mais facturé au volume et au transfert, et c'est bien une redistribution au sens de la question 1 ;
   - **un stockage hors GitHub** : un service et des identifiants de plus à protéger.

**Alternatives écartées**

- **Un instantané de la machine en marche** (QEMU `savevm`) : il garderait la mémoire de Windows, donc les secrets de la session qui l'a produit. C'est contraire au point 4.
- **Partager une machine Windows entre les jobs** : un job hériterait de l'état d'un autre, et une machine perdue ferait tomber plusieurs jobs (ADR-0071).
- **Un runner auto-hébergé avec Windows installé** : une machine permanente à durcir et à mettre à jour, hors du périmètre actuel de la CI.

**Conséquences si elle est acceptée**

- Un workflow de construction d'image, hebdomadaire et à chaque changement de `oem/`, de l'ISO ou de dockur.
- `rdp-setup.ps1` est scindé en deux : la partie de base, exécutée à la construction, et la partie par exécution, exécutée au démarrage. Le test d'attente vérifie toujours le certificat de l'exécution.
- Un test qui échoue si l'image contient `rdp.pfx`, un mot de passe connu ou un fichier du partage d'une exécution.
- ADR-0171 (le cache de l'ISO) ne sert plus qu'à la construction de l'image, plus à chaque job.
