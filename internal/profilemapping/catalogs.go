package profilemapping

import (
	"embed"
	"sync"

	catalog "migration-tool/profile-mapping"
)

//go:embed rules/classic-bm-to-vpc-v1.yml rules/classic-vsi-to-vpc-v1.yml
var catalogRulesFS embed.FS

var loadAgentCatalogOnce sync.Once
var loadAgentCatalogErr error

// EnsureAgentCatalogs loads agent-owned BM/VSI YAML into the catalog library.
func EnsureAgentCatalogs() error {
	loadAgentCatalogOnce.Do(func() {
		bm, err := catalogRulesFS.ReadFile("rules/classic-bm-to-vpc-v1.yml")
		if err != nil {
			loadAgentCatalogErr = err
			return
		}
		vsi, err := catalogRulesFS.ReadFile("rules/classic-vsi-to-vpc-v1.yml")
		if err != nil {
			loadAgentCatalogErr = err
			return
		}
		loadAgentCatalogErr = catalog.LoadCatalogYAML(bm, vsi)
	})
	return loadAgentCatalogErr
}
