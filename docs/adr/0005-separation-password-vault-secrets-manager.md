# ADR-0005 — Séparation Password Vault / Secrets Manager


**Contexte**
Le brief distingue des comptes privilégiés à cycle de vie géré (mots de passe, clés SSH, certificats de compte, avec rotation/découverte automatique) de secrets applicatifs plus génériques et souvent dynamiques (API keys, tokens, secrets à courte durée de vie).

**Décision**
Deux microservices distincts : **Password Vault** (comptes privilégiés, découverte, rotation) et **Secrets Manager** (secrets applicatifs génériques, émission dynamique).

**Conséquences**
- (+) Modèles de données et cycles de vie différents ne sont pas forcés dans un schéma unique.
- (+) Politiques de rotation spécifiques à chaque nature de secret.
- (−) Les proxies doivent parfois consulter les deux services selon le type de ressource cible (ex. Database Proxy peut consommer un secret dynamique du Secrets Manager plutôt qu'un compte du Password Vault).

**Alternatives envisagées**
- *Vault unique généraliste* : rejeté — aurait mélangé la logique de découverte/rotation de comptes systèmes avec l'émission de secrets applicatifs dynamiques, deux logiques métier différentes.

**Précision du 29 décembre 2026** *(propriétaire du projet, sur ADR-0127 : « Dans le Password Vault »)* — La frontière suit l'usage du secret, pas sa durée de vie. Un secret dynamique qui ouvre une **session privilégiée** (certificat SSH d'ADR-0226, compte de base de données créé pour une session) appartient au **Password Vault** : c'est lui qui connaît le compte, la cible épinglée et le proxy autorisé. Un proxy n'a donc qu'un service à interroger, contrairement à l'exemple donné plus haut dans les conséquences. Le **Secrets Manager** garde les secrets des **applications** ; il n'est pas implémenté.
