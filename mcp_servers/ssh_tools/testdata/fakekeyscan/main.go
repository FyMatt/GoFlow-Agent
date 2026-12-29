package main

import (
	"encoding/base64"
	"fmt"
)

// Fake ssh-keyscan used by simulated-device acceptance runs. The real scanner
// only base64-decodes the blob and hashes it, so any deterministic blob is
// enough to pin a host key for the fixture.
func main() {
	blob := []byte("goflow-fixture-host-key")
	fmt.Printf("127.0.0.1:2222 ssh-ed25519 %s\n", base64.StdEncoding.EncodeToString(blob))
}
