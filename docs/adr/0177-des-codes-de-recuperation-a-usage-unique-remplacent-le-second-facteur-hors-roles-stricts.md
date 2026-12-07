# ADR-0177 — Des codes de récupération à usage unique remplacent le second facteur, jamais pour un rôle strict

**Statut** `Accepté` · 7 décembre 2026 · contrat serveur demandé par le propriétaire du projet le 7 décembre 2026 (« Tu dois reprendre ces éléments avec contrat serveur : […] codes de récupération […] »). Reprend le point 6 d'ADR-0168. Accepté sur son go du 7 décembre 2026 (« Ces ADR, acceptés »).

**Contexte**

- Le titulaire qui perd son second facteur (téléphone, clé) ne peut plus se connecter. Seul un administrateur le remet à zéro (ADR-0062 §5), puis émet un code d'enrôlement. Hors des heures de l'administrateur, le titulaire attend.
- Un code de récupération est un secret imprimé ou rangé à part, qui remplace le second facteur une fois. C'est un facteur de connaissance, copiable : il ne résiste pas à l'hameçonnage.
- ADR-0065 : pour un rôle strict (`MFA_PHISHING_RESISTANT_ROLES`), seul WebAuthn compte. Un code de récupération accepté pour ce rôle annulerait cette garantie.

**Décision**

1. **Désactivé par défaut** : `MFA_RECOVERY_CODES=on` l'active. La variable exige le second facteur (`MFA_REQUIRED_ROLES`, `MFA_SECRET_KEY_HEX`).
2. **Dix codes** de 80 bits aléatoires chacun (`crypto/rand`), écrits en 16 caractères base32 sans ambiguïté, présentés en quatre groupes de quatre. Ils sont rendus **une seule fois** (`Cache-Control: no-store`).
3. **Ce qui est gardé** : pour chaque code, un HMAC-SHA256 sous une clé dérivée de `MFA_SECRET_KEY_HEX` (HKDF, étiquette `openbastion recovery codes v1`), avec l'identifiant du compte dans le message. Table `mfa_recovery_codes (user_id, code_hash, created_at, used_at)`, migration `013_recovery_codes.sql`, idempotente. 80 bits d'aléa suffisent face à une recherche exhaustive : un hachage lent n'ajouterait rien.
4. **Les générer exige une preuve fraîche**, par le titulaire connecté :
   - `POST /auth/me/recovery-codes/start` (jeton du porteur) → un défi de second facteur pour ce compte, sur les facteurs que ses rôles admettent (`{challenge, factors, webauthn}`, comme ADR-0062 et ADR-0065) ;
   - `POST /auth/me/recovery-codes` `{challenge, code}` ou `{challenge, credential}` → les dix codes.

   Le défi vaut 5 minutes et 5 essais. Il est lié au compte du jeton. Un code de récupération ne peut pas servir de preuve pour en générer d'autres. Générer remplace tous les codes précédents, utilisés ou non. Écrit à l'audit avant d'être rendu (`auth.recovery_codes_generated`) : sans audit, pas de codes.
5. **S'en servir à la connexion** :
   - le défi d'une connexion (ADR-0062 §2) annonce `recovery` dans `factors` quand le compte a un code inutilisé et qu'aucun de ses rôles n'est strict ;
   - `POST /auth/mfa/recovery/verify` `{challenge, code}` → le jeton.

   Le code est consommé par une mise à jour conditionnelle (`used_at is null`) : deux connexions au même instant n'en usent qu'une. Un code faux compte un essai du défi (5 au plus) et le budget de connexion de l'adresse (ADR-0014). L'audit d'abord : `auth.login_recovery_code`, avec le nombre de codes restants (ADR-0064).
6. **Jamais pour un rôle strict** : pour un compte qui porte un rôle de `MFA_PHISHING_RESISTANT_ROLES`, `recovery` n'est pas annoncé, et `/auth/mfa/recovery/verify` refuse (`401`), même si le compte détient des codes (générés avant que le rôle lui soit donné).
7. **Un code remplace le second facteur, pas le mot de passe** : il ne s'utilise que dans le défi d'une connexion dont le mot de passe était bon.
8. **Remise à zéro** : `openbastion-cli mfa reset` (ADR-0062 §5) efface aussi les codes.
9. **Rien n'est écrit dans un journal** : ni code, ni empreinte, ni défi.

**Conséquences**

- (+) Le titulaire qui perd son second facteur se connecte sans attendre un administrateur, une fois par code, et l'audit le dit.
- (+) La garantie des rôles stricts tient : ils ne connaissent que WebAuthn.
- (−) **C'est un moyen de plus de passer le second facteur**, qui ne résiste pas à l'hameçonnage : qui obtient le mot de passe et un code obtient une session. C'est pourquoi il est désactivé par défaut, et refusé aux rôles stricts.
- (−) Le serveur ne sait pas où le titulaire range ses codes.
- (−) Après une connexion par code, rien n'oblige encore à réenrôler un facteur : l'audit et la liste des moyens (ADR-0175) montrent le nombre restant, et l'interface l'annonce sous deux codes.

**Alternatives envisagées**

- **Hacher les codes par Argon2id** comme un mot de passe : écarté ; un code de 80 bits n'est pas devinable, et Argon2id sur dix codes à chaque essai coûterait sans rien protéger de plus.
- **Générer les codes à l'enrôlement seulement** : écarté ; le titulaire qui les a utilisés ou perdus doit pouvoir les renouveler sans administrateur, sur preuve de son facteur.
- **Les accepter pour les rôles stricts** : écarté (point 6).
- **Un code de récupération qui remplace aussi le mot de passe** : écarté ; il deviendrait un mot de passe de secours, hors de toute politique de mot de passe.
