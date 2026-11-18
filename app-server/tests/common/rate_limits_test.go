package common_test

import (
	"fmt"
	"github.com/Kevin-Duarte/viewscale-cloud/app-server/src/common"
	"testing"
	"time"
)

func TestTake(t *testing.T) {
	at := time.Unix(1000, 0)
	l := common.NewLimit(2, time.Minute)
	l.Now = func() time.Time { return at }
	for i, want := range []bool{true, true, false} {
		if got := l.Take("a") == nil; got != want {
			t.Fatalf("call %d: allowed %v", i, got)
		}
	}
	if l.Take("b") != nil {
		t.Fatal("another key was refused")
	}
	at = at.Add(time.Minute)
	if l.Take("a") != nil {
		t.Fatal("a new minute was refused")
	}
	if l.Windows() != 1 {
		t.Fatalf("%d windows kept after a minute, want 1", l.Windows())
	}
}

func TestFull(t *testing.T) {
	at := time.Unix(1000, 0)
	l := common.NewLimit(1, time.Minute)
	l.Now = func() time.Time { return at }
	for i := range common.MostKeys {
		l.Take(fmt.Sprint(i))
	}
	if l.Take("one more") == nil {
		t.Fatal("a key past the most was counted")
	}
	at = at.Add(time.Minute)
	if l.Take("one more") != nil || l.Windows() != 1 {
		t.Fatalf("a new minute: %d windows", l.Windows())
	}
}
