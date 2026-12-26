package engine

import (
	"slices"
	"strconv"

	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/celltext"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/redisclient"
)

// describeRedis lays a reply out in rows. The replies whose meaning is known have the columns that say
// it; any other is a value, a list of values, or, for lists in lists, each value with its place.
func describeRedis(command []string, r *redisclient.Reply, limits Limits) Answer {
	a := Answer{State: StateOK, Truncated: r.Truncated, Affected: 1}
	switch r.Kind {
	case redisclient.Status:
		a.Tag, a.Affected = r.Text, 0
		return a
	case redisclient.List:
	default:
		a.Columns = []Column{{Name: "value", Type: string(r.Kind)}}
		a.Rows = [][]Cell{{cell(r.Value)}}
		return a
	}
	list := r.Value
	if (command[0] == "SCAN" || command[0] == "HSCAN" || command[0] == "SSCAN" || command[0] == "ZSCAN") &&
		len(list.Items) == 2 && list.Items[0].Kind == redisclient.String && list.Items[1].Kind == redisclient.List {
		if a.Next = list.Items[0].Text; a.Next == "0" {
			a.Next = ""
		}
		list = list.Items[1]
	}
	a.Affected = list.Count
	column := func(names ...string) {
		for _, name := range names {
			a.Columns = append(a.Columns, Column{Name: name, Type: string(redisclient.String)})
		}
	}
	pairs := pairNames(command)
	switch {
	case pairs != nil && scalars(list.Items) && list.Count%2 == 0:
		column(pairs...)
		a.Affected /= 2
		for i := 0; i+1 < len(list.Items); i += 2 {
			a.Rows = append(a.Rows, []Cell{cell(list.Items[i]), cell(list.Items[i+1])})
		}
	case (command[0] == "XRANGE" || command[0] == "XREVRANGE") && entries(list.Items):
		column("id", "field", "value")
		for _, entry := range list.Items {
			fields := entry.Items[1].Items
			for i := 0; i+1 < len(fields); i += 2 {
				a.Rows = append(a.Rows, []Cell{cell(entry.Items[0]), cell(fields[i]), cell(fields[i+1])})
			}
		}
	case scalars(list.Items):
		name := "value"
		if command[0] == "SCAN" {
			name = "key"
		}
		column(name)
		for _, item := range list.Items {
			a.Rows = append(a.Rows, []Cell{cell(item)})
		}
	default:
		column("path", "type", "value")
		place(&a, "", list.Items)
	}
	bound(&a, limits)
	return a
}

// bound cuts the rows to what is allowed of them. Their bytes were counted as they were read, except
// for what a layout writes several times.
func bound(a *Answer, limits Limits) {
	size := 0
	for i, row := range a.Rows {
		for _, c := range row {
			size += celltext.JSONSize(c.Text)
		}
		if i >= limits.Rows || size > limits.Bytes {
			a.Rows, a.Truncated = a.Rows[:i], true
			return
		}
	}
}

func cell(v redisclient.Value) Cell {
	return Cell{Null: v.Kind == redisclient.Nil, Cut: v.Cut, Quoted: v.Quoted, Text: v.Text}
}

// scalars says whether items are plain values, that no kind has to be said of.
func scalars(items []redisclient.Value) bool {
	return !slices.ContainsFunc(items, func(v redisclient.Value) bool {
		return v.Kind == redisclient.List || v.Kind == redisclient.Error || v.Kind == redisclient.Status
	})
}

func entries(items []redisclient.Value) bool {
	return !slices.ContainsFunc(items, func(v redisclient.Value) bool {
		return len(v.Items) != 2 || v.Items[0].Kind != redisclient.String || v.Items[1].Kind != redisclient.List || !scalars(v.Items[1].Items)
	})
}

// pairNames are the columns of a reply that is a list of pairs.
func pairNames(command []string) []string {
	switch command[0] {
	case "HGETALL":
		return []string{"field", "value"}
	case "HSCAN":
		if !slices.Contains(command[min(3, len(command)):], "NOVALUES") {
			return []string{"field", "value"}
		}
	case "ZSCAN":
		return []string{"member", "score"}
	case "ZRANGE", "ZREVRANGE", "ZRANGEBYSCORE", "ZREVRANGEBYSCORE", "ZINTER", "ZUNION", "ZDIFF", "ZRANDMEMBER":
		if command[len(command)-1] == "WITHSCORES" {
			return []string{"member", "score"}
		}
	case "CONFIG":
		if len(command) > 1 && command[1] == "GET" {
			return []string{"name", "value"}
		}
	}
	return nil
}

// place writes each value of a list with its place: 2.1 is the first of the second.
func place(a *Answer, above string, items []redisclient.Value) {
	for i, item := range items {
		path := above + strconv.Itoa(i+1)
		if item.Kind == redisclient.List && len(item.Items) > 0 {
			place(a, path+".", item.Items)
			continue
		}
		a.Rows = append(a.Rows, []Cell{{Text: path}, {Text: string(item.Kind)}, cell(item)})
	}
}
