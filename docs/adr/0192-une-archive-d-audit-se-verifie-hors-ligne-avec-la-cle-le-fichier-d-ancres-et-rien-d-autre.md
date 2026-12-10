# ADR-0192 — Une archive d'audit se vérifie hors ligne, avec la clé, le fichier d'ancres et rien d'autre

**Statut** `Accepté` · 10 décembre 2026 · Accepté par Bony Kiss le 10 décembre 2026 (« Oui, ADR-0192 accepté ») · met en œuvre le point 10 d'ADR-0032 (« une archive se vérifie hors ligne avec la clé […] (un outil, incrément suivant) ») et referme la limite correspondante de `docs/security/known-limitations.md`.

**Contexte** — Depuis ADR-0032, les mois anciens de la chaîne d'audit quittent la base. Ils deviennent des archives `audit-AAAA-MM.jsonl`, et un point de contrôle sous la clé de chaîne, ajouté au fichier d'ancres, se porte garant de chacune. Seul l'Audit Service en marche savait relire et vérifier ces archives, pour ses projections (ADR-0112, ADR-0160). Il le faisait à travers `readVerifiedArchives`, qui exige sa configuration complète et une base.

Un auditeur, ou un tribunal, qui reçoit une copie des archives et du fichier d'ancres n'avait donc aucun outil pour les vérifier. Il ne pouvait pas non plus vérifier une archive dont les précédentes avaient été détruites à la fin de leur durée légale.

Constat en relisant cette lecture : elle ne comparait pas les ancres couvertes par une archive à ses événements. Elle comptait la couverture, sans vérifier le MAC de chaque ancre ni le hash qu'elle a ancré.

**Décision**

1. **Une sous-commande du binaire de l'Audit Service** :

   ```sh
   AUDIT_CHAIN_KEY_HEX=… [AUDIT_CHAIN_PREVIOUS_KEYS_HEX=…] \
     audit-service verify-archive --anchors /chemin/anchors.jsonl --dir /chemin/archives [--archive audit-2025-01.jsonl]
   ```

   Sans `--archive`, l'outil vérifie toutes les archives que nomme un point de contrôle ; avec ce drapeau, seulement celle-là. Le code de sortie vaut 0 si tout ce qui était demandé s'est vérifié. Sinon, l'outil affiche le refus et sort avec le code 1. Il n'écrit une ligne `verified …` que pour un succès complet : jamais pour une partie.

2. **Les clés viennent de l'environnement**, sous les mêmes variables que le service, jamais des arguments : les autres utilisateurs de l'hôte peuvent lire les arguments d'un processus. Un refus ne répète jamais la valeur d'une clé.

3. **Lecture seule, sans base de données ni réseau** :
   - le fichier d'ancres est lu sans être créé ni ouvert en écriture (`ReadAnchorFile`) ;
   - un fichier absent est un refus ;
   - une copie sur un support en lecture seule se vérifie.

4. **Ce qui est vérifié** :
   - **La série des points de contrôle** : chacun est authentique sous une clé détenue, et chacun suit le précédent (`startOfChain`).
   - **Chaque archive demandée, contre son point de contrôle et le point précédent seulement** :
     - octets exacts (SHA-256), nombre d'événements et bornes ;
     - mois civil, qui doit suivre celui du point précédent (lu dans son nom, que couvre son MAC) ;
     - chaîne de hash depuis le `last_hash` du point précédent, sous des clés détenues ;
     - et, nouveau, **les ancres qu'elle couvre** : chacune authentique, nommant un événement de l'archive avec le hash ancré, dans l'ordre de la chaîne, et l'ancre suivante ne nommant aucun de ses événements.

   Une archive se vérifie sans les archives précédentes : celles qu'on a détruites à la fin de leur durée légale ne manquent pas.

5. **Une seule fonction pour le service et pour l'outil** (`verifyArchive`). `readVerifiedArchives`, qu'utilisent les projections du service, passe par elle. Le service et l'outil ne peuvent pas diverger. Le service y gagne le contrôle des ancres couvertes.

**Conséquences**

- (+) Mesuré, tests d'application sur de vrais fichiers (archiveur et fichier d'ancres réels) :
  - les deux archives se vérifient, puis février seul, y compris après la destruction de janvier ;
  - aucun fichier n'est modifié ;
  - sont refusés : un événement archivé réécrit, un événement retiré, un point de contrôle retiré de la série, un compteur de point de contrôle changé, une ancre réécrite, une clé étrangère, une archive qu'aucun point ne nomme, un fichier d'ancres sans point de contrôle ;
  - sont refusés aussi, en boîte blanche sur `verifyArchive`, ce que seul un détenteur de la clé pourrait écrire : une ancre au MAC valide mais au hash d'un autre état de l'événement, deux ancres hors de l'ordre de la chaîne, un point de contrôle qui couvre moins d'ancres qu'il n'en contient, un mois précédent postérieur, une version de hash qui reculerait.
- (+) **Mutations : 11 sur 11 tuées** sur `archive_verify.go`. Quatre survivaient d'abord :
  - trois ont fait écrire des tests (ancre suivante, ordre des mois, version précédente) ;
  - la quatrième a montré qu'un contrôle était redondant avec `startOfChain` : je l'ai retiré.
  
  Sur la sous-commande, deux mutations sont tuées : le fichier d'ancres ouvert en écriture (il était créé), et la clé non exigée.
- (+) Mesuré sur le vrai binaire, avec des archives et un fichier d'ancres en lecture seule :
  - `verified` pour les deux archives, sortie 0 ;
  - février seul vérifié après le retrait de janvier ;
  - une ligne de janvier réécrite donne un refus (SHA-256) et la sortie 1 ;
  - une clé étrangère donne un refus et la sortie 1.
- (+) Mesuré sur processus réels, avec PostgreSQL (`TestPostgresFlow_OldMonthsAreArchived…`, nouveau sous-test) :
  - les archives que le vrai Audit Service vient d'écrire se vérifient par `audit-service verify-archive`, lancé avec pour seul environnement `AUDIT_CHAIN_KEY_HEX` ;
  - une copie où février est réécrit est refusée, avec la sortie 1 ;
  - rouge sans la sous-commande : « unknown flag: --anchors ».
- (+) Les tests existants de l'archivage et des projections passent inchangés à travers la fonction commune.
- (−) Qui détient la clé peut toujours écrire un point de contrôle et une archive cohérents : même limite qu'ADR-0028 et ADR-0032. L'outil prouve l'accord avec la clé, pas l'absence d'un détenteur malveillant.
- (−) L'outil vérifie les archives, pas la partie de la chaîne encore en base, que vérifie `verify-chain`. Il ne dit pas non plus qu'une archive manque. Une archive absente est un refus en mode « toutes », mais rien n'est signalé en mode « une seule ».
- (−) Un refus commence par « archiving refused », la sentinelle commune aux refus d'archive : le libellé est celui du service.
- (−) La lecture d'une archive est bornée à 256 Mio, comme pour le service.

**Alternatives envisagées**

- **Un binaire à part** (`audit-verify`) : une image et un paquet de plus à publier et à signer. La sous-commande réutilise le binaire déjà livré, dans l'image distroless, sans shell. Écarté.
- **Les clés en argument** : visibles des autres utilisateurs de l'hôte (`/proc/<pid>/cmdline`). Écarté.
- **Une route de l'Audit Service** : exige le service en marche et sa base, c'est-à-dire précisément ce qu'une vérification hors ligne veut éviter. Écarté.
- **Garder une logique distincte pour l'outil** : deux vérificateurs qui peuvent diverger, et le service n'aurait pas gagné le contrôle des ancres couvertes. Écarté.
