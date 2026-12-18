package api

import (
	"regexp"
	"time"
)

// QuotaWindow describes one rate-limit window within a quota group.
// RemainingPercent is always explicit (0..100) so an exhausted window is preserved.
type QuotaWindow struct {
	ID               string `json:"id,omitempty"`
	Window           string `json:"window"`
	WindowMinutes    int    `json:"windowMinutes,omitempty"`
	RemainingPercent int    `json:"remainingPercent"`
	ResetAt          string `json:"resetAt,omitempty"`
}

// QuotaGroup is one shared allowance pool reported by a model source.
type QuotaGroup struct {
	ID      string        `json:"id,omitempty"`
	Name    string        `json:"name"`
	Windows []QuotaWindow `json:"windows"`
}

// QuotaCredits is separate from the subscription windows. A decimal string
// preserves the reported balance (including zero) without currency assumptions.
type QuotaCredits struct {
	Balance   string `json:"balance,omitempty"`
	Unlimited bool   `json:"unlimited"`
}

// ModelSourceQuota is a bounded, privacy-safe quota snapshot for one model source.
// It omits account identifiers, credentials and raw CLI prose.
type ModelSourceQuota struct {
	Source     string        `json:"source,omitempty"`
	ObservedAt string        `json:"observedAt,omitempty"`
	Credits    *QuotaCredits `json:"credits,omitempty"`
	Groups     []QuotaGroup  `json:"groups"`
}

var creditBalance = regexp.MustCompile(`^[0-9]+([.][0-9]+)?$`)

// SummaryFor projects only the source's shared pool. Apply it at the peer
// boundary too, since older hosts may supply other pools or private labels.
func (q *ModelSourceQuota) SummaryFor(source string, now time.Time) *ModelSourceQuota {
	if q == nil || q.Source != source {
		return nil
	}
	out := &ModelSourceQuota{Source: source, Groups: []QuotaGroup{}}
	if t, err := time.Parse(time.RFC3339Nano, q.ObservedAt); err == nil {
		out.ObservedAt = t.UTC().Format(time.RFC3339Nano)
	}
	var pool QuotaGroup
	switch source {
	case "codex":
		pool.ID, pool.Name = "codex", "Codex"
		if c := q.Credits; c != nil {
			if c.Unlimited {
				out.Credits = &QuotaCredits{Unlimited: true}
			} else if len(c.Balance) <= 32 && creditBalance.MatchString(c.Balance) {
				out.Credits = &QuotaCredits{Balance: c.Balance}
			}
		}
	case "antigravity":
		pool.Name = "Gemini Models"
	default:
		return nil
	}
	windows := make(map[string]QuotaWindow, 2)
	for _, g := range q.Groups {
		if source == "codex" && g.ID != "codex" || source == "antigravity" && g.Name != pool.Name {
			continue
		}
		for _, w := range g.Windows {
			if _, exists := windows[w.Window]; exists {
				continue
			}
			if w, ok := w.summaryFor(source, now); ok {
				windows[w.Window] = w
			}
		}
	}
	for _, label := range []string{"5h", "weekly"} {
		if w, ok := windows[label]; ok {
			pool.Windows = append(pool.Windows, w)
		}
	}
	if len(pool.Windows) > 0 {
		out.Groups = append(out.Groups, pool)
	} else if out.Credits == nil {
		return nil
	}
	return out
}

func (w QuotaWindow) summaryFor(source string, now time.Time) (QuotaWindow, bool) {
	var minutes int
	switch w.Window {
	case "5h":
		minutes = 300
	case "weekly":
		minutes = 10080
	default:
		return QuotaWindow{}, false
	}
	if w.RemainingPercent < 0 || w.RemainingPercent > 100 || w.WindowMinutes != 0 && w.WindowMinutes != minutes {
		return QuotaWindow{}, false
	}
	w.WindowMinutes = minutes
	if w.ResetAt != "" {
		t, err := time.Parse(time.RFC3339Nano, w.ResetAt)
		if err != nil || !t.After(now) {
			return QuotaWindow{}, false
		}
		w.ResetAt = t.UTC().Format(time.RFC3339Nano)
	}
	if source == "antigravity" {
		w.ID = "gemini-" + w.Window
	} else if w.ID != "codex:primary" && w.ID != "codex:secondary" {
		w.ID = ""
	}
	return w, true
}
