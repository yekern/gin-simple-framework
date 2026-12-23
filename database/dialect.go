package database

import (
	"strconv"
	"strings"

	"gorm.io/gorm"
)

// Dialect identifies a supported SQL dialect behind the shared primitives used
// by schema generation and feature packages.
type Dialect string

const (
	DialectMySQL    Dialect = "mysql"
	DialectPostgres Dialect = "postgres"
	DialectSQLite   Dialect = "sqlite"
)

// ParseDialect validates a gorm dialector name; only lowercase mysql, postgres
// and sqlite are accepted.
func ParseDialect(name string) (Dialect, bool) {
	switch Dialect(name) {
	case DialectMySQL, DialectPostgres, DialectSQLite:
		return Dialect(name), true
	default:
		return "", false
	}
}

// DialectorName returns db.Dialector.Name(), or "" when db or its dialector is
// nil.
func DialectorName(db *gorm.DB) string {
	if db == nil || db.Config == nil || db.Dialector == nil {
		return ""
	}
	return db.Dialector.Name()
}

// QuoteIdentifier quotes and escapes an identifier for the dialect.
func (d Dialect) QuoteIdentifier(name string) string {
	quote := `"`
	if d == DialectMySQL {
		quote = "`"
	}
	return quote + strings.ReplaceAll(name, quote, quote+quote) + quote
}

// RebindPlaceholders rewrites each ? placeholder to $1, $2... for PostgreSQL;
// other dialects return the query unchanged.
func (d Dialect) RebindPlaceholders(query string) string {
	if d != DialectPostgres {
		return query
	}
	var b strings.Builder
	b.Grow(len(query) + 8)
	n := 1
	for i := range len(query) {
		if query[i] == '?' {
			b.WriteByte('$')
			b.WriteString(strconv.Itoa(n))
			n++
		} else {
			b.WriteByte(query[i])
		}
	}
	return b.String()
}

// SupportsDeleteReturning reports whether the dialect supports
// DELETE ... RETURNING (SQLite and PostgreSQL do; MySQL does not).
func (d Dialect) SupportsDeleteReturning() bool {
	return d == DialectSQLite || d == DialectPostgres
}
