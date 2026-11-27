package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"time"

	"github.com/pquerna/otp"
	"github.com/pquerna/otp/totp"
	"golang.org/x/crypto/argon2"
)

const saltBytes = 16

func hashPassword(password string) []byte {
	salt := make([]byte, saltBytes)
	rand.Read(salt)
	return append(salt, derive(password, salt)...)
}
func derive(password string, salt []byte) []byte {
	return argon2.IDKey([]byte(password), salt, 3, 32*1024, 1, 32)
}
func checkPassword(password string, encoded []byte) bool {
	return len(encoded) == saltBytes+32 && subtle.ConstantTimeCompare(encoded[saltBytes:], derive(password, encoded[:saltBytes])) == 1
}

func token() string {
	b := make([]byte, 32)
	rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
func totpStep(secret, code string, now time.Time) (int64, error) {
	if len(code) != 6 {
		return 0, errors.New("invalid TOTP")
	}
	for _, offset := range []int64{0, -1, 1} {
		step := now.Unix()/30 + offset
		expected, err := totp.GenerateCodeCustom(secret, time.Unix(step*30, 0), totp.ValidateOpts{Period: 30, Digits: otp.DigitsSix, Algorithm: otp.AlgorithmSHA1})
		if err == nil && subtle.ConstantTimeCompare([]byte(code), []byte(expected)) == 1 {
			return step, nil
		}
	}
	return 0, errors.New("invalid TOTP")
}
