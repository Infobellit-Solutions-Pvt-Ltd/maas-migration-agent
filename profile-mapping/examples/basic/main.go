package main

import (
	"encoding/json"
	"log"
	"os"

	profilemapping "migration-tool/profile-mapping"
)

func main() {
	vsi, err := profilemapping.RecommendVSI("B1.4x16x100", 4, 16)
	if err != nil {
		log.Fatal(err)
	}
	bareMetal, err := profilemapping.RecommendBareMetal("EPYC-7642-2.3GHz", 2, 96, 256, "equivalent")
	if err != nil {
		log.Fatal(err)
	}
	sized, err := profilemapping.RecommendVSIForSize(3, 12)
	if err != nil {
		log.Fatal(err)
	}
	encoder := json.NewEncoder(os.Stdout)
	encoder.SetIndent("", "  ")
	if err := encoder.Encode(map[string]profilemapping.ProfileMapping{
		"classic_vsi": vsi, "classic_bare_metal": bareMetal, "size_fit": sized,
	}); err != nil {
		log.Fatal(err)
	}
}
