# ADR-0174 — La CI ne rejoue pas la vérification pour un changement de documentation seule

**Statut** `Accepté` · 7 décembre 2026, sur instruction du propriétaire du projet (« Il n'est pas nécessaire de faire tourner la CI pour (ils devraient être exclus) : docs/, .agents/, NOTES_SANDBOX.md »)

**Contexte**

- La CI (ADR-0047, ADR-0077) rejoue toute la vérification à chaque pull request et chaque push sur `main` : Go, `-race`, intégration sur processus réels, PostgreSQL, pile docker-compose, Admin UI, vulnérabilités, images. Une exécution prend de l'ordre de vingt minutes de machine, quel que soit le changement.
- Une part des pull requests ne touche que la documentation : un ADR proposé puis accepté (#417), une note de `NOTES_SANDBOX.md`, une règle de `.agents/`. Aucune construction, aucun test, aucune image ne lit ces fichiers ; leur vérification complète ne prouve rien de plus que celle du commit précédent.
- **Ce qui lit ces fichiers** (relevé sur `main`) : seul `make license-check` (`scripts/check-license-metadata.sh`), lancé par le workflow Containers, lit `docs/api/rest/openapi.yaml`, `.agents/settings/project.yaml`, `docs/licensing/skills-provenance.json` et `.agents/skills/`. Les tests Go citent `docs/api/rest/openapi.yaml` dans leurs commentaires, sans le lire.
- La règle de `main` exige le contexte `Required checks` (et DCO). Un workflow qui ne se lance pas (`paths-ignore`) ne publie pas ce contexte : la pull request resterait bloquée. La porte doit donc toujours s'exécuter, et savoir pourquoi les workflows ont été ignorés.

**Décision**

1. **Un job `Changes`**, premier de `ci.yml`, classe le changement par `.github/scripts/ci-scope.sh` :
   - `code=false` si et seulement si **chaque** chemin du diff (`git diff --name-only -z --no-renames base...head`) est sous `docs/`, sous `.agents/`, ou est `NOTES_SANDBOX.md` à la racine ;
   - `code=true` dans tous les autres cas, et pour tout ce qui ne s'établit pas : un événement autre qu'une pull request ou un push sur une branche (le contrôle hebdomadaire des vulnérabilités, un lancement manuel), un tag (une release), une base absente ou nulle, un diff qui échoue, un diff vide.
   - `--no-renames` : un fichier déplacé compte pour ses deux chemins. Déplacer du code dans `docs/` est un changement de code.
   - Le job lance d'abord le test du classement (`test-ci-scope.sh`, sur un vrai dépôt git).
2. **Les sept workflows requis** (Go, intégration, docker-compose, PostgreSQL, frontend, sécurité, images) ne s'exécutent que si `code=true`.
3. **Un job `Documentation`** s'exécute si `code=false` : `make license-check`, le seul contrôle qui lit ces fichiers, que Containers n'exécute plus dans ce cas.
4. **La porte `Required checks`** (ADR-0077) reste le contrat de la règle de `main`, toujours exécutée, toujours fail-closed :
   - `Changes` doit avoir réussi ;
   - `code=true` : chaque workflow requis doit avoir réussi, comme avant ;
   - `code=false` : chaque workflow requis doit avoir été **ignoré**, et `Documentation` doit avoir réussi ;
   - toute autre valeur de `code`, ou un résultat absent : échec.
5. **Hors de cette décision** : les workflows hors de la porte (Windows RDP, fuzz) gardent leurs propres filtres de chemins ; DCO reste exigé sur tout commit.

**Conséquences**

- (+) Une pull request de documentation seule passe la porte en quelques dizaines de secondes, sans occuper les machines de CI.
- (+) La règle de `main` ne change pas : un seul contexte requis, `Required checks`, qui échoue si un workflow ignoré ne l'est pas pour la bonne raison.
- (+) Le seul contrôle qui lit la documentation continue de la vérifier.
- (−) **ADR-0077 est amendé** : « un job ignoré ne peut pas être masqué par le job de synthèse » devient « un job ignoré n'est accepté que si `Changes` a établi un changement de documentation seule, et alors tous doivent l'être ».
- (−) Un fichier de `docs/` ou de `.agents/` qu'un test, une construction ou une image se mettrait à lire n'est plus vérifié par la CI quand il change seul. Celui qui ajoute une telle lecture retire ce chemin de la liste, ou ajoute le contrôle au job `Documentation`. Le relevé du contexte est à refaire à ce moment.
- (−) Un lien cassé, un tableau mal formé dans la documentation ne sont pas vérifiés : ils ne l'étaient pas non plus avant.
- (−) La CI d'un push documentaire sur `main` est ignorée de même ; le contrôle hebdomadaire, lui, rejoue tout.

**Alternatives envisagées**

- **`paths-ignore` sur `ci.yml`** : écarté. Le workflow ne se lance pas, `Required checks` n'est jamais publié et la pull request reste bloquée par la règle de `main`.
- **Un filtre de chemins dans chaque workflow appelé** : écarté. La porte verrait des résultats `skipped` sans savoir pourquoi, et devrait les accepter sans condition, ce qui ouvre la porte à un job ignoré par erreur.
- **Une action tierce de détection de chemins** (`dorny/paths-filter`) : écarté. Dépendance nouvelle dans la chaîne d'approvisionnement de la CI pour vingt lignes de bash testées.
- **Exclure aussi `README.md` ou d'autres fichiers Markdown** : différé. La demande nomme trois emplacements ; les autres se discutent à part.

**Mise en œuvre**

- `.github/scripts/ci-scope.sh` et son test `test-ci-scope.sh` (29 cas : chaque emplacement, leurs voisins trompeurs — `docs.md`, `docsx/`, `NOTES_SANDBOX.md` dans un sous-répertoire ou `NOTES_SANDBOX.md.orig` —, les déplacements dans les deux sens, un nom contenant un saut de ligne, les événements, le tag, les bases absente, nulle, inconnue ou en forme d'option).
- `.github/scripts/required-checks.sh` et `test-required-checks.sh` : les deux voies, chaque résultat inattendu de chaque workflow dans chaque voie, un résultat absent, `Changes` en échec, `Documentation` en échec ou absent, une valeur de `code` inconnue.
- Mutations : 13 sur 15 tuées. Les deux survivantes retirent un refus (base nulle, diff en échec) que le refus suivant, « le diff ne liste aucun fichier », couvre aussi : elles sont redondantes, gardées par défense en profondeur.

**Références**

- [ADR-0077 — Modulariser les workflows derrière une porte de validation stable](0077-modulariser-les-workflows-github-actions-derriere-une-porte-de-validation-stable.md)
- [ADR-0047 — Une CI GitHub Actions qui rejoue la vérification complète](0047-une-ci-github-actions-qui-rejoue-la-verification-complete.md)
