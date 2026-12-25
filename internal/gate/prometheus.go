package gate

import (
	"context"
	"time"

	"github.com/slipramp/slipramp/internal/prometheus"
)

type PrometheusEvaluator struct {
	source prometheus.Source
}

func NewPrometheusEvaluator(source PrometheusSource) (*PrometheusEvaluator, error) {
	client, err := source.OpenClient()
	if err != nil {
		return nil, err
	}
	return &PrometheusEvaluator{source: prometheus.Source{
		Client:            client,
		Interval:          source.EvaluationInterval,
		PublicURL:         source.PublicURL,
		GrafanaDashboards: source.GrafanaDashboards,
	}}, nil
}

func (e *PrometheusEvaluator) Close() {
	e.source.Client.Close()
}

func (e *PrometheusEvaluator) Evaluate(
	ctx context.Context,
	demand EvaluationDemand,
	evaluationTime time.Time,
) Observation {
	definition := demand.Definition
	policy, ok := definition.Evaluator.(*PrometheusDefinition)
	if !ok || definition.Validate() != nil {
		return unavailable("Gate definition is invalid.")
	}

	value, err := e.source.Client.QueryGate(ctx, policy.Query, evaluationTime)
	if err != nil {
		return unavailable("Prometheus " + err.Error() + ".")
	}
	passing, err := policy.Condition.Compare(value)
	if err != nil {
		return unavailable("Prometheus result could not be compared.")
	}

	state := ObservationBlocking
	if passing {
		state = ObservationPassing
	}

	return Observation{State: state, Evidence: PrometheusSample(value)}
}

func unavailable(diagnostic string) Observation {
	return Observation{State: ObservationUnavailable, Diagnostic: diagnostic}
}

// PrometheusSources shares the coordinator's open clients and request budgets.
// The coordinator owns their lifetime.
func (c *EvaluationCoordinator) PrometheusSources() map[string]prometheus.Source {
	sources := make(map[string]prometheus.Source)
	for name, source := range c.sources {
		if evaluator, ok := source.evaluator.(*PrometheusEvaluator); ok {
			sources[name] = evaluator.source
		}
	}
	return sources
}
