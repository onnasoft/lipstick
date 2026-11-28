package manager

import (
	"bytes"

	"github.com/OnnaSoft/lipstick/server/secrets"
)

// The integration tests store client keys through the real auth manager, which encrypts them.
func init() {
	if err := secrets.SetKey(bytes.Repeat([]byte{9}, 32)); err != nil {
		panic(err)
	}
}
