package profilemapping

import (
	"crypto/sha256"
	"fmt"
)

// CatalogFingerprint identifies the exact validated, embedded mapping snapshots.
func CatalogFingerprint() (string, error) {
	if _, err := catalog(); err != nil {
		return "", err
	}
	hash := sha256.New()
	for _, name := range []string{"rules/classic-vsi-to-vpc-v1.yml", "rules/classic-bm-to-vpc-v1.yml"} {
		data, err := mappingFiles.ReadFile(name)
		if err != nil {
			return "", err
		}
		// Fixed names and separators bind both the contents and their roles.
		_, _ = fmt.Fprintf(hash, "%s\x00%s\x00", name, data)
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}
