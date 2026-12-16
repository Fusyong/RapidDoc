package ah21

import "strings"
import "testing"

func TestMarkdownPageMarkerAndFootnote(t *testing.T) {
	middle := []byte(`{
	  "pdf_info": [{
	    "page_idx": 0,
	    "page_size": [600, 800],
	    "para_blocks": [{
	      "type": "title",
	      "level": 1,
	      "lines": [{"spans": [{"type": "text", "content": "第一章"}]}]
	    }, {
	      "type": "text",
	      "lines": [{"spans": [{"type": "text", "content": "正文提到注释。"}]}]
	    }],
	    "discarded_blocks": [{
	      "type": "discarded",
	      "lines": [{"spans": [{"type": "text", "content": "1 这是脚注。", "original_label": "footnote"}]}]
	    }]
	  }, {
	    "page_idx": 1,
	    "para_blocks": [],
	    "discarded_blocks": []
	  }]
	}`)
	got, err := MarkdownFromMiddle(middle, "images", true, true)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"<!-- page 1 -->", "# 第一章", "正文提到注释。", "<!-- footnote -->", "[^1]: 这是脚注。"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %q in:\n%s", want, got)
		}
	}
	if strings.Contains(got, "<!-- page 2 -->") {
		t.Fatalf("empty page should be skipped:\n%s", got)
	}
}

func TestMarkdownTableAndFullwidth(t *testing.T) {
	middle := []byte(`{
	  "pdf_info": [{
	    "page_idx": 2,
	    "para_blocks": [{
	      "type": "table",
	      "blocks": [{
	        "type": "table_body",
	        "lines": [{"spans": [{"type": "table", "html": "<table><tr><td>甲</td></tr></table>"}]}]
	      }]
	    }, {
	      "type": "text",
	      "lines": [{"spans": [{"type": "text", "content": "ＡＢＣ"}]}]
	    }]
	  }]
	}`)
	got, err := MarkdownFromMiddle(middle, "images", true, true)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(got, "<!-- page 3 -->") || !strings.Contains(got, "<table>") || !strings.Contains(got, "ABC") {
		t.Fatalf("unexpected markdown:\n%s", got)
	}
}
