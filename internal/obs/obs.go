// Package obs is Toolshed's own metrics, beside what platformkit's
// telemetry emits for every member. Every label is a fixed set.
package obs

import (
	"context"

	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/metric"
)

// Metrics are the counters Toolshed keeps.
type Metrics struct {
	reports metric.Int64Counter
	auth    metric.Int64Counter
	shed    metric.Int64Counter
	tools   metric.Int64Counter
}

// New makes the counters on the global meter.
func New() (*Metrics, error) {
	m := otel.Meter("toolshed")
	var err error
	out := &Metrics{}
	if out.reports, err = m.Int64Counter("toolshed.reports", metric.WithDescription("Machine reports by outcome: kept, older, version, invalid, failed.")); err != nil {
		return nil, err
	}
	if out.auth, err = m.Int64Counter("toolshed.auth", metric.WithDescription("Sign-in checks by door and outcome.")); err != nil {
		return nil, err
	}
	if out.shed, err = m.Int64Counter("toolshed.shed.rejected", metric.WithDescription("Changed shed files refused because they do not parse.")); err != nil {
		return nil, err
	}
	if out.tools, err = m.Int64Counter("toolshed.tool.calls", metric.WithDescription("Agent tool calls by tool and outcome.")); err != nil {
		return nil, err
	}
	return out, nil
}

// Report counts a machine report's outcome.
func (m *Metrics) Report(ctx context.Context, outcome string) {
	m.reports.Add(ctx, 1, metric.WithAttributes(attribute.String("outcome", outcome)))
}

// Auth counts a sign-in check.
func (m *Metrics) Auth(door string) func(context.Context, string) {
	return func(ctx context.Context, outcome string) {
		m.auth.Add(ctx, 1, metric.WithAttributes(attribute.String("door", door), attribute.String("outcome", outcome)))
	}
}

// ShedRejected counts a refused shed file.
func (m *Metrics) ShedRejected(error) { m.shed.Add(context.Background(), 1) }

// Tool counts an agent tool call.
func (m *Metrics) Tool(ctx context.Context, tool, outcome string) {
	m.tools.Add(ctx, 1, metric.WithAttributes(attribute.String("tool", tool), attribute.String("outcome", outcome)))
}
