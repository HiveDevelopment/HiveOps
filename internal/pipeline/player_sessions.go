package pipeline

import (
	"context"
	"time"
)

func (p *Processor) runPlayerSessions(ctx context.Context) {
	for {
		batch, cancel := context.WithTimeout(ctx, 10*time.Second)
		n, err := p.store.ProjectPlayerSessions(batch)
		cancel()
		if ctx.Err() != nil {
			return
		}
		pause := 200 * time.Millisecond
		if n > 0 {
			pause = 10 * time.Millisecond
		}
		if err != nil {
			p.log.Warn("connection history preparation paused; journal/cursor retained")
			pause = 5 * time.Second
		}
		timer := time.NewTimer(pause)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}
}
