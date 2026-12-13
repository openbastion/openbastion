# ADR-0208 — La latence de l'écran se mesure par un message du protocole, du navigateur au proxy

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

**Contexte** — Le protocole d'écran connaît les messages `Frame`, `Hello`, `End`, `FrameDelta` et `Clipboard` ; aucun ne mesure l'aller-retour. Les prototypes affichent une latence tirée au hasard. Touche ADR-0121 (métriques de contrats vérifiés). Écran [04](../ui/proposition-ui-ux/ecrans/04-portail-ecran-rdp-vnc.md).

**Décision**

1. Le navigateur envoie un message de sonde avec un compteur, au plus une fois toutes les 5 s ; le proxy le renvoie aussitôt.
2. `Hello` annonce la capacité. Sans elle, le navigateur n'envoie rien et n'affiche rien : les versions anciennes continuent de fonctionner.
3. La valeur affichée est libellée « navigateur ↔ OpenBastion » ; elle ne dit rien du trajet vers la cible.
4. Les sondes ne sont ni enregistrées ni auditées ; hors débit prévu, la session est coupée comme pour une saisie invalide.
5. Refusé : seuil ou couleur de qualité sans mesure ayant fixé le seuil.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Mesure partielle, que l'on peut prendre pour la latence totale. Un message de plus à valider et à fuzzer dans le proxy.

**Alternatives envisagées**

- **Mesurer depuis les acquittements d'images** : dépend du rythme de la cible, pas du réseau seul.
- **Sonde HTTP vers la Gateway** : ne suit pas le chemin du flux.


## Précisions contractuelles — intégrité et limitation des sondes

L'intervalle de sonde est configurable côté serveur, avec une valeur par défaut de **cinq secondes** et un minimum absolu de **cinq secondes**. Une politique peut augmenter cet intervalle, jamais le réduire. Le serveur impose la fréquence effective pour chaque rattachement ; un client modifié ne peut pas envoyer plus fréquemment que la limite configurée. Il ne peut exister qu'une sonde en attente par rattachement : aucune nouvelle sonde n'est émise avant la réponse ou l'expiration de la précédente.

Le compteur de sonde est associé au rattachement d'écran courant ; le proxy rejette les compteurs inattendus, répétés ou hors séquence et ne renvoie qu'une réponse correspondant à une sonde reçue. Une fréquence supérieure à celle autorisée est rejetée selon la politique de validation du protocole et ne peut jamais provoquer une charge non bornée. La mesure utilise une horloge monotone du navigateur pour calculer l'aller-retour et ne compare pas les horloges du navigateur et du proxy. Une reconnexion réinitialise le compteur et l'état de sonde en attente ; les messages de sonde ne sont jamais interprétés comme des entrées utilisateur, enregistrés ou audités. Le libellé demeure « navigateur ↔ OpenBastion » et la valeur n'est ni une mesure de latence cible ni un indicateur de disponibilité.
