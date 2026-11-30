// Package boot fills app-owned .env keys on first serve without clobbering
// anything already written by CoGS or the operator.
package boot

import (
	"bufio"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"log/slog"
	"os"
	"strings"

	"golang.org/x/crypto/bcrypt"
)

// Secrets are the values the process should use after Ensure.
type Secrets struct {
	AdminUser     string
	AdminHash     string
	InternalToken string
	TokenKey      string
	AnonEnabled   bool
}

// Ensure appends DORY_ADMIN_USER, DORY_ADMIN_PASSWORD_HASH,
// DORY_INTERNAL_TOKEN and DORY_TOKEN_KEY when they are missing. Generated
// admin passwords and the internal token are logged once at info and are not
// written back. The token key is never logged.
func Ensure(path string) (Secrets, error) {
	vals, err := readEnv(path)
	if err != nil {
		return Secrets{}, err
	}
	add := map[string]string{}
	user := vals["DORY_ADMIN_USER"]
	if user == "" {
		user = "admin"
		add["DORY_ADMIN_USER"] = user
	}
	hash := vals["DORY_ADMIN_PASSWORD_HASH"]
	var generatedPassword string
	if hash == "" || hash == "change-me" {
		generatedPassword, err = randomToken(18)
		if err != nil {
			return Secrets{}, err
		}
		sum, err := bcrypt.GenerateFromPassword([]byte(generatedPassword), bcrypt.DefaultCost)
		if err != nil {
			return Secrets{}, err
		}
		hash = string(sum)
		add["DORY_ADMIN_PASSWORD_HASH"] = hash
	}
	token := vals["DORY_INTERNAL_TOKEN"]
	var generatedToken string
	if token == "" || token == "change-me" {
		generatedToken, err = randomToken(32)
		if err != nil {
			return Secrets{}, err
		}
		token = generatedToken
		add["DORY_INTERNAL_TOKEN"] = token
	}
	key := vals["DORY_TOKEN_KEY"]
	if key == "" || key == "change-me" {
		key, err = randomToken(32)
		if err != nil {
			return Secrets{}, err
		}
		add["DORY_TOKEN_KEY"] = key
	}
	if err := appendMissing(path, add); err != nil {
		return Secrets{}, err
	}
	_ = os.Chmod(path, 0o600)
	if generatedPassword != "" {
		slog.Info("generated admin password", "user", user, "password", generatedPassword)
	}
	if generatedToken != "" {
		slog.Info("generated internal token", "token", generatedToken)
	}
	anon := true
	if v, ok := vals["DORY_ANON_ENABLED"]; ok && (v == "0" || strings.EqualFold(v, "false")) {
		anon = false
	}
	return Secrets{AdminUser: user, AdminHash: hash, InternalToken: token, TokenKey: key, AnonEnabled: anon}, nil
}

func randomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func readEnv(path string) (map[string]string, error) {
	out := map[string]string{}
	f, err := os.Open(path)
	if err != nil {
		if os.IsNotExist(err) {
			return out, nil
		}
		return nil, err
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		out[strings.TrimSpace(k)] = strings.Trim(strings.TrimSpace(v), `"'`)
	}
	return out, sc.Err()
}

func appendMissing(path string, add map[string]string) error {
	if len(add) == 0 {
		return nil
	}
	if err := os.MkdirAll(dirOf(path), 0o750); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	for k, v := range add {
		if strings.ContainsAny(v, "\n\r") {
			return fmt.Errorf("refusing to write multiline env value %s", k)
		}
		if _, err := fmt.Fprintf(f, "%s=%s\n", k, v); err != nil {
			return err
		}
	}
	return nil
}

func dirOf(path string) string {
	d := strings.TrimSuffix(path, "/")
	if i := strings.LastIndex(d, "/"); i >= 0 {
		if i == 0 {
			return "/"
		}
		return d[:i]
	}
	return "."
}
