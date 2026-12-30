package provider

import (
	"errors"
	"io"
	"net/http"
	"sync"
	"time"

	"smartcampaign/internal/service"
	"smartcampaign/internal/strictjson"
)

// Rule makes the provider misbehave for matching requests. Rules apply in order and by
// count, never at random, so a test or a demonstration repeats exactly.
type Rule struct {
	On         string `json:"on"`          // "send" or "lookup"
	Channel    string `json:"channel"`     // for "send": sms, email or empty for both
	Times      int    `json:"times"`       // requests it applies to, 0 until it is replaced
	Status     int    `json:"status"`      // answer with this error instead of accepting
	RetryAfter string `json:"retry_after"` // sent as it is
	DelayMS    int    `json:"delay_ms"`    // wait first
	// Drop closes the connection without a response, "before" or "after" the message
	// was accepted.
	Drop string `json:"drop"`
}

func (r Rule) valid() bool {
	return (r.On == "send" || r.On == "lookup" && r.Channel == "" && r.Drop != "after") &&
		(r.Channel == "" || r.Channel == "sms" || r.Channel == "email") &&
		(r.Drop == "" || r.Drop == "before" || r.Drop == "after") &&
		(r.Status == 0 || r.Status >= 300 && r.Status <= 599 && r.Drop == "") &&
		r.Times >= 0 && r.DelayMS >= 0 && r.DelayMS <= 120_000
}

// Simulation holds the rules in memory. Without one the provider always works.
type Simulation struct {
	mu    sync.Mutex
	rules []Rule
}

var errRule = errors.New("invalid rule")

// Set replaces all rules.
func (s *Simulation) Set(rules ...Rule) error {
	for _, r := range rules {
		if !r.valid() {
			return errRule
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.rules = append([]Rule(nil), rules...)
	return nil
}

// next returns the rule for one request and uses it up. The zero rule means normal.
func (s *Simulation) next(on, channel string) Rule {
	if s == nil {
		return Rule{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, r := range s.rules {
		if r.On != on || r.Channel != "" && r.Channel != channel {
			continue
		}
		if r.Times == 1 {
			s.rules = append(s.rules[:i], s.rules[i+1:]...)
		} else if r.Times > 1 {
			s.rules[i].Times--
		}
		return r
	}
	return Rule{}
}

// ServeHTTP replaces the rules with the JSON list in the request.
func (s *Simulation) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	var rules []Rule
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 64<<10))
	if err == nil {
		err = strictjson.Decode(body, &rules)
	}
	if err == nil {
		err = s.Set(rules...)
	}
	if err != nil {
		fail(w, http.StatusUnprocessableEntity, "invalid_rules")
		return
	}
	service.WriteJSON(w, http.StatusOK, rules)
}

func (r Rule) wait() { time.Sleep(time.Duration(r.DelayMS) * time.Millisecond) }

// refuse answers with the simulated error, if the rule has one.
func (r Rule) refuse(w http.ResponseWriter) bool {
	switch {
	case r.Drop == "before":
		hangUp(w)
	case r.Status != 0:
		if r.RetryAfter != "" {
			w.Header().Set("Retry-After", r.RetryAfter)
		}
		fail(w, r.Status, "simulated")
	default:
		return false
	}
	return true
}

func hangUp(w http.ResponseWriter) {
	if conn, _, err := http.NewResponseController(w).Hijack(); err == nil {
		conn.Close()
	}
}
