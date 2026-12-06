# ADR-0171 — La CI Windows garde le média d'installation entre deux exécutions, épinglé par son empreinte

**Statut** `Accepté` · 6 décembre 2026 · d'abord rejeté le 6 décembre 2026 (« Go : ferme #404 ») sur la mesure ci-dessous, puis accepté le même jour par le propriétaire du projet (« Mettre en cache les éléments immuables : notamment l'ISO, avec vérification d'intégrité »). Étendu aux outils Protobuf (point 8).

**La mesure, et ce qu'on en attend** : le téléchargement de l'ISO prend **environ une minute**. Mesuré le 6 décembre 2026 sur le job 2022 fr-FR de #404, avec l'attente instrumentée de #403 :

| Heure (UTC) | Phase |
|---|---|
| 10:16:35 | ISO demandée à Microsoft, `storage` à 0,0 Go |
| 10:17:44 | ISO téléchargée (4,8 Go), Windows démarré |
| 10:18 à 10:21 | Installation, `storage` de 10,2 à 13,1 Go |
| 10:22:21 | Cible prête |

Lire 5 Go dans le cache d'Actions et en vérifier l'empreinte coûte aussi du temps. Le gain net de l'ISO en cache est donc **petit, peut-être nul**. Ce que le cache apporte sûrement : chaque job ne dépend plus du serveur de Microsoft, ni de ses lenteurs ou de ses refus, et l'ISO utilisée est toujours celle qui est épinglée. Le gain sera mesuré sur deux exécutions manuelles, l'une qui écrit le cache, l'autre qui le lit.

**Contexte**

- **Ce que fait chaque job Windows** (`.github/workflows/windows-rdp.yml`, ADR-0071) : dockur/windows 6.06 installe Windows Server sans surveillance, sur un disque neuf. Avant cela, il télécharge l'ISO d'évaluation chez Microsoft : 5 044 094 976 octets pour 2022, 5 296 713 728 pour 2019. Sept jobs par exécution, dont six sur 2022 ; chacun télécharge son ISO.
- **Ce que dockur réutilise** (lu dans `src/install.sh` à la v6.06) : si `/storage/win2022-eval.iso` existe et n'est pas vide (`hasImage`), il ne télécharge rien. L'ISO n'est pas modifiée ; le fichier de réponse va dans un `setup.img` à part, et l'ISO est remise à sa place après l'installation.
- **Ce que dockur vérifie** : `src/define.sh` publie un SHA-256 et une taille par édition. `src/mido.sh` (`verifyFile`) ne compare l'empreinte que si `VERIFY` est activé, et il ne l'est pas par défaut. Une ISO déjà présente n'est jamais vérifiée.
- **Le budget de cache** : 10 Go par dépôt par défaut ; 1,3 Go utilisés le 6 décembre 2026. Les deux ISO ensemble (10,3 Go) n'y tiennent pas. Une entrée qui n'a pas servi depuis 7 jours est évincée.

**Décision**

1. **Seule l'ISO de Windows Server 2022 est gardée**, dans le cache d'Actions. Elle sert six jobs sur sept. Celle de 2019 continue d'être téléchargée.
2. **L'ISO gardée est épinglée dans le dépôt** (`test/integration/testdata/rdp/windows/iso.sha256`) : le SHA-256 et la taille que dockur 6.06 publie. Changer l'épinglage est un changement relu, comme le passage à une autre version de dockur.
3. **Elle n'entre dans la machine que si elle est exactement l'ISO épinglée** (`iso.sh place`). Une entrée de cache différente, même de la bonne taille, est écartée et supprimée, avec un avertissement ; dockur télécharge alors, comme avant.
4. **Elle n'entre dans le cache que si elle est exactement l'ISO épinglée** (`iso.sh keep`), et seulement après l'arrêt de Windows. Un téléchargement différent n'est jamais gardé.
5. **Seules les exécutions planifiées et manuelles écrivent le cache**, jamais une pull request. Le cache d'une PR n'est lisible que par elle, et une seconde copie de 5 Go évincerait la première. Les PR lisent celui de `main`, que l'exécution du lundi rafraîchit chaque semaine.
6. **Le cache ne fait jamais échouer un job** : un fichier absent, faux ou non gardé coûte un téléchargement, rien de plus.
7. **La clé** porte la version et les 16 premiers chiffres de l'empreinte (`windows-iso-2022-3e4fa6d8507b5548`). Un nouvel épinglage donne une nouvelle clé, et l'ancienne entrée s'éteint seule.

8. **Les outils Protobuf sont gardés eux aussi** (`buf`, `protoc-gen-go`, `protoc-gen-go-grpc`). Ils étaient compilés depuis leurs sources à chaque job : 3 min 15 s le 6 décembre 2026. La clé porte la version de Go et les trois versions que le `Makefile` épingle ; un changement de l'une d'elles les recompile. Ils sont exécutés par la CI : la confiance est celle du cache de compilation de Go que `setup-go` garde déjà, écrit par les seuls workflows du dépôt. Aucune empreinte n'est épinglée pour eux.

**Ce que cela ne change pas** : l'installation elle-même (environ dix minutes, à chaque job), le disque neuf à chaque exécution, et la confiance accordée à Microsoft. L'ISO vient toujours de l'URL que dockur choisit ; le cache n'ajoute aucune source, et l'épinglage resserre la confiance au lieu de l'élargir.

**Alternatives écartées**

- **Garder le disque installé** (une image de Windows prête) : bien plus rapide, mais 40 Go hors budget de cache. Surtout, chaque job ne partirait plus d'une installation neuve, et c'est elle qui prouve la configuration de `oem/`.
- **Un miroir ou un artefact de l'ISO** : une source de plus à protéger, et un artefact expire en 90 jours au plus.
- **Se fier à `VERIFY=Y` de dockur** : il vérifie au téléchargement, pas l'ISO qu'on lui donne déjà en place. Il faut de toute façon vérifier nous-mêmes ce que le cache rend.
- **Garder aussi l'ISO 2019** : 10,3 Go à deux, au-delà des 10 Go ; elles s'évinceraient l'une l'autre.

**Conséquences**

- Sur une entrée trouvée : 5 Go lus depuis le cache au lieu de Microsoft, et un SHA-256 calculé (quelques dizaines de secondes). Le gain net reste à mesurer (voir plus haut).
- Sur une exécution planifiée ou manuelle sans entrée : ajouter 5 Go au cache coûte une ou deux minutes à chaque job 2022. Le premier écrit, les autres sont refusés sans erreur.
- Si Microsoft change le fichier derrière l'URL, l'ISO n'est plus gardée, et un avertissement le dit à chaque exécution. On met à jour l'épinglage avec dockur.
- **Preuves** : `test/integration/windows_iso_test.go` exécute `iso.sh` sur des fichiers créés pour le test, sous un épinglage de test. Il prouve que :
  - l'ISO épinglée va du cache au stockage et revient ;
  - une entrée qui n'est pas l'ISO épinglée (même taille, ou tronquée) n'est jamais placée ;
  - un téléchargement qui n'est pas l'ISO épinglée n'est jamais gardé ;
  - une version non épinglée n'a pas de clé et ne fait rien échouer.
  Quatre mutations sont tuées. La cinquième, retirer le contrôle de taille, est équivalente : l'empreinte suffit, la taille évite seulement de calculer l'empreinte d'un fichier visiblement faux.
