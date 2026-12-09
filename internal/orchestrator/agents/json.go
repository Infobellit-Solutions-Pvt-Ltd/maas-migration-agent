package agents

import (
	"encoding/json"
	"strings"
)

func containsSecret(payload []byte) bool {
	lower := strings.ToLower(string(payload))
	for _, needle := range []string{"ibm_api_key", "apikey", "password", "authorization", "bearer ", "terraform.tfstate", "softlayer"} {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}

func marshal(v any) ([]byte, error) { return json.Marshal(v) }
