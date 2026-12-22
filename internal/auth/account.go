package auth

import (
	"encoding/json"
	"errors"
	"io"
	"net/mail"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/alexedwards/argon2id"
)

// Account is stored separately from the deployment manifest and the control database.
type Account struct {
	Email        string `json:"account"`
	PasswordHash string `json:"password_hash"`
}

var passwordParams = argon2id.Params{Memory: 32 * 1024, Iterations: 3, Parallelism: 2, SaltLength: 16, KeyLength: 32}

func validEmail(s string) bool {
	a, err := mail.ParseAddress(s)
	return err == nil && a.Address == s && len(s) <= 254
}

func NewAccount(email, password string) (*Account, error) {
	email = strings.TrimSpace(email)
	if !validEmail(email) {
		return nil, errors.New("enter a valid account email")
	}
	if len(password) == 0 || len(password) > 1024 || !utf8.ValidString(password) {
		return nil, errors.New("password must be between 1 and 1024 UTF-8 bytes")
	}
	hash, err := argon2id.CreateHash(password, &passwordParams)
	if err != nil {
		return nil, err
	}
	return &Account{Email: email, PasswordHash: hash}, nil
}

func ReadAccount(path string) (*Account, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("cannot open administrator account file")
	}
	defer f.Close()
	var a Account
	bad := errors.New("invalid administrator account file")
	b, err := io.ReadAll(io.LimitReader(f, 4097))
	if err != nil || len(b) > 4096 || json.Unmarshal(b, &a) != nil || !validEmail(a.Email) {
		return nil, bad
	}
	// Only accept the bounded parameters emitted by admin-init.
	params, _, _, err := argon2id.DecodeHash(a.PasswordHash)
	if err != nil || *params != passwordParams {
		return nil, bad
	}
	return &a, nil
}

func (a *Account) Verify(email, password string) bool {
	if len(password) > 1024 || len(email) > 254 {
		return false
	}
	// Do the same password work for unrecognized accounts.
	ok, err := argon2id.ComparePasswordAndHash(password, a.PasswordHash)
	return err == nil && ok && strings.EqualFold(strings.TrimSpace(email), a.Email)
}
