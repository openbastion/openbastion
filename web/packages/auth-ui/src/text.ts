// The words of the authentication screens. The package has none of its own (ADR-0165): each
// application passes them, in its language — as @openbastion/screen does (ADR-0162).

export type PortalKind = "admin-ui" | "user-portal";

export type ShellText = {
  brand: string;
  // The line under the brand, and the badge, for each application.
  subtitle: string;
  badge: string;
};

// The brand panel of the sign-in page (ADR-0168), after openbastion-auth-connexion.svg.
export type PanelText = {
  aria: string;
  brand: string;
  product: string;
  eyebrow: string;
  // One line each; the heading's accessible name is their sentence.
  title: readonly string[];
  description: string;
  securityTitle: string;
  guarantees: readonly string[];
  // The first line is the context, in capitals; the others follow.
  footer: readonly string[];
};

export type LoginText = {
  title: string;
  identifier: string;
  identifierPlaceholder?: string;
  continue: string;
  password: string;
  showPassword: string;
  hidePassword: string;
  capsLock: string;
  changeIdentifier: string;
  submit: string;
  working: string;
  // The reference page's words around the form (ADR-0168), each optional.
  eyebrow?: string;
  subtitle?: string;
  // Between what the application puts before the form (its providers) and the form.
  orWithAccount?: string;
  assurance?: string;
  // The wait the server's login budget asks (429, Retry-After), "{time}" standing for m:ss.
  retryIn?: string;
  // ADR-0176: the button that signs in with a passkey, shown when the application says the
  // server offers it (AuthFlow's passkey).
  passkey?: string;
  passkeyHint?: string;
};

// The holder of an account chooses their password with an administrator's code (ADR-0229).
export type ActivationText = {
  // On the sign-in page, the way to this form.
  link: string;
  title: string;
  subtitle: string;
  username: string;
  code: string;
  password: string;
  passwordHint: string;
  confirm: string;
  mismatch: string;
  submit: string;
  back: string;
  // Said on the sign-in page once the password is kept.
  done: string;
};

export type SecondFactorText = {
  aria: string;
  back: string;
  title: string;
  description: string;
  keyOnly: string;
  account: string;
  tabsAria: string;
  tabKey: string;
  tabCode: string;
  tabPush: string;
  keyHint: string;
  pushHint: string;
  pushStart: string;
  pushWaiting: string;
  pushExpired: string;
  codeFormAria: string;
  codeLabel: string;
  codeHint: string;
  validate: string;
  useKey: string;
  addKey: string;
  // ADR-0177: the recovery code, offered only when the challenge lists it.
  useRecovery: string;
  recoveryFormAria: string;
  recoveryLabel: string;
  recoveryHint: string;
  recoveryBack: string;
  trustDevice: (days: number) => string;
  trustedDeviceName: string;
  trustedDeviceNameDefault: string;
  trustedDeviceNameHint: string;
  helpTitle?: string;
  helpBody?: string;
};

export type EnrollText = {
  enrollTitle: string;
  enrollFactor: string;
  enrollKeyOnly: string;
  enrollAria: string;
  addKeyTitle: string;
  addKeyAria: string;
  addKeyHint: string;
  progress: (step: number, total: number) => string;
  stepCode: string;
  stepFactor: string;
  stepPrepare: string;
  stepRegister: string;
  stepName: string;
  stepConfirm: string;
  prepareHint: string;
  browserUnsupported: string;
  registerHint: string;
  keyCreatedHint: string;
  registerKey: string;
  retryRegistration: string;
  nameHint: string;
  confirmHint: string;
  confirmEnrollment: string;
  restartEnrollment: string;
  registeredTitle: string;
  registeredDescription: string;
  defaultKeyName: string;
  backupKeyHint: string;
  continueAfterEnrollment: string;
  enrollmentCode: string;
  enrollmentCodeHint: string;
  factorLegend: string;
  factorKey: string;
  factorKeyHint: string;
  factorApp: string;
  factorAppHint: string;
  next: string;
  previous: string;
  keyCeremonyHint: string;
  // The new key's optional name (ADR-0175): the field shows only when the application gives both.
  keyName?: string;
  keyNameHint?: string;
  // ADR-0176: the kind of the new key, asked when the application says the server offers the
  // passkey login (EnrollWizard's passkey) and it gives these words.
  kindLegend?: string;
  kindSecurityKey?: string;
  kindSecurityKeyHint?: string;
  kindPasskey?: string;
  kindPasskeyHint?: string;
  enrollKey: string;
  signThenAdd: string;
  receiveSecret: string;
  secretHint: string;
  secret: string;
  uri: string;
};

export type AuthText = {
  shell: ShellText;
  login: LoginText;
  secondFactor: SecondFactorText;
  enroll: EnrollText;
  // Given, the sign-in page offers the activation of an account.
  activation?: ActivationText;
};
