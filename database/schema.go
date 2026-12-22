package database

import (
	"context"
	"errors"
	"fmt"
	"math"
	"strings"

	"gorm.io/gorm"
)

// ErrUnsupported marks schema operations that the selected dialect cannot
// represent safely.
var ErrUnsupported = errors.New("database: schema operation unsupported")

// Schema turns declarative table definitions into dialect-specific DDL.
type Schema struct {
	ctx     context.Context
	db      *gorm.DB
	dialect string
}

// NewSchema creates a schema builder bound to db and ctx.
func NewSchema(ctx context.Context, db *gorm.DB) *Schema {
	if ctx == nil {
		ctx = context.Background()
	}
	dialect := ""
	if db != nil && db.Dialector != nil {
		dialect = db.Dialector.Name()
	}
	return &Schema{ctx: ctx, db: db, dialect: dialect}
}

func (s *Schema) validateDialect() error {
	if s == nil || s.db == nil {
		return errors.New("database: schema: gorm db is nil")
	}
	switch s.dialect {
	case "mysql", "postgres", "sqlite":
		return nil
	default:
		return fmt.Errorf("%w: dialect %q", ErrUnsupported, s.dialect)
	}
}

// Create builds and executes CREATE TABLE plus its indexes and comments.
func (s *Schema) Create(table string, fn func(t *Table)) error {
	if err := s.validateDialect(); err != nil {
		return err
	}
	if err := validateTableName(table); err != nil {
		return err
	}
	t := &Table{name: table}
	if fn != nil {
		fn(t)
	}
	if err := validateCreateTable(s.dialect, t); err != nil {
		return err
	}
	return s.execute(buildCreateStatements(s.dialect, t)...)
}

// DropTable drops an existing table.
func (s *Schema) DropTable(table string) error {
	if err := s.validateDialect(); err != nil {
		return err
	}
	if err := validateTableName(table); err != nil {
		return err
	}
	return s.execute(buildDropTableStatement(s.dialect, table, false))
}

// DropTableIfExists drops a table without failing when it does not exist.
func (s *Schema) DropTableIfExists(table string) error {
	if err := s.validateDialect(); err != nil {
		return err
	}
	if err := validateTableName(table); err != nil {
		return err
	}
	return s.execute(buildDropTableStatement(s.dialect, table, true))
}

// RenameTable renames an existing table.
func (s *Schema) RenameTable(oldName, newName string) error {
	if err := s.validateDialect(); err != nil {
		return err
	}
	if err := validateTableName(oldName); err != nil {
		return err
	}
	if err := validateTableName(newName); err != nil {
		return err
	}
	return s.execute(buildRenameTableStatement(s.dialect, oldName, newName))
}

// TruncateTable removes all rows from table.
func (s *Schema) TruncateTable(table string) error {
	if err := s.validateDialect(); err != nil {
		return err
	}
	if err := validateTableName(table); err != nil {
		return err
	}
	return s.execute(buildTruncateTableStatement(s.dialect, table))
}

func (s *Schema) execute(statements ...string) error {
	for _, statement := range statements {
		if err := s.db.WithContext(s.ctx).Exec(statement).Error; err != nil {
			return fmt.Errorf("database: schema: execute %q: %w", statement, err)
		}
	}
	return nil
}

type columnType uint8

const (
	columnID columnType = iota + 1
	columnString
	columnChar
	columnText
	columnTinyInteger
	columnSmallInteger
	columnInteger
	columnBigInteger
	columnFloat
	columnDouble
	columnDecimal
	columnBoolean
	columnDate
	columnTime
	columnDateTime
	columnTimestamp
	columnJSON
	columnBinary
	columnUUID
)

// Table collects columns, indexes and comments for one CREATE TABLE call.
type Table struct {
	name       string
	columns    []*Column
	indexes    []schemaIndex
	comment    string
	hasComment bool
}

type schemaIndex struct {
	name    string
	columns []string
	unique  bool
}

// Column describes one column in a CREATE TABLE definition.
type Column struct {
	table *Table
	name  string
	kind  columnType

	length    int
	precision int
	scale     int

	nullable      bool
	hasDefault    bool
	defaultVal    any
	hasDefaultRaw bool
	defaultRaw    string
	primary       bool
	autoIncrement bool
	unsigned      bool
	comment       string
	hasComment    bool
	change        bool
}

// ID adds an auto-incrementing primary key column named "id" by default.
func (t *Table) ID(name ...string) *Column {
	columnName := "id"
	if len(name) > 0 {
		columnName = name[0]
	}
	return t.addColumn(&Column{
		table:         t,
		name:          columnName,
		kind:          columnID,
		primary:       true,
		autoIncrement: true,
		unsigned:      true,
	})
}

// String adds a VARCHAR column; length <= 0 defaults to 255.
func (t *Table) String(name string, length int) *Column {
	if length <= 0 {
		length = 255
	}
	return t.addColumn(&Column{table: t, name: name, kind: columnString, length: length})
}

// Char adds a CHAR column; length <= 0 defaults to 255.
func (t *Table) Char(name string, length int) *Column {
	if length <= 0 {
		length = 255
	}
	return t.addColumn(&Column{table: t, name: name, kind: columnChar, length: length})
}

func (t *Table) Text(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnText})
}

func (t *Table) TinyInteger(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnTinyInteger})
}

func (t *Table) SmallInteger(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnSmallInteger})
}

func (t *Table) Integer(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnInteger})
}

func (t *Table) BigInteger(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnBigInteger})
}

func (t *Table) Float(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnFloat})
}

func (t *Table) Double(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnDouble})
}

func (t *Table) Decimal(name string, precision, scale int) *Column {
	return t.addColumn(&Column{
		table:     t,
		name:      name,
		kind:      columnDecimal,
		precision: precision,
		scale:     scale,
	})
}

func (t *Table) Boolean(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnBoolean})
}

func (t *Table) Date(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnDate})
}

func (t *Table) Time(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnTime})
}

func (t *Table) DateTime(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnDateTime})
}

func (t *Table) Timestamp(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnTimestamp})
}

func (t *Table) JSON(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnJSON})
}

func (t *Table) Binary(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnBinary})
}

func (t *Table) UUID(name string) *Column {
	return t.addColumn(&Column{table: t, name: name, kind: columnUUID})
}

// Timestamps adds nullable created_at and updated_at timestamp columns.
func (t *Table) Timestamps() {
	t.Timestamp("created_at").Nullable()
	t.Timestamp("updated_at").Nullable()
}

func (t *Table) addColumn(c *Column) *Column {
	t.columns = append(t.columns, c)
	return c
}

// Comment sets the table comment.
func (t *Table) Comment(text string) *Table {
	t.comment = text
	t.hasComment = true
	return t
}

// Index adds a table-level index.
func (t *Table) Index(name string, columns ...string) *Table {
	t.indexes = append(t.indexes, schemaIndex{
		name:    name,
		columns: append([]string(nil), columns...),
	})
	return t
}

// Unique adds a table-level unique index.
func (t *Table) Unique(name string, columns ...string) *Table {
	t.indexes = append(t.indexes, schemaIndex{
		name:    name,
		columns: append([]string(nil), columns...),
		unique:  true,
	})
	return t
}

func (t *Table) defaultIndexName(column, suffix string) string {
	return t.name + "_" + column + "_" + suffix
}

func (c *Column) Nullable() *Column {
	c.nullable = true
	return c
}

func (c *Column) NotNull() *Column {
	c.nullable = false
	return c
}

func (c *Column) Default(value any) *Column {
	c.hasDefault = true
	c.defaultVal = value
	c.hasDefaultRaw = false
	c.defaultRaw = ""
	return c
}

func (c *Column) DefaultRaw(expr string) *Column {
	c.hasDefaultRaw = true
	c.defaultRaw = expr
	c.hasDefault = false
	c.defaultVal = nil
	return c
}

func (c *Column) Primary() *Column {
	c.primary = true
	return c
}

func (c *Column) AutoIncrement() *Column {
	c.autoIncrement = true
	return c
}

func (c *Column) Unsigned() *Column {
	c.unsigned = true
	return c
}

func (c *Column) Unique(name ...string) *Column {
	indexName := c.table.defaultIndexName(c.name, "unique")
	if len(name) > 0 {
		indexName = name[0]
	}
	c.table.indexes = append(c.table.indexes, schemaIndex{
		name:    indexName,
		columns: []string{c.name},
		unique:  true,
	})
	return c
}

func (c *Column) Index(name ...string) *Column {
	indexName := c.table.defaultIndexName(c.name, "index")
	if len(name) > 0 {
		indexName = name[0]
	}
	c.table.indexes = append(c.table.indexes, schemaIndex{
		name:    indexName,
		columns: []string{c.name},
	})
	return c
}

func (c *Column) Comment(text string) *Column {
	c.comment = text
	c.hasComment = true
	return c
}

func (c *Column) Change() *Column {
	c.change = true
	return c
}

func validateTableName(name string) error {
	if strings.TrimSpace(name) == "" {
		return errors.New("database: schema: table name must not be empty")
	}
	for part := range strings.SplitSeq(name, ".") {
		if strings.TrimSpace(part) == "" {
			return fmt.Errorf("database: schema: table name %q has an empty segment", name)
		}
	}
	return nil
}

func validateCreateTable(dialect string, t *Table) error {
	if t == nil {
		return errors.New("database: schema: table definition is nil")
	}
	if err := validateTableName(t.name); err != nil {
		return err
	}
	if len(t.columns) == 0 {
		return fmt.Errorf("database: schema: table %q: at least one column is required", t.name)
	}

	columnNames := make(map[string]struct{}, len(t.columns))
	primaryColumns := 0
	autoIncrementColumns := 0

	for _, col := range t.columns {
		if col == nil {
			return fmt.Errorf("database: schema: table %q: column definition is nil", t.name)
		}
		if strings.TrimSpace(col.name) == "" {
			return fmt.Errorf("database: schema: table %q: column name must not be empty", t.name)
		}
		if _, exists := columnNames[col.name]; exists {
			return fmt.Errorf("database: schema: table %q: duplicate column %q", t.name, col.name)
		}
		columnNames[col.name] = struct{}{}

		if col.change {
			return fmt.Errorf("database: schema: column %q: change is only valid in Table alter", col.name)
		}
		if err := validateColumnDefinition(col); err != nil {
			return err
		}
		if col.hasDefaultRaw && strings.TrimSpace(col.defaultRaw) == "" {
			return fmt.Errorf("database: schema: column %q: default raw expression must not be empty", col.name)
		}
		if col.hasDefault {
			if _, err := formatDefaultValue(dialect, col.defaultVal); err != nil {
				return fmt.Errorf("database: schema: column %q: %w", col.name, err)
			}
		}

		if col.primary {
			primaryColumns++
		}
		if col.autoIncrement {
			autoIncrementColumns++
			if !isIntegerColumnType(col.kind) {
				if dialect == "sqlite" {
					return fmt.Errorf("%w: column %q: auto increment requires an integer column", ErrUnsupported, col.name)
				}
				return fmt.Errorf("database: schema: column %q: auto increment requires an integer column", col.name)
			}
			if dialect == "sqlite" && !col.primary {
				return fmt.Errorf("%w: column %q: sqlite auto increment requires a primary key", ErrUnsupported, col.name)
			}
		}
	}

	if primaryColumns > 1 {
		return fmt.Errorf("database: schema: table %q: multiple primary columns are not supported", t.name)
	}
	if autoIncrementColumns > 1 {
		return fmt.Errorf("database: schema: table %q: multiple auto increment columns are not supported", t.name)
	}

	indexNames := make(map[string]struct{}, len(t.indexes))
	for _, idx := range t.indexes {
		if strings.TrimSpace(idx.name) == "" {
			return fmt.Errorf("database: schema: table %q: index name must not be empty", t.name)
		}
		if _, exists := indexNames[idx.name]; exists {
			return fmt.Errorf("database: schema: table %q: duplicate index %q", t.name, idx.name)
		}
		indexNames[idx.name] = struct{}{}
		if len(idx.columns) == 0 {
			return fmt.Errorf("database: schema: table %q: index %q must include at least one column", t.name, idx.name)
		}
		for _, column := range idx.columns {
			if strings.TrimSpace(column) == "" {
				return fmt.Errorf("database: schema: table %q: index %q has an empty column name", t.name, idx.name)
			}
		}
	}
	return nil
}

func validateColumnDefinition(c *Column) error {
	switch c.kind {
	case columnID, columnString, columnChar, columnText,
		columnTinyInteger, columnSmallInteger, columnInteger, columnBigInteger,
		columnFloat, columnDouble, columnDecimal, columnBoolean,
		columnDate, columnTime, columnDateTime, columnTimestamp,
		columnJSON, columnBinary, columnUUID:
	default:
		return fmt.Errorf("database: schema: column %q: unsupported column type", c.name)
	}
	if c.kind == columnDecimal {
		if c.precision <= 0 {
			return fmt.Errorf("database: schema: column %q: decimal precision must be positive", c.name)
		}
		if c.scale < 0 || c.scale > c.precision {
			return fmt.Errorf("database: schema: column %q: decimal scale must be between 0 and precision", c.name)
		}
	}
	return nil
}

func isIntegerColumnType(kind columnType) bool {
	switch kind {
	case columnID, columnTinyInteger, columnSmallInteger, columnInteger, columnBigInteger:
		return true
	default:
		return false
	}
}

func formatDefaultValue(dialect string, value any) (string, error) {
	switch v := value.(type) {
	case string:
		return quoteStringLiteral(dialect, v), nil
	case bool:
		if v {
			return "TRUE", nil
		}
		return "FALSE", nil
	case int:
		return fmt.Sprintf("%d", v), nil
	case int8:
		return fmt.Sprintf("%d", v), nil
	case int16:
		return fmt.Sprintf("%d", v), nil
	case int32:
		return fmt.Sprintf("%d", v), nil
	case int64:
		return fmt.Sprintf("%d", v), nil
	case uint:
		return fmt.Sprintf("%d", v), nil
	case uint8:
		return fmt.Sprintf("%d", v), nil
	case uint16:
		return fmt.Sprintf("%d", v), nil
	case uint32:
		return fmt.Sprintf("%d", v), nil
	case uint64:
		return fmt.Sprintf("%d", v), nil
	case float32:
		f := float64(v)
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return "", fmt.Errorf("default value must be finite")
		}
		return fmt.Sprintf("%g", v), nil
	case float64:
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return "", fmt.Errorf("default value must be finite")
		}
		return fmt.Sprintf("%g", v), nil
	default:
		return "", fmt.Errorf("unsupported default value type %T", value)
	}
}
