package scaffold

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/yekern/gin-simple-framework/str"
)

var (
	createTablePattern = regexp.MustCompile(`^create_(.+)$`)
	alterTablePattern  = regexp.MustCompile(`^.*_(?:to|from|in)_(.+)$`)
	tablePattern       = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)
)

// migrationSpec 决定迁移文件的 ID、表名与模板。
func migrationSpec(opts MakeOptions, target makeTarget) (id, table, tmpl string, err error) {
	if opts.Create != "" && opts.Table != "" {
		return "", "", "", errors.New("--create 与 --table 不能同时使用")
	}
	snake := target.snake
	create := strings.TrimSpace(opts.Create)
	table = strings.TrimSpace(opts.Table)
	switch {
	case create != "":
		table = str.Snake(create)
		tmpl = "migration_create.go.tmpl"
	case table != "":
		table = str.Snake(table)
		tmpl = "migration_alter.go.tmpl"
	default:
		if m := createTablePattern.FindStringSubmatch(snake); m != nil {
			table = strings.TrimSuffix(m[1], "_table")
			tmpl = "migration_create.go.tmpl"
		} else if m := alterTablePattern.FindStringSubmatch(snake); m != nil {
			table = strings.TrimSuffix(m[1], "_table")
			tmpl = "migration_alter.go.tmpl"
		} else {
			tmpl = "migration_empty.go.tmpl"
		}
	}
	if tmpl != "migration_empty.go.tmpl" && !tablePattern.MatchString(table) {
		return "", "", "", fmt.Errorf("表名 %q 非法：需匹配 [a-z][a-z0-9_]*", table)
	}
	now := opts.Now
	if now.IsZero() {
		now = time.Now()
	}
	return now.Format("20060102") + "_" + snake, table, tmpl, nil
}
