package agent

import "testing"

func TestBuildUserContentImageOnlyOmitsEmptyTextBlock(t *testing.T) {
	content := BuildUserContent("", []ImagePart{{Mime: "image/png", Data: []byte("png")}})
	if len(content) != 1 {
		t.Fatalf("image-only content blocks = %d, want 1", len(content))
	}
	if got, _ := content[0]["type"].(string); got != "image" {
		t.Fatalf("first content block type = %q, want image", got)
	}
}

func TestBuildUserContentKeepsUserTextWithImage(t *testing.T) {
	content := BuildUserContent("用户文字", []ImagePart{{Mime: "image/png", Data: []byte("png")}})
	if len(content) != 2 {
		t.Fatalf("image with text content blocks = %d, want 2", len(content))
	}
	if got, _ := content[1]["text"].(string); got != "用户文字" {
		t.Fatalf("text content = %q, want 用户文字", got)
	}
}
