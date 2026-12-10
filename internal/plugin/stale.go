package plugin

import (
	"context"
	"fmt"
	"time"

	"github.com/bytebanger-nl/homeenergywatch/internal/gateway"
)

// staleAfterIntervals: a device whose last good reading is older than this
// many of its instance's poll intervals counts as offline. Failed polls
// already do that (offlineAfter); this covers a poll cycle that does not
// run at all, which produces no failed poll and so no offline state.
const staleAfterIntervals = 3

// markStale turns devices with an old last reading into offline readings,
// with the reason, so the card, the outage log and the notices say so. It
// runs after each poll cycle. m.mu must not be held.
func (m *Manager) markStale(ctx context.Context, now time.Time) {
	type staled struct {
		id   string
		seen time.Time
		view DeviceView
	}
	var out []staled
	m.mu.Lock()
	for id, view := range m.latest {
		if view.Reading == nil || !view.Reading.Online || view.LastSeen == nil {
			continue
		}
		li, ok := m.live[view.PluginID]
		if !ok || !view.Enabled {
			continue
		}
		since := *view.LastSeen
		if now.Sub(since) <= staleAfterIntervals*li.interval {
			continue
		}
		r := Reading{Online: false, Err: fmt.Sprintf("geen meting sinds %s", since.Format("02-01-2006 15:04"))}
		view.Reading = &r
		m.latest[id] = view
		m.online[id] = false
		out = append(out, staled{id: id, seen: since, view: view})
	}
	m.mu.Unlock()
	for _, s := range out {
		m.log.Warn("plugin-apparaat verouderd", "plugin", s.view.PluginName, "device", s.view.Name, "sinds", s.seen)
		m.noteOutage(ctx, s.id, *s.view.Reading, s.seen)
		m.hub.Publish(gateway.Event{Type: "plugin", Data: s.view})
	}
}
