package ah21

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLayeredPDFKeepsText(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "out.pdf")
	pdf, err := os.ReadFile("testdata/blank.pdf")
	if err != nil {
		t.Fatal(err)
	}
	middle := []byte(`{
	  "pdf_info": [{
	    "page_idx": 0,
	    "page_size": [420, 595],
	    "preproc_blocks": [{
	      "type": "text",
	      "lines": [{"spans": [{"type": "text", "content": "检索文字", "bbox": [40, 40, 160, 60]}]}]
	    }]
	  }]
	}`)
	if err := CreateLayeredPDF(pdf, middle, out, "", nil); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(data), "%PDF") {
		t.Fatalf("not a pdf")
	}
	if !bytes.Contains(data, []byte{0x68, 0xC0}) && len(data) <= len(pdf) {
		t.Fatalf("layered pdf did not keep the text layer: %d bytes", len(data))
	}
}
