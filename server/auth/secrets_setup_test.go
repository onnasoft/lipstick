package auth

import (
	"bytes"

	"github.com/OnnaSoft/lipstick/server/secrets"
)

// Every test in this package runs with a fixed encryption key, as the server does with its own.
func init() {
	if err := secrets.SetKey(bytes.Repeat([]byte{7}, 32)); err != nil {
		panic(err)
	}
}
