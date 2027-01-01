-- ADR-0250 (c): the sites without any connected agent, and whether it was said on the audit trail.
CREATE TABLE IF NOT EXISTS agent_site_outages (
    site   TEXT PRIMARY KEY REFERENCES agent_sites(name),
    since  TIMESTAMPTZ NOT NULL DEFAULT now(),
    told   BOOLEAN NOT NULL DEFAULT false
);
