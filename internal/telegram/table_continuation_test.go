package telegram

import (
	"strings"
	"testing"
)

func TestLongMarkdownUsesParsedSingleColumnTable(t *testing.T) {
	const table = "| Choice |\n:---:\n"
	const row = "Synthetic option "
	header := []struct {
		markdown string
		valid    bool
	}{
		{table, true},
		{"| Choice |\n| --- |\n", true},
		{"| Not a table |\n---\n", false},
		{"| Two | Columns |\n:---:\n", false},
	}
	for _, c := range header {
		t.Run(strings.TrimSpace(c.markdown), func(t *testing.T) {
			body := c.markdown + strings.Repeat(strings.Repeat(row, 32)+"\n", 12)
			parts := assistantMessages(body)
			if len(parts) < 2 {
				t.Fatal("expected split messages")
			}
			var raw strings.Builder
			for i, part := range parts {
				raw.WriteString(part.Text)
				if utf16Length(part.Markdown) > 4000 {
					t.Fatalf("part %d exceeds the Telegram limit", i)
				}
				html := telegramHTML(part.Markdown)
				if tableRendered := strings.Contains(html, "<pre>Choice\n"); tableRendered != c.valid {
					t.Fatalf("part %d rendered table=%v, want %v", i, tableRendered, c.valid)
				}
				if i > 0 && !c.valid && part.Markdown != part.Text {
					t.Fatal("ordinary Markdown was changed")
				}
			}
			if raw.String() != body {
				t.Fatal("lost or repeated the raw source")
			}
		})
	}
}
