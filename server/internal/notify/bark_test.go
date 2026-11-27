package notify

import (
	"errors"
	"testing"
)

func TestPushSyncFailureCanRetrySameKey(t *testing.T) {
	n := New("echo", true)
	calls := 0
	n.runner = func(string, ...string) error {
		calls++
		if calls == 1 {
			return errors.New("offline")
		}
		return nil
	}
	card := Card{DedupeKey: "leader:task:1", Body: "status"}
	if err := n.PushSync(card); err == nil {
		t.Fatal("first send should fail")
	}
	if err := n.PushSync(card); err != nil {
		t.Fatalf("retry: %v", err)
	}
	if err := n.PushSync(card); err == nil || calls != 2 {
		t.Fatalf("delivered key replay: %v, calls=%d", err, calls)
	}
}

func TestNotifyDedupe(t *testing.T) {
	n := New("echo", true)
	n.runner = func(name string, args ...string) error { return nil }

	if !n.PermissionOnce("req-1", "cmd ls") {
		t.Fatal("first should send")
	}
	if n.PermissionOnce("req-1", "cmd ls") {
		t.Fatal("same id must not resend")
	}
	if !n.PermissionOnce("req-2", "cmd pwd") {
		t.Fatal("new id should send")
	}
}

func TestNotifyDisabled(t *testing.T) {
	n := New("echo", false)
	called := false
	n.runner = func(name string, args ...string) error {
		called = true
		return nil
	}
	if n.PermissionOnce("x", "y") {
		t.Fatal("disabled must not send")
	}
	if called {
		t.Fatal("runner should not run")
	}
}
