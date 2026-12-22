package notify

import (
	"regexp"
	"strings"
	"unicode/utf8"
)

var secretNeedles = []string{
	"ibm_api_key", "apikey", "password", "authorization", "bearer ",
	"terraform.tfstate", "softlayer",
	"webhook.office.com", "logic.azure.com", "powerplatform.com",
	"MAAS_TEAMS_WEBHOOK", "client_secret", "private_key",
}

var urlLike = regexp.MustCompile(`(?i)https?://[^\s"']+`)

const maxSummaryRunes = 500

// SanitizeText redacts secret-like content and truncates for cards/logs.
func SanitizeText(s string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	lower := strings.ToLower(s)
	for _, needle := range secretNeedles {
		if strings.Contains(lower, needle) {
			s = "[redacted]"
			return s
		}
	}
	s = urlLike.ReplaceAllStringFunc(s, func(u string) string {
		lu := strings.ToLower(u)
		for _, needle := range []string{"webhook.office.com", "logic.azure.com", "powerplatform.com", "hooks.slack.com"} {
			if strings.Contains(lu, needle) {
				return "[redacted-url]"
			}
		}
		return u
	})
	if utf8.RuneCountInString(s) > maxSummaryRunes {
		runes := []rune(s)
		s = string(runes[:maxSummaryRunes]) + "…"
	}
	return s
}

// ContainsSecret reports whether payload appears to include secret material.
func ContainsSecret(payload []byte) bool {
	lower := strings.ToLower(string(payload))
	for _, needle := range secretNeedles {
		if strings.Contains(lower, needle) {
			return true
		}
	}
	return false
}
