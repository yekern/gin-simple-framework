package captcha

import (
	"context"
	"crypto/subtle"
	"fmt"
	"strings"
	"time"

	"github.com/mojocn/base64Captcha"

	"github.com/yekern/gin-simple-framework/cache"
)

const imageKeyPrefix = "captcha:image:"

// imageCaptcha implements image mode by generating through a base64Captcha
// driver directly and storing the answer in the framework cache.
type imageCaptcha struct {
	driver base64Captcha.Driver
	cache  *cache.Cache
	ttl    time.Duration
}

func newImage(cfg Config, c *cache.Cache) (*imageCaptcha, error) {
	driver, err := imageDriver(cfg)
	if err != nil {
		return nil, err
	}
	return &imageCaptcha{driver: driver, cache: c, ttl: cfg.TTL}, nil
}

// imageDriver maps the configured image type to a base64Captcha driver.
func imageDriver(cfg Config) (base64Captcha.Driver, error) {
	switch cfg.Type {
	case "digit":
		return base64Captcha.NewDriverDigit(cfg.Height, cfg.Width, cfg.Length, 0.7, 80), nil
	case "char":
		source := base64Captcha.TxtNumbers + base64Captcha.TxtAlphabet
		return base64Captcha.NewDriverString(cfg.Height, cfg.Width, 0, 0, cfg.Length, source, nil, nil, nil), nil
	case "math":
		return base64Captcha.NewDriverMath(cfg.Height, cfg.Width, 0, 0, nil, nil, nil), nil
	case "audio":
		return base64Captcha.NewDriverAudio(cfg.Length, "en"), nil
	default:
		return nil, fmt.Errorf("captcha: Type: must be one of %s", strings.Join(imageTypes, ", "))
	}
}

// Generate creates a challenge with the configured driver and stores the
// answer under captcha:image:<id> for the configured TTL. A store failure is
// returned as a wrapped error; the generated image is not rolled back.
func (c *imageCaptcha) Generate(ctx context.Context) (string, Payload, error) {
	id, content, answer := c.driver.GenerateIdQuestionAnswer()
	item, err := c.driver.DrawCaptcha(content)
	if err != nil {
		return "", Payload{}, fmt.Errorf("captcha: draw image: %w", err)
	}
	if err := cache.Put(ctx, c.cache, imageKeyPrefix+id, answer, c.ttl); err != nil {
		return "", Payload{}, fmt.Errorf("captcha: store image answer: %w", err)
	}
	return id, Payload{Mode: "image", Image: item.EncodeB64string()}, nil
}

// Verify atomically consumes the challenge (cache.Pull) and compares the answer
// case-insensitively after trimming whitespace. Any attempt consumes the
// challenge, so a wrong guess cannot be retried.
func (c *imageCaptcha) Verify(ctx context.Context, id, answer string) bool {
	if id == "" {
		return false
	}
	stored, ok, err := cache.Pull[string](ctx, c.cache, imageKeyPrefix+id)
	if err != nil || !ok {
		return false
	}
	return answersMatch(stored, answer)
}

// answersMatch trims whitespace, lowercases both sides, and compares them in
// constant time. Empty answers never match.
func answersMatch(stored, answer string) bool {
	a := strings.ToLower(strings.TrimSpace(stored))
	b := strings.ToLower(strings.TrimSpace(answer))
	if a == "" || b == "" {
		return false
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1
}

var _ Captcha = (*imageCaptcha)(nil)
