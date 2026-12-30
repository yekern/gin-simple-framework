package schedule

import (
	"fmt"
	"strconv"
	"strings"
	"time"
)

// cronExpr is a parsed six-field cron expression. Each field is a bit set of
// the values it matches.
type cronExpr struct {
	second, minute, hour, day, month, weekday uint64
	// anyDay and anyWeekday record a raw "*" field. When both the day-of-month
	// and day-of-week fields are restricted, matching either one is enough.
	anyDay, anyWeekday bool
}

type cronField struct {
	name     string
	min, max int
	names    []string
}

var cronFields = [6]cronField{
	{name: "second", min: 0, max: 59},
	{name: "minute", min: 0, max: 59},
	{name: "hour", min: 0, max: 23},
	{name: "day of the month", min: 1, max: 31},
	{name: "month", min: 1, max: 12, names: []string{"JAN", "FEB", "MAR", "APR", "MAY", "JUN", "JUL", "AUG", "SEP", "OCT", "NOV", "DEC"}},
	{name: "day of the week", min: 0, max: 7, names: []string{"SUN", "MON", "TUE", "WED", "THU", "FRI", "SAT"}},
}

// splitCronFields returns the six fields of a cron expression. A five-field
// expression (minute hour day month weekday) is accepted for compatibility and
// gets an implicit "0" second field.
func splitCronFields(text string) ([]string, error) {
	parts := strings.Fields(text)
	switch len(parts) {
	case 5:
		return append([]string{"0"}, parts...), nil
	case 6:
		return parts, nil
	default:
		return nil, fmt.Errorf("cron expression %q must have 5 or 6 fields, got %d", text, len(parts))
	}
}

func parseCron(text string) (cronExpr, error) {
	parts, err := splitCronFields(text)
	if err != nil {
		return cronExpr{}, err
	}

	var expr cronExpr
	sets := [6]*uint64{&expr.second, &expr.minute, &expr.hour, &expr.day, &expr.month, &expr.weekday}
	for i, part := range parts {
		set, err := cronFields[i].parse(part)
		if err != nil {
			return cronExpr{}, fmt.Errorf("cron expression %q: %w", text, err)
		}
		*sets[i] = set
	}
	// Sunday is both 0 and 7.
	if expr.weekday&(1<<7) != 0 {
		expr.weekday |= 1
	}
	expr.anyDay = parts[3] == "*"
	expr.anyWeekday = parts[5] == "*"
	return expr, nil
}

func (f cronField) parse(part string) (uint64, error) {
	if part == "" {
		return 0, fmt.Errorf("the %s field must not be empty", f.name)
	}

	var set uint64
	for _, item := range strings.Split(part, ",") {
		if item == "" {
			return 0, fmt.Errorf("the %s list %q contains an empty item", f.name, part)
		}
		span, stepText, stepped := strings.Cut(item, "/")
		step := 1
		if stepped {
			n, err := strconv.Atoi(stepText)
			if err != nil || n < 1 {
				return 0, fmt.Errorf("the %s step %q isn't a whole number above zero", f.name, stepText)
			}
			step = n
		}

		low, high := f.min, f.max
		from, to, ranged := strings.Cut(span, "-")
		switch {
		case span == "*":
		case ranged:
			var err error
			if low, err = f.value(from); err != nil {
				return 0, err
			}
			if high, err = f.value(to); err != nil {
				return 0, err
			}
			if low > high {
				return 0, fmt.Errorf("the %s range %q runs backward", f.name, span)
			}
		default:
			var err error
			if low, err = f.value(span); err != nil {
				return 0, err
			}
			if !stepped {
				high = low
			}
		}

		for v := low; v <= high; v += step {
			set |= 1 << uint(v)
		}
	}
	return set, nil
}

func (f cronField) value(text string) (int, error) {
	for i, name := range f.names {
		if strings.EqualFold(text, name) {
			return i + f.min, nil
		}
	}
	n, err := strconv.Atoi(text)
	if err != nil || n < f.min || n > f.max {
		return 0, fmt.Errorf("the %s value %q isn't from %d to %d", f.name, text, f.min, f.max)
	}
	return n, nil
}

func cronHas(set uint64, value int) bool {
	return set&(1<<uint(value)) != 0
}

// matches reports whether the expression runs in the second t falls in.
func (e cronExpr) matches(t time.Time) bool {
	if !cronHas(e.second, t.Second()) || !cronHas(e.minute, t.Minute()) || !cronHas(e.hour, t.Hour()) || !cronHas(e.month, int(t.Month())) {
		return false
	}
	dayOK := cronHas(e.day, t.Day())
	weekdayOK := cronHas(e.weekday, int(t.Weekday()))
	if e.anyDay || e.anyWeekday {
		return dayOK && weekdayOK
	}
	return dayOK || weekdayOK
}
