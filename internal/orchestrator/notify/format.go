package notify

import (
	"encoding/json"
	"fmt"
	"strings"
)

const maxCardBytes = 28 * 1024

// FormatAdaptiveCard builds a Teams Workflows Adaptive Card envelope from payload.
func FormatAdaptiveCard(p Payload) ([]byte, error) {
	title := fmt.Sprintf("[%s] %s", strings.ToUpper(p.Severity), p.EventType)
	facts := []map[string]string{}
	if p.ProjectName != "" || p.ProjectID != "" {
		val := p.ProjectName
		if p.ProjectID != "" {
			if val != "" {
				val = fmt.Sprintf("%s (%s)", val, p.ProjectID)
			} else {
				val = p.ProjectID
			}
		}
		facts = append(facts, map[string]string{"title": "Project", "value": val})
	}
	if p.Stage != "" {
		facts = append(facts, map[string]string{"title": "Stage", "value": p.Stage})
	}
	if p.ExecutionID != "" {
		facts = append(facts, map[string]string{"title": "Execution", "value": p.ExecutionID})
	}
	if p.AttemptNo > 0 {
		facts = append(facts, map[string]string{"title": "Attempt", "value": fmt.Sprintf("%d", p.AttemptNo)})
	}
	if p.EscalationID != "" {
		facts = append(facts, map[string]string{"title": "Escalation", "value": p.EscalationID})
	}
	if p.RequiredAction != "" {
		facts = append(facts, map[string]string{"title": "Action", "value": p.RequiredAction})
	}

	body := []map[string]any{
		{
			"type":   "TextBlock",
			"weight": "Bolder",
			"size":   "Medium",
			"wrap":   true,
			"text":   title,
		},
	}
	if len(p.AssociatedEvents) > 0 {
		body = append(body, map[string]any{
			"type": "TextBlock",
			"wrap": true,
			"text": "Associated: " + strings.Join(p.AssociatedEvents, ", "),
		})
	}
	if len(facts) > 0 {
		factObjs := make([]map[string]string, 0, len(facts))
		factObjs = append(factObjs, facts...)
		body = append(body, map[string]any{
			"type":  "FactSet",
			"facts": factObjs,
		})
	}
	if summary := firstNonEmpty(p.ErrorSummary, p.Description); summary != "" {
		body = append(body, map[string]any{
			"type": "TextBlock",
			"wrap": true,
			"text": summary,
		})
	}
	if p.InvestigationURL != "" {
		body = append(body, map[string]any{
			"type": "TextBlock",
			"wrap": true,
			"text": fmt.Sprintf("[Open in MaaS](%s)", p.InvestigationURL),
		})
	}

	envelope := map[string]any{
		"type": "message",
		"attachments": []map[string]any{
			{
				"contentType": "application/vnd.microsoft.card.adaptive",
				"contentUrl":  nil,
				"content": map[string]any{
					"$schema": "http://adaptivecards.io/schemas/adaptive-card.json",
					"type":    "AdaptiveCard",
					"version": "1.4",
					"body":    body,
				},
			},
		},
	}
	raw, err := json.Marshal(envelope)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxCardBytes {
		return nil, &DeliveryError{Class: DeliveryPermanent, Message: "adaptive card exceeds 28KB limit"}
	}
	if ContainsSecret(raw) {
		return nil, &DeliveryError{Class: DeliveryPermanent, Message: "adaptive card contains secret material"}
	}
	return raw, nil
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
