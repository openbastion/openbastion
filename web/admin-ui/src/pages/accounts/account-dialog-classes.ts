// The forms of the account dialogs (screen profile, browser SFTP policy, SSH tunnel policy;
// ADR-0132): a grid of fieldsets, each a bordered group with its legend. The fieldsets and legends are
// reached from the form, `[&_fieldset]:` and `[&_legend]:` (0,1,1), the weight of
// `.screen-profile-form fieldset` and `.screen-profile-form legend` (ADR-0167, family 33).
export const accountDialogFormClass = [
  "grid gap-[var(--ob-space-3)]",
  "[&_fieldset]:grid [&_fieldset]:gap-[0.4rem] [&_fieldset]:m-0 [&_fieldset]:p-[var(--ob-space-3)] [&_fieldset]:border [&_fieldset]:border-edge [&_fieldset]:rounded-[0.5rem]",
  "[&_legend]:[padding-inline:0.25rem] [&_legend]:font-[600]",
].join(" ");
