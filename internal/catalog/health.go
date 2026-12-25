package catalog

const MaximumHealthMetrics = 16

type Health struct {
	APIVersion string     `json:"apiVersion" yaml:"apiVersion"`
	Kind       string     `json:"kind" yaml:"kind"`
	Metadata   Metadata   `json:"metadata" yaml:"metadata"`
	Spec       HealthSpec `json:"spec" yaml:"spec"`
	Source     Source     `json:"source" yaml:"-"`
}

type HealthSpec struct {
	Source  string         `json:"source" yaml:"source"`
	Metrics []HealthMetric `json:"metrics" yaml:"metrics"`
}

type HealthMetric struct {
	Name     string           `json:"name" yaml:"name"`
	Title    string           `json:"title,omitempty" yaml:"title,omitempty"`
	Query    string           `json:"query" yaml:"query"`
	Unit     string           `json:"unit" yaml:"unit"`
	Warning  *HealthThreshold `json:"warning,omitempty" yaml:"warning,omitempty"`
	Critical *HealthThreshold `json:"critical,omitempty" yaml:"critical,omitempty"`
}

type HealthThreshold struct {
	Above *float64 `json:"above,omitempty" yaml:"above,omitempty"`
	Below *float64 `json:"below,omitempty" yaml:"below,omitempty"`
}
