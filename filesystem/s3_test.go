package filesystem

import (
	"bytes"
	"context"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

type s3StubObject struct {
	data         []byte
	contentType  string
	lastModified time.Time
}

type s3Stub struct {
	mu            sync.Mutex
	bucket        string
	objects       map[string]*s3StubObject
	pageSize      int
	deny          bool
	requestCount  int
	deleteBatches [][]string
	copySources   []string
}

func newS3Stub(bucket string) *s3Stub {
	return &s3Stub{
		bucket:   bucket,
		objects:  make(map[string]*s3StubObject),
		pageSize: 1000,
	}
}

func (s *s3Stub) seed(key string, data []byte, contentType string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.objects[key] = &s3StubObject{
		data:         append([]byte(nil), data...),
		contentType:  contentType,
		lastModified: time.Now().UTC(),
	}
}

func (s *s3Stub) object(key string) ([]byte, string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	obj, ok := s.objects[key]
	if !ok {
		return nil, "", false
	}
	return append([]byte(nil), obj.data...), obj.contentType, true
}

func (s *s3Stub) keys() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	keys := make([]string, 0, len(s.objects))
	for key := range s.objects {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (s *s3Stub) requests() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.requestCount
}

func (s *s3Stub) deleteBatchSizes() []int {
	s.mu.Lock()
	defer s.mu.Unlock()
	sizes := make([]int, len(s.deleteBatches))
	for i, batch := range s.deleteBatches {
		sizes[i] = len(batch)
	}
	return sizes
}

func (s *s3Stub) copySourceList() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.copySources...)
}

func (s *s3Stub) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.requestCount++
	deny := s.deny
	s.mu.Unlock()
	if deny {
		writeS3StubError(w, http.StatusForbidden, "AccessDenied", "access denied")
		return
	}

	bucketPrefix := "/" + s.bucket
	if r.URL.Path != bucketPrefix && !strings.HasPrefix(r.URL.Path, bucketPrefix+"/") {
		writeS3StubError(w, http.StatusNotFound, "NoSuchBucket", "bucket not found")
		return
	}
	key := strings.TrimPrefix(r.URL.Path, bucketPrefix)
	key = strings.TrimPrefix(key, "/")
	query := r.URL.Query()

	switch {
	case r.Method == http.MethodGet && query.Get("list-type") == "2":
		s.handleList(w, query)
	case r.Method == http.MethodPost && query.Has("delete"):
		s.handleDeleteObjects(w, r)
	case r.Method == http.MethodGet && key != "":
		s.handleGet(w, key)
	case r.Method == http.MethodHead && key != "":
		s.handleHead(w, key)
	case r.Method == http.MethodDelete && key != "":
		s.handleDelete(w, key)
	case r.Method == http.MethodPut && r.Header.Get("X-Amz-Copy-Source") != "":
		s.handleCopy(w, r, key)
	case r.Method == http.MethodPut && key != "":
		s.handlePut(w, r, key)
	default:
		http.NotFound(w, r)
	}
}

func (s *s3Stub) handlePut(w http.ResponseWriter, r *http.Request, key string) {
	data, err := io.ReadAll(r.Body)
	if err != nil {
		writeS3StubError(w, http.StatusBadRequest, "InvalidRequest", "read body failed")
		return
	}
	s.mu.Lock()
	s.objects[key] = &s3StubObject{
		data:         data,
		contentType:  r.Header.Get("Content-Type"),
		lastModified: time.Now().UTC(),
	}
	s.mu.Unlock()
	w.Header().Set("ETag", `"stub-etag"`)
	w.WriteHeader(http.StatusOK)
}

func (s *s3Stub) handleGet(w http.ResponseWriter, key string) {
	s.mu.Lock()
	obj, ok := s.objects[key]
	var data []byte
	contentType := ""
	lastModified := time.Time{}
	if ok {
		data = append([]byte(nil), obj.data...)
		contentType = obj.contentType
		lastModified = obj.lastModified
	}
	s.mu.Unlock()
	if !ok {
		writeS3StubError(w, http.StatusNotFound, "NoSuchKey", "key not found")
		return
	}
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.Header().Set("Last-Modified", lastModified.UTC().Format(http.TimeFormat))
	w.Header().Set("ETag", `"stub-etag"`)
	w.WriteHeader(http.StatusOK)
	if len(data) > 0 {
		_, _ = w.Write(data)
	}
}

func (s *s3Stub) handleHead(w http.ResponseWriter, key string) {
	s.mu.Lock()
	obj, ok := s.objects[key]
	var size int
	contentType := ""
	lastModified := time.Time{}
	if ok {
		size = len(obj.data)
		contentType = obj.contentType
		lastModified = obj.lastModified
	}
	s.mu.Unlock()
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	if contentType != "" {
		w.Header().Set("Content-Type", contentType)
	}
	w.Header().Set("Content-Length", strconv.Itoa(size))
	w.Header().Set("Last-Modified", lastModified.UTC().Format(http.TimeFormat))
	w.Header().Set("ETag", `"stub-etag"`)
	w.WriteHeader(http.StatusOK)
}

func (s *s3Stub) handleDelete(w http.ResponseWriter, key string) {
	s.mu.Lock()
	delete(s.objects, key)
	s.mu.Unlock()
	w.WriteHeader(http.StatusNoContent)
}

func (s *s3Stub) handleCopy(w http.ResponseWriter, r *http.Request, toKey string) {
	rawSource := r.Header.Get("X-Amz-Copy-Source")
	decoded, err := url.PathUnescape(rawSource)
	if err != nil {
		decoded = rawSource
	}
	decoded = strings.TrimPrefix(decoded, "/")
	sourceBucket, sourceKey, ok := strings.Cut(decoded, "/")
	if !ok || sourceBucket != s.bucket {
		writeS3StubError(w, http.StatusBadRequest, "InvalidArgument", "invalid copy source")
		return
	}

	s.mu.Lock()
	s.copySources = append(s.copySources, rawSource)
	source, found := s.objects[sourceKey]
	if found {
		s.objects[toKey] = &s3StubObject{
			data:         append([]byte(nil), source.data...),
			contentType:  source.contentType,
			lastModified: time.Now().UTC(),
		}
	}
	s.mu.Unlock()
	if !found {
		writeS3StubError(w, http.StatusNotFound, "NoSuchKey", "source key not found")
		return
	}
	body := `<?xml version="1.0" encoding="UTF-8"?>` +
		`<CopyObjectResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">` +
		`<ETag>"stub-etag"</ETag>` +
		`<LastModified>` + time.Now().UTC().Format(time.RFC3339) + `</LastModified>` +
		`</CopyObjectResult>`
	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, body)
}

func (s *s3Stub) handleDeleteObjects(w http.ResponseWriter, r *http.Request) {
	var payload struct {
		Objects []struct {
			Key string `xml:"Key"`
		} `xml:"Object"`
	}
	if err := xml.NewDecoder(r.Body).Decode(&payload); err != nil {
		writeS3StubError(w, http.StatusBadRequest, "MalformedXML", "invalid delete payload")
		return
	}
	if len(payload.Objects) > s3DeleteBatchSize {
		writeS3StubError(w, http.StatusBadRequest, "MalformedXML", "too many delete keys")
		return
	}
	batch := make([]string, 0, len(payload.Objects))
	s.mu.Lock()
	for _, object := range payload.Objects {
		batch = append(batch, object.Key)
		delete(s.objects, object.Key)
	}
	s.deleteBatches = append(s.deleteBatches, batch)
	s.mu.Unlock()

	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><DeleteResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/"></DeleteResult>`)
}

type s3StubListObject struct {
	key          string
	size         int
	lastModified time.Time
}

func (s *s3Stub) handleList(w http.ResponseWriter, query url.Values) {
	prefix := query.Get("prefix")
	delimiter := query.Get("delimiter")
	token := query.Get("continuation-token")

	s.mu.Lock()
	allKeys := make([]string, 0, len(s.objects))
	for key := range s.objects {
		if strings.HasPrefix(key, prefix) {
			allKeys = append(allKeys, key)
		}
	}
	sort.Strings(allKeys)
	pageSize := s.pageSize
	if pageSize <= 0 {
		pageSize = 1000
	}

	var contents []s3StubListObject
	var commonPrefixes []string
	truncated := false
	nextToken := ""

	if delimiter != "" {
		seenPrefixes := make(map[string]struct{})
		for _, key := range allKeys {
			obj := s.objects[key]
			rest := strings.TrimPrefix(key, prefix)
			if idx := strings.Index(rest, "/"); idx >= 0 {
				common := prefix + rest[:idx+1]
				if _, seen := seenPrefixes[common]; !seen {
					seenPrefixes[common] = struct{}{}
					commonPrefixes = append(commonPrefixes, common)
				}
				continue
			}
			contents = append(contents, s3StubListObject{key: key, size: len(obj.data), lastModified: obj.lastModified})
		}
		sort.Strings(commonPrefixes)
	} else {
		offset := 0
		if token != "" {
			if parsed, err := strconv.Atoi(token); err == nil && parsed >= 0 {
				offset = parsed
			}
		}
		if offset > len(allKeys) {
			offset = len(allKeys)
		}
		end := offset + pageSize
		if end > len(allKeys) {
			end = len(allKeys)
		}
		if end < len(allKeys) {
			truncated = true
			nextToken = strconv.Itoa(end)
		}
		for _, key := range allKeys[offset:end] {
			obj := s.objects[key]
			contents = append(contents, s3StubListObject{key: key, size: len(obj.data), lastModified: obj.lastModified})
		}
	}
	s.mu.Unlock()

	var b strings.Builder
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>`)
	b.WriteString(`<ListBucketResult xmlns="http://s3.amazonaws.com/doc/2006-03-01/">`)
	fmt.Fprintf(&b, `<Name>%s</Name>`, s3XMLEscape(s.bucket))
	fmt.Fprintf(&b, `<Prefix>%s</Prefix>`, s3XMLEscape(prefix))
	fmt.Fprintf(&b, `<KeyCount>%d</KeyCount>`, len(contents)+len(commonPrefixes))
	b.WriteString(`<MaxKeys>1000</MaxKeys>`)
	if delimiter != "" {
		fmt.Fprintf(&b, `<Delimiter>%s</Delimiter>`, s3XMLEscape(delimiter))
	}
	fmt.Fprintf(&b, `<IsTruncated>%t</IsTruncated>`, truncated)
	if nextToken != "" {
		fmt.Fprintf(&b, `<NextContinuationToken>%s</NextContinuationToken>`, s3XMLEscape(nextToken))
	}
	for _, content := range contents {
		fmt.Fprintf(&b, `<Contents><Key>%s</Key><LastModified>%s</LastModified><ETag>"stub-etag"</ETag><Size>%d</Size><StorageClass>STANDARD</StorageClass></Contents>`,
			s3XMLEscape(content.key), content.lastModified.UTC().Format(time.RFC3339), content.size)
	}
	for _, common := range commonPrefixes {
		fmt.Fprintf(&b, `<CommonPrefixes><Prefix>%s</Prefix></CommonPrefixes>`, s3XMLEscape(common))
	}
	b.WriteString(`</ListBucketResult>`)

	w.Header().Set("Content-Type", "application/xml")
	w.WriteHeader(http.StatusOK)
	_, _ = io.WriteString(w, b.String())
}

func writeS3StubError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/xml")
	w.Header().Set("x-amz-request-id", "stub-request")
	w.WriteHeader(status)
	fmt.Fprintf(w, `<?xml version="1.0" encoding="UTF-8"?><Error><Code>%s</Code><Message>%s</Message><RequestId>stub-request</RequestId></Error>`,
		s3XMLEscape(code), s3XMLEscape(message))
}

func s3XMLEscape(value string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(value))
	return buf.String()
}

func startS3Stub(t *testing.T) (*s3Stub, *httptest.Server) {
	t.Helper()
	stub := newS3Stub("test-bucket")
	server := httptest.NewServer(stub)
	t.Cleanup(server.Close)
	return stub, server
}

func openS3TestDisk(t *testing.T, server *httptest.Server, mutate func(*DiskConfig)) *Disk {
	t.Helper()
	cfg := DiskConfig{
		Name:            "s3",
		Driver:          "s3",
		Bucket:          "test-bucket",
		Region:          "us-east-1",
		Endpoint:        server.URL,
		PathStyle:       true,
		AccessKeyID:     "test-access-key",
		SecretAccessKey: "test-secret-key",
	}
	if mutate != nil {
		mutate(&cfg)
	}
	mgr, err := Open(t.Context(), Config{Disks: []DiskConfig{cfg}}, nil, discardLogger())
	if err != nil {
		t.Fatalf("Open s3 = %v", err)
	}
	t.Cleanup(func() { _ = mgr.Close() })
	return mgr.Default()
}

func openS3DiskNoServer(t *testing.T, cfg DiskConfig) (*Manager, error) {
	t.Helper()
	if cfg.Name == "" {
		cfg.Name = "s3"
	}
	if cfg.Driver == "" {
		cfg.Driver = "s3"
	}
	return Open(t.Context(), Config{Disks: []DiskConfig{cfg}}, nil, discardLogger())
}

func TestS3URLEndpointPath(t *testing.T) {
	ctx := t.Context()
	cases := []struct {
		name string
		cfg  DiskConfig
		path string
		want string
	}{
		{
			name: "path style keeps endpoint path",
			cfg: DiskConfig{
				Bucket: "my-bucket", Region: "us-east-1",
				Endpoint: "https://s3.example.com/minio", PathStyle: true,
				AccessKeyID: "ak", SecretAccessKey: "sk",
				Prefix: "uploads",
			},
			path: "dir/a b.txt",
			want: "https://s3.example.com/minio/my-bucket/uploads/dir/a%20b.txt",
		},
		{
			name: "virtual host keeps endpoint path",
			cfg: DiskConfig{
				Bucket: "my-bucket", Region: "us-east-1",
				Endpoint: "https://s3.example.com/minio", PathStyle: false,
				AccessKeyID: "ak", SecretAccessKey: "sk",
			},
			path: "dir/a b.txt",
			want: "https://my-bucket.s3.example.com/minio/dir/a%20b.txt",
		},
		{
			name: "trailing slash in endpoint path is normalized",
			cfg: DiskConfig{
				Bucket: "my-bucket", Region: "us-east-1",
				Endpoint: "https://s3.example.com/minio/", PathStyle: true,
				AccessKeyID: "ak", SecretAccessKey: "sk",
			},
			path: "a.txt",
			want: "https://s3.example.com/minio/my-bucket/a.txt",
		},
		{
			name: "default aws endpoint unchanged",
			cfg: DiskConfig{
				Bucket: "my-bucket", Region: "us-east-1",
				AccessKeyID: "ak", SecretAccessKey: "sk",
			},
			path: "a.txt",
			want: "https://my-bucket.s3.us-east-1.amazonaws.com/a.txt",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mgr, err := openS3DiskNoServer(t, tc.cfg)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			t.Cleanup(func() { _ = mgr.Close() })
			got, err := mgr.Default().URL(ctx, tc.path)
			if err != nil {
				t.Fatalf("URL: %v", err)
			}
			if got != tc.want {
				t.Fatalf("URL = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestS3Unit(t *testing.T) {
	ctx := t.Context()

	t.Run("built-in driver registered and config validation", func(t *testing.T) {
		if factory, ok := lookupDriver("s3"); !ok || factory == nil {
			t.Fatalf("lookupDriver(s3) = %v, %v", factory, ok)
		}

		cases := []struct {
			name      string
			cfg       DiskConfig
			wantParts []string
			secrets   []string
		}{
			{
				name:      "empty bucket",
				cfg:       DiskConfig{Name: "s3disk", Driver: "s3", Bucket: "", Region: "us-east-1", AccessKeyID: "AK_T41", SecretAccessKey: "SECRET_T41"},
				wantParts: []string{`disk "s3disk"`, "bucket"},
				secrets:   []string{"AK_T41", "SECRET_T41"},
			},
			{
				name:      "empty region",
				cfg:       DiskConfig{Name: "s3disk", Driver: "s3", Bucket: "bucket", Region: ""},
				wantParts: []string{`disk "s3disk"`, "region"},
			},
			{
				name:      "access key without secret",
				cfg:       DiskConfig{Name: "s3disk", Driver: "s3", Bucket: "bucket", Region: "us-east-1", AccessKeyID: "AK_ONLY_T41", SecretAccessKey: ""},
				wantParts: []string{`disk "s3disk"`, "set together"},
				secrets:   []string{"AK_ONLY_T41"},
			},
			{
				name:      "secret without access key",
				cfg:       DiskConfig{Name: "s3disk", Driver: "s3", Bucket: "bucket", Region: "us-east-1", AccessKeyID: "", SecretAccessKey: "SECRET_ONLY_T41"},
				wantParts: []string{`disk "s3disk"`, "set together"},
				secrets:   []string{"SECRET_ONLY_T41"},
			},
			{
				name:      "invalid endpoint",
				cfg:       DiskConfig{Name: "s3disk", Driver: "s3", Bucket: "bucket", Region: "us-east-1", Endpoint: "not-a-url"},
				wantParts: []string{`disk "s3disk"`, "endpoint"},
			},
			{
				name:      "non-http endpoint",
				cfg:       DiskConfig{Name: "s3disk", Driver: "s3", Bucket: "bucket", Region: "us-east-1", Endpoint: "ftp://example.com"},
				wantParts: []string{`disk "s3disk"`, "endpoint"},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				mgr, err := openS3DiskNoServer(t, tc.cfg)
				if mgr != nil {
					t.Fatalf("Open returned manager on error: %+v", mgr)
				}
				assertErrorContains(t, err, tc.wantParts...)
				for _, secret := range tc.secrets {
					if strings.Contains(err.Error(), secret) {
						t.Fatalf("error leaks secret %q: %v", secret, err)
					}
				}
			})
		}

		mgr, err := openS3DiskNoServer(t, DiskConfig{
			Name: "default", Bucket: "bucket", Region: "us-east-1",
		})
		if err != nil {
			t.Fatalf("Open with default credential chain = %v", err)
		}
		_ = mgr.Close()
	})

	t.Run("put get stream stat exists delete with prefix", func(t *testing.T) {
		stub, server := startS3Stub(t)
		disk := openS3TestDisk(t, server, func(cfg *DiskConfig) {
			cfg.Prefix = "/uploads/"
		})

		if err := disk.Put(ctx, "notes/hello.txt", []byte("hello"), ContentType("text/plain")); err != nil {
			t.Fatalf("Put = %v", err)
		}
		data, contentType, ok := stub.object("uploads/notes/hello.txt")
		if !ok || string(data) != "hello" || contentType != "text/plain" {
			t.Fatalf("stored object = %q, %q, %v", data, contentType, ok)
		}
		for _, key := range stub.keys() {
			if strings.Contains(key, "uploads/uploads") {
				t.Fatalf("prefix applied twice: %v", stub.keys())
			}
		}

		got, err := disk.Get(ctx, "notes/hello.txt")
		if err != nil || string(got) != "hello" {
			t.Fatalf("Get = %q, %v", got, err)
		}
		rc, err := disk.GetStream(ctx, "notes/hello.txt")
		if err != nil {
			t.Fatalf("GetStream = %v", err)
		}
		streamed, err := io.ReadAll(rc)
		_ = rc.Close()
		if err != nil || string(streamed) != "hello" {
			t.Fatalf("stream = %q, %v", streamed, err)
		}

		info, err := disk.Stat(ctx, "notes/hello.txt")
		if err != nil {
			t.Fatalf("Stat = %v", err)
		}
		if info.Size != 5 || info.IsDir || info.ContentType != "text/plain" || info.LastModified.IsZero() {
			t.Fatalf("Stat = %+v", info)
		}
		size, err := disk.Size(ctx, "notes/hello.txt")
		if err != nil || size != 5 {
			t.Fatalf("Size = %d, %v", size, err)
		}
		modified, err := disk.LastModified(ctx, "notes/hello.txt")
		if err != nil || !modified.Equal(info.LastModified) {
			t.Fatalf("LastModified = %v, %v", modified, err)
		}
		exists, err := disk.Exists(ctx, "notes/hello.txt")
		if err != nil || !exists {
			t.Fatalf("Exists = %v, %v", exists, err)
		}
		missing, err := disk.Exists(ctx, "notes/missing.txt")
		if err != nil || missing {
			t.Fatalf("Exists missing = %v, %v", missing, err)
		}

		if err := disk.Put(ctx, "empty.bin", nil); err != nil {
			t.Fatalf("Put empty = %v", err)
		}
		empty, err := disk.Get(ctx, "empty.bin")
		if err != nil || len(empty) != 0 {
			t.Fatalf("Get empty = %q, %v", empty, err)
		}

		if _, err := disk.Get(ctx, "notes/missing.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Get missing = %v, want ErrNotFound", err)
		}
		if _, err := disk.GetStream(ctx, "notes/missing.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("GetStream missing = %v, want ErrNotFound", err)
		}
		if _, err := disk.Stat(ctx, "notes/missing.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Stat missing = %v, want ErrNotFound", err)
		}
		if _, err := disk.Size(ctx, "notes/missing.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Size missing = %v, want ErrNotFound", err)
		}

		if err := disk.Delete(ctx, "notes/hello.txt"); err != nil {
			t.Fatalf("Delete = %v", err)
		}
		if _, err := disk.Get(ctx, "notes/hello.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Get deleted = %v, want ErrNotFound", err)
		}
		if err := disk.Delete(ctx, "notes/hello.txt"); err != nil {
			t.Fatalf("Delete missing = %v, want nil", err)
		}
	})

	t.Run("put stream non-seekable and stream errors", func(t *testing.T) {
		stub, server := startS3Stub(t)
		disk := openS3TestDisk(t, server, nil)

		reader := io.NopCloser(strings.NewReader("stream-data"))
		if err := disk.PutStream(ctx, "stream/data.bin", reader, ContentType("application/octet-stream")); err != nil {
			t.Fatalf("PutStream = %v", err)
		}
		data, contentType, ok := stub.object("stream/data.bin")
		if !ok || string(data) != "stream-data" || contentType != "application/octet-stream" {
			t.Fatalf("stored stream object = %q, %q, %v", data, contentType, ok)
		}
		got, err := disk.Get(ctx, "stream/data.bin")
		if err != nil || string(got) != "stream-data" {
			t.Fatalf("Get streamed = %q, %v", got, err)
		}
	})

	t.Run("copy move and idempotent delete", func(t *testing.T) {
		stub, server := startS3Stub(t)
		disk := openS3TestDisk(t, server, nil)

		if err := disk.Put(ctx, "src/a.txt", []byte("alpha")); err != nil {
			t.Fatalf("Put = %v", err)
		}
		if err := disk.Copy(ctx, "src/a.txt", "dst/copy.txt"); err != nil {
			t.Fatalf("Copy = %v", err)
		}
		if data, _, ok := stub.object("dst/copy.txt"); !ok || string(data) != "alpha" {
			t.Fatalf("copied object = %q, %v", data, ok)
		}
		if data, err := disk.Get(ctx, "src/a.txt"); err != nil || string(data) != "alpha" {
			t.Fatalf("source after Copy = %q, %v", data, err)
		}
		if err := disk.Copy(ctx, "src/missing.txt", "dst/x.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Copy missing = %v, want ErrNotFound", err)
		}

		if err := disk.Put(ctx, "dir/a b.txt", []byte("spaced")); err != nil {
			t.Fatalf("Put spaced = %v", err)
		}
		if err := disk.Copy(ctx, "dir/a b.txt", "dir/c.txt"); err != nil {
			t.Fatalf("Copy spaced = %v", err)
		}
		if data, err := disk.Get(ctx, "dir/c.txt"); err != nil || string(data) != "spaced" {
			t.Fatalf("Get spaced copy = %q, %v", data, err)
		}
		sources := stub.copySourceList()
		if len(sources) < 2 || !strings.Contains(sources[0], "test-bucket/src/a.txt") {
			t.Fatalf("copy sources = %v", sources)
		}

		if err := disk.Move(ctx, "dst/copy.txt", "archive/moved.txt"); err != nil {
			t.Fatalf("Move = %v", err)
		}
		if data, err := disk.Get(ctx, "archive/moved.txt"); err != nil || string(data) != "alpha" {
			t.Fatalf("moved object = %q, %v", data, err)
		}
		if _, err := disk.Get(ctx, "dst/copy.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("source after Move = %v, want ErrNotFound", err)
		}
		if err := disk.Move(ctx, "archive/moved.txt", "archive/moved.txt"); err != nil {
			t.Fatalf("Move same path = %v", err)
		}
		if _, err := disk.Get(ctx, "archive/moved.txt"); err != nil {
			t.Fatalf("object after same-path Move = %v", err)
		}
		if err := disk.Move(ctx, "dst/missing.txt", "archive/x.txt"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Move missing = %v, want ErrNotFound", err)
		}
		if err := disk.Delete(ctx, "archive/moved.txt"); err != nil {
			t.Fatalf("Delete = %v", err)
		}
		if err := disk.Delete(ctx, "archive/moved.txt"); err != nil {
			t.Fatalf("Delete missing = %v, want nil", err)
		}
	})

	t.Run("directories listings and prefix stripping", func(t *testing.T) {
		stub, server := startS3Stub(t)
		stub.pageSize = 2
		disk := openS3TestDisk(t, server, func(cfg *DiskConfig) {
			cfg.Prefix = "uploads"
		})

		for path, content := range map[string]string{
			"root.txt":      "r",
			"dir/a.txt":     "a",
			"dir/sub/b.txt": "b",
			"other/e.txt":   "e",
		} {
			if err := disk.Put(ctx, path, []byte(content)); err != nil {
				t.Fatalf("Put %s = %v", path, err)
			}
		}
		if err := disk.MakeDirectory(ctx, "dir"); err != nil {
			t.Fatalf("MakeDirectory dir = %v", err)
		}
		if err := disk.MakeDirectory(ctx, "dir/sub"); err != nil {
			t.Fatalf("MakeDirectory dir/sub = %v", err)
		}
		if data, _, ok := stub.object("uploads/dir/"); !ok || len(data) != 0 {
			t.Fatalf("directory placeholder = %q, %v", data, ok)
		}
		if _, err := disk.Stat(ctx, "dir/"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("Stat directory = %v, want ErrNotFound", err)
		}

		paths, errs := collectSeq(disk.Files(ctx, ""))
		if len(errs) != 0 || strings.Join(paths, ",") != "root.txt" {
			t.Fatalf("Files root = %v, %v", paths, errs)
		}
		paths, errs = collectSeq(disk.Directories(ctx, ""))
		if len(errs) != 0 || strings.Join(paths, ",") != "dir,other" {
			t.Fatalf("Directories root = %v, %v", paths, errs)
		}
		paths, errs = collectSeq(disk.Files(ctx, "dir"))
		if len(errs) != 0 || strings.Join(paths, ",") != "dir/a.txt" {
			t.Fatalf("Files dir = %v, %v", paths, errs)
		}
		paths, errs = collectSeq(disk.Directories(ctx, "dir"))
		if len(errs) != 0 || strings.Join(paths, ",") != "dir/sub" {
			t.Fatalf("Directories dir = %v, %v", paths, errs)
		}
		all, errs := collectSeq(disk.AllFiles(ctx, ""))
		if len(errs) != 0 || strings.Join(all, ",") != "dir/a.txt,dir/sub/b.txt,other/e.txt,root.txt" {
			t.Fatalf("AllFiles root = %v, %v", all, errs)
		}
		allDir, errs := collectSeq(disk.AllFiles(ctx, "dir"))
		if len(errs) != 0 || strings.Join(allDir, ",") != "dir/a.txt,dir/sub/b.txt" {
			t.Fatalf("AllFiles dir = %v, %v", allDir, errs)
		}
		for _, p := range all {
			if _, err := disk.Get(ctx, p); err != nil {
				t.Fatalf("Get listed path %q = %v", p, err)
			}
		}
		for _, list := range []func() ([]string, []error){
			func() ([]string, []error) { return collectSeq(disk.Files(ctx, "missing")) },
			func() ([]string, []error) { return collectSeq(disk.AllFiles(ctx, "missing")) },
			func() ([]string, []error) { return collectSeq(disk.Directories(ctx, "missing")) },
		} {
			paths, errs := list()
			if len(paths) != 0 || len(errs) != 0 {
				t.Fatalf("missing directory list = %v, %v", paths, errs)
			}
		}

		rawDriver := disk.driver
		if _, err := rawDriver.Stat(ctx, "uploads/dir/"); !errors.Is(err, ErrNotFound) {
			t.Fatalf("driver Stat trailing slash = %v, want ErrNotFound", err)
		}
	})

	t.Run("delete directory paginates and batches 1000", func(t *testing.T) {
		stub, server := startS3Stub(t)
		stub.pageSize = 1000
		disk := openS3TestDisk(t, server, nil)

		stub.seed("bulk/", nil, "")
		for i := 0; i < 1199; i++ {
			stub.seed(fmt.Sprintf("bulk/f%04d", i), []byte("x"), "")
		}
		stub.seed("keep.txt", []byte("keep"), "")
		stub.seed("bulkish.txt", []byte("bulkish"), "")

		if err := disk.DeleteDirectory(ctx, "bulk"); err != nil {
			t.Fatalf("DeleteDirectory = %v", err)
		}
		if rem := stub.keys(); len(rem) != 2 || rem[0] != "bulkish.txt" || rem[1] != "keep.txt" {
			t.Fatalf("remaining keys = %v", rem)
		}
		sizes := stub.deleteBatchSizes()
		if len(sizes) != 2 || sizes[0] != 1000 || sizes[1] != 200 {
			t.Fatalf("delete batch sizes = %v, want [1000 200]", sizes)
		}

		if err := disk.DeleteDirectory(ctx, "bulk"); err != nil {
			t.Fatalf("DeleteDirectory idempotent = %v", err)
		}
		if sizes := stub.deleteBatchSizes(); len(sizes) != 2 {
			t.Fatalf("idempotent DeleteDirectory issued deletes: %v", sizes)
		}
		if err := disk.DeleteDirectory(ctx, ""); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("DeleteDirectory empty = %v, want ErrInvalidPath", err)
		}
	})

	t.Run("URL generation variants", func(t *testing.T) {
		_, server := startS3Stub(t)

		custom := openS3TestDisk(t, server, func(cfg *DiskConfig) {
			cfg.URL = "https://cdn.example.com/assets/"
			cfg.Prefix = "uploads"
		})
		u, err := custom.URL(ctx, "dir/a b.txt")
		if err != nil {
			t.Fatalf("URL custom = %v", err)
		}
		if want := "https://cdn.example.com/assets/uploads/dir/a%20b.txt"; u != want {
			t.Fatalf("URL custom = %q, want %q", u, want)
		}
		if _, err := custom.URL(ctx, "../bad"); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("URL invalid path = %v, want ErrInvalidPath", err)
		}

		pathStyle := openS3TestDisk(t, server, func(cfg *DiskConfig) {
			cfg.Prefix = "uploads"
		})
		u, err = pathStyle.URL(ctx, "a.txt")
		if err != nil {
			t.Fatalf("URL path style = %v", err)
		}
		if want := server.URL + "/test-bucket/uploads/a.txt"; u != want {
			t.Fatalf("URL path style = %q, want %q", u, want)
		}

		virtual, err := openS3DiskNoServer(t, DiskConfig{
			Bucket: "my-bucket", Region: "us-east-1",
			Endpoint: "http://127.0.0.1:9000", PathStyle: false,
			AccessKeyID: "ak", SecretAccessKey: "sk",
		})
		if err != nil {
			t.Fatalf("Open virtual endpoint = %v", err)
		}
		defer virtual.Close()
		u, err = virtual.Default().URL(ctx, "dir/a b.txt")
		if err != nil {
			t.Fatalf("URL virtual endpoint = %v", err)
		}
		if want := "http://my-bucket.127.0.0.1:9000/dir/a%20b.txt"; u != want {
			t.Fatalf("URL virtual endpoint = %q, want %q", u, want)
		}

		defaultAWS, err := openS3DiskNoServer(t, DiskConfig{
			Bucket: "my-bucket", Region: "ap-southeast-1", PathStyle: false,
			AccessKeyID: "ak", SecretAccessKey: "sk",
		})
		if err != nil {
			t.Fatalf("Open default AWS = %v", err)
		}
		defer defaultAWS.Close()
		u, err = defaultAWS.Default().URL(ctx, "dir/a b.txt")
		if err != nil {
			t.Fatalf("URL default AWS = %v", err)
		}
		if want := "https://my-bucket.s3.ap-southeast-1.amazonaws.com/dir/a%20b.txt"; u != want {
			t.Fatalf("URL default AWS = %q, want %q", u, want)
		}

		defaultPath, err := openS3DiskNoServer(t, DiskConfig{
			Bucket: "my-bucket", Region: "ap-southeast-1", PathStyle: true,
			AccessKeyID: "ak", SecretAccessKey: "sk",
		})
		if err != nil {
			t.Fatalf("Open default path style = %v", err)
		}
		defer defaultPath.Close()
		u, err = defaultPath.Default().URL(ctx, "dir/a b.txt")
		if err != nil {
			t.Fatalf("URL default path style = %v", err)
		}
		if want := "https://s3.ap-southeast-1.amazonaws.com/my-bucket/dir/a%20b.txt"; u != want {
			t.Fatalf("URL default path style = %q, want %q", u, want)
		}
	})

	t.Run("TemporaryURL presigns and validates TTL", func(t *testing.T) {
		stub, server := startS3Stub(t)
		disk := openS3TestDisk(t, server, nil)

		before := stub.requests()
		signed, err := disk.TemporaryURL(ctx, "reports/2026 a.pdf", 15*time.Minute)
		if err != nil {
			t.Fatalf("TemporaryURL = %v", err)
		}
		if stub.requests() != before {
			t.Fatal("TemporaryURL made an HTTP request")
		}
		parsed, err := url.Parse(signed)
		if err != nil {
			t.Fatalf("parse presigned URL: %v", err)
		}
		if parsed.Host != strings.TrimPrefix(server.URL, "http://") {
			t.Fatalf("presigned host = %q, want %q", parsed.Host, strings.TrimPrefix(server.URL, "http://"))
		}
		if parsed.Path != "/test-bucket/reports/2026 a.pdf" {
			t.Fatalf("presigned path = %q", parsed.Path)
		}
		if got := parsed.Query().Get("X-Amz-Expires"); got != "900" {
			t.Fatalf("X-Amz-Expires = %q, want 900", got)
		}
		if parsed.Query().Get("X-Amz-Signature") == "" {
			t.Fatal("presigned URL missing X-Amz-Signature")
		}

		for _, ttl := range []time.Duration{1 * time.Second, 7 * 24 * time.Hour} {
			if _, err := disk.TemporaryURL(ctx, "missing.txt", ttl); err != nil {
				t.Fatalf("TemporaryURL ttl %v = %v", ttl, err)
			}
		}
		for _, ttl := range []time.Duration{0, 500 * time.Millisecond, -time.Second, 7*24*time.Hour + time.Second} {
			if _, err := disk.TemporaryURL(ctx, "reports/2026 a.pdf", ttl); err == nil {
				t.Fatalf("TemporaryURL ttl %v succeeded, want error", ttl)
			}
		}
		if _, err := disk.TemporaryURL(ctx, "../bad", time.Minute); !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("TemporaryURL invalid path = %v, want ErrInvalidPath", err)
		}
	})

	t.Run("unexpected errors are not mapped to ErrNotFound", func(t *testing.T) {
		stub, server := startS3Stub(t)
		disk := openS3TestDisk(t, server, nil)

		stub.mu.Lock()
		stub.deny = true
		stub.mu.Unlock()
		if _, err := disk.Get(ctx, "a.txt"); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("Get denied = %v, want non-NotFound error", err)
		}
		if err := disk.Put(ctx, "a.txt", []byte("x")); err == nil || errors.Is(err, ErrNotFound) {
			t.Fatalf("Put denied = %v, want non-NotFound error", err)
		}
	})
}

func TestS3Integration(t *testing.T) {
	endpoint := os.Getenv("TEST_S3_ENDPOINT")
	bucket := os.Getenv("TEST_S3_BUCKET")
	if endpoint == "" || bucket == "" {
		t.Skip("set TEST_S3_ENDPOINT and TEST_S3_BUCKET to run S3 integration tests")
	}
	region := os.Getenv("TEST_S3_REGION")
	if region == "" {
		region = "us-east-1"
	}
	pathStyle := true
	if raw := os.Getenv("TEST_S3_PATH_STYLE"); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			t.Fatalf("parse TEST_S3_PATH_STYLE: %v", err)
		}
		pathStyle = parsed
	}

	cfg := DiskConfig{
		Name:            "s3",
		Driver:          "s3",
		Bucket:          bucket,
		Region:          region,
		Endpoint:        endpoint,
		PathStyle:       pathStyle,
		AccessKeyID:     os.Getenv("TEST_S3_ACCESS_KEY_ID"),
		SecretAccessKey: os.Getenv("TEST_S3_SECRET_ACCESS_KEY"),
	}
	mgr, err := Open(t.Context(), Config{Disks: []DiskConfig{cfg}}, nil, discardLogger())
	if err != nil {
		t.Fatalf("Open s3 = %v", err)
	}
	defer func() { _ = mgr.Close() }()
	disk := mgr.Default()
	ctx := t.Context()

	base := fmt.Sprintf("goframework-test-%d", time.Now().UnixNano())
	cleanup := func() { _ = disk.DeleteDirectory(context.Background(), base) }
	t.Cleanup(cleanup)

	if err := disk.Put(ctx, base+"/notes/hello.txt", []byte("hello"), ContentType("text/plain")); err != nil {
		t.Fatalf("Put = %v", err)
	}
	if got, err := disk.Get(ctx, base+"/notes/hello.txt"); err != nil || string(got) != "hello" {
		t.Fatalf("Get = %q, %v", got, err)
	}

	large := io.NopCloser(strings.NewReader(strings.Repeat("x", 6*1024*1024)))
	if err := disk.PutStream(ctx, base+"/stream/large.bin", large, ContentType("application/octet-stream")); err != nil {
		t.Fatalf("PutStream large = %v", err)
	}
	rc, err := disk.GetStream(ctx, base+"/stream/large.bin")
	if err != nil {
		t.Fatalf("GetStream = %v", err)
	}
	streamed, err := io.ReadAll(rc)
	_ = rc.Close()
	if err != nil || len(streamed) != 6*1024*1024 {
		t.Fatalf("streamed large size = %d, %v", len(streamed), err)
	}

	info, err := disk.Stat(ctx, base+"/notes/hello.txt")
	if err != nil || info.Size != 5 {
		t.Fatalf("Stat = %+v, %v", info, err)
	}
	if err := disk.MakeDirectory(ctx, base+"/dir"); err != nil {
		t.Fatalf("MakeDirectory = %v", err)
	}
	if err := disk.Put(ctx, base+"/dir/a.txt", []byte("a")); err != nil {
		t.Fatalf("Put dir/a = %v", err)
	}
	if err := disk.Put(ctx, base+"/dir/sub/b.txt", []byte("b")); err != nil {
		t.Fatalf("Put dir/sub/b = %v", err)
	}
	if err := disk.Copy(ctx, base+"/dir/a.txt", base+"/dir/copy.txt"); err != nil {
		t.Fatalf("Copy = %v", err)
	}
	if err := disk.Move(ctx, base+"/dir/copy.txt", base+"/dir/moved.txt"); err != nil {
		t.Fatalf("Move = %v", err)
	}
	all, errs := collectSeq(disk.AllFiles(ctx, base+"/dir"))
	if len(errs) != 0 || len(all) != 3 {
		t.Fatalf("AllFiles = %v, %v", all, errs)
	}
	if _, err := disk.TemporaryURL(ctx, base+"/notes/hello.txt", 5*time.Minute); err != nil {
		t.Fatalf("TemporaryURL = %v", err)
	}
	if err := disk.DeleteDirectory(ctx, base+"/dir"); err != nil {
		t.Fatalf("DeleteDirectory = %v", err)
	}
	if exists, err := disk.Exists(ctx, base+"/dir/a.txt"); err != nil || exists {
		t.Fatalf("dir/a exists after delete = %v, %v", exists, err)
	}
	if err := disk.Delete(ctx, base+"/notes/hello.txt"); err != nil {
		t.Fatalf("Delete = %v", err)
	}
	if err := disk.Delete(ctx, base+"/stream/large.bin"); err != nil {
		t.Fatalf("Delete large = %v", err)
	}
}
