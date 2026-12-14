# ADR-0210 — Le multi-écran RDP porte une disposition de moniteurs bornée, dans un seul enregistrement

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

**Contexte** — Le flux porte un seul bureau, redimensionnable de 640 × 480 à 2560 × 1600. Passer en plein écran sur un second moniteur est possible, étendre le bureau sur plusieurs ne l'est pas. Touche ADR-0095, ADR-0132. Écran [04](../ui/proposition-ui-ux/ecrans/04-portail-ecran-rdp-vnc.md).

**Décision**

1. Le navigateur propose une disposition de 2 moniteurs au plus ; le proxy la valide (dimensions, positions, surface totale bornée) et la transmet par le canal de redimensionnement.
2. L'enregistrement reste unique et couvre l'ensemble de la surface.
3. Permis seulement si le profil d'écran du compte l'autorise ; éteint par défaut.
4. Navigateur sans placement multi-fenêtre : un seul bureau, avec la raison.
5. VNC n'est pas concerné.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Débit, mémoire et taille des enregistrements augmentent avec la surface ; à mesurer avant de fixer les bornes. Le placement automatique de fenêtres n'est pas offert par tous les navigateurs. L'encodeur vidéo doit accepter des images plus grandes.

**Alternatives envisagées**

- **Un enregistrement par moniteur** : relecture désynchronisée, preuve plus fragile.
- **Un grand bureau étiré** : sans notion de moniteurs, les fenêtres se placent à cheval.


## Précisions contractuelles — bornes de disposition

Le proxy valide côté serveur chaque moniteur avant allocation ou redimensionnement : identifiant distinct, dimensions strictement positives et bornées, coordonnées signées dans les limites du protocole et surface totale bornée. Les coordonnées négatives ne sont pas rejetées par principe : elles peuvent représenter un moniteur placé à gauche ou au-dessus de l'écran principal. Les dimensions et positions invalides sont rejetées sans modifier l'état courant. Le profil de compte reste la borne supérieure ; le client ne peut demander qu'une disposition autorisée et plus restrictive. Les dimensions, positions et changements acceptés sont inclus dans les métadonnées d'enregistrement afin que le replay restitue la même disposition. Les limites de mémoire, débit et taille d'image sont couvertes par des tests de bornes et de fuzzing ; les valeurs numériques maximales doivent être fixées à partir des capacités du proxy et de l'encodeur, pas inventées par l'interface.
