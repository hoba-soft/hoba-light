//go:build hoba_fips

package objectcrypto

import (
	"crypto/fips140"
	"fmt"
	"os"
)

func init() {
	if !fips140.Enabled() || fips140.Version() != "v1.0.0" {
		fmt.Fprintln(os.Stderr, "Warning: Hoba Light is not running with Go Cryptographic Module v1.0.0 in FIPS mode")
	}
}
