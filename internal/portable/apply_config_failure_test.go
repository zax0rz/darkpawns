package portable

import (
	"context"
	"errors"
	"strings"
	"testing"
)

func TestApplyContinuesRollbackWhenReceiptWriteFails(t *testing.T) {
	for _, tc := range []struct {
		name             string
		rollbackStartErr error
	}{
		{name: "rollback starts", rollbackStartErr: nil},
		{name: "rollback start error is joined", rollbackStartErr: errors.New("previous configuration start failed")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			instance := configFixture(t, func(cfg *Config) { cfg.ConfigRevision = 4 })
			proposal, err := SaveNetworkConfig(instance, NetworkProposal{
				Revision: 4,
				Telnet:   ListenerProposal{Enabled: true, Port: 42069},
			})
			if err != nil {
				t.Fatalf("SaveNetworkConfig: %v", err)
			}

			receiptWriteErr := errors.New("simulated receipt write failure")
			previousWriter := applyConfigReceiptWriter
			applyConfigReceiptWriter = func(instance string, receipt ConfigApplyReceipt) error {
				if receipt.State == "rolling-back" {
					return receiptWriteErr
				}
				return previousWriter(instance, receipt)
			}
			t.Cleanup(func() { applyConfigReceiptWriter = previousWriter })
			previousStart := applyConfigStart
			startCalls := 0
			applyConfigStart = func(_ context.Context, _, _ string) (RuntimeStatus, error) {
				startCalls++
				if startCalls == 1 {
					return RuntimeStatus{}, errors.New("candidate start failed")
				}
				return RuntimeStatus{}, tc.rollbackStartErr
			}
			t.Cleanup(func() { applyConfigStart = previousStart })

			err = ApplyNetworkConfig(t.Context(), instance, proposal.Config.Revision)
			if startCalls != 2 {
				t.Fatalf("start calls = %d, want candidate and rollback starts", startCalls)
			}
			if !errors.Is(err, receiptWriteErr) {
				t.Fatalf("ApplyNetworkConfig error = %v, want receipt write error", err)
			}
			if tc.rollbackStartErr != nil && !errors.Is(err, tc.rollbackStartErr) {
				t.Fatalf("ApplyNetworkConfig error = %v, want rollback start error too", err)
			}
			if tc.rollbackStartErr != nil && !strings.Contains(err.Error(), "previous configuration also failed to start") {
				t.Fatalf("ApplyNetworkConfig error = %v, want rollback failure context", err)
			}
			cfg, err := Load(instance)
			if err != nil {
				t.Fatal(err)
			}
			if cfg.TelnetPort != 7777 || cfg.ConfigRevision != 4 {
				t.Fatalf("rollback config = telnet %d revision %d, want previous settings", cfg.TelnetPort, cfg.ConfigRevision)
			}
			receipt, err := ReadConfigApplyStatus(instance)
			if err != nil || receipt.State != "rolled-back" {
				t.Fatalf("final receipt = %+v error %v, want rolled-back despite the intermediate receipt failure", receipt, err)
			}
		})
	}
}
