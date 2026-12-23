package collection

import (
	"reflect"
	"slices"
	"testing"
)

func TestSlices(t *testing.T) {
	t.Run("unique", func(t *testing.T) {
		if got := Unique([]int{3, 1, 2, 1, 3, 4}); !reflect.DeepEqual(got, []int{3, 1, 2, 4}) {
			t.Errorf("Unique = %v", got)
		}
		if got := Unique([]string{}); got == nil || len(got) != 0 {
			t.Errorf("Unique empty = %#v, want non-nil empty", got)
		}
	})
	t.Run("diff", func(t *testing.T) {
		a := []int{1, 2, 2, 3, 4}
		b := []int{2, 5}
		if got := Diff(a, b); !reflect.DeepEqual(got, []int{1, 3, 4}) {
			t.Errorf("Diff = %v", got)
		}
	})
	t.Run("intersect", func(t *testing.T) {
		a := []int{3, 1, 2, 1, 4}
		b := []int{2, 4}
		if got := Intersect(a, b); !reflect.DeepEqual(got, []int{2, 4}) {
			t.Errorf("Intersect = %v", got)
		}
	})
	t.Run("chunk", func(t *testing.T) {
		got := Chunk([]int{1, 2, 3, 4, 5}, 2)
		want := [][]int{{1, 2}, {3, 4}, {5}}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("Chunk = %v, want %v", got, want)
		}
		if got := Chunk([]int{1, 2}, 0); got != nil {
			t.Errorf("Chunk size=0 = %v, want nil", got)
		}
		if got := Chunk([]int{1, 2}, -1); got != nil {
			t.Errorf("Chunk negative size = %v, want nil", got)
		}
		if got := Chunk([]int{}, 2); got == nil || len(got) != 0 {
			t.Errorf("Chunk empty = %#v, want non-nil empty", got)
		}
		// Chunk elements must not alias the input.
		src := []int{1, 2, 3}
		chunks := Chunk(src, 2)
		src[0] = 99
		if chunks[0][0] != 1 {
			t.Errorf("Chunk aliases input: %v", chunks)
		}
	})
	t.Run("filter and map", func(t *testing.T) {
		got := Filter([]int{1, 2, 3, 4}, func(v int) bool { return v%2 == 0 })
		if !reflect.DeepEqual(got, []int{2, 4}) {
			t.Errorf("Filter = %v", got)
		}
		doubled := Map([]int{1, 2, 3}, func(v int) int { return v * 2 })
		if !reflect.DeepEqual(doubled, []int{2, 4, 6}) {
			t.Errorf("Map = %v", doubled)
		}
	})
	t.Run("concat and flatten", func(t *testing.T) {
		a := []int{1, 2}
		b := []int{3}
		got := Concat(a, nil, b, []int{})
		if !reflect.DeepEqual(got, []int{1, 2, 3}) {
			t.Errorf("Concat = %v", got)
		}
		a[0] = 99
		if got[0] != 1 {
			t.Errorf("Concat aliases input: %v", got)
		}
		if got := Concat[int](); got != nil {
			t.Errorf("Concat() = %v, want nil", got)
		}
		if got := Concat[int](nil, nil); got != nil {
			t.Errorf("Concat(nil, nil) = %v, want nil", got)
		}
		flat := Flatten([][]int{{1, 2}, nil, {}, {3}, {4, 5}})
		if !reflect.DeepEqual(flat, []int{1, 2, 3, 4, 5}) {
			t.Errorf("Flatten = %v", flat)
		}
		if got := Flatten[int](nil); got != nil {
			t.Errorf("Flatten(nil) = %v, want nil", got)
		}
	})
	t.Run("first and last", func(t *testing.T) {
		if v, ok := First([]int{7, 8}); !ok || v != 7 {
			t.Errorf("First = %v, %v", v, ok)
		}
		if v, ok := Last([]int{7, 8}); !ok || v != 8 {
			t.Errorf("Last = %v, %v", v, ok)
		}
		if v, ok := First([]int{}); ok || v != 0 {
			t.Errorf("First empty = %v, %v", v, ok)
		}
		if v, ok := Last([]string(nil)); ok || v != "" {
			t.Errorf("Last nil = %v, %v", v, ok)
		}
	})
}

func TestGrouping(t *testing.T) {
	type user struct {
		id   int
		role string
	}
	users := []user{
		{1, "admin"},
		{2, "member"},
		{3, "member"},
		{4, "admin"},
	}
	grouped := GroupBy(users, func(u user) string { return u.role })
	wantGroups := map[string][]user{
		"admin":  {{1, "admin"}, {4, "admin"}},
		"member": {{2, "member"}, {3, "member"}},
	}
	if !reflect.DeepEqual(grouped, wantGroups) {
		t.Errorf("GroupBy = %v, want %v", grouped, wantGroups)
	}

	dup := []user{
		{1, "first"},
		{1, "second"},
		{2, "third"},
	}
	keyed := KeyBy(dup, func(u user) int { return u.id })
	if keyed[1].role != "second" {
		t.Errorf("KeyBy duplicate key = %v, want later item to win", keyed[1])
	}
	plucked := Pluck(dup, func(u user) int { return u.id }, func(u user) string { return u.role })
	if plucked[1] != "second" || plucked[2] != "third" {
		t.Errorf("Pluck duplicate key = %v", plucked)
	}
	if got := GroupBy[int, user](nil, func(u user) int { return u.id }); got != nil {
		t.Errorf("GroupBy nil = %v, want nil map", got)
	}
	if got := KeyBy[int, user](nil, func(u user) int { return u.id }); got != nil {
		t.Errorf("KeyBy nil = %v, want nil map", got)
	}
	if got := Pluck[user, int, string](nil, func(u user) int { return u.id }, func(u user) string { return u.role }); got != nil {
		t.Errorf("Pluck nil = %v, want nil map", got)
	}
}

func TestMaps(t *testing.T) {
	if got := Keys[string, int](nil); got != nil {
		t.Errorf("Keys nil = %v, want nil", got)
	}
	if got := Values[string, int](nil); got != nil {
		t.Errorf("Values nil = %v, want nil", got)
	}
	if got := Keys(map[string]int{}); got == nil || len(got) != 0 {
		t.Errorf("Keys empty = %#v, want non-nil empty", got)
	}
	if got := Values(map[string]int{}); got == nil || len(got) != 0 {
		t.Errorf("Values empty = %#v, want non-nil empty", got)
	}

	m := map[string]int{"a": 1, "b": 2, "c": 3}
	keys := Keys(m)
	slices.Sort(keys)
	if !reflect.DeepEqual(keys, []string{"a", "b", "c"}) {
		t.Errorf("Keys = %v", keys)
	}
	vals := Values(m)
	slices.Sort(vals)
	if !reflect.DeepEqual(vals, []int{1, 2, 3}) {
		t.Errorf("Values = %v", vals)
	}

	picked := Pick(m, "a", "c", "missing")
	if !reflect.DeepEqual(picked, map[string]int{"a": 1, "c": 3}) {
		t.Errorf("Pick = %v", picked)
	}
	if got := Pick[string, int](nil, "a"); got != nil {
		t.Errorf("Pick nil = %v, want nil", got)
	}

	omitted := Omit(m, "b")
	if !reflect.DeepEqual(omitted, map[string]int{"a": 1, "c": 3}) {
		t.Errorf("Omit = %v", omitted)
	}
	if len(m) != 3 || m["b"] != 2 {
		t.Errorf("Omit modified input: %v", m)
	}
	if got := Omit[string, int](nil, "a"); got != nil {
		t.Errorf("Omit nil = %v, want nil", got)
	}

	merged := Merge(
		map[string]int{"a": 1, "b": 2},
		nil,
		map[string]int{"b": 20, "c": 3},
	)
	if !reflect.DeepEqual(merged, map[string]int{"a": 1, "b": 20, "c": 3}) {
		t.Errorf("Merge = %v", merged)
	}
	if got := Merge[string, int](); got != nil {
		t.Errorf("Merge() = %v, want nil", got)
	}
	if got := Merge[string, int](nil, nil); got != nil {
		t.Errorf("Merge(nil, nil) = %v, want nil", got)
	}
	empty := Merge(map[string]int{})
	if empty == nil {
		t.Errorf("Merge(empty) = nil, want non-nil empty")
	}
}

func TestInputs(t *testing.T) {
	t.Run("nil in nil out", func(t *testing.T) {
		if got := Unique[int](nil); got != nil {
			t.Errorf("Unique(nil) = %#v, want nil", got)
		}
		if got := Diff[int](nil, []int{1}); got != nil {
			t.Errorf("Diff(nil) = %#v, want nil", got)
		}
		if got := Intersect[int](nil, []int{1}); got != nil {
			t.Errorf("Intersect(nil) = %#v, want nil", got)
		}
		if got := Filter[int](nil, func(int) bool { return true }); got != nil {
			t.Errorf("Filter(nil) = %#v, want nil", got)
		}
		if got := Map[int, int](nil, func(v int) int { return v }); got != nil {
			t.Errorf("Map(nil) = %#v, want nil", got)
		}
		if got := Pick[string, int](nil, "a"); got != nil {
			t.Errorf("Pick(nil) = %#v, want nil", got)
		}
		if got := Omit[string, int](nil, "a"); got != nil {
			t.Errorf("Omit(nil) = %#v, want nil", got)
		}
	})
	t.Run("empty in empty out", func(t *testing.T) {
		if got := Unique([]int{}); got == nil || len(got) != 0 {
			t.Errorf("Unique(empty) = %#v", got)
		}
		if got := Diff([]int{}, []int{1}); got == nil || len(got) != 0 {
			t.Errorf("Diff(empty) = %#v", got)
		}
		if got := Intersect([]int{}, []int{1}); got == nil || len(got) != 0 {
			t.Errorf("Intersect(empty) = %#v", got)
		}
		if got := Filter([]int{}, func(int) bool { return true }); got == nil || len(got) != 0 {
			t.Errorf("Filter(empty) = %#v", got)
		}
		if got := Map([]int{}, func(v int) int { return v }); got == nil || len(got) != 0 {
			t.Errorf("Map(empty) = %#v", got)
		}
		if got := Flatten([][]int{}); got == nil || len(got) != 0 {
			t.Errorf("Flatten(empty) = %#v", got)
		}
		if got := Concat([]int{}); got == nil || len(got) != 0 {
			t.Errorf("Concat(empty) = %#v", got)
		}
		if got := GroupBy([]int{}, func(v int) int { return v }); got == nil || len(got) != 0 {
			t.Errorf("GroupBy(empty) = %#v", got)
		}
		if got := KeyBy([]int{}, func(v int) int { return v }); got == nil || len(got) != 0 {
			t.Errorf("KeyBy(empty) = %#v", got)
		}
		if got := Pluck([]int{}, func(v int) int { return v }, func(v int) string { return "" }); got == nil || len(got) != 0 {
			t.Errorf("Pluck(empty) = %#v", got)
		}
		if got := Pick(map[string]int{}); got == nil || len(got) != 0 {
			t.Errorf("Pick(empty) = %#v", got)
		}
		if got := Omit(map[string]int{}); got == nil || len(got) != 0 {
			t.Errorf("Omit(empty) = %#v", got)
		}
	})
	t.Run("inputs are not modified", func(t *testing.T) {
		src := []int{3, 1, 2, 2}
		orig := slices.Clone(src)
		_ = Unique(src)
		_ = Diff(src, []int{1})
		_ = Intersect(src, []int{1})
		_ = Chunk(src, 2)
		_ = Filter(src, func(v int) bool { return v > 1 })
		_ = Map(src, func(v int) int { return v + 1 })
		_ = GroupBy(src, func(v int) int { return v % 2 })
		_ = KeyBy(src, func(v int) int { return v })
		_ = Pluck(src, func(v int) int { return v }, func(v int) string { return "" })
		_ = Concat(src, []int{9})
		_ = Flatten([][]int{src, {9}})
		if !reflect.DeepEqual(src, orig) {
			t.Errorf("slice input modified: %v, want %v", src, orig)
		}
		m := map[string]int{"a": 1, "b": 2}
		_ = Pick(m, "a")
		_ = Omit(m, "a")
		_ = Merge(m, map[string]int{"a": 9})
		if !reflect.DeepEqual(m, map[string]int{"a": 1, "b": 2}) {
			t.Errorf("map input modified: %v", m)
		}
	})
	t.Run("nil callbacks panic", func(t *testing.T) {
		calls := []struct {
			name string
			fn   func()
		}{
			{"Filter", func() { Filter([]int{1}, nil) }},
			{"Map", func() { Map[int, string]([]int{1}, nil) }},
			{"GroupBy", func() { GroupBy[int, int]([]int{1}, nil) }},
			{"KeyBy", func() { KeyBy[int, int]([]int{1}, nil) }},
			{"Pluck key", func() { Pluck[int, int, int]([]int{1}, nil, func(int) int { return 0 }) }},
			{"Pluck val", func() { Pluck[int, int, string]([]int{1}, func(v int) int { return v }, nil) }},
		}
		for _, tc := range calls {
			func() {
				defer func() {
					if recover() == nil {
						t.Errorf("%s with nil callback did not panic", tc.name)
					}
				}()
				tc.fn()
			}()
		}
	})
}
