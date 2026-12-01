package targetdesign

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"

	"gopkg.in/yaml.v3"
)

const policyVersion = "target-design-v3"
const referenceLimit = 128 << 10

type ruleDocument struct {
	Version string `yaml:"version"`
	Rules   []struct {
		ID          string `yaml:"id"`
		Description string `yaml:"description"`
	} `yaml:"rules"`
}
type references struct {
	rules                           ruleDocument
	rulesHash, skillHash, iconsHash string
	icons                           map[string][]byte
	warnings                        []string
}

func digest(data []byte) string { sum := sha256.Sum256(data); return hex.EncodeToString(sum[:]) }
func jsonHash(value any) string { data, _ := json.Marshal(value); return digest(data) }

func readLocal(root *os.Root, path string, limit int) ([]byte, error) {
	f, err := root.Open(path)
	if err != nil {
		return nil, ErrReferences
	}
	defer func() { _ = f.Close() }()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, ErrReferences
	}
	data, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err != nil || len(data) > limit {
		return nil, ErrReferences
	}
	return data, nil
}

func loadReferences(cfg AgentConfig) (references, error) {
	var refs references
	root, err := os.OpenRoot(cfg.AppDir)
	if err != nil {
		return refs, ErrReferences
	}
	defer func() { _ = root.Close() }()
	rules, err := readLocal(root, "rules/target_design.yaml", referenceLimit)
	if err != nil {
		return refs, err
	}
	decoder := yaml.NewDecoder(bytes.NewReader(rules))
	decoder.KnownFields(true)
	if decoder.Decode(&refs.rules) != nil || refs.rules.Version != policyVersion || len(refs.rules.Rules) != 8 {
		return refs, ErrReferences
	}
	var extra any
	if decoder.Decode(&extra) != io.EOF {
		return refs, ErrReferences
	}
	for i, r := range refs.rules.Rules {
		if r.ID != "D"+string(rune('1'+i)) || r.Description == "" || len(r.Description) > 256 {
			return refs, ErrReferences
		}
	}
	skill, err := readLocal(root, "skills/vpc-design/SKILL.md", referenceLimit)
	if err != nil || len(skill) == 0 {
		return refs, ErrReferences
	}
	mapping, err := readLocal(root, "rules/target_design_icons.json", referenceLimit)
	if err != nil {
		return refs, err
	}
	refs.rulesHash, refs.skillHash = digest(rules), digest(skill)
	refs.icons, refs.warnings, err = loadIcons(cfg.IconDir, mapping)
	if err != nil {
		return refs, err
	}
	refs.iconsHash = jsonHash(struct {
		Mapping string
		Assets  map[string]string
	}{digest(mapping), iconDigests(refs.icons)})
	return refs, nil
}
