package remotebridge

import (
	"context"
	"encoding/base64"
	"testing"
)

func TestHandleChatImageRead(t *testing.T) {
	runtime := &stubRuntime{}
	for _, name := range []string{"../secret.jpg", "foo/bar.jpg", "bad.txt", ""} {
		if _, err := handleChatImageRead(&ExecContext{Context: context.Background(), Runtime: runtime, Payload: map[string]interface{}{"name": name}}); err == nil {
			t.Fatalf("unsafe name %q accepted", name)
		}
	}
	result, err := handleChatImageRead(&ExecContext{Context: context.Background(), Runtime: runtime, Payload: map[string]interface{}{"name": "valid.jpg"}})
	if err != nil {
		t.Fatal(err)
	}
	body := result.(map[string]any)
	if body["mime"] != "image/jpeg" || body["data_base64"] != base64.StdEncoding.EncodeToString([]byte("test-image")) {
		t.Fatalf("unexpected image result: %#v", body)
	}
}
