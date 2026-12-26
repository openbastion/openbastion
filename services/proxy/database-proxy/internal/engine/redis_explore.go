package engine

import (
	"strconv"
	"strings"

	"github.com/openbastion/openbastion/pkg/workbench"
	"github.com/openbastion/openbastion/services/proxy/database-proxy/internal/redisclient"
)

// redisPage is how many entries of a key are read at a time. A scan of the keys looks at more, and
// stays under the rows of a result: a target may give a few more than it is asked.
const (
	redisPage = 100
	redisScan = 500
)

// Explore writes the reads of the explorer (ADR-0237 §6): one command each, whose cost is bounded at the
// target. None of them reads a whole key. An open transaction would take them for its own: none is
// written then.
func (c *redis) Explore(r workbench.Request) string {
	if c.transaction != TransactionIdle {
		return ""
	}
	if r.What == workbench.ExploreKeys {
		command := "SCAN " + cursor(r.Cursor)
		if r.Prefix != "" {
			command += " MATCH " + redisclient.Quote([]byte(literal.Replace(r.Prefix)+"*"))
		}
		return command + " COUNT " + strconv.Itoa(redisScan)
	}
	named, err := redisclient.Split(r.Key)
	if err != nil && r.Key != `""` {
		return ""
	}
	if r.Key == `""` {
		named = [][]byte{{}}
	}
	if len(named) != 1 {
		return ""
	}
	key := redisclient.Quote(named[0])
	switch r.What {
	case workbench.ExploreKeyType:
		return "TYPE " + key
	case workbench.ExploreKeyExpiry:
		return "PTTL " + key
	case workbench.ExploreKeyValue:
		return keyValue(key, r.Kind, r.Cursor)
	}
	return ""
}

func keyValue(key, kind, from string) string {
	count := " COUNT " + strconv.Itoa(redisPage)
	switch kind {
	case "string": // one byte more than is shown, which says there is more
		return "GETRANGE " + key + " 0 " + strconv.Itoa(workbench.MaxCellBytes)
	case "hash":
		return "HSCAN " + key + " " + cursor(from) + count
	case "set":
		return "SSCAN " + key + " " + cursor(from) + count
	case "list", "zset":
		start, err := strconv.ParseInt(cursor(from), 10, 62)
		if err != nil {
			return ""
		}
		ranks := " " + strconv.FormatInt(start, 10) + " " + strconv.FormatInt(start+redisPage-1, 10)
		if kind == "list" {
			return "LRANGE " + key + ranks
		}
		return "ZRANGE " + key + ranks + " WITHSCORES"
	case "stream": // the last entries first; from is the oldest one shown
		end := "+"
		if from != "" {
			end = "(" + from
		}
		return "XREVRANGE " + key + " " + end + " -" + count
	}
	return ""
}

func cursor(from string) string {
	if from == "" {
		return "0"
	}
	return from
}

// literal writes a text as a pattern that only matches it.
var literal = strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`, `]`, `\]`)
