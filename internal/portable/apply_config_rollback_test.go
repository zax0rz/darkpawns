package portable

import (
	"context"
	"errors"
	"testing"
)

func TestApplyStopsCandidateWhenInstanceWasInitiallyStopped(t *testing.T) {
	instance := configFixture(t, func(cfg *Config) { cfg.ConfigRevision = 4 })
	proposal, err := SaveNetworkConfig(instance, NetworkProposal{
		Revision: 4,
		Telnet:   ListenerProposal{Enabled: true, Port: 42069},
	})
	if err != nil {
		t.Fatalf("SaveNetworkConfig: %v", err)
	}
	previousStart, previousStop, previousVerify := applyConfigStart, applyConfigStop, applyConfigVerify
	startCalls, stopCalls := 0, 0
	applyConfigStart = func(_ context.Context, _, _ string) (RuntimeStatus, error) {
		startCalls++
		return RuntimeStatus{State: "running"}, nil
	}
	applyConfigStop = func(context.Context, string) error {
		stopCalls++
		return nil
	}
	applyConfigVerify = func(context.Context, string) error { return errors.New("forced listener failure") }
	t.Cleanup(func() {
		applyConfigStart, applyConfigStop, applyConfigVerify = previousStart, previousStop, previousVerify
	})

	if err := ApplyNetworkConfig(t.Context(), instance, proposal.Config.Revision); err != nil {
		t.Fatalf("ApplyNetworkConfig rollback: %v", err)
	}
	if startCalls != 2 {
		t.Fatalf("start calls = %d, want candidate and restored starts", startCalls)
	}
	if stopCalls != 1 {
		t.Fatalf("stop calls = %d, want failed candidate stopped before restored start", stopCalls)
	}
	cfg, err := Load(instance)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.TelnetPort != 7777 || cfg.ConfigRevision != 4 {
		t.Fatalf("rollback config = telnet %d revision %d, want previous settings", cfg.TelnetPort, cfg.ConfigRevision)
	}
}
