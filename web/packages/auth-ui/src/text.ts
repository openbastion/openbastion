// The words of the authentication screens. The package has none of its own (ADR-0165): each
// application passes them, in its language — as @openbastion/screen does (ADR-0162).

export type PortalKind = "admin-ui" | "user-portal";

export type ShellText = {
  brand: string;
  // The line under the brand, and the badge, for each application.
  subtitle: string;
  badge: string;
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
  keyHint: string;
  codeFormAria: string;
  codeLabel: string;
  codeHint: string;
  validate: string;
  useKey: string;
  addKey: string;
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
};
