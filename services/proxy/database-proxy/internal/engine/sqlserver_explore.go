package engine

import (
	"strings"

	"github.com/openbastion/openbastion/pkg/workbench"
)

// The reads of the explorer (ADR-0237 §6), from SQL Server 2017 on. The schemas from 16384 are those
// of the fixed roles, which nobody fills.
const (
	sqlServerSchemas = "SELECT name AS [schema] FROM sys.schemas WHERE schema_id NOT BETWEEN 16384 AND 16399 AND schema_id <> 2\n" +
		"ORDER BY CASE WHEN name = SCHEMA_NAME() THEN 0 WHEN schema_id IN (3, 4) THEN 2 ELSE 1 END, name"

	sqlServerRelations = "SELECT o.name AS [name], CASE o.type WHEN 'V' THEN 'view' ELSE 'table' END AS [kind],\n" +
		"(SELECT SUM(p.rows) FROM sys.partitions AS p WHERE p.object_id = o.object_id AND p.index_id IN (0, 1)) AS [estimated_rows],\n" +
		"(SELECT CONVERT(nvarchar(4000), e.value) FROM sys.extended_properties AS e WHERE e.class = 1 AND e.major_id = o.object_id AND e.minor_id = 0 AND e.name = 'MS_Description') AS [comment]\n" +
		"FROM sys.all_objects AS o WHERE o.type IN ('U', 'V') AND o.schema_id = SCHEMA_ID($schema) ORDER BY o.name"

	sqlServerRelation = "(SELECT object_id FROM sys.all_objects WHERE type IN ('U', 'V') AND schema_id = SCHEMA_ID($schema) AND name = $relation)"

	sqlServerColumns = "SELECT c.name AS [name], CONCAT(TYPE_NAME(c.user_type_id), CASE\n" +
		"  WHEN TYPE_NAME(c.user_type_id) IN ('varchar', 'char', 'varbinary', 'binary') THEN CONCAT('(', IIF(c.max_length = -1, 'max', CONVERT(varchar(11), c.max_length)), ')')\n" +
		"  WHEN TYPE_NAME(c.user_type_id) IN ('nvarchar', 'nchar') THEN CONCAT('(', IIF(c.max_length = -1, 'max', CONVERT(varchar(11), c.max_length / 2)), ')')\n" +
		"  WHEN TYPE_NAME(c.user_type_id) IN ('decimal', 'numeric') THEN CONCAT('(', c.precision, ',', c.scale, ')')\n" +
		"  WHEN TYPE_NAME(c.user_type_id) IN ('time', 'datetime2', 'datetimeoffset') THEN CONCAT('(', c.scale, ')') END) AS [type],\n" +
		"IIF(c.is_nullable = 0, 'yes', 'no') AS [not_null], OBJECT_DEFINITION(c.default_object_id) AS [default],\n" +
		"CASE WHEN c.is_identity = 1 THEN 'identity' WHEN c.is_computed = 1 THEN (SELECT 'computed ' + k.definition FROM sys.computed_columns AS k WHERE k.object_id = c.object_id AND k.column_id = c.column_id) END AS [extra],\n" +
		"(SELECT CONVERT(nvarchar(4000), e.value) FROM sys.extended_properties AS e WHERE e.class = 1 AND e.major_id = c.object_id AND e.minor_id = c.column_id AND e.name = 'MS_Description') AS [comment]\n" +
		"FROM sys.all_columns AS c WHERE c.object_id = " + sqlServerRelation + " ORDER BY c.column_id"

	sqlServerIndexColumns = "(SELECT STRING_AGG(CONVERT(nvarchar(max), QUOTENAME(COL_NAME(k.object_id, k.column_id))), ', ') WITHIN GROUP (ORDER BY k.key_ordinal, k.index_column_id)\n" +
		"  FROM sys.index_columns AS k WHERE k.object_id = i.object_id AND k.index_id = i.index_id AND k.is_included_column = 0)"

	sqlServerIndexes = "SELECT i.name AS [name], IIF(i.is_primary_key = 1, 'yes', 'no') AS [primary_key], IIF(i.is_unique = 1, 'yes', 'no') AS [unique],\n" +
		"CONCAT(i.type_desc COLLATE DATABASE_DEFAULT, ' (', " + sqlServerIndexColumns + ", ')', ' WHERE ' + i.filter_definition) AS [definition]\n" +
		"FROM sys.indexes AS i WHERE i.object_id = " + sqlServerRelation + " AND i.index_id > 0 ORDER BY i.is_primary_key DESC, i.name"

	sqlServerConstraints = "SELECT i.name AS [name], CONCAT(IIF(i.is_primary_key = 1, 'PRIMARY KEY', 'UNIQUE'), ' (', " + sqlServerIndexColumns + ", ')') AS [definition], IIF(i.is_primary_key = 1, 0, 1) AS [rank]\n" +
		"FROM sys.indexes AS i WHERE i.object_id = " + sqlServerRelation + " AND (i.is_primary_key = 1 OR i.is_unique_constraint = 1)\n" +
		"UNION ALL SELECT f.name, CONCAT('FOREIGN KEY (', STRING_AGG(CONVERT(nvarchar(max), QUOTENAME(COL_NAME(k.parent_object_id, k.parent_column_id))), ', ') WITHIN GROUP (ORDER BY k.constraint_column_id),\n" +
		"  ') REFERENCES ', QUOTENAME(OBJECT_SCHEMA_NAME(f.referenced_object_id)), '.', QUOTENAME(OBJECT_NAME(f.referenced_object_id)), ' (',\n" +
		"  STRING_AGG(CONVERT(nvarchar(max), QUOTENAME(COL_NAME(k.referenced_object_id, k.referenced_column_id))), ', ') WITHIN GROUP (ORDER BY k.constraint_column_id), ')'), 2\n" +
		"FROM sys.foreign_keys AS f JOIN sys.foreign_key_columns AS k ON k.constraint_object_id = f.object_id WHERE f.parent_object_id = " + sqlServerRelation + " GROUP BY f.name, f.referenced_object_id\n" +
		"UNION ALL SELECT h.name, 'CHECK ' + h.definition, 3 FROM sys.check_constraints AS h WHERE h.parent_object_id = " + sqlServerRelation + "\n" +
		"ORDER BY [rank], [name]"
)

func (c *sqlServer) Explore(r workbench.Request) string {
	statement := map[string]string{
		workbench.ExploreSchemas:     sqlServerSchemas,
		workbench.ExploreRelations:   sqlServerRelations,
		workbench.ExploreColumns:     sqlServerColumns,
		workbench.ExploreIndexes:     sqlServerIndexes,
		workbench.ExploreConstraints: sqlServerConstraints,
	}[r.What]
	if statement == "" {
		return ""
	}
	literal := func(s string) string { return "N'" + strings.ReplaceAll(s, "'", "''") + "'" }
	return explorerTag + strings.NewReplacer("$schema", literal(r.Schema), "$relation", literal(r.Relation)).Replace(statement)
}
