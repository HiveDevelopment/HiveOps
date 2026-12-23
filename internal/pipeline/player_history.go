package pipeline

import (
	"context"
	"time"
)

func (p *Processor) runPlayerHistory(ctx context.Context) {
	for {
		batchCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		_, done, err := p.store.BackfillPlayerHistory(batchCtx)
		cancel()
		if ctx.Err() != nil {
			return
		}
		p.mu.Lock()
		p.playerHistoryError = ""
		if err != nil {
			p.playerHistoryError = "Player history preparation paused; historical records and checkpoint retained for retry"
		}
		p.mu.Unlock()
		if done && err == nil {
			return
		}
		pause := 10 * time.Millisecond
		if err != nil {
			pause = 5 * time.Second
			p.log.Warn("player history preparation failed; checkpoint retained")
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
