import { createContext, useContext, useEffect, useState, useSyncExternalStore, type ReactNode } from "react";
import { Button } from "@openbastion/ui";
import type { Api } from "../shared/api";
import { text } from "../shared/text";
import { TerminalWorkspace, type WorkspaceState } from "../pages/sessions/terminalWorkspace";
import { portalTerminalsOpenClass } from "./portal-classes";

const WorkspaceContext = createContext<TerminalWorkspace | null>(null);

// The open terminals of the signed-in person, above the pages (ADR-0201). Signing out unmounts this
// provider, which closes every one of them.
export function TerminalWorkspaceProvider({ api, requester, children }: { api: Api; requester: string; children: ReactNode }) {
  const [workspace] = useState(() => new TerminalWorkspace(api, requester));
  useEffect(() => () => workspace.dispose(), [workspace]);
  return <WorkspaceContext.Provider value={workspace}>{children}</WorkspaceContext.Provider>;
}

export function useTerminalWorkspace(): { workspace: TerminalWorkspace; state: WorkspaceState } {
  const workspace = useContext(WorkspaceContext);
  if (!workspace) throw new Error("useTerminalWorkspace must be used inside TerminalWorkspaceProvider");
  return { workspace, state: useSyncExternalStore(workspace.subscribe, workspace.snapshot) };
}

// On every other page: terminals that are open are never out of mind, since they stay connected and
// recorded.
export function OpenTerminals({ onReturn }: { onReturn: (sessionId: string) => void }) {
  const { state } = useTerminalWorkspace();
  const { current } = state;
  if (state.tabs.length === 0 || current === null) return null;
  return (
    <div role="status" className={portalTerminalsOpenClass}>
      <span>{text.terminal.stillOpen(state.tabs.length)}</span>
      <Button type="button" variant="secondary" onClick={() => onReturn(current)}>{text.terminal.back}</Button>
    </div>
  );
}
