package database

import (
	"context"
	"regexp"
	"strings"
	"sync"
	"testing"
)

var (
	mobilePattern = regexp.MustCompile(`^1[3-9]\d{9}$`)
	emailPattern  = regexp.MustCompile(`^[a-z0-9]+@example\.com$`)
)

type fakerSample struct {
	name   string
	email  string
	mobile string
	i      int
	b      bool
	s      string
}

func sampleFaker(f *Faker) fakerSample {
	return fakerSample{
		name:   f.Name(),
		email:  f.Email(),
		mobile: f.Mobile(),
		i:      f.Int(1, 1000),
		b:      f.Bool(),
		s:      f.String(12),
	}
}

func TestFaker(t *testing.T) {
	t.Run("same seed reproduces sequence", func(t *testing.T) {
		a := NewFaker(42)
		b := NewFaker(42)
		for i := range 50 {
			sa, sb := sampleFaker(a), sampleFaker(b)
			if sa != sb {
				t.Fatalf("sample %d differs: %+v vs %+v", i, sa, sb)
			}
		}
	})

	t.Run("different seeds differ", func(t *testing.T) {
		a := NewFaker(1)
		b := NewFaker(2)
		sa, sb := sampleFaker(a), sampleFaker(b)
		if sa == sb {
			t.Fatalf("different seeds produced identical sample: %+v", sa)
		}
	})

	t.Run("mobile format", func(t *testing.T) {
		f := NewFaker(7)
		for range 200 {
			mobile := f.Mobile()
			if !mobilePattern.MatchString(mobile) {
				t.Fatalf("Mobile() = %q, want ^1[3-9]\\d{9}$", mobile)
			}
		}
	})

	t.Run("name and email non-empty and shaped", func(t *testing.T) {
		f := NewFaker(9)
		for range 50 {
			if name := f.Name(); name == "" {
				t.Fatal("Name() returned empty string")
			}
			email := f.Email()
			if !emailPattern.MatchString(email) {
				t.Fatalf("Email() = %q, want [a-z0-9]+@example.com", email)
			}
		}
	})

	t.Run("int bounds inclusive and swapped", func(t *testing.T) {
		f := NewFaker(11)
		if got := f.Int(5, 5); got != 5 {
			t.Fatalf("Int(5, 5) = %d, want 5", got)
		}
		seen := map[int]bool{}
		for range 500 {
			got := f.Int(0, 3)
			if got < 0 || got > 3 {
				t.Fatalf("Int(0, 3) = %d, out of range", got)
			}
			seen[got] = true
		}
		for _, want := range []int{0, 1, 2, 3} {
			if !seen[want] {
				t.Fatalf("Int(0, 3) never produced boundary value %d", want)
			}
		}

		for range 100 {
			got := f.Int(10, 1)
			if got < 1 || got > 10 {
				t.Fatalf("Int(10, 1) = %d, want within [1, 10]", got)
			}
		}

		a := NewFaker(123)
		b := NewFaker(123)
		for range 20 {
			if x, y := a.Int(10, 1), b.Int(1, 10); x != y {
				t.Fatalf("swap not equivalent: Int(10,1)=%d Int(1,10)=%d", x, y)
			}
		}
	})

	t.Run("bool returns both values", func(t *testing.T) {
		f := NewFaker(13)
		seen := map[bool]bool{}
		for range 100 {
			seen[f.Bool()] = true
		}
		if !seen[true] || !seen[false] {
			t.Fatalf("Bool() values seen = %v, want both true and false", seen)
		}
	})

	t.Run("string length and charset", func(t *testing.T) {
		f := NewFaker(17)
		if got := f.String(0); got != "" {
			t.Fatalf("String(0) = %q, want empty", got)
		}
		if got := f.String(-3); got != "" {
			t.Fatalf("String(-3) = %q, want empty", got)
		}
		const allowed = "abcdefghijklmnopqrstuvwxyz0123456789"
		sawLetter, sawDigit := false, false
		for _, n := range []int{1, 5, 32, 128} {
			s := f.String(n)
			if len(s) != n {
				t.Fatalf("String(%d) length = %d", n, len(s))
			}
			for i := range s {
				if !strings.ContainsRune(allowed, rune(s[i])) {
					t.Fatalf("String(%d) contains disallowed byte %q", n, s[i])
				}
			}
		}
		for range 200 {
			s := f.String(8)
			for i := range s {
				if s[i] >= 'a' && s[i] <= 'z' {
					sawLetter = true
				}
				if s[i] >= '0' && s[i] <= '9' {
					sawDigit = true
				}
			}
		}
		if !sawLetter || !sawDigit {
			t.Fatalf("String() charset coverage letter=%v digit=%v, want both", sawLetter, sawDigit)
		}
	})

	t.Run("concurrent use is safe", func(t *testing.T) {
		f := NewFaker(21)
		var wg sync.WaitGroup
		for g := 0; g < 16; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 100 {
					if got := f.Mobile(); !mobilePattern.MatchString(got) {
						t.Errorf("concurrent Mobile() = %q invalid", got)
						return
					}
					_ = f.Name()
					_ = f.Email()
					_ = f.Int(-5, 5)
					_ = f.Bool()
					_ = f.String(6)
				}
			}()
		}
		wg.Wait()
	})
}

type factoryUser struct {
	ID    uint64 `gorm:"primaryKey"`
	Name  string `gorm:"size:64;not null"`
	Email string `gorm:"size:128;uniqueIndex;not null"`
	Phone string `gorm:"size:20"`
}

func newTestUserFactory() *Factory[factoryUser] {
	return NewFactory(func(f *Faker) factoryUser {
		return factoryUser{
			Name:  f.Name(),
			Email: f.Email(),
			Phone: f.Mobile(),
		}
	})
}

func TestFactory(t *testing.T) {
	_, db := newSQLiteSchemaForTest(t)
	if err := db.AutoMigrate(&factoryUser{}); err != nil {
		t.Fatalf("AutoMigrate: %v", err)
	}
	ctx := context.Background()

	t.Run("definition receives factory faker", func(t *testing.T) {
		want := NewFaker(42)
		expected := factoryUser{Name: want.Name(), Email: want.Email(), Phone: want.Mobile()}
		got := newTestUserFactory().WithSeed(42).Make()
		if got != expected {
			t.Fatalf("Make() = %+v, want %+v", got, expected)
		}
	})

	t.Run("default factory varies across calls", func(t *testing.T) {
		f := NewFactory(func(f *Faker) string { return f.String(16) })
		if a, b := f.Make(), f.Make(); a == b {
			t.Fatalf("default factory returned identical values %q", a)
		}
		if other := NewFactory(func(f *Faker) string { return f.String(16) }); other.faker == f.faker {
			t.Fatal("separate factories share a faker")
		}
	})

	t.Run("WithSeed reproducible and leaves original untouched", func(t *testing.T) {
		original := newTestUserFactory()
		originalFaker := original.faker

		seeded := original.WithSeed(42)
		first := seeded.Make()
		second := original.WithSeed(42).Make()
		if first != second {
			t.Fatalf("WithSeed(42) sequences differ: %+v vs %+v", first, second)
		}
		if original.faker != originalFaker {
			t.Fatal("WithSeed modified the original factory faker")
		}
		if seeded.faker == original.faker {
			t.Fatal("WithSeed copy shares the original faker")
		}
		if a, b := original.Make(), original.Make(); a == b {
			t.Fatalf("original factory stopped varying after WithSeed: %+v", a)
		}
	})

	t.Run("WithFaker uses given faker and leaves original untouched", func(t *testing.T) {
		original := newTestUserFactory()
		custom := NewFaker(7)
		derived := original.WithFaker(custom)
		if derived.faker != custom {
			t.Fatal("WithFaker did not adopt the supplied faker")
		}
		if original.faker == custom {
			t.Fatal("WithFaker modified the original factory")
		}

		want := NewFaker(7)
		expected := factoryUser{Name: want.Name(), Email: want.Email(), Phone: want.Mobile()}
		if got := derived.Make(); got != expected {
			t.Fatalf("WithFaker Make() = %+v, want %+v", got, expected)
		}
	})

	t.Run("State is immutable and applied in order", func(t *testing.T) {
		base := NewFactory(func(f *Faker) factoryUser {
			return factoryUser{Name: "base", Email: f.Email()}
		}).WithSeed(99)

		first := base.State(func(u factoryUser) factoryUser {
			u.Name += "-first"
			return u
		})
		second := first.State(func(u factoryUser) factoryUser {
			u.Name += "-second"
			u.Phone = "13800000000"
			return u
		})

		if got := base.Make(); got.Name != "base" || got.Phone != "" {
			t.Fatalf("base factory modified by State: %+v", got)
		}
		if got := first.Make(); got.Name != "base-first" || got.Phone != "" {
			t.Fatalf("first state Make() = %+v, want name base-first with empty phone", got)
		}
		if got := second.Make(); got.Name != "base-first-second" || got.Phone != "13800000000" {
			t.Fatalf("second state Make() = %+v, want name base-first-second and phone set", got)
		}
	})

	t.Run("State preserved through WithSeed", func(t *testing.T) {
		derived := NewFactory(func(f *Faker) factoryUser {
			return factoryUser{Name: "x", Email: f.Email()}
		}).State(func(u factoryUser) factoryUser {
			u.Phone = "13900000000"
			return u
		}).WithSeed(5)

		got := derived.Make()
		if got.Phone != "13900000000" {
			t.Fatalf("WithSeed dropped state: %+v", got)
		}
	})

	t.Run("Make does not write database", func(t *testing.T) {
		var before int64
		if err := db.Model(&factoryUser{}).Count(&before).Error; err != nil {
			t.Fatalf("count before: %v", err)
		}
		_ = newTestUserFactory().WithSeed(1).Make()
		var after int64
		if err := db.Model(&factoryUser{}).Count(&after).Error; err != nil {
			t.Fatalf("count after: %v", err)
		}
		if after != before {
			t.Fatalf("Make wrote rows: before=%d after=%d", before, after)
		}
	})

	t.Run("Create persists and backfills primary key", func(t *testing.T) {
		f := newTestUserFactory().WithSeed(3).State(func(u factoryUser) factoryUser {
			u.Email = "create@example.com"
			return u
		})
		created, err := f.Create(ctx, db)
		if err != nil {
			t.Fatalf("Create: %v", err)
		}
		if created.ID == 0 {
			t.Fatal("Create did not backfill ID")
		}
		if created.Email != "create@example.com" {
			t.Fatalf("created email = %q", created.Email)
		}
		var stored factoryUser
		if err := db.First(&stored, created.ID).Error; err != nil {
			t.Fatalf("load created row: %v", err)
		}
		if stored != created {
			t.Fatalf("stored row %+v != created %+v", stored, created)
		}
	})

	t.Run("Create propagates gorm errors", func(t *testing.T) {
		f := NewFactory(func(f *Faker) factoryUser {
			return factoryUser{Name: "dup", Email: "dup@example.com"}
		})
		if _, err := f.Create(ctx, db); err != nil {
			t.Fatalf("first Create: %v", err)
		}
		if _, err := f.Create(ctx, db); err == nil {
			t.Fatal("duplicate unique email should return error")
		}
	})

	t.Run("CreateMany persists count", func(t *testing.T) {
		var before int64
		if err := db.Model(&factoryUser{}).Count(&before).Error; err != nil {
			t.Fatalf("count before: %v", err)
		}
		created, err := newTestUserFactory().WithSeed(8).CreateMany(ctx, db, 20)
		if err != nil {
			t.Fatalf("CreateMany: %v", err)
		}
		if len(created) != 20 {
			t.Fatalf("CreateMany returned %d values, want 20", len(created))
		}
		var after int64
		if err := db.Model(&factoryUser{}).Count(&after).Error; err != nil {
			t.Fatalf("count after: %v", err)
		}
		if after-before != 20 {
			t.Fatalf("CreateMany wrote %d rows, want 20", after-before)
		}
	})

	t.Run("CreateMany propagates gorm errors", func(t *testing.T) {
		f := NewFactory(func(f *Faker) factoryUser {
			return factoryUser{Name: "dupmany", Email: "dupmany@example.com"}
		})
		if _, err := f.CreateMany(ctx, db, 2); err == nil {
			t.Fatal("batch unique violation should return error")
		}
	})

	t.Run("MakeMany and CreateMany non-positive n return empty slice", func(t *testing.T) {
		f := newTestUserFactory().WithSeed(4)
		for _, n := range []int{0, -1, -10} {
			if got := f.MakeMany(n); got == nil || len(got) != 0 {
				t.Fatalf("MakeMany(%d) = %#v, want empty slice", n, got)
			}
			// nil db proves non-positive n never touches the database.
			got, err := f.CreateMany(ctx, nil, n)
			if err != nil {
				t.Fatalf("CreateMany(%d) error = %v, want nil", n, err)
			}
			if got == nil || len(got) != 0 {
				t.Fatalf("CreateMany(%d) = %#v, want empty slice", n, got)
			}
		}
	})

	t.Run("nil context accepted", func(t *testing.T) {
		f := newTestUserFactory().WithSeed(12).State(func(u factoryUser) factoryUser {
			u.Email = "nilctx@example.com"
			return u
		})
		//lint:ignore SA1012 nil ctx intentionally exercises the fallback
		created, err := f.Create(nil, db)
		if err != nil {
			t.Fatalf("Create(nil ctx): %v", err)
		}
		if created.ID == 0 {
			t.Fatal("Create(nil ctx) did not backfill ID")
		}
	})

	t.Run("concurrent Make is safe", func(t *testing.T) {
		f := newTestUserFactory().WithSeed(55)
		var wg sync.WaitGroup
		for g := 0; g < 16; g++ {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for range 50 {
					u := f.Make()
					if u.Name == "" || !mobilePattern.MatchString(u.Phone) {
						t.Errorf("concurrent Make returned invalid user: %+v", u)
						return
					}
				}
			}()
		}
		wg.Wait()
	})
}
