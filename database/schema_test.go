package database

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sqlitedriver "github.com/glebarez/sqlite"
	mysqldriver "gorm.io/driver/mysql"
	postgresdriver "gorm.io/driver/postgres"
	"gorm.io/gorm"
)

type schemaRecorder struct {
	schema  *Schema
	capture *logCapture
}

func newSchemaRecorder(t *testing.T, dialect string) *schemaRecorder {
	t.Helper()
	logger, capture := newCaptureLogger(slog.LevelDebug)
	var dialector gorm.Dialector
	switch dialect {
	case "mysql":
		dialector = mysqldriver.New(mysqldriver.Config{
			DSN:                       "user:pass@tcp(127.0.0.1:3306)/app",
			SkipInitializeWithVersion: true,
		})
	case "postgres":
		dialector = postgresdriver.Open("postgres://user:pass@127.0.0.1:5432/app?sslmode=disable")
	case "sqlite":
		dialector = sqlitedriver.Open(":memory:")
	default:
		t.Fatalf("unsupported test dialect %q", dialect)
	}
	db, err := gorm.Open(dialector, &gorm.Config{
		DryRun:               true,
		DisableAutomaticPing: true,
		Logger:               newGormLogger(logger, "dryrun", true, time.Hour),
	})
	if err != nil {
		t.Fatalf("gorm.Open(%s): %v", dialect, err)
	}
	capture.reset()
	return &schemaRecorder{schema: NewSchema(t.Context(), db), capture: capture}
}

func (r *schemaRecorder) statements() []string {
	var statements []string
	for _, record := range r.capture.snapshot() {
		if record.Message != "sql" {
			continue
		}
		if sql, ok := record.Attrs["sql"].(string); ok {
			statements = append(statements, sql)
		}
	}
	return statements
}

func assertStatements(t *testing.T, got, want []string) {
	t.Helper()
	if len(got) != len(want) {
		t.Fatalf("statements count = %d, want %d\ngot:  %#v\nwant: %#v", len(got), len(want), got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("statement %d:\ngot:  %q\nwant: %q", i, got[i], want[i])
		}
	}
}

func oneColumnCreateSQL(dialect, column, definition string) string {
	quote := `"`
	if dialect == "mysql" {
		quote = "`"
	}
	return fmt.Sprintf("CREATE TABLE %sitems%s (\n  %s%s%s %s\n)", quote, quote, quote, column, quote, definition)
}

func TestSchemaSQL(t *testing.T) {
	type columnCase struct {
		name     string
		add      func(t *Table) *Column
		mysql    string
		postgres string
		sqlite   string
	}
	columnCases := []columnCase{
		{
			name:     "string default length",
			add:      func(t *Table) *Column { return t.String("c", 0) },
			mysql:    "VARCHAR(255) NOT NULL",
			postgres: "VARCHAR(255) NOT NULL",
			sqlite:   "VARCHAR(255) NOT NULL",
		},
		{
			name:     "char",
			add:      func(t *Table) *Column { return t.Char("c", 8) },
			mysql:    "CHAR(8) NOT NULL",
			postgres: "CHAR(8) NOT NULL",
			sqlite:   "CHAR(8) NOT NULL",
		},
		{
			name:     "text",
			add:      func(t *Table) *Column { return t.Text("c") },
			mysql:    "TEXT NOT NULL",
			postgres: "TEXT NOT NULL",
			sqlite:   "TEXT NOT NULL",
		},
		{
			name:     "tiny integer",
			add:      func(t *Table) *Column { return t.TinyInteger("c") },
			mysql:    "TINYINT NOT NULL",
			postgres: "SMALLINT NOT NULL",
			sqlite:   "INTEGER NOT NULL",
		},
		{
			name:     "small integer",
			add:      func(t *Table) *Column { return t.SmallInteger("c") },
			mysql:    "SMALLINT NOT NULL",
			postgres: "SMALLINT NOT NULL",
			sqlite:   "INTEGER NOT NULL",
		},
		{
			name:     "integer",
			add:      func(t *Table) *Column { return t.Integer("c") },
			mysql:    "INT NOT NULL",
			postgres: "INTEGER NOT NULL",
			sqlite:   "INTEGER NOT NULL",
		},
		{
			name:     "big integer",
			add:      func(t *Table) *Column { return t.BigInteger("c") },
			mysql:    "BIGINT NOT NULL",
			postgres: "BIGINT NOT NULL",
			sqlite:   "INTEGER NOT NULL",
		},
		{
			name:     "float",
			add:      func(t *Table) *Column { return t.Float("c") },
			mysql:    "FLOAT NOT NULL",
			postgres: "REAL NOT NULL",
			sqlite:   "REAL NOT NULL",
		},
		{
			name:     "double",
			add:      func(t *Table) *Column { return t.Double("c") },
			mysql:    "DOUBLE NOT NULL",
			postgres: "DOUBLE PRECISION NOT NULL",
			sqlite:   "REAL NOT NULL",
		},
		{
			name:     "decimal",
			add:      func(t *Table) *Column { return t.Decimal("c", 10, 2) },
			mysql:    "DECIMAL(10,2) NOT NULL",
			postgres: "NUMERIC(10,2) NOT NULL",
			sqlite:   "NUMERIC(10,2) NOT NULL",
		},
		{
			name:     "boolean",
			add:      func(t *Table) *Column { return t.Boolean("c") },
			mysql:    "TINYINT(1) NOT NULL",
			postgres: "BOOLEAN NOT NULL",
			sqlite:   "INTEGER NOT NULL",
		},
		{
			name:     "date",
			add:      func(t *Table) *Column { return t.Date("c") },
			mysql:    "DATE NOT NULL",
			postgres: "DATE NOT NULL",
			sqlite:   "DATE NOT NULL",
		},
		{
			name:     "time",
			add:      func(t *Table) *Column { return t.Time("c") },
			mysql:    "TIME NOT NULL",
			postgres: "TIME NOT NULL",
			sqlite:   "TIME NOT NULL",
		},
		{
			name:     "datetime",
			add:      func(t *Table) *Column { return t.DateTime("c") },
			mysql:    "DATETIME NOT NULL",
			postgres: "TIMESTAMP NOT NULL",
			sqlite:   "DATETIME NOT NULL",
		},
		{
			name:     "timestamp",
			add:      func(t *Table) *Column { return t.Timestamp("c") },
			mysql:    "TIMESTAMP NOT NULL",
			postgres: "TIMESTAMPTZ NOT NULL",
			sqlite:   "DATETIME NOT NULL",
		},
		{
			name:     "json",
			add:      func(t *Table) *Column { return t.JSON("c") },
			mysql:    "JSON NOT NULL",
			postgres: "JSONB NOT NULL",
			sqlite:   "TEXT NOT NULL",
		},
		{
			name:     "binary",
			add:      func(t *Table) *Column { return t.Binary("c") },
			mysql:    "BLOB NOT NULL",
			postgres: "BYTEA NOT NULL",
			sqlite:   "BLOB NOT NULL",
		},
		{
			name:     "uuid",
			add:      func(t *Table) *Column { return t.UUID("c") },
			mysql:    "CHAR(36) NOT NULL",
			postgres: "UUID NOT NULL",
			sqlite:   "TEXT NOT NULL",
		},
	}

	for _, dialect := range []string{"mysql", "postgres", "sqlite"} {
		t.Run(dialect+"/column types", func(t *testing.T) {
			recorder := newSchemaRecorder(t, dialect)
			for _, tc := range columnCases {
				t.Run(tc.name, func(t *testing.T) {
					recorder.capture.reset()
					if err := recorder.schema.Create("items", func(t *Table) { tc.add(t) }); err != nil {
						t.Fatalf("Create: %v", err)
					}
					definition := tc.mysql
					if dialect == "postgres" {
						definition = tc.postgres
					} else if dialect == "sqlite" {
						definition = tc.sqlite
					}
					assertStatements(t, recorder.statements(), []string{oneColumnCreateSQL(dialect, "c", definition)})
				})
			}

			t.Run("id", func(t *testing.T) {
				recorder.capture.reset()
				if err := recorder.schema.Create("items", func(t *Table) { t.ID() }); err != nil {
					t.Fatalf("Create: %v", err)
				}
				definition := map[string]string{
					"mysql":    "BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY",
					"postgres": "BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY",
					"sqlite":   "INTEGER PRIMARY KEY AUTOINCREMENT",
				}[dialect]
				assertStatements(t, recorder.statements(), []string{oneColumnCreateSQL(dialect, "id", definition)})
			})
		})

		t.Run(dialect+"/generic auto increment", func(t *testing.T) {
			recorder := newSchemaRecorder(t, dialect)
			err := recorder.schema.Create("seqs", func(t *Table) {
				t.Integer("seq").Primary().AutoIncrement().Unsigned()
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			definition := map[string]string{
				"mysql":    "INT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY",
				"postgres": "INTEGER NOT NULL GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY",
				"sqlite":   "INTEGER PRIMARY KEY AUTOINCREMENT",
			}[dialect]
			assertStatements(t, recorder.statements(), []string{
				fmt.Sprintf("CREATE TABLE %s (\n  %s %s\n)", quoteTable(dialect, "seqs"), quoteIdentifier(dialect, "seq"), definition),
			})
		})

		t.Run(dialect+"/column index default name", func(t *testing.T) {
			recorder := newSchemaRecorder(t, dialect)
			err := recorder.schema.Create("users", func(t *Table) {
				t.String("email", 128).Index()
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			want := []string{
				fmt.Sprintf("CREATE TABLE %s (\n  %s VARCHAR(128) NOT NULL\n)", quoteTable(dialect, "users"), quoteIdentifier(dialect, "email")),
				"CREATE INDEX " + quoteIdentifier(dialect, "users_email_index") +
					" ON " + quoteTable(dialect, "users") + " (" + quoteIdentifier(dialect, "email") + ")",
			}
			assertStatements(t, recorder.statements(), want)
		})

		t.Run(dialect+"/create modifiers indexes and comments", func(t *testing.T) {
			recorder := newSchemaRecorder(t, dialect)
			err := recorder.schema.Create("users", func(t *Table) {
				t.Comment("用户表")
				t.ID().Comment("主键")
				t.String("name", 64).Nullable().Default("O'Brien")
				t.String("email", 128).Unique()
				t.Integer("age").Unsigned().Default(18)
				t.Timestamp("created_at").DefaultRaw("CURRENT_TIMESTAMP")
				t.Index("idx_users_name_age", "name", "age")
				t.Unique("uniq_users_age", "age")
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			var want []string
			switch dialect {
			case "mysql":
				want = []string{
					"CREATE TABLE `users` (\n" +
						"  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '主键',\n" +
						"  `name` VARCHAR(64) NULL DEFAULT 'O''Brien',\n" +
						"  `email` VARCHAR(128) NOT NULL,\n" +
						"  `age` INT UNSIGNED NOT NULL DEFAULT 18,\n" +
						"  `created_at` TIMESTAMP NOT NULL DEFAULT CURRENT_TIMESTAMP\n" +
						") COMMENT='用户表'",
					"CREATE UNIQUE INDEX `users_email_unique` ON `users` (`email`)",
					"CREATE INDEX `idx_users_name_age` ON `users` (`name`, `age`)",
					"CREATE UNIQUE INDEX `uniq_users_age` ON `users` (`age`)",
				}
			case "postgres":
				want = []string{
					"CREATE TABLE \"users\" (\n" +
						"  \"id\" BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,\n" +
						"  \"name\" VARCHAR(64) NULL DEFAULT 'O''Brien',\n" +
						"  \"email\" VARCHAR(128) NOT NULL,\n" +
						"  \"age\" INTEGER NOT NULL DEFAULT 18,\n" +
						"  \"created_at\" TIMESTAMPTZ NOT NULL DEFAULT CURRENT_TIMESTAMP\n" +
						")",
					"CREATE UNIQUE INDEX \"users_email_unique\" ON \"users\" (\"email\")",
					"CREATE INDEX \"idx_users_name_age\" ON \"users\" (\"name\", \"age\")",
					"CREATE UNIQUE INDEX \"uniq_users_age\" ON \"users\" (\"age\")",
					"COMMENT ON TABLE \"users\" IS '用户表'",
					"COMMENT ON COLUMN \"users\".\"id\" IS '主键'",
				}
			case "sqlite":
				want = []string{
					"CREATE TABLE \"users\" (\n" +
						"  \"id\" INTEGER PRIMARY KEY AUTOINCREMENT,\n" +
						"  \"name\" VARCHAR(64) NULL DEFAULT 'O''Brien',\n" +
						"  \"email\" VARCHAR(128) NOT NULL,\n" +
						"  \"age\" INTEGER NOT NULL DEFAULT 18,\n" +
						"  \"created_at\" DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP\n" +
						")",
					"CREATE UNIQUE INDEX \"users_email_unique\" ON \"users\" (\"email\")",
					"CREATE INDEX \"idx_users_name_age\" ON \"users\" (\"name\", \"age\")",
					"CREATE UNIQUE INDEX \"uniq_users_age\" ON \"users\" (\"age\")",
				}
			}
			assertStatements(t, recorder.statements(), want)
		})

		t.Run(dialect+"/table operations", func(t *testing.T) {
			recorder := newSchemaRecorder(t, dialect)
			check := func(run func() error, want string) {
				t.Helper()
				recorder.capture.reset()
				if err := run(); err != nil {
					t.Fatalf("operation failed: %v", err)
				}
				assertStatements(t, recorder.statements(), []string{want})
			}
			quote := `"`
			if dialect == "mysql" {
				quote = "`"
			}
			check(func() error { return recorder.schema.DropTable("users") }, "DROP TABLE "+quote+"users"+quote)
			check(func() error { return recorder.schema.DropTableIfExists("users") }, "DROP TABLE IF EXISTS "+quote+"users"+quote)
			rename := "ALTER TABLE " + quote + "users" + quote + " RENAME TO " + quote + "members" + quote
			if dialect == "mysql" {
				rename = "RENAME TABLE " + quote + "users" + quote + " TO " + quote + "members" + quote
			}
			check(func() error { return recorder.schema.RenameTable("users", "members") }, rename)
			truncate := "TRUNCATE TABLE " + quote + "users" + quote
			if dialect == "sqlite" {
				truncate = "DELETE FROM " + quote + "users" + quote
			}
			check(func() error { return recorder.schema.TruncateTable("users") }, truncate)
		})
	}
}

func TestSchemaEscaping(t *testing.T) {
	cases := []struct {
		dialect string
		table   string
		column  string
		want    []string
	}{
		{
			dialect: "mysql",
			table:   "sch.us`ers",
			column:  "na`me",
			want: []string{
				"CREATE TABLE `sch`.`us``ers` (\n" +
					"  `na``me` VARCHAR(10) NOT NULL DEFAULT 'O''Brien \\\\ path' COMMENT 'it''s \\\\ ok'\n" +
					") COMMENT='表''s \\\\ ok'",
			},
		},
		{
			dialect: "postgres",
			table:   "sch.us\"ers",
			column:  "na\"me",
			want: []string{
				"CREATE TABLE \"sch\".\"us\"\"ers\" (\n" +
					"  \"na\"\"me\" VARCHAR(10) NOT NULL DEFAULT 'O''Brien \\ path'\n" +
					")",
				"COMMENT ON TABLE \"sch\".\"us\"\"ers\" IS '表''s \\ ok'",
				"COMMENT ON COLUMN \"sch\".\"us\"\"ers\".\"na\"\"me\" IS 'it''s \\ ok'",
			},
		},
		{
			dialect: "sqlite",
			table:   "sch.us\"ers",
			column:  "na\"me",
			want: []string{
				"CREATE TABLE \"sch\".\"us\"\"ers\" (\n" +
					"  \"na\"\"me\" VARCHAR(10) NOT NULL DEFAULT 'O''Brien \\ path'\n" +
					")",
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.dialect, func(t *testing.T) {
			recorder := newSchemaRecorder(t, tc.dialect)
			err := recorder.schema.Create(tc.table, func(t *Table) {
				t.Comment("表's \\ ok")
				t.String(tc.column, 10).Default("O'Brien \\ path").Comment("it's \\ ok")
			})
			if err != nil {
				t.Fatalf("Create: %v", err)
			}
			assertStatements(t, recorder.statements(), tc.want)
		})
	}
}

func TestSchemaComments(t *testing.T) {
	t.Run("mysql keeps comments inline", func(t *testing.T) {
		recorder := newSchemaRecorder(t, "mysql")
		err := recorder.schema.Create("articles", func(t *Table) {
			t.Comment("文章表")
			t.ID().Comment("主键")
			t.String("title", 100).Comment("标题")
			t.String("body", 0).Nullable()
			t.Index("idx_articles_title", "title")
		})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		want := []string{
			"CREATE TABLE `articles` (\n" +
				"  `id` BIGINT UNSIGNED NOT NULL AUTO_INCREMENT PRIMARY KEY COMMENT '主键',\n" +
				"  `title` VARCHAR(100) NOT NULL COMMENT '标题',\n" +
				"  `body` VARCHAR(255) NULL\n" +
				") COMMENT='文章表'",
			"CREATE INDEX `idx_articles_title` ON `articles` (`title`)",
		}
		assertStatements(t, recorder.statements(), want)
	})

	t.Run("postgres emits comment statements after indexes", func(t *testing.T) {
		recorder := newSchemaRecorder(t, "postgres")
		err := recorder.schema.Create("articles", func(t *Table) {
			t.Comment("文章表")
			t.ID().Comment("主键")
			t.String("title", 100).Comment("标题")
			t.String("body", 0).Nullable()
			t.Index("idx_articles_title", "title")
		})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		want := []string{
			"CREATE TABLE \"articles\" (\n" +
				"  \"id\" BIGINT GENERATED BY DEFAULT AS IDENTITY PRIMARY KEY,\n" +
				"  \"title\" VARCHAR(100) NOT NULL,\n" +
				"  \"body\" VARCHAR(255) NULL\n" +
				")",
			"CREATE INDEX \"idx_articles_title\" ON \"articles\" (\"title\")",
			"COMMENT ON TABLE \"articles\" IS '文章表'",
			"COMMENT ON COLUMN \"articles\".\"id\" IS '主键'",
			"COMMENT ON COLUMN \"articles\".\"title\" IS '标题'",
		}
		assertStatements(t, recorder.statements(), want)
	})

	t.Run("sqlite accepts comments without comment SQL", func(t *testing.T) {
		recorder := newSchemaRecorder(t, "sqlite")
		err := recorder.schema.Create("articles", func(t *Table) {
			t.Comment("文章表")
			t.ID().Comment("主键")
			t.String("title", 100).Comment("标题")
			t.String("body", 0).Nullable()
			t.Index("idx_articles_title", "title")
		})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		want := []string{
			"CREATE TABLE \"articles\" (\n" +
				"  \"id\" INTEGER PRIMARY KEY AUTOINCREMENT,\n" +
				"  \"title\" VARCHAR(100) NOT NULL,\n" +
				"  \"body\" VARCHAR(255) NULL\n" +
				")",
			"CREATE INDEX \"idx_articles_title\" ON \"articles\" (\"title\")",
		}
		got := recorder.statements()
		assertStatements(t, got, want)
		for _, statement := range got {
			if strings.Contains(strings.ToUpper(statement), "COMMENT ON") {
				t.Fatalf("sqlite emitted comment SQL: %q", statement)
			}
		}
	})
}

func assertValidationNoSQL(t *testing.T, dialect string, wantUnsupported bool, run func(*Schema) error) {
	t.Helper()
	recorder := newSchemaRecorder(t, dialect)
	err := run(recorder.schema)
	if err == nil {
		t.Fatalf("expected validation error")
	}
	if wantUnsupported && !errors.Is(err, ErrUnsupported) {
		t.Fatalf("error %v does not wrap ErrUnsupported", err)
	}
	if got := recorder.statements(); len(got) != 0 {
		t.Fatalf("validation failure executed SQL: %#v", got)
	}
}

func TestSchemaValidation(t *testing.T) {
	for _, dialect := range []string{"mysql", "postgres", "sqlite"} {
		t.Run(dialect, func(t *testing.T) {
			invalidCreate := []struct {
				name            string
				fn              func(t *Table)
				wantUnsupported bool
				skipOther       bool
			}{
				{name: "empty table", fn: func(t *Table) { t.ID() }, skipOther: true},
				{name: "empty create", fn: nil},
				{name: "empty closure", fn: func(*Table) {}},
				{name: "empty column name", fn: func(t *Table) { t.String("", 10) }},
				{name: "duplicate columns", fn: func(t *Table) {
					t.String("name", 10)
					t.Integer("name")
				}},
				{name: "empty index name", fn: func(t *Table) { t.String("name", 10).Index("") }},
				{name: "duplicate index name", fn: func(t *Table) {
					t.String("name", 10).Index("dup")
					t.Index("dup", "name")
				}},
				{name: "index without columns", fn: func(t *Table) { t.Index("idx") }},
				{name: "index with empty column", fn: func(t *Table) { t.Index("idx", "") }},
				{name: "auto increment non integer", fn: func(t *Table) { t.Float("f").AutoIncrement() }, wantUnsupported: true},
				{name: "invalid default type", fn: func(t *Table) { t.Integer("n").Default(struct{}{}) }},
				{name: "nil default", fn: func(t *Table) { t.Integer("n").Default(nil) }},
				{name: "nan default", fn: func(t *Table) { t.Float("n").Default(math.NaN()) }},
				{name: "empty default raw", fn: func(t *Table) { t.String("name", 10).DefaultRaw("") }},
				{name: "whitespace default raw", fn: func(t *Table) { t.String("name", 10).DefaultRaw("   ") }},
				{name: "decimal zero precision", fn: func(t *Table) { t.Decimal("price", 0, 0) }},
				{name: "decimal invalid scale", fn: func(t *Table) { t.Decimal("price", 5, 6) }},
				{name: "multiple primary columns", fn: func(t *Table) {
					t.Integer("a").Primary()
					t.Integer("b").Primary()
				}},
				{name: "multiple auto increment columns", fn: func(t *Table) {
					t.Integer("a").AutoIncrement()
					t.Integer("b").AutoIncrement()
				}},
				{name: "change in create", fn: func(t *Table) { t.String("name", 10).Change() }},
			}

			for _, tc := range invalidCreate {
				if tc.skipOther {
					continue
				}
				wantUnsupported := tc.wantUnsupported && dialect == "sqlite"
				if tc.wantUnsupported && dialect != "sqlite" {
					// MySQL and PostgreSQL reject non-integer auto increment as a
					// validation error, not as an unsupported dialect feature.
					wantUnsupported = false
				}
				t.Run("create/"+tc.name, func(t *testing.T) {
					assertValidationNoSQL(t, dialect, wantUnsupported, func(s *Schema) error {
						return s.Create("items", tc.fn)
					})
				})
			}

			t.Run("create/empty table name", func(t *testing.T) {
				assertValidationNoSQL(t, dialect, false, func(s *Schema) error {
					return s.Create("", func(t *Table) { t.ID() })
				})
			})
			t.Run("create/empty table name segment", func(t *testing.T) {
				assertValidationNoSQL(t, dialect, false, func(s *Schema) error {
					return s.Create("a..b", func(t *Table) { t.ID() })
				})
			})

			invalidTableOps := []struct {
				name string
				run  func(*Schema) error
			}{
				{name: "drop empty table", run: func(s *Schema) error { return s.DropTable("") }},
				{name: "drop missing segment", run: func(s *Schema) error { return s.DropTable("a. ") }},
				{name: "drop if exists empty table", run: func(s *Schema) error { return s.DropTableIfExists("") }},
				{name: "rename old empty", run: func(s *Schema) error { return s.RenameTable("", "users") }},
				{name: "rename new empty", run: func(s *Schema) error { return s.RenameTable("users", "") }},
				{name: "rename missing segment", run: func(s *Schema) error { return s.RenameTable("users", "a..b") }},
				{name: "truncate empty table", run: func(s *Schema) error { return s.TruncateTable("  ") }},
			}
			for _, tc := range invalidTableOps {
				t.Run(tc.name, func(t *testing.T) {
					assertValidationNoSQL(t, dialect, false, tc.run)
				})
			}

			if dialect == "sqlite" {
				t.Run("sqlite auto increment requires primary", func(t *testing.T) {
					assertValidationNoSQL(t, dialect, true, func(s *Schema) error {
						return s.Create("items", func(t *Table) { t.Integer("id").AutoIncrement() })
					})
				})
				t.Run("sqlite auto increment requires integer", func(t *testing.T) {
					assertValidationNoSQL(t, dialect, true, func(s *Schema) error {
						return s.Create("items", func(t *Table) { t.String("id", 10).Primary().AutoIncrement() })
					})
				})
			}
		})
	}

	t.Run("unsupported dialect", func(t *testing.T) {
		recorder := newSchemaRecorder(t, "sqlite")
		s := &Schema{ctx: t.Context(), db: recorder.schema.db, dialect: "oracle"}
		ops := []struct {
			name string
			run  func() error
		}{
			{name: "create", run: func() error { return s.Create("items", func(t *Table) { t.ID() }) }},
			{name: "drop", run: func() error { return s.DropTable("items") }},
			{name: "drop if exists", run: func() error { return s.DropTableIfExists("items") }},
			{name: "rename", run: func() error { return s.RenameTable("items", "next") }},
			{name: "truncate", run: func() error { return s.TruncateTable("items") }},
		}
		for _, op := range ops {
			t.Run(op.name, func(t *testing.T) {
				err := op.run()
				if !errors.Is(err, ErrUnsupported) {
					t.Fatalf("err = %v, want ErrUnsupported", err)
				}
			})
		}
		if got := recorder.statements(); len(got) != 0 {
			t.Fatalf("unsupported dialect executed SQL: %#v", got)
		}
	})

	t.Run("nil db", func(t *testing.T) {
		s := NewSchema(t.Context(), nil)
		if err := s.Create("items", func(t *Table) { t.ID() }); err == nil {
			t.Fatal("expected nil db error")
		}
	})
}

func newSQLiteSchemaForTest(t *testing.T) (*Schema, *gorm.DB) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "schema.sqlite")
	db, err := gorm.Open(sqlitedriver.Open(path), &gorm.Config{
		DisableAutomaticPing: true,
		Logger:               newGormLogger(discardLogger(), "sqlite", false, time.Hour),
	})
	if err != nil {
		t.Fatalf("gorm.Open: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("db.DB: %v", err)
	}
	t.Cleanup(func() {
		if err := sqlDB.Close(); err != nil {
			t.Fatalf("close sqlite: %v", err)
		}
	})
	return NewSchema(t.Context(), db), db
}

func sqliteTableExists(t *testing.T, db *gorm.DB, table string) bool {
	t.Helper()
	var count int64
	if err := db.Raw("SELECT COUNT(*) FROM sqlite_master WHERE type = 'table' AND name = ?", table).Scan(&count).Error; err != nil {
		t.Fatalf("query sqlite_master: %v", err)
	}
	return count > 0
}

func TestSchemaSQLite(t *testing.T) {
	t.Run("create indexes and auto increment", func(t *testing.T) {
		schema, db := newSQLiteSchemaForTest(t)
		err := schema.Create("users", func(t *Table) {
			t.Comment("用户表")
			t.ID().Comment("主键")
			t.String("name", 64).NotNull()
			t.String("email", 120).NotNull().Unique()
			t.Integer("age").Default(18)
			t.Timestamps()
		})
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if !sqliteTableExists(t, db, "users") {
			t.Fatal("users table not created")
		}

		var createSQL string
		if err := db.Raw("SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?", "users").Scan(&createSQL).Error; err != nil {
			t.Fatalf("select sqlite_master sql: %v", err)
		}
		if !strings.Contains(createSQL, "INTEGER PRIMARY KEY AUTOINCREMENT") {
			t.Fatalf("create SQL missing autoincrement primary key: %q", createSQL)
		}

		var indexes []struct {
			Name   string `gorm:"column:name"`
			Unique int    `gorm:"column:unique"`
		}
		if err := db.Raw("PRAGMA index_list('users')").Scan(&indexes).Error; err != nil {
			t.Fatalf("PRAGMA index_list: %v", err)
		}
		foundUnique := false
		for _, index := range indexes {
			if index.Name == "users_email_unique" && index.Unique == 1 {
				foundUnique = true
			}
		}
		if !foundUnique {
			t.Fatalf("unique index users_email_unique missing: %+v", indexes)
		}

		if err := db.Exec("INSERT INTO users (name, email) VALUES (?, ?)", "alice", "alice@example.com").Error; err != nil {
			t.Fatalf("insert alice: %v", err)
		}
		if err := db.Exec("INSERT INTO users (name, email) VALUES (?, ?)", "bob", "bob@example.com").Error; err != nil {
			t.Fatalf("insert bob: %v", err)
		}
		var ids []int64
		if err := db.Raw("SELECT id FROM users ORDER BY id").Scan(&ids).Error; err != nil {
			t.Fatalf("select ids: %v", err)
		}
		if len(ids) != 2 || ids[0] != 1 || ids[1] != 2 {
			t.Fatalf("ids = %v", ids)
		}
		if err := db.Exec("INSERT INTO users (name, email) VALUES (?, ?)", "clone", "alice@example.com").Error; err == nil {
			t.Fatal("duplicate email insert should fail")
		}
	})

	t.Run("rename truncate drop and errors", func(t *testing.T) {
		schema, db := newSQLiteSchemaForTest(t)
		if err := schema.Create("users", func(t *Table) {
			t.ID()
			t.String("name", 32).NotNull()
			t.String("email", 64).NotNull().Unique()
		}); err != nil {
			t.Fatalf("Create: %v", err)
		}
		for _, email := range []string{"a@example.com", "b@example.com"} {
			if err := db.Exec("INSERT INTO users (name, email) VALUES (?, ?)", "u", email).Error; err != nil {
				t.Fatalf("insert %s: %v", email, err)
			}
		}

		if err := schema.RenameTable("users", "members"); err != nil {
			t.Fatalf("RenameTable: %v", err)
		}
		if sqliteTableExists(t, db, "users") || !sqliteTableExists(t, db, "members") {
			t.Fatal("table was not renamed")
		}
		var count int64
		if err := db.Raw("SELECT COUNT(*) FROM members").Scan(&count).Error; err != nil {
			t.Fatalf("count members: %v", err)
		}
		if count != 2 {
			t.Fatalf("members rows = %d", count)
		}

		if err := schema.TruncateTable("members"); err != nil {
			t.Fatalf("TruncateTable: %v", err)
		}
		if err := db.Raw("SELECT COUNT(*) FROM members").Scan(&count).Error; err != nil {
			t.Fatalf("count after truncate: %v", err)
		}
		if count != 0 {
			t.Fatalf("rows after truncate = %d", count)
		}
		if err := db.Exec("INSERT INTO members (name, email) VALUES (?, ?)", "c", "c@example.com").Error; err != nil {
			t.Fatalf("insert after truncate: %v", err)
		}
		var nextID int64
		if err := db.Raw("SELECT id FROM members").Scan(&nextID).Error; err != nil {
			t.Fatalf("select next id: %v", err)
		}
		if nextID <= 2 {
			t.Fatalf("truncate reset AUTOINCREMENT sequence: next id = %d", nextID)
		}

		if err := schema.DropTableIfExists("members"); err != nil {
			t.Fatalf("DropTableIfExists existing: %v", err)
		}
		if err := schema.DropTableIfExists("members"); err != nil {
			t.Fatalf("DropTableIfExists missing: %v", err)
		}
		if sqliteTableExists(t, db, "members") {
			t.Fatal("members still exists after drop")
		}
		if err := schema.DropTable("members"); err == nil {
			t.Fatal("DropTable missing should fail")
		}

		if err := schema.Create("scratch", func(t *Table) { t.ID() }); err != nil {
			t.Fatalf("Create scratch: %v", err)
		}
		if err := schema.DropTable("scratch"); err != nil {
			t.Fatalf("DropTable scratch: %v", err)
		}
		if sqliteTableExists(t, db, "scratch") {
			t.Fatal("scratch still exists after drop")
		}
	})

	t.Run("invalid sqlite additions fail before SQL", func(t *testing.T) {
		schema, db := newSQLiteSchemaForTest(t)
		cases := []struct {
			name string
			fn   func(t *Table)
		}{
			{name: "non primary auto increment", fn: func(t *Table) {
				t.Integer("id").AutoIncrement()
			}},
			{name: "non integer auto increment", fn: func(t *Table) {
				t.String("id", 10).Primary().AutoIncrement()
			}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				err := schema.Create("bad_"+strings.ReplaceAll(tc.name, " ", "_"), tc.fn)
				if !errors.Is(err, ErrUnsupported) {
					t.Fatalf("err = %v, want ErrUnsupported", err)
				}
				if sqliteTableExists(t, db, "bad_"+strings.ReplaceAll(tc.name, " ", "_")) {
					t.Fatal("invalid table was created")
				}
			})
		}
	})
}
