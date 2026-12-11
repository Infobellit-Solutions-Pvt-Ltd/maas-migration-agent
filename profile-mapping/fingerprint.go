package profilemapping

import (
	"crypto/sha256"
	"fmt"
)

// CatalogFingerprint identifies the exact validated mapping snapshots in use.
// Role names stay "rules/…" for stable hashes across catalog homes.
func CatalogFingerprint() (string, error) {
	if _, err := catalog(); err != nil {
		return "", err
	}
	bm, vsi, err := activeCatalogBytes()
	if err != nil {
		return "", err
	}
	hash := sha256.New()
	for _, item := range []struct {
		name string
		data []byte
	}{
		{"rules/classic-vsi-to-vpc-v1.yml", vsi},
		{"rules/classic-bm-to-vpc-v1.yml", bm},
	} {
		_, _ = fmt.Fprintf(hash, "%s\x00%s\x00", item.name, item.data)
	}
	return fmt.Sprintf("%x", hash.Sum(nil)), nil
}

func activeCatalogBytes() (bm, vsi []byte, err error) {
	catalogMu.RLock()
	defer catalogMu.RUnlock()
	if useInjected {
		return injectedBM, injectedVSI, nil
	}
	bm, err = mappingFiles.ReadFile("testdata/classic-bm-to-vpc-v1.yml")
	if err != nil {
		return nil, nil, err
	}
	vsi, err = mappingFiles.ReadFile("testdata/classic-vsi-to-vpc-v1.yml")
	if err != nil {
		return nil, nil, err
	}
	return bm, vsi, nil
}
