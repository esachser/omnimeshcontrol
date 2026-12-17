// SPDX-License-Identifier: GPL-3.0-or-later

package model

import (
	"fmt"
	"slices"
	"strings"
)

// RetryCondition is a kind of failure that a retry policy can cover.
type RetryCondition string

const (
	// RetryOnConnectionFailure retries when the connection is refused, times out or
	// is reset before a response.
	RetryOnConnectionFailure RetryCondition = "connection-failure"
	// RetryOn5xx retries when the endpoint answers with an HTTP 5xx status.
	RetryOn5xx RetryCondition = "5xx"
)

// RetryConditions returns every supported condition.
func RetryConditions() []RetryCondition {
	return []RetryCondition{RetryOnConnectionFailure, RetryOn5xx}
}

// RequiresL7 reports whether the condition needs a protocol with HTTP responses.
func (c RetryCondition) RequiresL7() bool {
	return c == RetryOn5xx
}

// ParseRetryConditions converts the names used in a policy to conditions, without
// repetition. It also accepts the names that data plane agents used before both
// sides agreed: connect-failure, connect_failure, reset and all.
func ParseRetryConditions(names []string) ([]RetryCondition, error) {
	var conditions []RetryCondition
	add := func(more ...RetryCondition) {
		for _, c := range more {
			if !slices.Contains(conditions, c) {
				conditions = append(conditions, c)
			}
		}
	}
	for _, name := range names {
		switch strings.ToLower(strings.TrimSpace(name)) {
		case string(RetryOnConnectionFailure), "connect-failure", "connect_failure", "reset":
			add(RetryOnConnectionFailure)
		case string(RetryOn5xx):
			add(RetryOn5xx)
		case "all":
			add(RetryConditions()...)
		default:
			return nil, fmt.Errorf("unknown retry condition %q (supported: %v)", name, RetryConditions())
		}
	}
	return conditions, nil
}
