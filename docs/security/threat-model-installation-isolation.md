# Modèle de menace : isolation entre installations (ADR-0239)

Un client, une installation. Ce document dit ce qui empêche l'installation d'un client d'atteindre celle d'un autre, quel test le prouve, et ce qui reste à la charge de l'exploitant.

**Attaquants considérés** : un utilisateur d'un client, administrateur compris ; un service compromis d'un client, avec sa clé et ses secrets ; une erreur de configuration de l'exploitant. L'administrateur de la machine, de PostgreSQL ou du KMS est **hors** de ce modèle : il voit ce qu'il administre.

## Ce qui sépare

Sauf mention contraire, la preuve est un cas de `TestPostgresFlow_TwoInstallations_NothingOfOneOpensTheOther`, joué dans les deux sens.

| Attaque ou erreur | Barrière | Preuve |
|---|---|---|
| Présenter le jeton d'un client à la Gateway d'un autre | Clé de signature propre | « a token opens nothing » |
| Demander une session par son identifiant | Base propre : inconnue, `404` | « a session is unknown » |
| Présenter un ticket SSH au proxy d'un autre | Scope du Vault de l'autre installation | « a ticket opens no shell » |
| Se faire passer pour un service avec un vrai certificat | Autorité propre | « no certificate is admitted » : 18 identités, 8 écouteurs |
| Certificat signé par la bonne autorité pour la mauvaise installation | Domaine de confiance propre | « no certificate is admitted » |
| Service démarré sur la base d'un autre client | Nom de l'installation dans la base | « no service starts on the other database » : 8 services ; `TestEveryServiceWithASchema_AsksWhoseDatabaseItIs` pour les 9 |
| Recopier un secret scellé d'une base à l'autre | Clé maîtresse propre | « a sealed secret copied over does not open » |
| Lire l'activité d'un autre dans l'audit | Base et chaîne propres | « the audit names nobody of the other » |
| Deux installations Compose sur les mêmes volumes, réseaux ou ports | Projet Compose propre | `TestInstallationTooling` |
| Secret recopié d'un fichier à l'autre | `check-installations.sh` | `TestInstallationTooling` : chaque secret, un par un |

## Ce que l'exploitant doit tenir

- **Un nom d'hôte public par client.** Les cookies ne sont pas séparés par port, et un domaine WebAuthn commun rendrait une clé de sécurité utilisable chez l'autre.
- **Ne jamais recopier un fichier `.env`**, un volume `pki-ca` ou une sauvegarde pour créer un second client : `init.sh --name` en tire un neuf.
- **Des machines séparées** quand deux clients ne doivent pas dépendre du même administrateur ou du même noyau.
- **Une clé Transit, un jeton et un bucket par client** quand ces services sont partagés. Le contexte de chiffrement lie un secret au Vault, pas à l'installation : avec la même clé Transit, un secret recopié s'ouvrirait.
- **Une destination par client** pour les webhooks et l'export SIEM : un événement ne nomme pas son installation.
- **Les cibles** : rien n'empêche deux installations d'enregistrer la même machine cible. La séparation des réseaux de cibles relève du pare-feu et de `TARGET_ALLOWED_CIDRS` (ADR-0222).

## Ce qui n'est pas prouvé

- Le Video Recorder et son stockage objet ne sont pas dans l'épreuve à deux installations : la garde de sa base est vérifiée dans le code, et la séparation des volumes sur le fichier Compose rendu.
- Le partage de ressources : un client qui sature une machine commune ralentit l'autre. Aucune limite de processeur ou de mémoire n'est posée par le fichier Compose.
