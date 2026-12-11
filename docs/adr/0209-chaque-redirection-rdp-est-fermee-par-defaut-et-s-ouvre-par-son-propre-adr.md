# ADR-0209 — Chaque redirection RDP est fermée par défaut et s'ouvre par son propre ADR

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

**Contexte** — Le proxy RDP ouvre les canaux virtuels d'une liste fermée (ADR-0095) ; le presse-papiers texte passe selon une politique, enregistré et audité (ADR-0096). Disques, imprimantes et son ne sont que proposés (ADR-0090, lot D). Les prototypes montrent des interrupteurs et des transferts fictifs. Écran [04](../ui/proposition-ui-ux/ecrans/04-portail-ecran-rdp-vnc.md).

**Décision**

1. Toute redirection suit cinq règles : fermée par défaut ; ouverte par la politique du compte, par sens ; enregistrée et auditée avant d'être relayée ; annoncée par `Hello` et seulement alors affichée ; décrite par son ADR avec bornes, fuzzer et essais contre des cibles réelles.
2. Ordre proposé : fichiers par lecteur redirigé (lecture seule puis écriture, avec empreinte), imprimante en PDF, son de la cible.
3. SmartCard et USB ne sont pas retenus : une page web n'y donne pas un accès générique et portable.
4. Refusé : interrupteur d'interface pour un canal fermé ou absent ; redirection que l'enregistrement ne couvre pas.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Livraison lente, un ADR par canal. Chaque canal élargit la surface d'analyse d'un trafic venant de la cible. L'enregistrement des contenus pose des questions de stockage et de rétention.

**Alternatives envisagées**

- **Ouvrir toutes les redirections d'un coup** : surface et risques cumulés, preuve impossible.
- **Aucune redirection au-delà du presse-papiers** : le plus sûr ; les fichiers passent alors par d'autres voies, hors OpenBastion.
