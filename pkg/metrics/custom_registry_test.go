package metrics

import (
	"testing"

	"github.com/prometheus/client_golang/prometheus"
)

func TestInitRegistersMetricsWithProvidedRegistry(t *testing.T) {
	registry := prometheus.NewRegistry()
	Init(registry)
	families, err := registry.Gather()
	if err != nil {
		t.Fatal(err)
	}
	if len(families) == 0 {
		t.Fatal("custom registry is empty after Init")
	}
}
