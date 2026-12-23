package cookie

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
	"time"
)

const (
	tokenVersion = "v1"

	signKeyDomain = "gin-simple-framework/cookie/sign/v1"
	encKeyDomain  = "gin-simple-framework/cookie/encrypt/v1"

	expirySize = 8
	nonceSize  = 12
)

// deriveKeys derives separate signing and encryption keys from each configured
// key using SHA-256 domain separation.
func deriveKeys(keys []string) (signKeys, encKeys [][]byte) {
	if len(keys) == 0 {
		return nil, nil
	}
	signKeys = make([][]byte, len(keys))
	encKeys = make([][]byte, len(keys))
	for i, key := range keys {
		signKeys[i] = deriveKey(signKeyDomain, key)
		encKeys[i] = deriveKey(encKeyDomain, key)
	}
	return signKeys, encKeys
}

func deriveKey(domain, key string) []byte {
	h := sha256.New()
	h.Write([]byte(domain))
	h.Write([]byte{0})
	h.Write([]byte(key))
	return h.Sum(nil)
}

func encodePayload(expiresAt time.Time, value string) []byte {
	payload := make([]byte, expirySize+len(value))
	if !expiresAt.IsZero() {
		binary.BigEndian.PutUint64(payload[:expirySize], uint64(expiresAt.UnixNano()))
	}
	copy(payload[expirySize:], value)
	return payload
}

func decodePayload(payload []byte) (time.Time, string, bool) {
	if len(payload) < expirySize {
		return time.Time{}, "", false
	}
	nanos := int64(binary.BigEndian.Uint64(payload[:expirySize]))
	var expiresAt time.Time
	if nanos != 0 {
		expiresAt = time.Unix(0, nanos).UTC()
	}
	return expiresAt, string(payload[expirySize:]), true
}

func signMac(key []byte, name string, payload []byte) []byte {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(tokenVersion))
	mac.Write([]byte{0})
	mac.Write([]byte(name))
	mac.Write([]byte{0})
	mac.Write(payload)
	return mac.Sum(nil)
}

func encryptedAAD(name string) []byte {
	return []byte(tokenVersion + "\x00" + name)
}

func expiryFor(lifetime time.Duration, at time.Time) time.Time {
	if lifetime <= 0 {
		return time.Time{}
	}
	return at.Add(lifetime)
}

func (j *Jar) encodeSigned(name, value string, at time.Time, lifetime time.Duration) (string, error) {
	if len(j.signKeys) == 0 {
		return "", ErrKeyMissing
	}
	payload := encodePayload(expiryFor(lifetime, at), value)
	mac := signMac(j.signKeys[0], name, payload)
	return tokenVersion + "." +
		base64.RawURLEncoding.EncodeToString(payload) + "." +
		base64.RawURLEncoding.EncodeToString(mac), nil
}

func (j *Jar) decodeSigned(name, token string) (string, error) {
	parts := strings.Split(token, ".")
	if len(parts) != 3 || parts[0] != tokenVersion {
		return "", ErrInvalid
	}
	payload, err := base64.RawURLEncoding.DecodeString(parts[1])
	if err != nil {
		return "", ErrInvalid
	}
	sig, err := base64.RawURLEncoding.DecodeString(parts[2])
	if err != nil || len(sig) != sha256.Size {
		return "", ErrInvalid
	}

	verified := false
	for _, key := range j.signKeys {
		if hmac.Equal(sig, signMac(key, name, payload)) {
			verified = true
			break
		}
	}
	if !verified {
		return "", ErrInvalid
	}

	expiresAt, value, ok := decodePayload(payload)
	if !ok {
		return "", ErrInvalid
	}
	if !expiresAt.IsZero() && !now().Before(expiresAt) {
		return "", ErrExpired
	}
	return value, nil
}

func (j *Jar) encodeEncrypted(name, value string, at time.Time, lifetime time.Duration) (string, error) {
	if len(j.encKeys) == 0 {
		return "", ErrKeyMissing
	}
	block, err := aes.NewCipher(j.encKeys[0])
	if err != nil {
		return "", fmt.Errorf("cookie: cipher init failed")
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", fmt.Errorf("cookie: cipher init failed")
	}
	nonce := make([]byte, nonceSize)
	if _, err := io.ReadFull(rand.Reader, nonce); err != nil {
		return "", fmt.Errorf("cookie: random nonce: %w", err)
	}
	payload := encodePayload(expiryFor(lifetime, at), value)
	sealed := gcm.Seal(nil, nonce, payload, encryptedAAD(name))
	raw := append(nonce, sealed...)
	return tokenVersion + "." + base64.RawURLEncoding.EncodeToString(raw), nil
}

func (j *Jar) decodeEncrypted(name, token string) (string, error) {
	prefix := tokenVersion + "."
	if !strings.HasPrefix(token, prefix) {
		return "", ErrInvalid
	}
	raw, err := base64.RawURLEncoding.DecodeString(token[len(prefix):])
	if err != nil || len(raw) <= nonceSize {
		return "", ErrInvalid
	}
	nonce := raw[:nonceSize]
	sealed := raw[nonceSize:]
	aad := encryptedAAD(name)

	var payload []byte
	for _, key := range j.encKeys {
		block, err := aes.NewCipher(key)
		if err != nil {
			continue
		}
		gcm, err := cipher.NewGCM(block)
		if err != nil {
			continue
		}
		if opened, err := gcm.Open(nil, nonce, sealed, aad); err == nil {
			payload = opened
			break
		}
	}
	if payload == nil {
		return "", ErrInvalid
	}

	expiresAt, value, ok := decodePayload(payload)
	if !ok {
		return "", ErrInvalid
	}
	if !expiresAt.IsZero() && !now().Before(expiresAt) {
		return "", ErrExpired
	}
	return value, nil
}
