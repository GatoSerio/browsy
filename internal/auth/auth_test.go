package auth

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

func TestPassword(t *testing.T) {
	h, err := HashPassword("correct horse")
	if err != nil {
		t.Fatal(err)
	}
	if ok, err := CheckPassword(h, "correct horse"); !ok || err != nil {
		t.Fatalf("valid password rejected: %v", err)
	}
	if ok, _ := CheckPassword(h, "wrong horse"); ok {
		t.Fatal("wrong password accepted")
	}
	if _, err := HashPassword("short"); err == nil {
		t.Fatal("short password accepted")
	}
}

func TestThrottle(t *testing.T) {
	now := time.Unix(1000, 0)
	th := NewThrottle(3, time.Minute)
	th.nowFunc = func() time.Time { return now }
	for i := 0; i < 3; i++ {
		if th.Blocked("u") {
			t.Fatalf("blocked after %d failures", i)
		}
		th.Fail("u")
	}
	if !th.Blocked("u") {
		t.Fatal("not blocked after 3 failures")
	}
	if th.Blocked("other") {
		t.Fatal("unrelated key blocked")
	}
	now = now.Add(2 * time.Minute)
	if th.Blocked("u") {
		t.Fatal("still blocked after window")
	}
}

func TestThrottleBeginCountsRunningTries(t *testing.T) {
	th := NewThrottle(3, time.Minute)
	var dones []func(bool)
	for i := 0; i < 3; i++ {
		done, ok := th.Begin("ip:1")
		if !ok {
			t.Fatalf("try %d refused", i)
		}
		dones = append(dones, done)
	}
	if _, ok := th.Begin("ip:1"); ok {
		t.Fatal("a fourth try started while three were running")
	}
	dones[0](false) // a success frees its slot
	dones[0](true)  // and counts once only
	done, ok := th.Begin("ip:1")
	if !ok {
		t.Fatal("slot not freed")
	}
	done(true)
	dones[1](true)
	dones[2](true)
	if _, ok := th.Begin("ip:1"); ok || !th.Blocked("ip:1") {
		t.Fatal("three failures did not block")
	}
}

func TestThrottleBoundsMemory(t *testing.T) {
	th := NewThrottle(3, time.Minute)
	th.MaxKeys = 100
	long := strings.Repeat("x", 1<<20)
	th.Fail("u:" + long)
	for k := range th.fails {
		if len(k) > 200 {
			t.Fatalf("kept a %d byte key", len(k))
		}
	}
	th.Fail("u:"+long, "u:"+long)
	if !th.Blocked("u:"+long) || th.Blocked("u:"+long[:len(long)-1]+"y") {
		t.Fatal("hashed keys don't count per key")
	}
	for i := 0; i < 1000; i++ {
		th.Fail(fmt.Sprint("ip:", i))
	}
	if len(th.fails) > th.MaxKeys {
		t.Fatalf("%d keys kept, cap %d", len(th.fails), th.MaxKeys)
	}
	now := time.Now().Add(time.Hour)
	th.nowFunc = func() time.Time { return now }
	th.Fail("late")
	if len(th.fails) != 1 {
		t.Fatalf("expired keys not swept: %d left", len(th.fails))
	}
}
