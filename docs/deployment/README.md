# Déploiement

Pour l'administrateur qui installe et exploite la plateforme. La configuration fonctionnelle (comptes, politiques, break-glass, audit) est dans [`../administration/`](../administration/README.md).

| Page | Contenu |
|---|---|
| [`prerequisites.md`](prerequisites.md) | Prérequis de déploiement |
| [`kubernetes.md`](kubernetes.md) | Kubernetes, par le chart Helm : installer, mettre à jour, effet de chaque panne, perte d'un nœud (ADR-0241) |
| [`docker-compose.md`](docker-compose.md) | Installation ; le déploiement reproductible est `deploy/docker-compose/` (ADR-0033, son `README.md`) |
| [`configuration.md`](configuration.md) | Limitation de débit de la Gateway, déclaration du reverse proxy (ADR-0014 à ADR-0016), adresses permises aux cibles (ADR-0222) |
| [`several-clients.md`](several-clients.md) | Servir plusieurs clients : une installation chacun, la créer, vérifier que rien n'est partagé (ADR-0239) |
| [`tls-certificates.md`](tls-certificates.md) | Identité des services : PKI interne et mTLS (ADR-0010) |
| [`high-availability.md`](high-availability.md) | Haute disponibilité |
| [`backup-restore.md`](backup-restore.md) | Sauvegardes |
| [`disaster-recovery.md`](disaster-recovery.md) | Reprise après sinistre (PRA/PCA) |
| [`video-recording-restore.md`](video-recording-restore.md) | Restauration des enregistrements vidéo (ADR-0221) : runbook, [matrice de validation](video-recording-restore-validation.md), [préflight](video-recording-restore-preflight.md), [preuves du 24 décembre 2026](evidence/adr-0221/2026-12-24/README.md) |
| [`upgrades.md`](upgrades.md) | Mise à jour de la plateforme |
| [`troubleshooting.md`](troubleshooting.md) | Dépannage courant |

## Pages prévues

| Page | État |
|---|---|
| `openshift.md` | Non revendiqué : OpenShift impose ses propres identifiants d'utilisateur (ADR-0241). |
