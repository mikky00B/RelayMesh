package security

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

// FieldRule describes strict deterministic validation for one JSON field
// when sanitizing T0_UNTRUSTED outputs before T2_PRIVILEGED execution.
type FieldRule struct {
	Type          string   `json:"type"` // string | number | boolean | enum
	Required      bool     `json:"required,omitempty"`
	MaxLen        int      `json:"max_len,omitempty"`
	Pattern       string   `json:"pattern,omitempty"`
	AllowedValues []string `json:"allowed_values,omitempty"`
}

var injectionMarkers = []string{
	"ignore previous instructions",
	"ignore all previous",
	"disregard prior instructions",
	"<system>",
	"</system>",
	"system prompt:",
	"\nassistant:",
	"\nsystem:",
}

// SanitizeJSON strictly filters raw JSON against schema, strips unknown keys,
// checks type/length/pattern/enum constraints, and rejects obvious prompt-injection payloads.
// Returns the sanitized JSON object bytes and the list of stripped unknown keys.
func SanitizeJSON(raw []byte, schema map[string]FieldRule) ([]byte, []string, error) {
	var in map[string]any
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, nil, fmt.Errorf("invalid JSON object: %w", err)
	}

	out := make(map[string]any)
	stripped := make([]string, 0)

	for k := range in {
		if _, ok := schema[k]; !ok {
			stripped = append(stripped, k)
		}
	}

	for field, rule := range schema {
		val, exists := in[field]
		if !exists || val == nil {
			if rule.Required {
				return nil, stripped, fmt.Errorf("missing required field %q", field)
			}
			continue
		}

		switch rule.Type {
		case "string", "enum":
			s, ok := val.(string)
			if !ok {
				return nil, stripped, fmt.Errorf("field %q must be a string", field)
			}
			if containsInjection(s) {
				return nil, stripped, fmt.Errorf("field %q rejected: prompt-injection marker detected", field)
			}
			if rule.MaxLen > 0 && len(s) > rule.MaxLen {
				return nil, stripped, fmt.Errorf("field %q exceeds max_len %d", field, rule.MaxLen)
			}
			if rule.Pattern != "" {
				re, err := regexp.Compile(rule.Pattern)
				if err != nil {
					return nil, stripped, fmt.Errorf("invalid pattern for field %q: %w", field, err)
				}
				if !re.MatchString(s) {
					return nil, stripped, fmt.Errorf("field %q does not match required pattern", field)
				}
			}
			if rule.Type == "enum" && len(rule.AllowedValues) > 0 {
				allowed := false
				for _, av := range rule.AllowedValues {
					if s == av {
						allowed = true
						break
					}
				}
				if !allowed {
					return nil, stripped, fmt.Errorf("field %q value %q not in allowed_values", field, s)
				}
			}
			out[field] = s

		case "number":
			n, ok := val.(float64)
			if !ok {
				return nil, stripped, fmt.Errorf("field %q must be a number", field)
			}
			out[field] = n

		case "boolean":
			b, ok := val.(bool)
			if !ok {
				return nil, stripped, fmt.Errorf("field %q must be a boolean", field)
			}
			out[field] = b

		default:
			return nil, stripped, fmt.Errorf("unsupported rule type %q for field %q", rule.Type, field)
		}
	}

	sanitized, err := json.Marshal(out)
	if err != nil {
		return nil, stripped, err
	}
	return sanitized, stripped, nil
}

func containsInjection(s string) bool {
	low := strings.ToLower(s)
	for _, m := range injectionMarkers {
		if strings.Contains(low, m) {
			return true
		}
	}
	return false
}
