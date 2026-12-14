# ADR-0203 — Les snippets sont gardés côté serveur et ne s'exécutent jamais seuls

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

**Contexte** — Aucun stockage ni contrat de commandes réutilisables n'existe. Les garder dans le navigateur risquerait d'y laisser des secrets et des noms d'infrastructure. Suppose ADR-0201. Écran [11](../ui/proposition-ui-ux/ecrans/11-portail-terminal-ssh.md).

**Décision**

1. Un snippet (titre, texte, propriétaire) est gardé côté serveur et servi par la Gateway à son seul propriétaire. Le partage est hors de ce lot.
2. Nombre par utilisateur et taille bornés. Les caractères de contrôle et les retours à la ligne sont refusés à l'écriture.
3. « Insérer » place le texte dans le volet qui a le clavier, sans le valider. La commande exécutée est enregistrée comme toute saisie.
4. Création, modification et suppression sont auditées, sans le texte.
5. Refusé : exécution en un clic, variables remplies par un secret, stockage navigateur.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Rien n'empêche un utilisateur d'écrire un secret dans un snippet ; il faut l'avertir. Les commandes sur plusieurs lignes ne sont pas possibles. Une table et des routes de plus.

**Alternatives envisagées**

- **Stockage local du navigateur** : sans serveur, mais lisible sur le poste et non gouverné.
- **Pas de snippets** : le poste de l'utilisateur garde ses propres notes.


## Précisions contractuelles — propriété et rendu des snippets

La propriété est vérifiée côté serveur à chaque lecture, modification et suppression ; connaître ou deviner un identifiant ne confère aucun droit de lecture. Les limites de nombre et de taille sont appliquées côté serveur, y compris en cas de requêtes concurrentes. Le texte est rendu comme texte brut, jamais comme HTML interprétable, et les caractères de contrôle refusés à l'écriture le sont également lors d'un import ou d'une migration. Les événements d'audit décrivent l'action, le propriétaire et l'identifiant du snippet, sans son contenu. L'insertion ne déclenche ni validation, ni envoi automatique, ni exécution ; seul un geste explicite de l'utilisateur dans le terminal peut envoyer la commande. L'interface rappelle qu'un snippet peut contenir des secrets et qu'il ne doit pas servir de coffre-fort.
