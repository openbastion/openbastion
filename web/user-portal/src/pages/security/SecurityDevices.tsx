import { useNavigate } from "react-router";
import { Button, mutedTextClass } from "@openbastion/ui";
import type { Api } from "../../shared/api";
import { text } from "../../shared/text";
import { MyDevices } from "../profile/MyDevices";
import { portalCardClass, portalSectionHeadClass, portalResourcesClass } from "../../app/portal-classes";

// The caller's devices and keys (ADR-0137, ADR-0183): the gestures GET/PATCH/DELETE
// /auth/me/devices allow — naming a key (ADR-0175), revoking a trusted device (ADR-0178). The
// table is the profile's, moved to its own address; it shows what the server returned and grants
// nothing.

export function SecurityDevices({ api, onSignOut }: { api: Api; onSignOut: () => void }) {
  const navigate = useNavigate();
  const t = text.securityDevices;
  return (
    <section className={`${portalCardClass} ${portalResourcesClass}`} aria-labelledby="portal-devices-title">
      <div className={portalSectionHeadClass}>
        <h1 id="portal-devices-title">{t.title}</h1>
        <Button type="button" variant="secondary" onClick={() => navigate("/security")}>{t.back}</Button>
      </div>
      <p className={mutedTextClass}>{t.intro}</p>
      <MyDevices api={api} onSignOut={onSignOut} />
    </section>
  );
}
