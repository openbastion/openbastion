// The screen protocol lives in @openbastion/screen (ADR-0162), shared with the User Portal. This
// module keeps the Admin UI's imports where they were, and holds what is the Admin UI's own: the
// words an END code becomes for the operator.
export {
  SUBPROTOCOL, ScreenProtocolError, PASTE_KEY_SIZE, RESIZE_BOUNDS, MAX_CLIPBOARD_TEXT_LENGTH,
  decodeScreenMessage, encodeKey, encodeScancode, encodePointer, encodePointerRelative, encodeReleaseAll,
  clampResize, encodeResize, encodeClipboard, encodePasteInput,
  type DeltaRect, type ScreenMessage,
} from "@openbastion/screen";

// What an END means for the operator. The codes are the stable ones of ADR-0071 §12; the proxy's
// text is the same code, never a cause.
const END_MESSAGES: Record<string, string> = {
  session_ended: "La session est terminée.",
  session_revoked: "La session a été révoquée.",
  session_expired: "La session a expiré.",
  recording_unavailable: "Enregistrement indisponible : la session n'a pas été ouverte.",
  recording_lost: "L'enregistrement a été perdu : la session a été coupée.",
  input_invalid: "Une saisie a été refusée : la session a été coupée.",
  target_unreachable: "La cible n'a pas répondu ou a refusé la connexion.",
  pin_missing: "Le compte n'a pas de certificat TLS épinglé.",
  pin_mismatch: "La cible n'a pas présenté le certificat épinglé : aucun secret n'a été envoyé.",
  tls_required: "La cible n'accepte pas de connexion TLS.",
  nla_required: "La cible n'accepte pas l'authentification exigée.",
  protocol_version_unsupported: "La version du protocole de la cible n'est pas prise en charge.",
  codec_unsupported: "La cible utilise un encodage qui n'est pas pris en charge.",
  ticket_invalid: "Ce rattachement n'est plus valable : reconnectez-vous.",
  target_auth_failed: "La cible a refusé les identifiants du compte : son secret dans le coffre est à vérifier.",
  kerberos_failed: "Kerberos n'a pas abouti : un KDC du compte est injoignable, ou la cible a refusé le ticket. NTLM n'a pas été tenté ; le royaume et les KDC du compte sont à vérifier.",
  site_unreachable: "Aucun agent du site de la cible ne répond : vérifiez-le dans la liste des sites.",
  proxy_stopping: "Le bastion redémarre : rouvrez l'écran dans quelques instants.",
};

export function endMessage(text: string): string {
  return END_MESSAGES[text] ?? "La session s'est arrêtée.";
}
