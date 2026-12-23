// Package cast provides strict conversions from common runtime values to
// concrete Go types. Failures wrap ErrConvert and never include the input
// value in the error text.
package cast

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"
)

// ErrConvert is wrapped by every conversion failure.
var ErrConvert = errors.New("cast: 无法转换")

func convertErr(v any, target string) error {
	return fmt.Errorf("%w: %T -> %s", ErrConvert, v, target)
}

// ToString converts supported values to a string. Strings, []byte, fmt.Stringer,
// bool, signed/unsigned integers, floats, and json.Number are accepted.
func ToString(v any) (string, error) {
	switch x := v.(type) {
	case string:
		return x, nil
	case []byte:
		return string(x), nil
	case json.Number:
		return string(x), nil
	case fmt.Stringer:
		return x.String(), nil
	case bool:
		if x {
			return "true", nil
		}
		return "false", nil
	case int:
		return strconv.FormatInt(int64(x), 10), nil
	case int8:
		return strconv.FormatInt(int64(x), 10), nil
	case int16:
		return strconv.FormatInt(int64(x), 10), nil
	case int32:
		return strconv.FormatInt(int64(x), 10), nil
	case int64:
		return strconv.FormatInt(x, 10), nil
	case uint:
		return strconv.FormatUint(uint64(x), 10), nil
	case uint8:
		return strconv.FormatUint(uint64(x), 10), nil
	case uint16:
		return strconv.FormatUint(uint64(x), 10), nil
	case uint32:
		return strconv.FormatUint(uint64(x), 10), nil
	case uint64:
		return strconv.FormatUint(x, 10), nil
	case uintptr:
		return strconv.FormatUint(uint64(x), 10), nil
	case float32:
		return strconv.FormatFloat(float64(x), 'g', -1, 32), nil
	case float64:
		return strconv.FormatFloat(x, 'g', -1, 64), nil
	default:
		return "", convertErr(v, "string")
	}
}

// ToInt converts supported values to int. Signed/unsigned integers, integral
// floats, json.Number, and decimal strings are accepted; overflow is an error.
func ToInt(v any) (int, error) {
	n, err := convertInt(v, strconv.IntSize, "int")
	if err != nil {
		return 0, err
	}
	return int(n), nil
}

// ToInt64 converts supported values to int64 with the same rules as ToInt.
func ToInt64(v any) (int64, error) {
	return convertInt(v, 64, "int64")
}

func convertInt(v any, bits int, target string) (int64, error) {
	fit := func(n int64) (int64, error) {
		if bits < 64 {
			minVal := -(int64(1) << (bits - 1))
			maxVal := int64(1)<<(bits-1) - 1
			if n < minVal || n > maxVal {
				return 0, convertErr(v, target)
			}
		}
		return n, nil
	}
	fromUint := func(u uint64) (int64, error) {
		var maxVal uint64
		if bits < 64 {
			maxVal = 1<<(bits-1) - 1
		} else {
			maxVal = math.MaxInt64
		}
		if u > maxVal {
			return 0, convertErr(v, target)
		}
		return int64(u), nil
	}
	fromFloat := func(f float64) (int64, error) {
		if math.IsNaN(f) || math.IsInf(f, 0) || math.Trunc(f) != f {
			return 0, convertErr(v, target)
		}
		limit := math.Ldexp(1, bits-1)
		if f < -limit || f >= limit {
			return 0, convertErr(v, target)
		}
		return int64(f), nil
	}

	switch x := v.(type) {
	case int:
		return fit(int64(x))
	case int8:
		return fit(int64(x))
	case int16:
		return fit(int64(x))
	case int32:
		return fit(int64(x))
	case int64:
		return fit(x)
	case uint:
		return fromUint(uint64(x))
	case uint8:
		return fromUint(uint64(x))
	case uint16:
		return fromUint(uint64(x))
	case uint32:
		return fromUint(uint64(x))
	case uint64:
		return fromUint(x)
	case uintptr:
		return fromUint(uint64(x))
	case float32:
		return fromFloat(float64(x))
	case float64:
		return fromFloat(x)
	case json.Number:
		s := strings.TrimSpace(string(x))
		if n, err := strconv.ParseInt(s, 10, bits); err == nil {
			return n, nil
		}
		f, err := strconv.ParseFloat(s, 64)
		if err != nil {
			return 0, convertErr(v, target)
		}
		return fromFloat(f)
	case string:
		n, err := strconv.ParseInt(strings.TrimSpace(x), 10, bits)
		if err != nil {
			return 0, convertErr(v, target)
		}
		return n, nil
	default:
		return 0, convertErr(v, target)
	}
}

// ToFloat64 converts supported values to float64. NaN and ±Inf are rejected.
func ToFloat64(v any) (float64, error) {
	finite := func(f float64) (float64, error) {
		if math.IsNaN(f) || math.IsInf(f, 0) {
			return 0, convertErr(v, "float64")
		}
		return f, nil
	}
	switch x := v.(type) {
	case float64:
		return finite(x)
	case float32:
		return finite(float64(x))
	case int:
		return float64(x), nil
	case int8:
		return float64(x), nil
	case int16:
		return float64(x), nil
	case int32:
		return float64(x), nil
	case int64:
		return float64(x), nil
	case uint:
		return float64(x), nil
	case uint8:
		return float64(x), nil
	case uint16:
		return float64(x), nil
	case uint32:
		return float64(x), nil
	case uint64:
		return float64(x), nil
	case uintptr:
		return float64(x), nil
	case json.Number:
		f, err := strconv.ParseFloat(strings.TrimSpace(string(x)), 64)
		if err != nil {
			return 0, convertErr(v, "float64")
		}
		return finite(f)
	case string:
		f, err := strconv.ParseFloat(strings.TrimSpace(x), 64)
		if err != nil {
			return 0, convertErr(v, "float64")
		}
		return finite(f)
	default:
		return 0, convertErr(v, "float64")
	}
}

// ToBool converts bool values and strings accepted by strconv.ParseBool.
// Numbers are rejected.
func ToBool(v any) (bool, error) {
	switch x := v.(type) {
	case bool:
		return x, nil
	case string:
		b, err := strconv.ParseBool(strings.TrimSpace(x))
		if err != nil {
			return false, convertErr(v, "bool")
		}
		return b, nil
	default:
		return false, convertErr(v, "bool")
	}
}

// ToDuration converts time.Duration values and duration strings with a unit.
// Numeric values are rejected to avoid unit ambiguity.
func ToDuration(v any) (time.Duration, error) {
	switch x := v.(type) {
	case time.Duration:
		return x, nil
	case string:
		d, err := time.ParseDuration(strings.TrimSpace(x))
		if err != nil {
			return 0, convertErr(v, "time.Duration")
		}
		return d, nil
	default:
		return 0, convertErr(v, "time.Duration")
	}
}

// ToStringSlice converts []string or []any (element-wise with ToString). A
// nil slice returns nil without error; any failed element fails the whole
// conversion.
func ToStringSlice(v any) ([]string, error) {
	switch x := v.(type) {
	case []string:
		if x == nil {
			return nil, nil
		}
		out := make([]string, len(x))
		copy(out, x)
		return out, nil
	case []any:
		if x == nil {
			return nil, nil
		}
		out := make([]string, 0, len(x))
		for _, item := range x {
			s, err := ToString(item)
			if err != nil {
				return nil, err
			}
			out = append(out, s)
		}
		return out, nil
	default:
		return nil, convertErr(v, "[]string")
	}
}

// ToIntSlice converts []string or []any (element-wise with ToInt). A nil slice
// returns nil without error; any failed element fails the whole conversion.
func ToIntSlice(v any) ([]int, error) {
	switch x := v.(type) {
	case []string:
		if x == nil {
			return nil, nil
		}
		out := make([]int, len(x))
		for i, item := range x {
			n, err := ToInt(item)
			if err != nil {
				return nil, err
			}
			out[i] = n
		}
		return out, nil
	case []any:
		if x == nil {
			return nil, nil
		}
		out := make([]int, 0, len(x))
		for _, item := range x {
			n, err := ToInt(item)
			if err != nil {
				return nil, err
			}
			out = append(out, n)
		}
		return out, nil
	default:
		return nil, convertErr(v, "[]int")
	}
}
