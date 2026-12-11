package server

import (
	"context"
	"errors"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/advice"
	"github.com/bytebanger-nl/homeenergywatch/internal/rules"
)

// adviceCheckEvery is how often the advice notifications are checked. A
// notice is due within advice.NoticeLead of the start, so this is well inside it.
const adviceCheckEvery = 5 * time.Minute

// RunAdviceNotifier sends the energy advice notifications (for profiles that
// asked for them) until ctx ends. They go through the same Web Push path as the
// alert rules, and only to apps that turned alerts on.
func (s *Server) RunAdviceNotifier(ctx context.Context) {
	if s.Push == nil || s.Costs == nil {
		return
	}
	loc := s.Costs.Loc
	if loc == nil {
		loc = time.Local
	}
	n := &advice.Notifier{
		Env: func(set advice.Settings) (advice.Env, error) {
			env, status, msg := s.adviceEnv(set)
			if status != 0 {
				return env, errors.New(msg)
			}
			return env, nil
		},
		Store: s.Costs.Store,
		Send: func(ctx context.Context, nt advice.Notice) error {
			err := s.Push.Notify(ctx, rules.Message{Title: nt.Title, Body: nt.Body, Tag: nt.Tag, URL: "#/advies"})
			if errors.Is(err, rules.ErrNoSubscribers) {
				return nil // nobody to tell: not an error, and not repeated
			}
			return err
		},
		Loc: loc,
		Log: s.Log,
		Now: time.Now,
	}
	n.Run(ctx, adviceCheckEvery)
}
