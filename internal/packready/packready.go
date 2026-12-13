// Package packready applies a committed policy pack when Arbiter starts and
// reports whether every policy in that pack is present.
//
// Arbiter still allows hosts that have no policy. This package does not change
// that. It only makes /readyz report not ready while the pack's policies are
// missing, so a deploy can wait for them.
package packready

import (
	"fmt"
	"strings"
	"sync"

	"github.com/domostack/arbiter/internal/pack"
	"github.com/domostack/arbiter/internal/policycache"
	"github.com/domostack/arbiter/internal/store"
)

// Gate holds the result of applying the start-up pack.
type Gate struct {
	mu       sync.RWMutex
	file     string
	packName string
	hosts    []string // expected hosts, lower case, from the expanded pack
	applyErr error
}

// ApplyAtStart parses the pack at file, applies it with the same code as the
// apply-pack command, and returns a Gate. An error in parsing or applying is
// kept in the Gate, so Check reports not ready instead of the process exiting.
func ApplyAtStart(s store.Store, cache *policycache.Cache, file, killswitchPublicHost, gatekeeperPublicHost string) *Gate {
	g := &Gate{file: file}

	p, err := pack.ParsePackFile(file)
	if err != nil {
		g.applyErr = fmt.Errorf("parse pack %s: %w", file, err)
		return g
	}
	g.packName = p.Pack

	expanded, err := pack.ExpandPolicies(p, killswitchPublicHost, gatekeeperPublicHost)
	if err != nil {
		g.applyErr = fmt.Errorf("expand pack %s: %w", file, err)
		return g
	}
	seen := make(map[string]bool, len(expanded))
	for _, e := range expanded {
		h := strings.ToLower(e.Host)
		if !seen[h] {
			seen[h] = true
			g.hosts = append(g.hosts, h)
		}
	}

	if err := pack.ApplyPack(s, cache, p, killswitchPublicHost, gatekeeperPublicHost); err != nil {
		g.applyErr = fmt.Errorf("apply pack %s: %w", file, err)
	}
	return g
}

// PackName is the pack's name, or "" if it could not be parsed.
func (g *Gate) PackName() string { return g.packName }

// Expected is the number of policies the pack defines.
func (g *Gate) Expected() int { return len(g.hosts) }

// ApplyErr is the error from parsing or applying, if any.
func (g *Gate) ApplyErr() error {
	g.mu.RLock()
	defer g.mu.RUnlock()
	return g.applyErr
}

// Check returns nil when the start-up apply succeeded and every host of the
// pack has a policy in the store. Otherwise it returns why not.
func (g *Gate) Check(s store.Store) error {
	if err := g.ApplyErr(); err != nil {
		return err
	}
	if len(g.hosts) == 0 {
		return fmt.Errorf("pack %s defines no policies", g.file)
	}
	policies, err := s.List()
	if err != nil {
		return fmt.Errorf("list policies: %w", err)
	}
	have := make(map[string]bool, len(policies))
	for _, p := range policies {
		have[strings.ToLower(p.Host)] = true
	}
	present := 0
	var missing []string
	for _, h := range g.hosts {
		if have[h] {
			present++
		} else {
			missing = append(missing, h)
		}
	}
	if present < len(g.hosts) {
		return fmt.Errorf("pack %s: %d of %d policies present; missing %s",
			g.packName, present, len(g.hosts), strings.Join(missing, ", "))
	}
	return nil
}
