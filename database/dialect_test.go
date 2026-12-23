package database

import (
	"testing"

	"gorm.io/gorm"
)

func TestDialect(t *testing.T) {
	t.Run("parse", func(t *testing.T) {
		for _, name := range []string{"mysql", "postgres", "sqlite"} {
			got, ok := ParseDialect(name)
			if !ok || string(got) != name {
				t.Fatalf("ParseDialect(%q) = (%q, %v)", name, got, ok)
			}
		}
		for _, name := range []string{"", "MySQL", "PostgreSQL", "oracle", "postgresql"} {
			if got, ok := ParseDialect(name); ok || got != "" {
				t.Fatalf("ParseDialect(%q) = (%q, %v), want (\"\", false)", name, got, ok)
			}
		}
	})

	t.Run("dialector name nil safety", func(t *testing.T) {
		if got := DialectorName(nil); got != "" {
			t.Fatalf("DialectorName(nil) = %q, want empty", got)
		}
		if got := DialectorName(&gorm.DB{}); got != "" {
			t.Fatalf("DialectorName(empty db) = %q, want empty", got)
		}
		if got := DialectorName(&gorm.DB{Config: &gorm.Config{}}); got != "" {
			t.Fatalf("DialectorName(nil dialector) = %q, want empty", got)
		}
		if _, ok := ParseDialect(DialectorName(&gorm.DB{})); ok {
			t.Fatal("ParseDialect(empty dialector name) succeeded")
		}
	})

	t.Run("zero value methods", func(t *testing.T) {
		var d Dialect
		if got := d.QuoteIdentifier("x"); got != `"x"` {
			t.Fatalf("zero QuoteIdentifier = %q", got)
		}
		if got := d.RebindPlaceholders("SELECT ?"); got != "SELECT ?" {
			t.Fatalf("zero RebindPlaceholders = %q", got)
		}
		if d.SupportsDeleteReturning() {
			t.Fatal("zero SupportsDeleteReturning = true, want false")
		}
	})

	t.Run("quote identifier", func(t *testing.T) {
		cases := []struct {
			dialect Dialect
			name    string
			want    string
		}{
			{DialectMySQL, "users", "`users`"},
			{DialectMySQL, "a`b", "`a``b`"},
			{DialectMySQL, `a"b`, "`a\"b`"},
			{DialectPostgres, "users", `"users"`},
			{DialectPostgres, `a"b`, `"a""b"`},
			{DialectPostgres, "a`b", `"a` + "`" + `b"`},
			{DialectSQLite, "users", `"users"`},
			{DialectSQLite, `a"b`, `"a""b"`},
		}
		for _, tc := range cases {
			if got := tc.dialect.QuoteIdentifier(tc.name); got != tc.want {
				t.Fatalf("%s QuoteIdentifier(%q) = %q, want %q", tc.dialect, tc.name, got, tc.want)
			}
		}
	})

	t.Run("rebind placeholders", func(t *testing.T) {
		query := "SELECT * FROM t WHERE a = ? AND b = ? AND c = ?"
		if got, want := DialectPostgres.RebindPlaceholders(query), "SELECT * FROM t WHERE a = $1 AND b = $2 AND c = $3"; got != want {
			t.Fatalf("postgres RebindPlaceholders = %q, want %q", got, want)
		}
		for _, d := range []Dialect{DialectMySQL, DialectSQLite} {
			if got := d.RebindPlaceholders(query); got != query {
				t.Fatalf("%s RebindPlaceholders = %q, want unchanged", d, got)
			}
		}
		if got := DialectPostgres.RebindPlaceholders("SELECT 1"); got != "SELECT 1" {
			t.Fatalf("postgres RebindPlaceholders without ? = %q", got)
		}
		many := "?,?,?,?,?,?,?,?,?,?,?"
		want := "$1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11"
		if got := DialectPostgres.RebindPlaceholders(many); got != want {
			t.Fatalf("postgres RebindPlaceholders(many) = %q, want %q", got, want)
		}
	})

	t.Run("supports delete returning", func(t *testing.T) {
		cases := map[Dialect]bool{
			DialectMySQL:    false,
			DialectPostgres: true,
			DialectSQLite:   true,
		}
		for d, want := range cases {
			if got := d.SupportsDeleteReturning(); got != want {
				t.Fatalf("%s SupportsDeleteReturning = %v, want %v", d, got, want)
			}
		}
	})
}
