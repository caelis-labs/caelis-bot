package textchannel

import "strings"

// ValidInputReceipts checks persisted channel inputs before dispatch resumes.
// JSON null decodes to an empty string, which could admit an old input again.
// Each transport owns its non-empty states, including explicit deferral.
func ValidInputReceipts(inputs map[string]string) bool {
	if inputs == nil {
		return false
	}
	for id, state := range inputs {
		if strings.TrimSpace(id) == "" || strings.TrimSpace(state) == "" {
			return false
		}
	}
	return true
}
