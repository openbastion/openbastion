package engine

import (
	"encoding/hex"
	"strings"

	"github.com/openbastion/openbastion/pkg/workbench"
)

// The reads of the explorer (ADR-0237 §6), in what MySQL and MariaDB both have. A name is compared
// twice: as the catalogue does, which finds it by its index, then byte for byte, for a catalogue that
// takes "T" for "t".
const (
	// The database of the account comes first: it is the one shown.
	mysqlSchemas = "SELECT schema_name AS `schema` FROM information_schema.schemata ORDER BY schema_name = DATABASE() DESC, schema_name IN ('information_schema', 'mysql', 'performance_schema', 'sys'), schema_name"

	mysqlRelations = "SELECT table_name AS `name`, CASE table_type WHEN 'BASE TABLE' THEN 'table' ELSE LOWER(table_type) END AS `kind`, table_rows AS `estimated_rows`, IF(table_type = 'VIEW', NULL, NULLIF(table_comment, '')) AS `comment`\n" +
		"FROM information_schema.tables WHERE table_schema = $schema AND HEX(table_schema) = HEX($schema) ORDER BY table_name"

	mysqlOfRelation = "table_schema = $schema AND table_name = $relation AND HEX(table_schema) = HEX($schema) AND HEX(table_name) = HEX($relation)"

	mysqlColumns = "SELECT column_name AS `name`, column_type AS `type`, IF(is_nullable = 'NO', 'yes', 'no') AS `not_null`, column_default AS `default`, NULLIF(extra, '') AS `extra`, NULLIF(column_comment, '') AS `comment`\n" +
		"FROM information_schema.columns WHERE " + mysqlOfRelation + " ORDER BY ordinal_position"

	mysqlIndexes = "SELECT index_name AS `name`, IF(index_name = 'PRIMARY', 'yes', 'no') AS `primary_key`, IF(MAX(non_unique) = 0, 'yes', 'no') AS `unique`,\n" +
		"CONCAT(MAX(index_type), ' (', GROUP_CONCAT(CONCAT(COALESCE(column_name, '(expression)'), IF(sub_part IS NULL, '', CONCAT('(', sub_part, ')'))) ORDER BY seq_in_index SEPARATOR ', '), ')') AS `definition`\n" +
		"FROM information_schema.statistics WHERE " + mysqlOfRelation + " GROUP BY index_name ORDER BY index_name = 'PRIMARY' DESC, index_name"

	// The keys come from the indexes: an account that only reads is not shown its constraints.
	mysqlConstraints = "SELECT `name`, `definition` FROM (SELECT index_name AS `name`, CONCAT(IF(index_name = 'PRIMARY', 'PRIMARY KEY', 'UNIQUE'), ' (', GROUP_CONCAT(COALESCE(CONCAT('`', REPLACE(column_name, '`', '``'), '`'), '(expression)') ORDER BY seq_in_index SEPARATOR ', '), ')') AS `definition`\n" +
		"FROM information_schema.statistics WHERE " + mysqlOfRelation + " AND non_unique = 0 GROUP BY index_name\n" +
		"UNION ALL SELECT constraint_name, CONCAT('FOREIGN KEY (', GROUP_CONCAT(CONCAT('`', REPLACE(column_name, '`', '``'), '`') ORDER BY ordinal_position SEPARATOR ', '), ') REFERENCES `', REPLACE(MAX(referenced_table_schema), '`', '``'), '`.`', REPLACE(MAX(referenced_table_name), '`', '``'), '` (', GROUP_CONCAT(CONCAT('`', REPLACE(referenced_column_name, '`', '``'), '`') ORDER BY ordinal_position SEPARATOR ', '), ')')\n" +
		"FROM information_schema.key_column_usage WHERE " + mysqlOfRelation + " AND referenced_table_name IS NOT NULL GROUP BY constraint_name) AS `all_keys` ORDER BY `name` = 'PRIMARY' DESC, `name`"
)

func (c *mySQL) Explore(what, schema, relation string) string {
	statement := map[string]string{
		workbench.ExploreSchemas:     mysqlSchemas,
		workbench.ExploreRelations:   mysqlRelations,
		workbench.ExploreColumns:     mysqlColumns,
		workbench.ExploreIndexes:     mysqlIndexes,
		workbench.ExploreConstraints: mysqlConstraints,
	}[what]
	if statement == "" {
		return ""
	}
	return explorerTag + strings.NewReplacer("$schema", mysqlLiteral(schema), "$relation", mysqlLiteral(relation)).Replace(statement)
}

// mysqlLiteral writes s as a constant whose meaning no setting of the target changes: a backslash is
// read in two ways, so that a text with one is written in hexadecimal.
func mysqlLiteral(s string) string {
	if strings.Contains(s, `\`) {
		return "CONVERT(0x" + hex.EncodeToString([]byte(s)) + " USING utf8mb4)"
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
