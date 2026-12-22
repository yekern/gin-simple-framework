package database

import (
	"context"
	crand "crypto/rand"
	"encoding/binary"
	"math/rand/v2"
	"sync"
	"time"

	"gorm.io/gorm"
)

const (
	fakerStringChars   = "abcdefghijklmnopqrstuvwxyz0123456789"
	fakerEmailSuffix   = "@example.com"
	fakerEmailLocalLen = 8
)

var (
	fakerSurnames   = []string{"张", "王", "李", "赵", "刘", "陈", "杨", "黄", "周", "吴"}
	fakerGivenNames = []string{"伟", "芳", "娜", "敏", "静", "强", "磊", "洋", "勇", "军", "杰", "娟", "艳", "涛", "明", "超", "秀英", "霞", "平", "刚"}
)

// Faker generates pseudo-random field values in a reproducible sequence for a
// given seed. All methods are safe for concurrent use. It is not a secure
// random source and must not be used for passwords or secrets.
type Faker struct {
	mu  sync.Mutex
	rng *rand.Rand
}

// NewFaker returns a Faker whose method sequence is determined by seed.
func NewFaker(seed int64) *Faker {
	return &Faker{
		rng: rand.New(rand.NewPCG(uint64(seed), uint64(seed)^0x9e3779b97f4a7c15)),
	}
}

// Name returns a generated name.
func (f *Faker) Name() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	surname := fakerSurnames[f.rng.IntN(len(fakerSurnames))]
	given := fakerGivenNames[f.rng.IntN(len(fakerGivenNames))]
	return surname + given
}

// Email returns a generated email address.
func (f *Faker) Email() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stringLocked(fakerEmailLocalLen) + fakerEmailSuffix
}

// Mobile returns an 11-digit mobile number matching ^1[3-9]\d{9}$.
func (f *Faker) Mobile() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	buf := make([]byte, 11)
	buf[0] = '1'
	buf[1] = byte('3' + f.rng.IntN(7))
	for i := 2; i < len(buf); i++ {
		buf[i] = byte('0' + f.rng.IntN(10))
	}
	return string(buf)
}

// Int returns a value in the closed interval [min, max]. When min > max the
// bounds are swapped.
func (f *Faker) Int(min, max int) int {
	if min > max {
		min, max = max, min
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return min + f.rng.IntN(max-min+1)
}

// Bool returns a random boolean.
func (f *Faker) Bool() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.rng.IntN(2) == 0
}

// String returns a random string of length n over [a-z0-9]. Non-positive n
// returns an empty string.
func (f *Faker) String(n int) string {
	if n <= 0 {
		return ""
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stringLocked(n)
}

func (f *Faker) stringLocked(n int) string {
	buf := make([]byte, n)
	for i := range buf {
		buf[i] = fakerStringChars[f.rng.IntN(len(fakerStringChars))]
	}
	return string(buf)
}

// Factory builds values of T from a definition using its own Faker.
// WithSeed, WithFaker and State return modified copies and never mutate the
// receiver, so a factory can be shared safely across goroutines.
type Factory[T any] struct {
	definition func(f *Faker) T
	faker      *Faker
	states     []func(T) T
}

// NewFactory creates a factory with a randomly seeded Faker.
func NewFactory[T any](definition func(f *Faker) T) *Factory[T] {
	return &Factory[T]{
		definition: definition,
		faker:      newDefaultFaker(),
	}
}

func newDefaultFaker() *Faker {
	var b [8]byte
	if _, err := crand.Read(b[:]); err == nil {
		return NewFaker(int64(binary.LittleEndian.Uint64(b[:])))
	}
	return NewFaker(time.Now().UnixNano())
}

func (f *Factory[T]) clone() *Factory[T] {
	cp := *f
	cp.states = append([]func(T) T(nil), f.states...)
	return &cp
}

// WithSeed returns a copy using a deterministic Faker seeded with seed.
func (f *Factory[T]) WithSeed(seed int64) *Factory[T] {
	cp := f.clone()
	cp.faker = NewFaker(seed)
	return cp
}

// WithFaker returns a copy using the given Faker. A nil Faker falls back to a
// new randomly seeded one.
func (f *Factory[T]) WithFaker(faker *Faker) *Factory[T] {
	if faker == nil {
		faker = newDefaultFaker()
	}
	cp := f.clone()
	cp.faker = faker
	return cp
}

// State returns a copy with fn appended after the definition and any
// previously added states.
func (f *Factory[T]) State(fn func(T) T) *Factory[T] {
	cp := f.clone()
	if fn != nil {
		cp.states = append(cp.states, fn)
	}
	return cp
}

// Make builds a value from the definition and applies states in order. It
// never writes to the database.
func (f *Factory[T]) Make() T {
	v := f.definition(f.faker)
	for _, state := range f.states {
		v = state(v)
	}
	return v
}

// MakeMany builds n values. Non-positive n returns an empty slice.
func (f *Factory[T]) MakeMany(n int) []T {
	if n <= 0 {
		return []T{}
	}
	values := make([]T, 0, n)
	for range n {
		values = append(values, f.Make())
	}
	return values
}

// Create builds one value and persists it, returning the value after gorm
// fills generated fields such as the primary key.
func (f *Factory[T]) Create(ctx context.Context, db *gorm.DB) (T, error) {
	v := f.Make()
	if ctx == nil {
		ctx = context.Background()
	}
	if err := db.WithContext(ctx).Create(&v).Error; err != nil {
		var zero T
		return zero, err
	}
	return v, nil
}

// CreateMany builds n values and persists them in one batch. Non-positive n
// returns an empty slice and nil error without accessing db.
func (f *Factory[T]) CreateMany(ctx context.Context, db *gorm.DB, n int) ([]T, error) {
	if n <= 0 {
		return []T{}, nil
	}
	values := f.MakeMany(n)
	if ctx == nil {
		ctx = context.Background()
	}
	if err := db.WithContext(ctx).Create(&values).Error; err != nil {
		return nil, err
	}
	return values, nil
}
