package core

import (
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Clock generates monotonically increasing, lexicographically sortable
// Hybrid Logical Clock timestamps of the form "<RFC3339Nano>#<04d>#<nodeID>".
type Clock struct {
	mu      sync.Mutex
	nodeID  string
	lastPT  time.Time
	logical int
	nowFn   func() time.Time
}

// NewClock returns a new HLC clock bound to nodeID.
func NewClock(nodeID string) *Clock {
	if nodeID == "" {
		nodeID = "relayd-local"
	}
	return &Clock{
		nodeID: nodeID,
		nowFn:  func() time.Time { return time.Now().UTC() },
	}
}

// Next advances the clock for a local event and returns its formatted HLC string.
func (c *Clock) Next() string {
	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn().UTC()
	if now.After(c.lastPT) {
		c.lastPT = now
		c.logical = 0
	} else {
		c.logical++
	}
	return formatHLC(c.lastPT, c.logical, c.nodeID)
}

// Observe merges a remote HLC timestamp into this clock to maintain causal ordering.
func (c *Clock) Observe(remote string) error {
	remotePT, remoteLogical, err := parseHLC(remote)
	if err != nil {
		return err
	}

	c.mu.Lock()
	defer c.mu.Unlock()

	now := c.nowFn().UTC()
	switch {
	case now.After(c.lastPT) && now.After(remotePT):
		c.lastPT = now
		c.logical = 0
	case c.lastPT.Equal(remotePT):
		if remoteLogical > c.logical {
			c.logical = remoteLogical + 1
		} else {
			c.logical++
		}
	case remotePT.After(c.lastPT):
		c.lastPT = remotePT
		c.logical = remoteLogical + 1
	default:
		c.logical++
	}
	return nil
}

func formatHLC(pt time.Time, logical int, nodeID string) string {
	// Fixed 9-digit fractional seconds ensure lexicographical sort order matches chronological order.
	return fmt.Sprintf("%s#%04d#%s", pt.UTC().Format("2006-01-02T15:04:05.000000000Z"), logical, nodeID)
}

func parseHLC(s string) (time.Time, int, error) {
	parts := strings.SplitN(s, "#", 3)
	if len(parts) < 2 {
		return time.Time{}, 0, fmt.Errorf("invalid HLC format: %q", s)
	}
	pt, err := time.Parse("2006-01-02T15:04:05.000000000Z", parts[0])
	if err != nil {
		pt, err = time.Parse(time.RFC3339Nano, parts[0])
		if err != nil {
			return time.Time{}, 0, fmt.Errorf("invalid HLC timestamp %q: %w", parts[0], err)
		}
	}
	logical, err := strconv.Atoi(parts[1])
	if err != nil {
		return time.Time{}, 0, fmt.Errorf("invalid HLC logical counter %q: %w", parts[1], err)
	}
	return pt.UTC(), logical, nil
}
