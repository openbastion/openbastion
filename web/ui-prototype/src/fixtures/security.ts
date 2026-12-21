// Données SIMULÉES pour les écrans Sécurité : demande de step-up MFA et approbation de connexion.

export interface ApprovalRequest {
  id: string;
  account: string;
  accountId: string;
  kind: "ordinaire" | "urgence";
  requester: string;
  requesterId: string;
  protocol: "rdp" | "vnc";
  justification: string;
  reference: string;
  expiresAt: string;
}

export const APPROVAL_REQUESTS: ApprovalRequest[] = [
  {
    id: "ses_2e4f6a8c0b1d3e5f7a9c1e3b",
    account: "acc_finance_db",
    accountId: "acc-7f3a91c2",
    kind: "ordinaire",
    requester: "lucas.petit",
    requesterId: "usr-4b8e20d1",
    protocol: "rdp",
    justification: "Correction d'un lot de paie bloqué",
    reference: "INC-4844",
    expiresAt: "22:05",
  },
  {
    id: "ses_5d7f9b1c3e5a7c9e1b3d5f7a",
    account: "acc_bastion_admin",
    accountId: "acc-1c90e4aa",
    kind: "urgence",
    requester: "sofia.benali",
    requesterId: "usr-9d1f7c02",
    protocol: "rdp",
    justification: "Urgence : perte d'accès administrateur",
    reference: "BG-0117",
    expiresAt: "22:30",
  },
];

// Défi de second facteur : durée et essais bornés, comme un défi de step-up réel.
export const MFA_CHALLENGE_SECONDS = 120;
export const MFA_MAX_ATTEMPTS = 3;
// Code de démonstration accepté par la maquette (affiché dans l'écran).
export const MFA_DEMO_SUCCESS_CODE = "123456";
