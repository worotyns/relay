package store

import (
	"encoding/base64"
	"strings"
)

func encodeToken(s string) string {
	return strings.TrimRight(base64.RawURLEncoding.EncodeToString([]byte(s)), "=")
}

func decodeToken(s string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(s, "="))
	if err != nil {
		return "", err
	}
	return string(b), nil
}
