package admin

import (
	"bytes"

	"github.com/OnnaSoft/lipstick/server/secrets"
)

// Tests that seal secrets (the authenticator secret of a superuser) need a key. A fixed test key is
// installed for the package; it never leaves the test binary.
func init() {
	if err := secrets.SetKey(bytes.Repeat([]byte{5}, 32)); err != nil {
		panic(err)
	}
}
