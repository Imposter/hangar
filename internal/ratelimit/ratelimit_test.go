// SPDX-License-Identifier: MIT

package ratelimit

import "testing"

func TestLimiter(t *testing.T) {
	l := New(0.001, 3)
	for i := 0; i < 3; i++ {
		if !l.Allow("a") {
			t.Fatalf("request %d refused", i)
		}
	}
	if l.Allow("a") || !l.Exhausted("a") {
		t.Error("burst exceeded")
	}
	if !l.Allow("b") || l.Exhausted("b") {
		t.Error("keys share a bucket")
	}
	var none *Limiter = New(0, 0)
	if !none.Allow("x") || none.Exhausted("x") {
		t.Error("nil limiter limits")
	}
}
