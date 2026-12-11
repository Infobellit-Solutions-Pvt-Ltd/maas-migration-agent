package targetdesign

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"

	"gopkg.in/yaml.v3"
)

const policyVersion = "target-design-v4"
const referenceLimit = 128 << 10

//go:embed rules/target_design.yaml rules/target_design_icons.json rules/SKILL.md
var packageRules embed.FS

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

func loadReferenceBytes(cfg AgentConfig) (rules, skill, mapping []byte, err error) {
	if cfg.AppDir != "" {
		root, openErr := os.OpenRoot(cfg.AppDir)
		if openErr == nil {
			defer func() { _ = root.Close() }()
			r, e1 := readLocal(root, "rules/target_design.yaml", referenceLimit)
			s, e2 := readLocal(root, "skills/vpc-design/SKILL.md", referenceLimit)
			if e2 != nil {
				s, e2 = readLocal(root, "rules/SKILL.md", referenceLimit)
			}
			m, e3 := readLocal(root, "rules/target_design_icons.json", referenceLimit)
			if e1 == nil && e2 == nil && e3 == nil && len(s) > 0 {
				return r, s, m, nil
			}
		}
	}
	r, e1 := packageRules.ReadFile("rules/target_design.yaml")
	s, e2 := packageRules.ReadFile("rules/SKILL.md")
	m, e3 := packageRules.ReadFile("rules/target_design_icons.json")
	if e1 != nil || e2 != nil || e3 != nil {
		return nil, nil, nil, ErrReferences
	}
	return r, s, m, nil
}

func loadReferences(cfg AgentConfig) (references, error) {
	var refs references
	rules, skill, mapping, err := loadReferenceBytes(cfg)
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
	if len(skill) == 0 {
		return refs, ErrReferences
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
