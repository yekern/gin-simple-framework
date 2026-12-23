// Package collection provides pure generic slice and map helpers that
// complement the standard library.
package collection

// Unique returns items with duplicates removed, keeping the first occurrence
// and the original order. A nil input returns nil.
func Unique[T comparable](items []T) []T {
	if items == nil {
		return nil
	}
	seen := make(map[T]struct{}, len(items))
	out := make([]T, 0, len(items))
	for _, item := range items {
		if _, ok := seen[item]; ok {
			continue
		}
		seen[item] = struct{}{}
		out = append(out, item)
	}
	return out
}

// Diff returns items from a that are not present in b, preserving a's order
// and duplicates. A nil a returns nil.
func Diff[T comparable](a, b []T) []T {
	if a == nil {
		return nil
	}
	set := make(map[T]struct{}, len(b))
	for _, item := range b {
		set[item] = struct{}{}
	}
	out := make([]T, 0, len(a))
	for _, item := range a {
		if _, ok := set[item]; !ok {
			out = append(out, item)
		}
	}
	return out
}

// Intersect returns items from a that are also present in b, in a's order. A
// nil a returns nil.
func Intersect[T comparable](a, b []T) []T {
	if a == nil {
		return nil
	}
	set := make(map[T]struct{}, len(b))
	for _, item := range b {
		set[item] = struct{}{}
	}
	out := make([]T, 0, len(a))
	for _, item := range a {
		if _, ok := set[item]; ok {
			out = append(out, item)
		}
	}
	return out
}

// Chunk splits items into chunks of at most size elements. It returns nil when
// size <= 0 or items is nil.
func Chunk[T any](items []T, size int) [][]T {
	if size <= 0 || items == nil {
		return nil
	}
	out := make([][]T, 0, (len(items)+size-1)/size)
	for start := 0; start < len(items); start += size {
		end := min(start+size, len(items))
		chunk := make([]T, end-start)
		copy(chunk, items[start:end])
		out = append(out, chunk)
	}
	return out
}

// Filter returns the items for which keep reports true. A nil keep panics.
func Filter[T any](items []T, keep func(T) bool) []T {
	if keep == nil {
		panic("collection: nil keep callback")
	}
	if items == nil {
		return nil
	}
	out := make([]T, 0, len(items))
	for _, item := range items {
		if keep(item) {
			out = append(out, item)
		}
	}
	return out
}

// Map applies fn to every item and returns the results. A nil fn panics.
func Map[T, R any](items []T, fn func(T) R) []R {
	if fn == nil {
		panic("collection: nil map callback")
	}
	if items == nil {
		return nil
	}
	out := make([]R, len(items))
	for i, item := range items {
		out[i] = fn(item)
	}
	return out
}

// GroupBy groups items by key, preserving each group's insertion order. It
// returns nil for a nil input. A nil key panics.
func GroupBy[K comparable, T any](items []T, key func(T) K) map[K][]T {
	if key == nil {
		panic("collection: nil group key callback")
	}
	if items == nil {
		return nil
	}
	out := make(map[K][]T)
	for _, item := range items {
		k := key(item)
		out[k] = append(out[k], item)
	}
	return out
}

// KeyBy indexes items by key; later items overwrite earlier ones for duplicate
// keys. It returns nil for a nil input. A nil key panics.
func KeyBy[K comparable, T any](items []T, key func(T) K) map[K]T {
	if key == nil {
		panic("collection: nil key callback")
	}
	if items == nil {
		return nil
	}
	out := make(map[K]T, len(items))
	for _, item := range items {
		out[key(item)] = item
	}
	return out
}

// Pluck indexes values derived from items by key; later items overwrite
// earlier ones for duplicate keys. It returns nil for a nil input. A nil key
// or val panics.
func Pluck[T any, K comparable, V any](items []T, key func(T) K, val func(T) V) map[K]V {
	if key == nil {
		panic("collection: nil pluck key callback")
	}
	if val == nil {
		panic("collection: nil pluck value callback")
	}
	if items == nil {
		return nil
	}
	out := make(map[K]V, len(items))
	for _, item := range items {
		out[key(item)] = val(item)
	}
	return out
}

// Concat concatenates the non-nil lists into a new slice. It returns nil when
// no non-nil list is given.
func Concat[T any](lists ...[]T) []T {
	total := 0
	hasList := false
	for _, list := range lists {
		if list == nil {
			continue
		}
		hasList = true
		total += len(list)
	}
	if !hasList {
		return nil
	}
	out := make([]T, 0, total)
	for _, list := range lists {
		out = append(out, list...)
	}
	return out
}

// Flatten concatenates inner slices one level deep, skipping nil inner slices.
// A nil input returns nil.
func Flatten[T any](lists [][]T) []T {
	if lists == nil {
		return nil
	}
	total := 0
	for _, list := range lists {
		total += len(list)
	}
	out := make([]T, 0, total)
	for _, list := range lists {
		out = append(out, list...)
	}
	return out
}

// First returns the first item and true, or the zero value and false for an
// empty or nil slice.
func First[T any](items []T) (T, bool) {
	if len(items) == 0 {
		var zero T
		return zero, false
	}
	return items[0], true
}

// Last returns the last item and true, or the zero value and false for an
// empty or nil slice.
func Last[T any](items []T) (T, bool) {
	if len(items) == 0 {
		var zero T
		return zero, false
	}
	return items[len(items)-1], true
}
