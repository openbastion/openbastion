package engine

import (
	"strings"

	"github.com/openbastion/openbastion/pkg/workbench"
)

// The reads of the explorer (ADR-0237 §6): fixed statements, recorded like any other. Their names are
// all qualified, operators included: the search path belongs to the target.
const (
	eq          = " OPERATOR(pg_catalog.=) "
	explorerTag = "/* explorer */ "

	exploreSchemas = `SELECT n.nspname AS schema FROM pg_catalog.pg_namespace n
WHERE NOT pg_catalog.starts_with(n.nspname::pg_catalog.text, 'pg_toast') AND NOT pg_catalog.starts_with(n.nspname::pg_catalog.text, 'pg_temp_')
AND pg_catalog.has_schema_privilege(n.oid, 'USAGE') ORDER BY pg_catalog.starts_with(n.nspname::pg_catalog.text, 'pg_') OR n.nspname` + eq + `'information_schema', n.nspname`

	exploreRelations = `SELECT c.relname AS name, CASE WHEN c.relkind` + eq + `'r' THEN 'table' WHEN c.relkind` + eq + `'p' THEN 'partitioned table' WHEN c.relkind` + eq + `'v' THEN 'view' WHEN c.relkind` + eq + `'m' THEN 'materialized view' WHEN c.relkind` + eq + `'f' THEN 'foreign table' ELSE 'sequence' END AS kind,
c.reltuples::pg_catalog.int8 AS estimated_rows, pg_catalog.obj_description(c.oid, 'pg_class') AS comment
FROM pg_catalog.pg_class c JOIN pg_catalog.pg_namespace n ON n.oid` + eq + `c.relnamespace
WHERE n.nspname` + eq + `$schema AND c.relkind` + eq + `ANY ('{r,p,v,m,f,S}'::pg_catalog."char"[]) ORDER BY c.relname`

	exploreColumns = `SELECT a.attname AS name, pg_catalog.format_type(a.atttypid, a.atttypmod) AS type, a.attnotnull AS not_null,
pg_catalog.pg_get_expr(d.adbin, d.adrelid) AS default, pg_catalog.col_description(a.attrelid, a.attnum) AS comment
FROM pg_catalog.pg_attribute a JOIN pg_catalog.pg_class c ON c.oid` + eq + `a.attrelid JOIN pg_catalog.pg_namespace n ON n.oid` + eq + `c.relnamespace
LEFT JOIN pg_catalog.pg_attrdef d ON d.adrelid` + eq + `a.attrelid AND d.adnum` + eq + `a.attnum
WHERE n.nspname` + eq + `$schema AND c.relname` + eq + `$relation AND a.attnum OPERATOR(pg_catalog.>) 0 AND NOT a.attisdropped ORDER BY a.attnum`

	exploreIndexes = `SELECT i.relname AS name, x.indisprimary AS primary_key, x.indisunique AS unique, pg_catalog.pg_get_indexdef(i.oid) AS definition
FROM pg_catalog.pg_index x JOIN pg_catalog.pg_class i ON i.oid` + eq + `x.indexrelid JOIN pg_catalog.pg_class c ON c.oid` + eq + `x.indrelid JOIN pg_catalog.pg_namespace n ON n.oid` + eq + `c.relnamespace
WHERE n.nspname` + eq + `$schema AND c.relname` + eq + `$relation ORDER BY i.relname`

	// PostgreSQL 18 writes each NOT NULL down as a constraint: the columns already say it.
	exploreConstraints = `SELECT k.conname AS name, pg_catalog.pg_get_constraintdef(k.oid) AS definition
FROM pg_catalog.pg_constraint k JOIN pg_catalog.pg_class c ON c.oid` + eq + `k.conrelid JOIN pg_catalog.pg_namespace n ON n.oid` + eq + `c.relnamespace
WHERE n.nspname` + eq + `$schema AND c.relname` + eq + `$relation AND k.contype OPERATOR(pg_catalog.<>) 'n'::"char" ORDER BY k.conname`
)

func (c *postgreSQL) Explore(r workbench.Request) string {
	statement := map[string]string{
		workbench.ExploreSchemas:     exploreSchemas,
		workbench.ExploreRelations:   exploreRelations,
		workbench.ExploreColumns:     exploreColumns,
		workbench.ExploreIndexes:     exploreIndexes,
		workbench.ExploreConstraints: exploreConstraints,
	}[r.What]
	if statement == "" {
		return ""
	}
	return explorerTag + strings.NewReplacer("$schema", quoteLiteral(r.Schema), "$relation", quoteLiteral(r.Relation)).Replace(statement)
}

// quoteLiteral writes s as a constant whose meaning no setting of the target changes: the E form
// reads a backslash the same way whatever standard_conforming_strings says.
func quoteLiteral(s string) string {
	return `E'` + strings.NewReplacer(`\`, `\\`, `'`, `''`).Replace(s) + `'`
}
