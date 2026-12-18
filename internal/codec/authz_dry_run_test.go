// SPDX-License-Identifier: GPL-3.0-or-later

package codec

import (
	"testing"

	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

func TestDecodeAuthzPolicySpec_DryRun(t *testing.T) {
	tests := []struct {
		name       string
		spec       string
		wantAction model.PolicyAction
		wantDryRun bool
	}{
		{"enforced allow", `{"action":"ALLOW"}`, model.PolicyActionAllow, false},
		{"flagged allow", `{"action":"ALLOW","dryRun":true}`, model.PolicyActionAllow, true},
		{"flagged deny, snake case", `{"action":"DENY","dry_run":true}`, model.PolicyActionDeny, true},
		{"legacy DRY_RUN action", `{"action":"DRY_RUN"}`, model.PolicyActionDeny, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			policy, err := DecodeAuthzPolicySpec([]byte(tt.spec), "p", "prod")
			if err != nil {
				t.Fatalf("DecodeAuthzPolicySpec() error = %v", err)
			}
			if policy.Action != tt.wantAction || policy.DryRun != tt.wantDryRun {
				t.Fatalf("decoded action %v, dry run %v; want %v, %v", policy.Action, policy.DryRun, tt.wantAction, tt.wantDryRun)
			}

			encoded, err := EncodeAuthzPolicySpec(policy)
			if err != nil {
				t.Fatalf("EncodeAuthzPolicySpec() error = %v", err)
			}
			again, err := DecodeAuthzPolicySpec(encoded, "p", "prod")
			if err != nil {
				t.Fatalf("decode %s: %v", encoded, err)
			}
			if again.Action != tt.wantAction || again.DryRun != tt.wantDryRun {
				t.Errorf("round trip through %s gave action %v, dry run %v", encoded, again.Action, again.DryRun)
			}
		})
	}
}
