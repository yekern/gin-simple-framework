package cast

import (
	"encoding/json"
	"errors"
	"math"
	"reflect"
	"strconv"
	"strings"
	"testing"
	"time"
)

type stringerValue struct{}

func (stringerValue) String() string { return "stringer-value" }

func TestToString(t *testing.T) {
	cases := []struct {
		name string
		in   any
		want string
	}{
		{"string", "hello", "hello"},
		{"bytes", []byte("bytes"), "bytes"},
		{"stringer", stringerValue{}, "stringer-value"},
		{"bool true", true, "true"},
		{"bool false", false, "false"},
		{"int", int(-12), "-12"},
		{"int8", int8(7), "7"},
		{"int16", int16(16), "16"},
		{"int32", int32(32), "32"},
		{"int64", int64(-64), "-64"},
		{"uint", uint(12), "12"},
		{"uint8", uint8(8), "8"},
		{"uint16", uint16(16), "16"},
		{"uint32", uint32(32), "32"},
		{"uint64", uint64(64), "64"},
		{"float64", 1.5, "1.5"},
		{"float64 g format", 1234567.25, strconv.FormatFloat(1234567.25, 'g', -1, 64)},
		{"float32", float32(0.1), "0.1"},
		{"json number", json.Number("123.5"), "123.5"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got, err := ToString(tc.in)
			if err != nil {
				t.Fatalf("ToString(%#v) error: %v", tc.in, err)
			}
			if got != tc.want {
				t.Errorf("ToString(%#v) = %q, want %q", tc.in, got, tc.want)
			}
		})
	}
	for _, in := range []any{nil, struct{}{}, map[string]int{"a": 1}, []int{1}} {
		if _, err := ToString(in); !errors.Is(err, ErrConvert) {
			t.Errorf("ToString(%#v) err = %v, want ErrConvert", in, err)
		}
	}
}

func TestNumbers(t *testing.T) {
	t.Run("int and int64", func(t *testing.T) {
		if got, err := ToInt(" 8080 "); err != nil || got != 8080 {
			t.Errorf("ToInt trim string = %d, %v", got, err)
		}
		if got, err := ToInt(2.0); err != nil || got != 2 {
			t.Errorf("ToInt integral float = %d, %v", got, err)
		}
		if got, err := ToInt(uint8(9)); err != nil || got != 9 {
			t.Errorf("ToInt uint = %d, %v", got, err)
		}
		if got, err := ToInt(int64(-5)); err != nil || got != -5 {
			t.Errorf("ToInt int64 = %d, %v", got, err)
		}
		if got, err := ToInt(json.Number("42")); err != nil || got != 42 {
			t.Errorf("ToInt json.Number = %d, %v", got, err)
		}
		if got, err := ToInt(json.Number("42.0")); err != nil || got != 42 {
			t.Errorf("ToInt json.Number integral = %d, %v", got, err)
		}
		if got, err := ToInt64(int32(77)); err != nil || got != 77 {
			t.Errorf("ToInt64 = %d, %v", got, err)
		}
		if got, err := ToInt64(" -9223372036854775808 "); err != nil || got != math.MinInt64 {
			t.Errorf("ToInt64 min string = %d, %v", got, err)
		}

		bad := []any{
			true,
			"abc",
			"",
			"12.5",
			"0x10",
			"999999999999999999999",
			1.5,
			1e30,
			math.NaN(),
			math.Inf(1),
			uint64(math.MaxUint64),
			json.Number("2.5"),
			json.Number("bad"),
			nil,
		}
		for _, in := range bad {
			if _, err := ToInt(in); !errors.Is(err, ErrConvert) {
				t.Errorf("ToInt(%#v) err = %v, want ErrConvert", in, err)
			}
			if _, err := ToInt64(in); !errors.Is(err, ErrConvert) {
				t.Errorf("ToInt64(%#v) err = %v, want ErrConvert", in, err)
			}
		}
		if _, err := ToInt64(uint64(math.MaxInt64) + 1); !errors.Is(err, ErrConvert) {
			t.Errorf("ToInt64 overflow err = %v, want ErrConvert", err)
		}
	})
	t.Run("float64", func(t *testing.T) {
		cases := []struct {
			in   any
			want float64
		}{
			{" 0.75 ", 0.75},
			{3, 3},
			{uint16(4), 4},
			{int64(-2), -2},
			{float32(0.5), 0.5},
			{json.Number("1.25"), 1.25},
			{"1e2", 100},
		}
		for _, tc := range cases {
			got, err := ToFloat64(tc.in)
			if err != nil || got != tc.want {
				t.Errorf("ToFloat64(%#v) = %v, %v, want %v", tc.in, got, err, tc.want)
			}
		}
		bad := []any{
			true,
			"abc",
			"",
			"NaN",
			"Inf",
			"-Inf",
			"1e999",
			math.NaN(),
			math.Inf(1),
			math.Inf(-1),
			json.Number("bad"),
			nil,
		}
		for _, in := range bad {
			if _, err := ToFloat64(in); !errors.Is(err, ErrConvert) {
				t.Errorf("ToFloat64(%#v) err = %v, want ErrConvert", in, err)
			}
		}
	})
}

func TestBoolDuration(t *testing.T) {
	t.Run("bool", func(t *testing.T) {
		trueInputs := []any{true, "1", "t", "T", "TRUE", "true", "True", " true "}
		for _, in := range trueInputs {
			if got, err := ToBool(in); err != nil || !got {
				t.Errorf("ToBool(%#v) = %v, %v, want true", in, got, err)
			}
		}
		falseInputs := []any{false, "0", "f", "F", "FALSE", "false", "False", "\tfalse\n"}
		for _, in := range falseInputs {
			if got, err := ToBool(in); err != nil || got {
				t.Errorf("ToBool(%#v) = %v, %v, want false", in, got, err)
			}
		}
		bad := []any{1, 0, 2, int64(1), float64(1), "yes", "", "2", nil}
		for _, in := range bad {
			if _, err := ToBool(in); !errors.Is(err, ErrConvert) {
				t.Errorf("ToBool(%#v) err = %v, want ErrConvert", in, err)
			}
		}
	})
	t.Run("duration", func(t *testing.T) {
		if got, err := ToDuration(time.Duration(5 * time.Second)); err != nil || got != 5*time.Second {
			t.Errorf("ToDuration(Duration) = %v, %v", got, err)
		}
		if got, err := ToDuration(" 1h2m3s "); err != nil || got != time.Hour+2*time.Minute+3*time.Second {
			t.Errorf("ToDuration string = %v, %v", got, err)
		}
		if got, err := ToDuration("500ms"); err != nil || got != 500*time.Millisecond {
			t.Errorf("ToDuration ms = %v, %v", got, err)
		}
		bad := []any{10, int64(10), float64(10), "10", "abc", "", nil}
		for _, in := range bad {
			if _, err := ToDuration(in); !errors.Is(err, ErrConvert) {
				t.Errorf("ToDuration(%#v) err = %v, want ErrConvert", in, err)
			}
		}
	})
}

func TestToSlices(t *testing.T) {
	if got, err := ToStringSlice([]string{"a", "b"}); err != nil || !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Errorf("ToStringSlice []string = %v, %v", got, err)
	}
	got, err := ToStringSlice([]any{"a", 1, true, []byte("b"), json.Number("2")})
	want := []string{"a", "1", "true", "b", "2"}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ToStringSlice []any = %v, %v, want %v", got, err, want)
	}
	if got, err := ToStringSlice([]string(nil)); err != nil || got != nil {
		t.Errorf("ToStringSlice nil []string = %v, %v, want nil,nil", got, err)
	}
	if got, err := ToStringSlice([]any(nil)); err != nil || got != nil {
		t.Errorf("ToStringSlice nil []any = %v, %v, want nil,nil", got, err)
	}
	for _, in := range []any{nil, 42, []int{1}, []any{nil}, []any{struct{}{}}} {
		if _, err := ToStringSlice(in); !errors.Is(err, ErrConvert) {
			t.Errorf("ToStringSlice(%#v) err = %v, want ErrConvert", in, err)
		}
	}

	if got, err := ToIntSlice([]string{"1", " 2 "}); err != nil || !reflect.DeepEqual(got, []int{1, 2}) {
		t.Errorf("ToIntSlice []string = %v, %v", got, err)
	}
	gotInts, err := ToIntSlice([]any{"1", 2.0, int64(3), json.Number("4")})
	if err != nil || !reflect.DeepEqual(gotInts, []int{1, 2, 3, 4}) {
		t.Errorf("ToIntSlice []any = %v, %v", gotInts, err)
	}
	if got, err := ToIntSlice([]string(nil)); err != nil || got != nil {
		t.Errorf("ToIntSlice nil []string = %v, %v, want nil,nil", got, err)
	}
	if got, err := ToIntSlice([]any(nil)); err != nil || got != nil {
		t.Errorf("ToIntSlice nil []any = %v, %v, want nil,nil", got, err)
	}
	if _, err := ToIntSlice([]string{"1", "x"}); !errors.Is(err, ErrConvert) {
		t.Errorf("ToIntSlice element failure err = %v, want ErrConvert", err)
	}
	if _, err := ToIntSlice([]any{1, 2.5}); !errors.Is(err, ErrConvert) {
		t.Errorf("ToIntSlice element failure []any err = %v, want ErrConvert", err)
	}
	for _, in := range []any{nil, 42, []int{1}, []any{true}} {
		if _, err := ToIntSlice(in); !errors.Is(err, ErrConvert) {
			t.Errorf("ToIntSlice(%#v) err = %v, want ErrConvert", in, err)
		}
	}
}

func TestErrors(t *testing.T) {
	const secret = "s3cr3t-value"
	check := func(name string, err error, sourceContains, targetContains string, leaks ...string) {
		t.Helper()
		if !errors.Is(err, ErrConvert) {
			t.Errorf("%s err = %v, want errors.Is ErrConvert", name, err)
		}
		if err == nil {
			t.Errorf("%s returned nil error", name)
			return
		}
		text := err.Error()
		if !strings.Contains(text, sourceContains) {
			t.Errorf("%s error %q missing source type %q", name, text, sourceContains)
		}
		if !strings.Contains(text, targetContains) {
			t.Errorf("%s error %q missing target type %q", name, text, targetContains)
		}
		for _, leak := range leaks {
			if strings.Contains(text, leak) {
				t.Errorf("%s error %q leaks value %q", name, text, leak)
			}
		}
	}

	_, err := ToString(struct{ V string }{V: secret})
	check("ToString unsupported", err, "struct", "string", secret)

	_, err = ToInt(secret)
	check("ToInt string", err, "string", "int", secret)

	_, err = ToInt64(true)
	check("ToInt64 bool", err, "bool", "int64")

	_, err = ToFloat64(true)
	check("ToFloat64 bool", err, "bool", "float64")

	_, err = ToBool(12345)
	check("ToBool number", err, "int", "bool", "12345")

	_, err = ToDuration(98765)
	check("ToDuration number", err, "int", "time.Duration", "98765")

	_, err = ToStringSlice(struct{}{})
	check("ToStringSlice unsupported", err, "struct", "[]string")

	_, err = ToIntSlice(struct{}{})
	check("ToIntSlice unsupported", err, "struct", "[]int")

	_, err = ToInt(1.5)
	check("ToInt fractional float", err, "float64", "int", "1.5")

	_, err = ToIntSlice([]any{secret})
	check("ToIntSlice element", err, "string", "int", secret)
}
