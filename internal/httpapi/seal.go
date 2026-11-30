package httpapi

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
)

// seal encrypts plaintext with AES-GCM. The key is SHA-256 of secret.
func seal(secret, plaintext string) (nonceB64, boxB64 string, err error) {
	key := sha256.Sum256([]byte(secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", "", err
	}
	nonce := make([]byte, gcm.NonceSize())
	if _, err := randRead(nonce); err != nil {
		return "", "", err
	}
	box := gcm.Seal(nil, nonce, []byte(plaintext), nil)
	return base64.RawURLEncoding.EncodeToString(nonce), base64.RawURLEncoding.EncodeToString(box), nil
}

func openSeal(secret, nonceB64, boxB64 string) (string, error) {
	key := sha256.Sum256([]byte(secret))
	nonce, err := base64.RawURLEncoding.DecodeString(nonceB64)
	if err != nil {
		return "", err
	}
	box, err := base64.RawURLEncoding.DecodeString(boxB64)
	if err != nil {
		return "", err
	}
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return "", err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return "", err
	}
	plain, err := gcm.Open(nil, nonce, box, nil)
	if err != nil {
		return "", err
	}
	return string(plain), nil
}

func (s *Server) boxSecret(plain string) (nonce, box string, err error) {
	if strings.TrimSpace(s.TokenKey) == "" {
		return "", "", nil
	}
	return seal(s.TokenKey, plain)
}

func (s *Server) openBox(nonce, box string) (string, error) {
	if strings.TrimSpace(s.TokenKey) == "" || nonce == "" || box == "" {
		return "", errNotRevealable
	}
	return openSeal(s.TokenKey, nonce, box)
}

var errNotRevealable = errors.New("rotate to make viewable")
