package daemon

import (
	"context"
	"time"

	"github.com/robbiebyrd/clued/mind-palace/session/exclusion"
)

const (
	markersEvery  = 24 * time.Hour
	markersBudget = 5 * time.Minute // what is left is for the next time
)

// cleanMarkers removes the markers of excluded sessions that cannot come back, now
// and once a day.
func (d *Daemon) cleanMarkers(ctx context.Context, c *exclusion.Cleaner) {
	ticker := time.NewTicker(markersEvery)
	defer ticker.Stop()
	for {
		run, cancel := context.WithTimeout(ctx, markersBudget)
		n, err := c.Run(run)
		cancel()
		if ctx.Err() != nil {
			return
		}
		if n > 0 {
			d.log.Info("files that marked sessions of excluded folders were removed: their transcripts are gone", "files", n)
		}
		if err != nil {
			d.log.Info("files that mark sessions of excluded folders stay", "why", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
