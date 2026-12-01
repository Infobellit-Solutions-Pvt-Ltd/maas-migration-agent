package profilemapping

import (
	"encoding/hex"
	"testing"
)

func TestCatalogFingerprint(t *testing.T) {
	first, err := CatalogFingerprint()
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := hex.DecodeString(first)
	if err != nil || len(decoded) != 32 {
		t.Fatal("invalid fingerprint")
	}
	second, err := CatalogFingerprint()
	if err != nil || first != second {
		t.Fatal("unstable fingerprint")
	}
}
