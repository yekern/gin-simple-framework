package filesystem

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestConfig(t *testing.T) {
	t.Run("defaults when FILESYSTEM_DISKS is unset", func(t *testing.T) {
		env := filesystemTestEnv(t, nil)
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if len(cfg.Disks) != 1 {
			t.Fatalf("len(Disks) = %d, want 1", len(cfg.Disks))
		}
		disk := cfg.Disks[0]
		if disk.Name != "default" || disk.Driver != "local" || disk.Root != "storage/app" {
			t.Fatalf("disk defaults = %+v", disk)
		}
		if disk.URL != "" || disk.Prefix != "" || disk.Bucket != "" || disk.Endpoint != "" {
			t.Fatalf("unexpected non-empty defaults: %+v", disk)
		}
		if disk.Region != "us-east-1" || disk.PathStyle {
			t.Fatalf("region/pathStyle defaults = %q, %v", disk.Region, disk.PathStyle)
		}
		if disk.AccessKeyID != "" || disk.SecretAccessKey != "" {
			t.Fatalf("unexpected credentials defaults: %+v", disk)
		}
	})

	t.Run("multi disk inheritance and overrides", func(t *testing.T) {
		env := filesystemTestEnv(t, map[string]string{
			"FILESYSTEM_DISKS":                "public, private,s3",
			"FILESYSTEM_DRIVER":               "local",
			"FILESYSTEM_ROOT":                 "storage/shared",
			"FILESYSTEM_URL":                  "https://cdn.example.com",
			"FILESYSTEM_PREFIX":               "shared-prefix",
			"FILESYSTEM_REGION":               "eu-west-1",
			"FILESYSTEM_PATH_STYLE":           "true",
			"FILESYSTEM_BUCKET":               "base-bucket",
			"FILESYSTEM_PUBLIC_ROOT":          "storage/public",
			"FILESYSTEM_PUBLIC_URL":           "/storage",
			"FILESYSTEM_PUBLIC_PREFIX":        "uploads",
			"FILESYSTEM_PRIVATE_ROOT":         "storage/private",
			"FILESYSTEM_PRIVATE_DRIVER":       "internal",
			"FILESYSTEM_S3_DRIVER":            "s3",
			"FILESYSTEM_S3_BUCKET":            "my-bucket",
			"FILESYSTEM_S3_REGION":            "ap-southeast-1",
			"FILESYSTEM_S3_PREFIX":            "objects",
			"FILESYSTEM_S3_ENDPOINT":          "http://127.0.0.1:9000",
			"FILESYSTEM_S3_PATH_STYLE":        "false",
			"FILESYSTEM_S3_ACCESS_KEY_ID":     "minioadmin",
			"FILESYSTEM_S3_SECRET_ACCESS_KEY": "minio-secret",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if len(cfg.Disks) != 3 {
			t.Fatalf("len(Disks) = %d, want 3", len(cfg.Disks))
		}
		if cfg.Disks[0].Name != "public" || cfg.Disks[1].Name != "private" || cfg.Disks[2].Name != "s3" {
			t.Fatalf("disk order = %q, %q, %q", cfg.Disks[0].Name, cfg.Disks[1].Name, cfg.Disks[2].Name)
		}

		public := cfg.Disks[0]
		if public.Driver != "local" || public.Root != "storage/public" || public.URL != "/storage" || public.Prefix != "uploads" {
			t.Fatalf("public overrides = %+v", public)
		}
		if public.Bucket != "base-bucket" || public.Region != "eu-west-1" || !public.PathStyle {
			t.Fatalf("public inherited base = %+v", public)
		}
		if public.Endpoint != "" || public.AccessKeyID != "" || public.SecretAccessKey != "" {
			t.Fatalf("public should not see s3-only keys: %+v", public)
		}

		private := cfg.Disks[1]
		if private.Driver != "internal" || private.Root != "storage/private" {
			t.Fatalf("private overrides = %+v", private)
		}
		if private.URL != "https://cdn.example.com" || private.Prefix != "shared-prefix" {
			t.Fatalf("private inherited base = %+v", private)
		}

		s3 := cfg.Disks[2]
		if s3.Driver != "s3" || s3.Bucket != "my-bucket" || s3.Region != "ap-southeast-1" || s3.Prefix != "objects" {
			t.Fatalf("s3 overrides = %+v", s3)
		}
		if s3.Root != "storage/shared" || s3.URL != "https://cdn.example.com" || s3.Endpoint != "http://127.0.0.1:9000" {
			t.Fatalf("s3 inherited base = %+v", s3)
		}
		if s3.PathStyle || s3.AccessKeyID != "minioadmin" || s3.SecretAccessKey != "minio-secret" {
			t.Fatalf("s3 credential/path-style = %+v", s3)
		}
	})

	t.Run("disk names normalize to lowercase", func(t *testing.T) {
		env := filesystemTestEnv(t, map[string]string{
			"FILESYSTEM_DISKS":         "Public",
			"FILESYSTEM_PUBLIC_ROOT":   "storage/upper",
			"FILESYSTEM_PUBLIC_URL":    "/upper",
			"FILESYSTEM_PUBLIC_DRIVER": "local",
		})
		cfg := ConfigFromEnv(env)
		if len(cfg.Disks) != 1 {
			t.Fatalf("len(Disks) = %d", len(cfg.Disks))
		}
		disk := cfg.Disks[0]
		if disk.Name != "public" || disk.Root != "storage/upper" || disk.URL != "/upper" {
			t.Fatalf("normalized disk = %+v", disk)
		}
	})

	t.Run("unlisted disk overrides are ignored", func(t *testing.T) {
		env := filesystemTestEnv(t, map[string]string{
			"FILESYSTEM_DISKS":        "public",
			"FILESYSTEM_PUBLIC_ROOT":  "storage/public",
			"FILESYSTEM_OTHER_ROOT":   "storage/other",
			"FILESYSTEM_OTHER_BUCKET": "other-bucket",
		})
		cfg := ConfigFromEnv(env)
		if err := env.Err(); err != nil {
			t.Fatalf("env.Err = %v", err)
		}
		if len(cfg.Disks) != 1 {
			t.Fatalf("len(Disks) = %d", len(cfg.Disks))
		}
		if cfg.Disks[0].Name != "public" || cfg.Disks[0].Root != "storage/public" || cfg.Disks[0].Bucket != "" {
			t.Fatalf("disk = %+v", cfg.Disks[0])
		}
	})

	t.Run("manager exposes configured disks and first is default", func(t *testing.T) {
		base := t.TempDir()
		publicRoot := filepath.Join(base, "public")
		privateRoot := filepath.Join(base, "private")
		env := filesystemTestEnv(t, map[string]string{
			"FILESYSTEM_DISKS":        "public,private",
			"FILESYSTEM_PUBLIC_ROOT":  publicRoot,
			"FILESYSTEM_PRIVATE_ROOT": privateRoot,
		})
		cfg := ConfigFromEnv(env)
		mgr, err := Open(t.Context(), cfg, env, discardLogger())
		if err != nil {
			t.Fatalf("Open = %v", err)
		}
		t.Cleanup(func() { _ = mgr.Close() })

		if got := mgr.Default().Name(); got != "public" {
			t.Fatalf("Default().Name() = %q, want public", got)
		}
		if names := mgr.Names(); len(names) != 2 || names[0] != "public" || names[1] != "private" {
			t.Fatalf("Names() = %v", names)
		}
		disk, err := mgr.Disk("private")
		if err != nil {
			t.Fatalf("Disk(private) = %v", err)
		}
		if disk.Name() != "private" {
			t.Fatalf("disk.Name() = %q", disk.Name())
		}
		if _, err := mgr.Disk("missing"); err == nil {
			t.Fatal("Disk(missing) succeeded")
		}
		for _, root := range []string{publicRoot, privateRoot} {
			info, err := os.Stat(root)
			if err != nil || !info.IsDir() {
				t.Fatalf("root %s not created: %v, %v", root, info, err)
			}
		}
	})

	t.Run("invalid bool recorded in env.Err", func(t *testing.T) {
		env := filesystemTestEnv(t, map[string]string{
			"FILESYSTEM_PATH_STYLE": "not-a-bool",
		})
		cfg := ConfigFromEnv(env)
		if cfg.Disks[0].PathStyle {
			t.Fatal("invalid bool should fall back to false")
		}
		err := env.Err()
		if err == nil || !strings.Contains(err.Error(), "FILESYSTEM_PATH_STYLE") {
			t.Fatalf("env.Err = %v, want FILESYSTEM_PATH_STYLE error", err)
		}
	})
}
