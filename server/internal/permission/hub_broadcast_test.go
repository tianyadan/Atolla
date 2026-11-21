package permission

import (
	"testing"
	"time"
)

func TestBroadcastCommandCarriesPersistedMessageID(t *testing.T) {
	hub := NewHub(1)
	sub := hub.Subscribe()
	defer hub.Unsubscribe(sub)

	hub.BroadcastCommand("Bash", "pwd", "allow", "user", "low", "查看目录", 7, 42)
	select {
	case event := <-sub:
		if event.Req == nil || event.Req.MessageID != 42 || event.Req.ConvID != 7 {
			t.Fatalf("event=%+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("command event timeout")
	}
}
