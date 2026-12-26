// SPDX-License-Identifier: Apache-2.0

package query

import "testing"

func TestRun(t *testing.T) {
	if err := Run("a", 1); err != nil {
		t.Fatal(err)
	}
	if err := Run("", 1); err == nil {
		t.Fatal("want an error")
	}
}
