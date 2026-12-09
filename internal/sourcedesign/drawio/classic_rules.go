package drawio

import (
	_ "embed"
	"errors"
	"fmt"
	"strings"
)

//go:embed rules/ibm-classic-source-architecture-drawio-rules.md
var classicArchitectureRulesDoc string

type classicArchitectureRules struct {
	Document       string
	SHA256         string
	RenderAs       map[string]string
	MandatoryRules map[string]bool
}

func loadEmbeddedClassicRules() (classicArchitectureRules, error) {
	return parseClassicArchitectureRules(classicArchitectureRulesDoc, digest(classicArchitectureRulesDoc))
}

func parseClassicArchitectureRules(document, sha string) (classicArchitectureRules, error) {
	rules := classicArchitectureRules{
		Document:       document,
		SHA256:         sha,
		RenderAs:       map[string]string{},
		MandatoryRules: map[string]bool{},
	}
	for _, line := range strings.Split(document, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "## Rule CLASSIC-") {
			fields := strings.Fields(strings.TrimPrefix(trimmed, "## Rule "))
			if len(fields) > 0 {
				rules.MandatoryRules[fields[0]] = true
			}
		}
		if !strings.HasPrefix(trimmed, "|") || strings.Contains(trimmed, "---") {
			continue
		}
		columns := strings.Split(strings.Trim(trimmed, "|"), "|")
		if len(columns) < 2 {
			continue
		}
		object := strings.TrimSpace(columns[0])
		renderAs := strings.TrimSpace(columns[1])
		if object == "" || renderAs == "" || strings.EqualFold(object, "Discovered object") {
			continue
		}
		rules.RenderAs[strings.ToUpper(object)] = renderAs
	}
	requiredRenderers := []string{"FCR", "BCR", "VRA/VYATTA", "PUBLIC VLAN", "PRIVATE VLAN", "VSI"}
	for _, object := range requiredRenderers {
		if strings.TrimSpace(rules.RenderAs[object]) == "" {
			return classicArchitectureRules{}, fmt.Errorf("generator decision table is missing %s", object)
		}
	}
	missing := make([]string, 0)
	for number := 1; number <= 10; number++ {
		id := fmt.Sprintf("CLASSIC-%03d", number)
		if !rules.MandatoryRules[id] {
			missing = append(missing, id)
		}
	}
	if len(missing) > 0 {
		return classicArchitectureRules{}, errors.New("mandatory topology rules are missing: " + strings.Join(missing, ", "))
	}
	return rules, nil
}

func (rules classicArchitectureRules) renderAs(object, fallback string) string {
	if value := strings.TrimSpace(rules.RenderAs[strings.ToUpper(object)]); value != "" {
		return value
	}
	return fallback
}

func (rules classicArchitectureRules) ruleID(number int) string {
	id := fmt.Sprintf("CLASSIC-%03d", number)
	if rules.MandatoryRules[id] {
		return id
	}
	return "CLASSIC"
}
