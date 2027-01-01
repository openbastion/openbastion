# openbastion-agent

L'agent d'un site isolé (ADR-0250). Il appelle Agent Control, attend, et joint la cible demandée si la liste locale le permet. Il n'ouvre aucun port, n'exécute rien et ne lit rien de ce qu'il relaie.

| Commande | Fait |
|---|---|
| `openbastion-agent enroll [--file f]` | Crée la clé et utilise le jeton, lu dans le fichier ou sur l'entrée standard |
| `openbastion-agent run` | Relaie, jusqu'à l'arrêt du service |
| `openbastion-agent version` | Donne la version |

Il tourne sous Linux, Windows et macOS, en amd64 et arm64. `make agent-packages` construit ses six archives, avec celles du Security Agent ; `packaging/` tient le service et le script d'installation de chaque système.

Dans `--dir`, par défaut `/etc/openbastion-agent`, ou `C:\ProgramData\OpenBastion Agent` sous Windows :

| Fichier | Contenu |
|---|---|
| `agent.key` | La clé privée ; refusée si d'autres peuvent la lire |
| `agent.json` | L'adresse et l'autorité d'Agent Control, le site, le nom |
| `allowed-targets` | Ce que le site permet : un réseau et ses ports par ligne. Vide, rien. Relu à chaque connexion. |

Installation pas à pas : [sites isolés](../../docs/administration/remote-sites.md).
