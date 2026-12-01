package torrent

import (
	"math"
	"time"
)

// RequestPipelineConfig controls a rate-based per-peer request window.
type RequestPipelineConfig struct {
	Enabled     bool
	MinRequests int
	MaxRequests int
	QueueTime   time.Duration
}

// DefaultRequestPipelineConfig returns the disabled compatibility default.
func DefaultRequestPipelineConfig() RequestPipelineConfig {
	return RequestPipelineConfig{
		MinRequests: 2,
		MaxRequests: 64,
		QueueTime:   2 * time.Second,
	}
}

func (me RequestPipelineConfig) normalized() RequestPipelineConfig {
	if me.MinRequests <= 0 {
		me.MinRequests = 2
	}
	if me.MaxRequests < me.MinRequests {
		me.MaxRequests = max(64, me.MinRequests)
	}
	if me.QueueTime <= 0 {
		me.QueueTime = 2 * time.Second
	}
	return me
}

func adaptiveRequestWindow(
	downloadRate float64,
	chunkSize int,
	config RequestPipelineConfig,
) int {
	config = config.normalized()
	if chunkSize <= 0 || downloadRate <= 0 {
		return config.MinRequests
	}
	blocks := int(math.Ceil(downloadRate * config.QueueTime.Seconds() / float64(chunkSize)))
	return min(max(blocks, config.MinRequests), config.MaxRequests)
}

func (p *Peer) updateAdaptiveRequestWindow() {
	config := p.cl.config.RequestPipeline.normalized()
	if !config.Enabled || p.t == nil {
		return
	}
	now := time.Now()
	rate := p.requestRate.effectiveRate(now, p.t.averageRecentPeerRequestRate(now))
	if rate <= 0 {
		rate = p.downloadRate()
	}
	target := adaptiveRequestWindow(rate, p.t.chunkSize.Int(), config)
	if target < p.adaptiveRequestWindow {
		// Shrink gradually so one noisy sample doesn't collapse the pipeline.
		target += (p.adaptiveRequestWindow - target + 1) / 2
	}
	p.adaptiveRequestWindow = target
}

func (p *Peer) shrinkAdaptiveRequestWindow() {
	config := p.cl.config.RequestPipeline.normalized()
	if !config.Enabled {
		return
	}
	if p.adaptiveRequestWindow <= config.MinRequests {
		p.adaptiveRequestWindow = config.MinRequests
		return
	}
	p.adaptiveRequestWindow = max(
		config.MinRequests,
		p.adaptiveRequestWindow-(p.adaptiveRequestWindow+3)/4,
	)
}
