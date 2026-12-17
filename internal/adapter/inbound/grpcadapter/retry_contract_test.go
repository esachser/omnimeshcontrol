// SPDX-License-Identifier: GPL-3.0-or-later

package grpcadapter

import (
	"slices"
	"testing"

	omnimeshv1 "github.com/esachser/omnimeshcontrol/api/gen/omnimesh/v1"
	"github.com/esachser/omnimeshcontrol/internal/domain/model"
)

// TestRetryConditions_Contract checks that the policy conditions and the protocol
// enum cover each other. The data plane repository has the matching test, which
// checks that agents act on every value of the enum.
func TestRetryConditions_Contract(t *testing.T) {
	seen := make(map[omnimeshv1.RetryCondition]model.RetryCondition)
	for _, condition := range model.RetryConditions() {
		got, _ := retryConditionToProto(condition)
		if got == omnimeshv1.RetryCondition_RETRY_CONDITION_UNSPECIFIED {
			t.Errorf("condition %q has no protocol value", condition)
		}
		if other, dup := seen[got]; dup {
			t.Errorf("conditions %q and %q share %s", condition, other, got)
		}
		seen[got] = condition
	}
	for value, name := range omnimeshv1.RetryCondition_name {
		if _, ok := seen[omnimeshv1.RetryCondition(value)]; value != 0 && !ok {
			t.Errorf("no policy condition produces %s", name)
		}
	}
}

func TestRetryPolicyToProto_Conditions(t *testing.T) {
	const (
		connection = omnimeshv1.RetryCondition_RETRY_CONDITION_CONNECTION_FAILURE
		http5xx    = omnimeshv1.RetryCondition_RETRY_CONDITION_HTTP_5XX
	)
	tests := []struct {
		name           string
		retryOn        []string
		wantConditions []omnimeshv1.RetryCondition
		wantNames      []string
	}{
		{"documented names", []string{"connection-failure", "5xx"},
			[]omnimeshv1.RetryCondition{connection, http5xx}, []string{"connect-failure", "5xx"}},
		{"not set, agent defaults apply", nil, nil, nil},
		{"unknown name stored by an older version", []string{"sometimes"}, nil, []string{"sometimes"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			info := retryPolicyToProto(&model.RetryPolicy{RetryOn: tt.retryOn})
			if !slices.Equal(info.RetryConditions, tt.wantConditions) {
				t.Errorf("RetryConditions = %v, want %v", info.RetryConditions, tt.wantConditions)
			}
			if !slices.Equal(info.RetryOn, tt.wantNames) {
				t.Errorf("RetryOn = %v, want %v", info.RetryOn, tt.wantNames)
			}
		})
	}
}
