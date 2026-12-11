# ADR-0202 — L'explorateur SFTP du navigateur passe par le proxy SSH, et chaque fichier s'enregistre

**Statut** `Proposé` · 11 décembre 2026 · en attente du go du propriétaire. La conception a été validée sur maquettes le 11 décembre 2026 ([proposition](../ui/proposition-ui-ux/README.md)) ; cet ADR n'autorise pas à lui seul la mise en œuvre.

**Contexte** — Les transferts se font par `sftp`, `scp` et `rsync` à travers le proxy SSH, avec un client natif. ADR-0170 a écarté l'envoi et la réception par le navigateur via la Gateway pour cet incrément et demande un ADR propre ; c'est celui-ci. Écran [11](../ui/proposition-ui-ux/ecrans/11-portail-terminal-ssh.md).

**Décision**

1. La Gateway offre lister, recevoir et envoyer, pour une session SSH active du demandeur, à travers le sous-système SFTP du proxy.
2. Chaque fichier laisse la même trace que le client natif : nom, taille, SHA-256 ; le contenu n'est pas conservé. Sans enregistrement, pas de transfert (ADR-0008).
3. Taille par fichier, nombre d'entrées listées et transferts simultanés bornés. La réception est servie en pièce jointe, jamais affichée par la page.
4. Éteint par défaut ; activable par déploiement et par compte, envoi et réception séparément.
5. Refusé : suppression, renommage et changement de droits dans ce premier lot ; fichier gardé par la Gateway.

**Conséquences**

- (+) Rien n'est mesuré : non mis en œuvre.
- (−) Le navigateur devient un chemin de sortie de données. La Gateway voit le contenu en transit. Les gros fichiers sollicitent sa mémoire et ses délais. Les fichiers envoyés ne sont pas analysés.

**Alternatives envisagées**

- **Clients natifs seuls** (état actuel) : aucun chemin nouveau, mais pas de transfert depuis un poste sans client.
- **SFTP côté navigateur dans le terminal web** : même problème que SSH en WebAssembly (ADR-0201).
