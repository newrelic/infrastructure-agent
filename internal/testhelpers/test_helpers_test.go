// Copyright 2020 New Relic Corporation. All rights reserved.
// SPDX-License-Identifier: Apache-2.0
package testhelpers

import (
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

func TestEventually_Error(t *testing.T) {
	t.Skip("We skip this test, as it is expected to fail")
	Eventually(t, 10*time.Millisecond, func(t require.TestingT) {
		require.True(t, false)
	})
}

func TestEventually_Fail(t *testing.T) {
	t.Skip("We skip this test, as it is expected to fail")
	Eventually(t, 10*time.Millisecond, func(t require.TestingT) {
		t.FailNow()
	})
}

func TestEventually_Timeout(t *testing.T) {
	t.Skip("We skip this test, as it is expected to fail")
	Eventually(t, 10*time.Millisecond, func(t require.TestingT) {
		time.Sleep(5 * time.Second)
	})
}

func TestEventually_Success(t *testing.T) {
	num := 3
	Eventually(t, 5*time.Second, func(t require.TestingT) {
		num--
		require.Equal(t, 0, num)
	})
}

func TestEventually_FailNowStopsAttempt(t *testing.T) {
	t.Parallel()

	attempts := 0

	Eventually(t, 5*time.Second, func(attempt require.TestingT) {
		attempts++

		var sample *int
		if attempts > 1 {
			sample = &attempts
		}

		require.NotNil(attempt, sample)
		// Panics with a nil pointer if the failed require above did not stop the attempt.
		_ = *sample
	})
}
