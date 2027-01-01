# ADR-0228 — Les politiques de commande SSH sont un garde-fou appliqué par le proxy ; une ligne qu'il ne sait pas lire est refusée

**Statut** `Accepté` · proposé et accepté le 25 décembre 2026 par le propriétaire du projet (« Accepter ADR-0228 »), avec les quatre propositions de fin de document ; **incréments (a) et (b) mis en œuvre le même jour**, voir la fin du document · catégorie : Proxy SSH

**Contexte** — GAP-020 : OpenBastion enregistre les commandes SSH, mais n'en arrête aucune. Une erreur de frappe sur un compte `root` part vers la cible. Relevé dans le code et mesuré le 25 décembre 2026 :

- **Le proxy ne voit que des touches.** Il reconstruit la ligne comme un éditeur simple (`pkg/proxycore/recording_tap.go`) et ignore les autres touches. Comparé à un vrai bash 5.2 dans un pseudo-terminal :

  | Geste de l'opérateur | Le proxy lit | bash exécute |
  |---|---|---|
  | ligne tapée, puis Entrée | la ligne | la même |
  | complétion par Tab | `tou A3` | `touch A3` |
  | curseur déplacé, puis insertion | `ouch A5t` | `touch A5` |
  | rappel de l'historique | rien | la commande rappelée |
  | certaines touches d'édition de bash (coller le texte effacé, valider sans Entrée) | rien | la commande |

  Une politique posée sur cette lecture se contournerait donc par une flèche du clavier.
- **Interrompre ne suffit pas à annuler une ligne déjà envoyée.** Les caractères partent vers la cible à mesure de la frappe ; seule l'Entrée peut être retenue. Avec Ctrl-C, un shell qui ignore ce signal garde la ligne et l'exécute à l'Entrée suivante. Effacer la ligne (Ctrl-U) fonctionne, sauf si le curseur a été déplacé.
- **Il n'y a pas de commande `exec` à classer** : le proxy les refuse déjà toutes, sauf `scp` et `rsync` dans leur grammaire fermée (ADR-0038, ADR-0082).
- **Un analyseur shell existe** : `mvdan.cc/sh/v3` v3.15.0, BSD-3-Clause, en Go. Il trouve `rm` dans `ls; rm x`, `echo $(rm x)` ou `f(){ rm x; }`. Une ligne ordinaire prend environ 4 µs ; la pire des lignes hostiles essayées (8 Kio, la borne du proxy), 14 ms. Son paquet `syntax` ne tire aucun autre module.

ADR et invariants touchés : ADR-0008, ADR-0009, ADR-0067, ADR-0117, ADR-0138, ADR-0204. Aucun n'est assoupli.

**Décision**

1. **C'est un garde-fou, pas une frontière de sécurité.** Il arrête les erreurs et rend visible ce qui est sensible. Un opérateur décidé le contourne : un script déposé par SFTP, un alias, un éditeur, un interpréteur. L'écran d'administration et la documentation le disent en ces termes. Ce qui doit être impossible se retire au compte, sur la cible.
2. **La politique appartient au compte SSH**, comme celle des tunnels (ADR-0204). Elle est vide par défaut, et rien ne change alors. Elle contient au plus 64 règles et une issue par défaut, `allow` ou `deny` :
   - une règle nomme un programme et, si besoin, ses premiers mots : `reboot`, `systemctl stop` ;
   - son issue est `allow`, `alert`, `review` ou `deny` ;
   - si plusieurs règles ou plusieurs commandes d'une ligne s'appliquent, **l'issue la plus sévère l'emporte**. Avec `deny` par défaut, la politique devient une liste de commandes permises.
3. **Le proxy juge chaque ligne validée, avant de transmettre l'Entrée**, par analyse syntaxique :
   - il juge chaque commande de la ligne : enchaînements, tubes, substitutions, fonctions ;
   - il regarde à travers une liste fermée de lanceurs (`sudo`, `env`, `xargs`, `nohup`…) et dans `bash -c '…'` quand le texte est écrit en clair ;
   - il compare le nom sans son chemin ni ses guillemets : `/bin/rm`, `'rm'` et `r\m` sont `rm` ;
   - une construction sur plusieurs lignes est jugée entière, à la ligne qui la termine.
4. **Une politique qui contient `deny` ou `review` est dite bloquante, et change le terminal** :
   - **les touches que le proxy ne sait pas suivre ne sont pas transmises** : Tab, flèches, historique, déplacement du curseur. Un signal sonore le dit. Restent la frappe, le retour arrière, Ctrl-C, Ctrl-D, Ctrl-U et Ctrl-W ;
   - **une ligne illisible est refusée** : syntaxe invalide, nom de commande calculé (`$X`), `eval` ou `bash -c` d'un texte calculé, ligne de plus de 8 Kio ;
   - les programmes plein écran et les consoles interactives (`vi`, `less`, `mysql`, `python`) deviennent donc inutilisables sur ce compte. C'est le prix d'un refus qui tienne.
5. **Une politique qui n'a que des `alert` ne gêne personne** : toutes les touches passent. Une ligne modifiée par une touche non suivie passe aussi, mais la session porte alors, une seule fois, l'événement `session.command_unverified` : l'auditeur sait que les alertes de cette session ne sont pas complètes.
6. **Un refus n'interrompt pas la session.** L'Entrée n'est pas transmise, la ligne est effacée chez la cible par Ctrl-U (suivi de Ctrl-C dans une construction sur plusieurs lignes), et l'opérateur lit la règle qui a refusé. Dans un collage, les lignes qui suivent un refus sont abandonnées. Le point 4 garantit que le curseur est en fin de ligne.
7. **Une saisie à une invite de mot de passe est jugée par les règles, mais jamais dite illisible.** Le proxy ne peut pas distinguer une vraie invite d'une fausse affichée par l'opérateur. La saisie reste enregistrée comme masquée ; un refus à cette invite ne cite que la règle.
8. **Une ligne `review` attend une autre personne** :
   - l'opérateur voit l'attente et peut l'abandonner par Ctrl-C ; le reste de sa frappe est ignoré ;
   - l'approbateur suit les règles d'ADR-0067 : un droit donné par une politique, et jamais le demandeur ;
   - sans décision en 5 minutes, ou si un service nécessaire manque, la ligne est refusée. Si la session se termine, la demande est annulée ;
   - l'approbation vaut pour cette ligne exacte, une seule fois. Le proxy passe par le Session Broker, qui s'adresse au Workflow Service : le proxy ne gagne aucun nouvel interlocuteur.
9. **Enregistrer puis agir, comme aujourd'hui.** Toute ligne, refusée ou non, est d'abord acquittée par le Command Recorder (ADR-0008). `alert`, `deny` et `review` écrivent ensuite `session.command_alerted`, `session.command_refused` ou `session.command_review_*`, avec le rang de la règle et le programme, **jamais la ligne**, qui peut contenir un secret. Si l'Audit Service est muet, une ligne en `alert` n'est pas transmise. Ces événements alimentent les alertes de session (ADR-0117).
10. **La politique est figée à la connexion.** Le Broker la lit au Vault et la remet au proxy avec le ticket. S'il ne peut pas la lire, ou si le proxy choisi ne sait pas l'appliquer, la connexion est refusée. Une modification vaut pour les connexions suivantes.
11. **Le break-glass n'y échappe pas.** Il déroge à l'enregistrement quand le recorder est en panne, à rien d'autre (ADR-0009).
12. **Administration** : `PUT /vault/accounts/{id}/command-policy`, sous un droit propre (`vault:account:command-policy`), écrit à l'audit avant d'avoir effet. Un compte d'un autre protocole que SSH est refusé (`400`).

```mermaid
flowchart TD
    L["Ligne validée"] --> R["Acquittée par le Command Recorder"]
    R --> P{"Analyse et règles"}
    P -->|allow| T["Entrée transmise"]
    P -->|alert| A["Événement d'audit"] --> T
    P -->|review| W{"Une autre personne, 5 min"}
    W -->|approuvée| T
    W -->|refusée, expirée, panne| D
    P -->|deny ou illisible| D["Ligne effacée, refus dit et audité"]
```

**Mise en œuvre, en trois incréments**

| Incrément | Contenu | Preuve attendue |
|---|---|---|
| (a) | Vault, Broker, proxy : `allow`, `alert`, `deny` ; `review` est refusé à l'enregistrement de la politique | vrai bash derrière le proxy : chaque ligne du tableau de contexte est refusée ou jugée telle qu'exécutée ; aucune ligne refusée ne s'exécute à l'Entrée suivante ; fuzzing de l'analyse |
| (b) | Admin UI : la politique d'un compte, avec l'essai d'une ligne avant d'enregistrer | l'essai et le proxy donnent la même réponse, par le même code |
| (c) | `review`, contrats détaillés écrits d'abord | demandeur exclu ; revue expirée ou service arrêté : refus ; approbation non rejouable |

**Conséquences**

- (+) Attendu, à mesurer : une commande interdite tapée par erreur n'atteint pas la cible, et une commande sensible se voit sans relire l'enregistrement.
- (+) Sur un compte à politique bloquante, l'enregistrement devient plus fidèle : ce que le proxy lit est ce que le shell reçoit.
- (−) **Contournable par conception** : script déposé, alias, fonction du profil, `make`, éditeur, outil qui lance un shell, touches du shell redéfinies. Un compte sans droits de trop reste la vraie protection.
- (−) Une politique bloquante ôte la complétion, l'historique et les programmes plein écran. Elle convient à un compte d'exploitation aux gestes connus, pas à un poste d'administration quotidien.
- (−) SFTP, SCP, rsync et les tunnels ne sont pas concernés ; ils gardent leurs propres contrôles.
- (−) Les options ne sont pas comparées : `rm` se refuse, `rm -rf` seul non. Les écritures équivalentes d'une option (`-rf`, `-r -f`, `--recursive`) donneraient une fausse assurance.
- (−) L'analyse suit bash. Un `fish`, un `csh` ou la ligne de commande d'un équipement réseau verra des lignes valides refusées, ou mal lues.
- (−) Une saisie destinée à un programme déjà lancé est jugée comme une commande : refus à tort possibles.
- (−) Un proxy ancien ne sait pas appliquer une politique : pendant une mise à jour, une connexion à un compte qui en porte une peut être refusée.
- (−) Une dépendance de plus dans le proxy, sur le chemin de chaque commande.
- (−) Sans politique bloquante, l'écart entre ce qui est enregistré et ce qui est exécuté demeure. Il concerne ADR-0008, pas cette décision.

**Alternatives envisagées**

- **Expressions régulières sur la ligne** : aucune dépendance, mais `r\m`, `$(…)` ou un simple `;` les trompent, et la règle devient illisible pour qui l'administre.
- **Écrire notre propre analyseur** : la grammaire du shell est vaste ; une erreur y serait un contournement.
- **Laisser passer une ligne illisible avec une alerte** : le terminal resterait confortable, mais un `deny` se contournerait par la touche Tab, sans même le vouloir.
- **Des classes de risque prêtes à l'emploi** (« destructif », « réseau »), comme prévu dans l'analyse de décembre : une classe tenue dans notre code serait toujours incomplète et donnerait une fausse assurance. Des exemples de politiques dans la documentation suffisent.
- **Reconstruire la ligne depuis l'écho de la cible** : complétion et historique seraient lisibles, mais l'opérateur maîtrise ce que la cible affiche.
- **Un éditeur de ligne tenu par le proxy**, qui n'enverrait que des lignes validées : la solution la plus exacte, mais il faudrait taire l'écho de la cible et masquer les mots de passe sans savoir quand. À rouvrir si le point 4 gêne trop.
- **Couper la session à chaque refus** : plus sûr contre un shell reconfiguré, mais une faute de frappe ferait perdre le travail en cours, contre un contournement que le point 1 admet déjà.
- **Un agent ou un shell restreint sur la cible** : seul moyen d'une vraie frontière ; il demande d'installer quelque chose sur chaque cible.

**Questions tranchées par le propriétaire**

| Question | Réponse retenue |
|---|---|
| Accepter la dépendance `mvdan.cc/sh/v3` (BSD-3-Clause) dans le proxy SSH et le Password Vault ? | oui |
| Accepter qu'une politique bloquante ôte la complétion, l'historique et les programmes plein écran ? | oui ; sinon, s'en tenir à `alert` |
| Garder la session ouverte après un refus ? | oui |
| Livrer `review` en dernier, après `alert` et `deny` ? | oui |

## Incrément (a) mis en œuvre (25 décembre 2026)

**Livré** : `pkg/cmdpolicy` (la politique) et `pkg/cmdpolicy/judge` (la lecture d'une ligne) ; `PUT /vault/accounts/{id}/command-policy` ; la politique lue par le Broker à chaque connexion SSH, remise au proxy et confirmée par son empreinte ; `internal/sshcodec/command_guard.go` entre l'opérateur et la cible, pour le client SSH comme pour le terminal du portail ; deux règles d'alerte de session (catalogue v3).

**Précision au point 6, trouvée avec un vrai bash.** Le texte prévoyait Ctrl-U *suivi de* Ctrl-C dans une construction sur plusieurs lignes. C'est l'inverse qui tient : bash 5.2, interrompu pendant qu'il traite une touche, exécute la ligne suivante **sans son premier caractère**, quel que soit le délai laissé. `xreboot`, permis, s'exécutait comme `reboot`. Après tout Ctrl-C, le proxy attend donc 100 ms, efface la ligne, puis met une espace devant la suivante : sa perte ne change rien.

**Seconde précision au point 6, trouvée avec de vrais bash et zsh.** Effacer une ligne ne suffit pas quand elle a été tapée d'avance, pendant qu'une commande tourne : le terminal de la cible la garde hors de portée de Ctrl-U dès qu'un shell a ouvert puis fermé son éditeur entre-temps. La ligne refusée s'exécutait alors à l'Entrée suivante. Une ligne refusée est donc effacée, puis jetée par Ctrl-Z, que le shell ignore. Ctrl-C a été écarté : il tuerait le programme en cours, que Ctrl-Z ne fait que suspendre. De même, une ligne corrigée est jetée puis retapée si la politique refuserait ou signalerait ce que la cible a pu en garder.

**Précisé, renversable** :

- le champ de l'issue par défaut s'appelle `otherwise` ;
- `otherwise: deny` ne s'applique pas à une invite de mot de passe : aucune liste ne permet un mot de passe ;
- l'audit porte le programme **nommé par la règle**, jamais celui qui a été tapé, qui pourrait être un mot de passe : un refus par défaut dit `otherwise`, une ligne illisible dit pourquoi ;
- un mot placé après une option inconnue est lu des deux façons, comme sa valeur et comme un argument ;
- les alertes sont de sévérité haute, les refus de sévérité moyenne ;
- un Vault trop ancien pour donner le champ fait refuser toute connexion SSH, pas seulement celles des comptes à politique.

**Précisé le 26 décembre 2026, renversable** :

- sous une politique qui refuse, une lettre hors ASCII n'est pas transmise et la ligne est refusée à l'Entrée. Dans une locale d'un octet par caractère, bash prend ces octets pour des touches Meta : `ü` rappelle la plus ancienne commande de l'historique, et l'Entrée l'exécutait sans qu'elle soit jugée. Omettre la lettre et transmettre le reste a été écarté : `rm -rf /data/é` deviendrait `rm -rf /data/`. Une invite de mot de passe n'est pas concernée ;
- une ligne inachevée est refusée dès qu'un morceau est interdit ou illisible : l'analyseur attend parfois une fin que bash n'attend pas. Une alerte et `otherwise` attendent toujours la fin ;
- un refus s'écrit aussi dans l'enregistrement, après la ligne : sans cela, il disait qu'elle avait été exécutée ;
- un secret ne s'injecte pas dans une construction ouverte, sauf à une invite de mot de passe.

**Prouvé** : voir `NOTES_SANDBOX.md`, 25 décembre 2026.

## Incrément (b) mis en œuvre (25 décembre 2026)

**Livré** : dans l'Admin UI, le bouton « Commandes SSH » d'un compte SSH édite sa politique et en essaie quelques lignes avant de l'enregistrer.

**L'essai est rendu par le Vault**, avec le paquet `judge` que le proxy exécute : `POST /vault/accounts/{id}/command-policy/trial`. La décision « transmise, signalée ou refusée » est une seule fonction, `Verdict.Effect`, appelée par le proxy et par l'essai. L'écran ne juge rien.

**Écarté** : analyser dans le navigateur (un second analyseur donnerait d'autres réponses) ; compiler `judge` en WebAssembly (même code, mais une taille et une chaîne de construction de plus, et une version qui peut différer de celle du proxy déployé).

**Précisé, renversable** :

- l'essai demande le droit de modifier la politique, et n'est pas audité : il ne change rien, et la ligne essayée ne doit s'écrire nulle part ;
- 20 lignes au plus, sans caractère de contrôle : l'effet d'une tabulation dépend du shell ;
- il ne consomme pas le budget de modification des comptes, seulement celui des requêtes par adresse ;
- il ne couvre ni une invite de mot de passe, ni les touches non suivies.

## Incrément (c1) mis en œuvre (25 décembre 2026)

**Décidé par le propriétaire** : « Toute personne habilitée » approuve une ligne en revue, c'est-à-dire quiconque tient `command:review` sur `command-review:account:{id}`, jamais le titulaire de la session ni celui qui l'a ouverte pour lui. Le supérieur direct d'ADR-0138 n'est pas exigé.

**Correction du § 8** : il disait que le proxy SSH ne gagnait pas d'interlocuteur. C'est faux : il n'appelait que le Vault, l'Audit Service et le Command Recorder. Une route vers le Session Broker lui est ouverte. Il n'appelle toujours pas le Workflow Service.

**Livré** : la demande, la décision et la consommation unique dans le Workflow Service ; les rangs et la lecture des seules lignes en revue dans le Command Recorder ; les routes du Session Broker. Le Vault refuse toujours `review` : rien ne s'en sert avant (c2). Contrats : `docs/architecture/command-review-contracts.md`.

**Prouvé** : voir `NOTES_SANDBOX.md`, 25 décembre 2026.

## Incrément (c2) mis en œuvre (26 décembre 2026)

**Livré** : le Vault accepte `review`. Le SSH Proxy retient l'Entrée, demande la revue au Session Broker et ne transmet la ligne que sur `granted`. La Gateway ouvre `/command-reviews` (liste, lecture avec les lignes, approbation, rejet). Le webhook d'ADR-0012 annonce `command_review.requested`. L'essai d'une politique rend `reviewed`, et l'éditeur de l'Admin UI connaît l'issue. Restent les écrans de revue (c3).

**Précisé, renversable** :

- le proxy demande où en est la revue chaque seconde, et cesse après 5 min 10 s ;
- pendant l'attente, seul Ctrl-C est lu ; ce qui suit la décision est jeté jusqu'à 250 ms de silence ;
- une ligne que l'enregistrement ne montrerait pas exactement est refusée sans demande (`review_not_shown`) : caractère non imprimable, ligne vide ou retrait dans une construction, plus de 64 lignes ;
- une construction tapée ligne à ligne peut demander deux approbations, pour la ligne puis pour l'ensemble ;
- une demande dont la réponse s'est perdue est annulée (`answer_lost`), et la ligne refusée ;
- une politique qui porte `review` ôte du terminal les mêmes touches qu'un `deny`.

**Prouvé** : voir `NOTES_SANDBOX.md`, 26 décembre 2026.

## Incrément (c3) mis en œuvre (26 décembre 2026)

**Livré** : les écrans de revue. User Portal, page « Approbations », avant les demandes de session ; Admin UI, onglet « Commandes à approuver » des sessions (`/ui/sessions/commands`). Un seul composant, `CommandReviews` de `@openbastion/ui`, tient les règles pour les deux. L'ADR est mis en œuvre en entier.

**Précisé, renversable** :

- la liste ne lit aucune ligne : la lecture est un geste, parce qu'elle est auditée ;
- « Approuver » n'apparaît qu'après la lecture, porte la révision lue et demande une confirmation ; « Rejeter » est direct, et possible sans lire ;
- une ligne illisible, ou qui contient un caractère sans forme visible (contrôle, sens d'écriture, espace autre que l'espace ordinaire), ne peut qu'être rejetée ;
- une décision dont la réponse est perdue n'est pas renvoyée : l'écran le dit et relit la liste ;
- la liste est relue toutes les dix secondes, sauf page cachée ;
- l'onglet de l'Admin UI dépend de la capacité `sessions.reviewCommands`. Elle décide de l'affichage ; le Broker décide du droit.

**Prouvé** : voir `NOTES_SANDBOX.md`, 26 décembre 2026.

## Étendu aux pods Kubernetes (29 décembre 2026, ADR-0238 (c))

Le garde-fou est devenu un paquet, `pkg/cmdguard`, commun au SSH Proxy et au Kubernetes Proxy. Les règles, l'essai, la revue et les écrans sont les mêmes ; l'écran s'appelle « Commandes ».

**Précision au point 6, trouvée avec un vrai busybox.** Un changement de taille de la fenêtre peut faire perdre au shell la ligne en cours : ce qui est tapé ensuite s'exécutait seul, sans avoir été jugé seul. Aucun changement de taille ne passe plus entre la décision et l'Entrée, et une ligne commencée avant lui est effacée puis retapée entière. Une politique qui ne fait que signaler écrit `session.command_unverified` à la place.

**Précisé, renversable** : un proxy ne demande, ne réclame et n'abandonne que la revue d'une session de son protocole ; pour une autre, le Broker répond comme si elle n'existait pas.

## Ctrl-C juste après Entrée (1ᵉʳ janvier 2027)

**Précision au point 6, trouvée avec un vrai bash.** Interrompu pendant qu'il lit une ligne, bash peut l'exécuter sans sa première lettre : `xreboot`, permis, puis Ctrl-C aussitôt, exécutait `reboot`. L'espace mise devant la ligne qui *suit* un Ctrl-C ne protégeait pas celle qui le *précède*. Un Ctrl-C attend donc que 100 ms soient passées depuis l'Entrée, comme un changement de taille.

**Écarté** : mettre une espace devant chaque ligne. La perte n'aurait jamais d'effet, mais bash peut ne pas garder ces lignes dans son historique (`HISTCONTROL=ignorespace`), et un programme qui lit une réponse recevrait l'espace.

**Prouvé** : voir `NOTES_SANDBOX.md`, 1ᵉʳ janvier 2027.
