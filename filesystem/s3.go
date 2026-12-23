package filesystem

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"iter"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/credentials"
	"github.com/aws/aws-sdk-go-v2/feature/s3/manager"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go/logging"
)

const (
	s3MinPresignTTL   = time.Second
	s3MaxPresignTTL   = 7 * 24 * time.Hour
	s3DeleteBatchSize = 1000
)

func init() {
	if err := registerBuiltinDriver("s3", newS3); err != nil {
		panic(err)
	}
}

var _ Driver = (*s3Driver)(nil)

type s3Driver struct {
	client    *s3.Client
	uploader  *manager.Uploader
	presigner *s3.PresignClient

	bucket         string
	region         string
	endpointScheme string
	endpointHost   string
	endpointPath   string
	pathStyle      bool
	customURL      string
}

func newS3(dc DriverContext) (Driver, error) {
	disk := dc.Disk
	if strings.TrimSpace(disk.Bucket) == "" {
		return nil, errors.New("filesystem: s3: bucket must not be empty")
	}
	if strings.TrimSpace(disk.Region) == "" {
		return nil, errors.New("filesystem: s3: region must not be empty")
	}
	if (disk.AccessKeyID == "") != (disk.SecretAccessKey == "") {
		return nil, errors.New("filesystem: s3: access key id and secret access key must be set together")
	}

	endpointScheme, endpointHost, endpointPath := "", "", ""
	if disk.Endpoint != "" {
		parsed, err := url.Parse(disk.Endpoint)
		if err != nil || (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
			return nil, errors.New("filesystem: s3: endpoint must be an http(s) URL")
		}
		endpointScheme, endpointHost = parsed.Scheme, parsed.Host
		endpointPath = strings.TrimRight(parsed.EscapedPath(), "/")
	}

	loadOpts := []func(*awsconfig.LoadOptions) error{
		awsconfig.WithRegion(disk.Region),
		awsconfig.WithLogger(logging.Nop{}),
	}
	if disk.AccessKeyID != "" {
		loadOpts = append(loadOpts, awsconfig.WithCredentialsProvider(
			credentials.NewStaticCredentialsProvider(disk.AccessKeyID, disk.SecretAccessKey, ""),
		))
	}
	cfg, err := awsconfig.LoadDefaultConfig(context.Background(), loadOpts...)
	if err != nil {
		return nil, fmt.Errorf("filesystem: s3: load aws config: %w", err)
	}

	client := s3.NewFromConfig(cfg, func(o *s3.Options) {
		if disk.Endpoint != "" {
			o.BaseEndpoint = aws.String(disk.Endpoint)
		}
		if disk.PathStyle {
			o.UsePathStyle = true
		}
	})

	return &s3Driver{
		client:         client,
		uploader:       manager.NewUploader(client),
		presigner:      s3.NewPresignClient(client),
		bucket:         disk.Bucket,
		region:         disk.Region,
		endpointScheme: endpointScheme,
		endpointHost:   endpointHost,
		endpointPath:   endpointPath,
		pathStyle:      disk.PathStyle,
		customURL:      disk.URL,
	}, nil
}

func (s *s3Driver) key(p string) (string, error) {
	return normalizePath(p, false)
}

func (s *s3Driver) dirPrefix(directory string) (string, error) {
	if directory == "" {
		return "", nil
	}
	cleaned, err := normalizePath(directory, false)
	if err != nil {
		return "", err
	}
	return ensureTrailingSlash(cleaned), nil
}

func (s *s3Driver) Put(ctx context.Context, p string, data []byte, opts PutOptions) error {
	key, err := s.key(p)
	if err != nil {
		return err
	}
	input := &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
		Body:   bytes.NewReader(data),
	}
	if opts.ContentType != "" {
		input.ContentType = aws.String(opts.ContentType)
	}
	_, err = s.client.PutObject(ctx, input)
	return mapS3Error(err)
}

func (s *s3Driver) PutStream(ctx context.Context, p string, r io.Reader, opts PutOptions) error {
	key, err := s.key(p)
	if err != nil {
		return err
	}
	input := &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
		Body:   r,
	}
	if opts.ContentType != "" {
		input.ContentType = aws.String(opts.ContentType)
	}
	_, err = s.uploader.Upload(ctx, input)
	return mapS3Error(err)
}

func (s *s3Driver) Get(ctx context.Context, p string) ([]byte, error) {
	key, err := s.key(p)
	if err != nil {
		return nil, err
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, mapS3Error(err)
	}
	defer out.Body.Close()
	data, err := io.ReadAll(out.Body)
	if err != nil {
		return nil, err
	}
	return data, nil
}

func (s *s3Driver) GetStream(ctx context.Context, p string) (io.ReadCloser, error) {
	key, err := s.key(p)
	if err != nil {
		return nil, err
	}
	out, err := s.client.GetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return nil, mapS3Error(err)
	}
	return out.Body, nil
}

func (s *s3Driver) Stat(ctx context.Context, p string) (FileInfo, error) {
	if strings.HasSuffix(p, "/") {
		return FileInfo{}, fmt.Errorf("%w: %q is a directory placeholder", ErrNotFound, p)
	}
	key, err := s.key(p)
	if err != nil {
		return FileInfo{}, err
	}
	out, err := s.client.HeadObject(ctx, &s3.HeadObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		return FileInfo{}, mapS3Error(err)
	}
	return FileInfo{
		Size:         aws.ToInt64(out.ContentLength),
		LastModified: aws.ToTime(out.LastModified),
		ContentType:  aws.ToString(out.ContentType),
	}, nil
}

func (s *s3Driver) Delete(ctx context.Context, p string) error {
	key, err := s.key(p)
	if err != nil {
		return err
	}
	return s.deleteKey(ctx, key)
}

func (s *s3Driver) deleteKey(ctx context.Context, key string) error {
	_, err := s.client.DeleteObject(ctx, &s3.DeleteObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	})
	if err != nil {
		mapped := mapS3Error(err)
		if errors.Is(mapped, ErrNotFound) {
			return nil
		}
		return mapped
	}
	return nil
}

func (s *s3Driver) Copy(ctx context.Context, from, to string) error {
	fromKey, err := s.key(from)
	if err != nil {
		return err
	}
	toKey, err := s.key(to)
	if err != nil {
		return err
	}
	return s.copyKey(ctx, fromKey, toKey)
}

func (s *s3Driver) copyKey(ctx context.Context, fromKey, toKey string) error {
	_, err := s.client.CopyObject(ctx, &s3.CopyObjectInput{
		Bucket:     aws.String(s.bucket),
		Key:        aws.String(toKey),
		CopySource: aws.String(s.bucket + "/" + escapePathSegments(fromKey)),
	})
	return mapS3Error(err)
}

func (s *s3Driver) Move(ctx context.Context, from, to string) error {
	fromKey, err := s.key(from)
	if err != nil {
		return err
	}
	toKey, err := s.key(to)
	if err != nil {
		return err
	}
	if fromKey == toKey {
		return nil
	}
	if err := s.copyKey(ctx, fromKey, toKey); err != nil {
		return err
	}
	return s.deleteKey(ctx, fromKey)
}

func (s *s3Driver) URL(ctx context.Context, p string) (string, error) {
	key, err := s.key(p)
	if err != nil {
		return "", err
	}
	escaped := escapePathSegments(key)
	if s.customURL != "" {
		return strings.TrimRight(s.customURL, "/") + "/" + escaped, nil
	}

	scheme := "https"
	host := "s3." + s.region + ".amazonaws.com"
	if s.endpointHost != "" {
		scheme = s.endpointScheme
		host = s.endpointHost
	}
	if s.pathStyle {
		return scheme + "://" + host + s.endpointPath + "/" + s.bucket + "/" + escaped, nil
	}
	return scheme + "://" + s.bucket + "." + host + s.endpointPath + "/" + escaped, nil
}

func (s *s3Driver) TemporaryURL(ctx context.Context, p string, ttl time.Duration) (string, error) {
	key, err := s.key(p)
	if err != nil {
		return "", err
	}
	if ttl < s3MinPresignTTL || ttl > s3MaxPresignTTL {
		return "", errors.New("filesystem: s3: temporary URL TTL must be between 1s and 7d")
	}
	out, err := s.presigner.PresignGetObject(ctx, &s3.GetObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
	}, s3.WithPresignExpires(ttl))
	if err != nil {
		return "", mapS3Error(err)
	}
	return out.URL, nil
}

func (s *s3Driver) Files(ctx context.Context, directory string) iter.Seq2[string, error] {
	return s.listDirect(ctx, directory, false)
}

func (s *s3Driver) Directories(ctx context.Context, directory string) iter.Seq2[string, error] {
	return s.listDirect(ctx, directory, true)
}

func (s *s3Driver) listDirect(ctx context.Context, directory string, wantDirs bool) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		prefix, err := s.dirPrefix(directory)
		if err != nil {
			yield("", err)
			return
		}
		var token *string
		for {
			if err := ctx.Err(); err != nil {
				yield("", err)
				return
			}
			out, err := s.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
				Bucket:            aws.String(s.bucket),
				Prefix:            aws.String(prefix),
				Delimiter:         aws.String("/"),
				ContinuationToken: token,
			})
			if err != nil {
				yield("", mapS3Error(err))
				return
			}
			if wantDirs {
				for _, common := range out.CommonPrefixes {
					if common.Prefix == nil {
						continue
					}
					dir := strings.TrimSuffix(*common.Prefix, "/")
					if dir == "" {
						continue
					}
					if !yield(dir, nil) {
						return
					}
				}
			} else {
				for _, object := range out.Contents {
					if object.Key == nil {
						continue
					}
					key := *object.Key
					if strings.HasSuffix(key, "/") {
						continue
					}
					if !yield(key, nil) {
						return
					}
				}
			}
			if !aws.ToBool(out.IsTruncated) {
				return
			}
			if out.NextContinuationToken == nil || *out.NextContinuationToken == "" {
				return
			}
			token = out.NextContinuationToken
		}
	}
}

func (s *s3Driver) AllFiles(ctx context.Context, directory string) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		prefix, err := s.dirPrefix(directory)
		if err != nil {
			yield("", err)
			return
		}
		var token *string
		for {
			if err := ctx.Err(); err != nil {
				yield("", err)
				return
			}
			out, err := s.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
				Bucket:            aws.String(s.bucket),
				Prefix:            aws.String(prefix),
				ContinuationToken: token,
			})
			if err != nil {
				yield("", mapS3Error(err))
				return
			}
			for _, object := range out.Contents {
				if object.Key == nil {
					continue
				}
				key := *object.Key
				if strings.HasSuffix(key, "/") {
					continue
				}
				if !yield(key, nil) {
					return
				}
			}
			if !aws.ToBool(out.IsTruncated) {
				return
			}
			if out.NextContinuationToken == nil || *out.NextContinuationToken == "" {
				return
			}
			token = out.NextContinuationToken
		}
	}
}

func (s *s3Driver) MakeDirectory(ctx context.Context, p string) error {
	key, err := s.key(p)
	if err != nil {
		return err
	}
	key = ensureTrailingSlash(key)
	_, err = s.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String(s.bucket),
		Key:    aws.String(key),
		Body:   bytes.NewReader(nil),
	})
	return mapS3Error(err)
}

func (s *s3Driver) DeleteDirectory(ctx context.Context, p string) error {
	if p == "" {
		return fmt.Errorf("%w: disk root cannot be deleted", ErrInvalidPath)
	}
	prefix, err := s.dirPrefix(p)
	if err != nil {
		return err
	}

	var keys []string
	var token *string
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		out, err := s.client.ListObjectsV2(ctx, &s3.ListObjectsV2Input{
			Bucket:            aws.String(s.bucket),
			Prefix:            aws.String(prefix),
			ContinuationToken: token,
		})
		if err != nil {
			return mapS3Error(err)
		}
		for _, object := range out.Contents {
			if object.Key != nil && *object.Key != "" {
				keys = append(keys, *object.Key)
			}
		}
		if !aws.ToBool(out.IsTruncated) {
			break
		}
		if out.NextContinuationToken == nil || *out.NextContinuationToken == "" {
			break
		}
		token = out.NextContinuationToken
	}

	for start := 0; start < len(keys); start += s3DeleteBatchSize {
		if err := ctx.Err(); err != nil {
			return err
		}
		end := min(start+s3DeleteBatchSize, len(keys))
		batch := keys[start:end]
		objects := make([]types.ObjectIdentifier, len(batch))
		for i, key := range batch {
			objects[i] = types.ObjectIdentifier{Key: aws.String(key)}
		}
		out, err := s.client.DeleteObjects(ctx, &s3.DeleteObjectsInput{
			Bucket: aws.String(s.bucket),
			Delete: &types.Delete{
				Objects: objects,
				Quiet:   aws.Bool(true),
			},
		})
		if err != nil {
			return mapS3Error(err)
		}
		if out != nil && len(out.Errors) > 0 {
			first := out.Errors[0]
			return fmt.Errorf("filesystem: s3: delete %q: %s", aws.ToString(first.Key), aws.ToString(first.Code))
		}
	}
	return nil
}

func ensureTrailingSlash(p string) string {
	if p == "" || strings.HasSuffix(p, "/") {
		return p
	}
	return p + "/"
}

func mapS3Error(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, ErrNotFound) {
		return err
	}
	var noSuchKey *types.NoSuchKey
	if errors.As(err, &noSuchKey) {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	var notFound *types.NotFound
	if errors.As(err, &notFound) {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	var apiErr interface{ ErrorCode() string }
	if errors.As(err, &apiErr) {
		switch apiErr.ErrorCode() {
		case "NoSuchKey", "NotFound":
			return fmt.Errorf("%w: %w", ErrNotFound, err)
		}
	}
	var statusErr interface{ HTTPStatusCode() int }
	if errors.As(err, &statusErr) && statusErr.HTTPStatusCode() == http.StatusNotFound {
		return fmt.Errorf("%w: %w", ErrNotFound, err)
	}
	return err
}
