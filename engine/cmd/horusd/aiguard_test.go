package main

import (
	"testing"

	"f3nri.com/horus/internal/verify"
)

func TestAIDiscountBlockedByHardSignals(t *testing.T) {
	cases := []struct {
		res     verify.Result
		blocked bool
	}{
		{verify.Result{}, false},
		{verify.Result{IsParked: true}, false},
		{verify.Result{HasLoginForm: true}, true},
		{verify.Result{HotlinksOfficial: true}, true},
	}
	for _, c := range cases {
		if got := aiDiscountBlocked(c.res) != ""; got != c.blocked {
			t.Errorf("aiDiscountBlocked(%+v) blocked=%v, want %v", c.res, got, c.blocked)
		}
	}
}
