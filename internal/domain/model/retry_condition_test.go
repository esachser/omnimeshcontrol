// SPDX-License-Identifier: GPL-3.0-or-later

package model

import (
	"slices"
	"testing"
)

func TestParseRetryConditions(t *testing.T) {
	tests := []struct {
		name    string
		in      []string
		want    []RetryCondition
		wantErr bool
	}{
		{"none", nil, nil, false},
		{"documented names", []string{"connection-failure", "5xx"}, []RetryCondition{RetryOnConnectionFailure, RetryOn5xx}, false},
		{"old agent names", []string{"connect-failure", "connect_failure", "reset"}, []RetryCondition{RetryOnConnectionFailure}, false},
		{"all", []string{"all"}, RetryConditions(), false},
		{"case and spaces", []string{" 5XX "}, []RetryCondition{RetryOn5xx}, false},
		{"unknown", []string{"5xx", "sometimes"}, nil, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseRetryConditions(tt.in)
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, wantErr %v", err, tt.wantErr)
			}
			if !slices.Equal(got, tt.want) {
				t.Errorf("conditions = %v, want %v", got, tt.want)
			}
		})
	}
}
