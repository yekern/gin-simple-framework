package filesystem

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

func TestDriverRegistry(t *testing.T) {
	t.Run("built-in local driver is registered", func(t *testing.T) {
		factory, ok := lookupDriver("local")
		if !ok || factory == nil {
			t.Fatalf("lookupDriver(local) = %v, %v", factory, ok)
		}
	})

	t.Run("registration validation and duplicates", func(t *testing.T) {
		factory := func(DriverContext) (Driver, error) { return &stubDriver{}, nil }
		for _, name := range []string{"", "   ", "bad-name", "bad name", "bad.name", "中文"} {
			if err := RegisterDriver(name, factory); err == nil {
				t.Fatalf("RegisterDriver(%q) succeeded, want error", name)
			}
		}

		const nilFactory = "t40_nil_factory"
		deleteTestDriver(nilFactory)
		if err := RegisterDriver(nilFactory, nil); err == nil {
			t.Fatal("RegisterDriver with nil factory succeeded")
		}
		if _, ok := lookupDriver(nilFactory); ok {
			t.Fatal("nil factory driver was registered")
		}

		const mixed = "T40_Mixed"
		deleteTestDriver(mixed)
		t.Cleanup(func() { deleteTestDriver(mixed) })
		if err := RegisterDriver(mixed, factory); err != nil {
			t.Fatalf("RegisterDriver(%q) = %v", mixed, err)
		}
		if _, ok := lookupDriver("t40_mixed"); !ok {
			t.Fatal("mixed-case registration was not normalized to lowercase")
		}
		assertErrorContains(t, RegisterDriver("t40_mixed", factory), "already registered")
		assertErrorContains(t, RegisterDriver("T40_MIXED", factory), "already registered")
	})

	t.Run("reserves built-in driver names", func(t *testing.T) {
		for _, name := range []string{"local", "LOCAL", "s3", " S3 "} {
			err := RegisterDriver(name, func(DriverContext) (Driver, error) { return &stubDriver{}, nil })
			assertErrorContains(t, err, "built in")
		}
	})

	t.Run("custom driver selected by env receives DriverContext", func(t *testing.T) {
		const name = "fs_ctx_t40"
		deleteTestDriver(name)
		var got DriverContext
		driver := &stubDriver{}
		registerTestDriver(t, name, func(dc DriverContext) (Driver, error) {
			got = dc
			return driver, nil
		})

		env := filesystemTestEnv(t, map[string]string{
			"FILESYSTEM_DISKS":      "mem",
			"FILESYSTEM_MEM_DRIVER": "FS_CTX_T40",
			"FILESYSTEM_MEM_PREFIX": "/pre/",
			"FILESYSTEM_MEM_ROOT":   "ignored/root",
		})
		cfg := ConfigFromEnv(env)
		logger := discardLogger()
		mgr, err := Open(t.Context(), cfg, env, logger)
		if err != nil {
			t.Fatalf("Open = %v", err)
		}
		t.Cleanup(func() { _ = mgr.Close() })

		if got.Env != env {
			t.Fatal("DriverContext.Env is not the passed env")
		}
		if got.Disk.Name != "mem" || got.Disk.Driver != name || got.Disk.Prefix != "pre" {
			t.Fatalf("DriverContext.Disk = %+v", got.Disk)
		}
		if got.Disk.Root != "ignored/root" {
			t.Fatalf("DriverContext.Disk.Root = %q", got.Disk.Root)
		}
		if got.Logger == nil {
			t.Fatal("DriverContext.Logger is nil")
		}
		disk := mgr.Default()
		if disk.Name() != "mem" {
			t.Fatalf("disk.Name() = %q", disk.Name())
		}
		if _, err := disk.Get(t.Context(), "a//b.txt"); err != nil {
			t.Fatalf("Get = %v", err)
		}
		calls := driver.snapshot()
		if len(calls) != 1 || calls[0] != "get:pre/a/b.txt" {
			t.Fatalf("driver calls = %v", calls)
		}
	})

	t.Run("Open rejects invalid configs with disk name", func(t *testing.T) {
		root := t.TempDir()
		existingFile := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(existingFile, []byte("x"), 0o600); err != nil {
			t.Fatalf("write file: %v", err)
		}

		cases := []struct {
			name        string
			cfg         Config
			wantParts   []string
			wantInvalid bool
		}{
			{
				name:      "no disks",
				cfg:       Config{},
				wantParts: []string{"at least one disk"},
			},
			{
				name:      "empty disk name",
				cfg:       Config{Disks: []DiskConfig{{Name: "", Driver: "local", Root: root}}},
				wantParts: []string{"disk name"},
			},
			{
				name:      "invalid disk name",
				cfg:       Config{Disks: []DiskConfig{{Name: "Bad-Name", Driver: "local", Root: root}}},
				wantParts: []string{"invalid disk name", "Bad-Name"},
			},
			{
				name: "duplicate disk name",
				cfg: Config{Disks: []DiskConfig{
					{Name: "dup", Driver: "local", Root: root},
					{Name: "dup", Driver: "local", Root: root},
				}},
				wantParts: []string{"duplicate disk name", "dup"},
			},
			{
				name:      "empty driver",
				cfg:       Config{Disks: []DiskConfig{{Name: "d", Driver: "", Root: root}}},
				wantParts: []string{`disk "d"`, "driver must not be empty"},
			},
			{
				name:      "invalid driver name",
				cfg:       Config{Disks: []DiskConfig{{Name: "d", Driver: "bad-driver", Root: root}}},
				wantParts: []string{`disk "d"`, "invalid driver name"},
			},
			{
				name:      "unregistered driver omits secrets",
				cfg:       Config{Disks: []DiskConfig{{Name: "d", Driver: "missing_t40", SecretAccessKey: "SECRET_VALUE_T40"}}},
				wantParts: []string{`disk "d"`, "not registered"},
			},
			{
				name:      "local root empty",
				cfg:       Config{Disks: []DiskConfig{{Name: "d", Driver: "local", Root: ""}}},
				wantParts: []string{`disk "d"`, "root"},
			},
			{
				name:      "local root is file",
				cfg:       Config{Disks: []DiskConfig{{Name: "d", Driver: "local", Root: existingFile}}},
				wantParts: []string{`disk "d"`, "not a directory"},
			},
			{
				name:        "invalid prefix",
				cfg:         Config{Disks: []DiskConfig{{Name: "d", Driver: "local", Root: root, Prefix: "../escape"}}},
				wantParts:   []string{`disk "d"`},
				wantInvalid: true,
			},
		}

		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				mgr, err := Open(t.Context(), tc.cfg, nil, discardLogger())
				if mgr != nil {
					t.Fatalf("Open returned manager on error: %+v", mgr)
				}
				assertErrorContains(t, err, tc.wantParts...)
				if tc.wantInvalid && !errors.Is(err, ErrInvalidPath) {
					t.Fatalf("error %v does not wrap ErrInvalidPath", err)
				}
				if strings.Contains(err.Error(), "SECRET_VALUE_T40") {
					t.Fatalf("error leaks secret: %v", err)
				}
			})
		}
	})

	t.Run("local Open creates missing root directory", func(t *testing.T) {
		root := filepath.Join(t.TempDir(), "nested", "app")
		mgr, err := Open(t.Context(), Config{Disks: []DiskConfig{{Name: "local", Driver: "local", Root: root}}}, nil, discardLogger())
		if err != nil {
			t.Fatalf("Open = %v", err)
		}
		t.Cleanup(func() { _ = mgr.Close() })
		info, err := os.Stat(root)
		if err != nil || !info.IsDir() {
			t.Fatalf("root stat = %v, %v", info, err)
		}
	})

	t.Run("factory errors and nil drivers fail with disk name", func(t *testing.T) {
		failName := "t40_factory_err"
		nilName := "t40_factory_nil"
		deleteTestDriver(failName)
		deleteTestDriver(nilName)
		registerTestDriver(t, failName, func(DriverContext) (Driver, error) {
			return nil, errors.New("factory boom")
		})
		registerTestDriver(t, nilName, func(DriverContext) (Driver, error) {
			return nil, nil
		})

		_, err := Open(t.Context(), Config{Disks: []DiskConfig{{Name: "first", Driver: failName}}}, nil, discardLogger())
		assertErrorContains(t, err, `disk "first"`, "factory boom")

		_, err = Open(t.Context(), Config{Disks: []DiskConfig{{Name: "second", Driver: nilName}}}, nil, discardLogger())
		assertErrorContains(t, err, `disk "second"`, "returned nil")
	})

	t.Run("concurrent registration is safe", func(t *testing.T) {
		const count = 12
		names := make([]string, count)
		for i := range names {
			names[i] = fmt.Sprintf("t40_concurrent_%d", i)
			deleteTestDriver(names[i])
		}
		t.Cleanup(func() {
			for _, name := range names {
				deleteTestDriver(name)
			}
		})

		var wg sync.WaitGroup
		errs := make(chan error, count)
		for _, name := range names {
			wg.Add(1)
			go func(name string) {
				defer wg.Done()
				errs <- RegisterDriver(name, func(DriverContext) (Driver, error) { return &stubDriver{}, nil })
			}(name)
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Fatalf("concurrent RegisterDriver: %v", err)
			}
		}
		for _, name := range names {
			if _, ok := lookupDriver(name); !ok {
				t.Fatalf("driver %q missing after concurrent registration", name)
			}
		}
	})
}

func TestOpenCleanup(t *testing.T) {
	openErr := errors.New("open boom")
	closeErr := errors.New("close b failed")

	driverA := &closeTrackingDriver{name: "a"}
	driverB := &closeTrackingDriver{name: "b", closeErr: closeErr}
	var closeLog []string
	driverA.closeLog = &closeLog
	driverB.closeLog = &closeLog

	nameA := "t40_cleanup_a"
	nameB := "t40_cleanup_b"
	nameFail := "t40_cleanup_fail"
	deleteTestDriver(nameA)
	deleteTestDriver(nameB)
	deleteTestDriver(nameFail)
	registerTestDriver(t, nameA, func(DriverContext) (Driver, error) { return driverA, nil })
	registerTestDriver(t, nameB, func(DriverContext) (Driver, error) { return driverB, nil })
	registerTestDriver(t, nameFail, func(DriverContext) (Driver, error) { return nil, openErr })

	cfg := Config{Disks: []DiskConfig{
		{Name: "a", Driver: nameA},
		{Name: "b", Driver: nameB},
		{Name: "c", Driver: nameFail},
	}}
	mgr, err := Open(t.Context(), cfg, nil, discardLogger())
	if mgr != nil {
		t.Fatalf("Open returned manager on failure: %+v", mgr)
	}
	assertErrorContains(t, err, `disk "c"`, "open boom", "close b failed")
	if !errors.Is(err, openErr) {
		t.Fatalf("error %v does not wrap open cause", err)
	}
	if !errors.Is(err, closeErr) {
		t.Fatalf("error %v does not wrap close cause", err)
	}
	if len(closeLog) != 2 || closeLog[0] != "b" || closeLog[1] != "a" {
		t.Fatalf("close order = %v, want [b a]", closeLog)
	}
	if driverA.callsToClose() != 1 || driverB.callsToClose() != 1 {
		t.Fatalf("close calls = a:%d b:%d", driverA.callsToClose(), driverB.callsToClose())
	}
}

func TestClose(t *testing.T) {
	t.Run("closes io.Closer drivers once and is idempotent", func(t *testing.T) {
		nameOne := "t40_close_one"
		nameTwo := "t40_close_two"
		namePlain := "t40_close_plain"
		deleteTestDriver(nameOne)
		deleteTestDriver(nameTwo)
		deleteTestDriver(namePlain)

		var closeLog []string
		driverOne := &closeTrackingDriver{name: "one", closeLog: &closeLog}
		driverTwo := &closeTrackingDriver{name: "two", closeLog: &closeLog}
		plain := &stubDriver{}
		registerTestDriver(t, nameOne, func(DriverContext) (Driver, error) { return driverOne, nil })
		registerTestDriver(t, nameTwo, func(DriverContext) (Driver, error) { return driverTwo, nil })
		registerTestDriver(t, namePlain, func(DriverContext) (Driver, error) { return plain, nil })

		cfg := Config{Disks: []DiskConfig{
			{Name: "one", Driver: namePlain},
			{Name: "two", Driver: nameOne},
			{Name: "three", Driver: nameTwo},
		}}
		mgr, err := Open(t.Context(), cfg, nil, discardLogger())
		if err != nil {
			t.Fatalf("Open = %v", err)
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("first Close = %v", err)
		}
		if len(closeLog) != 2 || closeLog[0] != "two" || closeLog[1] != "one" {
			t.Fatalf("close order = %v, want [two one]", closeLog)
		}
		if driverOne.callsToClose() != 1 || driverTwo.callsToClose() != 1 {
			t.Fatalf("close calls = one:%d two:%d", driverOne.callsToClose(), driverTwo.callsToClose())
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("second Close = %v", err)
		}
		if driverOne.callsToClose() != 1 || driverTwo.callsToClose() != 1 {
			t.Fatal("second Close called drivers again")
		}
	})

	t.Run("joins close errors and remains idempotent", func(t *testing.T) {
		name := "t40_close_err"
		deleteTestDriver(name)
		closeErr := errors.New("close boom")
		driver := &closeTrackingDriver{name: "err", closeErr: closeErr}
		registerTestDriver(t, name, func(DriverContext) (Driver, error) { return driver, nil })

		mgr, err := Open(t.Context(), Config{Disks: []DiskConfig{{Name: "errdisk", Driver: name}}}, nil, discardLogger())
		if err != nil {
			t.Fatalf("Open = %v", err)
		}
		err = mgr.Close()
		assertErrorContains(t, err, `disk "errdisk"`, "close boom")
		if !errors.Is(err, closeErr) {
			t.Fatalf("Close error %v does not wrap cause", err)
		}
		if err := mgr.Close(); err != nil {
			t.Fatalf("second Close = %v, want nil", err)
		}
		if driver.callsToClose() != 1 {
			t.Fatalf("close calls = %d, want 1", driver.callsToClose())
		}
	})
}
