package tunnel

import (
	"context"
	"fmt"
	"time"
)

const publicationReadinessTimeout = 60 * time.Second

// beginConnectorReadiness gives every connector attempt its own probe context.
// Retries share the original deadline until a publication has been healthy.
func beginConnectorReadiness(instance *TunnelInstance, parent context.Context) (context.Context, context.CancelFunc) {
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if instance.readinessCancel != nil {
		instance.readinessCancel()
	}
	if instance.readinessDeadline.IsZero() || instance.PublicReady {
		instance.readinessDeadline = time.Now().Add(publicationReadinessTimeout)
	}
	ctx, cancel := context.WithDeadline(parent, instance.readinessDeadline)
	instance.readinessCtx, instance.readinessCancel = ctx, cancel
	instance.publicReadySignal = make(chan struct{}, 1)
	instance.PublicReady = false
	return ctx, cancel
}

// PublicReadinessProbe is an engine-only capability for one connector attempt.
// It cannot promote or cancel a later attempt, even when the URL is unchanged.
type PublicReadinessProbe struct {
	instance *TunnelInstance
	ctx      context.Context
	url      string
}

func BeginPublicReadinessProbe(projectID string, generation int64) (*PublicReadinessProbe, error) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	instance := manager.instances[projectID]
	if instance == nil {
		return nil, fmt.Errorf("publication no longer exists")
	}
	instance.mu.Lock()
	defer instance.mu.Unlock()
	if instance.Generation != generation || instance.Status != "REGISTERED" || instance.readinessCtx == nil || instance.readinessCtx.Err() != nil {
		return nil, fmt.Errorf("connector registration was superseded")
	}
	return &PublicReadinessProbe{instance: instance, ctx: instance.readinessCtx, url: instance.URL}, nil
}

func (p *PublicReadinessProbe) Context() context.Context { return p.ctx }

func (p *PublicReadinessProbe) Complete() bool {
	p.instance.mu.Lock()
	defer p.instance.mu.Unlock()
	if p.ctx.Err() != nil || p.instance.readinessCtx != p.ctx || p.instance.URL != p.url || p.instance.Status != "REGISTERED" {
		return false
	}
	p.instance.PublicReady = true
	p.instance.Status = "CONNECTED"
	select {
	case p.instance.publicReadySignal <- struct{}{}:
	default:
	}
	return true
}
