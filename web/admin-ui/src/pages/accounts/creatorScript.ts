// What the database administrator reads, adapts, then runs before an account creates the accounts of
// its sessions (ADR-0240 §3). OpenBastion runs nothing of it, and does not choose the rights of the
// profile: they are left as comments.

const quoted = (name: string): string => `"${name.replaceAll('"', '""')}"`;

export interface ScriptWords { read: string; profile: string; rights: string; creator: string }

// Undefined when a name holds a control character: a line break would leave its comment.
export function creatorScript(names: { creator: string; profile: string; database: string }, words: ScriptWords): string | undefined {
  // eslint-disable-next-line no-control-regex
  if (Object.values(names).some((name) => name === "" || /[\u0000-\u001f\u007f\u0085\u2028\u2029]/.test(name))) return undefined;
  const creator = quoted(names.creator), profile = quoted(names.profile), database = quoted(names.database);
  return `-- ${words.read}

-- ${words.profile}
CREATE ROLE ${profile} NOLOGIN;

-- ${words.rights}
-- GRANT CONNECT ON DATABASE ${database} TO ${profile};
-- GRANT USAGE ON SCHEMA public TO ${profile};
-- GRANT SELECT ON ALL TABLES IN SCHEMA public TO ${profile};

-- ${words.creator}
ALTER ROLE ${creator} NOSUPERUSER CREATEROLE NOCREATEDB NOREPLICATION NOBYPASSRLS;
GRANT ${profile} TO ${creator} WITH ADMIN TRUE, INHERIT FALSE, SET FALSE;
`;
}
