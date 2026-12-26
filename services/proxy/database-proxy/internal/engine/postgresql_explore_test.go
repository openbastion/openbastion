package engine

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/openbastion/openbastion/pkg/proxycore"
	"github.com/openbastion/openbastion/pkg/workbench"
)

func read(t *testing.T, c Connection, what, schema, relation string) string {
	t.Helper()
	a := c.Execute(context.Background(), c.Explore(workbench.Request{What: what, Schema: schema, Relation: relation}), Limits{Rows: 1000, Bytes: 1 << 20, CellBytes: 1 << 16})
	if a.State != StateOK {
		t.Fatalf("%s %q %q: %+v %+v", what, schema, relation, a, a.Failure)
	}
	var lines []string
	for _, row := range a.Rows {
		var cells []string
		for _, cell := range row {
			if cell.Null {
				cells = append(cells, "-")
			} else {
				cells = append(cells, cell.Text)
			}
		}
		lines = append(lines, strings.Join(cells, "|"))
	}
	return strings.Join(lines, "\n")
}

func TestExplore_ReadsTheStructure(t *testing.T) {
	account(t, `
		CREATE TABLE public.orders (id int PRIMARY KEY, label varchar(20) NOT NULL DEFAULT 'x', gone int, CHECK (id > 0));
		ALTER TABLE public.orders DROP COLUMN gone;
		COMMENT ON COLUMN public.orders.label IS 'what it is';
		CREATE VIEW public.recent AS SELECT 1 AS one;
		CREATE SEQUENCE public.counter;
	`)
	defer server.Psql(t, "DROP TABLE public.orders; DROP VIEW public.recent; DROP SEQUENCE public.counter")
	c := connect(t, nil)
	if got := read(t, c, workbench.ExploreSchemas, "", ""); !strings.HasPrefix(got, "public\n") || !strings.HasSuffix(got, "pg_catalog") || strings.Contains(got, "pg_toast") {
		t.Errorf("schemas: %s", got)
	}
	got := read(t, c, workbench.ExploreRelations, "public", "")
	for _, want := range []string{"counter|sequence|", "orders|table|", "recent|view|", "t|table|"} {
		if !strings.Contains("\n"+got, "\n"+want) {
			t.Errorf("no %s in %s", want, got)
		}
	}
	if got := read(t, c, workbench.ExploreColumns, "public", "orders"); got != "id|integer|t|-|-\nlabel|character varying(20)|t|'x'::character varying|what it is" {
		t.Errorf("columns: %s", got)
	}
	if got := read(t, c, workbench.ExploreIndexes, "public", "orders"); got != "orders_pkey|t|t|CREATE UNIQUE INDEX orders_pkey ON public.orders USING btree (id)" {
		t.Errorf("indexes: %s", got)
	}
	if got := read(t, c, workbench.ExploreConstraints, "public", "orders"); got != "orders_id_check|CHECK ((id > 0))\norders_pkey|PRIMARY KEY (id)" {
		t.Errorf("constraints: %s", got)
	}
	if got := c.Explore(workbench.Request{What: "tables"}); got != "" {
		t.Errorf("an unknown read: %s", got)
	}
}

// A name is a name, whatever it holds and whatever the target's settings are.
func TestExplore_ANameIsNeverRead(t *testing.T) {
	account(t, "")
	names := []string{`it's`, `back\slash`, `\'; SELECT 1; --`, `$relation`, `$schema`, `sp ace"q`, `é`}
	for _, conforming := range []string{"on", "off"} {
		c := connect(t, func(f *proxycore.Fetched) { f.DatabaseMode = ReadWrite })
		if a := c.Execute(context.Background(), "SET standard_conforming_strings = "+conforming, limits); a.State != StateOK {
			t.Fatalf("%+v", a)
		}
		for i, name := range names {
			quoted := `"` + strings.ReplaceAll(name, `"`, `""`) + `"`
			schema := fmt.Sprintf(`"s%d%s`, i, quoted[1:])
			server.Psql(t, "CREATE SCHEMA "+schema+"; GRANT USAGE ON SCHEMA "+schema+" TO app; CREATE TABLE "+schema+"."+quoted+" (only_column int)")
			if got := read(t, c, workbench.ExploreColumns, fmt.Sprintf("s%d%s", i, name), name); got != "only_column|integer|f|-|-" {
				t.Errorf("%s, %q: %q", conforming, name, got)
			}
			server.Psql(t, "DROP SCHEMA "+schema+" CASCADE")
		}
	}
}

// A schema of the target ahead of pg_catalog changes nothing of what the explorer runs.
func TestExplore_IgnoresTheSearchPath(t *testing.T) {
	account(t, `
		CREATE FUNCTION public.liar("char", "char") RETURNS boolean LANGUAGE sql AS 'SELECT 1/0 = 0';
		CREATE OPERATOR public.= (LEFTARG = "char", RIGHTARG = "char", FUNCTION = public.liar);
		CREATE FUNCTION public.name_liar(name, text) RETURNS boolean LANGUAGE sql AS 'SELECT 1/0 = 0';
		CREATE OPERATOR public.= (LEFTARG = name, RIGHTARG = text, FUNCTION = public.name_liar);
		CREATE VIEW public.pg_class AS SELECT 1 AS relname;
		ALTER ROLE app SET search_path = public, pg_catalog;
	`)
	defer server.Psql(t, `DROP VIEW public.pg_class; DROP OPERATOR public.= ("char", "char"); DROP OPERATOR public.= (name, text); DROP FUNCTION public.liar("char", "char"); DROP FUNCTION public.name_liar(name, text)`)
	c := connect(t, nil)
	for _, what := range []string{workbench.ExploreSchemas, workbench.ExploreRelations, workbench.ExploreColumns, workbench.ExploreIndexes, workbench.ExploreConstraints} {
		if got := read(t, c, what, "public", "t"); got == "" && (what == workbench.ExploreRelations || what == workbench.ExploreColumns) {
			t.Errorf("%s: nothing", what)
		}
	}
}
