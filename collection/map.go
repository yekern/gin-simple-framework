package collection

// Keys returns the keys of m in an unspecified order. A nil map returns nil.
func Keys[K comparable, V any](m map[K]V) []K {
	if m == nil {
		return nil
	}
	out := make([]K, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// Values returns the values of m in an unspecified order. A nil map returns
// nil.
func Values[K comparable, V any](m map[K]V) []V {
	if m == nil {
		return nil
	}
	out := make([]V, 0, len(m))
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

// Pick returns a new map containing only the keys present in m; missing keys
// are ignored. A nil map returns nil.
func Pick[K comparable, V any](m map[K]V, keys ...K) map[K]V {
	if m == nil {
		return nil
	}
	out := make(map[K]V, len(keys))
	for _, k := range keys {
		if v, ok := m[k]; ok {
			out[k] = v
		}
	}
	return out
}

// Omit returns a new map without the specified keys. The input map is not
// modified. A nil map returns nil.
func Omit[K comparable, V any](m map[K]V, keys ...K) map[K]V {
	if m == nil {
		return nil
	}
	excluded := make(map[K]struct{}, len(keys))
	for _, k := range keys {
		excluded[k] = struct{}{}
	}
	out := make(map[K]V, len(m))
	for k, v := range m {
		if _, skip := excluded[k]; skip {
			continue
		}
		out[k] = v
	}
	return out
}

// Merge combines maps into a new map; later maps overwrite earlier ones and
// nil maps are skipped. With no non-nil map it returns nil.
func Merge[K comparable, V any](maps ...map[K]V) map[K]V {
	hasMap := false
	for _, m := range maps {
		if m != nil {
			hasMap = true
			break
		}
	}
	if !hasMap {
		return nil
	}
	out := make(map[K]V)
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}
