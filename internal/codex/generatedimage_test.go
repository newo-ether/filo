package codex

import (
	"strings"
	"testing"
)

func TestGenerationUsesOnlyCompletedNativeSavedPath(t *testing.T) {
	for _, kind := range []string{"Extension", "ImageGeneration"} {
		for _, status := range []string{"completed", "failed", "interrupted", "inProgress", "cancelled"} {
			item, err := RolloutItem(map[string]any{
				"id": "native", "type": kind, "kind": "image_gen.generation",
				"status": status, "savedPath": "C:/image.png",
				"result": "private-bytes", "inputImages": []any{"private-reference"},
			})
			if err != nil {
				t.Fatal(err)
			}
			a, ok := toolActivity(item)
			if !ok || a.ToolName != "imageGeneration" || a.ImagePath.Known != (status == "completed") ||
				strings.Contains(string(a.Result.Value+a.Arguments.Value), "private") {
				t.Fatalf("unexpected projection %s %s: %+v", kind, status, a)
			}
			if status == "completed" && (a.ImagePath.Value != "C:/image.png" || a.State != "succeeded") {
				t.Fatal(a)
			}
		}
	}
	if _, ok := toolActivity(map[string]any{"type": "extension", "kind": "other", "savedPath": "C:/other"}); ok {
		t.Fatal("unknown extension projected")
	}
}
